package cloudifyorders

import (
	"errors"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type vietQRPreviewTransport func(*http.Request) (*http.Response, error)

func (f vietQRPreviewTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestVietQRQuickLinkImage(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`
	account := PaymentAccount{BankBIN: "970415", AccountNo: "00123456789", AccountName: "Công ty mẫu & kho"}
	for _, tt := range []struct {
		name, contentType, body string
		amount                  int64
		memo                    string
		status                  int
		wantError               bool
	}{
		{name: "open amount and memo", contentType: vietQRSVGType, body: svg, status: http.StatusOK},
		{name: "populated amount and memo", contentType: vietQRSVGType + "; charset=UTF-8", body: svg, amount: 17_000, memo: "S084 Ship", status: http.StatusOK},
		{name: "rate limit", contentType: "text/html", body: "busy", status: http.StatusTooManyRequests, wantError: true},
		{name: "unexpected content type", contentType: "text/html", body: svg, status: http.StatusOK, wantError: true},
		{name: "different XML root", contentType: vietQRSVGType, body: `<html/>`, status: http.StatusOK, wantError: true},
		{name: "incomplete markup", contentType: vietQRSVGType, body: `<svg xmlns="http://www.w3.org/2000/svg">`, status: http.StatusOK, wantError: true},
		{name: "over response limit", contentType: vietQRSVGType, body: svg + strings.Repeat(" ", vietQRQuickLinkMaxImageBytes), status: http.StatusOK, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &http.Client{Transport: vietQRPreviewTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Host != "img.vietqr.io" ||
					req.URL.Path != "/image/970415-00123456789-compact2.svg" || req.Header.Get("Accept") != vietQRSVGType {
					t.Fatalf("unexpected VietQR preview request: %s %s", req.Method, req.URL)
				}
				query := req.URL.Query()
				if query.Get("accountName") != account.AccountName {
					t.Fatal("did not encode the entered account name")
				}
				if tt.amount == 0 && (query.Has("amount") || query.Has("addInfo")) {
					t.Fatal("optional fields were sent without user input")
				}
				if tt.amount != 0 && (query.Get("amount") != "17000" || query.Get("addInfo") != tt.memo) {
					t.Fatal("did not encode the entered amount and memo")
				}
				return &http.Response{StatusCode: tt.status, Header: http.Header{"Content-Type": {tt.contentType}}, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})}
			result, err := fetchVietQRQuickLink(t.Context(), client, account, tt.amount, tt.memo)
			if tt.wantError {
				if !errors.Is(err, ErrVietQRPreviewUnavailable) || result != nil {
					t.Fatalf("expected a provider error, got %v", err)
				}
			} else if err != nil || string(result) != svg {
				t.Fatalf("did not return the provider image: %v", err)
			}
		})
	}
}

func TestVietQRPreviewLongAliasUsesOfflineSDK(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node runtime unavailable")
	}
	helper, err := vietQRHelperPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(helper), "node_modules", "vietqr", "package.json")); errors.Is(err, os.ErrNotExist) {
		t.Skip("VietQR dependencies not installed; run npm ci in vietqr-node")
	} else if err != nil {
		t.Fatal(err)
	}
	account := PaymentAccount{BankBIN: "970415", AccountNo: "EGO123456789012345678", AccountName: "Công ty mẫu"}
	image, contentType, err := PreviewVietQR(t.Context(), VietQRPreviewInput{PaymentAccount: account})
	if err != nil || contentType != "image/png" {
		t.Fatalf("expected offline PNG preview without amount or memo, got %s, %v", contentType, err)
	}
	if _, err := png.DecodeConfig(strings.NewReader(string(image))); err != nil {
		t.Fatalf("offline preview is not a valid PNG: %v", err)
	}
}
