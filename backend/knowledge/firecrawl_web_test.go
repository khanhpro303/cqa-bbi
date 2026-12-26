package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func webClient(t *testing.T, path string, status int, answer string, body any) *FirecrawlClient {
	client := NewFirecrawlClient("fc-test")
	client.client = &http.Client{Transport: firecrawlTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.String() != "https://api.firecrawl.dev/v2"+path || r.Header.Get("Authorization") != "Bearer fc-test" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if err := json.NewDecoder(r.Body).Decode(body); err != nil {
			t.Error(err)
		}
		return firecrawlStub(status, answer), nil
	})}
	return client
}

func TestFirecrawlSearchWeb(t *testing.T) {
	var body struct {
		Query      string
		Limit      int
		Country    string
		Highlights struct{ MaxCharacters int }
	}
	client := webClient(t, "/search", http.StatusOK, `{"success":true,"data":{"web":[
		{"url":"https://Example.com/a","title":" Mũ LS2 ","description":"Giá **1.200.000đ**"},
		{"url":"http://127.0.0.1/admin","title":"x","description":"x"},
		{"url":"https://example.com/b","title":"B","description":""},{"url":"https://example.com/c"}]}}`, &body)
	found, err := client.SearchWeb(context.Background(), "giá LS2", 2)
	if err != nil || len(found) != 2 || found[0] != (WebResult{"https://example.com/a", "Mũ LS2", "Giá **1.200.000đ**"}) || found[1].URL != "https://example.com/b" {
		t.Errorf("found %+v, %v", found, err)
	}
	if body.Query != "giá LS2" || body.Limit != 2 || body.Country != "VN" || body.Highlights.MaxCharacters != webExcerptChars {
		t.Errorf("asked %+v", body)
	}
	if found, err := webClient(t, "/search", http.StatusOK, `{"success":true,"data":{}}`, &body).SearchWeb(context.Background(), "x", 2); err != nil || len(found) != 0 {
		t.Errorf("nothing found = %v, %v", found, err)
	}
	for status, want := range map[int]error{http.StatusUnauthorized: ErrFirecrawlRefused, http.StatusPaymentRequired: ErrFirecrawlCredits} {
		if _, err := webClient(t, "/search", status, "", &body).SearchWeb(context.Background(), "x", 2); !errors.Is(err, want) {
			t.Errorf("HTTP %d = %v", status, err)
		}
	}
}

func TestFirecrawlReadPage(t *testing.T) {
	var body struct {
		URL     string
		Timeout int64
		MaxAge  int64
		Parsers []scrapeParser
	}
	long := strings.Repeat("dài ", MaxTextChars/4+10)
	answer, _ := json.Marshal(map[string]any{"success": true, "data": map[string]any{"markdown": "![ảnh](https://example.com/a.jpg) " + long, "metadata": map[string]any{"title": "T"}}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	page, err := webClient(t, "/scrape", http.StatusOK, string(answer), &body).ReadPage(ctx, "https://example.com/dai")
	if err != nil || page.Title != "T" || len([]rune(page.Text)) <= MaxTextChars || strings.Contains(page.Text, "a.jpg") {
		t.Errorf("a long page = %d characters, %v", len([]rune(page.Text)), err)
	}
	if body.URL != "https://example.com/dai" || body.Timeout > 19000 || body.Timeout < 15000 || body.MaxAge != webCopyAge.Milliseconds() ||
		!slices.Equal(body.Parsers, []scrapeParser{{"pdf", webPDFPages}}) {
		t.Errorf("asked %+v", body)
	}
	for name, markdown := range map[string]string{"empty": "", "only a picture": "![ảnh](https://example.com/a.jpg)"} {
		if _, err := webClient(t, "/scrape", http.StatusOK, `{"success":true,"data":{"markdown":"`+markdown+`"}}`, &body).ReadPage(ctx, "https://example.com/x"); !errors.Is(err, ErrFirecrawlPage) {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestLinksIn(t *testing.T) {
	got := LinksIn("Đọc https://Shop.vn/mu?id=5, (xem http://a.vn/x). [LS2](https://ls2.com/vn/) và \"https://b.vn\" nhé; http://127.0.0.1/ ftp://c.vn http không link")
	want := []string{"https://shop.vn/mu?id=5", "http://a.vn/x", "https://ls2.com/vn/", "https://b.vn"}
	if !slices.Equal(got, want) {
		t.Errorf("links = %v", got)
	}
}
