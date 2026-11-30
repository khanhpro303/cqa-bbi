package handlers

import (
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Insights khách lists the memory of every bot together. Each row says
// which channel and which kind of bot it comes from, and the page filters
// by channel.

// Bot kinds shown on Insights khách.
const (
	chatMemoryKindOA           = "zalo_oa"
	chatMemoryKindPersonalZalo = "personal_zalo"
	chatMemoryKindInternbot    = "internbot"
)

type chatMemoryChannel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// chatMemoryChannels returns the tenant's channels that keep chat memory:
// Zalo OA, and personal Zalo in chatbot or Internbot mode.
func chatMemoryChannels(tenantID string) ([]chatMemoryChannel, map[string]chatMemoryChannel) {
	var rows []models.Channel
	db.DB.Select("id", "name", "channel_type", "metadata").
		Where("tenant_id = ? AND channel_type IN ?", tenantID, []string{"zalo_oa", "personal_zalo_import"}).
		Order("channel_type DESC, name").Find(&rows)
	list := make([]chatMemoryChannel, 0, len(rows))
	byID := make(map[string]chatMemoryChannel, len(rows))
	for _, ch := range rows {
		item := chatMemoryChannel{ID: ch.ID, Name: ch.Name, Kind: chatMemoryKindOA}
		if ch.ChannelType == "personal_zalo_import" {
			item.Kind = chatMemoryKindPersonalZalo
			if mode, err := decodePersonalZaloInternbotConfig(ch.Metadata); err == nil && mode.Mode == personalZaloInternbotMode {
				item.Kind = chatMemoryKindInternbot
			}
		}
		list = append(list, item)
		byID[ch.ID] = item
	}
	return list, byID
}

type chatProfileView struct {
	models.ChatCustomerProfile
	ChannelName string `json:"channel_name"`
	ChannelKind string `json:"channel_kind"`
}

type chatSessionView struct {
	models.ChatSession
	ChannelName string `json:"channel_name"`
	ChannelKind string `json:"channel_kind"`
}

func chatProfileViews(rows []models.ChatCustomerProfile, channels map[string]chatMemoryChannel) []chatProfileView {
	out := make([]chatProfileView, len(rows))
	for i, r := range rows {
		ch := channels[r.ChannelID]
		out[i] = chatProfileView{ChatCustomerProfile: r, ChannelName: ch.Name, ChannelKind: ch.Kind}
	}
	return out
}

// chatSessionViews labels sessions; a session's own source wins over the
// channel's current mode (a channel switched from Internbot to chatbot keeps
// its Internbot sessions labelled as such).
func chatSessionViews(rows []models.ChatSession, channels map[string]chatMemoryChannel) []chatSessionView {
	out := make([]chatSessionView, len(rows))
	for i, r := range rows {
		ch := channels[r.ChannelID]
		kind := ch.Kind
		switch r.Source {
		case models.ChatSessionSourceInternbot:
			kind = chatMemoryKindInternbot
		case models.ChatSessionSourcePersonalZalo:
			kind = chatMemoryKindPersonalZalo
		}
		out[i] = chatSessionView{ChatSession: r, ChannelName: ch.Name, ChannelKind: kind}
	}
	return out
}
