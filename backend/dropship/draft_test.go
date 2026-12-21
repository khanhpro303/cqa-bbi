package dropship

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestBookingDraftLink(t *testing.T) {
	draft := BookingDraft{
		CustomerCode: " KH1 ", Group: "Nhóm Lan", OrderReference: "DH000016",
		Recipient: DraftAddress{Name: "Chị Lan", Phone: "0901234567", Address: "12 Lê Lợi", Province: "TP. Hồ Chí Minh", Ward: "Phường Bến Thành"},
		Parcel:    DraftParcel{Description: "Mũ bảo hiểm", WeightGrams: 800},
	}
	missing, err := draft.Normalize()
	if err != nil || len(missing) != 0 || draft.CustomerCode != "KH1" {
		t.Fatalf("normalize = %v %v %+v", missing, err, draft)
	}
	link := DraftLink("https://app.example/", "tenant 1", draft)
	parsed, err := url.Parse(link)
	if err != nil || parsed.Host != "app.example" || parsed.Path != "/tenant 1/dropship" || parsed.RawQuery != "tab=create" ||
		!strings.HasPrefix(parsed.Fragment, "draft=") {
		t.Fatalf("link = %s", link)
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(parsed.Fragment, "draft="))
	var back BookingDraft
	if err != nil || json.Unmarshal(data, &back) != nil || back.Recipient.Ward != "Phường Bến Thành" || back.Parcel.WeightGrams != 800 {
		t.Fatalf("fragment = %s (%v)", data, err)
	}

	empty := BookingDraft{Parcel: DraftParcel{WeightGrams: 500}}
	if missing, err := empty.Normalize(); err != nil || len(missing) != 8 {
		t.Fatalf("missing = %v, %v", missing, err)
	}
	for _, bad := range []BookingDraft{
		{Provider: "nope"},
		{Parcel: DraftParcel{WeightGrams: 60000}},
		{Recipient: DraftAddress{Name: "a\nb"}},
		{OrderReference: strings.Repeat("x", 81)},
	} {
		if _, err := bad.Normalize(); !errors.Is(err, errInvalid) {
			t.Fatalf("accepted %+v", bad)
		}
	}
	// The booking takes the reference as carriers print it: no diacritics.
	accented := BookingDraft{OrderReference: "ĐH000016"}
	if _, err := accented.Normalize(); !errors.Is(err, errDraftReference) {
		t.Fatalf("accented reference err = %v", err)
	}
}
