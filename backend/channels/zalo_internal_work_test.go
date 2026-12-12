package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func TestSendInternalWorkMentionUsesTrustedGroupMention(t *testing.T) {
	var checks, requests int
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "access"}, func(r *http.Request) (*http.Response, error) {
		requests++
		if checks != requests || r.Method != http.MethodPost || r.URL.Path != "/v3.0/oa/group/message" {
			t.Fatalf("request was not authorized or used wrong endpoint: checks=%d requests=%d %s %s", checks, requests, r.Method, r.URL.Path)
		}
		var payload struct {
			Recipient map[string]string `json:"recipient"`
			Message   map[string]string `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if len(payload.Recipient) != 1 || payload.Recipient["group_id"] != "sales-group" ||
			payload.Message["text"] != "[@10001] Đã báo khách chưa? (@other-uid] không được tag." {
			t.Fatalf("unexpected mention payload: %#v", payload)
		}
		return jsonResponse(`{"error":0,"data":{"message_id":"mention-receipt","group_id":"sales-group"}}`), nil
	})
	id, err := adapter.SendInternalWorkMention(t.Context(), "sales-group", "10001", "Đã báo khách chưa? [@other-uid] không được tag.", func(context.Context) error {
		checks++
		return nil
	})
	if err != nil || id != "mention-receipt" || checks != 1 || requests != 1 {
		t.Fatalf("id=%q err=%v checks=%d requests=%d", id, err, checks, requests)
	}
}

func TestSendInternalWorkMediaUploadsAndSendsPDF(t *testing.T) {
	pdf := []byte("%PDF-1.7\nfake-promotion")
	var checks, requests int
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "access"}, func(r *http.Request) (*http.Response, error) {
		requests++
		if checks != requests || strings.Join(r.Header["access_token"], "") != "access" {
			t.Fatalf("request arrived without current authorization")
		}
		switch r.URL.Path {
		case "/v2.0/oa/upload/file":
			part, err := nextInternalWorkTestPart(r)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(part)
			if part.FileName() != "KM2702.pdf" || part.Header.Get("Content-Type") != "application/pdf" || !bytes.Equal(body, pdf) {
				t.Fatalf("unexpected PDF upload: filename=%q type=%q body=%q", part.FileName(), part.Header.Get("Content-Type"), body)
			}
			return jsonResponse(`{"error":0,"data":{"token":"pdf-token"}}`), nil
		case "/v3.0/oa/group/message":
			var payload struct {
				Recipient map[string]string `json:"recipient"`
				Message   struct {
					Attachment struct {
						Type    string            `json:"type"`
						Payload map[string]string `json:"payload"`
					} `json:"attachment"`
				} `json:"message"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Recipient["group_id"] != "sales-group" ||
				payload.Message.Attachment.Type != "file" || payload.Message.Attachment.Payload["token"] != "pdf-token" {
				t.Fatalf("unexpected PDF send payload: %#v err=%v", payload, err)
			}
			return jsonResponse(`{"error":0,"data":{"message_id":"pdf-receipt","group_id":"sales-group"}}`), nil
		default:
			t.Fatalf("unexpected request path %q", r.URL.Path)
			return nil, nil
		}
	})
	id, err := adapter.SendInternalWorkMedia(t.Context(), "sales-group", true, "../../KM2702.PDF", pdf, func(context.Context) error {
		checks++
		return nil
	})
	if err != nil || id != "pdf-receipt" || checks != 2 || requests != 2 {
		t.Fatalf("id=%q err=%v checks=%d requests=%d", id, err, checks, requests)
	}
}

func TestSendInternalWorkMediaUploadsAndSendsImage(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 64)...)
	var requests int
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "access"}, func(r *http.Request) (*http.Response, error) {
		requests++
		switch r.URL.Path {
		case "/v2.0/oa/upload/image":
			part, err := nextInternalWorkTestPart(r)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(part)
			if part.FileName() != "CTKM KM2701.png" || part.Header.Get("Content-Type") != "image/png" || !bytes.Equal(body, png) {
				t.Fatalf("unexpected image upload: filename=%q type=%q", part.FileName(), part.Header.Get("Content-Type"))
			}
			return jsonResponse(`{"error":0,"data":{"attachment_id":"image-attachment"}}`), nil
		case "/v3.0/oa/message/cs":
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			recipient := payload["recipient"].(map[string]any)
			attachment := payload["message"].(map[string]any)["attachment"].(map[string]any)
			media := attachment["payload"].(map[string]any)["elements"].([]any)[0].(map[string]any)
			if recipient["user_id"] != "10001" || attachment["type"] != "template" || media["attachment_id"] != "image-attachment" {
				t.Fatalf("unexpected image send payload: %#v", payload)
			}
			return jsonResponse(`{"error":0,"data":{"message_id":"image-receipt","user_id":"10001"}}`), nil
		default:
			t.Fatalf("unexpected request path %q", r.URL.Path)
			return nil, nil
		}
	})
	id, err := adapter.SendInternalWorkMedia(t.Context(), "10001", false, "CTKM KM2701.jpeg", png, func(context.Context) error { return nil })
	if err != nil || id != "image-receipt" || requests != 2 {
		t.Fatalf("id=%q err=%v requests=%d", id, err, requests)
	}
}

func TestSendInternalWorkDeniedBeforeAnyRequest(t *testing.T) {
	var requests int
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "access"}, func(r *http.Request) (*http.Response, error) {
		requests++
		return jsonResponse(`{"error":0}`), nil
	})
	denied := errors.New("assignment denied")
	_, err := adapter.SendInternalWorkMention(t.Context(), "sales-group", "10002", "Nhắc task", func(context.Context) error { return denied })
	if !errors.Is(err, denied) || requests != 0 {
		t.Fatalf("mention err=%v requests=%d", err, requests)
	}
	pdf := []byte("%PDF-1.7\nfake")
	_, err = adapter.SendInternalWorkMedia(t.Context(), "sales-group", true, "KM2612.pdf", pdf, func(context.Context) error { return denied })
	if !errors.Is(err, denied) || requests != 0 {
		t.Fatalf("media err=%v requests=%d", err, requests)
	}
}

func TestSendInternalWorkMediaRejectsUnsupportedAndKeepsAmbiguity(t *testing.T) {
	adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "access"}, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/upload/") {
			return jsonResponse(`{"error":0,"data":{"token":"pdf-token"}}`), nil
		}
		return nil, errors.New("unknown delivery outcome")
	})
	if _, err := adapter.SendInternalWorkMedia(t.Context(), "sales-group", true, "script.html", []byte("<html>"), func(context.Context) error { return nil }); !errors.Is(err, ErrInternalWorkMediaUnsupported) {
		t.Fatalf("unsupported error=%v", err)
	}
	if _, err := adapter.SendInternalWorkMedia(t.Context(), "sales-group", true, "KM2702.pdf", []byte("%PDF-1.7\nfake"), func(context.Context) error { return nil }); !errors.Is(err, ErrInternalWorkSendUnconfirmed) {
		t.Fatalf("ambiguous send error=%v", err)
	}
}

func TestInternalWorkRequestsDoNotFollowRedirects(t *testing.T) {
	pdf := []byte("%PDF-1.7\nfake")
	redirect := func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect,
			Header:     http.Header{"Location": {"https://redirect.invalid/capture"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":0}`)),
			Request:    r,
		}, nil
	}

	t.Run("mention send", func(t *testing.T) {
		var requests int
		var forwardedToken string
		adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "secret-access"}, func(r *http.Request) (*http.Response, error) {
			requests++
			if r.URL.Host == "redirect.invalid" {
				forwardedToken = r.Header.Get("access_token")
			}
			return redirect(r)
		})
		_, err := adapter.SendInternalWorkMention(t.Context(), "sales-group", "10001", "Nhắc task", func(context.Context) error { return nil })
		if !errors.Is(err, ErrInternalWorkSendUnconfirmed) || requests != 1 || forwardedToken != "" {
			t.Fatalf("err=%v requests=%d forwarded_token=%q", err, requests, forwardedToken)
		}
	})

	t.Run("media upload", func(t *testing.T) {
		var requests int
		var forwardedToken string
		adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "secret-access"}, func(r *http.Request) (*http.Response, error) {
			requests++
			if r.URL.Host == "redirect.invalid" {
				forwardedToken = r.Header.Get("access_token")
			}
			return redirect(r)
		})
		_, err := adapter.SendInternalWorkMedia(t.Context(), "sales-group", true, "KM2702.pdf", pdf, func(context.Context) error { return nil })
		if !errors.Is(err, ErrInternalWorkUnavailable) || requests != 1 || forwardedToken != "" {
			t.Fatalf("err=%v requests=%d forwarded_token=%q", err, requests, forwardedToken)
		}
	})

	t.Run("media send", func(t *testing.T) {
		var requests int
		var forwardedToken string
		adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "secret-access"}, func(r *http.Request) (*http.Response, error) {
			requests++
			if r.URL.Host == "redirect.invalid" {
				forwardedToken = r.Header.Get("access_token")
			}
			if r.URL.Path == "/v2.0/oa/upload/file" {
				return jsonResponse(`{"error":0,"data":{"token":"pdf-token"}}`), nil
			}
			return redirect(r)
		})
		_, err := adapter.SendInternalWorkMedia(t.Context(), "sales-group", true, "KM2702.pdf", pdf, func(context.Context) error { return nil })
		if !errors.Is(err, ErrInternalWorkSendUnconfirmed) || requests != 2 || forwardedToken != "" {
			t.Fatalf("err=%v requests=%d forwarded_token=%q", err, requests, forwardedToken)
		}
	})
}

func TestInternalWorkSendRejectsUnboundedOrInvalidEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "oversized", body: strings.Repeat(" ", maxZaloInternalWorkResponse+1)},
		{name: "missing error", body: `{"data":{"message_id":"receipt","group_id":"sales-group"}}`},
		{name: "trailing json", body: `{"error":0,"data":{"message_id":"receipt","group_id":"sales-group"}} {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := newTestZaloAdapter(ZaloOACredentials{AccessToken: "access"}, func(*http.Request) (*http.Response, error) {
				return jsonResponse(tc.body), nil
			})
			_, err := adapter.SendInternalWorkMention(t.Context(), "sales-group", "10001", "Nhắc task", func(context.Context) error { return nil })
			if !errors.Is(err, ErrInternalWorkSendUnconfirmed) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestValidateInternalWorkMediaEnforcesMIMEAndProviderLimits(t *testing.T) {
	jpeg := append([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, bytes.Repeat([]byte{0}, 32)...)
	mediaType, filename, endpoint, err := validateInternalWorkMedia("unsafe/../campaign.png", jpeg)
	if err != nil || mediaType != "image/jpeg" || filename != "campaign.jpg" || !strings.HasSuffix(endpoint, "/upload/image") {
		t.Fatalf("validated JPEG: type=%q filename=%q endpoint=%q err=%v", mediaType, filename, endpoint, err)
	}
	for _, tc := range []struct {
		name string
		file string
		data []byte
	}{
		{"spoofed extension", "campaign.pdf", []byte("not a PDF")},
		{"oversized PDF", "campaign.pdf", append([]byte("%PDF-1.7\n"), make([]byte, MaxZaloInternalWorkPDFBytes)...)},
		{"oversized image", "campaign.png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, MaxZaloInternalWorkImageBytes)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := validateInternalWorkMedia(tc.file, tc.data); !errors.Is(err, ErrInternalWorkMediaUnsupported) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func nextInternalWorkTestPart(r *http.Request) (*multipart.Part, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	return reader.NextPart()
}
