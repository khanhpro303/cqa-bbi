package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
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
		if link, err := PageLink(r.URL); err == nil && len(results) < limit {
			results = append(results, WebResult{link, strings.TrimSpace(r.Title), NormalizeText(r.Description)})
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
		return ScrapedPage{}, errors.New("Firecrawl returned no readable text")
	}
	return page, nil
}

// PageLink is raw as the one link of its page: a link written another way, or
// to a part of the page, is the same.
func PageLink(raw string) (string, error) {
	u, err := ParseSourceURL(raw)
	if err != nil {
		return "", err
	}
	u.Fragment, u.RawFragment = "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// LinksIn lists the PageLinks in text.
func LinksIn(text string) []string {
	var links []string
	for {
		at := linkStart(text)
		if at < 0 {
			return links
		}
		text = text[at:]
		end := strings.IndexFunc(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("<>\"`“”‘’«»[]", r) })
		if end < 0 {
			end = len(text)
		}
		raw := text[:end]
		if comma := strings.IndexByte(raw, ','); comma >= 0 && linkStart(raw[comma+1:]) == 0 {
			raw = raw[:comma]
		}
		text = text[len(raw):]
		if link, err := PageLink(trimLink(raw)); err == nil {
			links = append(links, link)
		}
	}
}

// linkStart is where the first link in text begins, or -1.
func linkStart(text string) int {
	lower := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
	secure, plain := strings.Index(lower, "https://"), strings.Index(lower, "http://")
	if secure < 0 || (plain >= 0 && plain < secure) {
		return plain
	}
	return secure
}

// trimLink drops what ends the sentence around raw, not the link: a closing
// bracket is the link's when it was opened there.
func trimLink(raw string) string {
	for {
		short := strings.TrimRight(raw, ".,;:!?'*_~…}|")
		if strings.HasSuffix(short, ")") && strings.Count(short, ")") > strings.Count(short, "(") {
			short = strings.TrimSuffix(short, ")")
		}
		if short == raw {
			return raw
		}
		raw = short
	}
}
