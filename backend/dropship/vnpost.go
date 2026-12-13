package dropship

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

const vnpostSandboxBaseURL = "https://my-uat.vnpost.vn/MYVNP_API"

type vnpostOrder struct {
	ItemCode      string `json:"itemCode"`
	Status        int    `json:"status"`
	SaleOrderCode string `json:"saleOrderCode"`
	SenderCode    string `json:"senderCode"`
	TotalFee      *int64 `json:"totalFee"`
	CODAmount     *int64 `json:"codAmount"`
}

func (o vnpostOrder) matches(customerCode, ref string) bool {
	return o.SenderCode == customerCode && o.SaleOrderCode == ref &&
		o.ItemCode != "" && o.Status > 0 && (o.CODAmount == nil || *o.CODAmount == 0)
}

func createVNPost(ctx context.Context, client *http.Client, base, token, customerCode, contract, ref string, input Input) (CarrierOrder, error) {
	a, b, p := input.Sender, input.Recipient, input.Parcel
	addressCode := func(value string) string {
		if value == "" {
			return "VNPOST"
		}
		return value
	}
	request := map[string]any{
		"orderCreationStatus": 1, "type": "GUI", "customerCode": customerCode,
		"informationOrder": map[string]any{
			"senderName": a.Name, "senderPhone": a.Phone, "senderAddress": a.Address,
			"senderProvinceCode": a.ProvinceCode, "senderProvinceName": a.Province,
			"senderDistrictCode": addressCode(a.DistrictCode), "senderDistrictName": a.District,
			"senderCommuneCode": a.WardCode, "senderCommuneName": a.Ward,
			"receiverName": b.Name, "receiverPhone": b.Phone, "receiverAddress": b.Address,
			"receiverProvinceCode": b.ProvinceCode, "receiverProvinceName": b.Province,
			"receiverDistrictCode": addressCode(b.DistrictCode), "receiverDistrictName": b.District,
			"receiverCommuneCode": b.WardCode, "receiverCommuneName": b.Ward,
			"serviceCode": p.ServiceCode, "addonService": []any{}, "additionRequest": []any{},
			"saleOrderCode": ref, "contentNote": p.Description, "weight": p.WeightGrams,
			"length": p.LengthCM, "width": p.WidthCM, "height": p.HeightCM,
			"vehicle": "BO", "sendType": "1", "isBroken": "0", "deliveryTime": "N", "deliveryRequire": "1",
		},
	}
	if contract != "" {
		request["contractCode"] = contract
	}
	var reply vnpostOrder
	if err := carrierJSON(ctx, client, http.MethodPost, base+"/CreateOrder", map[string]string{"token": token}, request, &reply); err != nil {
		return CarrierOrder{}, err
	}
	if !reply.matches(customerCode, ref) {
		return CarrierOrder{}, errCarrier
	}
	return CarrierOrder{Code: reply.ItemCode, Status: strconv.Itoa(reply.Status), Fee: reply.TotalFee}, nil
}

func lookupVNPost(ctx context.Context, client *http.Client, base, token, customerCode, ref, code string) (CarrierOrder, error) {
	var reply []struct {
		Results []vnpostOrder `json:"results"`
	}
	query := url.Values{"type": {"2"}, "code": {ref}}
	if err := carrierJSON(ctx, client, http.MethodGet, base+"/getOrder?"+query.Encode(), map[string]string{"token": token}, nil, &reply); err != nil {
		return CarrierOrder{}, err
	}
	var result CarrierOrder
	for _, group := range reply {
		for _, row := range group.Results {
			if row.SenderCode != customerCode || row.SaleOrderCode != ref || row.ItemCode == "" || row.Status <= 0 ||
				code != "" && row.ItemCode != code {
				continue
			}
			if result.Code != "" {
				return CarrierOrder{}, errCarrier
			}
			result = CarrierOrder{Code: row.ItemCode, Reference: row.SaleOrderCode, Status: strconv.Itoa(row.Status), Fee: row.TotalFee}
		}
	}
	if result.Code == "" {
		return CarrierOrder{}, errCarrier
	}
	return result, nil
}
