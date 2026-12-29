package handlers

import "testing"

func TestMergePersonalZaloMetadataKeepsOtherSettings(t *testing.T) {
	existing := `{"sync_interval":15,"sync_scope":"direct"}`
	incoming := `{"sync_interval":30,"sync_files":true,"session_keyword":"Chào bot"}`

	merged, err := mergeChannelMetadata(existing, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if merged["sync_scope"] != "direct" || merged["session_keyword"] != "Chào bot" {
		t.Fatal("sync scope and chatbot settings must survive the same metadata update")
	}
}
