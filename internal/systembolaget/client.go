package systembolaget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	apiRoot          = "https://api-extern.systembolaget.se/sb-api-ecommerce/v1"
	APIBaseURL       = apiRoot + "/productsearch/search"
	SystembolagetURL = "https://www.systembolaget.se"
)

var (
	// Site-relative paths only: the key never lives in third-party scripts.
	scriptPathRegex = regexp.MustCompile(`<script[^>]*\ssrc="(/[^/"][^"]*\.js)"`)
	apiTokenRegex   = regexp.MustCompile(`NEXT_PUBLIC_API_KEY_APIM:"([^"]+)"`)
)

func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("invalid %s: %w", path, err)
	}
	if cfg.APIKey == "" {
		return Config{}, fmt.Errorf("api_key is empty in %s", path)
	}
	return cfg, nil
}

// LoadPrinterConfig reads only the printer section from config.json, ignoring
// whether api_key is set. Returns a zero-value PrinterConfig if the file is
// missing or unparseable.
func LoadPrinterConfig(path string) PrinterConfig {
	data, err := os.ReadFile(path)
	if err != nil {
		return PrinterConfig{}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return PrinterConfig{}
	}
	return cfg.Printer
}

func SaveConfig(path string, cfg Config) error {
	existing := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &existing)
	}
	existing["api_key"] = cfg.APIKey

	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0600)
}

// FetchAPIKey extracts the public API key that systembolaget.se inlines in its
// frontend JavaScript. Bundle names are content hashes that change on every
// deploy, so every script the homepage references is searched for the key.
func FetchAPIKey() (string, error) {
	client := &http.Client{Timeout: 20 * time.Second}

	fmt.Fprintf(os.Stderr, "Fetching %s...\n", SystembolagetURL)
	body, err := fetchBody(client, SystembolagetURL)
	if err != nil {
		return "", fmt.Errorf("failed to fetch homepage: %w", err)
	}

	scripts := scriptPathRegex.FindAllSubmatch(body, -1)
	if len(scripts) == 0 {
		return "", fmt.Errorf("could not find any script bundles in homepage HTML")
	}

	var lastErr error
	for _, m := range scripts {
		js, err := fetchBody(client, SystembolagetURL+string(m[1]))
		if err != nil {
			lastErr = err
			continue
		}
		if key := apiTokenRegex.FindSubmatch(js); key != nil {
			return string(key[1]), nil
		}
	}

	if lastErr != nil {
		return "", fmt.Errorf("could not find NEXT_PUBLIC_API_KEY_APIM in %d script bundles (some failed to load: %w)", len(scripts), lastErr)
	}
	return "", fmt.Errorf("could not find NEXT_PUBLIC_API_KEY_APIM in %d script bundles", len(scripts))
}

func fetchBody(client *http.Client, u string) ([]byte, error) {
	resp, err := client.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned status %d", u, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// apiClient has a timeout so one stuck request can't hang a whole sync.
var apiClient = &http.Client{Timeout: 30 * time.Second}

// ProgressFunc is called after each page is fetched.
type ProgressFunc func(page, totalPages, totalProducts int)

// fetchWorkers is how many requests run at once against Systembolaget.
const fetchWorkers = 4

// inParallel calls fn(0..n-1) from a few goroutines and waits for them all.
func inParallel(n int, fn func(i int)) {
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(n, fetchWorkers) {
		wg.Go(func() {
			for i := range next {
				fn(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}

// FetchAll returns the products matching the query, minus those that can't be
// bought normally (out of stock, regional, discontinued, ...), and the
// IDs of all products that passed those checks. The latter can be more, as
// products differing only in ID are merged in the former.
//
// check reports on the availability lookups that follow the search itself.
func FetchAll(apiKey string, query url.Values, progress ProgressFunc, check func(done, total int)) ([]Product, map[string]bool, error) {
	raw, err := fetchAllRaw(apiKey, query, progress)
	if err != nil {
		return nil, nil, err
	}

	var candidates []Product
	for _, rp := range raw {
		if rp.IsRegionalRestricted || rp.IsDiscontinued || rp.IsCompletelyOutOfStock || rp.IsTemporaryOutOfStock || rp.RestrictedParcelQuantity > 0 {
			continue
		}
		p := rp.Product
		if len(rp.Images) > 0 {
			img := rp.Images[0]
			p.ImageURL = img.ImageURL + "_400." + img.FileType
		}
		candidates = append(candidates, p)
	}

	// Before merging below, or an unavailable product could replace a live one.
	all := checkAvailability(apiKey, candidates, check)
	onSale := make(map[string]bool, len(all))
	for _, p := range all {
		onSale[p.ProductID] = true
	}

	// Deduplicate by name + volume so different package sizes of the same beer
	// are both kept. Keep the newest launch date on collision.
	seen := make(map[string]int) // name+volume key -> index in deduped
	var deduped []Product
	for _, p := range all {
		thin := ""
		if p.ProductNameThin != nil {
			thin = *p.ProductNameThin
		}
		key := fmt.Sprintf("%s\x00%s\x00%g", p.ProductNameBold, thin, p.Volume)
		if idx, ok := seen[key]; ok {
			if p.ProductLaunchDate > deduped[idx].ProductLaunchDate {
				deduped[idx] = p
			}
		} else {
			seen[key] = len(deduped)
			deduped = append(deduped, p)
		}
	}

	return deduped, onSale, nil
}

// checkAvailability removes products that can't be bought and fills in the
// online stock of the others. Products whose status can't be fetched are kept.
func checkAvailability(apiKey string, products []Product, progress func(done, total int)) []Product {
	var (
		mu      sync.Mutex
		done    int
		failed  int
		lastErr error
		drop    = make([]bool, len(products))
	)
	inParallel(batchCount(len(products)), func(b int) {
		start := b * stockBatchSize
		batch := products[start:min(start+stockBatchSize, len(products))]
		numbers := make([]string, len(batch))
		for i, p := range batch {
			numbers[i] = p.ProductNumber
		}
		// On failure every product is checked on its own below.
		stock, _ := fetchStockBatch(apiKey, numbers)

		for i := range batch {
			p := &batch[i]
			entry := stock[p.ProductNumber]
			known := entry.productID == p.ProductID
			if known {
				p.OnlineStock = entry.stock.Quantity()
			}
			// The cart is only trusted to say that a product can be bought. It
			// also turns down products that some stores still sell.
			status, err := OnSale, error(nil)
			if !known || entry.stock.Reason != "" && entry.stock.Reason != "NotSaleStarted" {
				status, err = FetchStatus(apiKey, ProductRef{p.ProductID, p.ProductNumber})
			}

			mu.Lock()
			drop[start+i] = err == nil && status != OnSale
			if err != nil {
				failed++
				lastErr = err
			}
			done++
			if progress != nil {
				progress(done, len(products))
			}
			mu.Unlock()
		}
	})
	if failed > 0 {
		fmt.Fprintf(os.Stderr, "availability check failed for %d of %d products, keeping them: %v\n", failed, len(products), lastErr)
	}

	var kept []Product
	for i, p := range products {
		if !drop[i] {
			kept = append(kept, p)
		}
	}
	return kept
}

// FetchStatus reports whether a product can be bought. The search doesn't tell:
// it returns discontinued and sold out products as normal ones, with
// isDiscontinued and the stock flags all false.
func FetchStatus(apiKey string, ref ProductRef) (Status, error) {
	var online struct {
		AvailabilityState struct {
			State string `json:"state"`
		} `json:"availabilityState"`
	}
	if err := getJSON(apiKey, apiRoot+"/stockbalance/onlineavailability/product/"+url.PathEscape(ref.ID), &online); err != nil {
		return "", err
	}
	switch online.AvailabilityState.State {
	case "":
		return "", errors.New("no availability state in response")
	case "OutOfStock": // "Varan har utgått online"
		return Discontinued, nil
	case "StoreOnlyProduct": // "Lokal vara, säljs bara i butiker nära producenten"
		return LocalOnly, nil
	case "TemporaryOutOfStock": // "Tillfälligt slut online", but stores may have it
		var product struct {
			ProductID string `json:"productId"`
			Stores    *int   `json:"availableNumberOfStores"`
		}
		if err := getJSON(apiKey, apiRoot+"/product/productNumber/"+url.PathEscape(ref.Number), &product); err != nil {
			return "", err
		}
		if product.ProductID != ref.ID || product.Stores == nil {
			return "", errors.New("number of stores unknown")
		}
		if *product.Stores == 0 {
			return SoldOut, nil
		}
	}
	return OnSale, nil
}

// fetchAllRaw pages through every result of a query.
//
// Pages overlap where products tie in the sort order, so a single pass repeats
// some products and misses others. Reading the list from both ends fills the
// gaps. It also doubles how far we reach, as the API stops at about 10,000
// products per search. A query too big even for that is split by category.
func fetchAllRaw(apiKey string, query url.Values, progress ProgressFunc) ([]RawProduct, error) {
	type search struct {
		query           url.Values
		pages, docCount int
	}
	prepare := func(q url.Values) (search, SearchResponse, error) {
		_, sr, err := FetchRaw(apiKey, q)
		return search{q, sr.Metadata.TotalPages, sr.Metadata.DocCount}, sr, err
	}

	whole, sr, err := prepare(query)
	if err != nil {
		return nil, err
	}
	searches := []search{whole}
	pageSize := len(sr.Products)
	if whole.docCount > 2*whole.pages*pageSize && query.Get("categoryLevel1") == "" {
		searches = nil
		for _, category := range facetValues(sr)["categorylevel1"] {
			q := maps.Clone(query)
			q.Set("categoryLevel1", category)
			part, _, err := prepare(q)
			if err != nil {
				return nil, err
			}
			searches = append(searches, part)
		}
	}

	var (
		mu         sync.Mutex
		firstErr   error
		found      []RawProduct
		added      = map[string]bool{} // IDs in found
		seen       = map[string]bool{} // also counts pages still being read
		done       int
		totalPages int
	)
	for _, s := range searches {
		totalPages += 2 * s.pages
	}

	for _, s := range searches {
		before := len(found)
		complete := func() bool { return len(found)-before >= s.docCount }

		for _, reverse := range []bool{false, true} {
			q := maps.Clone(s.query)
			if q.Get("sortBy") == "" {
				q.Set("sortBy", "Name")
			}
			descending := strings.EqualFold(q.Get("sortDirection"), "Descending")
			if descending != reverse {
				q.Set("sortDirection", "Descending")
			} else {
				q.Set("sortDirection", "Ascending")
			}

			pages := make([][]RawProduct, s.pages)
			inParallel(s.pages, func(i int) {
				mu.Lock()
				stop := firstErr != nil
				mu.Unlock()
				if stop {
					return
				}

				pq := maps.Clone(q)
				pq.Set("page", strconv.Itoa(i+1))
				products, _, err := FetchRaw(apiKey, pq)

				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("page %d: %w", i+1, err)
					}
					return
				}
				pages[i] = products
				for _, p := range products {
					seen[p.ProductID] = true
				}
				done++
				if progress != nil {
					progress(done, totalPages, len(seen))
				}
			})
			if firstErr != nil {
				return nil, firstErr
			}

			for _, page := range pages {
				for _, p := range page {
					if !added[p.ProductID] {
						added[p.ProductID] = true
						found = append(found, p)
					}
				}
			}
			if complete() {
				if !reverse {
					totalPages -= s.pages // no second pass needed
				}
				break
			}
		}
	}
	return found, nil
}

// ProductRef identifies a stored product.
type ProductRef struct {
	ID     string
	Number string
}

// Status is whether a stored product can still be bought.
type Status string

const (
	OnSale       Status = ""
	Discontinued Status = "discontinued" // no longer sold, or discontinued online
	LocalOnly    Status = "local"        // only sold in stores near the producer
	SoldOut      Status = "soldout"      // out of stock online and not in any store
)

// LookupStatuses looks each product up by number and groups them by status.
// Products whose lookup fails are left out.
//
// known are products certain to be on sale. If the lookup says otherwise, it
// isn't working and nothing it says can be trusted, so an error is returned.
func LookupStatuses(apiKey string, products, known []ProductRef, progress func(done, total int)) (map[Status][]ProductRef, error) {
	if len(known) == 0 {
		return nil, errors.New("no known product to verify the lookup with")
	}
	for _, p := range known {
		status, err := lookupStatus(apiKey, p)
		if err != nil {
			return nil, err
		}
		if status != OnSale {
			return nil, fmt.Errorf("lookup did not find product %s, which is on sale", p.Number)
		}
	}

	var mu sync.Mutex
	done := 0
	byStatus := map[Status][]ProductRef{}
	inParallel(len(products), func(i int) {
		status, err := lookupStatus(apiKey, products[i])

		mu.Lock()
		defer mu.Unlock()
		done++
		if err == nil {
			byStatus[status] = append(byStatus[status], products[i])
		}
		if progress != nil {
			progress(done, len(products))
		}
	})
	return byStatus, nil
}

func lookupStatus(apiKey string, ref ProductRef) (Status, error) {
	q := url.Values{"size": {"30"}, "textQuery": {ref.Number}}
	products, _, err := FetchRaw(apiKey, q)
	if err != nil {
		return "", err
	}
	for _, p := range products {
		// Compare IDs: numbers of discontinued products are reused for new ones.
		if p.ProductID == ref.ID && !p.IsDiscontinued {
			return FetchStatus(apiKey, ref)
		}
	}
	return Discontinued, nil // the search leaves out discontinued products
}

// FetchRaw hits the Systembolaget API once with the given query and returns
// the raw RawProduct entries plus the response metadata. No client-side
// filtering or dedup is applied. Intended for debugging sync misses.
func FetchRaw(apiKey string, query url.Values) ([]RawProduct, SearchResponse, error) {
	var sr SearchResponse
	if err := getJSON(apiKey, APIBaseURL+"?"+query.Encode(), &sr); err != nil {
		return nil, SearchResponse{}, err
	}
	return sr.Products, sr, nil
}

// getJSON fetches a Systembolaget API URL and decodes the response into out.
func getJSON(apiKey, u string, out any) error {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	return doJSON(apiKey, req, out)
}

func postJSON(apiKey, u string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", u, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return doJSON(apiKey, req, out)
}

// statusError is an unexpected HTTP status from the API.
type statusError int

func (e statusError) Error() string {
	return fmt.Sprintf("API returned status %d", int(e))
}

func doJSON(apiKey string, req *http.Request, out any) error {
	req.Header.Set("Ocp-Apim-Subscription-Key", apiKey)
	req.Header.Set("Origin", SystembolagetURL)
	req.Header.Set("Accept", "application/json")

	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("API key invalid or expired")
	}
	if resp.StatusCode != http.StatusOK {
		return statusError(resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode failed: %w", err)
	}
	return nil
}

// FetchFilterOptions returns the values each filter in ParamMappings can take
// for the given query, taken from the facets of a live search.
func FetchFilterOptions(apiKey string, query url.Values) (FilterOptions, error) {
	_, sr, err := FetchRaw(apiKey, query)
	if err != nil {
		return nil, err
	}

	facets := facetValues(sr)
	opts := FilterOptions{}
	for _, m := range ParamMappings {
		if values, ok := facets[strings.ToLower(m.APIParam)]; ok {
			opts[m.Flag] = values
		}
	}
	return opts, nil
}

// facetValues returns the values of each facet, keyed by lowercase API name.
func facetValues(sr SearchResponse) map[string][]string {
	facets := map[string][]string{}
	for i := range sr.Filters {
		for f := &sr.Filters[i]; f != nil; f = f.Child {
			values := make([]string, 0, len(f.SearchModifiers))
			for _, m := range f.SearchModifiers {
				values = append(values, m.Value)
			}
			facets[strings.ToLower(f.Name)] = values
		}
	}
	return facets
}
