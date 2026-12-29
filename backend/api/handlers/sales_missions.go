package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/salesmissions"
)

// Sales missions page (Agents AI › Nhiệm vụ bán hàng). The floor price is
// shown to managers here; it is never sent to an AI.

type salesMissionView struct {
	models.SalesMission
	StatusLabel string `json:"status_label"`
	// BotBrief is exactly what the answering agent reads about the mission.
	BotBrief string `json:"bot_brief,omitempty"`
}

func salesMissionLocation(tenantID string) *time.Location {
	loc, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil || loc == nil {
		return time.Local
	}
	return loc
}

func salesMissionError(c *gin.Context, err error) {
	var field *salesmissions.FieldError
	switch {
	case errors.As(err, &field):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "invalid", "field": field.Field, "message": field.Message})
	case errors.Is(err, salesmissions.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case errors.Is(err, salesmissions.ErrClosed):
		c.JSON(http.StatusConflict, gin.H{"error": "closed", "message": "Nhiệm vụ đã kết thúc, không sửa được."})
	default:
		agentServerError(c, "sales mission", err)
	}
}

// ListSalesMissions lists the tenant's missions (?status=open|<status>).
func ListSalesMissions(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	list, err := salesmissions.List(c.Request.Context(), tenantID, strings.TrimSpace(c.Query("status")))
	if err != nil {
		salesMissionError(c, err)
		return
	}
	out := make([]salesMissionView, 0, len(list))
	for _, m := range list {
		out = append(out, salesMissionView{SalesMission: m, StatusLabel: salesmissions.StatusLabel(m.Status)})
	}
	c.JSON(http.StatusOK, gin.H{"missions": out})
}

// GetSalesMission returns a mission, its history and what the bot reads.
func GetSalesMission(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	ctx := c.Request.Context()
	m, events, err := salesmissions.Get(ctx, tenantID, c.Param("missionId"))
	if err != nil {
		salesMissionError(c, err)
		return
	}
	var questions []models.SalesMissionQuestion
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND mission_id = ?", tenantID, m.ID).Order("asked_at DESC").Limit(50).Find(&questions).Error; err != nil {
		salesMissionError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"mission": salesMissionView{SalesMission: *m, StatusLabel: salesmissions.StatusLabel(m.Status),
			BotBrief: salesmissions.Brief(*m, salesMissionLocation(tenantID), salesmissions.WaitingQuestions(ctx, *m)...)},
		"events":    events,
		"questions": questions,
	})
}

// CreateSalesMission saves a new mission.
func CreateSalesMission(c *gin.Context) {
	var in salesmissions.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	m, err := salesmissions.Create(c.Request.Context(), tenantID, userID, in)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "sales_mission.create", "sales_mission", m.ID, m.Title, "", c.ClientIP())
	startOpening(tenantID, m)
	c.JSON(http.StatusCreated, gin.H{"mission": salesMissionView{SalesMission: *m, StatusLabel: salesmissions.StatusLabel(m.Status)}})
}

// UpdateSalesMission edits a mission that is not finished.
func UpdateSalesMission(c *gin.Context) {
	var in salesmissions.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	m, err := salesmissions.Update(c.Request.Context(), tenantID, c.Param("missionId"), userID, in)
	if err != nil {
		salesMissionError(c, err)
		return
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "sales_mission.update", "sales_mission", m.ID, m.Title, "", c.ClientIP())
	startOpening(tenantID, m)
	c.JSON(http.StatusOK, gin.H{"mission": salesMissionView{SalesMission: *m, StatusLabel: salesmissions.StatusLabel(m.Status)}})
}

// SetSalesMissionStatus pauses, resumes, cancels or closes a mission by hand.
func SetSalesMissionStatus(c *gin.Context) {
	var req struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), middleware.GetUserID(c)
	m, err := salesmissions.SetStatus(c.Request.Context(), tenantID, c.Param("missionId"), userID, req.Status, truncateRunes(req.Note, 1000))
	if err != nil {
		salesMissionError(c, err)
		return
	}
	db.LogActivity(tenantID, userID, middleware.GetUserEmail(c), "sales_mission.status", "sales_mission", m.ID, m.Title+" → "+req.Status, "", c.ClientIP())
	startOpening(tenantID, m)
	c.JSON(http.StatusOK, gin.H{"mission": salesMissionView{SalesMission: *m, StatusLabel: salesmissions.StatusLabel(m.Status)}})
}

// SalesMissionOptions feeds the mission form: products, product lines and
// customers that match q from the ERP cache, the internal CRM groups that can receive
// alerts, and the agents that have the mission tools.
func SalesMissionOptions(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := middleware.GetTenantID(c)
	out := gin.H{}
	// ?pick=product|customer&q= lists the picker's choices; an empty q lists
	// the first ones, so the picker shows something as soon as it opens.
	// ?product= / ?customer= (non-empty) are the older form of the same.
	pick, q := c.Query("pick"), strings.TrimSpace(c.Query("q"))
	if v := strings.TrimSpace(c.Query("product")); v != "" {
		pick, q = "product", v
	} else if v := strings.TrimSpace(c.Query("customer")); v != "" {
		pick, q = "customer", v
	}
	switch pick {
	case "product":
		products, err := salesMissionProductChoices(ctx, tenantID, q)
		if err != nil {
			agentServerError(c, "sales mission products", err)
			return
		}
		out["products"] = products
		if len(products) == 0 {
			out["cache_empty"] = cacheEmpty(ctx, &models.CachedProduct{}, tenantID)
		}
		c.JSON(http.StatusOK, out)
		return
	case "line":
		lines, err := salesMissionLineChoices(ctx, tenantID, q)
		if err != nil {
			agentServerError(c, "sales mission lines", err)
			return
		}
		out["lines"] = lines
		if len(lines) == 0 {
			out["cache_empty"] = cacheEmpty(ctx, &models.CachedProduct{}, tenantID)
		}
		c.JSON(http.StatusOK, out)
		return
	case "customer":
		customers, err := salesMissionCustomerChoices(ctx, tenantID, q)
		if err != nil {
			agentServerError(c, "sales mission customers", err)
			return
		}
		out["customers"] = customers
		if len(customers) == 0 {
			out["cache_empty"] = cacheEmpty(ctx, &models.CachedCustomer{}, tenantID)
		}
		c.JSON(http.StatusOK, out)
		return
	}
	// No pick: the form's other choices.
	var groups []models.CRMGroup
	db.DB.WithContext(ctx).Where("tenant_id = ? AND COALESCE(TRIM(zalo_group_id), '') <> '' AND COALESCE(TRIM(channel_id), '') <> ''", tenantID).
		Where("COALESCE(TRIM(customer_code), '') = ''").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_groups.id)").
		Where("NOT EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_groups.id)").
		Where("EXISTS (SELECT 1 FROM channels WHERE channels.id = crm_groups.channel_id AND channels.tenant_id = crm_groups.tenant_id AND channels.is_active = ? AND channels.channel_type IN ?)", true, agents.ChatChannelTypes).
		Preload("Channel").
		Order("name").Limit(200).Find(&groups)
	alertGroups := make([]gin.H, 0, len(groups))
	confirmed := map[string]map[string]bool{}
	for _, g := range groups {
		if g.Channel == nil {
			continue
		}
		kind := "Zalo OA"
		if g.Channel.ChannelType == "personal_zalo_import" {
			kind = "Zalo cá nhân"
			if confirmed[g.ChannelID] == nil {
				eligible, err := personalzaloalerts.ListGroups(ctx, *g.Channel, true)
				if err != nil {
					agentServerError(c, "sales mission groups", err)
					return
				}
				confirmed[g.ChannelID] = map[string]bool{}
				for _, group := range eligible {
					confirmed[g.ChannelID][group.ID] = true
				}
			}
			if !confirmed[g.ChannelID][g.ZaloGroupID] {
				continue
			}
		}
		alertGroups = append(alertGroups, gin.H{"id": g.ID, "name": g.Name + " · " + g.Channel.Name + " (" + kind + ")"})
	}
	list, err := agents.ListAgents(ctx, tenantID)
	if err != nil {
		agentServerError(c, "sales mission options", err)
		return
	}
	missionAgents := make([]gin.H, 0)
	for _, a := range list {
		if a.IsSales() {
			missionAgents = append(missionAgents, gin.H{"key": a.Key, "name": a.Name, "is_active": a.IsActive})
		}
	}
	enabled, _ := agents.Enabled(ctx, tenantID)
	team, hasTeam, err := agents.SalesTeam(ctx, tenantID)
	if err != nil {
		agentServerError(c, "sales mission options", err)
		return
	}
	var owners []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
		// Avatar is looked up after the query; the picker falls back to initials.
		Avatar string `gorm:"-" json:"avatar,omitempty"`
	}
	db.DB.WithContext(ctx).Table("users").Select("users.id, users.name, users.email").
		Joins("JOIN user_tenants ON user_tenants.user_id = users.id").
		Where("user_tenants.tenant_id = ?", tenantID).Order("users.name, users.email").Limit(500).Scan(&owners)
	ownerIDs := make([]string, len(owners))
	for i, owner := range owners {
		ownerIDs[i] = owner.ID
	}
	avatars, err := db.UserAvatars(db.DB.WithContext(ctx), tenantID, ownerIDs...)
	if err != nil {
		log.Printf("sales mission options: tenant=%s: load avatars: %v", tenantID, err)
	}
	for i := range owners {
		owners[i].Avatar = avatars[owners[i].ID]
	}
	var chans []models.Channel
	db.DB.WithContext(ctx).Select("id", "name", "channel_type", "metadata").
		Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", tenantID, true, []string{"zalo_oa", "personal_zalo_import"}).
		Order("name").Find(&chans)
	contactChannels := make([]gin.H, 0, len(chans))
	for _, ch := range chans {
		if ch.StaffZalo() {
			continue
		}
		contactChannels = append(contactChannels, gin.H{"id": ch.ID, "name": ch.Name, "channel_type": ch.ChannelType})
	}
	out["alert_groups"] = alertGroups
	out["agents"] = missionAgents
	out["agents_enabled"] = enabled
	out["owners"] = owners
	out["contact_channels"] = contactChannels
	out["sales_team"] = gin.H{"exists": hasTeam, "active": hasTeam && team.IsActive, "id": team.ID}
	c.JSON(http.StatusOK, out)
}

// ListSalesTemplates returns the ready-made texts the sales screens offer
// ("Dùng mẫu"), as edited in AI Engine. field says which box each fills:
// agent_prompt, team_persona or mission_note.
func ListSalesTemplates(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	fields := map[string]string{
		engine.PromptSalesAgentTemplate:             "agent_prompt",
		engine.PromptSalesAgentClearanceTemplate:    "agent_prompt",
		engine.PromptSalesAgentConsultativeTemplate: "agent_prompt",
		engine.PromptSalesTeamTemplate:              "team_persona",
		engine.PromptSalesMissionNoteTemplate:       "mission_note",
		engine.PromptSalesMissionLoyalTemplate:      "mission_note",
	}
	out := make([]gin.H, 0, len(engine.SalesTemplateKeys))
	for _, key := range engine.SalesTemplateKeys {
		prompt, ok := engine.LookupTaskPrompt(key)
		if !ok {
			continue
		}
		out = append(out, gin.H{"key": key, "title": prompt.Title, "field": fields[key], "text": engine.TaskPromptInstructions(tenantID, key)})
	}
	c.JSON(http.StatusOK, gin.H{"templates": out})
}

// salesMissionProductChoices lists up to 20 cached products matching q by
// SKU or name (all when q is empty). "_DK" copies carry no price: a lot is
// sold by the real SKU, whose stock already counts its copy (see
// SalesMissionProduct).
func salesMissionProductChoices(ctx context.Context, tenantID, q string) ([]gin.H, error) {
	query := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID).Scopes(engine.ExcludeDKCopies)
	if q != "" {
		like := "%" + q + "%"
		query = query.Where("ma LIKE ? OR ten LIKE ? OR ten_dong_bo_web LIKE ?", like, like, like)
	}
	var rows []models.CachedProduct
	if err := query.Order("ma").Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	products := make([]gin.H, 0, len(rows))
	for _, p := range rows {
		products = append(products, gin.H{"sku": p.MA, "name": strings.TrimSpace(p.TEN), "unit": strings.TrimSpace(p.DVT), "price": p.DON_GIA_BAN})
	}
	return products, nil
}

// salesMissionLineChoices lists up to 20 product lines (mã cha) whose code,
// web name, SKU or SKU name matches q, with their SKU count and price range.
// "_DK" copy lines are left out: their stock is counted with the real line.
func salesMissionLineChoices(ctx context.Context, tenantID, q string) ([]gin.H, error) {
	query := db.DB.WithContext(ctx).Model(&models.CachedProduct{}).
		Select("ma_cha, MAX(ten_dong_bo_web) AS web_name, MIN(ten) AS name, COUNT(*) AS variants, "+
			"MIN(CASE WHEN don_gia_ban > 0 THEN don_gia_ban END) AS price_min, MAX(don_gia_ban) AS price_max, MAX(dvt) AS unit").
		Where("tenant_id = ? AND COALESCE(TRIM(ma_cha), '') <> ''", tenantID).Scopes(engine.ExcludeDKCopies)
	if q != "" {
		like := "%" + q + "%"
		query = query.Where("ma_cha LIKE ? OR ten_dong_bo_web LIKE ? OR ma LIKE ? OR ten LIKE ?", like, like, like, like)
	}
	var rows []struct {
		MaCha    string
		WebName  string
		Name     string
		Variants int
		PriceMin *float64
		PriceMax *float64
		Unit     string
	}
	if err := query.Group("ma_cha").Order("web_name, ma_cha").Limit(20).Scan(&rows).Error; err != nil {
		return nil, err
	}
	lines := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		name := strings.TrimSpace(r.WebName)
		if name == "" {
			name = strings.TrimSpace(r.Name)
		}
		var low, high float64
		if r.PriceMin != nil {
			low = *r.PriceMin
		}
		if r.PriceMax != nil {
			high = *r.PriceMax
		}
		lines = append(lines, gin.H{"code": r.MaCha, "name": name, "variants": r.Variants, "price_min": low, "price_max": high, "unit": strings.TrimSpace(r.Unit)})
	}
	return lines, nil
}

// salesMissionCustomerChoices lists up to 20 cached customers matching q by
// code, name or phone (all when q is empty).
func salesMissionCustomerChoices(ctx context.Context, tenantID, q string) ([]gin.H, error) {
	query := db.DB.WithContext(ctx).Where("tenant_id = ?", tenantID)
	if q != "" {
		like := "%" + q + "%"
		query = query.Where("ma LIKE ? OR ho_va_ten LIKE ? OR dien_thoai LIKE ?", like, like, like)
	}
	var rows []models.CachedCustomer
	if err := query.Order("ma").Limit(20).Find(&rows).Error; err != nil {
		return nil, err
	}
	// One entry per code: several ERP rows can share a code ("S084" and
	// "S084 - Thuần"), and two choices with one value made the picker show
	// the other row's label after a pick. Names that repeat the code
	// ("S084 - Thuần") lose it, so the choice reads "S084 - Thuần" once.
	customers := make([]gin.H, 0, len(rows))
	seen := map[string]int{}
	for _, r := range rows {
		code := leadingCustomerCode(r.MA)
		if code == "" {
			continue
		}
		name := customerChoiceName(code, r.MA, r.HO_VA_TEN)
		if i, ok := seen[strings.ToUpper(code)]; ok {
			if customers[i]["name"] == "" && name != "" {
				customers[i]["name"] = name
			}
			continue
		}
		seen[strings.ToUpper(code)] = len(customers)
		customers = append(customers, gin.H{"code": code, "name": name})
	}
	return customers, nil
}

// customerChoiceName is the customer's name without the code in front of it,
// taken from the name or, when the name is empty, from "CODE - Name" in ma.
func customerChoiceName(code, ma, name string) string {
	strip := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		for {
			rest, ok := cutPrefixFold(s, code)
			if !ok {
				return s
			}
			rest = strings.TrimLeft(rest, " -–:")
			if rest == "" || rest == s {
				return rest
			}
			s = rest
		}
	}
	if n := strip(name); n != "" {
		return n
	}
	if strings.Contains(ma, " - ") {
		return strip(ma)
	}
	return ""
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if prefix == "" || len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	rest := s[len(prefix):]
	// "S0840" is another code, not "S084" followed by a name.
	if rest != "" && rest[0] != ' ' && rest[0] != '-' && rest[0] != ':' {
		return s, false
	}
	return rest, true
}

// cacheEmpty reports whether the tenant has no row in an ERP cache table,
// so the picker can say the sync job has not run instead of "no match".
func cacheEmpty(ctx context.Context, model any, tenantID string) bool {
	var n int64
	db.DB.WithContext(ctx).Model(model).Where("tenant_id = ?", tenantID).Limit(1).Count(&n)
	return n == 0
}
