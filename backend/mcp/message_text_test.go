package mcp

import (
	"strings"
	"testing"
)

// Of a picture or file of personal Zalo the caption is read; a link, a contact
// card or a place keeps what the customer sent.
func TestReadyKeepsWhatWasSent(t *testing.T) {
	const link = `{"title":"Còn mẫu này không","description":"Royal Helmet","href":"https://shop.example/ff901"}`
	for name, c := range map[string]struct{ kind, content, want string }{
		"a picture with a caption": {"image", `{"title":"","description":"hàng bị trầy","href":"https://zdn.vn/a.jpg"}`, "hàng bị trầy"},
		"a picture without one":    {"image", `{"href":"https://zdn.vn/a.jpg"}`, ""},
		"a link":                   {"link", link, link},
		"a bare link":              {"link", `{"title":"https://shop.example"}`, `{"title":"https://shop.example"}`},
		"a contact card":           {"contact_card", `{"title":"Hoa","description":"0900"}`, `{"title":"Hoa","description":"0900"}`},
		"a text":                   {"text", `{"a":1}`, `{"a":1}`},
	} {
		m := message{ContentType: c.kind, Content: c.content}
		if m.ready(messageRunes); !strings.Contains(m.Content, c.want) || (c.want == "") != (m.Content == "") {
			t.Errorf("%s reads as %q, want %q", name, m.Content, c.want)
		}
	}
}
