package telegrambot

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
)

func same(target string) string {
	if strings.HasPrefix(target, "https://") {
		return target
	}
	return ""
}

func TestRenderMarks(t *testing.T) {
	for in, want := range map[string]string{
		"Tổng **1.200.000đ** nhé":             "Tổng <b>1.200.000đ</b> nhé",
		"*nghiêng* và ~~bỏ~~":                 "<i>nghiêng</i> và <s>bỏ</s>",
		"**đậm *và nghiêng* nữa**":            "<b>đậm <i>và nghiêng</i> nữa</b>",
		"mã `a<b>*c*`":                        "mã <code>a&lt;b&gt;*c*</code>",
		"draft_order_create":                  "draft_order_create",
		"5 * 3 * 2 = 30":                      "5 * 3 * 2 = 30",
		"**chưa đóng":                         "**chưa đóng",
		`\*không\*`:                           "*không*",
		"<b>thẻ</b> & <script>":               "&lt;b&gt;thẻ&lt;/b&gt; &amp; &lt;script&gt;",
		"[đơn](https://a.vn/x?a=1&b=2)":       `<a href="https://a.vn/x?a=1&amp;b=2">đơn</a> (a.vn)`,
		"[a.vn](https://a.vn)":                `<a href="https://a.vn">a.vn</a>`,
		"[x](javascript:alert(1))":            "x",
		"![ảnh](https://a.vn/x.png?d=secret)": "ảnh",
		`[x](https://a.vn/"onclick=")`:        `<a href="https://a.vn/&quot;onclick=&quot;">x</a> (a.vn)`,
		"# Tiêu **đề**":                       "<b>Tiêu đề</b>",
		"- một\n- hai\n  - ba\n1. bốn":        "• một\n• hai\n\u00a0\u00a0\u00a0• ba\n1. bốn",
		"dòng một\ndòng hai\n\nđoạn mới":      "dòng một\ndòng hai\n\nđoạn mới",
		"> trích\n> tiếp":                     "<blockquote>trích\ntiếp</blockquote>",
		"```sql\nSELECT 1 < 2\n```":           "<pre>SELECT 1 &lt; 2</pre>",
		"trên\n\n---\n\ndưới":                 "trên\n\ndưới",
		"|Mã|SL|\n|---|--:|\n|A|1|\n|BB|20|":  "<pre>Mã  SL\nA   1\nBB  20</pre>",
		"a<br>b":                              "a\nb",
		"giá 5_000 và **a** **b**":            "giá 5_000 và <b>a</b> <b>b</b>",
	} {
		if got := strings.Join(Render(in, same).Plain, "¶"); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestRenderWideTable(t *testing.T) {
	in := "Danh sách:\n\n| Khách hàng | Công nợ | Quá hạn từ ngày |\n|---|---|---|\n| Công ty **Minh** Long | 1.200.000 | 01/12/2026 |\n| An | 5 |\n\nHết."
	got := Render(in, same)
	want := "Danh sách:\n\n<b>Công ty Minh Long</b>\nCông nợ: 1.200.000\nQuá hạn từ ngày: 01/12/2026\n\n<b>An</b>\nCông nợ: 5\n\nHết."
	if strings.Join(got.Plain, "¶") != want {
		t.Errorf("plain: %q", got.Plain)
	}
	if !strings.HasPrefix(got.Rich, "<p>Danh sách:</p><table bordered striped><tr><th>Khách hàng</th>") || !strings.HasSuffix(got.Rich, "<td>5</td><td></td></tr></table><p>Hết.</p>") {
		t.Errorf("rich: %s", got.Rich)
	}
	if Render("không có bảng", same).Rich != "" {
		t.Error("a rich message without a table")
	}
	wide := "|" + strings.Repeat("a|", 21) + "\n|" + strings.Repeat("-|", 21) + "\n|" + strings.Repeat("1|", 21)
	if Render(wide, same).Rich != "" {
		t.Error("a table Telegram refuses")
	}
}

// TestRenderIsWellFormed: Telegram refuses a message with a tag left open.
func TestRenderIsWellFormed(t *testing.T) {
	table := "\n\n|a|b|\n|-|-|\n|1|*2|\n\n"
	for _, in := range []string{
		"**a *b** c*", "[**a](https://x.vn) b**", "~~a **b~~ c**", "`a **b` c**", "- a\n    - b\n        1. c\n- d\n1. e", "[[a](https://x.vn)](https://y.vn)",
		"*a [b*](https://x.vn)", "***a***", "**", "****", "[", "![", "*a\nb* **c\nd**", "a **b<br>c** d", "> **a\n> b**", "1. a\n- b\n2. c", strings.Repeat("**a ", 50), "a\\", "_a_b_", "\xff*a*",
	} {
		got := Render(in+table, same)
		for _, piece := range append(got.Plain, got.Rich) {
			reader := xml.NewDecoder(strings.NewReader("<x>" + strings.ReplaceAll(strings.ToValidUTF8(piece, "?"), " bordered striped", "") + "</x>"))
			for {
				if _, err := reader.Token(); err == io.EOF {
					break
				} else if err != nil {
					t.Errorf("%q: %v in %s", in, err, piece)
					break
				}
			}
		}
	}
}

func TestRenderLongAnswers(t *testing.T) {
	in := strings.Repeat("Một câu **đậm** 😀 khá dài.\n", 600) + "\n" + strings.Repeat("- mục\n", 2000) + "\n```\n" + strings.Repeat("x", 9000) + "\n```"
	parts := Render(in, same).Plain
	if len(parts) < 5 {
		t.Fatalf("%d messages", len(parts))
	}
	for i, part := range parts {
		if n := units(part); n > 4096 || n == 0 {
			t.Errorf("message %d takes %d", i, n)
		}
	}
	if n := strings.Count(strings.Join(parts, ""), "• mục"); n != 2000 {
		t.Errorf("%d items left", n)
	}
}

func TestTokenIn(t *testing.T) {
	token := "8123456789:AAH_abcdefghijklmnopqrstuvwxyz-12345"
	for _, text := range []string{token, " " + token + "\n", "Use this token to access the HTTP API:\n" + token + "\nKeep your token secure"} {
		if got := TokenIn(text); got != token {
			t.Errorf("%q: %q", text, got)
		}
	}
	for _, text := range []string{"", "8123456789", "8123456789:short", "https://t.me/x"} {
		if got := TokenIn(text); got != "" {
			t.Errorf("%q: %q", text, got)
		}
	}
}
