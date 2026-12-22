package dropship

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Goship (doc.goship.io) books and tracks parcels of many carriers through
// one API and one webhook. CQA uses it as the single webhook source for every
// carrier: a Goship webhook is signed with the account's client secret
// (x-goship-hmac-sha256), so its status, fee and flags are trusted once the
// signature matches. The shipment search API reads a shipment back on demand
// with its full history.

const (
	goshipSandboxBaseURL    = "https://sandbox.goship.io/api/v2"
	goshipProductionBaseURL = "https://api.goship.io/api/v2"
	goshipSignatureHeader   = "X-Goship-Hmac-Sha256"
)

var goshipVN = time.FixedZone("ICT", 7*60*60)

// goshipBlank reports a value Goship sends for "not known yet": an empty
// text or the text "NULL" (a booking's carrier_code and tracking_number until
// the carrier assigns one). Both decoders below read it as absent.
func goshipBlank(text string) bool { return text == "" || strings.EqualFold(text, "null") }

// flexString accepts a JSON string, number, bool or null.
type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*s = ""
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		if text = strings.TrimSpace(text); goshipBlank(text) {
			text = ""
		}
		*s = flexString(text)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err == nil {
		*s = flexString(number.String())
		return nil
	}
	var flag bool
	if err := json.Unmarshal(data, &flag); err == nil {
		*s = flexString(strconv.FormatBool(flag))
		return nil
	}
	// Objects and arrays (a carrier error) keep their compact JSON text.
	var compact bytes.Buffer
	if err := json.Compact(&compact, data); err != nil {
		return err
	}
	*s = flexString(compact.String())
	return nil
}

// flexNumber accepts a JSON number or numeric string; Set reports presence.
type flexNumber struct {
	Value float64
	Set   bool
}

func (n *flexNumber) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*n = flexNumber{}
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		var text string
		if json.Unmarshal(data, &text) != nil {
			return fmt.Errorf("not a number")
		}
		if text = strings.TrimSpace(text); goshipBlank(text) {
			*n = flexNumber{}
			return nil
		}
		number = json.Number(text)
	}
	value, err := number.Float64()
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("not a number")
	}
	*n = flexNumber{Value: value, Set: true}
	return nil
}

// money returns a whole đồng amount within the shipment's bounds.
func (n flexNumber) money() (*int64, bool) {
	if !n.Set || math.Abs(n.Value) > 9999999999999 {
		return nil, false
	}
	value := int64(math.Round(n.Value))
	return &value, true
}

func (n flexNumber) flag() (bool, bool) { return n.Value != 0, n.Set }

// goshipEvent is a webhook payload: a status update (gcode) or a booking
// error (shipment_code).
type goshipEvent struct {
	GCode             flexString `json:"gcode"`
	ShipmentCode      flexString `json:"shipment_code"`
	Code              flexString `json:"code"`
	OrderID           flexString `json:"order_id"`
	Weight            flexNumber `json:"weight"`
	Fee               flexNumber `json:"fee"`
	COD               flexNumber `json:"cod"`
	Payer             flexNumber `json:"payer"`
	Status            flexString `json:"status"`
	ShipmentStatus    flexString `json:"shipment_status"`
	StatusText        flexString `json:"status_text"`
	Message           flexString `json:"message"`
	TrackingURL       flexString `json:"tracking_url"`
	Description       flexString `json:"description"`
	SortingCode       flexString `json:"sorting_code"`
	ReturnSortingCode flexString `json:"return_sorting_code"`
	IsReturn          flexNumber `json:"is_return"`
	IsPartDelivery    flexNumber `json:"is_part_delivery"`
	IsLost            flexNumber `json:"is_lost"`
	CarrierShortName  flexString `json:"carrier_short_name"`
	AmountReturnShop  flexNumber `json:"amount_return_shop"`
	UpdateTime        flexNumber `json:"update_time"`
	NewLocation       flexNumber `json:"new_location"`
	Error             flexString `json:"error"`
	CarrierError      flexString `json:"carrier_error"`
	// extra keeps scalar fields this version does not know, so a field
	// Goship adds later reaches the details (staff only) without a release.
	extra map[string]any
}

// goshipKnownKeys are the payload keys goshipEvent reads.
var goshipKnownKeys = map[string]bool{
	"gcode": true, "shipment_code": true, "code": true, "order_id": true, "weight": true, "fee": true, "cod": true,
	"payer": true, "status": true, "shipment_status": true, "status_text": true, "message": true, "tracking_url": true,
	"description": true, "sorting_code": true, "return_sorting_code": true, "is_return": true, "is_part_delivery": true,
	"is_lost": true, "carrier_short_name": true, "amount_return_shop": true, "update_time": true, "new_location": true,
	"error": true, "carrier_error": true,
}

var detailKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

func parseGoshipEvent(body []byte) (goshipEvent, error) {
	var event goshipEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return event, errInvalid
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(body, &all); err != nil {
		return event, errInvalid
	}
	keys := make([]string, 0, len(all))
	for key := range all {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if goshipKnownKeys[key] || !detailKeyPattern.MatchString(key) || strings.HasPrefix(key, "_") {
			continue
		}
		var value flexString
		if json.Unmarshal(all[key], &value) != nil || value == "" || strings.HasPrefix(string(value), "{") || strings.HasPrefix(string(value), "[") {
			continue
		}
		if event.extra == nil {
			event.extra = map[string]any{}
		}
		if len(event.extra) < 20 {
			event.extra[key] = clip(string(value), 200)
		}
	}
	return event, nil
}

func goshipTime(seconds flexNumber) *time.Time {
	if !seconds.Set || seconds.Value <= 0 || seconds.Value > 1e11 {
		return nil
	}
	at := time.Unix(int64(seconds.Value), 0).UTC()
	return &at
}

func safeTrackingURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 500 {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return parsed.String()
}

// goshipTrackingURL keeps the carrier's tracking page only with the
// carrier's code: until the carrier assigns one, Goship builds the link from
// its placeholder (…?order_code=NULL).
func goshipTrackingURL(code, link flexString) string {
	if code == "" {
		return ""
	}
	return string(link)
}

// order turns a status webhook into the common update.
func (e goshipEvent) order() (CarrierOrder, error) {
	code := string(e.GCode)
	status := string(e.Status)
	if code == "" || status == "" || len(code) > 100 || len(status) > 100 || len(e.OrderID) > 100 {
		return CarrierOrder{}, errInvalid
	}
	at := goshipTime(e.UpdateTime)
	order := CarrierOrder{
		Code: code, Reference: string(e.OrderID), Status: status, UpdatedAt: at,
		Carrier: brandKey(string(e.CarrierShortName), ""), TrackingCode: string(e.Code),
		TrackingURL: goshipTrackingURL(e.Code, e.TrackingURL), StatusLabel: string(e.StatusText), Source: sourceWebhook,
	}
	if fee, ok := e.Fee.money(); ok && *fee >= 0 {
		order.Fee = fee
	}
	cod, codKnown := e.COD.money()
	payer, payerKnown := e.Payer.money()
	order.BillingTermsUnknown = !codKnown || !payerKnown
	order.BillingTermsMismatch = codKnown && *cod != 0 || payerKnown && *payer != 1
	details := map[string]any{
		"source_code": code, "tracking_code": string(e.Code), "sorting_code": string(e.SortingCode),
		"return_sorting_code": string(e.ReturnSortingCode), "message": string(e.Message),
	}
	if codKnown {
		details["cod"] = *cod
	}
	if payerKnown {
		details["payer"] = *payer
	}
	if amount, ok := e.AmountReturnShop.money(); ok {
		details["amount_return_shop"] = *amount
	}
	if e.Weight.Set && e.Weight.Value >= 0 && e.Weight.Value < 1e7 {
		details["weight"] = math.Round(e.Weight.Value)
	}
	for key, flag := range map[string]flexNumber{"is_return": e.IsReturn, "is_part_delivery": e.IsPartDelivery, "is_lost": e.IsLost, "new_location": e.NewLocation} {
		if value, set := flag.flag(); set {
			details[key] = value
		}
	}
	if _, known := statusOf("goship", status); !known {
		switch {
		case truthy(details["is_lost"]):
			details[detailPhaseHint] = PhaseException
		case truthy(details["is_return"]):
			details[detailPhaseHint] = PhaseReturning
		default:
			details[detailPhaseHint] = nil
		}
	} else {
		details[detailPhaseHint] = nil
	}
	// Unknown fields only add keys: a catalog key (which may reach
	// customers) is never taken from them, so recipient_phone stays masked.
	for key, value := range e.extra {
		if _, catalogued := detailField(key); catalogued {
			continue
		}
		if _, set := details[key]; !set {
			details[key] = value
		}
	}
	order.Details = details
	description := string(e.Description)
	if description == "" {
		description = string(e.Message)
	}
	order.Events = []ShipmentEvent{{Code: status, Label: string(e.StatusText), Description: description, At: at}}
	return order, nil
}

// errorOrder turns a booking-error webhook into an update of the saved
// shipment it names; ok is false when Goship saved no shipment.
func (e goshipEvent) errorOrder() (CarrierOrder, bool) {
	code := string(e.ShipmentCode)
	if code == "" || len(code) > 100 {
		return CarrierOrder{}, false
	}
	// A booking error is Goship's "Đơn lỗi" (1000) whatever status the
	// shipment had; that status stays in the details for staff.
	status := "1000"
	at := goshipTime(e.UpdateTime)
	// The error texts are internal (raw carrier replies): they stay in the
	// staff-only details, never in the timeline customers can read.
	return CarrierOrder{
		Code: code, Reference: string(e.OrderID), Status: status, UpdatedAt: at, Source: sourceWebhook,
		BillingTermsUnknown: true,
		Details: map[string]any{"source_code": code, "source_status": string(e.ShipmentStatus),
			"error": string(e.Error), "carrier_error": string(e.CarrierError)},
		Events: []ShipmentEvent{{Code: status, Label: "Lỗi tạo vận đơn", Phase: PhaseException, At: at}},
	}, true
}

// verifyGoshipSignature checks x-goship-hmac-sha256: the base64 (or hex)
// HMAC-SHA256 of the body with the client secret. Goship signs the JSON it
// encodes; the raw body is tried first, then its compact and PHP
// json_encode forms in case a proxy re-encoded it.
func verifyGoshipSignature(body []byte, signature string, secret []byte) bool {
	signature = strings.TrimSpace(signature)
	if signature == "" || len(signature) > 256 || len(secret) == 0 {
		return false
	}
	forms := [][]byte{body}
	var compact bytes.Buffer
	if json.Compact(&compact, body) == nil && !bytes.Equal(compact.Bytes(), body) {
		forms = append(forms, compact.Bytes())
	}
	if php, err := phpJSONEncode(body); err == nil && !bytes.Equal(php, body) {
		forms = append(forms, php)
	}
	for _, form := range forms {
		mac := hmac.New(sha256.New, secret)
		mac.Write(form)
		sum := mac.Sum(nil)
		for _, want := range []string{base64.StdEncoding.EncodeToString(sum), hex.EncodeToString(sum)} {
			if subtle.ConstantTimeCompare([]byte(signature), []byte(want)) == 1 ||
				len(want) == 64 && subtle.ConstantTimeCompare([]byte(strings.ToLower(signature)), []byte(want)) == 1 {
				return true
			}
		}
	}
	return false
}

// signGoship is the signature Goship sends for body.
func signGoship(body, secret []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// phpJSONEncode re-encodes JSON the way PHP's json_encode does by default:
// compact, keys in their original order, "/" escaped and non-ASCII as \u
// escapes.
func phpJSONEncode(body []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var out bytes.Buffer
	if err := phpEncodeValue(decoder, &out); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return out.Bytes(), nil
}

func phpEncodeValue(decoder *json.Decoder, out *bytes.Buffer) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch value := token.(type) {
	case json.Delim:
		closing := json.Delim('}')
		if value == '[' {
			closing = ']'
		}
		out.WriteByte(byte(value))
		first := true
		for decoder.More() {
			if !first {
				out.WriteByte(',')
			}
			first = false
			if value == '{' {
				key, err := decoder.Token()
				if err != nil {
					return err
				}
				text, ok := key.(string)
				if !ok {
					return errors.New("object key")
				}
				phpEncodeString(text, out)
				out.WriteByte(':')
			}
			if err := phpEncodeValue(decoder, out); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != closing {
			return errors.New("unbalanced JSON")
		}
		out.WriteByte(byte(closing))
	case string:
		phpEncodeString(value, out)
	case json.Number:
		out.WriteString(value.String())
	case bool:
		out.WriteString(strconv.FormatBool(value))
	case nil:
		out.WriteString("null")
	}
	return nil
}

func phpEncodeString(value string, out *bytes.Buffer) {
	out.WriteByte('"')
	for _, r := range value {
		switch {
		case r == '"':
			out.WriteString(`\"`)
		case r == '\\':
			out.WriteString(`\\`)
		case r == '/':
			out.WriteString(`\/`)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case r == '\t':
			out.WriteString(`\t`)
		case r == '\b':
			out.WriteString(`\b`)
		case r == '\f':
			out.WriteString(`\f`)
		case r < 0x20 || r > 0x7e:
			if r == utf8.RuneError {
				r = 0xfffd
			}
			if r > 0xffff {
				hi, lo := utf16.EncodeRune(r)
				fmt.Fprintf(out, `\u%04x\u%04x`, hi, lo)
			} else {
				fmt.Fprintf(out, `\u%04x`, r)
			}
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte('"')
}

// goshipWebhook verifies and applies one Goship delivery.
func (s *Service) goshipWebhook(ctx context.Context, connection models.DropshipConnection, in WebhookRequest) error {
	kind, _, _ := mime.ParseMediaType(in.ContentType)
	if kind != "" && kind != "application/json" && kind != "text/plain" {
		return errInvalid
	}
	secret, err := pkg.Decrypt(connection.WebhookSecret, s.Key)
	if err != nil || len(secret) == 0 || !verifyGoshipSignature(in.Body, in.Signature, secret) {
		return errWebhookUnauthorized
	}
	s.noteWebhook(ctx, connection.ID)
	event, err := parseGoshipEvent(in.Body)
	if err != nil {
		return err
	}
	if event.GCode == "" {
		// A booking error names the shipment Goship saved (or nothing to
		// track). A shipment CQA has not seen yet still lands, in the
		// "exception" phase, so staff see the failed booking.
		order, ok := event.errorOrder()
		if !ok {
			return nil
		}
		_, err = s.syncCarrier(ctx, carrierHint(connection), order, false, &connection)
		return err
	}
	order, err := event.order()
	if err != nil {
		return err
	}
	_, err = s.syncCarrier(ctx, carrierHint(connection), order, false, &connection)
	return err
}

// noteWebhook records that the connection received an authenticated
// delivery, for the connection's health line.
func (s *Service) noteWebhook(ctx context.Context, connectionID string) {
	if s.DB == nil {
		return
	}
	_ = s.DB.WithContext(ctx).Model(&models.DropshipConnection{}).Where("id = ?", connectionID).
		UpdateColumn("last_webhook_at", time.Now().UTC()).Error
}

// goshipShipment is one shipment of the search API.
type goshipShipment struct {
	ID               flexString    `json:"id"`
	OrderID          flexString    `json:"order_id"`
	CarrierName      flexString    `json:"carrier_name"`
	CarrierShortName flexString    `json:"carrier_short_name"`
	CarrierCode      flexString    `json:"carrier_code"`
	ServiceName      flexString    `json:"service_name"`
	Expected         flexString    `json:"expected"`
	InsuranceFee     flexNumber    `json:"insurrance_fee"`
	ReturnFee        flexNumber    `json:"return_fee"`
	ReDeliveryFee    flexNumber    `json:"re_delivery_fee"`
	OverweightFee    flexNumber    `json:"overweight_fee"`
	AmountReturnShop flexNumber    `json:"amount_return_shop"`
	CODFee           flexNumber    `json:"cod_fee"`
	DeliveryFee      flexNumber    `json:"delivery_fee"`
	TotalFee         flexNumber    `json:"total_fee"`
	COD              flexNumber    `json:"cod"`
	StatusCode       flexString    `json:"status_code"`
	StatusText       flexString    `json:"status_text"`
	StatusDesc       flexString    `json:"status_desc"`
	Payer            flexNumber    `json:"payer"`
	TrackingURL      flexString    `json:"tracking_url"`
	NewLocation      flexNumber    `json:"new_location"`
	UpdatedAt        flexString    `json:"updated_at"`
	AddressFrom      goshipAddress `json:"address_from"`
	AddressTo        goshipAddress `json:"address_to"`
	Parcel           struct {
		Name     flexString `json:"name"`
		Weight   flexNumber `json:"weight"`
		Metadata flexString `json:"metadata"`
	} `json:"parcel"`
	History []struct {
		Status      flexString `json:"status"`
		StatusText  flexString `json:"status_text"`
		StatusDesc  flexString `json:"status_desc"`
		UpdatedTime flexNumber `json:"updated_time"`
	} `json:"history"`
}

type goshipAddress struct {
	Name     flexString `json:"name"`
	Phone    flexString `json:"phone"`
	Ward     flexString `json:"ward"`
	District flexString `json:"district"`
	City     flexString `json:"city"`
}

func (a goshipAddress) area() string {
	var parts []string
	for _, part := range []flexString{a.Ward, a.District, a.City} {
		if text := strings.TrimSpace(string(part)); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, ", ")
}

// maskPhone keeps the last three digits: enough to tell recipients apart.
func maskPhone(phone string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	if len(digits) < 6 {
		return ""
	}
	return strings.Repeat("•", len(digits)-3) + digits[len(digits)-3:]
}

func (g goshipShipment) order() (CarrierOrder, error) {
	code, status := string(g.ID), string(g.StatusCode)
	if code == "" || status == "" {
		return CarrierOrder{}, errCarrier
	}
	order := CarrierOrder{
		Code: code, Reference: string(g.OrderID), Status: status, StatusLabel: string(g.StatusText),
		Carrier: brandKey(string(g.CarrierShortName), string(g.CarrierName)), TrackingCode: string(g.CarrierCode),
		TrackingURL: goshipTrackingURL(g.CarrierCode, g.TrackingURL), Source: sourceLookup,
	}
	if fee, ok := g.TotalFee.money(); ok && *fee >= 0 {
		order.Fee = fee
	}
	cod, codKnown := g.COD.money()
	payer, payerKnown := g.Payer.money()
	order.BillingTermsUnknown = !codKnown || !payerKnown
	order.BillingTermsMismatch = codKnown && *cod != 0 || payerKnown && *payer != 1
	details := map[string]any{
		"source_code": code, "tracking_code": string(g.CarrierCode), "service_name": string(g.ServiceName),
		"expected": string(g.Expected), "recipient_name": string(g.AddressTo.Name),
		"recipient_phone": maskPhone(string(g.AddressTo.Phone)), "recipient_area": g.AddressTo.area(),
		"sender_area": g.AddressFrom.area(), "parcel_name": string(g.Parcel.Name), "note": string(g.Parcel.Metadata),
	}
	for key, value := range map[string]flexNumber{
		"delivery_fee": g.DeliveryFee, "cod_fee": g.CODFee, "insurance_fee": g.InsuranceFee, "return_fee": g.ReturnFee,
		"re_delivery_fee": g.ReDeliveryFee, "overweight_fee": g.OverweightFee, "amount_return_shop": g.AmountReturnShop,
	} {
		if amount, ok := value.money(); ok {
			details[key] = *amount
		}
	}
	if codKnown {
		details["cod"] = *cod
	}
	if payerKnown {
		details["payer"] = *payer
	}
	if g.Parcel.Weight.Set && g.Parcel.Weight.Value >= 0 && g.Parcel.Weight.Value < 1e7 {
		details["weight"] = math.Round(g.Parcel.Weight.Value)
	}
	if value, set := g.NewLocation.flag(); set {
		details["new_location"] = value
	}
	order.Details = details
	var latest *time.Time
	for _, item := range g.History {
		at := goshipTime(item.UpdatedTime)
		if item.Status == "" {
			continue
		}
		order.Events = append(order.Events, ShipmentEvent{Code: string(item.Status), Label: string(item.StatusText), Description: string(item.StatusDesc), At: at})
		if at != nil && (latest == nil || at.After(*latest)) {
			latest = at
		}
	}
	if latest == nil {
		if at, err := time.ParseInLocation("02/01/2006 15:04", string(g.UpdatedAt), goshipVN); err == nil {
			at = at.UTC()
			latest = &at
		}
	}
	order.UpdatedAt = latest
	if len(order.Events) == 0 {
		order.Events = []ShipmentEvent{{Code: status, Label: string(g.StatusText), Description: string(g.StatusDesc), At: latest}}
	}
	return order, nil
}

func goshipHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// lookupGoship reads a shipment back by its Goship code (or the partner's
// order code when the Goship code is not known yet).
func lookupGoship(ctx context.Context, client *http.Client, base, token, ref, code string, skip ...string) (CarrierOrder, error) {
	query := code
	if query == "" {
		query = ref
	}
	if query == "" || len(query) > 100 {
		return CarrierOrder{}, errCarrier
	}
	var reply struct {
		Code int              `json:"code"`
		Data []goshipShipment `json:"data"`
	}
	path := base + "/shipments/search?" + url.Values{"code": {query}}.Encode()
	if err := carrierJSON(ctx, client, http.MethodGet, path, goshipHeaders(token), nil, &reply); err != nil {
		return CarrierOrder{}, err
	}
	for _, item := range reply.Data {
		if code != "" && string(item.ID) != code || code == "" && (string(item.OrderID) != ref || slices.Contains(skip, string(item.ID))) {
			continue
		}
		if ref != "" && string(item.OrderID) != "" && string(item.OrderID) != ref {
			return CarrierOrder{}, errCarrier
		}
		return item.order()
	}
	return CarrierOrder{}, errCarrier
}

// RemoteWebhook is one webhook subscription at the source.
type RemoteWebhook struct {
	ID       string `json:"id"`
	Event    string `json:"event"`
	Endpoint string `json:"endpoint"`
	Ours     bool   `json:"ours"`
}

func listGoshipWebhooks(ctx context.Context, client *http.Client, base, token, ours string) ([]RemoteWebhook, error) {
	var reply struct {
		Data []struct {
			ID       flexString `json:"id"`
			Event    flexString `json:"event"`
			Endpoint flexString `json:"endpoint"`
		} `json:"data"`
	}
	if err := carrierJSON(ctx, client, http.MethodGet, base+"/webhooks", goshipHeaders(token), nil, &reply); err != nil {
		return nil, err
	}
	hooks := make([]RemoteWebhook, 0, len(reply.Data))
	for _, item := range reply.Data {
		hooks = append(hooks, RemoteWebhook{ID: string(item.ID), Event: string(item.Event), Endpoint: string(item.Endpoint), Ours: ours != "" && string(item.Endpoint) == ours})
	}
	return hooks, nil
}

// simulatedGoshipPayload is the payload of a sandbox webhook test: Goship's
// sandbox sends no webhooks, so CQA signs a sample one with the account's
// secret and runs it through the same intake.
func simulatedGoshipPayload(code, status string, at time.Time) ([]byte, error) {
	def, ok := statusOf("goship", status)
	if !ok {
		return nil, errInvalid
	}
	if code == "" {
		var raw [5]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		code = "GSSIM" + strings.ToUpper(hex.EncodeToString(raw[:]))
	}
	tracking := "SIM" + strings.TrimPrefix(code, "GSSIM")
	payload := map[string]any{
		"gcode": code, "new_location": 1, "code": tracking, "order_id": "SIM-" + tracking,
		"weight": "500", "fee": "32000", "cod": "0", "payer": "1", "status": status, "status_text": def.Label,
		"message": "Webhook giả lập từ CQA (sandbox)", "tracking_url": "https://donhang.ghn.vn/?order_code=" + tracking,
		"description": def.Label, "sorting_code": "SIM-01", "return_sorting_code": "", "is_return": boolInt(def.Phase == PhaseReturning || def.Phase == PhaseReturned),
		"is_part_delivery": boolInt(status == "916"), "is_lost": boolInt(status == "917"), "carrier_short_name": "ghnv3",
		"amount_return_shop": -32000, "update_time": at.Unix(),
	}
	return json.Marshal(payload)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
