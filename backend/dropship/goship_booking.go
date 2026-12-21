package dropship

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Booking through Goship (doc.goship.io/api/shipment/new-location): the
// 2-level addresses (province and ward, new_location = 1), a price quote
// for every carrier on the route (POST /rates), then the booking with the
// quote the user picked (POST /shipments). The shop pays the carrier and the
// recipient pays nothing (payer 1, cod 0), as for every CQA booking.

// Location is one province or ward of a source's address list.
type Location struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// QuoteInput is a route and parcel to price.
type QuoteInput struct {
	Sandbox   *bool   `json:"sandbox"`
	Sender    Address `json:"sender"`
	Recipient Address `json:"recipient"`
	Parcel    Parcel  `json:"parcel"`
}

// Quote is one carrier service a source offers on a route.
type Quote struct {
	ID          string           `json:"id"`
	Carrier     string           `json:"carrier"`
	CarrierName string           `json:"carrier_name"`
	Service     string           `json:"service"`
	Expected    string           `json:"expected"`
	Fee         int64            `json:"fee"`
	OwnAccount  bool             `json:"own_account"`
	SuccessRate *float64         `json:"success_rate,omitempty"`
	Fees        map[string]int64 `json:"fees,omitempty"`
}

var (
	locationCode    = regexp.MustCompile(`^[0-9A-Za-z_-]{1,20}$`)
	quoteID         = regexp.MustCompile(`^[A-Za-z0-9+/=_.:-]{1,200}$`)
	goshipBookingID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
)

// Address lists change rarely; one read serves every booking for a while.
var locationCache = struct {
	sync.Mutex
	entries map[string]cachedLocations
}{entries: map[string]cachedLocations{}}

type cachedLocations struct {
	at    time.Time
	items []Location
}

const locationTTL = 12 * time.Hour

func cachedLocationList(key string, load func() ([]Location, error)) ([]Location, error) {
	locationCache.Lock()
	entry, ok := locationCache.entries[key]
	locationCache.Unlock()
	if ok && time.Since(entry.at) < locationTTL {
		return entry.items, nil
	}
	items, err := load()
	if err != nil {
		return nil, err
	}
	locationCache.Lock()
	if len(locationCache.entries) > 512 {
		locationCache.entries = map[string]cachedLocations{}
	}
	locationCache.entries[key] = cachedLocations{at: time.Now(), items: items}
	locationCache.Unlock()
	return items, nil
}

// goshipLocations reads the new 2-level provinces, or the wards of one.
func goshipLocations(ctx context.Context, client *http.Client, base, token, parent string) ([]Location, error) {
	path := base + "/cities?new_location=1"
	if parent != "" {
		if !locationCode.MatchString(parent) {
			return nil, errInvalid
		}
		path = base + "/cities/" + url.PathEscape(parent) + "/wards"
	}
	return cachedLocationList(path, func() ([]Location, error) {
		var reply struct {
			Data json.RawMessage `json:"data"`
		}
		if err := carrierJSON(ctx, client, http.MethodGet, path, goshipHeaders(token), nil, &reply); err != nil {
			return nil, err
		}
		var rows []struct {
			ID     flexString `json:"id"`
			Name   flexString `json:"name"`
			CityID flexString `json:"city_id"`
		}
		if err := decodeList(reply.Data, &rows); err != nil {
			return nil, errCarrier
		}
		out := make([]Location, 0, len(rows))
		for _, row := range rows {
			code, name := string(row.ID), strings.TrimSpace(string(row.Name))
			if !locationCode.MatchString(code) || name == "" || len(name) > 200 || parent != "" && string(row.CityID) != "" && string(row.CityID) != parent {
				continue
			}
			out = append(out, Location{Code: code, Name: name})
		}
		sort.SliceStable(out, func(i, j int) bool { return foldName(out[i].Name) < foldName(out[j].Name) })
		return out, nil
	})
}

// decodeList reads a JSON list that a source may also send as an object
// with numeric keys (Goship does for sorted rates).
func decodeList[T any](data json.RawMessage, out *[]T) error {
	data = bytes.TrimSpace(data)
	switch {
	case len(data) == 0 || bytes.Equal(data, []byte("null")):
		*out = nil
		return nil
	case data[0] == '[':
		return json.Unmarshal(data, out)
	case data[0] == '{':
		var keyed map[string]T
		if err := json.Unmarshal(data, &keyed); err != nil {
			return err
		}
		keys := make([]string, 0, len(keyed))
		for key := range keyed {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if len(keys[i]) != len(keys[j]) {
				return len(keys[i]) < len(keys[j])
			}
			return keys[i] < keys[j]
		})
		*out = make([]T, 0, len(keys))
		for _, key := range keys {
			*out = append(*out, keyed[key])
		}
		return nil
	}
	return errors.New("not a list")
}

func goshipRoute(input Address) map[string]string {
	return map[string]string{"city": input.ProvinceCode, "ward": input.WardCode}
}

func goshipParcel(p Parcel) map[string]any {
	return map[string]any{
		"cod": 0, "amount": p.DeclaredValue, "weight": p.WeightGrams,
		"width": p.WidthCM, "height": p.HeightCM, "length": p.LengthCM,
	}
}

// goshipQuotes prices the route with every carrier, cheapest first.
func goshipQuotes(ctx context.Context, client *http.Client, base, token string, input QuoteInput) ([]Quote, error) {
	body := map[string]any{"shipment": map[string]any{
		"new_location": 1, "payer": 1,
		"address_from": goshipRoute(input.Sender), "address_to": goshipRoute(input.Recipient),
		"parcel": goshipParcel(input.Parcel),
	}}
	var reply struct {
		Data json.RawMessage `json:"data"`
	}
	if err := carrierJSON(ctx, client, http.MethodPost, base+"/rates", goshipHeaders(token), body, &reply); err != nil {
		return nil, err
	}
	var rates []struct {
		ID               flexString `json:"id"`
		Rate             flexString `json:"rate"`
		OwnAccount       flexNumber `json:"own_account"`
		CarrierName      flexString `json:"carrier_name"`
		CarrierShortName flexString `json:"carrier_short_name"`
		Service          flexString `json:"service"`
		Expected         flexString `json:"expected"`
		TotalFee         flexNumber `json:"total_fee"`
		CODFee           flexNumber `json:"cod_fee"`
		InsuranceFee     flexNumber `json:"insurance_fee"`
		RemoteAreaFee    flexNumber `json:"remote_area_fee"`
		ReturnFee        flexNumber `json:"return_fee"`
		Report           struct {
			SuccessPercent flexNumber `json:"success_percent"`
		} `json:"report"`
	}
	if err := decodeList(reply.Data, &rates); err != nil {
		return nil, errCarrier
	}
	quotes := make([]Quote, 0, len(rates))
	for _, rate := range rates {
		id := string(rate.Rate)
		if id == "" {
			id = string(rate.ID)
		}
		fee, ok := rate.TotalFee.money()
		if !quoteID.MatchString(id) || !ok || *fee < 0 {
			continue
		}
		quote := Quote{
			ID: id, Carrier: brandKey(string(rate.CarrierShortName), string(rate.CarrierName)),
			CarrierName: clip(string(rate.CarrierName), 100), Service: clip(string(rate.Service), 100),
			Expected: clip(string(rate.Expected), 200), Fee: *fee, Fees: map[string]int64{},
		}
		quote.OwnAccount, _ = rate.OwnAccount.flag()
		if percent := rate.Report.SuccessPercent; percent.Set && percent.Value >= 0 && percent.Value <= 100 {
			value := math.Round(percent.Value*10) / 10
			quote.SuccessRate = &value
		}
		for key, value := range map[string]flexNumber{
			"cod_fee": rate.CODFee, "insurance_fee": rate.InsuranceFee, "remote_area_fee": rate.RemoteAreaFee, "return_fee": rate.ReturnFee,
		} {
			if amount, ok := value.money(); ok && *amount > 0 {
				quote.Fees[key] = *amount
			}
		}
		quotes = append(quotes, quote)
	}
	sort.SliceStable(quotes, func(i, j int) bool { return quotes[i].Fee < quotes[j].Fee })
	return quotes, nil
}

func goshipParty(a Address) map[string]string {
	return map[string]string{
		"name": a.Name, "phone": a.Phone, "street": a.Address,
		"city": a.ProvinceCode, "ward": a.WardCode,
	}
}

type goshipBookingUnconfirmed struct{}

func (goshipBookingUnconfirmed) Error() string { return "Goship booking outcome is unconfirmed" }
func (goshipBookingUnconfirmed) Unwrap() error { return errCarrier }

// createGoship books with the picked quote. Goship can accept the request
// and still fail at the carrier (carrier_error): that booking is removed so
// the order can be booked again, and the user sees the carrier's reason.
func createGoship(ctx context.Context, client *http.Client, base, token, ref string, input Input) (CarrierOrder, error) {
	parcel := goshipParcel(input.Parcel)
	parcel["metadata"] = input.Parcel.Description
	body := map[string]any{"shipment": map[string]any{
		"new_location": 1, "rate": input.Quote, "payer": 1, "order_id": ref,
		"address_from": goshipParty(input.Sender), "address_to": goshipParty(input.Recipient),
		"parcel": parcel,
	}}
	var reply struct {
		ID                flexString `json:"id"`
		ShipmentStatus    flexString `json:"shipment_status"`
		ShipmentStatusTxt flexString `json:"shipment_status_txt"`
		COD               flexNumber `json:"cod"`
		TrackingNumber    flexString `json:"tracking_number"`
		Carrier           flexString `json:"carrier"`
		CarrierShortName  flexString `json:"carrier_short_name"`
		CarrierError      flexString `json:"carrier_error"`
		SortingCode       flexString `json:"sorting_code"`
		NewLocation       flexNumber `json:"new_location"`
	}
	headers := goshipHeaders(token)
	if err := carrierJSON(ctx, client, http.MethodPost, base+"/shipments", headers, body, &reply); err != nil {
		var failure *carrierHTTPError
		if errors.As(err, &failure) {
			switch failure.Status {
			case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity:
				// Refused before acceptance: nothing was booked.
				return CarrierOrder{}, errCarrierRejected
			}
		}
		return CarrierOrder{}, err
	}
	code := string(reply.ID)
	if !goshipBookingID.MatchString(code) {
		return CarrierOrder{}, goshipBookingUnconfirmed{}
	}
	if message := strings.TrimSpace(string(reply.CarrierError)); message != "" {
		return CarrierOrder{}, &abandonedBooking{Code: code, Reason: "Goship: " + clip(message, 300)}
	}
	status := string(reply.ShipmentStatus)
	if status == "" {
		return CarrierOrder{}, goshipBookingUnconfirmed{}
	}
	order := CarrierOrder{
		Code: code, Reference: ref, Status: status, StatusLabel: string(reply.ShipmentStatusTxt),
		Carrier: brandKey(string(reply.CarrierShortName), string(reply.Carrier)), TrackingCode: string(reply.TrackingNumber),
		// A booking reply is provisional. Read back both the carrier charge
		// and billing terms before any accounting.
		BillingTermsUnknown: true,
		Details:             map[string]any{"source_code": code, "tracking_code": string(reply.TrackingNumber)},
	}
	if cod, ok := reply.COD.money(); ok {
		order.Details["cod"] = *cod
		order.BillingTermsMismatch = *cod != 0
	}
	if sorting := clip(string(reply.SortingCode), 50); sorting != "" {
		order.Details["sorting_code"] = sorting
	}
	if value, set := reply.NewLocation.flag(); set {
		order.Details["new_location"] = value
	}
	return order, nil
}

var errBookingUnsupported = &Fault{400, "booking_step_unsupported"}

// goshipCancel requires Goship to acknowledge deletion or report that the
// shipment is missing. Ambiguous responses leave the cancellation pending.
func goshipCancel(ctx context.Context, client *http.Client, base, token, code string) error {
	if !goshipBookingID.MatchString(code) {
		return &carrierHTTPError{Status: http.StatusBadRequest}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, base+"/shipments/"+url.PathEscape(code), nil)
	if err != nil {
		return errCarrier
	}
	req.Header.Set("Accept", "application/json")
	for key, value := range goshipHeaders(token) {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return errCarrier
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusNotFound:
		// Verify the Goship response below, since a proxy can also return 404.
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return errCarrier
	case resp.StatusCode >= 400:
		return &carrierHTTPError{Status: resp.StatusCode}
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return errCarrier
	}
	const maxResponseBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(data) > maxResponseBytes {
		return errCarrier
	}
	var reply struct {
		Code    flexNumber `json:"code"`
		Status  flexString `json:"status"`
		Data    flexString `json:"data"`
		Message flexString `json:"message"`
	}
	if json.Unmarshal(data, &reply) != nil {
		return errCarrier
	}
	replied := reply.Code.Value
	if !reply.Code.Set || replied != math.Trunc(replied) {
		return errCarrier
	}
	status := strings.TrimSpace(string(reply.Status))
	if resp.StatusCode == http.StatusOK && replied == http.StatusOK && strings.EqualFold(status, "success") {
		return nil
	}
	// A shipment that is already gone: Goship's documented reply names it in
	// data, the live API sends {"data":[],"message":"Resource Not Found"}.
	if replied == http.StatusNotFound && strings.EqualFold(status, "error") &&
		(strings.EqualFold(string(reply.Data), "resource not found") || strings.EqualFold(string(reply.Message), "resource not found")) {
		return nil
	}
	if replied >= 400 && replied < 500 && strings.EqualFold(status, "error") {
		return &carrierHTTPError{Status: int(replied)}
	}
	return errCarrier
}

// bookingConnection is the enabled connection of the environment a booking
// form works in, with its token.
func (s *Service) bookingConnection(ctx context.Context, tenant, provider string, sandbox *bool) (models.DropshipConnection, string, error) {
	var connection models.DropshipConnection
	if sandbox == nil {
		return connection, "", errInvalid
	}
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND provider = ? AND enabled = ? AND sandbox = ?", tenant, provider, true, *sandbox).
		Take(&connection).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return connection, "", errConnect
	}
	if err != nil {
		return connection, "", err
	}
	token, err := s.carrierToken(connection)
	if err != nil {
		return connection, "", errConnect
	}
	return connection, token, nil
}

// Locations lists a source's provinces, or the wards of one province.
func (s *Service) Locations(ctx context.Context, tenant, provider string, sandbox *bool, parent string) ([]Location, error) {
	profile, ok := sourceProfile(provider)
	if !ok || profile.locations == nil {
		return nil, errBookingUnsupported
	}
	if parent = strings.TrimSpace(parent); parent != "" && !locationCode.MatchString(parent) {
		return nil, errInvalid
	}
	connection, token, err := s.bookingConnection(ctx, tenant, provider, sandbox)
	if err != nil {
		return nil, err
	}
	items, err := profile.locations(ctx, s.Client, carrierBase(connection), token, parent)
	if err != nil {
		return nil, s.sourceFault(ctx, profile, connection, token, err)
	}
	return items, nil
}

// Quotes prices a route with every carrier the source offers.
func (s *Service) Quotes(ctx context.Context, tenant, provider string, input QuoteInput) ([]Quote, error) {
	profile, ok := sourceProfile(provider)
	if !ok || profile.quotes == nil {
		return nil, errBookingUnsupported
	}
	if !sourceLocated(&input.Sender) || !sourceLocated(&input.Recipient) || !validParcelSize(input.Parcel) {
		return nil, errInvalid
	}
	connection, token, err := s.bookingConnection(ctx, tenant, provider, input.Sandbox)
	if err != nil {
		return nil, err
	}
	quotes, err := profile.quotes(ctx, s.Client, carrierBase(connection), token, input)
	if err != nil {
		var failure *carrierHTTPError
		if errors.As(err, &failure) && failure.Status == http.StatusUnprocessableEntity {
			return nil, &Fault{422, "quote_route_invalid"}
		}
		return nil, s.sourceFault(ctx, profile, connection, token, err)
	}
	return quotes, nil
}
