package dropship

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// Callbacks identify a shipment to read back. Their status and money are untrusted.
func (s *Service) Webhook(ctx context.Context, connectionID, contentType, authorization string, body []byte) error {
	if _, err := uuid.Parse(connectionID); err != nil {
		return errMissing
	}
	database := s.DB.WithContext(ctx)
	var connection models.DropshipConnection
	err := database.Where("id = ?", connectionID).Take(&connection).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errMissing
	}
	if err != nil {
		return err
	}
	if !available(connection.Provider) {
		return errMissing
	}
	if connection.Provider == "vnpost" {
		return webhookUpdateError(s.vnpostWebhook(ctx, connection, contentType, body))
	}
	if connection.Provider == "viettelpost" {
		return webhookUpdateError(s.viettelWebhook(ctx, connection, contentType, authorization, body))
	}
	ref, code, err := callbackReference(connection.Provider, contentType, body)
	if err != nil {
		return err
	}
	query := database.Where("tenant_id = ? AND connection_id = ?", connection.TenantID, connection.ID)
	if ref != "" {
		query = query.Where("client_ref = ?", ref)
	} else {
		query = query.Where("carrier_code = ?", code)
	}
	var row models.DropshipShipment
	err = query.Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.CarrierCode != "" && code != "" && !strings.EqualFold(row.CarrierCode, code) {
		return errInvalid
	}
	_, err = s.Refresh(ctx, connection.TenantID, row.ID, code)
	return webhookUpdateError(err)
}

// An optimistic conflict needs another delivery. GHN discards most 4xx
// responses and will retry a 503.
func webhookUpdateError(err error) error {
	if errors.Is(err, errBusy) {
		return &Fault{http.StatusServiceUnavailable, errBusy.Code}
	}
	return err
}

func callbackReference(provider, contentType string, body []byte) (string, string, error) {
	var ref, code string
	kind, _, _ := mime.ParseMediaType(contentType)
	switch {
	case provider == "ghtk" && kind == "application/x-www-form-urlencoded":
		values, err := url.ParseQuery(string(body))
		if err != nil || len(values["partner_id"]) > 1 || len(values["label_id"]) > 1 {
			return "", "", errInvalid
		}
		ref, code = values.Get("partner_id"), values.Get("label_id")
	case provider == "ghtk" && kind == "application/json":
		var event struct {
			Ref  string `json:"partner_id"`
			Code string `json:"label_id"`
		}
		if err := json.Unmarshal(body, &event); err != nil {
			return "", "", errInvalid
		}
		ref, code = event.Ref, event.Code
	case provider == "ghn" && kind == "application/json":
		var event struct {
			Ref  string `json:"ClientOrderCode"`
			Code string `json:"OrderCode"`
		}
		if err := json.Unmarshal(body, &event); err != nil {
			return "", "", errInvalid
		}
		ref, code = event.Ref, event.Code
	default:
		return "", "", errInvalid
	}
	if (ref == "" && code == "") || len(ref) > 100 || len(code) > 100 {
		return "", "", errInvalid
	}
	return ref, code, nil
}

func (s *Service) viettelWebhook(ctx context.Context, connection models.DropshipConnection, contentType, authorization string, body []byte) error {
	var event struct {
		Token string `json:"TOKEN"`
		Data  struct {
			Ref    string `json:"ORDER_REFERENCE"`
			Code   string `json:"ORDER_NUMBER"`
			Status int    `json:"ORDER_STATUS"`
			When   string `json:"ORDER_STATUSDATE"`
			Fee    *int64 `json:"MONEY_TOTALFEE"`
			VAT    *int64 `json:"MONEY_TOTALVAT"`
		} `json:"DATA"`
	}
	kind, _, _ := mime.ParseMediaType(contentType)
	if kind != "application/json" || json.Unmarshal(body, &event) != nil {
		return errInvalid
	}
	secret, err := pkg.Decrypt(connection.WebhookSecret, s.Key)
	if err != nil || strings.TrimSpace(authorization) == "" || len(secret) < 24 || subtle.ConstantTimeCompare(secret, []byte(event.Token)) != 1 {
		return &Fault{401, "webhook_unauthorized"}
	}
	data := event.Data
	if data.Ref == "" && data.Code == "" && data.Status == 0 {
		return nil
	}
	if data.Ref == "" || data.Code == "" || len(data.Ref) > 100 || len(data.Code) > 100 || data.Status <= 0 {
		return errInvalid
	}
	loc := time.FixedZone("ICT", 7*60*60)
	updatedAt, err := time.ParseInLocation("02/01/2006 15:04:05", data.When, loc)
	if err != nil {
		return errInvalid
	}
	updatedAt = updatedAt.UTC()
	var row models.DropshipShipment
	err = s.DB.WithContext(ctx).Where("tenant_id = ? AND connection_id = ? AND client_ref = ?",
		connection.TenantID, connection.ID, data.Ref).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.ClientRef != data.Ref || row.CarrierCode != "" && row.CarrierCode != data.Code {
		return errInvalid
	}
	order := CarrierOrder{Code: data.Code, Status: strconv.Itoa(data.Status), UpdatedAt: &updatedAt}
	if data.Fee != nil && data.VAT != nil && *data.Fee >= 0 && *data.Fee <= 9999999999999 && *data.VAT >= 0 && *data.VAT <= 9999999999999 {
		fee := *data.Fee + *data.VAT
		order.Fee = &fee
	}
	_, err = s.saveCarrier(ctx, row, order)
	return err
}

// VNPost UAT callbacks trigger an authenticated lookup. Neither callback
// amounts nor callback status are consumed, even when a signature is present.
func (s *Service) vnpostWebhook(ctx context.Context, connection models.DropshipConnection, contentType string, body []byte) error {
	if !connection.Sandbox {
		return errMissing
	}
	var event struct {
		Signature string `json:"signature"`
		Data      []struct {
			Ref  string `json:"saleOrderCode"`
			Code string `json:"itemCode"`
		} `json:"data"`
	}
	kind, _, _ := mime.ParseMediaType(contentType)
	if kind != "application/json" || json.Unmarshal(body, &event) != nil ||
		event.Signature == "" || len(event.Signature) > 1024 || len(event.Data) == 0 || len(event.Data) > 25 {
		return errInvalid
	}
	refreshed := map[string]bool{}
	for _, item := range event.Data {
		if len(item.Ref) != 26 || item.Code == "" || len(item.Code) > 20 || refreshed[item.Ref] {
			continue
		}
		refreshed[item.Ref] = true
		var row models.DropshipShipment
		err := s.DB.WithContext(ctx).Where("tenant_id = ? AND connection_id = ? AND client_ref = ?",
			connection.TenantID, connection.ID, item.Ref).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if row.ClientRef != item.Ref || row.CarrierCode != "" && row.CarrierCode != item.Code {
			continue
		}
		if _, err := s.Refresh(ctx, row.TenantID, row.ID, item.Code); err != nil {
			return err
		}
	}
	return nil
}
