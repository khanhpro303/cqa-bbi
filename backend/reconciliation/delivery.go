package reconciliation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"cloud.google.com/go/auth/credentials"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
)

type DeliveryResult struct {
	State  string `json:"state"`
	Period string `json:"period,omitempty"`
}

const (
	deliveryForbidden   = "forbidden"
	deliveryUnavailable = "unavailable"
	deliverySent        = "sent"
	deliveryUnconfirmed = "unconfirmed"
)

var errGoogleAuthorization = errors.New("reconciliation Google credentials unavailable")

// Execute is the only path from the MCP invocation to a file send. It binds
// scope to the original live request and claims a single attempt per message.
// A provider timeout is an uncertain send and never triggers another attempt.
func Execute(ctx context.Context, cfg *config.Config, permissions *engine.GroupPermissionContext, input ToolInput) DeliveryResult {
	g, err := readGrant(ctx, permissions, ToolName)
	if err != nil || cfg == nil || db.DB == nil {
		return DeliveryResult{State: deliveryForbidden}
	}
	initial, err := g.recheck(ctx, input.Code)
	if err != nil {
		return DeliveryResult{State: accessState(err)}
	}
	code := initial.CustomerCode
	if !pinCustomer(ctx, permissions.ReconciliationTurnID, code) {
		return DeliveryResult{State: deliveryForbidden}
	}
	check := func(checkCtx context.Context) (Access, error) {
		if _, err := readGrant(checkCtx, permissions, ToolName); err != nil {
			return Access{}, ErrAccessDenied
		}
		access, err := g.recheck(checkCtx, code)
		if err != nil || access.CustomerCode != code {
			return Access{}, ErrAccessDenied
		}
		return access, nil
	}
	finish, state := claimDelivery(ctx, permissions.ReconciliationTurnID, g, code)
	if finish == nil {
		return DeliveryResult{State: state}
	}
	receipt := deliveryUnavailable
	defer func() { finish(receipt) }()

	source, err := authenticatedSource()
	if err != nil {
		return DeliveryResult{State: deliveryUnavailable}
	}
	doc, err := source.Fetch(ctx, code, input.Year, input.Month)
	if err != nil {
		return DeliveryResult{State: deliveryUnavailable}
	}

	current, err := check(ctx)
	if err != nil {
		return DeliveryResult{State: deliveryForbidden}
	}
	recipient := g.Target.SenderID
	if g.Target.GroupID != "" {
		recipient = g.Target.GroupID
	}
	switch g.Target.Mode {
	case ModeOA:
		data, err := pkg.Decrypt(current.Channel.CredentialsEncrypted, cfg.EncryptionKey)
		var creds channels.ZaloOACredentials
		if err != nil || json.Unmarshal(data, &creds) != nil || creds.OAId != g.Target.AccountExternalID {
			return DeliveryResult{State: deliveryUnavailable}
		}
		adapter := zalotoken.NewAdapter(current.Channel.ID, creds, cfg.EncryptionKey)
		_, err = adapter.SendReconciliationPDF(ctx, recipient, g.Target.GroupID != "", doc.Filename, doc.PDF, func(sendCtx context.Context) error {
			_, e := check(sendCtx)
			return e
		})
		if err != nil {
			if errors.Is(err, channels.ErrZaloReconciliationNotConfirmed) {
				receipt = deliveryUnconfirmed
			}
			return DeliveryResult{State: receipt}
		}
	case ModeChatbot, ModeInternbot:
		_, err = channels.SendPersonalZaloReconciliationPDF(ctx, cfg.PersonalZaloGatewayBaseURL,
			strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET")),
			g.personalTarget(permissions.ReconciliationTurnID), doc.Filename, doc.PDF)
		if err != nil {
			if errors.Is(err, channels.ErrZaloReconciliationNotConfirmed) {
				receipt = deliveryUnconfirmed
			}
			return DeliveryResult{State: receipt}
		}
	default:
		return DeliveryResult{State: deliveryForbidden}
	}
	receipt = deliverySent
	g.rememberPeriod(ctx, doc.Period)
	return DeliveryResult{State: deliverySent, Period: doc.Period}
}

func pinCustomer(ctx context.Context, id, code string) bool {
	key := grantKey(id) + ":customer"
	ok, err := db.RedisClient.SetNX(ctx, key, code, turnTTL).Result()
	if err != nil || ok {
		return err == nil
	}
	pinned, err := db.RedisClient.Get(ctx, key).Result()
	return err == nil && pinned == code
}

func claimDelivery(ctx context.Context, id string, g turnGrant, code string) (func(string), string) {
	key := g.key()
	claimed, err := db.RedisClient.SetNX(ctx, key, "processing", receiptTTL).Result()
	if err != nil {
		return nil, deliveryUnavailable
	}
	if !claimed {
		state, err := db.RedisClient.Get(ctx, key).Result()
		if err == nil && state == deliverySent {
			return nil, "already_sent"
		}
		return nil, deliveryUnavailable
	}
	finish := func(state string) {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = db.RedisClient.Set(saveCtx, key, state, receiptTTL).Err()
	}
	if err := db.RedisClient.Set(ctx, grantKey(id)+":delivery", code, turnTTL).Err(); err != nil {
		finish(deliveryUnavailable)
		return nil, deliveryUnavailable
	}
	return finish, ""
}

func (g turnGrant) personalTarget(id string) channels.PersonalZaloReconciliationTarget {
	threadID := g.Target.SenderID
	if g.Target.GroupID != "" {
		threadID = g.Target.GroupID
	}
	return channels.PersonalZaloReconciliationTarget{
		TenantID: g.Target.TenantID, ChannelID: g.Target.ChannelID, AccountExternalID: g.Target.AccountExternalID,
		ThreadID: threadID, IsGroup: g.Target.GroupID != "", SenderID: g.Target.SenderID, InboundMessageID: g.MessageID, GrantID: id,
	}
}

func (g turnGrant) rememberPeriod(ctx context.Context, period string) {
	_ = db.RedisClient.Set(ctx, g.contextKey(), period, 15*time.Minute).Err()
}

func sendPersonalReply(ctx context.Context, cfg *config.Config, id string, g turnGrant, code, reply string) {
	finish, _ := claimDelivery(ctx, id, g, code)
	if finish == nil {
		return
	}
	receipt := deliveryUnavailable
	defer func() { finish(receipt) }()
	target := g.personalTarget(id)
	chat := personalzaloalerts.Chat{TenantID: target.TenantID, ChannelID: target.ChannelID, AccountExternalID: target.AccountExternalID, ThreadType: "user", ThreadID: target.ThreadID}
	if target.IsGroup {
		chat.ThreadType = "group"
	}
	personalzaloalerts.RememberSaid(ctx, chat, reply)
	if _, err := channels.SendPersonalZaloReconciliationReply(ctx, cfg.PersonalZaloGatewayBaseURL,
		strings.TrimSpace(os.Getenv("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET")), target, reply); err == nil {
		receipt = deliverySent
	} else if errors.Is(err, channels.ErrZaloReconciliationNotConfirmed) {
		receipt = deliveryUnconfirmed
	}
}

func accessState(err error) string {
	if errors.Is(err, ErrCustomerCodeRequired) {
		return "customer_code_required"
	}
	return deliveryForbidden
}

func authenticatedSource() (Source, error) {
	f, err := os.Open(os.Getenv("ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE"))
	if err != nil {
		return Source{}, errGoogleAuthorization
	}
	defer f.Close()
	const credentialLimit = 32 << 10
	data, err := io.ReadAll(io.LimitReader(f, credentialLimit+1))
	var identity struct {
		Type     string `json:"type"`
		TokenURI string `json:"token_uri"`
	}
	if err != nil || len(data) > credentialLimit || json.Unmarshal(data, &identity) != nil ||
		identity.Type != "service_account" || identity.TokenURI != "https://oauth2.googleapis.com/token" {
		return Source{}, errGoogleAuthorization
	}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	creds, err := credentials.DetectDefault(&credentials.DetectOptions{
		CredentialsJSON: data,
		Scopes: []string{
			"https://www.googleapis.com/auth/drive.readonly",
			"https://www.googleapis.com/auth/spreadsheets.readonly",
		},
		Client: &http.Client{Timeout: 6 * time.Second, CheckRedirect: noRedirect},
	})
	if err != nil {
		return Source{}, errGoogleAuthorization
	}
	session := &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: noRedirect,
		Transport: googleTransport(func(req *http.Request) (*http.Response, error) {
			token, err := creds.Token(req.Context())
			if err != nil {
				return nil, errGoogleAuthorization
			}
			r := req.Clone(req.Context())
			r.Header.Set("Authorization", "Bearer "+token.Value)
			return http.DefaultTransport.RoundTrip(r)
		}),
	}
	s := readSettings()
	return Source{HTTPClient: session, RootFolderID: s.root, PeriodCell: s.periodCell, PeriodRegexp: s.periodRegexp, CustomerCell: s.customerCell, MaxPDFBytes: channels.MaxZaloReconciliationPDFBytes}, nil
}

type googleTransport func(*http.Request) (*http.Response, error)

func (t googleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t(req)
}
