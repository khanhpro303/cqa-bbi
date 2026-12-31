package workers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/vietbui/chat-quality-agent/ai"
)

func TestAllowedImageURL(t *testing.T) {
	for u, want := range map[string]bool{
		"https://f20-zpc.zdn.vn/jpg/abc.jpg":    true,
		"https://s240-ava-talk.zadn.vn/a/b.jpg": true,
		"https://photo.zalo.me/x":               true,
		"http://f20-zpc.zdn.vn/jpg/abc.jpg":     false,
		"https://evil.com/zdn.vn":               false,
		"https://zdn.vn.evil.com/a.jpg":         false,
		"https://user:pw@f20.zdn.vn/a.jpg":      false,
		"https://f20.zdn.vn:8443/a.jpg":         false,
		"https://169.254.169.254/latest/meta":   false,
		"file:///etc/passwd":                    false,
	} {
		if got := allowedImageURL(u); got != want {
			t.Errorf("allowedImageURL(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestImageURLsTakesImagesOnly(t *testing.T) {
	var atts []ZaloWebhookAttachment
	add := func(typ, url, thumb string) {
		var a ZaloWebhookAttachment
		a.Type, a.Payload.URL, a.Payload.Thumbnail = typ, url, thumb
		atts = append(atts, a)
	}
	add("image", "https://f1.zdn.vn/1.jpg", "")
	add("file", "https://f1.zdn.vn/doc.pdf", "")
	add("image", "", "https://f1.zdn.vn/thumb.jpg")
	for i := 0; i < 5; i++ {
		add("image", "https://f1.zdn.vn/more.jpg", "")
	}
	got := imageURLs(atts)
	if len(got) != imageMaxPerMessage || got[0] != "https://f1.zdn.vn/1.jpg" || got[1] != "https://f1.zdn.vn/thumb.jpg" {
		t.Fatalf("imageURLs = %v", got)
	}
}

func TestReadInboundImagesKeepsUnreadImages(t *testing.T) {
	origDownload, origDescribe := downloadImage, describeImage
	t.Cleanup(func() { downloadImage, describeImage = origDownload, origDescribe })
	downloadImage = func(_ context.Context, u string) (ai.ImageInput, error) {
		if strings.Contains(u, "broken") {
			return ai.ImageInput{}, errors.New("404")
		}
		return ai.ImageInput{MediaType: "image/jpeg", Data: []byte(u)}, nil
	}
	var captions []string
	var staffSent bool
	describeImage = func(_ context.Context, _, _ string, img ai.ImageInput, caption string, staff bool) (string, error) {
		captions, staffSent = append(captions, caption), staff
		return "Màn hình báo: Đơn hàng số <> đã được xử lý bởi chứng từ bán hàng <>", nil
	}
	archive := func(_ context.Context, url string, image ai.ImageInput) (string, error) {
		if string(image.Data) != url {
			t.Error("archive did not receive the downloaded bytes")
		}
		return "saved-image", nil
	}
	got := readInboundImages(context.Background(), "t", "c", []string{"https://f1.zdn.vn/ok.jpg", "https://f1.zdn.vn/broken.jpg"}, "đang bị gì ạ", true, archive)
	if len(got) != 2 || got[0].Description == "" || got[1].Description != "" || got[1].URL != "https://f1.zdn.vn/broken.jpg" {
		t.Fatalf("images = %+v", got)
	}
	if len(captions) != 1 || captions[0] != "đang bị gì ạ" || !staffSent {
		t.Fatalf("caption passed = %v, staff %v", captions, staffSent)
	}
	if staff := imagesText(got, true); !strings.HasPrefix(staff, "[Ảnh nhân viên gửi: ") || strings.Contains(staff, "khách gửi") {
		t.Fatalf("staff photo = %q", staff)
	}
	text := imagesText(got, false)
	if !strings.Contains(text, "[Ảnh khách gửi: Màn hình báo: Đơn hàng số") || !strings.Contains(text, "[Ảnh khách gửi: chưa đọc được nội dung ảnh]") {
		t.Fatalf("text = %q", text)
	}
	atts := imageAttachments(got)
	if len(atts) != 2 || atts[0].Type != "image" || atts[0].Description == "" || atts[0].ImageID != "saved-image" || atts[1].ImageID != "" {
		t.Fatalf("attachments = %+v", atts)
	}
}

func TestImageURLsKeepsOnlyZaloImages(t *testing.T) {
	var atts []ZaloWebhookAttachment
	for _, u := range []string{"https://f1.zdn.vn/a.jpg", "http://f1.zdn.vn/b.jpg", "https://evil.example/c.jpg", "https://f1.zdn.vn.evil.example/d.jpg"} {
		var a ZaloWebhookAttachment
		a.Type = "image"
		a.Payload.URL = u
		atts = append(atts, a)
	}
	if got := imageURLs(atts); len(got) != 1 || got[0] != "https://f1.zdn.vn/a.jpg" {
		t.Fatalf("imageURLs = %v", got)
	}
}

func TestVideoURLsUseOriginalClipAndRecognizeVideoFiles(t *testing.T) {
	native := ZaloWebhookAttachment{Type: "video"}
	native.Payload.URL = "https://f4-zvc.zdn.vn/source/video-id"
	native.Payload.Thumbnail = "https://photo.zdn.vn/thumb.jpg"
	file := ZaloWebhookAttachment{Type: "file"}
	file.Payload.URL, file.Payload.Name, file.Payload.Type = "https://do55.dlfl.me/order/demo", "khach-quay.MP4", ""
	image := ZaloWebhookAttachment{Type: "image"}
	image.Payload.URL = "https://photo.zdn.vn/image.jpg"
	foreign := ZaloWebhookAttachment{Type: "video"}
	foreign.Payload.URL = "https://example.com/video.mp4"

	got := videoURLs([]ZaloWebhookAttachment{native, file, image, foreign})
	if len(got) != 2 || got[0] != native.Payload.URL || got[1] != file.Payload.URL {
		t.Fatalf("videoURLs = %v", got)
	}
}

func TestReadInboundVideosKeepsUnreadClips(t *testing.T) {
	original := describeVideo
	t.Cleanup(func() { describeVideo = original })
	describeVideo = func(_ context.Context, _, _, sourceURL, caption string, staff bool) (string, error) {
		if caption != "hàng lỗi chỗ nào" || !staff {
			t.Errorf("caption = %q, staff %v", caption, staff)
		}
		if strings.Contains(sourceURL, "broken") {
			return "", errors.New("invalid video")
		}
		return "Khách xoay sản phẩm và chỉ vào đường may bị bung", nil
	}
	videos := readInboundVideos(context.Background(), "tenant", "channel",
		[]string{"https://f4-zvc.zdn.vn/ok", "https://f4-zvc.zdn.vn/broken"}, "hàng lỗi chỗ nào", true)
	if len(videos) != 2 || videos[0].Description == "" || videos[1].Description != "" {
		t.Fatalf("videos = %+v", videos)
	}
	if staff := videosText(videos, true); !strings.HasPrefix(staff, "[Video nhân viên gửi: ") || strings.Contains(staff, "khách gửi") {
		t.Fatalf("staff clip = %q", staff)
	}
	text := videosText(videos, false)
	if !strings.Contains(text, "[Video khách gửi: Khách xoay sản phẩm") ||
		!strings.Contains(text, "[Video khách gửi: chưa đọc được nội dung video]") {
		t.Fatalf("text = %q", text)
	}
}

func TestComplaintTurnIDStableWithoutMsgID(t *testing.T) {
	var p ZaloWebhookPayload
	p.Sender.ID, p.Timestamp, p.EventName, p.Message.Text = "u1", "1700000000000", "user_send_text", "hàng lỗi"
	a, b := complaintTurnID("ch", p), complaintTurnID("ch", p)
	if a != b || len(a) > 36 {
		t.Fatalf("turn ids %q %q", a, b)
	}
	p.Message.Text = "khác"
	if complaintTurnID("ch", p) == a {
		t.Fatal("different message, same turn id")
	}
	p.Message.MsgID = "m1"
	if complaintTurnID("ch", p) != complaintTurnID("ch", p) {
		t.Fatal("msg_id turn id not stable")
	}
}
