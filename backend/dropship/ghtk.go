package dropship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/pkg"
)

const ghtkProductionBaseURL = "https://services.giaohangtietkiem.vn"

type ghtkCreateRequest struct {
	Products []ghtkProduct `json:"products"`
	Order    ghtkOrder     `json:"order"`
}

type ghtkProduct struct {
	Name     string  `json:"name"`
	Weight   float64 `json:"weight"`
	Quantity int     `json:"quantity"`
	Length   int     `json:"length"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
}

type ghtkOrder struct {
	ID           string `json:"id"`
	PickName     string `json:"pick_name"`
	PickMoney    int64  `json:"pick_money"`
	PickAddress  string `json:"pick_address"`
	PickProvince string `json:"pick_province"`
	PickDistrict string `json:"pick_district,omitempty"`
	PickWard     string `json:"pick_ward"`
	PickStreet   string `json:"pick_street,omitempty"`
	PickPhone    string `json:"pick_tel"`
	Name         string `json:"name"`
	Phone        string `json:"tel"`
	Address      string `json:"address"`
	Province     string `json:"province"`
	District     string `json:"district,omitempty"`
	Ward         string `json:"ward"`
	Street       string `json:"street"`
	FreeShip     int    `json:"is_freeship"`
	Value        int64  `json:"value"`
	Transport    string `json:"transport,omitempty"`
}

type ghtkCreateResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Order   struct {
		PartnerID string        `json:"partner_id"`
		Label     string        `json:"label"`
		StatusID  flexibleInt64 `json:"status_id"`
	} `json:"order"`
	Error struct {
		Code      string `json:"code"`
		PartnerID string `json:"partner_id"`
		Label     string `json:"ghtk_label"`
	} `json:"error"`
}

type ghtkLookupResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Order   struct {
		LabelID    string         `json:"label_id"`
		PartnerID  string         `json:"partner_id"`
		Status     string         `json:"status"`
		StatusText string         `json:"status_text"`
		Modified   string         `json:"modified"`
		ShipMoney  *flexibleInt64 `json:"ship_money"`
		FreeShip   *flexibleInt64 `json:"is_freeship"`
		COD        *flexibleInt64 `json:"pick_money"`
		Insurance  flexibleInt64  `json:"insurance"`
		ExtraFees  []struct {
			Amount flexibleInt64 `json:"amount"`
		} `json:"ext_fees"`
	} `json:"order"`
}

type flexibleInt64 int64

func (n *flexibleInt64) UnmarshalJSON(data []byte) error {
	var number json.Number
	if err := json.Unmarshal(data, &number); err == nil {
		value, err := strconv.ParseInt(number.String(), 10, 64)
		if err == nil {
			*n = flexibleInt64(value)
			return nil
		}
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.New("GHTK amount must be an integer")
	}
	value, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid GHTK amount: %w", err)
	}
	*n = flexibleInt64(value)
	return nil
}

func createGHTK(ctx context.Context, client *http.Client, base string, headers map[string]string, clientRef string, input Input) (CarrierOrder, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = ghtkProductionBaseURL
	}
	payload := ghtkCreateRequest{
		Products: []ghtkProduct{{
			Name:     strings.TrimSpace(input.Parcel.Description),
			Weight:   float64(input.Parcel.WeightGrams) / 1000,
			Quantity: 1,
			Length:   input.Parcel.LengthCM,
			Width:    input.Parcel.WidthCM,
			Height:   input.Parcel.HeightCM,
		}},
		Order: ghtkOrder{
			ID:           strings.TrimSpace(clientRef),
			PickName:     strings.TrimSpace(input.Sender.Name),
			PickMoney:    0,
			PickAddress:  strings.TrimSpace(input.Sender.Address),
			PickProvince: strings.TrimSpace(input.Sender.Province),
			PickDistrict: strings.TrimSpace(input.Sender.District),
			PickWard:     strings.TrimSpace(input.Sender.Ward),
			PickStreet:   strings.TrimSpace(input.Sender.Street),
			PickPhone:    strings.TrimSpace(input.Sender.Phone),
			Name:         strings.TrimSpace(input.Recipient.Name),
			Phone:        strings.TrimSpace(input.Recipient.Phone),
			Address:      strings.TrimSpace(input.Recipient.Address),
			Province:     strings.TrimSpace(input.Recipient.Province),
			District:     strings.TrimSpace(input.Recipient.District),
			Ward:         strings.TrimSpace(input.Recipient.Ward),
			Street:       ghtkStreet(input.Recipient),
			FreeShip:     1,
			Value:        input.Parcel.DeclaredValue,
			Transport:    strings.TrimSpace(input.Parcel.ServiceCode),
		},
	}
	var response ghtkCreateResponse
	err := carrierJSON(ctx, client, http.MethodPost, base+"/services/shipment/order", headers, payload, &response)
	if err != nil {
		return CarrierOrder{}, err
	}
	if response.Success && response.Order.PartnerID == strings.TrimSpace(clientRef) && response.Order.Label != "" {
		return CarrierOrder{Code: response.Order.Label, Status: strconv.FormatInt(int64(response.Order.StatusID), 10)}, nil
	}
	if response.Error.Code == "ORDER_ID_EXIST" && response.Error.PartnerID == strings.TrimSpace(clientRef) && response.Error.Label != "" {
		return lookupGHTK(ctx, client, base, headers, clientRef, response.Error.Label)
	}
	if response.Success {
		return CarrierOrder{}, errCarrier
	}
	return CarrierOrder{}, fmt.Errorf("%w: GHTK: %s", errCarrierRejected, carrierMessage(response.Message))
}

func lookupGHTK(ctx context.Context, client *http.Client, base string, headers map[string]string, clientRef, code string) (CarrierOrder, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = ghtkProductionBaseURL
	}
	lookupCode := strings.TrimSpace(code)
	if lookupCode == "" {
		lookupCode = strings.TrimSpace(clientRef)
	}
	var response ghtkLookupResponse
	if err := carrierJSON(ctx, client, http.MethodGet, base+"/services/shipment/v2/"+url.PathEscape(lookupCode), headers, nil, &response); err != nil {
		return CarrierOrder{}, err
	}
	if !response.Success {
		return CarrierOrder{}, fmt.Errorf("GHTK lookup failed: %s", carrierMessage(response.Message))
	}
	ref := strings.TrimSpace(response.Order.PartnerID)
	if response.Order.LabelID == "" || code != "" && response.Order.LabelID != strings.TrimSpace(code) ||
		clientRef != "" && ref != strings.TrimSpace(clientRef) {
		return CarrierOrder{}, errors.New("GHTK order does not match the requested BBI reference")
	}
	order := CarrierOrder{Code: response.Order.LabelID, Reference: ref, Status: strings.TrimSpace(response.Order.Status)}
	order.BillingTermsUnknown = response.Order.FreeShip == nil || response.Order.COD == nil
	order.BillingTermsMismatch = (response.Order.FreeShip != nil && *response.Order.FreeShip != 1) ||
		(response.Order.COD != nil && *response.Order.COD != 0)
	if response.Order.ShipMoney != nil && !order.BillingTermsUnknown && !order.BillingTermsMismatch {
		fee := int64(*response.Order.ShipMoney) + int64(response.Order.Insurance)
		for _, extra := range response.Order.ExtraFees {
			fee += int64(extra.Amount)
		}
		order.Fee = &fee
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "06-01-02 15:04:05"} {
		if at, err := time.ParseInLocation(layout, response.Order.Modified, pkg.VNLocation); err == nil {
			order.UpdatedAt = &at
			break
		}
	}
	return order, nil
}

func ghtkStreet(address Address) string {
	if street := strings.TrimSpace(address.Street); street != "" {
		return street
	}
	// GHTK requires either street or hamlet. The shared address model has no
	// hamlet field, so retain the operator-provided detailed address here.
	return strings.TrimSpace(address.Address)
}

func carrierMessage(message string) string {
	if message = strings.TrimSpace(message); message != "" {
		return message
	}
	return "unknown response"
}
