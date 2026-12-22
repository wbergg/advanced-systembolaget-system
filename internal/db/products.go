package db

import (
	"database/sql"
	"fmt"
	"strings"

	"advanced-systembolaget-system/internal/systembolaget"
)

// sqlFold wraps a SQL column expression so it lowercases both ASCII (via LOWER)
// and common non-ASCII characters that SQLite's LOWER() ignores.
func sqlFold(col string) string {
	// LOWER() handles A-Z; REPLACE() handles the rest.
	expr := fmt.Sprintf("LOWER(%s)", col)
	for _, r := range [][2]string{
		{"Å", "å"}, {"Ä", "ä"}, {"Ö", "ö"},
		{"Ü", "ü"}, {"É", "é"}, {"È", "è"},
		{"Á", "á"}, {"Í", "í"}, {"Ó", "ó"},
		{"Ñ", "ñ"},
	} {
		expr = fmt.Sprintf("REPLACE(%s,'%s','%s')", expr, r[0], r[1])
	}
	return expr
}

type ProductWithNote struct {
	systembolaget.Product
	Note *string `json:"note"`
}

// CategoryPathSep joins category levels into a path, e.g.
// "Öl>Ljus lager>Internationell stil". Level names contain "/", "&" and ","
// so none of those can be used.
const CategoryPathSep = ">"

type ListFilter struct {
	Search    string
	// Categories holds category paths; a product matches if it is under any of
	// them. "Öl" matches all beer, "Öl>Ale" only ales. An empty segment matches
	// anything at that level.
	Categories []string
	MinPrice  *float64
	MaxPrice  *float64
	MinAbv    *float64
	MaxAbv    *float64
	MinOnline *int // online stock, as of the last lookup
	MaxOnline *int
	SortBy    string
	SortDir   string
	Page      int
	PageSize  int
	Name      string
	Producer  string
	Countries []string
	Packagings []string
	Volumes   []string
	// Release is "available" for products already on sale, "upcoming" for those
	// not yet released, or empty for both.
	Release string
}

func (db *DB) UpsertProducts(products []systembolaget.Product) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT OR REPLACE INTO products (
			product_id, product_number, name_bold, name_thin,
			producer_name, price, volume, volume_text, alcohol_pct,
			country, category_level1, category_level2, category_level3,
			assortment_text, taste, usage, is_organic, is_news, packaging_level1,
			assortment, product_launch_date, restricted_parcel_qty,
			vintage, image_url, online_stock, synced_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, p := range products {
		_, err := stmt.Exec(
			p.ProductID, p.ProductNumber, p.ProductNameBold, p.ProductNameThin,
			p.ProducerName, p.Price, p.Volume, p.VolumeText, p.AlcoholPercent,
			p.Country, p.CategoryLevel1, p.CategoryLevel2, p.CategoryLevel3,
			p.AssortmentText, p.Taste, p.Usage, p.IsOrganic, p.IsNews, p.PackagingLevel1,
			p.Assortment, p.ProductLaunchDate, p.RestrictedParcelQuantity,
			p.Vintage, p.ImageURL, p.OnlineStock,
		)
		if err != nil {
			return fmt.Errorf("upsert product %s: %w", p.ProductID, err)
		}
	}

	return tx.Commit()
}

// categoryCondition builds the WHERE clause matching any of the category paths.
func categoryCondition(paths []string) (string, []any) {
	cols := []string{"p.category_level1", "p.category_level2", "p.category_level3"}
	var anyOf []string
	var args []any
	for _, path := range paths {
		var allOf []string
		for i, level := range strings.SplitN(path, CategoryPathSep, len(cols)) {
			if level != "" {
				allOf = append(allOf, cols[i]+" = ?")
				args = append(args, level)
			}
		}
		if len(allOf) > 0 {
			anyOf = append(anyOf, "("+strings.Join(allOf, " AND ")+")")
		}
	}
	if len(anyOf) == 0 {
		return "", nil
	}
	return "(" + strings.Join(anyOf, " OR ") + ")", args
}

// conditions builds the WHERE conditions selecting the products f matches.
func (f ListFilter) conditions() ([]string, []any) {
	var where []string
	var args []any

	if f.Search != "" {
		where = append(where, fmt.Sprintf("(%s LIKE ? OR %s LIKE ? OR %s LIKE ? OR %s LIKE ? OR p.product_id LIKE ? OR p.product_number LIKE ?)",
			sqlFold("p.name_bold"), sqlFold("p.name_thin"), sqlFold("p.producer_name"), sqlFold("p.taste")))
		s := "%" + strings.ToLower(f.Search) + "%"
		raw := "%" + f.Search + "%"
		args = append(args, s, s, s, s, raw, raw)
	}
	if cond, condArgs := categoryCondition(f.Categories); cond != "" {
		where = append(where, cond)
		args = append(args, condArgs...)
	}
	if f.MinPrice != nil {
		where = append(where, "p.price >= ?")
		args = append(args, *f.MinPrice)
	}
	if f.MaxPrice != nil {
		where = append(where, "p.price <= ?")
		args = append(args, *f.MaxPrice)
	}
	if f.Name != "" {
		where = append(where, fmt.Sprintf("%s LIKE ?", sqlFold("p.name_bold")))
		args = append(args, "%"+strings.ToLower(f.Name)+"%")
	}
	if f.Producer != "" {
		where = append(where, fmt.Sprintf("%s LIKE ?", sqlFold("p.producer_name")))
		args = append(args, "%"+strings.ToLower(f.Producer)+"%")
	}
	if f.MinAbv != nil {
		where = append(where, "p.alcohol_pct >= ?")
		args = append(args, *f.MinAbv)
	}
	if f.MaxAbv != nil {
		where = append(where, "p.alcohol_pct <= ?")
		args = append(args, *f.MaxAbv)
	}
	if f.MinOnline != nil {
		where = append(where, "p.online_stock >= ?")
		args = append(args, *f.MinOnline)
	}
	if f.MaxOnline != nil {
		where = append(where, "p.online_stock <= ?")
		args = append(args, *f.MaxOnline)
	}
	if len(f.Countries) > 0 {
		placeholders := make([]string, len(f.Countries))
		for i, v := range f.Countries {
			placeholders[i] = "?"
			args = append(args, v)
		}
		where = append(where, "p.country IN ("+strings.Join(placeholders, ",")+")")
	}
	if len(f.Packagings) > 0 {
		placeholders := make([]string, len(f.Packagings))
		for i, v := range f.Packagings {
			placeholders[i] = "?"
			args = append(args, v)
		}
		where = append(where, "p.packaging_level1 IN ("+strings.Join(placeholders, ",")+")")
	}
	if len(f.Volumes) > 0 {
		placeholders := make([]string, len(f.Volumes))
		for i, v := range f.Volumes {
			placeholders[i] = "?"
			args = append(args, v)
		}
		where = append(where, "p.volume_text IN ("+strings.Join(placeholders, ",")+")")
	}
	// Launch dates look like 2027-01-11T00:00:00. An empty one counts as released.
	upcoming := "substr(COALESCE(p.product_launch_date, ''), 1, 10) > date('now', 'localtime')"
	switch f.Release {
	case "available":
		where = append(where, "NOT "+upcoming)
	case "upcoming":
		where = append(where, upcoming)
	}

	return where, args
}

func (db *DB) ListProducts(f ListFilter) ([]ProductWithNote, int, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 50
	}

	where, args := f.conditions()
	where = append(where, "p.unavailable = ''")
	whereClause := "WHERE " + strings.Join(where, " AND ")

	// Count total
	var total int
	countQuery := "SELECT COUNT(*) FROM products p " + whereClause
	if err := db.conn.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	// Sort
	sortCol := "p.name_bold"
	switch f.SortBy {
	case "price":
		sortCol = "p.price"
	case "name":
		sortCol = "p.name_bold"
	case "alcohol":
		sortCol = "p.alcohol_pct"
	case "volume":
		sortCol = "p.volume"
	case "country":
		sortCol = "p.country"
	case "category":
		sortCol = "p.category_level1"
	case "producer":
		sortCol = "p.producer_name"
	case "online":
		sortCol = "p.online_stock"
	case "launch":
		sortCol = "p.product_launch_date"
	}

	sortDir := "ASC"
	if strings.EqualFold(f.SortDir, "desc") {
		sortDir = "DESC"
	}

	orderBy := sortCol + " " + sortDir
	if f.SortBy == "category" {
		orderBy += ", p.category_level2 " + sortDir + ", p.category_level3 " + sortDir
	}
	if f.SortBy == "online" {
		orderBy = "p.online_stock IS NULL, " + orderBy // unknown last either way
	}
	// Tie-breakers keep paging stable when many products share the sort value.
	orderBy += ", p.name_bold, p.product_id"

	offset := (f.Page - 1) * f.PageSize
	query := fmt.Sprintf(`
		SELECT p.product_id, p.product_number, p.name_bold, p.name_thin,
			p.producer_name, p.price, p.volume, p.volume_text, p.alcohol_pct,
			p.country, p.category_level1, p.category_level2, p.category_level3,
			p.assortment_text, p.taste, p.usage, p.is_organic, p.is_news, p.packaging_level1,
			p.assortment, COALESCE(p.product_launch_date, ''), p.restricted_parcel_qty, p.vintage, p.image_url, n.note
		FROM products p
		LEFT JOIN notes n ON p.product_id = n.product_id
		%s
		ORDER BY %s
		LIMIT ? OFFSET ?
	`, whereClause, orderBy)

	queryArgs := append(args, f.PageSize, offset)
	rows, err := db.conn.Query(query, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var products []ProductWithNote
	for rows.Next() {
		var p ProductWithNote
		var categoryLevel3 sql.NullString
		err := rows.Scan(
			&p.ProductID, &p.ProductNumber, &p.ProductNameBold, &p.ProductNameThin,
			&p.ProducerName, &p.Price, &p.Volume, &p.VolumeText, &p.AlcoholPercent,
			&p.Country, &p.CategoryLevel1, &p.CategoryLevel2, &categoryLevel3,
			&p.AssortmentText, &p.Taste, &p.Usage, &p.IsOrganic, &p.IsNews, &p.PackagingLevel1,
			&p.Assortment, &p.ProductLaunchDate, &p.RestrictedParcelQuantity, &p.Vintage, &p.ImageURL, &p.Note,
		)
		p.CategoryLevel3 = categoryLevel3.String
		if err != nil {
			return nil, 0, err
		}
		products = append(products, p)
	}

	return products, total, rows.Err()
}

func (db *DB) GetProduct(id string) (*ProductWithNote, error) {
	var p ProductWithNote
	var categoryLevel3 sql.NullString
	err := db.conn.QueryRow(`
		SELECT p.product_id, p.product_number, p.name_bold, p.name_thin,
			p.producer_name, p.price, p.volume, p.volume_text, p.alcohol_pct,
			p.country, p.category_level1, p.category_level2, p.category_level3,
			p.assortment_text, p.taste, p.usage, p.is_organic, p.is_news, p.packaging_level1,
			p.assortment, COALESCE(p.product_launch_date, ''), p.restricted_parcel_qty, p.vintage, p.image_url, n.note
		FROM products p
		LEFT JOIN notes n ON p.product_id = n.product_id
		WHERE p.product_id = ?
	`, id).Scan(
		&p.ProductID, &p.ProductNumber, &p.ProductNameBold, &p.ProductNameThin,
		&p.ProducerName, &p.Price, &p.Volume, &p.VolumeText, &p.AlcoholPercent,
		&p.Country, &p.CategoryLevel1, &p.CategoryLevel2, &categoryLevel3,
		&p.AssortmentText, &p.Taste, &p.Usage, &p.IsOrganic, &p.IsNews, &p.PackagingLevel1,
		&p.Assortment, &p.ProductLaunchDate, &p.RestrictedParcelQuantity, &p.Vintage, &p.ImageURL, &p.Note,
	)
	if err != nil {
		return nil, err
	}
	p.CategoryLevel3 = categoryLevel3.String
	return &p, nil
}

func (db *DB) GetProductByNumber(number string) (*ProductWithNote, error) {
	var p ProductWithNote
	var categoryLevel3 sql.NullString
	err := db.conn.QueryRow(`
		SELECT p.product_id, p.product_number, p.name_bold, p.name_thin,
			p.producer_name, p.price, p.volume, p.volume_text, p.alcohol_pct,
			p.country, p.category_level1, p.category_level2, p.category_level3,
			p.assortment_text, p.taste, p.usage, p.is_organic, p.is_news, p.packaging_level1,
			p.assortment, COALESCE(p.product_launch_date, ''), p.restricted_parcel_qty, p.vintage, p.image_url, n.note
		FROM products p
		LEFT JOIN notes n ON p.product_id = n.product_id
		WHERE p.product_number = ?
	`, number).Scan(
		&p.ProductID, &p.ProductNumber, &p.ProductNameBold, &p.ProductNameThin,
		&p.ProducerName, &p.Price, &p.Volume, &p.VolumeText, &p.AlcoholPercent,
		&p.Country, &p.CategoryLevel1, &p.CategoryLevel2, &categoryLevel3,
		&p.AssortmentText, &p.Taste, &p.Usage, &p.IsOrganic, &p.IsNews, &p.PackagingLevel1,
		&p.Assortment, &p.ProductLaunchDate, &p.RestrictedParcelQuantity, &p.Vintage, &p.ImageURL, &p.Note,
	)
	if err != nil {
		return nil, err
	}
	p.CategoryLevel3 = categoryLevel3.String
	return &p, nil
}

func (db *DB) DistinctValues(column string) ([]string, error) {
	allowed := map[string]string{
		"country":   "country",
		"packaging": "packaging_level1",
		"volume":    "volume_text",
		// Full category path, see CategoryPathSep. NULL (skipped) without a level 1.
		"category": fmt.Sprintf("NULLIF(category_level1, '') || '%[1]s' || COALESCE(category_level2, '') || '%[1]s' || COALESCE(category_level3, '')", CategoryPathSep),
	}
	col, ok := allowed[column]
	if !ok {
		return nil, fmt.Errorf("invalid column: %s", column)
	}
	rows, err := db.conn.Query(
		fmt.Sprintf("SELECT DISTINCT %[1]s AS v FROM products WHERE %[1]s != '' AND unavailable = '' ORDER BY v", col),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	vals := []string{} // non-nil so an empty database encodes as [] and not null
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	return vals, rows.Err()
}

// SaveOnlineStock stores freshly looked up online stock, by product ID.
func (db *DB) SaveOnlineStock(stock map[string]systembolaget.OnlineStock) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, s := range stock {
		if _, err := tx.Exec("UPDATE products SET online_stock = ? WHERE product_id = ?", s.Quantity(), id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ProductsNotIn returns the stored products matching f that are missing from
// onSale. Products added by hand are left out, as they need not exist at
// Systembolaget.
func (db *DB) ProductsNotIn(f ListFilter, onSale map[string]bool) ([]systembolaget.ProductRef, error) {
	where, args := f.conditions()
	where = append(where,
		"p.product_number != ''",
		"p.product_id NOT LIKE 'manual-%'",
		"p.product_id NOT IN (SELECT detail FROM audit_log WHERE action = 'create_product')",
	)
	rows, err := db.conn.Query("SELECT p.product_id, p.product_number FROM products p WHERE "+strings.Join(where, " AND "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var missing []systembolaget.ProductRef
	for rows.Next() {
		var r systembolaget.ProductRef
		if err := rows.Scan(&r.ID, &r.Number); err != nil {
			return nil, err
		}
		if !onSale[r.ID] {
			missing = append(missing, r)
		}
	}
	return missing, rows.Err()
}

// KnownOnSale returns up to n stored products that are in onSale.
func (db *DB) KnownOnSale(onSale map[string]bool, n int) ([]systembolaget.ProductRef, error) {
	var known []systembolaget.ProductRef
	for id := range onSale {
		if len(known) == n {
			break
		}
		r := systembolaget.ProductRef{ID: id}
		err := db.conn.QueryRow("SELECT product_number FROM products WHERE product_id = ?", id).Scan(&r.Number)
		if err == sql.ErrNoRows {
			continue // on sale, but not something we store
		}
		if err != nil {
			return nil, err
		}
		known = append(known, r)
	}
	return known, nil
}

// ApplyStatuses deletes the products that aren't on sale, except those something
// still refers to (a list, event, roll game, comment or note): they are marked
// as unavailable instead. Products on sale have that mark cleared.
func (db *DB) ApplyStatuses(products map[systembolaget.Status][]systembolaget.ProductRef) (removed, kept int, err error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	var remove []systembolaget.ProductRef
	for status, refs := range products {
		for _, r := range refs {
			if _, err := tx.Exec("UPDATE products SET unavailable = ? WHERE product_id = ?", string(status), r.ID); err != nil {
				return 0, 0, err
			}
		}
		if status != systembolaget.OnSale {
			remove = append(remove, refs...)
		}
	}

	// Ask the schema what refers to products, so no table can be forgotten
	// (older databases also have basket_items).
	rows, err := tx.Query(`
		SELECT m.name, fk."from"
		FROM sqlite_master m, pragma_foreign_key_list(m.name) fk
		WHERE m.type = 'table' AND fk."table" = 'products'
	`)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	unused := "DELETE FROM products WHERE product_id = ?"
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return 0, 0, err
		}
		unused += fmt.Sprintf(` AND NOT EXISTS (SELECT 1 FROM "%s" r WHERE r."%s" = products.product_id)`, table, column)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	for _, r := range remove {
		res, err := tx.Exec(unused, r.ID)
		if err != nil {
			return 0, 0, fmt.Errorf("removing product %s: %w", r.ID, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			removed++
		} else {
			kept++
		}
	}
	return removed, kept, tx.Commit()
}

func (db *DB) DeleteProduct(id string) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, table := range []string{
		"notes", "comments", "shared_list_items",
		"event_beers", "roll_pool",
	} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE product_id = ?", id); err != nil {
			return fmt.Errorf("clearing %s: %w", table, err)
		}
	}

	res, err := tx.Exec("DELETE FROM products WHERE product_id = ?", id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("product not found")
	}
	return tx.Commit()
}

func (db *DB) DeleteAllProducts() (int64, error) {
	tx, err := db.conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	// Delete from all tables that reference products
	for _, table := range []string{
		"notes", "comments", "shared_list_items",
		"event_beers", "roll_pool",
	} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			return 0, fmt.Errorf("clearing %s: %w", table, err)
		}
	}

	res, err := tx.Exec("DELETE FROM products")
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
