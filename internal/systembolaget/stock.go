package systembolaget

import (
	"errors"
	"maps"
	"net/http"
	"sync"
	"time"
)

// OnlineStock is what Systembolaget's shopping cart says about a product.
type OnlineStock struct {
	// Stock is how many can be ordered online. Nil when there is no number,
	// as for products sent from the supplier.
	Stock *int `json:"stock"`
	// Reason is why the product can't be ordered online, empty if it can:
	// NotSaleStarted, TemporaryOutOfStock, OrderStockBalanceZero,
	// OutOfStockOnline, ...
	Reason       string `json:"reason"`
	FromSupplier bool   `json:"fromSupplier"`
}

// Quantity is how many can be ordered online: 0 if it can't be ordered at all,
// nil if that isn't known.
func (s OnlineStock) Quantity() *int {
	if s.Reason != "" {
		return new(int)
	}
	return s.Stock
}

const (
	stockBatchSize = 20
	stockMaxAge    = 5 * time.Minute

	// The cart only gives stock for a chosen delivery, here to a store. Which
	// one makes no difference: the online stock is shared.
	stockStoreID = "0102"
)

// StockCache looks up online stock, remembering answers for a few minutes.
type StockCache struct {
	mu      sync.Mutex
	entries map[string]stockEntry // by product number
}

type stockEntry struct {
	productID string // empty if there is no answer for the product
	stock     OnlineStock
	fetched   time.Time
}

// Get returns the online stock by product ID. Products that Systembolaget
// doesn't know, or whose lookup failed, are missing. An error is returned only
// if there is nothing to show at all.
func (c *StockCache) Get(apiKey string, numbers []string) (map[string]OnlineStock, error) {
	result := map[string]OnlineStock{}
	var missing []string

	c.mu.Lock()
	for number, e := range c.entries {
		if time.Since(e.fetched) > stockMaxAge {
			delete(c.entries, number)
		}
	}
	for _, number := range numbers {
		if e, ok := c.entries[number]; !ok {
			missing = append(missing, number)
		} else if e.productID != "" {
			result[e.productID] = e.stock
		}
	}
	c.mu.Unlock()

	var lastErr error
	inParallel(batchCount(len(missing)), func(i int) {
		batch := missing[i*stockBatchSize : min((i+1)*stockBatchSize, len(missing))]
		fetched, err := fetchStockBatch(apiKey, batch)

		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil {
			lastErr = err
			return
		}
		if c.entries == nil {
			c.entries = map[string]stockEntry{}
		}
		for number, e := range fetched {
			c.entries[number] = e
			if e.productID != "" {
				result[e.productID] = e.stock
			}
		}
	})
	if len(result) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return result, nil
}

// batchCount is how many batches n products make.
func batchCount(n int) int {
	return (n + stockBatchSize - 1) / stockBatchSize
}

// fetchStockBatch fetches a batch, isolating products that can't be looked up.
// A few make the API answer a whole batch with status 500, so such a batch is
// halved until only the culprit is left, which gets an empty entry.
func fetchStockBatch(apiKey string, numbers []string) (map[string]stockEntry, error) {
	entries, err := fetchOnlineStock(apiKey, numbers)
	var status statusError
	if !errors.As(err, &status) || status != http.StatusInternalServerError {
		return entries, err
	}
	if len(numbers) == 1 {
		return map[string]stockEntry{numbers[0]: {fetched: time.Now()}}, nil
	}

	entries = map[string]stockEntry{}
	half := len(numbers) / 2
	for _, part := range [][]string{numbers[:half], numbers[half:]} {
		fetched, err := fetchStockBatch(apiKey, part)
		if err != nil {
			return nil, err
		}
		maps.Copy(entries, fetched)
	}
	return entries, nil
}

// fetchOnlineStock asks for the contents of a cart holding one of each product.
// This only describes the cart. Nothing is reserved until an order is placed.
func fetchOnlineStock(apiKey string, numbers []string) (map[string]stockEntry, error) {
	type item struct {
		ProductNumber string `json:"productNumber"`
		Quantity      int    `json:"quantity"`
	}
	cart := struct {
		StoreID  string `json:"storeId"`
		Products []item `json:"products"`
	}{StoreID: stockStoreID}
	for _, n := range numbers {
		cart.Products = append(cart.Products, item{n, 1})
	}

	var res struct {
		BasketItems []struct {
			ProductID      string `json:"productId"`
			ProductNumber  string `json:"productNumber"`
			Stock          *int   `json:"stock"`
			Reason         string `json:"reason"`
			IsBsAssortment bool   `json:"isBsAssortment"`
		} `json:"basketItems"`
	}
	if err := postJSON(apiKey, apiRoot+"/basket/store", cart, &res); err != nil {
		return nil, err
	}

	entries := map[string]stockEntry{}
	for _, n := range numbers {
		entries[n] = stockEntry{fetched: time.Now()} // unknown unless answered below
	}
	for _, p := range res.BasketItems {
		if p.ProductID == "" {
			continue
		}
		s := OnlineStock{Stock: p.Stock, Reason: p.Reason, FromSupplier: p.IsBsAssortment && p.Reason == ""}
		entries[p.ProductNumber] = stockEntry{p.ProductID, s, time.Now()}
	}
	return entries, nil
}
