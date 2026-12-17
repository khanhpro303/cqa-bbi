package dropship

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

// ActionInput picks the connection (its environment) and, for a webhook
// simulation, the shipment code and status to send.
type ActionInput struct {
	Sandbox bool   `json:"sandbox"`
	Code    string `json:"code"`
	Status  string `json:"status"`
}

// ActionResult is what an administrator sees after a connection action.
type ActionResult struct {
	OK         bool            `json:"ok"`
	Message    string          `json:"message"`
	WebhookURL string          `json:"webhook_url,omitempty"`
	Registered bool            `json:"registered"`
	Webhooks   []RemoteWebhook `json:"webhooks,omitempty"`
	Shipment   *ShipmentView   `json:"shipment,omitempty"`
}

var (
	errActionUnsupported = &Fault{400, "connection_action_unsupported"}
	errSourceAuth        = &Fault{409, "source_token_rejected"}
	errSourceUnreachable = &Fault{502, "source_unreachable"}
	errSandboxOnly       = &Fault{409, "simulation_sandbox_only"}
	errWebhookSecret     = &Fault{409, "webhook_secret_required"}
)

// RunConnectionAction runs one of a source's catalog actions on the saved
// connection of the chosen environment.
func (s *Service) RunConnectionAction(ctx context.Context, tenant, provider, action string, input ActionInput) (ActionResult, error) {
	profile, ok := sourceProfile(provider)
	if !ok || !profile.hasAction(action) {
		return ActionResult{}, errActionUnsupported
	}
	var connection models.DropshipConnection
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND provider = ? AND sandbox = ?", tenant, provider, input.Sandbox).Take(&connection).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ActionResult{}, errConnect
	}
	if err != nil {
		return ActionResult{}, err
	}
	token, err := s.carrierToken(connection)
	if err != nil {
		return ActionResult{}, errConnect
	}
	base := carrierBase(connection)
	ours := webhookURL(tenant, connection.ID)
	result := ActionResult{WebhookURL: ours}

	switch action {
	case ActionTest:
		hooks, err := listGoshipWebhooks(ctx, s.Client, base, token, ours)
		if err != nil {
			return result, sourceFault(err)
		}
		ref := ourWebhookRef(hooks)
		if err := s.setWebhookRef(ctx, connection, ref); err != nil {
			return result, err
		}
		result.OK, result.Webhooks, result.Registered = true, hooks, ref != ""
		result.Message = fmt.Sprintf("Kết nối %s hoạt động. Tài khoản có %d webhook; %s", profile.Name, len(hooks),
			map[bool]string{true: "CQA đã được đăng ký nhận webhook.", false: "CQA chưa được đăng ký nhận webhook."}[ref != ""])
		return result, nil

	case ActionRegisterWebhook:
		if len(connection.WebhookSecret) == 0 {
			return result, errWebhookSecret
		}
		hooks, err := listGoshipWebhooks(ctx, s.Client, base, token, ours)
		if err != nil {
			return result, sourceFault(err)
		}
		ref := ourWebhookRef(hooks)
		if ref == "" {
			var reply struct {
				Data struct {
					ID flexString `json:"id"`
				} `json:"data"`
			}
			if err := carrierJSON(ctx, s.Client, "POST", base+"/webhooks", goshipHeaders(token), map[string]string{"endpoint": ours}, &reply); err != nil {
				return result, sourceFault(err)
			}
			ref = string(reply.Data.ID)
			if ref == "" {
				return result, errSourceUnreachable
			}
			hooks = append(hooks, RemoteWebhook{ID: ref, Event: "Tất cả", Endpoint: ours, Ours: true})
		}
		if err := s.setWebhookRef(ctx, connection, ref); err != nil {
			return result, err
		}
		result.OK, result.Registered, result.Webhooks = true, true, hooks
		result.Message = profile.Name + " sẽ gửi mọi cập nhật vận đơn về CQA."
		return result, nil

	case ActionUnregisterWebhook:
		hooks, err := listGoshipWebhooks(ctx, s.Client, base, token, ours)
		if err != nil {
			return result, sourceFault(err)
		}
		for _, hook := range hooks {
			if !hook.Ours || hook.ID == "" || strings.ContainsAny(hook.ID, "/?#") {
				continue
			}
			var reply map[string]any
			if err := carrierJSON(ctx, s.Client, "DELETE", base+"/webhooks/"+hook.ID, goshipHeaders(token), nil, &reply); err != nil {
				return result, sourceFault(err)
			}
		}
		if err := s.setWebhookRef(ctx, connection, ""); err != nil {
			return result, err
		}
		result.OK = true
		result.Message = "Đã gỡ webhook của CQA trên " + profile.Name + "."
		return result, nil

	case ActionSimulateWebhook:
		if !connection.Sandbox {
			return result, errSandboxOnly
		}
		secret, err := pkg.Decrypt(connection.WebhookSecret, s.Key)
		if err != nil || len(secret) == 0 {
			return result, errWebhookSecret
		}
		status := strings.TrimSpace(input.Status)
		if status == "" {
			status = "901"
		}
		code := strings.TrimSpace(input.Code)
		if code != "" && !strings.HasPrefix(code, "GSSIM") {
			return result, errInvalid
		}
		body, err := simulatedGoshipPayload(code, status, time.Now())
		if err != nil {
			return result, err
		}
		if err := s.Webhook(ctx, connection.ID, WebhookRequest{ContentType: "application/json", Signature: signGoship(body, secret), Body: body}); err != nil {
			return result, err
		}
		event, _ := parseGoshipEvent(body)
		var row models.DropshipShipment
		if err := s.DB.WithContext(ctx).Where("connection_id = ? AND carrier_code = ?", connection.ID, string(event.GCode)).Take(&row).Error; err != nil {
			result.Message = "Webhook giả lập đã qua kiểm tra chữ ký nhưng chưa tạo vận đơn: hãy bật kết nối sandbox này."
			return result, nil
		}
		view := ViewOf(row)
		result.OK, result.Shipment = true, &view
		result.Message = "Đã gửi webhook giả lập có chữ ký qua đúng luồng nhận của CQA."
		return result, nil
	}
	return result, errActionUnsupported
}

func ourWebhookRef(hooks []RemoteWebhook) string {
	for _, hook := range hooks {
		if hook.Ours && hook.ID != "" {
			return clip(hook.ID, 64)
		}
	}
	return ""
}

func (s *Service) setWebhookRef(ctx context.Context, connection models.DropshipConnection, ref string) error {
	if connection.WebhookRef == ref {
		return nil
	}
	return s.DB.WithContext(ctx).Model(&models.DropshipConnection{}).Where("id = ?", connection.ID).
		UpdateColumn("webhook_ref", ref).Error
}

func sourceFault(err error) error {
	var failure *carrierHTTPError
	if errors.As(err, &failure) && (failure.Status == 401 || failure.Status == 403) {
		return errSourceAuth
	}
	return errSourceUnreachable
}
