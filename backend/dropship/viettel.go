package dropship

import (
	"context"
	"net/http"
	"strings"
)

type viettelCreateRequest struct {
	OrderNumber      string `json:"ORDER_NUMBER"`
	CheckUnique      bool   `json:"CHECK_UNIQUE"`
	SenderFullName   string `json:"SENDER_FULLNAME"`
	SenderPhone      string `json:"SENDER_PHONE"`
	SenderAddress    string `json:"SENDER_ADDRESS"`
	SenderProvince   int    `json:"SENDER_PROVINCE"`
	SenderDistrict   *int   `json:"SENDER_DISTRICT"`
	SenderWard       int    `json:"SENDER_WARD"`
	ReceiverFullName string `json:"RECEIVER_FULLNAME"`
	ReceiverPhone    string `json:"RECEIVER_PHONE"`
	ReceiverAddress  string `json:"RECEIVER_ADDRESS"`
	ReceiverProvince int    `json:"RECEIVER_PROVINCE"`
	ReceiverDistrict *int   `json:"RECEIVER_DISTRICT"`
	ReceiverWard     int    `json:"RECEIVER_WARD"`
	ProductName      string `json:"PRODUCT_NAME"`
	ProductQuantity  int    `json:"PRODUCT_QUANTITY"`
	ProductPrice     int64  `json:"PRODUCT_PRICE"`
	ProductWeight    int    `json:"PRODUCT_WEIGHT"`
	ProductLength    int    `json:"PRODUCT_LENGTH"`
	ProductWidth     int    `json:"PRODUCT_WIDTH"`
	ProductHeight    int    `json:"PRODUCT_HEIGHT"`
	ProductType      string `json:"PRODUCT_TYPE"`
	OrderPayment     int    `json:"ORDER_PAYMENT"`
	MoneyCollection  int64  `json:"MONEY_COLLECTION"`
	OrderService     string `json:"ORDER_SERVICE"`
	OrderServiceAdd  string `json:"ORDER_SERVICE_ADD"`
	OrderNote        string `json:"ORDER_NOTE"`
}

type viettelCreateResponse struct {
	Status int  `json:"status"`
	Error  bool `json:"error"`
	Data   struct {
		OrderNumber string `json:"ORDER_NUMBER"`
		MoneyTotal  int64  `json:"MONEY_TOTAL"`
	} `json:"data"`
}

func createViettel(ctx context.Context, client *http.Client, base, token, ref string, input Input) (CarrierOrder, error) {
	service := strings.TrimSpace(input.Parcel.ServiceCode)
	if service == "" || !validViettelAddress(input.Sender) || !validViettelAddress(input.Recipient) {
		return CarrierOrder{}, errCarrierRejected
	}
	payload := viettelCreateRequest{
		OrderNumber:      strings.TrimSpace(ref),
		CheckUnique:      true,
		SenderFullName:   strings.TrimSpace(input.Sender.Name),
		SenderPhone:      strings.TrimSpace(input.Sender.Phone),
		SenderAddress:    strings.TrimSpace(input.Sender.Address),
		SenderProvince:   input.Sender.ProvinceID,
		SenderDistrict:   viettelDistrict(input.Sender.DistrictID),
		SenderWard:       input.Sender.WardID,
		ReceiverFullName: strings.TrimSpace(input.Recipient.Name),
		ReceiverPhone:    strings.TrimSpace(input.Recipient.Phone),
		ReceiverAddress:  strings.TrimSpace(input.Recipient.Address),
		ReceiverProvince: input.Recipient.ProvinceID,
		ReceiverDistrict: viettelDistrict(input.Recipient.DistrictID),
		ReceiverWard:     input.Recipient.WardID,
		ProductName:      strings.TrimSpace(input.Parcel.Description),
		ProductQuantity:  1,
		ProductPrice:     input.Parcel.DeclaredValue,
		ProductWeight:    input.Parcel.WeightGrams,
		ProductLength:    input.Parcel.LengthCM,
		ProductWidth:     input.Parcel.WidthCM,
		ProductHeight:    input.Parcel.HeightCM,
		ProductType:      "HH",
		OrderPayment:     1,
		MoneyCollection:  0,
		OrderService:     service,
		OrderServiceAdd:  "",
		OrderNote:        "Không cho xem hàng",
	}
	var response viettelCreateResponse
	if err := carrierJSON(ctx, client, http.MethodPost, strings.TrimRight(strings.TrimSpace(base), "/")+"/v2/order/createOrder", map[string]string{
		"Content-Type": "application/json",
		"Token":        strings.TrimSpace(token),
	}, payload, &response); err != nil {
		return CarrierOrder{}, err
	}
	if response.Error {
		return CarrierOrder{}, errCarrierRejected
	}
	if response.Status != http.StatusOK || strings.TrimSpace(response.Data.OrderNumber) == "" {
		return CarrierOrder{}, errCarrier
	}
	fee := response.Data.MoneyTotal
	return CarrierOrder{Code: strings.TrimSpace(response.Data.OrderNumber), Status: "created", Fee: &fee}, nil
}

func viettelDistrict(id int) *int {
	if id <= 0 {
		return nil
	}
	value := id
	return &value
}

func validViettelAddress(address Address) bool {
	return strings.TrimSpace(address.Name) != "" &&
		strings.TrimSpace(address.Phone) != "" &&
		strings.TrimSpace(address.Address) != "" &&
		address.ProvinceID > 0 && address.WardID > 0 && address.DistrictID >= 0
}
