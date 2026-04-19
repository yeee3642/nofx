package binance

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	squareFeedURL = "https://www.binance.com/bapi/composite/v1/public/content/feed/index"
	squareTimeout = 10 * time.Second
)

// SquarePost represents a post from Binance Square
type SquarePost struct {
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	Tags      []string  `json:"tags"`
	Coins     []string  `json:"coins"`    // extracted coin mentions (e.g. ["BTC", "ETH"])
	Sentiment string    `json:"sentiment"` // "bullish", "bearish", "neutral"
	CreatedAt time.Time `json:"created_at"`
}

// squareFeedResponse is the raw API response
type squareFeedResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List []struct {
			Title   string `json:"title"`
			Content string `json:"content"`
			Tags    []struct {
				Name string `json:"name"`
			} `json:"tags"`
			RelatedCoins []struct {
				Symbol string `json:"symbol"`
			} `json:"relatedCoins"`
			CreateTime int64 `json:"createTime"`
		} `json:"list"`
	} `json:"data"`
}

// known USDT-perp major tickers for coin extraction from text
var knownTickers = []string{
	"BTC", "ETH", "BNB", "SOL", "XRP", "ADA", "DOGE", "AVAX", "DOT", "MATIC",
	"LINK", "UNI", "LTC", "BCH", "ATOM", "FIL", "TRX", "ETC", "XLM", "VET",
	"NEAR", "ALGO", "ICP", "HBAR", "APT", "ARB", "OP", "INJ", "SUI", "TIA",
	"TON", "WIF", "PEPE", "FLOKI", "BONK", "ORDI", "SATS", "RATS",
}

var (
	tickerRegex *regexp.Regexp
	bullishKW   = []string{"bullish", "pump", "rally", "breakout", "surge", "moon", "buy", "long", "support", "accumulate"}
	bearishKW   = []string{"bearish", "dump", "crash", "sell", "short", "resistance", "correction", "drop", "fear"}
)

func init() {
	// Build regex to match coin tickers surrounded by word boundaries
	escaped := make([]string, len(knownTickers))
	for i, t := range knownTickers {
		escaped[i] = regexp.QuoteMeta(t)
	}
	tickerRegex = regexp.MustCompile(`\b(` + strings.Join(escaped, "|") + `)\b`)
}

// GetTrendingPosts fetches the latest posts from Binance Square and extracts coin signals.
// limit specifies max number of posts to return (default 20, max 50).
func GetTrendingPosts(limit int) ([]SquarePost, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	client := &http.Client{Timeout: squareTimeout}
	req, err := http.NewRequest("GET", squareFeedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("binance square: build request: %w", err)
	}

	q := req.URL.Query()
	q.Set("type", "SQUARE")
	q.Set("pageSize", fmt.Sprintf("%d", limit))
	q.Set("pageNo", "1")
	req.URL.RawQuery = q.Encode()

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; trading-bot/1.0)")
	req.Header.Set("Referer", "https://www.binance.com/en/square")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("binance square: http request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("binance square: read body: %w", err)
	}

	var raw squareFeedResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("binance square: parse response: %w", err)
	}

	posts := make([]SquarePost, 0, len(raw.Data.List))
	for _, item := range raw.Data.List {
		post := SquarePost{
			Title:   item.Title,
			Content: stripHTML(item.Content),
		}
		if item.CreateTime > 0 {
			post.CreatedAt = time.UnixMilli(item.CreateTime)
		}

		// Extract tags
		for _, tag := range item.Tags {
			if tag.Name != "" {
				post.Tags = append(post.Tags, tag.Name)
			}
		}

		// Use API-provided coins first
		coinSet := make(map[string]bool)
		for _, c := range item.RelatedCoins {
			sym := strings.ToUpper(strings.TrimSuffix(c.Symbol, "USDT"))
			if sym != "" {
				coinSet[sym] = true
			}
		}
		// Also extract coins from text
		combined := post.Title + " " + post.Content
		for _, match := range tickerRegex.FindAllString(strings.ToUpper(combined), -1) {
			coinSet[match] = true
		}
		for coin := range coinSet {
			post.Coins = append(post.Coins, coin)
		}

		// Simple sentiment
		post.Sentiment = detectSentiment(combined)

		posts = append(posts, post)
	}

	return posts, nil
}

// GetCoinMentions aggregates coin mention counts from Square posts.
// Returns a map of coin symbol -> mention count, sorted by frequency.
func GetCoinMentions(posts []SquarePost) map[string]int {
	counts := make(map[string]int)
	for _, p := range posts {
		for _, coin := range p.Coins {
			counts[coin]++
		}
	}
	return counts
}

// TopMentionedCoins returns the top N most-mentioned coins from Square posts.
func TopMentionedCoins(posts []SquarePost, n int) []string {
	counts := GetCoinMentions(posts)
	type kv struct {
		k string
		v int
	}
	var sorted []kv
	for k, v := range counts {
		sorted = append(sorted, kv{k, v})
	}
	// Simple selection sort for small N
	for i := 0; i < len(sorted)-1; i++ {
		maxIdx := i
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].v > sorted[maxIdx].v {
				maxIdx = j
			}
		}
		sorted[i], sorted[maxIdx] = sorted[maxIdx], sorted[i]
	}
	result := make([]string, 0, n)
	for i := 0; i < n && i < len(sorted); i++ {
		result = append(result, sorted[i].k)
	}
	return result
}

// FormatSquareForAI returns a compact text summary of Square trending posts for AI prompts.
func FormatSquareForAI(posts []SquarePost, lang string) string {
	if len(posts) == 0 {
		return ""
	}
	var sb strings.Builder
	if lang == "zh" {
		sb.WriteString("## 币安广场热门动态\n")
	} else {
		sb.WriteString("## Binance Square Trending Posts\n")
	}

	mentions := GetCoinMentions(posts)
	// Top mentioned coins summary
	if lang == "zh" {
		sb.WriteString("热门提及币种: ")
	} else {
		sb.WriteString("Hot mentions: ")
	}
	type kv struct{ k string; v int }
	var sorted []kv
	for k, v := range mentions {
		sorted = append(sorted, kv{k, v})
	}
	for i := 0; i < len(sorted)-1; i++ {
		maxIdx := i
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].v > sorted[maxIdx].v {
				maxIdx = j
			}
		}
		sorted[i], sorted[maxIdx] = sorted[maxIdx], sorted[i]
	}
	top := sorted
	if len(top) > 8 {
		top = top[:8]
	}
	parts := make([]string, len(top))
	for i, kv := range top {
		parts[i] = fmt.Sprintf("%s(×%d)", kv.k, kv.v)
	}
	sb.WriteString(strings.Join(parts, ", "))
	sb.WriteString("\n\n")

	// Show up to 5 representative posts
	shown := posts
	if len(shown) > 5 {
		shown = shown[:5]
	}
	for i, p := range shown {
		sentiment := ""
		switch p.Sentiment {
		case "bullish":
			sentiment = "📈"
		case "bearish":
			sentiment = "📉"
		default:
			sentiment = "➡️"
		}
		title := p.Title
		if title == "" && len(p.Content) > 0 {
			title = p.Content
			if len(title) > 80 {
				title = title[:80] + "..."
			}
		}
		coins := strings.Join(p.Coins, ",")
		if coins != "" {
			sb.WriteString(fmt.Sprintf("%d. %s [%s] %s\n", i+1, sentiment, coins, title))
		} else {
			sb.WriteString(fmt.Sprintf("%d. %s %s\n", i+1, sentiment, title))
		}
	}
	sb.WriteString("\n")
	return sb.String()
}

func detectSentiment(text string) string {
	lower := strings.ToLower(text)
	bullScore := 0
	bearScore := 0
	for _, kw := range bullishKW {
		if strings.Contains(lower, kw) {
			bullScore++
		}
	}
	for _, kw := range bearishKW {
		if strings.Contains(lower, kw) {
			bearScore++
		}
	}
	if bullScore > bearScore {
		return "bullish"
	}
	if bearScore > bullScore {
		return "bearish"
	}
	return "neutral"
}

var htmlTagRegex = regexp.MustCompile(`<[^>]+>`)

func stripHTML(s string) string {
	return strings.TrimSpace(htmlTagRegex.ReplaceAllString(s, " "))
}
