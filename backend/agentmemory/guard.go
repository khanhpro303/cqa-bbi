package agentmemory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

const (
	guardTimeout     = 45 * time.Second
	guardMaxMemories = 30
	guardTextRunes   = 800
	// guardAlertMemories bounds the memories quoted in a staff warning.
	guardAlertMemories = 3
	// guardNames bounds the names the AI reads for one customer code.
	guardNames = 3
)

// Judge asks a model to decide about an action: it returns the model's raw
// answer and the model's name. Tests replace it.
type Judge func(ctx context.Context, tenantID, system, input string) (answer, model string, err error)

// Guard is the action guard main registers (engine.RegisterActionGuard):
// before an automated job reaches a customer, the AI reads what it was
// taught about them and decides whether the job may go ahead now.
//
// Only memories that can apply are read: company memories and the personal
// memories of the staff who look after the customer's CRM group, about the
// action's customers, or limiting actions in general. With none, the action
// goes ahead without an AI call.
func Guard(cfg *config.Config) func(context.Context, engine.ActionCheck) engine.ActionDecision {
	judge := TenantJudge(cfg)
	return func(ctx context.Context, a engine.ActionCheck) engine.ActionDecision {
		return CheckWith(ctx, a, judge)
	}
}

// TenantJudge asks the model the tenant set for the guard task (AI Engine,
// per-task models), else the tenant's default model.
func TenantJudge(cfg *config.Config) Judge {
	return func(ctx context.Context, tenantID, system, input string) (string, string, error) {
		resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.PromptAgentMemoryGuard)
		if err != nil {
			return "", "", err
		}
		if resolved.Client == nil {
			return "", "", errors.New("no AI model for the memory guard")
		}
		callCtx, cancel := context.WithTimeout(ctx, guardTimeout)
		defer cancel()
		var resp ai.AIResponse
		if jp, ok := resolved.Client.(ai.JSONProvider); ok {
			resp, err = jp.AnalyzeJSON(callCtx, system, input)
		} else {
			resp, err = resolved.Client.AnalyzeChat(callCtx, system, input)
		}
		engine.RecordAITask(ctx, tenantID, engine.PromptAgentMemoryGuard, resolved, resp, err)
		model := strings.Trim(resolved.Provider+"/"+resolved.Model, "/")
		if resp.Model != "" {
			model = strings.Trim(resp.Provider+"/"+resp.Model, "/")
		}
		return resp.Content, model, err
	}
}

// CheckWith decides about a with judge.
func CheckWith(ctx context.Context, a engine.ActionCheck, judge Judge) engine.ActionDecision {
	if db.DB == nil {
		return engine.ActionDecision{}
	}
	a.CustomerCodes = NormalizeCodes(a.CustomerCodes)
	memories, err := actionMemories(ctx, a)
	if err != nil {
		log.Printf("[agentmemory] guard tenant=%s kind=%s: load memories: %v", a.TenantID, a.Kind, err)
		return engine.ActionDecision{Hold: true, Reason: "AI chưa kiểm tra được các ghi nhớ nên tạm dừng để nhân viên xem lại."}
	}
	if len(memories) == 0 {
		return engine.ActionDecision{}
	}
	system := engine.ComposeTaskPrompt(engine.TaskPromptInstructions(a.TenantID, engine.PromptAgentMemoryGuard),
		guardFormat(), nil)
	answer, model, err := judge(ctx, a.TenantID, system, guardInput(a, actionCustomers(ctx, a), memories))
	decision := parseGuardAnswer(answer, memories)
	if err != nil {
		// Someone taught the AI something about this customer and it could
		// not be checked: hold, and let staff decide.
		decision = engine.ActionDecision{Hold: true,
			Reason:    "AI chưa kiểm tra được các ghi nhớ về khách này nên tạm dừng để nhân viên xem lại.",
			MemoryIDs: idsOf(memories)}
	} else if slices.ContainsFunc(memories, func(m models.AgentMemory) bool { return m.Scope == models.AgentMemoryPersonal }) {
		// Model output can restate a personal memory even if it omits that
		// memory's ID. The decision log and team alert are shared surfaces.
		decision.Reason = ""
		decision.Advice = ""
		if decision.Hold {
			decision.Reason = "Có ghi nhớ cá nhân liên quan. Nhân viên phụ trách cần xem lại tác vụ."
		}
	} else {
		decision.Memories = memoryTexts(memories, decision.MemoryIDs)
	}
	decision.DecisionID = recordDecision(ctx, a, decision, model)
	return decision
}

func guardFormat() string {
	p, _ := engine.LookupTaskPrompt(engine.PromptAgentMemoryGuard)
	return p.Format
}

// actionMemories are the memories that can apply to a.
func actionMemories(ctx context.Context, a engine.ActionCheck) ([]models.AgentMemory, error) {
	responsible, err := responsibleStaff(ctx, a.TenantID, a.CRMGroupID, a.CustomerCodes)
	if err != nil {
		return nil, err
	}
	owned, args := "scope = ?", []any{models.AgentMemoryCompany}
	for _, v := range responsible {
		cond, own := ownerSQL(v)
		if v.UserID == "" {
			// A record without an account now still looks after its customers:
			// what was taught on it keeps holding, whoever taught it. Nobody
			// reads it here: a reason from a personal memory is masked.
			cond, own = "owner_staff_id IN ?", []any{v.StaffIDs}
		}
		owned += " OR (scope = ? AND " + cond + ")"
		args = append(append(args, models.AgentMemoryPersonal), own...)
	}
	var list []models.AgentMemory
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND status = ?", a.TenantID, models.AgentMemoryActive).
		Where("("+owned+")", args...).Order("updated_at DESC").Limit(maxLoaded).Find(&list).Error; err != nil {
		return nil, err
	}
	// What was taught about these very customers comes first: general rules
	// must not push it out.
	var about, general []models.AgentMemory
	for _, m := range rank(list) {
		if len(m.CustomerCodes) == 0 && m.GuardsActions {
			general = append(general, m)
		} else if sharesCode(m.CustomerCodes, a.CustomerCodes) {
			about = append(about, m)
		}
	}
	out := append(about, general...)
	return out[:min(len(out), guardMaxMemories)], nil
}

// GuardGap reports whether the guard would let automatic actions go although
// m, a memory of v, was taught to limit them: it reads personal memories only
// of the staff who look after the customer in the CRM (actionMemories). codes
// are the customers of m that v does not look after; none when m names no
// customer and v looks after nobody.
func GuardGap(ctx context.Context, v Viewer, m models.AgentMemory) (gap bool, codes []string, err error) {
	if !m.GuardsActions || m.Scope != models.AgentMemoryPersonal {
		return false, nil, nil
	}
	staffIDs, err := staffIDsOf(ctx, v.TenantID, v.UserID, v.StaffIDs)
	if err != nil {
		return false, nil, err
	}
	if len(m.CustomerCodes) == 0 {
		groups, err := lookedAfterGroups(ctx, v.TenantID, staffIDs)
		return err == nil && len(groups) == 0, nil, err
	}
	theirs, err := lookedAfterCodes(ctx, v.TenantID, staffIDs)
	if err != nil {
		return false, nil, err
	}
	for _, code := range m.CustomerCodes {
		if !slices.Contains(theirs, code) {
			codes = append(codes, code)
		}
	}
	return len(codes) > 0, codes, nil
}

// responsibleStaff are the staff of a CRM group, as the owners of what they
// taught: one viewer per Zalo staff record. An action outside a group (a 1:1
// chat, an email) counts the staff of every CRM group with one of its codes.
func responsibleStaff(ctx context.Context, tenantID, groupID string, codes []string) (staff []Viewer, err error) {
	groups := []string{groupID}
	if groupID == "" {
		if groups, err = groupsWithCodes(ctx, tenantID, codes); err != nil || len(groups) == 0 {
			return nil, err
		}
	}
	var rows []models.ZaloWhitelist
	err = db.DB.WithContext(ctx).Model(&models.ZaloWhitelist{}).Select("zalo_whitelist.id", "zalo_whitelist.user_id").
		Joins("JOIN crm_group_employees AS e ON e.zalo_whitelist_id = zalo_whitelist.id").
		Where("e.group_id IN ? AND zalo_whitelist.tenant_id = ? AND zalo_whitelist.status = ?", groups, tenantID, "active").
		Distinct().Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		staff = append(staff, Viewer{TenantID: tenantID, UserID: strings.TrimSpace(r.UserID), StaffIDs: []string{r.ID}})
	}
	return staff, nil
}

// groupsWithCodes are the CRM groups that serve one of the codes.
func groupsWithCodes(ctx context.Context, tenantID string, codes []string) ([]string, error) {
	var out []string
	for _, code := range codes {
		matches, args := db.CustomerCodeMatch("customer_code", code)
		conn := db.DB.WithContext(ctx)
		linked := conn.Model(&models.CRMGroupCustomerCode{}).Select("group_id").Where("tenant_id = ?", tenantID).Where(matches, args...)
		var ids []string
		if err := conn.Model(&models.CRMGroup{}).Where("tenant_id = ? AND archived_at IS NULL", tenantID).
			Where(conn.Where(matches, args...).Or("id IN (?)", linked)).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		out = append(out, ids...)
	}
	return out, nil
}

var vietnameseWeekdays = [...]string{"Chủ nhật", "Thứ Hai", "Thứ Ba", "Thứ Tư", "Thứ Năm", "Thứ Sáu", "Thứ Bảy"}

// actionWho names the action's customers and CRM group, so the AI can match
// a memory that names a customer without a code.
type actionWho struct {
	Names map[string]string // customer code -> name, or names (guardNames)
	Group string
}

// actionCustomers reads the names of the action's customers (the ERP
// customer cache) and its CRM group.
func actionCustomers(ctx context.Context, a engine.ActionCheck) actionWho {
	who := actionWho{Names: map[string]string{}}
	if db.DB == nil {
		return who
	}
	if len(a.CustomerCodes) > 0 {
		var rows []models.CachedCustomer
		db.DB.WithContext(ctx).Select("ma", "ho_va_ten").Where("tenant_id = ? AND TRIM(SUBSTRING_INDEX(ma, ' - ', 1)) IN ?", a.TenantID, a.CustomerCodes).
			Order("ma").Find(&rows)
		// "S084" and "S084 - Chợ Bảo Hộ" can be two customers of the ERP: the
		// AI reads both names.
		names := map[string][]string{}
		for _, r := range rows {
			code, name := offerdata.NormalizeCustomerCode(r.MA), strings.TrimSpace(r.HO_VA_TEN)
			if name != "" && !slices.Contains(names[code], name) && len(names[code]) < guardNames {
				names[code] = append(names[code], name)
			}
		}
		for code, list := range names {
			who.Names[code] = strings.Join(list, " / ")
		}
	}
	if a.CRMGroupID != "" {
		var g models.CRMGroup
		if db.DB.WithContext(ctx).Select("name").Where("id = ? AND tenant_id = ?", a.CRMGroupID, a.TenantID).Take(&g).Error == nil {
			who.Group = strings.TrimSpace(g.Name)
		}
	}
	return who
}

func guardInput(a engine.ActionCheck, who actionWho, memories []models.AgentMemory) string {
	tz := engine.TenantTimezone(a.TenantID)
	location, err := time.LoadLocation(tz)
	if err != nil || location == nil {
		location = time.Local
	}
	at := a.At.In(location)
	var b strings.Builder
	b.WriteString("<hanh_dong>\n")
	b.WriteString("Việc: " + actionLabel(a) + "\n")
	b.WriteString(fmt.Sprintf("Thời điểm: %s, %s %s (giờ %s)\n", at.Format("15:04"), vietnameseWeekdays[at.Weekday()], at.Format("02/01/2006"), tz))
	if len(a.CustomerCodes) > 0 {
		customers := make([]string, 0, len(a.CustomerCodes))
		for _, code := range a.CustomerCodes {
			if name := who.Names[code]; name != "" {
				code += " (" + engine.UntrustedText(name) + ")"
			}
			customers = append(customers, code)
		}
		b.WriteString("Khách: " + strings.Join(customers, ", ") + "\n")
	}
	if who.Group != "" {
		b.WriteString("Nhóm Zalo của khách: " + engine.UntrustedText(who.Group) + "\n")
	}
	if text := strings.TrimSpace(a.Text); text != "" {
		b.WriteString("Nội dung tin sắp gửi: " + engine.UntrustedText(clipRunes(text, guardTextRunes)) + "\n")
	}
	b.WriteString("</hanh_dong>\n<ghi_nho>")
	for _, m := range memories {
		b.WriteString("\n- " + Line(m))
	}
	b.WriteString("\n</ghi_nho>")
	return b.String()
}

func actionLabel(a engine.ActionCheck) string {
	kind := map[string]string{
		engine.ActionCampaignDebt:      "tự động gửi tin nhắc công nợ cho khách",
		engine.ActionCampaignOffer:     "tự động gửi tin chào hàng cho khách",
		engine.ActionCampaignBroadcast: "tự động gửi tin chiến dịch vào nhóm Zalo của khách",
		engine.ActionFollowUp:          "tự động gửi tin chăm sóc khách sau đơn hàng",
		engine.ActionSalesOpening:      "bot bán hàng tự nhắn chào hàng khách trước",
		engine.ActionReconciliation:    "tự động gửi file đối soát công nợ cho khách",
		engine.ActionDropshipFee:       "tự động nhắc khách trả phí vận chuyển dropship kèm mã QR",
		engine.ActionOrderDebt:         "tự động nhắc công nợ quá hạn ngay sau khi khách xác nhận đơn",
	}[a.Kind]
	if kind == "" {
		kind = a.Kind
	}
	if label := strings.TrimSpace(a.Label); label != "" {
		kind += " (" + engine.UntrustedText(label) + ")"
	}
	return kind
}

// parseGuardAnswer reads the model's JSON. Anything else holds the action:
// the model was asked because a memory may apply.
func parseGuardAnswer(answer string, memories []models.AgentMemory) engine.ActionDecision {
	var parsed struct {
		Decision  string   `json:"decision"`
		Reason    string   `json:"reason"`
		Advice    string   `json:"advice"`
		MemoryIDs []string `json:"memory_ids"`
	}
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end <= start || json.Unmarshal([]byte(answer[start:end+1]), &parsed) != nil {
		return engine.ActionDecision{Hold: true, MemoryIDs: idsOf(memories),
			Reason: "AI trả lời không đúng định dạng khi kiểm tra ghi nhớ nên tạm dừng để nhân viên xem lại."}
	}
	d := engine.ActionDecision{
		Reason: clipRunes(engine.UntrustedText(parsed.Reason), 400),
		Advice: clipRunes(engine.UntrustedText(parsed.Advice), 300),
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Decision)) {
	case "allow":
	case "hold":
		d.Hold = true
	default:
		d.Hold = true
		if d.Reason == "" {
			d.Reason = "AI không đưa ra quyết định rõ ràng nên tạm dừng để nhân viên xem lại."
		}
	}
	for _, ref := range parsed.MemoryIDs {
		if m, ok := find(memories, ref); ok && !slices.Contains(d.MemoryIDs, m.ID) {
			d.MemoryIDs = append(d.MemoryIDs, m.ID)
		}
	}
	if d.Hold && len(d.MemoryIDs) == 0 {
		d.MemoryIDs = idsOf(memories)
	}
	if d.Hold && d.Reason == "" {
		d.Reason = "Trái với điều AI đã được dạy về khách này."
	}
	return d
}

func idsOf(list []models.AgentMemory) []string {
	out := make([]string, 0, len(list))
	for _, m := range list {
		out = append(out, m.ID)
	}
	return out
}

func memoryTexts(list []models.AgentMemory, ids []string) []string {
	var out []string
	for _, m := range list {
		if slices.Contains(ids, m.ID) && len(out) < guardAlertMemories {
			out = append(out, clipRunes(m.Content, 200))
		}
	}
	return out
}

func recordDecision(ctx context.Context, a engine.ActionCheck, d engine.ActionDecision, model string) string {
	decision := "allow"
	if d.Hold {
		decision = "hold"
	}
	row := models.AgentGuardDecision{
		ID: uuid.NewString(), TenantID: a.TenantID, Kind: clipRunes(a.Kind, 40), Label: clipRunes(a.Label, 255),
		RefID: a.RefID, ChannelID: a.ChannelID, CustomerCodes: emptyIfNil(a.CustomerCodes), Decision: decision,
		Reason: d.Reason, Advice: d.Advice, MemoryIDs: emptyIfNil(d.MemoryIDs), Preview: clipRunes(a.Text, 300),
		Model: clipRunes(model, 128), CreatedAt: time.Now(),
	}
	if err := db.DB.WithContext(context.WithoutCancel(ctx)).Create(&row).Error; err != nil {
		log.Printf("[agentmemory] guard tenant=%s: record decision: %v", a.TenantID, err)
		return ""
	}
	return row.ID
}
