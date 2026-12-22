package systembolaget

type Config struct {
	APIKey  string        `json:"api_key"`
	Printer PrinterConfig `json:"printer"`
}

type PrinterConfig struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type ProductImage struct {
	ImageURL string `json:"imageUrl"`
	FileType string `json:"fileType"`
}

type Product struct {
	ProductID       string  `json:"productId"`
	ProductNumber   string  `json:"productNumber"`
	ProductNameBold string  `json:"productNameBold"`
	ProductNameThin *string `json:"productNameThin"`
	ProducerName    string  `json:"producerName"`
	Price           float64 `json:"price"`
	Volume          float64 `json:"volume"`
	VolumeText      string  `json:"volumeText"`
	AlcoholPercent  float64 `json:"alcoholPercentage"`
	Country         string  `json:"country"`
	CategoryLevel1  string  `json:"categoryLevel1"`
	CategoryLevel2  string  `json:"categoryLevel2"`
	CategoryLevel3  string  `json:"categoryLevel3"`
	AssortmentText  string  `json:"assortmentText"`
	Taste           string  `json:"taste"`
	Usage           string  `json:"usage"`
	IsOrganic              bool    `json:"isOrganic"`
	IsNews                 bool    `json:"isNews"`
	IsDiscontinued         bool    `json:"isDiscontinued"`
	IsCompletelyOutOfStock bool    `json:"isCompletelyOutOfStock"`
	IsTemporaryOutOfStock  bool    `json:"isTemporaryOutOfStock"`
	PackagingLevel1        string  `json:"packagingLevel1"`
	Assortment             string  `json:"assortment"`
	ProductLaunchDate      string  `json:"productLaunchDate"`
	IsRegionalRestricted      bool    `json:"isRegionalRestricted"`
	RestrictedParcelQuantity int     `json:"restrictedParcelQuantity"`
	Vintage                  *string `json:"vintage"`
	ImageURL                 string  `json:"imageUrl,omitempty"`
	OnlineStock              *int    `json:"onlineStock,omitempty"` // see OnlineStock.Quantity
}

type RawProduct struct {
	Product
	Images []ProductImage `json:"images"`
}

type SearchResponse struct {
	Metadata struct {
		DocCount   int `json:"docCount"`
		NextPage   int `json:"nextPage"`
		TotalPages int `json:"totalPages"`
	} `json:"metadata"`
	Products []RawProduct   `json:"products"`
	Filters  []SearchFilter `json:"filters"`
}

// SearchFilter is a facet: the values a search can be narrowed by. Category
// levels are nested, each level being the Child of the one above.
type SearchFilter struct {
	Name            string `json:"name"`
	SearchModifiers []struct {
		Value string `json:"value"`
	} `json:"searchModifiers"`
	Child *SearchFilter `json:"child"`
}

// FilterOptions lists the exact values Systembolaget accepts, keyed by the
// flag names in ParamMappings (e.g. "forpackning" -> ["Burk", "Glasflaska"]).
type FilterOptions map[string][]string
