package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"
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
// to a part of the page, is the same. A fragment that is a path ("#/gia") names
// another page of a web app.
func PageLink(raw string) (string, error) {
	u, err := ParseSourceURL(raw)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(u.Fragment, "/") && !strings.HasPrefix(u.Fragment, "!") {
		u.Fragment, u.RawFragment = "", ""
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// LinksIn lists the PageLinks in text, those written without "https://" too.
func LinksIn(text string) []string {
	var links []string
	add := func(raw string) {
		if link, err := PageLink(raw); err == nil {
			links = append(links, link)
		}
	}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("<>\"`“”‘’«»", r) }) {
		lower := []byte(word)
		for i, b := range lower {
			if b >= 'A' && b <= 'Z' {
				lower[i] = b + 'a' - 'A'
			}
		}
		found := false
		for at := 0; ; {
			next := bytes.Index(lower[at:], []byte("http"))
			if next < 0 {
				break
			}
			if at += next; !startsLink(lower[at:]) {
				at += len("http")
				continue
			}
			end := at + linkEnd(word[at:], lower[at:])
			add(trimLink(word[at:end], word[:at]))
			at, found = end, true
		}
		if !found {
			bare := strings.TrimLeft(word, "([{'*_~|")
			bare = trimLink(bare, word[:len(word)-len(bare)])
			host, _, _ := strings.Cut(strings.ToLower(bare), "/")
			suffix, listed := publicsuffix.PublicSuffix(host)
			if suffix != host && (listed || strings.Contains(suffix, ".")) {
				add("https://" + bare)
			}
		}
	}
	return links
}

func startsLink(lower []byte) bool {
	return bytes.HasPrefix(lower, []byte("https://")) || bytes.HasPrefix(lower, []byte("http://"))
}

// linkEnd is where the link that word starts with ends: before a bracket that
// was not opened in it, or before the next link.
func linkEnd(word string, lower []byte) int {
	open := 0
	for i, r := range word {
		switch r {
		case '[':
			open++
		case ']':
			if open--; open < 0 {
				return i
			}
		case ',', ';', '|':
			if startsLink(lower[i+1:]) {
				return i
			}
		}
	}
	return len(word)
}

// trimLink drops what ends the sentence around raw, not the link: a closing
// bracket is the link's when it was opened there, and a mark like "_" unless
// one stands before the link too.
func trimLink(raw, before string) string {
	marks := before[len(strings.TrimRight(before, "'*_~|")):]
	round := strings.Count(raw, ")") - strings.Count(raw, "(")
	curly := strings.Count(raw, "}") - strings.Count(raw, "{")
	for {
		r, size := utf8.DecodeLastRuneInString(raw)
		switch {
		case r == ')' && round > 0:
			round--
		case r == '}' && curly > 0:
			curly--
		case strings.ContainsRune(".,;:!?…", r):
		case strings.ContainsRune(marks, r):
		default:
			return raw
		}
		raw = raw[:len(raw)-size]
	}
}
