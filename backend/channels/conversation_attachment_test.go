package channels

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenConversationAttachmentRejectsOtherConversationsAndSymlinks(t *testing.T) {
	root := t.TempDir()
	for _, conversation := range []string{"expected", "other"} {
		if err := os.MkdirAll(filepath.Join(root, "tenant", conversation), 0750); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join("tenant", "other", "picture.jpg")
	if err := os.WriteFile(filepath.Join(root, other), []byte("other photo"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join("tenant", "expected", "symlink.jpg")
	if err := os.Symlink("../other/picture.jpg", filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{other, link, filepath.Join("tenant", "expected", "..", "other", "picture.jpg")} {
		if f, err := OpenConversationAttachment(root, "tenant", "expected", path, "", 64); err == nil {
			f.Close()
			t.Fatalf("read across conversations: %q", path)
		}
	}
}
