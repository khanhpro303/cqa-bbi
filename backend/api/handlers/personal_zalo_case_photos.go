package handlers

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Personal Zalo surface of the shared complaint photo core
// (customercases/complaint_photos.go). The archive of a personal Zalo chat is
// synced every few minutes and stores no sender id, so the candidates come
// from the live turn: the gateway sends the recent chat with each photo's
// message id, sender and URL. Everything after that (the model's pick, the
// claims, taking photos off a misattached work) is the OA's code too.

const personalZaloCasePhotoChatLines = 12

type personalZaloCasePhoto = customercases.ComplaintPhoto

type personalZaloCasePhotoChat = customercases.PhotoChat

func personalZaloCasePhotoChatOf(req personalZaloChatbotRequest) personalZaloCasePhotoChat {
	return personalZaloCasePhotoChat{TenantID: req.TenantID, ChannelID: req.ChannelID, ThreadType: req.ThreadType, ThreadID: req.ThreadID}
}

// personalZaloTurnMessages is the turn's own messages, oldest first.
func personalZaloTurnMessages(req personalZaloChatbotRequest) []personalZaloRecentMessage {
	if len(req.InternbotTurnMessages) > 0 {
		messages := append([]personalZaloRecentMessage(nil), req.InternbotTurnMessages...)
		for i := range messages {
			if messages[i].MessageID == req.MessageID {
				if len(messages[i].ImageAttachments) == 0 {
					messages[i].ImageAttachments = req.ImageAttachments
				}
				if len(messages[i].SourceAttachments) == 0 {
					messages[i].SourceAttachments = req.SourceAttachments
				}
			}
		}
		return messages
	}
	return []personalZaloRecentMessage{{
		MessageID: req.MessageID, SenderID: req.SenderID, SenderName: req.SenderName, Text: req.Text, SentAt: req.SentAt,
		ImageAttachments: req.ImageAttachments, SourceAttachments: req.SourceAttachments,
	}}
}

// personalZaloMessagePhotoURL is the first usable photo URL of a message.
func personalZaloMessagePhotoURL(message personalZaloRecentMessage) string {
	for _, photo := range message.ImageAttachments {
		if url := strings.TrimSpace(photo.URL); channels.AllowedPersonalZaloAttachmentURL(url) && customercases.AllowedImageURL(url) {
			return url
		}
	}
	for _, source := range message.SourceAttachments {
		if url := strings.TrimSpace(source.URL); source.Type == "image" && channels.AllowedPersonalZaloAttachmentURL(url) && customercases.AllowedImageURL(url) {
			return url
		}
	}
	return ""
}

// personalZaloCasePhotoCandidates lists the photos that may be evidence for a
// complaint in this turn: the sender's own photos of the last two hours
// (this turn's included), also when staff report for a customer, and other
// members' photos of the last minutes. What other staff posted is never a
// customer's evidence. Photos already claimed by another complaint are left out.
func personalZaloCasePhotoCandidates(ctx context.Context, req personalZaloChatbotRequest) []personalZaloCasePhoto {
	turn := personalZaloTurnMessages(req)
	start := req.SentAt
	if len(turn) > 0 && !turn[0].SentAt.IsZero() {
		start = turn[0].SentAt
	}
	inTurn := map[string]bool{}
	var photos []personalZaloCasePhoto
	seen := map[string]bool{}
	add := func(message personalZaloRecentMessage, own bool) {
		url := personalZaloMessagePhotoURL(message)
		if url == "" || seen[message.MessageID] || !personalZaloCollectedMessageID.MatchString(message.MessageID) {
			return
		}
		seen[message.MessageID] = true
		photos = append(photos, personalZaloCasePhoto{
			MessageID: message.MessageID, SenderName: message.SenderName, URL: url, At: message.SentAt, Own: own,
		})
	}
	for _, message := range turn {
		inTurn[message.MessageID] = true
		if !message.FromAccount && (message.SenderID == "" || message.SenderID == req.SenderID) {
			add(message, true)
		}
	}
	var recent []personalZaloRecentMessage
	var peers []string
	for _, message := range req.RecentMessages {
		if message.FromAccount || inTurn[message.MessageID] || message.SenderID == "" {
			continue
		}
		own := message.SenderID == req.SenderID
		if own && message.SentAt.Before(start.Add(-customercases.ComplaintOwnPhotoWindow)) {
			continue
		}
		// Peers: shortly before the turn, or written while it was collected.
		if !own && (req.ThreadType != personalZaloThreadGroup || message.SentAt.Before(start.Add(-customercases.ComplaintPhotoPeerWindow))) {
			continue
		}
		if personalZaloMessagePhotoURL(message) != "" {
			recent = append(recent, message)
			if !own {
				peers = append(peers, message.SenderID)
			}
		}
	}
	staff, err := personalZaloGroupStaffAmong(ctx, req, peers)
	if err != nil {
		// Without knowing who posted them, only the reporter's own photos count.
		log.Printf("[complaint-photos] personal Zalo channel %s: %v", req.ChannelID, err)
	}
	recent = slices.DeleteFunc(recent, func(message personalZaloRecentMessage) bool {
		return message.SenderID != req.SenderID && (err != nil || staff[message.SenderID])
	})
	slices.SortFunc(recent, func(a, b personalZaloRecentMessage) int { return a.SentAt.Compare(b.SentAt) })
	for _, message := range recent {
		add(message, message.SenderID == req.SenderID)
	}
	if len(photos) == 0 {
		return nil
	}
	reads := cachedPersonalZaloImageReads(ctx, req, append(append([]personalZaloRecentMessage(nil), turn...), recent...))
	for id, read := range req.RecentImageReads {
		if _, ok := reads[id]; !ok {
			reads[id] = read
		}
	}
	for i := range photos {
		photos[i].Read = reads[photos[i].MessageID]
	}
	return customercases.UnclaimedPhotos(ctx, personalZaloCasePhotoChatOf(req), personalZaloComplaintTurnID(req), photos)
}

// personalZaloCasePhotoChatText is the recent chat as the photo picker and
// the product defect check read it, photos shown with what was read.
func personalZaloCasePhotoChatText(ctx context.Context, req personalZaloChatbotRequest) string {
	messages := append([]personalZaloRecentMessage(nil), req.RecentMessages...)
	messages = append(messages, personalZaloTurnMessages(req)...)
	slices.SortStableFunc(messages, func(a, b personalZaloRecentMessage) int { return a.SentAt.Compare(b.SentAt) })
	if len(messages) > personalZaloCasePhotoChatLines {
		messages = messages[len(messages)-personalZaloCasePhotoChatLines:]
	}
	reads := cachedPersonalZaloImageReads(ctx, req, messages)
	for id, read := range req.RecentImageReads {
		if _, ok := reads[id]; !ok {
			reads[id] = read
		}
	}
	var lines []string
	for _, message := range messages {
		name := "Bot"
		if !message.FromAccount {
			name = strings.TrimSpace(message.SenderName)
			if name == "" {
				name = "Thành viên"
			}
		}
		text := strings.TrimSpace(redactPersonalZaloInternbotSecrets(message.Text))
		if text == "" && personalZaloMessagePhotoURL(message) != "" {
			text = personalZaloImageLabel
		}
		text = personalZaloRecentLineText(text, reads[message.MessageID])
		if text == "" {
			continue
		}
		at := ""
		if !message.SentAt.IsZero() {
			at = pkg.ToVN(message.SentAt).Format("15:04") + " "
		}
		lines = append(lines, at+engine.UntrustedText(name)+": "+engine.UntrustedText(clipPersonalZaloInternbotText(text, 700)))
	}
	return strings.Join(lines, "\n")
}

// stashPersonalZaloCasePhotos keeps the turn's candidate photos for the
// complaint_record tool, which gets only the permission token.
func stashPersonalZaloCasePhotos(ctx context.Context, req personalZaloChatbotRequest, turnID string) {
	if db.RedisClient == nil || turnID == "" {
		return
	}
	photos := personalZaloCasePhotoCandidates(ctx, req)
	if len(photos) == 0 {
		return
	}
	customercases.StashComplaintPhotos(ctx, req.TenantID, turnID, customercases.ComplaintPhotoStash{
		Photos: photos, Chat: personalZaloCasePhotoChatText(ctx, req),
	})
}

// personalZaloPhotoTurnClaimed reports an uncaptioned photo turn whose
// photos were all claimed by a complaint another turn recorded.
func personalZaloPhotoTurnClaimed(ctx context.Context, req personalZaloChatbotRequest) bool {
	var ids []string
	for _, message := range personalZaloTurnMessages(req) {
		text := strings.TrimSpace(message.Text)
		if text != "" && text != personalZaloImageLabel {
			return false
		}
		if personalZaloMessagePhotoURL(message) != "" {
			ids = append(ids, message.MessageID)
		}
	}
	return customercases.PhotoTurnClaimed(ctx, personalZaloCasePhotoChatOf(req), personalZaloComplaintTurnID(req), ids)
}
