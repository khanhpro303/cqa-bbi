package dropship

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"unicode/utf8"
)

// BookingDraft is a booking the staff assistant prepared from what staff
// wrote. It never books: the web booking form opens filled with it (the
// draft rides in the link's fragment, which browsers do not send to the
// server), and staff check it, pick a quote and book as usual.
type BookingDraft struct {
	Provider       string       `json:"provider,omitempty"`
	CustomerCode   string       `json:"customer_code"`
	Group          string       `json:"group,omitempty"`
	OrderReference string       `json:"order_reference"`
	Recipient      DraftAddress `json:"recipient"`
	Parcel         DraftParcel  `json:"parcel"`
}

type DraftAddress struct {
	Name     string `json:"name"`
	Phone    string `json:"phone"`
	Address  string `json:"address"`
	Province string `json:"province"`
	District string `json:"district,omitempty"`
	Ward     string `json:"ward"`
	Street   string `json:"street,omitempty"`
}

// DraftParcel: 0 leaves the form's default.
type DraftParcel struct {
	Description   string `json:"description"`
	WeightGrams   int    `json:"weight_grams,omitempty"`
	LengthCM      int    `json:"length_cm,omitempty"`
	WidthCM       int    `json:"width_cm,omitempty"`
	HeightCM      int    `json:"height_cm,omitempty"`
	DeclaredValue int64  `json:"declared_value,omitempty"`
}

var errDraftReference = &Fault{422, "dropship_order_reference_invalid"}

// Normalize trims the draft and checks it against the booking form's
// limits. missing names the required fields staff still have to give.
func (d *BookingDraft) Normalize() (missing []string, err error) {
	texts := []struct {
		key      string
		value    *string
		max      int
		required bool
	}{
		{"provider", &d.Provider, 24, false},
		{"customer_code", &d.CustomerCode, 50, true},
		{"group", &d.Group, 255, false},
		{"order_reference", &d.OrderReference, 80, true},
		{"recipient.name", &d.Recipient.Name, 160, true},
		{"recipient.phone", &d.Recipient.Phone, 20, true},
		{"recipient.address", &d.Recipient.Address, 500, true},
		{"recipient.province", &d.Recipient.Province, 120, true},
		{"recipient.district", &d.Recipient.District, 120, false},
		{"recipient.ward", &d.Recipient.Ward, 120, true},
		{"recipient.street", &d.Recipient.Street, 160, false},
		{"parcel.description", &d.Parcel.Description, 250, true},
	}
	for _, text := range texts {
		*text.value = strings.TrimSpace(*text.value)
		if utf8.RuneCountInString(*text.value) > text.max || strings.ContainsAny(*text.value, "\x00\r\n") {
			return nil, errInvalid
		}
		if text.required && *text.value == "" {
			missing = append(missing, text.key)
		}
	}
	if d.Provider != "" {
		if profile, ok := sourceProfile(d.Provider); !ok || !profile.CanCreate {
			return nil, errInvalid
		}
	}
	// The booking takes the reference as the carriers print it (validateInput).
	if d.OrderReference != "" && !safeRef.MatchString(d.OrderReference) {
		return nil, errDraftReference
	}
	p := d.Parcel
	if p.WeightGrams < 0 || p.WeightGrams > 50000 || p.LengthCM < 0 || p.LengthCM > 200 || p.WidthCM < 0 || p.WidthCM > 200 ||
		p.HeightCM < 0 || p.HeightCM > 200 || p.DeclaredValue < 0 || p.DeclaredValue > 5000000 {
		return nil, errInvalid
	}
	return missing, nil
}

// DraftLink is the booking page of base (the app's address) with the draft
// in its fragment.
func DraftLink(base, tenant string, d BookingDraft) string {
	data, _ := json.Marshal(d)
	return strings.TrimRight(base, "/") + "/" + url.PathEscape(tenant) + "/dropship?tab=create#draft=" +
		base64.RawURLEncoding.EncodeToString(data)
}
