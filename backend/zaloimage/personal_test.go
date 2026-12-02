package zaloimage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPersonalPhotoPreviewURLPrefersHD(t *testing.T) {
	for content, want := range map[string]string{
		`{"params":"{\"hd\":\"https://photo.zdn.vn/full.jpg\"}","thumb":"https://photo.zdn.vn/thumb.jpg"}`: "https://photo.zdn.vn/full.jpg",
		`{"params":{"hd":"https://photo.zdn.vn/full.jpg"},"thumb":"https://photo.zdn.vn/thumb.jpg"}`:       "https://photo.zdn.vn/full.jpg",
		`{"params":{"hd":"https://example.com/forged.jpg"},"thumb":"https://photo.zdn.vn/thumb.jpg"}`:      "https://photo.zdn.vn/thumb.jpg",
		`{"thumb":"http://photo.zdn.vn/unsafe.jpg"}`:                                                       "",
	} {
		if got := PersonalPhotoPreviewURL(content); got != want {
			t.Errorf("preview URL = %q, want %q", got, want)
		}
	}
}

func TestReadArchivedPhotoRespectsConversationAndType(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join("tenant", "conversation", "personal-zalo", "photo.png")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0700); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\n0000")
	if err := os.WriteFile(filepath.Join(root, path), png, 0600); err != nil {
		t.Fatal(err)
	}
	photo := PersonalPhoto{LocalPath: path, ConversationID: "conversation"}
	if image, ok := readArchivedPhoto(root, "tenant", photo); !ok || image.MediaType != "image/png" {
		t.Fatalf("archive read = %v, type = %q", ok, image.MediaType)
	}
	if _, ok := readArchivedPhoto(root, "different-tenant", photo); ok {
		t.Fatal("reader accepted an attachment owned by another tenant")
	}
	photo.ConversationID = "different-conversation"
	if _, ok := readArchivedPhoto(root, "tenant", photo); ok {
		t.Fatal("reader accepted an attachment owned by another conversation")
	}
	if err := os.WriteFile(filepath.Join(root, path), []byte("<html>not an image</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	photo.ConversationID = "conversation"
	if _, ok := readArchivedPhoto(root, "tenant", photo); ok {
		t.Fatal("reader accepted a file whose bytes are not an image")
	}
}
