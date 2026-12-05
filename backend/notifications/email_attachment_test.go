package notifications

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func TestBuildMIMEWithAttachmentParses(t *testing.T) {
	pdf := bytes.Repeat([]byte("%PDF-1.4 đối soát "), 40)
	raw, err := buildMIMEWithAttachment("BBI <ketoan@bbi.vn>", []string{"kh@example.com"}, "Đối soát tháng 11/2026\r\nBcc: x@evil.test",
		"<p>Kính gửi</p>", EmailAttachment{Filename: "DoiSoat_Thang11_KH01_XuatNgay_30112026_1000.pdf", ContentType: "application/pdf", Data: pdf})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" {
		t.Fatal("subject line break must not add headers")
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if !strings.HasPrefix(subject, "Đối soát tháng 11/2026") {
		t.Fatalf("subject %q", subject)
	}
	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/mixed" {
		t.Fatalf("content type %q %v", mediaType, err)
	}
	reader := multipart.NewReader(msg.Body, params["boundary"])
	var parts []string
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		parts = append(parts, part.Header.Get("Content-Type"))
		if strings.HasPrefix(part.Header.Get("Content-Type"), "application/pdf") {
			if !bytes.Equal(body, pdf) || !strings.Contains(part.Header.Get("Content-Disposition"), "DoiSoat_Thang11_KH01") {
				t.Fatal("attachment does not round-trip")
			}
		}
	}
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "text/html") {
		t.Fatalf("parts %v", parts)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatal("line longer than SMTP allows")
		}
	}
}
