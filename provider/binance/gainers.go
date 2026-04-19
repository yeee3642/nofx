package binance

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	ticker24hrURL  = "https://api.binance.com/api/v3/ticker/24hr"
	gainersTimeout = 8 * time.Second
	minVolUSDT     = 5_000_000.0 // minimum 5M USDT 24h volume to filter noise
)

// GainerItem represents a single top-gainer coin from Binance
type GainerItem struct {
	Symbol             string  `json:"symbol"`
	PriceChangePercent float64 `json:"price_change_pct"`
	LastPrice          float64 `json:"last_price"`
	Volume24hUSDT      float64 `json:"volume_24h_usdt"`
}

type rawTicker struct {
	Symbol             string  `json:"symbol"`
	PriceChangePercent float64 `json:"priceChangePercent,string"`
	LastPrice          float64 `json:"lastPrice,string"`
	QuoteVolume        float64 `json:"quoteVolume,string"`
}

// GetTopGainers fetches the top N USDT-perpetual gainers from Binance 24hr ticker.
// Only USDT pairs are considered. Stablecoins, leveraged tokens and low-volume pairs are filtered.
func GetTopGainers(n int) ([]GainerItem, error) {
	if n <= 0 {
		n = 10
	}
	if n > 50 {
		n = 50
	}

	client := &http.Client{Timeout: gainersTimeout}
	resp, err := client.Get(ticker24hrURL)
	if err != nil {
		return nil, fmt.Errorf("binance gainers: http request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("binance gainers: read body: %w", err)
	}

	var tickers []rawTicker
	if err := json.Unmarshal(body, &tickers); err != nil {
		return nil, fmt.Errorf("binance gainers: parse response: %w", err)
	}

	var filtered []GainerItem
	for _, t := range tickers {
		if !isValidGainerSymbol(t.Symbol) {
			continue
		}
		if t.QuoteVolume < minVolUSDT {
			continue
		}
		filtered = append(filtered, GainerItem{
			Symbol:             t.Symbol,
			PriceChangePercent: t.PriceChangePercent,
			LastPrice:          t.LastPrice,
			Volume24hUSDT:      t.QuoteVolume,
		})
	}

	// Sort descending by price change percent
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].PriceChangePercent > filtered[j].PriceChangePercent
	})

	if len(filtered) > n {
		filtered = filtered[:n]
	}
	return filtered, nil
}

// GetTopLosers returns the top N biggest losers (most negative price change).
func GetTopLosers(n int) ([]GainerItem, error) {
	if n <= 0 {
		n = 10
	}

	client := &http.Client{Timeout: gainersTimeout}
	resp, err := client.Get(ticker24hrURL)
	if err != nil {
		return nil, fmt.Errorf("binance losers: http request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("binance losers: read body: %w", err)
	}

	var tickers []rawTicker
	if err := json.Unmarshal(body, &tickers); err != nil {
		return nil, fmt.Errorf("binance losers: parse response: %w", err)
	}

	var filtered []GainerItem
	for _, t := range tickers {
		if !isValidGainerSymbol(t.Symbol) {
			continue
		}
		if t.QuoteVolume < minVolUSDT {
			continue
		}
		filtered = append(filtered, GainerItem{
			Symbol:             t.Symbol,
			PriceChangePercent: t.PriceChangePercent,
			LastPrice:          t.LastPrice,
			Volume24hUSDT:      t.QuoteVolume,
		})
	}

	// Sort ascending (most negative first)
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].PriceChangePercent < filtered[j].PriceChangePercent
	})

	if len(filtered) > n {
		filtered = filtered[:n]
	}
	return filtered, nil
}

// GainerSymbols extracts just the symbol names from a GainerItem slice.
func GainerSymbols(items []GainerItem) []string {
	symbols := make([]string, len(items))
	for i, item := range items {
		symbols[i] = item.Symbol
	}
	return symbols
}

// FormatGainersForAI returns a compact text summary of top gainers/losers for AI prompts.
func FormatGainersForAI(gainers, losers []GainerItem, lang string) string {
	if len(gainers) == 0 && len(losers) == 0 {
		return ""
	}
	var sb strings.Builder
	if lang == "zh" {
		sb.WriteString("## 币安24小时涨跌幅榜\n")
	} else {
		sb.WriteString("## Binance 24h Top Movers\n")
	}

	if len(gainers) > 0 {
		if lang == "zh" {
			sb.WriteString("### 涨幅榜 (Top Gainers)\n")
		} else {
			sb.WriteString("### Top Gainers\n")
		}
		for i, g := range gainers {
			sb.WriteString(fmt.Sprintf("%d. %s %+.2f%% @ %.4f (Vol: %.1fM USDT)\n",
				i+1, g.Symbol, g.PriceChangePercent, g.LastPrice, g.Volume24hUSDT/1_000_000))
		}
		sb.WriteString("\n")
	}

	if len(losers) > 0 {
		if lang == "zh" {
			sb.WriteString("### 跌幅榜 (Top Losers)\n")
		} else {
			sb.WriteString("### Top Losers\n")
		}
		for i, g := range losers {
			sb.WriteString(fmt.Sprintf("%d. %s %+.2f%% @ %.4f (Vol: %.1fM USDT)\n",
				i+1, g.Symbol, g.PriceChangePercent, g.LastPrice, g.Volume24hUSDT/1_000_000))
		}
		sb.WriteString("\n")
	}

	return sb.String()
}

// isValidGainerSymbol filters out stablecoins, leveraged tokens, and non-USDT pairs.
func isValidGainerSymbol(symbol string) bool {
	if !strings.HasSuffix(symbol, "USDT") {
		return false
	}
	base := strings.TrimSuffix(symbol, "USDT")

	// Stablecoins
	stables := map[string]bool{
		"USDC": true, "BUSD": true, "DAI": true, "TUSD": true, "FDUSD": true,
		"UST": true, "USTC": true, "USDP": true, "GUSD": true, "USDS": true,
	}
	if stables[base] {
		return false
	}

	// Leveraged tokens (end in UP/DOWN/BULL/BEAR or contain 2X/3X/etc.)
	leveragedSuffixes := []string{"UP", "DOWN", "BULL", "BEAR"}
	for _, s := range leveragedSuffixes {
		if strings.HasSuffix(base, s) {
			return false
		}
	}
	leveragedPrefixes := []string{"2X", "3X", "4X", "5X", "10X"}
	for _, p := range leveragedPrefixes {
		if strings.HasPrefix(base, p) || strings.HasSuffix(base, p) {
			return false
		}
	}

	return true
}
