package zaloimage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestWordsOfAZaloObject(t *testing.T) {
	const due = `{"title":"⏰ Họp sale","description":"Thứ Sáu, 1 tháng 1 lúc 16:20","action":"show.profile","type":"8","params":"{\"actions\":[]}"}`
	// The line about a new reminder can come with its parts and no title.
	line := func(parts string) string {
		notice := `{"msg":{"en":"%1$s created a new time reminder %2$s – %3$s","vi":"%1$s tạo nhắc hẹn mới %2$s – %3$s"},"highLightsV2":` + parts + `}`
		params, _ := json.Marshal(`{"customMsg":` + notice + `}`)
		return `{"title":"","description":"","params":` + string(params) + `}`
	}
	for content, want := range map[string]string{
		due: "⏰ Họp sale|Thứ Sáu, 1 tháng 1 lúc 16:20",
		`{"title":"Lan tạo nhắc hẹn mới Họp sale - 16:20.","description":"","action":"msginfo.actionlist","params":"{broken"}`:                           "Lan tạo nhắc hẹn mới Họp sale - 16:20.",
		line(`[{"dpn":"Lan"},{"dpn":"Họp $1 sale"},{"dpn":"08:30","ts":1799026200000}]`):                                                                 "Lan tạo nhắc hẹn mới Họp $1 sale – 08:30",
		line(`[{"dpn":"Lan"},{"dpn":"Họp sale"},{"dpn":"","ts":1799026200000}]`):                                                                         "Lan tạo nhắc hẹn mới Họp sale – 08:30 04/01/2027",
		line(`[{"dpn":"Lan"},{"dpn":"Họp sale"},{"ts":"1799026200000"}]`):                                                                                "Lan tạo nhắc hẹn mới Họp sale – 08:30 04/01/2027",
		line(`[{"dpn":"Lan"},{"dpn":"Họp sale"},{"ts":{"valueOf":1}}]`):                                                                                  "Lan tạo nhắc hẹn mới Họp sale –",
		`{"title":"","params":{"msg":{},"customMsg":"{\"msg\":{\"vi\":\" \",\"en\":\"%1$s pinned a message.\"},\"highLightsV2\":[{\"dpn\":\"Lan\"}]}"}}`: "Lan pinned a message.",
		`{"title":"{Mã: L} áo đỏ","action":"rtf"}`:                                                                                                       "{Mã: L} áo đỏ",
		`{"title":"Chị Hoa","description":"{\"phone\":\"0900\"}"}`:                                                                                       "Chị Hoa",
		line(`[{"dpn":"Lan","ts":""},{"dpn":"Họp sale"},{"dpn":"08:30","ts":"abc"}]`):                                                                    "Lan tạo nhắc hẹn mới Họp sale – 08:30",
		`{"title":"https://a.vn/x","description":"Bảng giá","action":"recommened.link"}`:                                                                 "",
		`{"title":"Bảng giá","description":"Bảng giá","href":"x"}`:                                                                                       "Bảng giá",
		`{"title":7,"description":"Còn lại"}`:                                                                                                            "Còn lại",
		`{"globalMsgId":7003,"deleteMsg":0}`:                                                                                                             "",
		`không phải object`:                                                                                                                              "",
	} {
		if got := strings.Join(Words(content), "|"); got != want {
			t.Errorf("Words(%s) = %q, want %q", content, got, want)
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
