package dropship

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Contract test against the real Goship sandbox (doc.goship.io). It runs
// only when GOSHIP_SANDBOX_TOKEN holds a dev-shop.goship.io access token, so
// CI stays offline. It books one sandbox shipment and deletes it again.
//
//	GOSHIP_SANDBOX_TOKEN=eyJ... go test ./dropship -run TestGoshipSandboxContract -v
func TestGoshipSandboxContract(t *testing.T) {
	token := strings.TrimSpace(os.Getenv("GOSHIP_SANDBOX_TOKEN"))
	if token == "" {
		t.Skip("GOSHIP_SANDBOX_TOKEN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, base := carrierClient, goshipSandboxBaseURL

	pick := func(items []Location, name string) Location {
		t.Helper()
		for _, item := range items {
			if strings.Contains(item.Name, name) {
				return item
			}
		}
		t.Fatalf("%q not in %d locations", name, len(items))
		return Location{}
	}
	provinces, err := goshipLocations(ctx, client, base, token, "")
	if err != nil || len(provinces) < 30 {
		t.Fatalf("provinces: %d, %v", len(provinces), err)
	}
	hcm, hanoi := pick(provinces, "Hồ Chí Minh"), pick(provinces, "Hà Nội")
	hcmWards, err := goshipLocations(ctx, client, base, token, hcm.Code)
	if err != nil || len(hcmWards) == 0 {
		t.Fatalf("wards of %s: %v", hcm.Code, err)
	}
	hanoiWards, err := goshipLocations(ctx, client, base, token, hanoi.Code)
	if err != nil || len(hanoiWards) == 0 {
		t.Fatalf("wards of %s: %v", hanoi.Code, err)
	}
	sender := Address{Name: "Kho CQA test", Phone: "0913131313", Address: "195 Thach Ban", ProvinceCode: hcm.Code, WardCode: hcmWards[0].Code}
	recipient := Address{Name: "Nguoi nhan test", Phone: "0912121212", Address: "51 Le Dai Hanh", ProvinceCode: hanoi.Code, WardCode: hanoiWards[0].Code}
	parcel := Parcel{Description: "CQA sandbox contract test", WeightGrams: 500, LengthCM: 20, WidthCM: 15, HeightCM: 10, DeclaredValue: 300000}

	quotes, err := goshipQuotes(ctx, client, base, token, QuoteInput{Sender: sender, Recipient: recipient, Parcel: parcel})
	if err != nil || len(quotes) == 0 {
		t.Fatalf("quotes: %d, %v", len(quotes), err)
	}
	for i := 1; i < len(quotes); i++ {
		if quotes[i].Fee < quotes[i-1].Fee {
			t.Fatalf("quotes not cheapest first: %+v", quotes)
		}
	}

	ref := "DSTEST" + strings.ToUpper(strings.ReplaceAll(time.Now().UTC().Format("060102150405.000"), ".", ""))
	order, err := createGoship(ctx, client, base, token, ref, Input{Quote: quotes[0].ID, Sender: sender, Recipient: recipient, Parcel: parcel})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = goshipCancel(context.Background(), client, base, token, order.Code) })
	if order.Status == "" || order.Reference != ref {
		t.Fatalf("create reply: %+v", order)
	}
	// Before the carrier assigns its code Goship sends the text "NULL".
	if strings.EqualFold(order.TrackingCode, "null") {
		t.Errorf("tracking code kept Goship's placeholder %q", order.TrackingCode)
	}

	found, err := lookupGoship(ctx, client, base, token, ref, order.Code)
	if err != nil || found.Code != order.Code || found.Fee == nil || *found.Fee != quotes[0].Fee {
		t.Fatalf("lookup: %+v, %v", found, err)
	}
	if strings.EqualFold(found.TrackingCode, "null") || strings.Contains(strings.ToLower(found.TrackingURL), "=null") {
		t.Errorf("lookup kept Goship's placeholder: code %q, url %q", found.TrackingCode, found.TrackingURL)
	}
	if len(found.Events) == 0 || found.Events[0].At == nil || time.Since(*found.Events[0].At).Abs() > 10*time.Minute {
		t.Errorf("history time is not a UNIX time near now: %+v", found.Events)
	}

	if err := goshipCancel(ctx, client, base, token, order.Code); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	// Staff may have deleted it on Goship first: an already deleted
	// shipment must count as cancelled so the order can be booked again.
	if err := goshipCancel(ctx, client, base, token, order.Code); err != nil {
		t.Errorf("cancel of a deleted shipment: %v", err)
	}

	if _, err := listGoshipWebhooks(ctx, client, base, token, ""); err != nil {
		t.Fatalf("webhooks: %v", err)
	}
}
