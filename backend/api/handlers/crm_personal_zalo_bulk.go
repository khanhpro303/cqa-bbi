package handlers

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

// CRM › Nhóm Zalo › Gắn mã KH hàng loạt: link many existing personal Zalo
// groups to customer codes at once. The screen lists unlinked groups with a
// suggested mã KH (by rule, or by AI on request); staff check and approve.

const (
	personalZaloBulkListLimit = 300
	personalZaloBulkAIMax     = 40
	personalZaloBulkLinkMax   = 100
)

// personalZaloLinkCandidate is one unlinked group on the bulk screen. Key
// says how it is linked: "c:<conversation id>" for a synced group chat,
// "r:<channel id>:<zalo group id>" for a group of an account's roster.
type personalZaloLinkCandidate struct {
	Key         string               `json:"key"`
	Name        string               `json:"name"`
	ChannelID   string               `json:"channel_id"`
	ChannelName string               `json:"channel_name"`
	ZaloGroupID string               `json:"zalo_group_id"`
	Suggestion  *groupCodeSuggestion `json:"suggestion,omitempty"`
}

func personalZaloLinkCandidates(database *gorm.DB, tenantID string) ([]personalZaloLinkCandidate, error) {
	conversations, err := unlinkedPersonalZaloConversations(database, tenantID, "", personalZaloBulkListLimit)
	if err != nil {
		return nil, err
	}
	roster, err := unlinkedPersonalZaloRosterGroups(database, tenantID, "", personalZaloBulkListLimit)
	if err != nil {
		return nil, err
	}
	out := make([]personalZaloLinkCandidate, 0, len(conversations)+len(roster))
	seen := map[string]bool{}
	// A synced chat links at any time; a roster group only while the
	// account's roster is fresh, so the chat wins.
	for _, c := range conversations {
		if !seen[c.ZaloGroupID] {
			seen[c.ZaloGroupID] = true
			out = append(out, personalZaloLinkCandidate{Key: "c:" + c.ID, Name: c.Name, ChannelID: c.ChannelID, ChannelName: c.ChannelName, ZaloGroupID: c.ZaloGroupID})
		}
	}
	for _, g := range roster {
		if !seen[g.ZaloGroupID] {
			seen[g.ZaloGroupID] = true
			out = append(out, personalZaloLinkCandidate{Key: "r:" + g.ChannelID + ":" + g.ZaloGroupID, Name: g.Name, ChannelID: g.ChannelID, ChannelName: g.ChannelName, ZaloGroupID: g.ZaloGroupID})
		}
	}
	return out, nil
}

func loadGroupCodeIndex(database *gorm.DB, tenantID string) (*groupCodeIndex, error) {
	var customers []groupCodeCustomer
	if err := database.Model(&models.CachedCustomer{}).Select("ma, ho_va_ten, dia_chi, region").
		Where("tenant_id = ? AND ma <> ''", tenantID).Order("ma").Find(&customers).Error; err != nil {
		return nil, err
	}
	return newGroupCodeIndex(customers), nil
}

// ListPersonalZaloLinkSuggestions lists the unlinked personal Zalo groups
// with the mã KH their names point to (rule match, free).
func ListPersonalZaloLinkSuggestions(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	database := db.DB.WithContext(c.Request.Context())
	items, err := personalZaloLinkCandidates(database, tenantID)
	if err != nil {
		log.Printf("[crm] bulk link: list groups: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_list_personal_zalo_groups"})
		return
	}
	idx, err := loadGroupCodeIndex(database, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_load_customers"})
		return
	}
	for i := range items {
		items[i].Suggestion = idx.ruleMatch(items[i].Name)
	}
	_, aiErr := engine.ResolveTaskClient(tenantID, engine.PromptCRMGroupCustomerMatch)
	c.JSON(http.StatusOK, gin.H{
		"items":          items,
		"customer_count": len(idx.customers),
		"ai_available":   aiErr == nil,
		"limited":        len(items) >= personalZaloBulkListLimit,
	})
}

// SuggestPersonalZaloLinkCodesAI asks the AI task for the mã KH of groups
// whose names matched nothing by rule.
func SuggestPersonalZaloLinkCodesAI(c *gin.Context) {
	var req struct {
		Groups []struct {
			Key  string `json:"key"`
			Name string `json:"name"`
		} `json:"groups"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Groups) == 0 || len(req.Groups) > personalZaloBulkAIMax {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	groups := make([]groupCodeAIRequest, 0, len(req.Groups))
	for _, g := range req.Groups {
		name := strings.TrimSpace(g.Name)
		if g.Key == "" || len(g.Key) > 200 || name == "" || utf8.RuneCountInString(name) > 255 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
			return
		}
		groups = append(groups, groupCodeAIRequest{Key: g.Key, Name: name})
	}
	tenantID := middleware.GetTenantID(c)
	idx, err := loadGroupCodeIndex(db.DB.WithContext(c.Request.Context()), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_load_customers"})
		return
	}
	if len(idx.customers) == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "no_cached_customers", "details": "Chưa có danh sách khách hàng ERP. Hãy chạy đồng bộ khách hàng trước."})
		return
	}
	suggestions, failed, err := idx.aiSuggest(c.Request.Context(), tenantID, groups)
	body := gin.H{"suggestions": suggestions, "failed_calls": failed}
	if failed > 0 && err != nil {
		log.Printf("[crm] bulk link AI: %d calls failed: %v", failed, err)
		body["details"] = "Một số nhóm chưa có gợi ý vì AI đang lỗi. Thử lại sau, hoặc kiểm tra model ở Agents AI › Model tác vụ."
	}
	c.JSON(http.StatusOK, body)
}

type personalZaloBulkLinkResult struct {
	Key     string `json:"key"`
	OK      bool   `json:"ok"`
	GroupID string `json:"group_id,omitempty"`
	Error   string `json:"error,omitempty"`
	Details string `json:"details,omitempty"`
}

// BulkLinkPersonalZaloGroups links the approved groups, each to its own
// codes. One group failing does not stop the others.
func BulkLinkPersonalZaloGroups(c *gin.Context) {
	var req struct {
		Items []struct {
			Key   string   `json:"key"`
			Name  string   `json:"name"`
			Codes []string `json:"codes"`
		} `json:"items"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Items) == 0 || len(req.Items) > personalZaloBulkLinkMax {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	tenantID := middleware.GetTenantID(c)
	known, err := cachedCustomerCodes(c, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed_to_load_customers"})
		return
	}
	results := make([]personalZaloBulkLinkResult, 0, len(req.Items))
	linked := 0
	for _, item := range req.Items {
		res := personalZaloBulkLinkResult{Key: item.Key}
		codes := mergeRequestCustomerCodes("", item.Codes)
		conversationID, channelID, zaloGroupID, ok := parsePersonalZaloLinkKey(item.Key)
		switch {
		case !ok:
			res.Error = "invalid_request"
		case len(codes) == 0:
			res.Error, res.Details = "invalid_request", "Chưa chọn mã KH."
		case !allKnownCodes(known, codes):
			res.Error, res.Details = "unknown_customer_code", "Có mã KH không nằm trong danh sách khách hàng ERP."
		default:
			codes = canonicalCodes(known, codes)
			group, err := createPersonalZaloCRMGroup(c, tenantID, conversationID, channelID, zaloGroupID, item.Name, "", codes, false)
			var linkErr *personalZaloLinkError
			switch {
			case err == nil:
				res.OK, res.GroupID = true, group.ID
				linked++
			case errors.As(err, &linkErr):
				res.Error, res.Details = linkErr.code, linkErr.details
			default:
				log.Printf("[crm] bulk link %s: %v", item.Key, err)
				res.Error = "failed_to_link_personal_zalo_group"
			}
		}
		results = append(results, res)
	}
	c.JSON(http.StatusOK, gin.H{"results": results, "linked": linked})
}

// parsePersonalZaloLinkKey reads a personalZaloLinkCandidate key.
func parsePersonalZaloLinkKey(key string) (conversationID, channelID, zaloGroupID string, ok bool) {
	switch {
	case strings.HasPrefix(key, "c:"):
		conversationID = strings.TrimPrefix(key, "c:")
		return conversationID, "", "", conversationID != "" && len(conversationID) <= 36
	case strings.HasPrefix(key, "r:"):
		parts := strings.SplitN(strings.TrimPrefix(key, "r:"), ":", 2)
		if len(parts) != 2 || parts[0] == "" || len(parts[0]) > 36 || !personalZaloUIDPattern.MatchString(parts[1]) {
			return "", "", "", false
		}
		return "", parts[0], parts[1], true
	}
	return "", "", "", false
}

// cachedCustomerCodes maps each cached customer code, lowercased, to its
// spelling. Empty when the cache has not been filled: codes are then not
// checked, as in the one-group dialog.
func cachedCustomerCodes(c *gin.Context, tenantID string) (map[string]string, error) {
	var codes []string
	if err := db.DB.WithContext(c.Request.Context()).Model(&models.CachedCustomer{}).
		Where("tenant_id = ? AND ma <> ''", tenantID).Pluck("ma", &codes).Error; err != nil {
		return nil, err
	}
	out := make(map[string]string, len(codes))
	for _, code := range codes {
		out[strings.ToLower(strings.TrimSpace(code))] = strings.TrimSpace(code)
	}
	return out, nil
}

func allKnownCodes(known map[string]string, codes []string) bool {
	if len(known) == 0 {
		return true
	}
	for _, code := range codes {
		if _, ok := known[strings.ToLower(code)]; !ok {
			return false
		}
	}
	return true
}

func canonicalCodes(known map[string]string, codes []string) []string {
	out := make([]string, len(codes))
	for i, code := range codes {
		out[i] = code
		if v, ok := known[strings.ToLower(code)]; ok {
			out[i] = v
		}
	}
	return out
}
