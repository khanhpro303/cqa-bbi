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
	for status, want := range map[int]error{http.StatusUnauthorized: ErrFirecrawlKey, http.StatusForbidden: ErrFirecrawlRefused, http.StatusPaymentRequired: ErrFirecrawlCredits,
		http.StatusTooManyRequests: ErrFirecrawlBusy} {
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
	for name, data := range map[string]string{"empty": `"markdown":""`, "only a picture": `"markdown":"![ảnh](https://example.com/a.jpg)"`, "gone": `"markdown":"404","metadata":{"statusCode":404}`} {
		if page, err := webClient(t, "/scrape", http.StatusOK, `{"success":true,"data":{`+data+`}}`, &body).ReadPage(ctx, "https://example.com/x"); err == nil {
			t.Errorf("%s = %+v", name, page)
		}
	}
	for metadata, partial := range map[string]bool{`"numPages":10,"totalPages":40`: true, `"numPages":3,"totalPages":3`: false, `"numPages":3`: false, `"title":"x"`: false, `"totalPages":"12"`: false, `"totalPages":["1","2"],"numPages":"x"`: false} {
		page, err := webClient(t, "/scrape", http.StatusOK, `{"success":true,"data":{"markdown":"chữ","metadata":{`+metadata+`}}}`, &body).ReadPage(ctx, "https://example.com/x.pdf")
		if err != nil || page.Partial != partial {
			t.Errorf("%s = %+v, %v", metadata, page, err)
		}
	}
}

func TestLinksIn(t *testing.T) {
	for text, want := range map[string][]string{
		"Đọc https://Shop.vn/mu?id=5, (xem http://a.vn/x).":           {"https://shop.vn/mu?id=5", "http://a.vn/x"},
		"[LS2](https://ls2.com/vn/) và \"https://b.vn\" nhé;":         {"https://ls2.com/vn/", "https://b.vn/"},
		"[https://a.vn/x](https://a.vn/x) `https://b.vn/y`":           {"https://a.vn/x", "https://a.vn/x", "https://b.vn/y"},
		"HTTPS://a.vn/Mu Https://b.vn#gia":                            {"https://a.vn/Mu", "https://b.vn/"},
		"https://a.vn/x,https://b.vn/y,":                              {"https://a.vn/x", "https://b.vn/y"},
		"(https://vi.wikipedia.org/wiki/LS2_(hang)).":                 {"https://vi.wikipedia.org/wiki/LS2_(hang)"},
		"https://a.vn/?to=https://b.vn/y":                             {"https://a.vn/?to=https://b.vn/y"},
		"xem:https://a.vn/x…\nhttps://ví-dụ.vn/đường":                 {"https://a.vn/x", "https://xn--v-d-rma6749a.vn/%C4%91%C6%B0%E1%BB%9Dng"},
		"http://127.0.0.1/ ftp://c.vn http https:// http// a@shop.vn": nil,
		"https://a.vn/mu?filter[size]=L [https://b.vn/x] https://c.vn/@shop_ _https://c.vn/y_ '*https://c.vn/z*'": {
			"https://a.vn/mu?filter[size]=L", "https://b.vn/x", "https://c.vn/@shop_", "https://c.vn/y", "https://c.vn/z"},
		"|https://a.vn/x|https://b.vn/y|":                       {"https://a.vn/x", "https://b.vn/y"},
		"https://a.vn/#/mu/12 https://a.vn/#gia":                {"https://a.vn/#/mu/12", "https://a.vn/"},
		"xem Shop.com.vn/gia?x=1, (www.b.vn) và abc.github.io.": {"https://shop.com.vn/gia?x=1", "https://www.b.vn/", "https://abc.github.io/"},
		"v.v... gia.csv 1.200.000 ok.em 3.5kg com.vn":           nil,
	} {
		if got := LinksIn(text); !slices.Equal(got, want) {
			t.Errorf("%s = %v", text, got)
		}
	}
}

// A long text with many links is read once.
func TestLinksInLongText(t *testing.T) {
	start := time.Now()
	if got := len(LinksIn(strings.Repeat("http://a ", 200_000) + strings.Repeat(")", 1_000_000) + " " + strings.Repeat("https://a.vn/x,", 50_000))); got != 50_000 {
		t.Errorf("%d links", got)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
}
