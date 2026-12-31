package handlers

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/customercode"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/recommend/offerdata"
)

// Finding the customer a taught memory is about. When the AI is not sure of
// the code it passes the names it heard (remember's customer_hints). The
// server looks them up, at no AI cost, in the CRM groups the staff member
// looks after and, when the turn may read every customer, in the ERP
// customer cache and every CRM group. The AI then picks the code from these
// candidates and the chat, and asks the person only when it still cannot
// tell. Whatever agent answers, the memory capability brings this lookup:
// it does not depend on the agent having a customer tool.

// memoryCustomer is one candidate customer for a memory.
type memoryCustomer struct {
	Code  string `json:"code"`
	Name  string `json:"name,omitempty"`
	Group string `json:"crm_group,omitempty"`
	// Yours: the customer is in a CRM group the staff member looks after.
	Yours bool `json:"looked_after_by_you,omitempty"`
	// Match: how a hint found it (code, phone, crm_group, name).
	Match string `json:"matched_by"`
	Hint  string `json:"hint"`
	extra int    // name words beyond the hint: fewer is closer
}

// memoryCustomerRow and memoryGroupRow are what the lookup reads.
type memoryCustomerRow struct {
	Code  string `gorm:"column:ma"`
	Name  string `gorm:"column:ho_va_ten"`
	Phone string `gorm:"column:dien_thoai"`
}

type memoryGroupRow struct {
	ID, Name, CustomerCode string
	Codes                  []string `gorm:"-"`
	Yours                  bool     `gorm:"-"`
}

const (
	memoryCustomerHints      = 5
	memoryCustomerHintRunes  = 80
	memoryCustomerCandidates = 8
	memoryPhoneDigits        = 9
)

var memoryMatchRank = map[string]int{"code": 0, "phone": 1, "crm_group": 2, "name": 3}

// memoryHint is one name, code or phone the AI heard.
type memoryHint struct {
	raw    string
	code   string   // the hint as a compact code
	phone  string   // its last digits when it is a phone number
	tokens []string // its name words, without "shop", "cửa hàng"...
}

func parseMemoryHints(hints []string) []memoryHint {
	var out []memoryHint
	seen := map[string]bool{}
	for _, h := range hints {
		h = strings.TrimSpace(h)
		if utf8.RuneCountInString(h) > memoryCustomerHintRunes {
			h = string([]rune(h)[:memoryCustomerHintRunes])
		}
		folded := customercode.Fold(h)
		if folded == "" || seen[folded] {
			continue
		}
		seen[folded] = true
		q := memoryHint{raw: h, code: compactMemoryCode(h), tokens: groupTokens(stripBusinessPrefix(folded))}
		if digits := onlyDigits(h); len(digits) >= memoryPhoneDigits {
			q.phone = digits[len(digits)-memoryPhoneDigits:]
		}
		out = append(out, q)
		if len(out) == memoryCustomerHints {
			break
		}
	}
	return out
}

// compactMemoryCode is a code as hints and customers are compared: like the
// memory it ends up in, without the customer's name ("S084 - Chợ Bảo Hộ").
func compactMemoryCode(code string) string {
	return customercode.Compact(offerdata.NormalizeCustomerCode(code))
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// nameWords are the words a name is matched on.
func nameWords(name string) map[string]bool {
	out := map[string]bool{}
	for _, t := range groupTokens(stripBusinessPrefix(customercode.Fold(name))) {
		out[t] = true
	}
	return out
}

// coversHint: every word of the hint is a word of the name.
func coversHint(words map[string]bool, tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, t := range tokens {
		if !words[t] {
			return false
		}
	}
	return true
}

// matchMemoryCustomers finds the candidates of hints among customers and
// CRM groups: the staff member's customers first, then exact codes and
// phones, then group names, then customer names (closest first).
func matchMemoryCustomers(hints []memoryHint, customers []memoryCustomerRow, groups []memoryGroupRow) []memoryCustomer {
	found := map[string]*memoryCustomer{}
	names := map[string]string{}
	for _, c := range customers {
		if code := offerdata.NormalizeCustomerCode(c.Code); names[code] == "" {
			names[code] = strings.TrimSpace(c.Name)
		}
	}
	add := func(code string, m memoryCustomer) {
		code = offerdata.NormalizeCustomerCode(code)
		if code == "" {
			return
		}
		m.Code = code
		if m.Name == "" {
			m.Name = names[code]
		}
		old, ok := found[code]
		if !ok {
			found[code] = &m
			return
		}
		// One customer found several ways: keep the best match, and what
		// each way knows.
		if memoryMatchRank[m.Match] < memoryMatchRank[old.Match] ||
			(m.Match == old.Match && m.extra < old.extra) {
			m.Yours, m.Group = m.Yours || old.Yours, firstNonEmpty(m.Group, old.Group)
			found[code] = &m
			return
		}
		old.Yours = old.Yours || m.Yours
		if old.Group == "" {
			old.Group = m.Group
		}
	}
	for _, h := range hints {
		for _, c := range customers {
			switch {
			case h.code != "" && compactMemoryCode(c.Code) == h.code:
				add(c.Code, memoryCustomer{Name: c.Name, Match: "code", Hint: h.raw})
			case h.phone != "" && strings.HasSuffix(onlyDigits(c.Phone), h.phone):
				add(c.Code, memoryCustomer{Name: c.Name, Match: "phone", Hint: h.raw})
			default:
				if words := nameWords(c.Name); coversHint(words, h.tokens) {
					add(c.Code, memoryCustomer{Name: c.Name, Match: "name", Hint: h.raw, extra: len(words) - len(h.tokens)})
				}
			}
		}
		for _, g := range groups {
			byCode := h.code != "" && slices.ContainsFunc(g.Codes, func(code string) bool { return compactMemoryCode(code) == h.code })
			if !byCode && !coversHint(nameWords(g.Name), h.tokens) {
				continue
			}
			match := "crm_group"
			if byCode {
				match = "code"
			}
			for _, code := range g.Codes {
				add(code, memoryCustomer{Group: g.Name, Yours: g.Yours, Match: match, Hint: h.raw})
			}
		}
	}
	out := make([]memoryCustomer, 0, len(found))
	for _, m := range found {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Yours != b.Yours {
			return a.Yours
		}
		if memoryMatchRank[a.Match] != memoryMatchRank[b.Match] {
			return memoryMatchRank[a.Match] < memoryMatchRank[b.Match]
		}
		if a.extra != b.extra {
			return a.extra < b.extra
		}
		return a.Code < b.Code
	})
	if len(out) > memoryCustomerCandidates {
		out = out[:memoryCustomerCandidates]
	}
	return out
}

// memoryReadsAllCustomers: the turn may read every customer (the same rule
// as the ERP customer read for staff).
func memoryReadsAllCustomers(p *engine.GroupPermissionContext) bool {
	if p == nil {
		return false
	}
	allowed, scope, _ := p.IsResourceAllowed("customers")
	return allowed && scope == "all"
}

// findMemoryCustomers loads what the turn may search and matches hints.
func findMemoryCustomers(ctx context.Context, p *engine.GroupPermissionContext, viewer agentmemory.Viewer, hints []string) ([]memoryCustomer, error) {
	parsed := parseMemoryHints(hints)
	if len(parsed) == 0 || db.DB == nil {
		return nil, nil
	}
	database := db.DB.WithContext(ctx)
	staffIDs := viewer.StaffIDs
	if len(staffIDs) == 0 && viewer.UserID != "" {
		// An app user (console): every Zalo staff record of their account.
		if err := database.Model(&models.ZaloWhitelist{}).Where("tenant_id = ? AND user_id = ?", viewer.TenantID, viewer.UserID).
			Pluck("id", &staffIDs).Error; err != nil {
			return nil, err
		}
	}
	var yours []string
	if len(staffIDs) > 0 {
		if err := database.Model(&models.CRMGroupEmployee{}).Where("zalo_whitelist_id IN ?", staffIDs).
			Distinct().Pluck("group_id", &yours).Error; err != nil {
			return nil, err
		}
	}
	wide := memoryReadsAllCustomers(p)
	if p != nil && p.AppChatTurnID != "" {
		// Signed in on the app: what they may read there, not the staff bot.
		wide = viewer.Customers.All
	}
	var groups []memoryGroupRow
	if wide || len(yours) > 0 {
		q := database.Model(&models.CRMGroup{}).Select("id", "name", "customer_code").Where("tenant_id = ?", viewer.TenantID)
		if !wide {
			q = q.Where("id IN ?", yours)
		}
		if err := q.Find(&groups).Error; err != nil {
			return nil, err
		}
	}
	if err := attachMemoryGroupCodes(ctx, viewer.TenantID, groups, yours); err != nil {
		return nil, err
	}
	var customers []memoryCustomerRow
	q := database.Model(&models.CachedCustomer{}).Select("ma", "ho_va_ten", "dien_thoai").Where("tenant_id = ? AND ma <> ''", viewer.TenantID)
	if !wide {
		// Only the names of the staff member's own customers.
		var codes []string
		for _, g := range groups {
			codes = append(codes, g.Codes...)
		}
		q = q.Where("ma IN ?", append(codes, ""))
	}
	if err := q.Find(&customers).Error; err != nil {
		return nil, err
	}
	return matchMemoryCustomers(parsed, customers, groups), nil
}

// attachMemoryGroupCodes fills each group's customer codes (its own code
// when it has no list, as db.ReadGroupCustomerCodes) and whether the staff
// member looks after it.
func attachMemoryGroupCodes(ctx context.Context, tenantID string, groups []memoryGroupRow, yours []string) error {
	if len(groups) == 0 {
		return nil
	}
	ids := make([]string, 0, len(groups))
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	var codes []models.CRMGroupCustomerCode
	if err := db.DB.WithContext(ctx).Select("group_id", "customer_code").
		Where("tenant_id = ? AND group_id IN ?", tenantID, ids).Find(&codes).Error; err != nil {
		return err
	}
	byGroup := map[string][]string{}
	for _, c := range codes {
		byGroup[c.GroupID] = append(byGroup[c.GroupID], c.CustomerCode)
	}
	for i := range groups {
		groups[i].Codes = byGroup[groups[i].ID]
		if code := strings.TrimSpace(groups[i].CustomerCode); len(groups[i].Codes) == 0 && code != "" {
			groups[i].Codes = []string{code}
		}
		groups[i].Yours = slices.Contains(yours, groups[i].ID)
	}
	return nil
}
