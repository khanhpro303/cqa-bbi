package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agentswitch"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/plainerr"
	"github.com/vietbui/chat-quality-agent/workers"
)

// HealthCheck is one row of the chatbot health report.
type HealthCheck struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Status  string `json:"status"` // ok | warn | error
	Detail  string `json:"detail,omitempty"`
	Fix     string `json:"fix,omitempty"`
	Channel string `json:"channel,omitempty"`
	// Provider is the AI vendor a row is about (its logo is shown).
	Provider string `json:"provider,omitempty"`
}

// ChannelLangflowReport shows the EFFECTIVE Langflow config a channel uses at
// runtime (after AI Engine → legacy channel value → .env) and where each value
// came from — the exact thing the worker will call.
type ChannelLangflowReport struct {
	ChannelID   string                `json:"channel_id"`
	ChannelName string                `json:"channel_name"`
	AutoReply   bool                  `json:"auto_reply"`
	Effective   engine.LangflowConfig `json:"effective"`
	HasOverride bool                  `json:"has_override"`
}

type channelLangflowMeta struct {
	LangflowAPIURL       string `json:"langflow_api_url"`
	LangflowAPIKey       string `json:"langflow_api_key"`
	LangflowFlowID       string `json:"langflow_flow_id"`
	LangflowPublicFlowID string `json:"langflow_public_flow_id"`
}

// GetChatbotHealth runs every check the Zalo chatbot depends on and returns a
// report the admin UI renders as a checklist with a fix hint per failure.
// Read-only and cheap: a channel is checked for what its agents run on, a flow
// with GET /flows/{id} and a native agent's model by its saved key (no LLM run).
func GetChatbotHealth(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	cfg, _ := config.Load()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()

	checks := []HealthCheck{}
	add := func(h HealthCheck) { checks = append(checks, h) }

	// 1. The AI Agents switch.
	agentsSwitch := HealthCheck{Key: agentswitch.SettingKey, Label: "Công tắc AI Agents", Status: "ok", Detail: "Đang bật"}
	if on, err := agents.Enabled(ctx, tenantID); err != nil {
		agentsSwitch.Status, agentsSwitch.Detail = "error", "Không đọc được công tắc: "+err.Error()
	} else if !on {
		agentsSwitch.Status, agentsSwitch.Detail = "error", "Đang tắt nên mọi bot dừng"
		agentsSwitch.Fix = "Bật AI Agents ở trang Tổng quan hoặc trang Agents AI."
	}
	add(agentsSwitch)

	// 2. Redis + worker queue.
	if db.RedisClient == nil {
		add(HealthCheck{Key: "redis", Label: "Redis (hàng đợi tin nhắn)", Status: "error", Detail: "Chưa cấu hình REDIS_URL", Fix: "Đặt REDIS_URL trong .env; không có Redis thì tin Zalo bị bỏ."})
	} else if err := db.RedisClient.Ping(ctx).Err(); err != nil {
		add(HealthCheck{Key: "redis", Label: "Redis (hàng đợi tin nhắn)", Status: "error", Detail: err.Error(), Fix: "Kiểm tra container Redis."})
	} else {
		add(HealthCheck{Key: "redis", Label: "Redis (hàng đợi tin nhắn)", Status: "ok"})
		add(queueHealth(cfg))
	}

	// 3. What the agents of each active Zalo channel run on, as the worker will
	// resolve it. Langflow only counts where an agent runs on it.
	settings := engine.LoadLangflowTenantSettings(tenantID)
	tenantCfg := engine.ResolveTenantLangflowConfig(settings, cfg)
	usesLangflow := false

	var channels []models.Channel
	db.DB.Where("tenant_id = ? AND channel_type IN ? AND is_active = true", tenantID, agents.ChatChannelTypes).Find(&channels)
	if len(channels) == 0 {
		add(HealthCheck{Key: "zalo_channel", Label: "Kênh Zalo", Status: "error", Detail: "Không có kênh Zalo nào đang hoạt động", Fix: "Kết nối kênh Zalo ở trang Kênh."})
	}

	backends := backendChecker{ctx: ctx, tenantID: tenantID, cfg: cfg, tenant: tenantCfg, probed: map[string]engine.FlowCheck{}}
	backends.calls, _ = engine.AIProviderStatuses(c.Request.Context(), tenantID)
	backends.backups = engine.AgentBackupModels(tenantID)
	reports := []ChannelLangflowReport{}
	for _, ch := range channels {
		var meta channelLangflowMeta
		if ch.Metadata != "" {
			_ = json.Unmarshal([]byte(ch.Metadata), &meta)
		}
		ov := engine.LangflowOverrides{APIURL: meta.LangflowAPIURL, APIKey: meta.LangflowAPIKey, FlowID: meta.LangflowFlowID, PublicFlowID: meta.LangflowPublicFlowID}
		eff := engine.ResolveLangflowConfig(ov, settings, cfg)
		// Personal Zalo turns only run on the AI Engine connection.
		personal := ch.ChannelType == "personal_zalo_import"
		if personal {
			eff = tenantCfg
		}
		reports = append(reports, ChannelLangflowReport{ChannelID: ch.ID, ChannelName: ch.Name, AutoReply: channelAutoReplyEnabled(ch), Effective: eff, HasOverride: !ov.IsEmpty()})

		if !channelAutoReplyEnabled(ch) {
			add(HealthCheck{Key: "auto_reply", Channel: ch.Name, Label: "Tự động trả lời", Status: "warn", Detail: "Đang tắt trên kênh này", Fix: "Bật \"Tự động trả lời\" của kênh ở trang Kênh."})
		}

		// The channel's coordinator needs an agent for customers or staff.
		// Read with the request's own context: slow probes of the channels
		// before this one must not make its agents look unreadable.
		staff, err := agents.ChannelPlan(c.Request.Context(), tenantID, ch.ID, agents.TierPrivate)
		var customer agents.Plan
		if err == nil {
			customer, err = agents.ChannelPlan(c.Request.Context(), tenantID, ch.ID, agents.TierPublic)
		}
		if err != nil {
			add(HealthCheck{Key: "agent", Channel: ch.Name, Label: "Agent trả lời", Status: "error", Detail: "Không đọc được Bộ điều phối của kênh: " + err.Error()})
		} else if staff.Mode != agents.ModeAgent && customer.Mode != agents.ModeAgent {
			add(HealthCheck{Key: "agent", Channel: ch.Name, Label: "Agent trả lời", Status: "error", Detail: "Kênh chưa có agent nào nên bot im lặng",
				Fix: "Mở trang Agents AI, bật Bộ điều phối của kênh và thêm agent vào đó."})
		}

		onLangflow := false
		for _, tier := range []struct {
			name string
			plan agents.Plan
		}{{agents.TierPrivate, staff}, {agents.TierPublic, customer}} {
			rows, langflow := backends.check(tier.plan, tier.name, eff, turnPlace{personal: personal, guests: true})
			for _, h := range rows {
				h.Channel = ch.Name
				add(h)
			}
			onLangflow = onLangflow || langflow
		}
		usesLangflow = usesLangflow || onLangflow
		if onLangflow && !personal && !ov.IsEmpty() {
			add(HealthCheck{Key: "channel_override", Channel: ch.Name, Label: "Cấu hình Langflow cũ trên kênh", Status: "warn",
				Detail: "Kênh còn lưu Langflow riêng (kiểu cũ). Giá trị này chỉ được dùng khi AI Engine để trống.",
				Fix:    leaveLangflowFix})
		}
	}

	// The sales coordinator answers a mission's customer in place of the
	// channel's agents.
	if team, ok, err := agents.SalesTeam(c.Request.Context(), tenantID); err != nil {
		add(HealthCheck{Key: "agent", Channel: agents.SalesTeamName, Label: "Agent trả lời", Status: "error", Detail: "Không đọc được Bộ điều phối bán hàng: " + err.Error()})
	} else if ok && team.IsActive {
		if sel, ok := team.Pick(agents.AudienceCustomer); ok {
			rows, langflow := backends.check(agents.Plan{Mode: agents.ModeAgent, Selection: sel}, agents.TierPublic, tenantCfg, turnPlace{})
			for _, h := range rows {
				h.Channel = team.Name
				add(h)
			}
			usesLangflow = usesLangflow || langflow
		}
	}

	if usesLangflow && tenantCfg.APIKeyWarning != "" {
		add(HealthCheck{Key: "langflow_api_key", Label: "Langflow API key", Status: "warn",
			Detail: "Không giải mã được API key đã lưu.", Fix: leaveLangflowFix})
	}

	// 4. ERP (Cloudify) — needed for stock/price/order/debt answers.
	add(erpHealth(tenantID, cfg))

	overall := "ok"
	for _, h := range checks {
		if h.Status == "error" {
			overall = "error"
			break
		}
		if h.Status == "warn" {
			overall = "warn"
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"status":   overall,
		"checks":   checks,
		"channels": reports,
		"checked":  time.Now().UTC().Format(time.RFC3339),
	})
}

// backendChecker checks what agents run on: a Langflow flow or their own model.
type backendChecker struct {
	ctx      context.Context
	tenantID string
	cfg      *config.Config
	// tenant is the AI Engine connection the worker falls back to when it
	// rejects a channel's own.
	tenant engine.LangflowConfig
	probed map[string]engine.FlowCheck
	// calls are how the last calls of each model ended.
	calls []models.AIProviderStatus
	// backups are the models that answer when an agent's own fails.
	backups []engine.AITaskModel
}

// turnPlace is where the turns of a checked plan come from.
type turnPlace struct {
	// personal is a personal Zalo channel, which refuses some flow settings
	// the OA accepts.
	personal bool
	// guests write there: customers nobody has identified. The sales
	// coordinator only gets customers of a mission.
	guests bool
}

func (b backendChecker) probe(lf engine.LangflowConfig, flow string) engine.FlowCheck {
	k := lf.APIURL + "|" + lf.APIKey + "|" + flow
	r, ok := b.probed[k]
	if !ok {
		r = engine.CheckLangflowFlow(b.ctx, lf.APIURL, lf.APIKey, flow)
		b.probed[k] = r
	}
	return r
}

// check returns a row for each flow or model that answers the plan's audience
// on tier, with the agents that run on it, and whether one of them runs on
// Langflow. A plan without an agent has none.
func (b backendChecker) check(plan agents.Plan, tier string, lf engine.LangflowConfig, at turnPlace) (rows []HealthCheck, langflow bool) {
	if plan.Mode != agents.ModeAgent {
		return nil, false
	}
	names := map[string][]string{}
	var order []string
	made := map[string]HealthCheck{}
	see := func(id, name string, row func() HealthCheck) {
		if _, ok := made[id]; !ok {
			order = append(order, id)
			made[id] = row()
		}
		names[id] = append(names[id], name)
	}
	for _, a := range plan.Selection.Candidates {
		turn := plan
		turn.Selection.Agent = a
		if _, native := turn.NativeRuntime(); native {
			see("native|"+a.Provider+"|"+a.Model, a.Name, func() HealthCheck { return b.model(a, tier) })
			continue
		}
		langflow = true
		if refused := personalFlowRefusal(turn, tier, lf); at.personal && refused != "" {
			see("refused|"+refused, a.Name, func() HealthCheck {
				h := flowRow(tier)
				h.Status, h.Detail = "error", refused
				h.Fix = leaveLangflowFix
				return h
			})
			continue
		}
		flow, src := workers.AgentTurnFlow(turn, lf, tier)
		see("langflow|"+flow, a.Name, func() HealthCheck { return b.flow(turn, tier, lf, flow, src) })
		// A guest is answered from documents on the AI Engine's customer flow
		// and key, never on the agent's own flow or the channel's connection.
		if tier == agents.TierPublic && at.guests && agents.AnswersFromDocuments(a) {
			if !engine.GuestKnowledgeConfigured(b.tenant) {
				see("guest", a.Name, func() HealthCheck {
					return HealthCheck{Key: "langflow_guest", Label: guestFlowLabel, Status: "warn",
						Detail: "khách chưa xác thực chưa được trả lời từ tài liệu, vì flow cho khách và khoá Langflow chưa lưu ở AI Engine hoặc flow này trùng flow nội bộ",
						Fix:    leaveLangflowFix}
				})
			} else if flow != b.tenant.PublicFlowID || lf.APIURL != b.tenant.APIURL || lf.APIKey != b.tenant.APIKey {
				see("guest", a.Name, func() HealthCheck {
					h := b.flow(turn, tier, b.tenant, b.tenant.PublicFlowID, b.tenant.PublicFlowIDSource)
					h.Key, h.Label = "langflow_guest", guestFlowLabel
					return h
				})
			}
		}
	}
	for _, id := range order {
		h := made[id]
		h.Detail = strings.Join(names[id], ", ") + ": " + h.Detail
		rows = append(rows, h)
	}
	return rows, langflow
}

// personalFlowRefusal says why a personal Zalo turn does not run on Langflow
// although a flow is set, or "" (the gates of personalZaloAI).
func personalFlowRefusal(turn agents.Plan, tier string, lf engine.LangflowConfig) string {
	staff := canonicalAIFlowID(lf.FlowID)
	own, _ := turn.Flow(lf.PublicFlowID)
	switch {
	case tier == agents.TierPublic && strings.TrimSpace(lf.PublicFlowID) == "":
		return "Zalo cá nhân chưa có flow riêng cho khách ở AI Engine nên không trả lời"
	case staff == "" && strings.TrimSpace(lf.PublicFlowID) == "":
		return "Zalo cá nhân không trả lời khi AI Engine chưa có flow nào"
	case canonicalAIFlowID(lf.PublicFlowID) == staff:
		return "Zalo cá nhân không trả lời khi flow khách trùng flow nội bộ ở AI Engine"
	case tier == agents.TierPublic && staff != "" && canonicalAIFlowID(own) == staff:
		return "Zalo cá nhân không trả lời khi agent cho khách dùng flow nội bộ"
	}
	return ""
}

const guestFlowLabel = "Flow cho khách chưa xác thực"

// flowRow starts the row of a flow that answers tier.
func flowRow(tier string) HealthCheck {
	if tier == agents.TierPrivate {
		return HealthCheck{Key: "langflow_" + tier, Label: "Flow nội bộ (nhân viên)"}
	}
	return HealthCheck{Key: "langflow_" + tier, Label: "Flow khách hàng / nhóm"}
}

// model checks a native agent's model as its runtime resolves it, without
// calling the provider.
func (b backendChecker) model(a agents.Agent, tier string) HealthCheck {
	h := HealthCheck{Key: "native_" + tier, Label: "Model trả lời khách hàng / nhóm", Status: "ok", Provider: a.Provider,
		Detail: fmt.Sprintf("gọi thẳng %s, model %s. Đã có khoá API, bot chưa gọi lần nào.", aiProviderName(a.Provider), a.Model)}
	if tier == agents.TierPrivate {
		h.Label = "Model trả lời nhân viên"
	}
	if err := engine.CheckTenantAIModel(b.tenantID, b.cfg, a.Provider, a.Model); err != nil {
		h.Status = "error"
		h.Detail = fmt.Sprintf("không dùng được %s, model %s (%v)", aiProviderName(a.Provider), a.Model, err)
		h.Fix = "Kiểm tra khoá của nhà cung cấp ở Cài đặt → Cấu hình AI và model của agent ở trang Agents AI."
		if key, _, keyErr := engine.TenantProviderCredentials(b.tenantID, b.cfg, a.Provider); keyErr == nil && key == "" {
			h.Detail = fmt.Sprintf("chưa có khoá API %s nên agent không trả lời được", aiProviderName(a.Provider))
			h.Fix = "Owner nhập khoá ở Cài đặt → Cấu hình AI, hoặc chọn nhà cung cấp khác cho agent ở trang Agents AI."
		}
	} else {
		h = withLastCall(h, a, b.calls)
	}
	if h.Status == "error" {
		for _, backup := range b.backups {
			if backup.Provider != a.Provider && engine.CheckTenantAIModel(b.tenantID, b.cfg, backup.Provider, backup.Model) == nil {
				h.Status = "warn"
				h.Detail += fmt.Sprintf(" Bot đang trả lời bằng model dự phòng %s / %s.", aiProviderName(backup.Provider), backup.Model)
				break
			}
		}
	}
	return h
}

// withLastCall adds to a model's row how its last calls ended.
func withLastCall(h HealthCheck, a agents.Agent, calls []models.AIProviderStatus) HealthCheck {
	for _, call := range calls {
		if call.Provider != a.Provider || call.Model != a.Model {
			continue
		}
		if engine.AIStatusFailing(call) {
			kind, name := plainerr.KindOf(call.Kind), plainerr.ServiceName(a.Provider)
			h.Status = "error"
			h.Detail = fmt.Sprintf("%s, model %s. Mã lỗi: %s.", kind.Cause(name), a.Model, call.Code)
			h.Fix = "Lỗi này thường tự hết sau ít phút. Nếu còn, kiểm tra ở Cài đặt → Cấu hình AI."
			if fix := kind.Fix(name); fix != "" {
				h.Fix = plainerr.Sentence(fix) + ", hoặc đổi model của agent ở trang Agents AI."
			}
		} else if call.LastOKAt != nil && call.Failures == 0 {
			h.Detail = fmt.Sprintf("gọi thẳng %s, model %s. Lần gọi gần nhất chạy tốt.", aiProviderName(a.Provider), a.Model)
		}
	}
	return h
}

// flow checks the Langflow flow of a turn, whose agent runs on Langflow.
func (b backendChecker) flow(turn agents.Plan, tier string, lf engine.LangflowConfig, flow, src string) HealthCheck {
	h := flowRow(tier)
	r := b.probe(lf, flow)
	if r.OK {
		h.Status, h.Detail = "ok", fmt.Sprintf("%s (flow %s, nguồn: %s)", r.Name, flow, sourceLabel(src))
		return h
	}
	h.Status = "error"
	h.Detail = fmt.Sprintf("%s — flow %s (nguồn flow: %s, nguồn key: %s)", r.Detail, flow, sourceLabel(src), sourceLabel(lf.APIKeySource))
	h.Fix = langflowFixHint(r)
	// The worker self-heals to the AI Engine config when Langflow rejects a
	// channel override (not when it cannot be reached, see
	// engine.IsLangflowConfigError); report that as a warning, not an outage.
	if (r.Problem == "bad_key" || r.Problem == "flow_missing") && lf.UsesChannelOverride() && !lf.Equivalent(b.tenant, tier) {
		tFlow, _ := workers.AgentTurnFlow(turn, b.tenant, tier)
		if tr := b.probe(b.tenant, tFlow); tr.OK {
			h.Status = "warn"
			h.Detail += fmt.Sprintf(". Bot đang tự chuyển sang cấu hình AI Engine (%s) nên vẫn trả lời được.", tr.Name)
		}
	}
	return h
}

// aiProviderName is how the app writes an AI vendor's name.
func aiProviderName(provider string) string { return plainerr.ServiceName(provider) }

func sourceLabel(src string) string {
	switch src {
	case engine.LangflowSourceChannel:
		return "cài đặt kênh"
	case engine.LangflowSourceTenant:
		return "AI Engine"
	case engine.LangflowSourceEnv:
		return ".env"
	case workers.FlowSourceAgent:
		return "flow riêng của agent"
	default:
		return "chưa cấu hình"
	}
}

// leaveLangflowFix is what to do about any Langflow problem: the app has no
// Langflow settings to correct any more, the agent moves off it.
const leaveLangflowFix = "Chuyển agent sang gọi thẳng AI ở trang Agents AI, tab Agent chuyên môn."

func langflowFixHint(r engine.FlowCheck) string {
	if r.Problem == "unreachable" {
		return leaveLangflowFix + " Cần bot trả lời lại ngay thì khởi động lại server Langflow."
	}
	return leaveLangflowFix
}

func queueHealth(cfg *config.Config) HealthCheck {
	h := HealthCheck{Key: "queue", Label: "Hàng đợi worker"}
	opt, err := asynq.ParseRedisURI(cfg.RedisURL)
	if err != nil {
		h.Status, h.Detail = "warn", "Không đọc được REDIS_URL: "+err.Error()
		return h
	}
	insp := asynq.NewInspector(opt)
	defer insp.Close()
	servers, err := insp.Servers()
	if err != nil || len(servers) == 0 {
		h.Status, h.Detail = "error", "Không thấy worker nào đang chạy"
		h.Fix = "Khởi động lại app/worker; khi worker dừng, tin nhắn chỉ nằm chờ trong hàng đợi."
		return h
	}
	info, err := insp.GetQueueInfo("default")
	if err != nil {
		h.Status, h.Detail = "ok", fmt.Sprintf("%d worker đang chạy", len(servers))
		return h
	}
	h.Detail = fmt.Sprintf("%d worker · chờ %d · đang retry %d · thất bại %d", len(servers), info.Pending, info.Retry, info.Archived)
	switch {
	case info.Pending > 50:
		h.Status, h.Fix = "warn", "Hàng đợi đang dồn. Kiểm tra nhà cung cấp AI của agent có chậm hoặc hết hạn mức không."
	case info.Retry > 0:
		h.Status, h.Fix = "warn", "Có tin đang retry; xem log [zalo-drop]/[worker] để biết lý do."
	default:
		h.Status = "ok"
	}
	return h
}

func erpHealth(tenantID string, cfg *config.Config) HealthCheck {
	h := HealthCheck{Key: "erp", Label: "ERP Cloudify (tồn kho, giá, đơn, công nợ)"}
	url, dbName, login, password, err := loadCloudifyCredentials(tenantID, cfg)
	if err != nil || url == "" || login == "" || password == "" {
		h.Status, h.Detail, h.Fix = "error", "Chưa cấu hình đủ ERP", "Nhập URL, tài khoản, mật khẩu Cloudify ở trang ERP."
		return h
	}
	client := &pkg.CloudifyClient{BaseURL: url, DB: dbName, Login: login, Password: password}
	if err := client.TestConnection(); err != nil {
		h.Status, h.Detail, h.Fix = "error", err.Error(), "Kiểm tra tài khoản Cloudify ở trang ERP."
		return h
	}
	h.Status, h.Detail = "ok", url
	return h
}
