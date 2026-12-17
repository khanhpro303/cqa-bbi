package dropship

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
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
	// RequestHost is the host the administrator is using CQA on (set by
	// the handler, never by the client body). The webhook CQA registers
	// must point there, not wherever a settings edit moved app_url.
	RequestHost string `json:"-"`
	// RequestOrigin is the scheme and host of that address, used for the
	// webhook URL when the tenant has no app URL setting.
	RequestOrigin string `json:"-"`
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
	errWebhookInsecure   = &Fault{409, "webhook_url_insecure"}
	errWebhookElsewhere  = &Fault{409, "webhook_destination_mismatch"}
)

// What a rejected token most likely is: not an access token at all, or a
// valid one for the source's other environment.
var (
	errSourceTokenFormat  = &Fault{409, "source_token_format"}
	errSourceTokenSandbox = &Fault{409, "source_token_sandbox"}
	errSourceTokenLive    = &Fault{409, "source_token_live"}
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
	ours := webhookURL(tenant, input.RequestOrigin, connection.ID)
	result := ActionResult{WebhookURL: ours}
	sourceFault := func(err error) error { return s.sourceFault(ctx, profile, connection, token, err) }

	switch action {
	case ActionTest:
		hooks, err := listGoshipWebhooks(ctx, s.Client, base, token, ours)
		if err != nil {
			return result, sourceFault(err)
		}
		ref := ourWebhookRef(hooks)
		// A webhook CQA registered before the app moved keeps its saved id,
		// so "remove" or "register" can still clean it up.
		if ref == "" && remoteHas(hooks, connection.WebhookRef) {
			if err := s.setWebhookRef(ctx, connection, connection.WebhookRef); err != nil {
				return result, err
			}
		} else if err := s.setWebhookRef(ctx, connection, ref); err != nil {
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
		if err := checkWebhookDestination(ours, input.RequestHost); err != nil {
			return result, err
		}
		hooks, err := listGoshipWebhooks(ctx, s.Client, base, token, ours)
		if err != nil {
			return result, sourceFault(err)
		}
		ref := ourWebhookRef(hooks)
		if ref == "" && connection.WebhookRef != "" && remoteHas(hooks, connection.WebhookRef) && !strings.ContainsAny(connection.WebhookRef, "/?#") {
			// The one registered for the app's old address goes first.
			var reply map[string]any
			if err := carrierJSON(ctx, s.Client, "DELETE", base+"/webhooks/"+connection.WebhookRef, goshipHeaders(token), nil, &reply); err != nil {
				return result, sourceFault(err)
			}
			hooks = slices.DeleteFunc(hooks, func(hook RemoteWebhook) bool { return hook.ID == connection.WebhookRef })
		}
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
		// Remove the webhook CQA registered (its saved id, even if the app's
		// address changed since) and any other that points at CQA now.
		ids := []string{connection.WebhookRef}
		for _, hook := range hooks {
			if hook.Ours {
				ids = append(ids, hook.ID)
			}
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if id == "" || seen[id] || strings.ContainsAny(id, "/?#") {
				continue
			}
			seen[id] = true
			if id == connection.WebhookRef && !remoteHas(hooks, id) {
				continue // already gone on the source
			}
			var reply map[string]any
			if err := carrierJSON(ctx, s.Client, "DELETE", base+"/webhooks/"+id, goshipHeaders(token), nil, &reply); err != nil {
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

func remoteHas(hooks []RemoteWebhook, id string) bool {
	return id != "" && slices.ContainsFunc(hooks, func(hook RemoteWebhook) bool { return hook.ID == id })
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

// sourceFault turns a source's refusal into what the administrator should
// fix. A rejected token is tried once, read-only, on the source's other
// environment: if that one accepts it, the token was saved under the wrong
// environment switch. Otherwise a token that does not look like the source's
// tokens was most likely a client id or secret pasted into the token field.
func (s *Service) sourceFault(ctx context.Context, profile SourceProfile, connection models.DropshipConnection, token string, err error) error {
	var failure *carrierHTTPError
	if !errors.As(err, &failure) || failure.Status != 401 && failure.Status != 403 {
		return errSourceUnreachable
	}
	other := connection
	other.Sandbox = !connection.Sandbox
	if base := carrierBase(other); profile.probe != nil && !profile.SandboxOnly && base != "" && base != carrierBase(connection) &&
		profile.probe(ctx, s.Client, base, token) == nil {
		if other.Sandbox {
			return errSourceTokenSandbox
		}
		return errSourceTokenLive
	}
	if !profile.tokenShaped(token) {
		return errSourceTokenFormat
	}
	return errSourceAuth
}

// checkWebhookDestination accepts the address CQA registers on a source
// only over https and on the host the administrator is using, so a changed
// app_url cannot send shipment data elsewhere.
func checkWebhookDestination(endpoint, requestHost string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
		return errWebhookInsecure
	}
	if requestHost == "" {
		return nil
	}
	host := requestHost
	if split, _, err := net.SplitHostPort(requestHost); err == nil {
		host = split
	}
	if !strings.EqualFold(strings.TrimSuffix(host, "."), strings.TrimSuffix(parsed.Hostname(), ".")) {
		return errWebhookElsewhere
	}
	return nil
}
