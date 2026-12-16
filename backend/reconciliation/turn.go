package reconciliation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	ToolName             = "send_reconciliation_statement"
	turnTTL              = 2 * time.Minute
	receiptTTL           = 7 * 24 * time.Hour
	requestMaxAge        = 5 * time.Minute
	maxRequestsPerMinute = 12
)

var vietnamTime = time.FixedZone("ICT", 7*60*60)

type settings struct {
	tenantID, root, periodCell, periodRegexp, customerCell string
	modes                                                  []string
}

func readSettings() settings {
	return settings{
		tenantID:     strings.TrimSpace(os.Getenv("ZALO_RECONCILIATION_TENANT_ID")),
		root:         strings.TrimSpace(os.Getenv("ZALO_RECONCILIATION_DRIVE_ROOT_ID")),
		periodCell:   strings.TrimSpace(os.Getenv("ZALO_RECONCILIATION_PERIOD_CELL")),
		periodRegexp: strings.TrimSpace(os.Getenv("ZALO_RECONCILIATION_PERIOD_REGEXP")),
		customerCell: strings.TrimSpace(os.Getenv("ZALO_RECONCILIATION_CUSTOMER_CELL")),
		modes:        strings.Split(os.Getenv("ZALO_RECONCILIATION_MODES"), ","),
	}
}

func (s settings) configured(tenantID string) bool {
	return s.tenantID != "" && s.tenantID == tenantID && s.root != "" &&
		s.periodCell != "" && s.customerCell != "" && os.Getenv("ZALO_RECONCILIATION_GOOGLE_CREDENTIALS_FILE") != ""
}

func (s settings) allows(target Target) bool {
	if !s.configured(target.TenantID) {
		return false
	}
	switch target.Mode {
	case ModeOA, ModeChatbot, ModeInternbot:
		for _, mode := range s.modes {
			if strings.TrimSpace(mode) == target.Mode {
				return true
			}
		}
	}
	return false
}

// Discoverable allows schema discovery with the public agent token during setup.
func Discoverable(tenantID string) bool {
	return readSettings().configured(tenantID)
}

type TurnResult struct {
	Handled  bool
	Reply    string
	SenderID string
	GroupID  string
}

type turnGrant struct {
	Target        Target
	MessageID     string
	CustomerID    string
	CRMGroupID    string
	ChannelPolicy [sha256.Size]byte
}

// key deduplicates delivery for the authenticated inbound message across modes.
func (g turnGrant) key() string {
	scope := []string{g.Target.TenantID, g.Target.ChannelID, g.Target.AccountExternalID, g.Target.SenderID, g.Target.GroupID, g.MessageID}
	return "zalo:statement:receipt:" + reconciliationHash(scope...)
}

func (g turnGrant) contextKey() string {
	scope := []string{g.Target.TenantID, g.Target.ChannelID, g.Target.AccountExternalID, g.Target.SenderID, g.Target.GroupID, g.CustomerID}
	return "zalo:statement:context:" + reconciliationHash(scope...)
}

func reconciliationHash(values ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(values, "\x00")))
	return hex.EncodeToString(sum[:])
}

var reconciliationRateLimit = redis.NewScript(`
local requests = redis.call("INCR", KEYS[1])
if requests == 1 then
    redis.call("EXPIRE", KEYS[1], 60)
end
return requests <= tonumber(ARGV[1]) and 1 or 0
`)

func grantKey(id string) string {
	return "zalo:statement:grant:" + id
}

func readGrant(ctx context.Context, permissions *engine.GroupPermissionContext, tool string) (turnGrant, error) {
	if permissions == nil || permissions.AgentType != "public" ||
		permissions.ReconciliationTurnID == "" || !permissions.ToolAllowed(tool) || permissions.DryRun || permissions.Simulate {
		return turnGrant{}, ErrAccessDenied
	}
	g, err := readGrantByID(ctx, permissions.ReconciliationTurnID)
	if err != nil || g.Target.TenantID != permissions.TenantID {
		return turnGrant{}, ErrAccessDenied
	}
	if g.Target.ChannelID != permissions.ChannelID || g.Target.SenderID != permissions.ZaloUserID {
		return turnGrant{}, ErrAccessDenied
	}
	return g, nil
}

func readGrantByID(ctx context.Context, rawID string) (turnGrant, error) {
	id, err := uuid.Parse(rawID)
	if db.RedisClient == nil || err != nil || id.String() != rawID {
		return turnGrant{}, ErrAccessDenied
	}
	data, err := db.RedisClient.Get(ctx, grantKey(rawID)).Bytes()
	if err != nil {
		return turnGrant{}, ErrAccessDenied
	}
	var g turnGrant
	if json.Unmarshal(data, &g) != nil || g.Target.GroupID != "" || !readSettings().allows(g.Target) || g.CustomerID == "" || g.MessageID == "" {
		return turnGrant{}, ErrAccessDenied
	}
	return g, nil
}

func (g turnGrant) recheck(ctx context.Context, selector string) (Access, error) {
	target := g.Target
	target.RequestedCode = selector
	access, err := Authorize(ctx, db.DB, target)
	if access.CustomerID != g.CustomerID || access.CRMGroupID != g.CRMGroupID ||
		sha256.Sum256([]byte(access.Channel.Metadata)) != g.ChannelPolicy {
		return Access{}, ErrAccessDenied
	}
	return access, err
}

// ValidatePersonalDelivery is called only by the authenticated Personal Zalo
// gateway after it has reserved the actual inbound turn and is about to send.
func ValidatePersonalDelivery(ctx context.Context, proofID string, target Target, messageID string) bool {
	g, err := readGrantByID(ctx, proofID)
	if err != nil || g.Target.Mode == ModeOA || g.MessageID != messageID ||
		g.Target.TenantID != target.TenantID || g.Target.ChannelID != target.ChannelID ||
		g.Target.AccountExternalID != target.AccountExternalID || g.Target.SenderID != target.SenderID ||
		g.Target.GroupID != target.GroupID {
		return false
	}
	state, err := db.RedisClient.Get(ctx, g.key()).Result()
	if err != nil || state != "processing" {
		return false
	}
	code, err := db.RedisClient.Get(ctx, grantKey(proofID)+":delivery").Result()
	if err != nil {
		return false
	}
	_, err = g.recheck(ctx, code)
	return err == nil || (code == "" && errors.Is(err, ErrCustomerCodeRequired))
}

func AvailableForTurn(ctx context.Context, permissions *engine.GroupPermissionContext, tool string) bool {
	_, err := readGrant(ctx, permissions, tool)
	return err == nil
}
