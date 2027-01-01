package handlers

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
	"github.com/vietbui/chat-quality-agent/zaloquote"
)

type personalZaloQuoteSource struct {
	engine.ZaloReply
	Unavailable       bool                          `json:"unavailable,omitempty"`
	SentAt            time.Time                     `json:"sent_at,omitempty"`
	ImageAttachments  []personalZaloPhoto           `json:"image_attachments,omitempty" binding:"omitempty,max=4,dive"`
	SourceAttachments []models.WorkAttachmentSource `json:"source_attachments,omitempty" binding:"omitempty,max=8,dive"`
}

type personalZaloResolvedQuote struct {
	engine.ZaloReply
	SentAt    time.Time
	Photos    []zaloimage.PersonalPhoto
	Videos    []models.WorkAttachmentSource
	Documents []zaloquote.Document
}

// resolvePersonalZaloQuoteSources runs after work matching has removed any
// already-handled bubbles. Its result is only used for AI prompt context.
func resolvePersonalZaloQuoteSources(ctx context.Context, req *personalZaloChatbotRequest) {
	if !personalZaloHasQuotedWorkCandidate(*req) {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	lookup := personalZaloQuoteArchive(readCtx, *req)
	if stored := lookup; req.staffSender {
		// What staff quote may be a message with formatting: its words are in
		// there too.
		lookup = func(id string) (models.Message, bool) {
			row, ok := stored(id)
			if text, _ := zaloObjectText(row.Content); ok && row.ContentType == "rich" && text != "" {
				row.ContentType, row.Content = "text", text
			}
			return row, ok
		}
	}
	req.ResolvedQuoteSources = personalZaloQuoteSources(*req, lookup)
}

func personalZaloQuoteArchive(ctx context.Context, req personalZaloChatbotRequest) func(string) (models.Message, bool) {
	cache := make(map[string]models.Message)
	const maxLookups = 32
	return func(id string) (models.Message, bool) {
		if row, ok := cache[id]; ok {
			return row, row.ExternalMessageID != ""
		}
		if db.DB == nil || len(cache) == maxLookups || ctx.Err() != nil {
			return models.Message{}, false
		}
		var rows []models.Message
		recallID := "recall:" + req.ThreadID + ":" + id
		err := db.DB.WithContext(ctx).Model(&models.Message{}).
			Select("messages.conversation_id, messages.external_message_id, messages.content, messages.content_type, messages.sender_type, messages.sender_name, messages.sent_at, messages.raw_data, messages.attachments").
			Joins("JOIN conversations ON conversations.id = messages.conversation_id").
			Where("messages.tenant_id = ? AND conversations.tenant_id = ? AND conversations.channel_id = ?", req.TenantID, req.TenantID, req.ChannelID).
			Where("conversations.external_conversation_id = ?", composeImportConversationID(req.ThreadType, req.ThreadID)).
			Where("messages.external_message_id IN ? AND BINARY messages.external_message_id IN ?", []string{id, recallID}, []string{id, recallID}).
			Order("messages.sent_at DESC, messages.created_at DESC").Limit(4).Find(&rows).Error
		if err == nil {
			for _, row := range rows {
				if row.ExternalMessageID == recallID {
					row.ContentType = "recall"
					cache[id] = row
					return row, true
				}
			}
			if len(rows) > 0 {
				cache[id] = rows[0]
				return rows[0], true
			}
		}
		cache[id] = models.Message{}
		return models.Message{}, false
	}
}

func personalZaloQuoteSources(req personalZaloChatbotRequest, lookup func(string) (models.Message, bool)) []personalZaloResolvedQuote {
	var sources []personalZaloResolvedQuote
	seenEdges := make(map[[2]string]bool)
	appendChain := func(id string, at time.Time, direct *engine.ZaloReply, supplied []personalZaloQuoteSource) {
		for _, source := range resolvePersonalZaloQuoteChain(id, at, direct, supplied, lookup) {
			edge := [2]string{source.ReplyMessageID, source.MessageID}
			if !seenEdges[edge] {
				seenEdges[edge] = true
				sources = append(sources, source)
			}
		}
	}
	anchor, anchorChain := req.ZaloReply, req.ZaloReplyChain
	for _, member := range req.InternbotTurnMessages {
		if member.MessageID == req.MessageID {
			if anchor == nil {
				anchor = member.ZaloReply
			}
			if len(anchorChain) == 0 {
				anchorChain = member.ZaloReplyChain
			}
			break
		}
	}
	appendChain(req.MessageID, req.SentAt, anchor, anchorChain)
	for i := len(req.InternbotTurnMessages) - 1; i >= 0; i-- {
		member := req.InternbotTurnMessages[i]
		if member.MessageID != req.MessageID {
			appendChain(member.MessageID, member.SentAt, member.ZaloReply, member.ZaloReplyChain)
		}
	}
	return sources
}

func resolvePersonalZaloQuoteChain(childID string, through time.Time, direct *engine.ZaloReply, supplied []personalZaloQuoteSource,
	lookup func(string) (models.Message, bool)) []personalZaloResolvedQuote {
	if direct == nil || !personalZaloCollectedMessageID.MatchString(direct.MessageID) || direct.MessageID == childID {
		return nil
	}
	if len(supplied) == 0 || supplied[0].MessageID != direct.MessageID {
		// Older gateways only send the direct preview and cannot distinguish
		// a missing source from one they already know to be recalled or unsafe.
		preview := *direct
		preview.ReplyMessageID = childID
		return []personalZaloResolvedQuote{{ZaloReply: preview}}
	}
	var resolved []personalZaloResolvedQuote
	seen := map[string]bool{childID: true}
	parentID := direct.MessageID
	for depth := 0; depth < engine.ZaloReplyMaxDepth && personalZaloCollectedMessageID.MatchString(parentID) && !seen[parentID]; depth++ {
		seen[parentID] = true
		edge := engine.ZaloReply{MessageID: parentID, ReplyMessageID: childID}
		var wire personalZaloQuoteSource
		if len(supplied) > 0 && supplied[0].MessageID == parentID {
			wire, supplied = supplied[0], supplied[1:]
			if wire.Unavailable {
				resolved = append(resolved, personalZaloResolvedQuote{ZaloReply: edge})
				break
			}
			if wire.SentAt.IsZero() {
				// The gateway may trim timestamps and media to fit a collected
				// request. Retain the relation so a later recall marker is visible.
				wire = personalZaloQuoteSource{ZaloReply: engine.ZaloReply{MessageID: parentID}}
			} else if wire.SentAt.After(through) {
				wire, supplied = personalZaloQuoteSource{}, nil
			}
		} else {
			supplied = nil
		}
		row, found := lookup(parentID)
		if found && (row.SentAt.IsZero() || row.SentAt.After(through) || personalZaloQuoteDeleted(row)) {
			resolved = append(resolved, personalZaloResolvedQuote{ZaloReply: edge})
			break
		}
		source := personalZaloResolvedQuote{ZaloReply: edge}
		var next string
		if found {
			source.SentAt = row.SentAt
			source.SenderName = row.SenderName
			source.Text, source.Photos, source.Videos, source.Documents = personalZaloArchivedQuoteMedia(row)
			next = engine.ZaloReplyFromRaw(row.RawData)
		}
		if wire.MessageID != "" {
			if !found && !wire.SentAt.IsZero() {
				source.SentAt, source.Text, source.SenderName = wire.SentAt, wire.Text, wire.SenderName
			}
			addPersonalZaloWireQuoteMedia(&source, wire)
			if next == "" && len(supplied) > 0 && (found || !wire.SentAt.IsZero()) {
				next = supplied[0].MessageID
			}
		}
		if depth == 0 && !found && wire.SentAt.IsZero() {
			source.Text, source.SenderName = direct.Text, direct.SenderName
		}
		resolved = append(resolved, source)
		childID, parentID, through = parentID, next, source.SentAt
	}
	return resolved
}

func personalZaloQuoteDeleted(row models.Message) bool {
	var state struct {
		Deleted bool `json:"deleted"`
	}
	_ = json.Unmarshal([]byte(row.RawData), &state)
	return state.Deleted || row.ContentType == "recall"
}

func personalZaloArchivedQuoteMedia(row models.Message) (string, []zaloimage.PersonalPhoto, []models.WorkAttachmentSource, []zaloquote.Document) {
	var attachments []channels.Attachment
	_ = json.Unmarshal([]byte(row.Attachments), &attachments)
	var photos []zaloimage.PersonalPhoto
	var videos []models.WorkAttachmentSource
	var documents []zaloquote.Document
	var text string
	switch row.ContentType {
	case "", "text", "link":
		text = row.Content
	case "image":
		var media struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Caption     string `json:"caption"`
		}
		if json.Unmarshal([]byte(row.Content), &media) == nil {
			text = strings.TrimSpace(strings.Join([]string{media.Title, media.Description, media.Caption}, " "))
		}
	}
	for _, att := range attachments {
		switch att.Type {
		case "image":
			if att.LocalPath != "" || channels.AllowedPersonalZaloAttachmentURL(att.URL) {
				photos = append(photos, zaloimage.PersonalPhoto{URL: att.URL, LocalPath: att.LocalPath, ConversationID: row.ConversationID, Caption: text})
			}
		case "file":
			documents = append(documents, zaloquote.Document{URL: att.URL, LocalPath: att.LocalPath, ConversationID: row.ConversationID, Name: att.Name})
		case "video":
			if channels.AllowedZaloVideoURL(att.URL) {
				videos = append(videos, models.WorkAttachmentSource{MessageID: row.ExternalMessageID, Type: "video", URL: att.URL, Name: att.Name})
			}
		}
	}
	if row.ContentType == "image" && len(photos) == 0 {
		if url := zaloimage.PersonalPhotoPreviewURL(row.Content); url != "" {
			photos = append(photos, zaloimage.PersonalPhoto{URL: url, Caption: text})
		}
	}
	return text, photos, videos, documents
}

func addPersonalZaloWireQuoteMedia(source *personalZaloResolvedQuote, wire personalZaloQuoteSource) {
	for _, att := range wire.ImageAttachments {
		if channels.AllowedPersonalZaloAttachmentURL(att.URL) && !slices.ContainsFunc(source.Photos, func(p zaloimage.PersonalPhoto) bool { return p.URL == att.URL }) {
			source.Photos = append(source.Photos, zaloimage.PersonalPhoto{URL: att.URL, Caption: source.Text})
		}
	}
	for _, att := range wire.SourceAttachments {
		if att.Type == "file" && att.MessageID == source.MessageID && channels.AllowedPersonalZaloAttachmentURL(att.URL) &&
			!slices.ContainsFunc(source.Documents, func(d zaloquote.Document) bool { return d.URL == att.URL }) {
			source.Documents = append(source.Documents, zaloquote.Document{URL: att.URL, Name: att.Name})
		}
		if att.Type == "video" && att.MessageID == source.MessageID && channels.AllowedZaloVideoURL(att.URL) &&
			!slices.ContainsFunc(source.Videos, func(v models.WorkAttachmentSource) bool { return v.URL == att.URL }) {
			source.Videos = append(source.Videos, att)
		}
	}
}
