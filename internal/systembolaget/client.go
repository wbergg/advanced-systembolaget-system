package systembolaget

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	APIBaseURL       = "https://api-extern.systembolaget.se/sb-api-ecommerce/v1/productsearch/search"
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

// ProgressFunc is called after each page is fetched.
type ProgressFunc func(page, totalPages, totalProducts int)

func FetchAll(apiKey string, query url.Values, progress ProgressFunc) ([]Product, error) {
	var all []Product
	page := 1

	for {
		query.Set("page", strconv.Itoa(page))

		u := APIBaseURL + "?" + query.Encode()

		req, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Ocp-Apim-Subscription-Key", apiKey)
		req.Header.Set("Origin", SystembolagetURL)
		req.Header.Set("Accept", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("request failed (page %d): %w", page, err)
		}

		if resp.StatusCode == http.StatusUnauthorized {
			resp.Body.Close()
			return nil, fmt.Errorf("API key invalid or expired")
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("API returned status %d on page %d", resp.StatusCode, page)
		}

		var sr SearchResponse
		if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("failed to decode response (page %d): %w", page, err)
		}
		resp.Body.Close()

		for _, rp := range sr.Products {
			if rp.IsRegionalRestricted || rp.IsDiscontinued || rp.IsCompletelyOutOfStock || rp.IsTemporaryOutOfStock || rp.RestrictedParcelQuantity > 0 {
				continue
			}
			p := rp.Product
			if len(rp.Images) > 0 {
				img := rp.Images[0]
				p.ImageURL = img.ImageURL + "_400." + img.FileType
			}
			all = append(all, p)
		}

		if progress != nil {
			progress(page, sr.Metadata.TotalPages, len(all))
		}

		if sr.Metadata.NextPage == -1 || sr.Metadata.NextPage <= page {
			break
		}
		page = sr.Metadata.NextPage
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

	return deduped, nil
}

// FetchRaw hits the Systembolaget API once with the given query and returns
// the raw RawProduct entries plus the response metadata. No client-side
// filtering or dedup is applied. Intended for debugging sync misses.
func FetchRaw(apiKey string, query url.Values) ([]RawProduct, SearchResponse, error) {
	u := APIBaseURL + "?" + query.Encode()

	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, SearchResponse{}, err
	}
	req.Header.Set("Ocp-Apim-Subscription-Key", apiKey)
	req.Header.Set("Origin", SystembolagetURL)
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, SearchResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, SearchResponse{}, fmt.Errorf("API key invalid or expired")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, SearchResponse{}, fmt.Errorf("API returned status %d", resp.StatusCode)
	}

	var sr SearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, SearchResponse{}, fmt.Errorf("decode failed: %w", err)
	}
	return sr.Products, sr, nil
}

// FetchFilterOptions returns the values each filter in ParamMappings can take
// for the given query, taken from the facets of a live search.
func FetchFilterOptions(apiKey string, query url.Values) (FilterOptions, error) {
	_, sr, err := FetchRaw(apiKey, query)
	if err != nil {
		return nil, err
	}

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

	opts := FilterOptions{}
	for _, m := range ParamMappings {
		if values, ok := facets[strings.ToLower(m.APIParam)]; ok {
			opts[m.Flag] = values
		}
	}
	return opts, nil
}
