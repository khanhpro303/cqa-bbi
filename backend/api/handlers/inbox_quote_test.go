package handlers

import (
	"reflect"
	"testing"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestInboxFile(t *testing.T) {
	for name, c := range map[string]struct {
		message models.Message
		want    *inboxQuoteFile
	}{
		"words":           {models.Message{ContentType: "text", Content: "chào", Attachments: "[]"}, nil},
		"copied picture":  {models.Message{ContentType: "image", Attachments: `[{"type":"image","url":"https://a.zdn.vn/a.jpg","local_path":"t/c/a.jpg"}]`}, &inboxQuoteFile{Kind: "image", Preview: "/api/v1/files/t/c/a.jpg"}},
		"linked picture":  {models.Message{ContentType: "attachment", Attachments: `[{"type":"image/jpeg","url":"https://scontent.example/a.jpg"}]`}, &inboxQuoteFile{Kind: "image", Preview: "https://scontent.example/a.jpg"}},
		"old picture":     {models.Message{ContentType: "image", Content: `{"thumb":"https://photo.zdn.vn/t.jpg"}`, Attachments: "[]"}, &inboxQuoteFile{Kind: "image", Preview: "https://photo.zdn.vn/t.jpg"}},
		"video":           {models.Message{ContentType: "video", Content: `{"thumb":"https://photo.zdn.vn/v.jpg"}`, Attachments: `[{"type":"video","url":"https://v.zdn.vn/v.mp4"}]`}, &inboxQuoteFile{Kind: "video", Preview: "https://photo.zdn.vn/v.jpg"}},
		"video as a file": {models.Message{ContentType: "file", Attachments: `[{"type":"file","name":"clip.MP4"}]`}, &inboxQuoteFile{Kind: "video", Name: "clip.MP4"}},
		"document":        {models.Message{ContentType: "file", Attachments: `[{"type":"file","name":"gia.pdf"}]`}, &inboxQuoteFile{Kind: "file", Name: "gia.pdf"}},
	} {
		if got := inboxFile(c.message); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %+v, want %+v", name, got, c.want)
		}
	}
}
