package dropship

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func createGHN(ctx context.Context, client *http.Client, base, token, shopID, ref string, input Input) (CarrierOrder, error) {
	a, p := input.Recipient, input.Parcel
	service := 2
	if p.WeightGrams >= 20000 {
		service = 5
	}
	body := map[string]any{
		"payment_type_id": 1, "cod_amount": 0, "required_note": "KHONGCHOXEMHANG",
		"client_order_code": ref, "to_name": a.Name, "to_phone": a.Phone, "to_address": a.Address,
		"to_province_name": a.Province, "to_district_name": a.District, "to_ward_name": a.Ward,
		"is_new_to_address": a.District == "", "service_type_id": service,
		"content": p.Description, "weight": p.WeightGrams, "length": p.LengthCM, "width": p.WidthCM,
		"height": p.HeightCM, "insurance_value": p.DeclaredValue,
		"items": []map[string]any{{"name": p.Description, "quantity": 1, "weight": p.WeightGrams,
			"length": p.LengthCM, "width": p.WidthCM, "height": p.HeightCM}},
	}
	if from := input.Sender; from.Name != "" {
		body["from_name"], body["from_phone"], body["from_address"] = from.Name, from.Phone, from.Address
		body["from_province_name"], body["from_district_name"], body["from_ward_name"] = from.Province, from.District, from.Ward
		body["is_new_from_address"] = from.District == ""
	}
	var reply struct {
		Code int `json:"code"`
		Data struct {
			OrderCode string `json:"order_code"`
		} `json:"data"`
	}
	headers := map[string]string{"Token": token, "ShopId": shopID}
	if err := carrierJSON(ctx, client, http.MethodPost, base+"/create", headers, body, &reply); err != nil {
		var failure *carrierHTTPError
		if errors.As(err, &failure) && ghnRejectedBeforeCreation(failure) {
			return CarrierOrder{}, errCarrierRejected
		}
		return CarrierOrder{}, err
	}
	if reply.Code != http.StatusOK || reply.Data.OrderCode == "" {
		return CarrierOrder{}, errCarrier
	}
	return CarrierOrder{Code: reply.Data.OrderCode, Status: "ready_to_pick"}, nil
}

func ghnRejectedBeforeCreation(failure *carrierHTTPError) bool {
	switch failure.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return true
	case http.StatusBadRequest:
		switch failure.code {
		case "USER_ERR_COMMON", "PHONE_INVALID", "CLIENT_NOT_OWNER_OF_SHOP", "ROUTE_NOT_FOUND_SERVICE", "SERVICE_NOT_FOUND_CONFIG_FEE":
			return true
		}
	}
	return false
}

func lookupGHN(ctx context.Context, client *http.Client, base, token, shopID, ref string) (CarrierOrder, error) {
	return readGHN(ctx, client, base, token, shopID, ref, "")
}

func lookupGHNByCode(ctx context.Context, client *http.Client, base, token, shopID, code string) (CarrierOrder, error) {
	return readGHN(ctx, client, base, token, shopID, "", code)
}

func readGHN(ctx context.Context, client *http.Client, base, token, shopID, ref, code string) (CarrierOrder, error) {
	headers := map[string]string{"Token": token, "ShopId": shopID}
	var detail struct {
		Code int `json:"code"`
		Data struct {
			OrderCode string     `json:"order_code"`
			ClientRef string     `json:"client_order_code"`
			ShopID    int64      `json:"shop_id"`
			Status    string     `json:"status"`
			UpdatedAt *time.Time `json:"updated_date"`
			Payer     *int64     `json:"payment_type_id"`
			COD       *int64     `json:"cod_amount"`
			FailedCOD *int64     `json:"cod_failed_amount"`
		} `json:"data"`
	}
	path := "/detail-by-client-code?" + url.Values{"client_order_code": {ref}}.Encode()
	if code != "" {
		path = "/detail?" + url.Values{"order_code": {code}}.Encode()
	}
	if err := carrierJSON(ctx, client, http.MethodGet, base+path, headers, nil, &detail); err != nil {
		return CarrierOrder{}, err
	}
	if detail.Code != http.StatusOK || detail.Data.OrderCode == "" || strconv.FormatInt(detail.Data.ShopID, 10) != shopID ||
		ref != "" && detail.Data.ClientRef != ref || code != "" && detail.Data.OrderCode != code {
		return CarrierOrder{}, errCarrier
	}
	order := CarrierOrder{Code: detail.Data.OrderCode, Reference: detail.Data.ClientRef, Status: detail.Data.Status, UpdatedAt: detail.Data.UpdatedAt}
	order.BillingTermsUnknown = detail.Data.Payer == nil || detail.Data.COD == nil
	order.BillingTermsMismatch = (detail.Data.Payer != nil && *detail.Data.Payer != 1) ||
		(detail.Data.COD != nil && *detail.Data.COD != 0) ||
		(detail.Data.FailedCOD != nil && *detail.Data.FailedCOD != 0)
	if order.BillingTermsUnknown || order.BillingTermsMismatch {
		return order, nil
	}
	var fees struct {
		Code int `json:"code"`
		Data struct {
			OrderCode string `json:"order_code"`
			Detail    *struct {
				Total *int64 `json:"total"`
			} `json:"detail"`
		} `json:"data"`
	}
	path = base + "/soc?" + url.Values{"order_code": {order.Code}}.Encode()
	if err := carrierJSON(ctx, client, http.MethodGet, path, headers, nil, &fees); err == nil &&
		fees.Code == http.StatusOK && fees.Data.OrderCode == order.Code && fees.Data.Detail != nil {
		order.Fee = fees.Data.Detail.Total
	}
	return order, nil
}
