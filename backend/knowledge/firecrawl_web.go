package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	// webExcerptChars is how much of each page a search answers with.
	webExcerptChars = 1500
	// webCopyAge lets a page come from Firecrawl's copy, which is faster.
	webCopyAge = 24 * time.Hour
	// webPDFPages bounds what a PDF costs: Firecrawl bills each page.
	webPDFPages = 10
	// webStop is how long before the caller gives up Firecrawl has to.
	webStop = time.Second
)

// WebResult is a page a web search found, with what it says about the query.
type WebResult struct {
	URL     string
	Title   string
	Excerpt string
}

// SearchWeb finds at most limit pages on the web, as seen from Vietnam.
func (f *FirecrawlClient) SearchWeb(ctx context.Context, query string, limit int) ([]WebResult, error) {
	payload, err := json.Marshal(map[string]any{
		"query": query, "limit": limit, "country": "VN", "location": "Vietnam",
		"highlights": map[string]int{"maxCharacters": webExcerptChars},
	})
	if err != nil {
		return nil, err
	}
	data, err := f.request(ctx, http.MethodPost, "/search", payload, 4<<20)
	if err != nil {
		return nil, err
	}
	var found struct {
		Web []struct {
			URL         string `json:"url"`
			Title       string `json:"title"`
			Description string `json:"description"`
		} `json:"web"`
	}
	if err := json.Unmarshal(data, &found); err != nil {
		return nil, errors.New("Firecrawl returned an invalid search response")
	}
	results := make([]WebResult, 0, len(found.Web))
	for _, r := range found.Web {
		if page, err := ParseSourceURL(r.URL); err == nil && len(results) < limit {
			results = append(results, WebResult{page.String(), strings.TrimSpace(r.Title), NormalizeText(r.Description)})
		}
	}
	return results, nil
}

// ReadPage is ScrapePage for a caller that waits, and gives up when ctx ends:
// Firecrawl's copy of the last day will do, and of a PDF its first pages. The
// text may be longer than MaxTextChars.
func (f *FirecrawlClient) ReadPage(ctx context.Context, sourceURL string) (ScrapedPage, error) {
	wait := firecrawlTimeout
	if by, ok := ctx.Deadline(); ok {
		wait = min(wait, max(time.Until(by)-webStop, webStop))
	}
	page, err := f.scrapeAs(ctx, sourceURL, scrapeOptions{Timeout: wait.Milliseconds(), MaxAge: webCopyAge.Milliseconds(),
		Parsers: []scrapeParser{{Type: "pdf", MaxPages: webPDFPages}}})
	if err != nil {
		return ScrapedPage{}, err
	}
	page.Text = NormalizeText(markdownImagePattern.ReplaceAllString(page.Text, ""))
	if page.Text == "" {
		return ScrapedPage{}, ErrFirecrawlPage
	}
	return page, nil
}

// LinksIn lists the links to public web pages in text, as ParseSourceURL
// writes them.
func LinksIn(text string) []string {
	var links []string
	for _, word := range strings.Fields(text) {
		at := strings.Index(word, "http")
		if at < 0 {
			continue
		}
		if link, err := ParseSourceURL(strings.TrimRight(word[at:], ".,;:!?'\"”’)]}>*…")); err == nil {
			links = append(links, link.String())
		}
	}
	return links
}
