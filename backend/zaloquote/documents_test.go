package zaloquote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vietbui/chat-quality-agent/knowledge"
)

func TestReadQuotedDocumentStaysInItsConversation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join("tenant", "chat-a", "personal-zalo", "file.bin")
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(path)), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, path), []byte("Đổi hàng · TEST-182"), 0600); err != nil {
		t.Fatal(err)
	}
	doc := Document{ConversationID: "chat-a", LocalPath: path, Name: "statement.txt"}
	text, err := knowledge.ExtractText(doc.Name, readDocument(root, "tenant", doc))
	if err != nil || text != "Đổi hàng · TEST-182" {
		t.Fatalf("could not read archived document: %q, %v", text, err)
	}
	doc.ConversationID = "chat-b"
	if got := readDocument(root, "tenant", doc); got != nil {
		t.Fatal("read a document from another conversation")
	}
}
