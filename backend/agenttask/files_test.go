package agenttask

import (
	"encoding/json"
	"html"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestRenderWritesHTMLReports(t *testing.T) {
	name, typ, data, err := FileSpec{Name: "Bao-cao thang 12.html", Format: "HTML", Content: "<header>x</header><h1>Báo cáo</h1>"}.Render()
	if err != nil || name != "Bao-cao thang 12.html" || typ != "text/html; charset=utf-8" {
		t.Fatalf("html = %q %q %v", name, typ, err)
	}
	// The file carries its own policy, ahead of the report, wherever it is opened.
	doc := html.UnescapeString(string(data))
	if !strings.HasPrefix(doc, `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="default-src 'none';`) ||
		!strings.Contains(doc, "form-action 'none'") || !strings.Contains(doc, "<body><header>x</header><h1>Báo cáo</h1></body>") {
		t.Fatalf("html = %s", doc)
	}
	if _, _, _, err := (FileSpec{Name: "x", Format: "html"}).Render(); err == nil {
		t.Fatal("empty html must be refused")
	}
	if _, _, _, err := (FileSpec{Name: "x", Format: "pdf", Content: "x"}).Render(); err == nil || !strings.Contains(err.Error(), "html") {
		t.Fatalf("unknown format error = %v", err)
	}
}

func TestHTMLReportKeepsStaticLayout(t *testing.T) {
	content := `<html><head><title>Báo cáo</title>
		<meta name="description" content="remove-me"><base href="https://example.test/">
		<style>.total{font-weight:bold}</style></head><body>
		<p class="total">Tổng hợp</p><svg viewBox="0 0 10 10"><rect width="10" height="10"/></svg>
		<a href="https://example.test/report">Chi tiết</a><form><button type="submit">Remove</button></form>
		<iframe title="remove-me"></iframe></body></html>`
	_, _, data, err := (FileSpec{Format: "html", Content: content}).Render()
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, want := range []string{`<style>.total{font-weight:bold}</style>`, `<p class="total">Tổng hợp</p>`,
		`<svg viewBox="0 0 10 10">`, `href="https://example.test/report"`, `rel="noopener noreferrer"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, unwanted := range []string{"remove-me", "<base", "<form", "<button", "<iframe"} {
		if strings.Contains(doc, unwanted) {
			t.Errorf("kept %q", unwanted)
		}
	}
}

func TestFileHrefIsAnArtifactPath(t *testing.T) {
	href := FileHref("0b6f7c1e-1111-4222-8333-944455556666", "9a8b7c6d-1111-4222-8333-944455556666")
	if href != "/agent-tasks/0b6f7c1e-1111-4222-8333-944455556666/files/9a8b7c6d-1111-4222-8333-944455556666" {
		t.Fatalf("href = %s", href)
	}
	if !(agentsession.Artifact{ID: "f", Name: "x.csv", Href: href}).Valid() {
		t.Fatal("a task file must be a valid artifact")
	}
}

func TestHistoryNamesTheFileIDOfAFile(t *testing.T) {
	data, _ := json.Marshal(map[string]any{"file_id": "f-1", "size": 3})
	got := eventDetail(models.AgentTaskEvent{Kind: EventFile, Text: "doi-soat.xlsx", Data: data})
	if got != ": doi-soat.xlsx (file_id f-1)" {
		t.Fatalf("detail = %q", got)
	}
}

func TestGuideAsksForAnArtifactWhenTheResultIsAFile(t *testing.T) {
	guide := Guide(t.Context(), "")
	for _, want := range []string{"create_file", "artifact", "xlsx", "md", "html", "finish_task"} {
		if !strings.Contains(guide, want) {
			t.Errorf("guide lacks %q", want)
		}
	}
}
