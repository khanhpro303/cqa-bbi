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

// WebhookRequest is one webhook delivery: the headers sources authenticate
// with, and the raw body (signatures cover the exact bytes).
type WebhookRequest struct {
	ContentType   string
	Authorization string
	// SharedSecret is X-CQA-Webhook-Secret (GHN, GHTK, VNPost).
	SharedSecret string
	// Signature is x-goship-hmac-sha256 (Goship).
	Signature string
	Body      []byte
}

// Webhook applies one delivery. Callbacks of direct carriers identify a
// shipment to read back; their status and money are untrusted. A Goship
// delivery is signed with the account's secret and is applied as sent.
func (s *Service) Webhook(ctx context.Context, connectionID string, in WebhookRequest) error {
	contentType, authorization, sharedSecret, body := in.ContentType, in.Authorization, in.SharedSecret, in.Body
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
	if !available(connection.Provider) || !tenantEnabled(database, connection.TenantID) {
		return errMissing
	}
	if connection.Provider == "goship" {
		return webhookUpdateError(s.goshipWebhook(ctx, connection, in))
	}
	if connection.Provider == "viettelpost" {
		return webhookUpdateError(s.viettelWebhook(ctx, connection, contentType, authorization, body))
	}
	if !s.matchesWebhookSecret(connection, sharedSecret) {
		return errWebhookUnauthorized
	}
	if connection.Provider == "vnpost" {
		return webhookUpdateError(s.vnpostWebhook(ctx, connection, contentType, body))
	}
	ref, code, err := callbackReference(connection.Provider, contentType, body)
	if err != nil {
		return err
	}
	order, err := s.lookupOrder(ctx, connection, ref, code)
	if err != nil {
		return errLookup
	}
	_, err = s.syncCarrier(ctx, carrierHint(connection), order, false, &connection)
	return webhookUpdateError(err)
}

var errWebhookUnauthorized = &Fault{http.StatusUnauthorized, "webhook_unauthorized"}

func (s *Service) matchesWebhookSecret(connection models.DropshipConnection, proposed string) bool {
	if len(proposed) < 24 || len(proposed) > 200 || !validToken(proposed) {
		return false
	}
	secret, err := pkg.Decrypt(connection.WebhookSecret, s.Key)
	return err == nil && subtle.ConstantTimeCompare(secret, []byte(proposed)) == 1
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
	if strings.TrimSpace(authorization) == "" || !s.matchesWebhookSecret(connection, event.Token) {
		return errWebhookUnauthorized
	}
	data := event.Data
	if data.Ref == "" && data.Code == "" && data.Status == 0 {
		return nil
	}
	if data.Code == "" || len(data.Ref) > 100 || len(data.Code) > 100 || data.Status == 0 {
		return errInvalid
	}
	loc := time.FixedZone("ICT", 7*60*60)
	updatedAt, err := time.ParseInLocation("02/01/2006 15:04:05", data.When, loc)
	if err != nil {
		return errInvalid
	}
	updatedAt = updatedAt.UTC()
	order := CarrierOrder{Code: strings.TrimSpace(data.Code), Reference: strings.TrimSpace(data.Ref), Status: strconv.Itoa(data.Status), UpdatedAt: &updatedAt}
	if data.Fee != nil && data.VAT != nil && *data.Fee >= 0 && *data.Fee <= 9999999999999 && *data.VAT >= 0 && *data.VAT <= 9999999999999 {
		fee := *data.Fee + *data.VAT
		order.Fee = &fee
	}
	_, err = s.syncCarrier(ctx, carrierHint(connection), order, false, &connection)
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
		if item.Ref == "" || len(item.Ref) > 100 || item.Code == "" || len(item.Code) > 100 || refreshed[item.Code] {
			continue
		}
		refreshed[item.Code] = true
		order, err := s.lookupOrder(ctx, connection, item.Ref, item.Code)
		if err != nil {
			return errLookup
		}
		if _, err := s.syncCarrier(ctx, carrierHint(connection), order, false, &connection); err != nil {
			return err
		}
	}
	return nil
}

func carrierHint(connection models.DropshipConnection) models.DropshipShipment {
	return models.DropshipShipment{TenantID: connection.TenantID, ConnectionID: connection.ID}
}
