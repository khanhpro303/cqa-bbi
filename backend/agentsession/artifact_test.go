package agentsession

import "testing"

func init() { RegisterArtifactRoute(`/agent-tasks/[^/]+/files/[^/]+`) }

func TestArtifactOfReadsAToolResult(t *testing.T) {
	// The server may append a guide or a memory after the tool's answer.
	if a, ok := ArtifactOf(`{"artifact":{"id":"f1","name":"a.md","href":"/agent-tasks/t1/files/f1"}}` + "\n<huong_dan_nghiep_vu topic=\"x\">{}</huong_dan_nghiep_vu>"); !ok || a.ID != "f1" {
		t.Fatalf("artifact with a guide after it = %+v, %t", a, ok)
	}
	a, ok := ArtifactOf(`{"file_id":"f1","artifact":{"id":"f1","name":"Doi-soat.xlsx","content_type":"x","size":12,"href":"/agent-tasks/t1/files/f1"}}`)
	if !ok || a.ID != "f1" || a.Name != "Doi-soat.xlsx" || a.Href != "/agent-tasks/t1/files/f1" || a.Size != 12 {
		t.Fatalf("artifact = %+v, %t", a, ok)
	}
	for _, result := range []string{
		``,
		`not json`,
		`{"file_id":"f1"}`,
		`{"artifact":null}`,
		`{"artifact":{"id":"f1","name":"x","href":""}}`,
		`{"artifact":{"id":"","name":"x","href":"/a"}}`,
		`{"artifact":{"id":"f1","name":" ","href":"/a"}}`,
		// Href stays a path under the tenant API: no host, no query, no way up.
		`{"artifact":{"id":"f1","name":"x","href":"https://evil.example/a"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"//evil.example/a"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/agent-tasks/../users"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/%2e%2e/%2E%2E/users"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/a/.%2e/b"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/a/./b"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/a%2f..%2fb"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/a%5c..%5cb"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/a%zz"}}`,
		// Only a route that serves artifacts.
		`{"artifact":{"id":"f1","name":"x","href":"/users"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/agent-tasks/t1/files/f1/extra"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"/a?x=1"}}`,
		`{"artifact":{"id":"f1","name":"x","href":"javascript:alert(1)"}}`,
	} {
		if a, ok := ArtifactOf(result); ok {
			t.Errorf("ArtifactOf(%q) = %+v", result, a)
		}
	}
}

func TestSafeHrefKeepsEncodedIDs(t *testing.T) {
	if !SafeHref("/agent-tasks/t%201/files/f-1.csv") || !SafeHref("/a/b") {
		t.Fatal("plain and encoded ids are safe")
	}
}

func TestRecordArtifactOnNilRunIsANoOp(t *testing.T) {
	var run *Run
	run.RecordArtifact("create_file", `{"artifact":{"id":"f1","name":"x","href":"/agent-tasks/t/files/f"}}`)
}
