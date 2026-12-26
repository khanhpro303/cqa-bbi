package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

const (
	ParserFirecrawl     = "firecrawl"
	firecrawlAPI        = "https://api.firecrawl.dev/v2"
	firecrawlTimeout    = 60 * time.Second
	firecrawlHTTPBudget = firecrawlTimeout + 5*time.Second
)

var errInvalidSourceURL = errors.New("enter a public HTTP or HTTPS URL")

// Why Firecrawl did nothing, for a caller that tells them apart.
var (
	ErrFirecrawlKey = errors.New("Firecrawl rejected the API key or its permissions")
	// ErrFirecrawlRefused is also the answer for a website Firecrawl does not
	// read.
	ErrFirecrawlRefused     = errors.New("Firecrawl rejected the API key or its permissions")
	ErrFirecrawlCredits     = errors.New("Firecrawl credits are exhausted")
	ErrFirecrawlBusy        = errors.New("Firecrawl rate limit reached")
	ErrFirecrawlUnreachable = errors.New("could not connect to Firecrawl")
)

var markdownImagePattern = regexp.MustCompile(`!\[[^\]]*\]\((?:<([^>]+)>|([^\s)]+))(?:\s+["'][^"']*["'])?\)`)

type ScrapedPage struct {
	Text   string
	Title  string
	Images []string
	// Partial: a PDF of which only the first pages were read (ReadPage).
	Partial bool
}

// ParseSourceURL accepts links to public websites. CQA passes the URL as data
// to Firecrawl and only connects to Firecrawl's fixed API host.
func ParseSourceURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 2048 || strings.Contains(raw, "\\") {
		return nil, errInvalidSourceURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return nil, errInvalidSourceURL
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		sharedIPv4 := netip.PrefixFrom(netip.AddrFrom4([4]byte{100, 64, 0, 0}), 10)
		if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedIPv4.Contains(ip) {
			return nil, errInvalidSourceURL
		}
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") ||
			strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".home.arpa") {
			return nil, errInvalidSourceURL
		}
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort(host, port)
		} else {
			u.Host = host
		}
	}
	if len(u.String()) > 2048 {
		return nil, errInvalidSourceURL
	}
	return u, nil
}

// FirecrawlClient calls the hosted Firecrawl v2 API with a tenant's key.
type FirecrawlClient struct {
	key    string
	client *http.Client
}

var firecrawlHTTPClient = &http.Client{
	Timeout: firecrawlHTTPBudget,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func NewFirecrawlClient(key string) *FirecrawlClient {
	return &FirecrawlClient{key: key, client: firecrawlHTTPClient}
}

// Check validates the key with the team's credit-usage endpoint without scraping.
func (f *FirecrawlClient) Check(ctx context.Context) error {
	_, err := f.request(ctx, http.MethodGet, "/team/credit-usage", nil, 64<<10)
	return err
}

// ScrapePage returns normalized product copy and public image URLs from one
// Firecrawl response. Image destinations are removed from Text so they do not
// pollute the chatbot's product context.
func (f *FirecrawlClient) ScrapePage(ctx context.Context, sourceURL string) (ScrapedPage, error) {
	page, err := f.scrapePage(ctx, sourceURL)
	if err != nil {
		return ScrapedPage{}, err
	}
	page.Text = NormalizeText(markdownImagePattern.ReplaceAllString(page.Text, ""))
	return page, nil
}

func (f *FirecrawlClient) scrapePage(ctx context.Context, sourceURL string) (ScrapedPage, error) {
	page, err := f.scrapeAs(ctx, sourceURL, scrapeOptions{Timeout: firecrawlTimeout.Milliseconds()})
	if err == nil && utf8.RuneCountInString(page.Text) > MaxTextChars {
		return ScrapedPage{}, fmt.Errorf("Firecrawl: document is longer than %d characters", MaxTextChars)
	}
	return page, err
}

// scrapeOptions is what a scrape may ask of Firecrawl.
type scrapeOptions struct {
	Timeout int64 `json:"timeout"` // milliseconds
	// MaxAge is how old a copy that Firecrawl has may be, in milliseconds.
	MaxAge  int64          `json:"maxAge"`
	Parsers []scrapeParser `json:"parsers,omitempty"`
}

type scrapeParser struct {
	Type     string `json:"type"`
	MaxPages int    `json:"maxPages,omitempty"`
}

func (f *FirecrawlClient) scrapeAs(ctx context.Context, sourceURL string, options scrapeOptions) (ScrapedPage, error) {
	source, err := ParseSourceURL(sourceURL)
	if err != nil {
		return ScrapedPage{}, err
	}
	payload, err := json.Marshal(struct {
		URL             string   `json:"url"`
		Formats         []string `json:"formats"`
		OnlyMainContent bool     `json:"onlyMainContent"`
		scrapeOptions
	}{sourceURL, []string{"markdown"}, true, options})
	if err != nil {
		return ScrapedPage{}, err
	}
	data, err := f.request(ctx, http.MethodPost, "/scrape", payload, 16<<20)
	if err != nil {
		return ScrapedPage{}, err
	}

	var page struct {
		Markdown string `json:"markdown"`
		Metadata struct {
			StatusCode int    `json:"statusCode"`
			Title      string `json:"title"`
			OGImage    string `json:"ogImage"`
			Image      string `json:"image"`
			// Numbers for a PDF, whatever a web page says of itself else.
			NumPages   any `json:"numPages"`
			TotalPages any `json:"totalPages"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return ScrapedPage{}, errors.New("Firecrawl returned an invalid page response")
	}
	if code := page.Metadata.StatusCode; code != 0 && code != http.StatusNotModified && (code < 200 || code >= 300) {
		return ScrapedPage{}, fmt.Errorf("Firecrawl: source page returned HTTP %d", code)
	}
	text := NormalizeText(page.Markdown)
	if text == "" {
		return ScrapedPage{}, errors.New("Firecrawl returned no readable text")
	}
	images := extractPublicImageURLs(source, page.Markdown, page.Metadata.OGImage, page.Metadata.Image)
	read, _ := page.Metadata.NumPages.(float64)
	total, _ := page.Metadata.TotalPages.(float64)
	return ScrapedPage{Text: text, Title: strings.TrimSpace(page.Metadata.Title), Images: images,
		Partial: total > read}, nil
}

func (f *FirecrawlClient) scrape(ctx context.Context, sourceURL string) (text, title string, err error) {
	page, err := f.scrapePage(ctx, sourceURL)
	return page.Text, page.Title, err
}

func extractPublicImageURLs(source *url.URL, markdown string, candidates ...string) []string {
	for _, match := range markdownImagePattern.FindAllStringSubmatch(markdown, -1) {
		candidate := match[1]
		if candidate == "" {
			candidate = match[2]
		}
		candidates = append(candidates, candidate)
	}
	seen := make(map[string]struct{}, len(candidates))
	images := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		resolved := source.ResolveReference(u)
		if resolved.Scheme != "https" || resolved.Fragment != "" || (resolved.Port() != "" && resolved.Port() != "443") {
			continue
		}
		switch strings.ToLower(path.Ext(resolved.Path)) {
		case ".svg", ".ico", ".avif", ".gif", ".pdf", ".html", ".htm":
			continue
		}
		validated, err := ParseSourceURL(resolved.String())
		if err != nil {
			continue
		}
		value := validated.String()
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		images = append(images, value)
		if len(images) == 20 {
			break
		}
	}
	return images
}

func (f *FirecrawlClient) request(ctx context.Context, method, path string, payload []byte, limit int64) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, method, firecrawlAPI+path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("could not build Firecrawl request")
	}
	req.Header.Set("Authorization", "Bearer "+f.key)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("Firecrawl request timed out")
		}
		return nil, ErrFirecrawlUnreachable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, ErrFirecrawlKey
	case http.StatusForbidden:
		return nil, ErrFirecrawlRefused
	case http.StatusPaymentRequired:
		return nil, ErrFirecrawlCredits
	case http.StatusTooManyRequests:
		return nil, ErrFirecrawlBusy
	default:
		return nil, fmt.Errorf("Firecrawl returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New("could not read Firecrawl response")
	}
	if int64(len(body)) > limit {
		return nil, errors.New("Firecrawl response is too large")
	}
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, errors.New("Firecrawl returned an invalid response")
	}
	if !envelope.Success || len(envelope.Data) == 0 || bytes.Equal(envelope.Data, []byte("null")) {
		return nil, errors.New("Firecrawl did not complete the request")
	}
	return envelope.Data, nil
}
