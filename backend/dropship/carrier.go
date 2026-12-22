package dropship

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type Address struct {
	Name         string `json:"name"`
	Phone        string `json:"phone"`
	Address      string `json:"address"`
	Province     string `json:"province"`
	District     string `json:"district"`
	Ward         string `json:"ward"`
	Street       string `json:"street"`
	ProvinceCode string `json:"province_code"`
	DistrictCode string `json:"district_code"`
	WardCode     string `json:"ward_code"`
	ProvinceID   int    `json:"province_id"`
	DistrictID   int    `json:"district_id"`
	WardID       int    `json:"ward_id"`
}

type Parcel struct {
	Description   string `json:"description"`
	WeightGrams   int    `json:"weight_grams"`
	LengthCM      int    `json:"length_cm"`
	WidthCM       int    `json:"width_cm"`
	HeightCM      int    `json:"height_cm"`
	DeclaredValue int64  `json:"declared_value"`
	ServiceCode   string `json:"service_code"`
}

type Input struct {
	// Optional stale-form guard. Only the server setting decides whether to bill.
	ExpectedAccounting *bool   `json:"expected_accounting,omitempty"`
	Sandbox            *bool   `json:"sandbox"`
	RequestID          string  `json:"request_id"`
	Provider           string  `json:"provider"`
	CRMGroupID         string  `json:"crm_group_id"`
	CustomerCode       string  `json:"customer_code"`
	OrderReference     string  `json:"order_reference"`
	Recipient          Address `json:"recipient"`
	Sender             Address `json:"sender"`
	Parcel             Parcel  `json:"parcel"`
	// Quote is the id of the price quote the user picked, for a source that
	// books from quotes (Booking.Quotes).
	Quote string `json:"quote"`
}

type CarrierOrder struct {
	Code                 string
	Reference            string
	Status               string
	Fee                  *int64
	UpdatedAt            *time.Time
	BillingTermsUnknown  bool
	BillingTermsMismatch bool
	// Carrier is the brand that moves the parcel when the source is an
	// aggregator (Goship); empty means the source itself.
	Carrier string
	// TrackingCode is the carrier's own code for the parcel when it differs
	// from Code (the source's code).
	TrackingCode string
	TrackingURL  string
	// StatusLabel is the source's own wording of Status; Phase is set when
	// the source's flags say more than the code (a lost parcel).
	StatusLabel string
	Phase       string
	// Details are display fields keyed by the detail catalog. They are
	// merged into the shipment's details; a nil value removes a key.
	Details map[string]any
	// Events are status changes to add to the shipment's timeline. A status
	// without events is recorded as one event.
	Events []ShipmentEvent
	// Source names how the update arrived on the timeline: webhook or
	// lookup (the default).
	Source string
}

var errCarrier = errors.New("carrier response could not be verified")

// Only vendor responses that explicitly reject creation can allow the same
// CQA reference to be edited and resubmitted.
var errCarrierRejected = errors.New("carrier rejected shipment creation")

type carrierHTTPError struct {
	Status int
	code   string
}

func (e *carrierHTTPError) Error() string { return fmt.Sprintf("carrier HTTP status %d", e.Status) }

var carrierClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func carrierJSON(ctx context.Context, client *http.Client, method, target string, headers map[string]string, payload, result any) error {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return errCarrier
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return errCarrier
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return errCarrier
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &carrierHTTPError{Status: resp.StatusCode}
		if resp.StatusCode == http.StatusBadRequest {
			// Read only machine-readable rejection metadata. The response body
			// can contain order details and must never be retained or logged.
			const maxErrorBytes = 16 << 10
			var rejection struct {
				Status int             `json:"code"`
				Code   string          `json:"code_message"`
				Data   json.RawMessage `json:"data"`
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes+1))
			if err == nil && len(data) <= maxErrorBytes && json.Unmarshal(data, &rejection) == nil &&
				rejection.Status == resp.StatusCode && bytes.Equal(rejection.Data, []byte("null")) {
				failure.code = rejection.Code
			}
		}
		return failure
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, result) != nil {
		return errCarrier
	}
	return nil
}

func carrierBase(connection models.DropshipConnection) string {
	switch connection.Provider {
	case "vnpost":
		if connection.Sandbox {
			return vnpostSandboxBaseURL
		}
	case "ghn":
		if connection.Sandbox {
			return "https://dev-online-gateway.ghn.vn/shiip/public-api/v2/shipping-order"
		}
		return "https://online-gateway.ghn.vn/shiip/public-api/v2/shipping-order"
	case "viettelpost":
		if connection.Sandbox {
			return "https://partnerdev.viettelpost.vn"
		}
		return "https://partner.viettelpost.vn"
	case "ghtk":
		if connection.Sandbox {
			return "https://services-staging.ghtklab.com"
		}
		return ghtkProductionBaseURL
	case "goship":
		if connection.Sandbox {
			return goshipSandboxBaseURL
		}
		return goshipProductionBaseURL
	}
	return ""
}

func (s *Service) carrierToken(connection models.DropshipConnection) (string, error) {
	token, err := pkg.Decrypt(connection.Token, s.Key)
	if err != nil || !validToken(string(token)) {
		return "", errCarrier
	}
	return string(token), nil
}

func validToken(token string) bool {
	return token != "" && len(token) <= 2048 && strings.IndexFunc(token, func(r rune) bool {
		return r <= 32 || r >= 127
	}) == -1
}

func (s *Service) createOrder(ctx context.Context, connection models.DropshipConnection, token, ref string, input Input) (CarrierOrder, error) {
	base := carrierBase(connection)
	switch connection.Provider {
	case "ghn":
		return createGHN(ctx, s.Client, base, token, connection.ShopID, ref, input)
	case "vnpost":
		if !connection.Sandbox {
			return CarrierOrder{}, errCarrier
		}
		var contract string
		if len(connection.PartnerCode) != 0 {
			value, err := pkg.Decrypt(connection.PartnerCode, s.Key)
			if err != nil || !validToken(string(value)) {
				return CarrierOrder{}, errCarrierRejected
			}
			contract = string(value)
		}
		return createVNPost(ctx, s.Client, base, token, connection.ShopID, contract, ref, input)
	case "viettelpost":
		return createViettel(ctx, s.Client, base, token, ref, input)
	case "ghtk":
		headers, err := s.ghtkHeaders(connection, token)
		if err != nil {
			return CarrierOrder{}, errCarrierRejected
		}
		return createGHTK(ctx, s.Client, base, headers, ref, input)
	case "goship":
		return createGoship(ctx, s.Client, base, token, ref, input)
	default:
		return CarrierOrder{}, errCarrier
	}
}

// lookupOrder reads one booking back. skip names source codes that are not
// this booking (attempts CQA abandoned) when the lookup goes by reference.
func (s *Service) lookupOrder(ctx context.Context, connection models.DropshipConnection, ref, code string, skip ...string) (CarrierOrder, error) {
	token, err := s.carrierToken(connection)
	if err != nil {
		return CarrierOrder{}, err
	}
	base := carrierBase(connection)
	switch connection.Provider {
	case "ghn":
		if code != "" {
			order, err := lookupGHNByCode(ctx, s.Client, base, token, connection.ShopID, code)
			if err != nil || ref != "" && order.Reference != ref {
				return CarrierOrder{}, errCarrier
			}
			return order, nil
		}
		return lookupGHN(ctx, s.Client, base, token, connection.ShopID, ref)
	case "vnpost":
		if !connection.Sandbox {
			return CarrierOrder{}, errCarrier
		}
		return lookupVNPost(ctx, s.Client, base, token, connection.ShopID, ref, code)
	case "ghtk":
		headers, err := s.ghtkHeaders(connection, token)
		if err != nil {
			return CarrierOrder{}, err
		}
		return lookupGHTK(ctx, s.Client, base, headers, ref, code)
	case "goship":
		return lookupGoship(ctx, s.Client, base, token, ref, code, skip...)
	default:
		return CarrierOrder{}, errCarrier
	}
}

func (s *Service) ghtkHeaders(connection models.DropshipConnection, token string) (map[string]string, error) {
	headers := map[string]string{"Token": token}
	if len(connection.PartnerCode) != 0 {
		code, err := pkg.Decrypt(connection.PartnerCode, s.Key)
		if err != nil || !validToken(string(code)) {
			return nil, errCarrier
		}
		headers["X-Client-Source"] = string(code)
	}
	return headers, nil
}
