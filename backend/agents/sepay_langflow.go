package agents

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/sepay"
)

const sePayLangflowTTL = 5 * time.Minute

// RunZaloSePayLangflow reuses the normal Langflow runner and MCP connection.
// A new capability is signed only for a verified live staff turn and for
// the Langflow connection configured in this tenant.
func RunZaloSePayLangflow(ctx context.Context, runner engine.FlowRunner, flow engine.LangflowConfig, in RunInput, key string) (engine.LangflowResult, error) {
	run := func(in RunInput) (engine.LangflowResult, error) {
		return runner.RunFlowWithCustomerUsage(ctx, in.SessionID, in.SenderID, in.Input, flow.APIURL, flow.APIKey, in.FlowID,
			in.CustomerCode, in.PermissionToken, in.AgentToken, in.SystemPrompt)
	}
	p := sePayLangflowPermission(ctx, flow, in, key)
	store := db.RedisClient
	if p == nil || store == nil || db.DB == nil {
		return run(in)
	}
	status, err := sepay.NewConnectionStore(key).Status(ctx, p.TenantID)
	if err != nil || !status.Connected {
		return run(in)
	}
	permission, err := engine.SignPermissionToken(*p, key)
	if err != nil {
		return run(in)
	}
	agentToken := in.AgentToken
	if agentToken == "" {
		agentToken, err = engine.SignKnowledgePreviewToken(key, p.TenantID, p.AgentType)
		if err != nil {
			return run(in)
		}
	}
	stateKey := sePayLangflowKey(p.SePayLangflowTurnID)
	pipe := store.TxPipeline()
	pipe.HSet(ctx, stateKey, "tenant", p.TenantID, "agent", p.SePayLangflowAgentID, "channel", p.ChannelID, "sender", p.ZaloUserID)
	pipe.Expire(ctx, stateKey, sePayLangflowTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return run(in)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		store.Del(cleanup, stateKey)
	}()

	in.PermissionToken = permission
	in.AgentToken = agentToken
	in.Input, in.SystemPrompt = engine.AddZaloReplyGuide(in.Input, in.SystemPrompt, SePayPrompt(engine.LoadToolTexts(ctx, p.TenantID), time.Now()))
	out, err := run(in)
	if err != nil {
		return out, err
	}
	if report, ok := takeSePayLangflowReport(ctx, store, stateKey, key); ok {
		out.SePayReportPNG, err = RenderSePayReport(report)
		if err != nil {
			log.Printf("[sepay] Langflow report image could not be prepared")
		} else if out.Text == "" {
			out.Text = "Em gửi báo cáo tổng hợp SePay theo kỳ đã tra cứu."
		}
	}
	return out, nil
}

// SePayStaffInbox is the common signed inbox shape. The active channel and
// employee are checked separately against current workspace records.
func SePayStaffInbox(p *engine.GroupPermissionContext) bool {
	return p != nil && p.AgentType == TierPrivate && p.TenantID != "" && p.AgentKey != "" && p.ChannelID != "" &&
		p.ZaloUserID != "" && !p.GroupChat && p.ZaloGroupID == "" && !p.DryRun && !p.Simulate
}

func sePayLangflowPermission(ctx context.Context, flow engine.LangflowConfig, in RunInput, key string) *engine.GroupPermissionContext {
	a := in.Agent
	if key == "" || !a.IsActive || a.ID == "" || a.Runtime != RuntimeLangflow || !a.SePayLookupEnabled() || in.Tier != TierPrivate ||
		flow.APIURLSource != engine.LangflowSourceTenant || flow.APIKeySource != engine.LangflowSourceTenant {
		return nil
	}
	p, err := engine.VerifyPermissionToken(in.PermissionToken, key)
	if err != nil || !SePayStaffInbox(p) || p.TenantID != a.TenantID || p.AgentKey != a.Key || p.SePayLangflowTurnID != "" {
		return nil
	}
	if p.PersonalZalo {
		if p.InternalWorkTurnID == "" || p.PersonalZaloSessionID == "" || p.PersonalZaloSessionID != in.SessionID || p.PersonalZaloSessionID != in.SenderID {
			return nil
		}
	} else {
		verified := p.VerifiedZaloOAInbox && p.InternalWorkTurnID != ""
		collected := p.TurnID != "" && sepay.VerifiedOAInbox(ctx, p.TenantID, p.ChannelID, in.SenderID)
		if p.ZaloUserID != in.SenderID || (!verified && !collected) {
			return nil
		}
	}
	p.SePayLangflowTurnID = uuid.NewString()
	p.SePayLangflowAgentID = a.ID
	return p
}

func sePayLangflowKey(turnID string) string { return "cqa:sepay:langflow:" + turnID }

// SePayLangflowActive also closes the grant when the originating /run ends.
func SePayLangflowActive(ctx context.Context, p *engine.GroupPermissionContext) bool {
	if !SePayStaffInbox(p) || p.SePayLangflowTurnID == "" || p.SePayLangflowAgentID == "" || db.RedisClient == nil {
		return false
	}
	binding, err := db.RedisClient.HMGet(ctx, sePayLangflowKey(p.SePayLangflowTurnID), "tenant", "agent", "channel", "sender").Result()
	return err == nil && len(binding) == 4 && binding[0] == p.TenantID && binding[1] == p.SePayLangflowAgentID &&
		binding[2] == p.ChannelID && binding[3] == p.ZaloUserID
}

func SePayLangflowWritesBlocked(ctx context.Context, p *engine.GroupPermissionContext) bool {
	if p == nil || p.SePayLangflowTurnID == "" {
		return false
	}
	if !SePayLangflowActive(ctx, p) {
		return true
	}
	read, err := db.RedisClient.HExists(ctx, sePayLangflowKey(p.SePayLangflowTurnID), "read").Result()
	return err != nil || read
}

// SePayLangflowCall keeps only the normalized chart, encrypted and scoped to
// the live turn. MCP returns text to Langflow. The app renders the image after
// /run and takes the data once, without putting bytes or URLs into the flow.
func SePayLangflowCall(ctx context.Context, p *engine.GroupPermissionContext, key, name string, args json.RawMessage,
	call func(context.Context, string, string, json.RawMessage) (sepay.Result, error),
	stillAllowed func() bool,
) (sepay.Result, error) {
	store := db.RedisClient
	if store == nil || !SePayLangflowActive(ctx, p) {
		return sepayFlowError("Lượt chat này không còn quyền tra cứu SePay."), nil
	}
	stateKey := sePayLangflowKey(p.SePayLangflowTurnID)
	if name == SePayReportTool {
		var object map[string]json.RawMessage
		if json.Unmarshal(args, &object) != nil || object == nil || len(object) != 0 {
			return sepayFlowError("Công cụ tạo ảnh dùng báo cáo đọc được trong lượt này và chỉ nhận {}."), nil
		}
		marked, err := store.Eval(ctx, `
			if redis.call('HEXISTS', KEYS[1], 'report') == 0 then return 0 end
			redis.call('HSET', KEYS[1], 'render', 1)
			return 1
		`, []string{stateKey}).Int()
		if err != nil || marked != 1 {
			return sepayFlowError("Cần tra báo cáo dòng tiền SePay thành công trong lượt này trước khi tạo ảnh."), nil
		}
		return sepay.Result{Text: "Đã chuẩn bị dữ liệu từ SePay. Ảnh PNG sẽ được đính kèm trong câu trả lời này."}, nil
	}

	generation := ""
	if name == SePayCashflowTool {
		generation = uuid.NewString()
	}
	started, err := store.Eval(ctx, `
		if redis.call('EXISTS', KEYS[1]) == 0 then return 0 end
		redis.call('HSET', KEYS[1], 'read', 1)
		if ARGV[1] ~= '' then
			redis.call('HSET', KEYS[1], 'generation', ARGV[1])
			redis.call('HDEL', KEYS[1], 'report', 'render')
		end
		return 1
	`, []string{stateKey}, generation).Int()
	if err != nil || started != 1 {
		return sepayFlowError("Lượt chat này không còn quyền tra cứu SePay."), nil
	}
	result, err := call(ctx, p.TenantID, name, args)
	if err != nil || result.IsError {
		return result, err
	}
	if !stillAllowed() || !SePayLangflowActive(ctx, p) {
		return sepayFlowError("Lượt chat này không còn quyền tra cứu SePay."), nil
	}
	if generation != "" {
		if normalized, err := sepay.ParseCashflowReport(result.Text, args); err == nil {
			data, err := json.Marshal(normalized)
			if err == nil {
				ciphertext, err := pkg.Encrypt(data, sePayLangflowReportKey(key, stateKey))
				if err == nil {
					// Ignore older responses arriving after a newer lookup.
					store.Eval(ctx, `
						if redis.call('HGET', KEYS[1], 'generation') == ARGV[1] then
							redis.call('HSET', KEYS[1], 'report', ARGV[2])
						end
					`, []string{stateKey}, generation, ciphertext)
				}
			}
		}
	}
	return result, nil
}

func takeSePayLangflowReport(ctx context.Context, store *redis.Client, stateKey, key string) (sepay.CashflowReport, bool) {
	var report sepay.CashflowReport
	result, err := store.Eval(ctx, `
		local report = false
		if redis.call('HEXISTS', KEYS[1], 'render') == 1 then
			report = redis.call('HGET', KEYS[1], 'report')
		end
		redis.call('DEL', KEYS[1])
		return report
	`, []string{stateKey}).Text()
	if err != nil {
		return report, false
	}
	data, err := pkg.Decrypt([]byte(result), sePayLangflowReportKey(key, stateKey))
	return report, err == nil && json.Unmarshal(data, &report) == nil
}

func sePayLangflowReportKey(key, stateKey string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(stateKey))
	return string(mac.Sum(nil))
}

func sepayFlowError(message string) sepay.Result {
	return sepay.Result{Text: message, IsError: true}
}
