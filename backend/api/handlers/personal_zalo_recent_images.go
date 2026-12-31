package handlers

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

// The gateway sends earlier images in the chat as "[ảnh]". A later turn often
// needs what such an image said: staff post a phiếu xuất kho (order code,
// total) and, minutes later, the customer asks for the bank account and the
// amount without naming the order. What the bot reads from an image is
// remembered for the recent-chat window, and an Internbot turn also reads a
// few recent images nobody has read yet (staff photos included) from the
// message archive. The recent chat then shows "[ảnh: …]" and the agent can
// work with the order code, amounts and products in it.

const (
	// personalZaloRecentImageReads bounds the photos read per turn that no
	// earlier turn has read. Each is read once in the window, then cached.
	personalZaloRecentImageReads  = 2
	personalZaloRecentImageBudget = 8 * time.Second
	personalZaloImageReadChars    = 600
	personalZaloImageLabel        = "[ảnh]"
)

func personalZaloImageReadKey(req personalZaloChatbotRequest, messageID string) string {
	return "personal_zalo_image_read:" + personalZaloIdentityDigest(strings.Join(
		[]string{req.TenantID, req.ChannelID, req.ThreadType, req.ThreadID, messageID}, "\x00"))
}

// rememberPersonalZaloImageReads keeps what the bot read from images in this
// chat for as long as those messages can appear in the recent chat.
func rememberPersonalZaloImageReads(ctx context.Context, req personalZaloChatbotRequest, reads map[string]string) {
	if db.RedisClient == nil || len(reads) == 0 {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	pipe := db.RedisClient.Pipeline()
	for messageID, description := range reads {
		description = clipPersonalZaloInternbotText(strings.Join(strings.Fields(description), " "), personalZaloImageReadChars)
		if !personalZaloCollectedMessageID.MatchString(messageID) || description == "" {
			continue
		}
		pipe.Set(writeCtx, personalZaloImageReadKey(req, messageID), description, internbotRecentWindow+time.Hour)
	}
	_, _ = pipe.Exec(writeCtx)
}

// personalZaloRecentImageMessages lists the recent messages the recent chat
// shows as photos, newest first, leaving out this turn and what it quotes:
// those are read with the turn itself.
func personalZaloRecentImageMessages(req personalZaloChatbotRequest) []personalZaloRecentMessage {
	skip := map[string]bool{req.MessageID: true}
	for _, message := range req.InternbotTurnMessages {
		skip[message.MessageID] = true
	}
	for _, source := range req.ResolvedQuoteSources {
		skip[source.MessageID] = true
	}
	since := req.SentAt.Add(-internbotRecentWindow)
	messages := req.RecentMessages
	if len(messages) > internbotRecentTurns {
		messages = messages[len(messages)-internbotRecentTurns:]
	}
	var out []personalZaloRecentMessage
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if skip[m.MessageID] || !personalZaloCollectedMessageID.MatchString(m.MessageID) ||
			m.SentAt.Before(since) || m.SentAt.After(req.SentAt.Add(time.Minute)) {
			continue
		}
		if strings.TrimSpace(m.Text) == personalZaloImageLabel || len(m.ImageAttachments) > 0 || len(m.CatalogImageAttachments) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// cachedPersonalZaloImageReads returns what earlier turns read from these
// messages' photos.
func cachedPersonalZaloImageReads(ctx context.Context, req personalZaloChatbotRequest, messages []personalZaloRecentMessage) map[string]string {
	reads := map[string]string{}
	if db.RedisClient == nil || len(messages) == 0 {
		return reads
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	keys := make([]string, len(messages))
	for i, m := range messages {
		keys[i] = personalZaloImageReadKey(req, m.MessageID)
	}
	values, err := db.RedisClient.MGet(readCtx, keys...).Result()
	if err != nil {
		return reads
	}
	lookup := personalZaloQuoteArchive(ctx, req)
	for i, value := range values {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			id := messages[i].MessageID
			if row, found := lookup(id); found && personalZaloQuoteDeleted(row) {
				continue
			}
			reads[id] = text
		}
	}
	return reads
}

// readPersonalZaloRecentImages returns what the recent chat's photos say:
// cached reads, plus up to personalZaloRecentImageReads newest photos no turn
// has read yet, read now from the message archive and remembered.
func readPersonalZaloRecentImages(ctx context.Context, cfg *config.Config, req personalZaloChatbotRequest) map[string]string {
	messages := personalZaloRecentImageMessages(req)
	reads := cachedPersonalZaloImageReads(ctx, req, messages)
	readCtx, cancel := context.WithTimeout(ctx, personalZaloRecentImageBudget)
	defer cancel()
	lookup := personalZaloQuoteArchive(readCtx, req)
	var photos []zaloimage.PersonalPhoto
	var owners, senders, others []string
	for _, m := range messages {
		if len(owners) == personalZaloRecentImageReads {
			break
		}
		if _, read := reads[m.MessageID]; read {
			continue
		}
		var photo zaloimage.PersonalPhoto
		if row, found := lookup(m.MessageID); found {
			if personalZaloQuoteDeleted(row) {
				continue
			}
			if _, archived, _, _ := personalZaloArchivedQuoteMedia(row); len(archived) > 0 {
				photo = archived[0]
			}
		}
		if photo.URL == "" && photo.LocalPath == "" {
			for _, attachment := range append(append([]personalZaloPhoto(nil), m.ImageAttachments...), m.CatalogImageAttachments...) {
				if url := strings.TrimSpace(attachment.URL); channels.AllowedPersonalZaloAttachmentURL(url) {
					photo = zaloimage.PersonalPhoto{URL: url}
					break
				}
			}
		}
		if photo.URL == "" && photo.LocalPath == "" {
			continue
		}
		if caption := strings.TrimSpace(m.Text); caption != personalZaloImageLabel {
			photo.Caption = caption
		}
		sender := m.SenderID
		if m.FromAccount {
			sender = req.AccountExternalID
		}
		photos = append(photos, photo)
		owners, senders = append(owners, m.MessageID), append(senders, sender)
		if sender != req.AccountExternalID && sender != req.SenderID {
			others = append(others, sender)
		}
	}
	if len(photos) == 0 || readCtx.Err() != nil {
		return reads
	}
	staff, err := personalZaloGroupStaffAmong(readCtx, req, others)
	if err != nil {
		// Only what the reader is told about the sender depends on it.
		log.Printf("[image-reader] personal Zalo channel %s: %v", req.ChannelID, err)
	}
	for i, sender := range senders {
		photos[i].Staff = staff[sender] || sender == req.AccountExternalID || (sender == req.SenderID && req.fromStaff())
	}
	fresh := map[string]string{}
	for i, description := range describePersonalZaloPhotos(readCtx, cfg, req.TenantID, req.ChannelID, photos) {
		description = strings.TrimSpace(engine.RedactPersonalZaloSecrets(description))
		if description != "" {
			fresh[owners[i]] = description
			reads[owners[i]] = description
		}
	}
	rememberPersonalZaloImageReads(ctx, req, fresh)
	return reads
}

// readPersonalZaloTurnImages reads the turn's own photos, quotes and files
// (ImageContext) and, at the same time, the recent chat's photos.
func readPersonalZaloTurnImages(ctx context.Context, cfg *config.Config, req *personalZaloChatbotRequest) {
	recent := make(chan map[string]string, 1)
	go func(snapshot personalZaloChatbotRequest) {
		recent <- readPersonalZaloRecentImages(ctx, cfg, snapshot)
	}(*req)
	req.ImageContext = personalZaloImageContext(ctx, cfg, req)
	req.RecentImageReads = <-recent
}

// personalZaloRecentLineText is a recent message as the recent chat shows it,
// with what was read from its photo.
func personalZaloRecentLineText(text, read string) string {
	read = clipPersonalZaloInternbotText(strings.Join(strings.Fields(redactPersonalZaloInternbotSecrets(read)), " "), personalZaloImageReadChars)
	if read == "" {
		return text
	}
	if text == "" || text == personalZaloImageLabel {
		return "[ảnh: " + read + "]"
	}
	return text + " [ảnh: " + read + "]"
}
