package cloudifyorders

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	vietQRQuickLinkHost          = "img.vietqr.io"
	vietQRQuickLinkMaxAccountLen = 19
	vietQRQuickLinkMaxImageBytes = 1024 * 1024
	vietQRSVGType                = "image/svg+xml"
)

var (
	ErrVietQRPreviewUnavailable = errors.New("không tạo được ảnh xem trước VietQR. Vui lòng thử lại sau")
	vietQRQuickLinkClient       = &http.Client{
		Timeout: 5 * time.Second,
		// Payment details belong only in the request to the fixed provider host.
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
)

type VietQRPreviewInput struct {
	PaymentAccount
	Amount *int64 `json:"amount"`
	Memo   string `json:"memo"`
}

// PreviewVietQR renders unsaved settings through VietQR Quick Link. Longer
// aliases accepted by the existing SDK exceed the hosted Quick Link limit.
func PreviewVietQR(ctx context.Context, input VietQRPreviewInput) ([]byte, string, error) {
	account := input.PaymentAccount.trimmed()
	if err := account.Validate(); err != nil {
		return nil, "", err
	}
	var amount int64
	if input.Amount != nil {
		amount = *input.Amount
		if amount <= 0 || amount > vietQRMaxAmount {
			return nil, "", errors.New("số tiền xem trước phải là số nguyên dương, tối đa 13 chữ số")
		}
	}
	memo := strings.TrimSpace(input.Memo)
	if memo != "" && (len(memo) > vietQRMaxMemo || !vietQRMemoFormat.MatchString(memo)) {
		return nil, "", errors.New("nội dung chuyển khoản tối đa 25 ký tự, chỉ dùng chữ không dấu, số và dấu cách")
	}
	if len(account.AccountNo) > vietQRQuickLinkMaxAccountLen {
		data, err := renderVietQROffline(ctx, account, amount, memo)
		if err != nil {
			return nil, "", ErrVietQRPreviewUnavailable
		}
		return data, "image/png", nil
	}
	svg, err := fetchVietQRQuickLink(ctx, vietQRQuickLinkClient, account, amount, memo)
	return svg, vietQRSVGType, err
}

func fetchVietQRQuickLink(ctx context.Context, client *http.Client, account PaymentAccount, amount int64, memo string) ([]byte, error) {
	query := url.Values{"accountName": {account.AccountName}}
	if amount > 0 {
		query.Set("amount", strconv.FormatInt(amount, 10))
	}
	if memo != "" {
		query.Set("addInfo", memo)
	}
	endpoint := url.URL{
		Scheme:   "https",
		Host:     vietQRQuickLinkHost,
		Path:     "/image/" + account.BankBIN + "-" + account.AccountNo + "-compact2.svg",
		RawQuery: query.Encode(),
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, ErrVietQRPreviewUnavailable
	}
	request.Header.Set("Accept", vietQRSVGType)
	response, err := client.Do(request)
	if err != nil {
		return nil, ErrVietQRPreviewUnavailable
	}
	defer response.Body.Close()
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != http.StatusOK || contentType != vietQRSVGType {
		return nil, ErrVietQRPreviewUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, vietQRQuickLinkMaxImageBytes+1))
	if err != nil || len(data) > vietQRQuickLinkMaxImageBytes {
		return nil, ErrVietQRPreviewUnavailable
	}
	var svg struct {
		XMLName xml.Name `xml:"http://www.w3.org/2000/svg svg"`
	}
	if err := xml.Unmarshal(data, &svg); err != nil {
		return nil, ErrVietQRPreviewUnavailable
	}
	return data, nil
}
