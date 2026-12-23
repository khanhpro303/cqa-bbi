package agentsession

import (
	"context"
	"strings"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

// Enricher names what providers only know by id: agents, chats, CRM groups,
// the people who asked and the work runs touched. One query per kind for a
// whole page; a failed lookup leaves the ids.
func Enricher(db *gorm.DB) func(ctx context.Context, tenantID string, sessions []*Session) {
	return func(ctx context.Context, tenantID string, sessions []*Session) {
		if db == nil || tenantID == "" || len(sessions) == 0 {
			return
		}
		db := db.WithContext(ctx)
		nameAgents(db, tenantID, sessions)
		nameChannels(db, tenantID, sessions)
		nameGroups(db, tenantID, sessions)
		namePeople(db, tenantID, sessions)
		attachAvatars(db, tenantID, sessions)
		attachWorks(db, tenantID, sessions)
	}
}

func nameAgents(db *gorm.DB, tenantID string, sessions []*Session) {
	ids, keys := set{}, set{}
	for _, s := range sessions {
		ids.add(s.Agent.ID)
		keys.add(s.Agent.Key)
	}
	if ids.empty() && keys.empty() {
		return
	}
	var rows []models.AIAgent
	q := db.Select("id", "key", "name", "provider", "model", "runtime").Where("tenant_id = ?", tenantID)
	switch {
	case ids.empty():
		q = q.Where("`key` IN ?", keys.list())
	case keys.empty():
		q = q.Where("id IN ?", ids.list())
	default:
		q = q.Where("id IN ? OR `key` IN ?", ids.list(), keys.list())
	}
	if q.Find(&rows).Error != nil {
		return
	}
	byID, byKey := map[string]models.AIAgent{}, map[string]models.AIAgent{}
	for _, row := range rows {
		byID[row.ID], byKey[row.Key] = row, row
	}
	for _, s := range sessions {
		row, ok := byID[s.Agent.ID]
		if !ok && s.Agent.ID == "" {
			// A run that names its agent never takes a later one with the same key.
			row, ok = byKey[s.Agent.Key]
		}
		if !ok {
			continue
		}
		s.Agent.ID, s.Agent.Key, s.Agent.Name = row.ID, row.Key, row.Name
		if s.Agent.Model == "" && row.Runtime == RuntimeNative {
			s.Agent.Model = modelLabel(row.Provider, row.Model)
		}
	}
}

func nameChannels(db *gorm.DB, tenantID string, sessions []*Session) {
	ids := set{}
	for _, s := range sessions {
		if s.Channel != nil {
			ids.add(s.Channel.ID)
		}
	}
	if ids.empty() {
		return
	}
	var rows []models.Channel
	if db.Select("id", "name", "channel_type").Where("tenant_id = ? AND id IN ?", tenantID, ids.list()).Find(&rows).Error != nil {
		return
	}
	byID := map[string]models.Channel{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, s := range sessions {
		if s.Channel == nil {
			continue
		}
		if row, ok := byID[s.Channel.ID]; ok {
			s.Channel.Name, s.Channel.Type = row.Name, row.ChannelType
		}
	}
}

// nameGroups names the CRM group a request came from: by its id, or by the
// Zalo group of the chat.
func nameGroups(db *gorm.DB, tenantID string, sessions []*Session) {
	ids, zalo := set{}, set{}
	for _, s := range sessions {
		if s.Group != nil && s.Group.Name == "" {
			ids.add(s.Group.ID)
		}
		if s.Group == nil || s.Group.Name == "" {
			zalo.add(s.ZaloGroupID)
		}
	}
	if ids.empty() && zalo.empty() {
		return
	}
	var rows []models.CRMGroup
	q := db.Select("id", "name", "zalo_group_id", "channel_id").Where("tenant_id = ?", tenantID)
	switch {
	case zalo.empty():
		q = q.Where("id IN ?", ids.list())
	case ids.empty():
		q = q.Where("zalo_group_id IN ?", zalo.list())
	default:
		q = q.Where("id IN ? OR zalo_group_id IN ?", ids.list(), zalo.list())
	}
	if q.Find(&rows).Error != nil {
		return
	}
	byID, byZalo := map[string]models.CRMGroup{}, map[string]models.CRMGroup{}
	for _, row := range rows {
		byID[row.ID] = row
		if row.ZaloGroupID != "" {
			byZalo[row.ChannelID+"\x00"+row.ZaloGroupID] = row
			if _, taken := byZalo["\x00"+row.ZaloGroupID]; !taken {
				byZalo["\x00"+row.ZaloGroupID] = row
			}
		}
	}
	for _, s := range sessions {
		if s.Group != nil && s.Group.Name != "" {
			continue
		}
		var row models.CRMGroup
		var ok bool
		if s.Group != nil {
			row, ok = byID[s.Group.ID]
		}
		if !ok && s.ZaloGroupID != "" {
			channel := ""
			if s.Channel != nil {
				channel = s.Channel.ID
			}
			if row, ok = byZalo[channel+"\x00"+s.ZaloGroupID]; !ok {
				row, ok = byZalo["\x00"+s.ZaloGroupID]
			}
		}
		if ok {
			s.Group = &Ref{ID: row.ID, Name: row.Name, Type: "crm_group"}
		} else if s.Group == nil && s.ZaloGroupID != "" {
			s.Group = &Ref{ID: s.ZaloGroupID, Type: "zalo_group"}
		}
	}
}

// namePeople names who asked: chat senders by their Zalo profile or staff
// whitelist entry, web users by their account.
func namePeople(db *gorm.DB, tenantID string, sessions []*Session) {
	zalo, users := set{}, set{}
	for _, s := range sessions {
		if s.Requester == nil || s.Requester.Name != "" {
			continue
		}
		if s.Requester.Kind == "user" {
			users.add(s.Requester.ID)
		} else {
			zalo.add(s.Requester.ID)
		}
	}
	names := map[string]string{}
	if !zalo.empty() {
		var staff []models.ZaloWhitelist
		if db.Select("zalo_user_id", "name").Where("tenant_id = ? AND zalo_user_id IN ?", tenantID, zalo.list()).Find(&staff).Error == nil {
			for _, row := range staff {
				if row.Name != "" {
					names["s:"+row.ZaloUserID] = row.Name
				}
			}
		}
		var customers []models.ZaloCustomer
		if db.Select("zalo_user_id", "name").Where("tenant_id = ? AND zalo_user_id IN ?", tenantID, zalo.list()).Find(&customers).Error == nil {
			for _, row := range customers {
				if row.Name != "" {
					names["c:"+row.ZaloUserID] = row.Name
				}
			}
		}
	}
	if !users.empty() {
		var rows []models.User
		if db.Select("id", "name", "email").Where("id IN ?", users.list()).Find(&rows).Error == nil {
			for _, row := range rows {
				name := strings.TrimSpace(row.Name)
				if name == "" {
					name = row.Email
				}
				names["u:"+row.ID] = name
			}
		}
	}
	for _, s := range sessions {
		if s.Requester == nil || s.Requester.Name != "" {
			continue
		}
		// Staff are named as the whitelist knows them, customers by their
		// Zalo profile; either name beats none.
		order := []string{"c:", "s:"}
		switch s.Requester.Kind {
		case "user":
			order = []string{"u:"}
		case "staff":
			order = []string{"s:", "c:"}
		}
		for _, prefix := range order {
			if name := names[prefix+s.Requester.ID]; name != "" {
				s.Requester.Name = name
				break
			}
		}
	}
}

func attachAvatars(tx *gorm.DB, tenantID string, sessions []*Session) {
	users := set{}
	for _, s := range sessions {
		if s.Requester != nil && s.Requester.Kind == "user" {
			users.add(s.Requester.ID)
		}
	}
	avatars, err := db.UserAvatars(tx, tenantID, users.list()...)
	if err != nil {
		return
	}
	for _, s := range sessions {
		if s.Requester != nil && s.Requester.Kind == "user" {
			s.Requester.Avatar = avatars[s.Requester.ID]
		}
	}
}

func attachWorks(db *gorm.DB, tenantID string, sessions []*Session) {
	ids := set{}
	for _, s := range sessions {
		for _, id := range s.CaseIDs {
			ids.add(id)
		}
	}
	if ids.empty() {
		return
	}
	var rows []models.CustomerCase
	if db.Select("id", "case_kind", "title", "status", "receipt_code", "work_ref").
		Where("tenant_id = ? AND id IN ?", tenantID, ids.list()).Find(&rows).Error != nil {
		return
	}
	byID := map[string]models.CustomerCase{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, s := range sessions {
		seen := set{}
		for _, id := range s.CaseIDs {
			row, ok := byID[id]
			if !ok || seen.has(id) {
				continue
			}
			seen.add(id)
			code := row.WorkRef
			if row.ReceiptCode != nil && *row.ReceiptCode != "" {
				code = *row.ReceiptCode
			}
			s.Works = append(s.Works, Work{ID: row.ID, Kind: row.CaseKind, Title: row.Title, Status: row.Status, Code: code})
		}
	}
}

type set map[string]struct{}

func (s set) add(v string) {
	if v = strings.TrimSpace(v); v != "" {
		s[v] = struct{}{}
	}
}
func (s set) has(v string) bool { _, ok := s[v]; return ok }
func (s set) empty() bool       { return len(s) == 0 }
func (s set) list() []string {
	out := make([]string, 0, len(s))
	for v := range s {
		out = append(out, v)
	}
	return out
}
