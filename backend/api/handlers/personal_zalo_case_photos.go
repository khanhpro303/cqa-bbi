package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
)

// Photo evidence for complaints on personal Zalo.
//
// The archive of a personal Zalo chat is synced every few minutes and stores
// no sender id, so customercases.RecentImages finds nothing there. The live
// turn has what is needed: the gateway sends the recent chat with each
// photo's message id, sender and URL.
//
// In a group one member often posts the photos and another writes what is
// wrong with them a minute later. The gateway collects turns per sender, so
// the turn with the complaint holds no photo. Its recent photos from other
// members are candidates: the model behind PromptComplaintPhotos picks the
// ones that show what the complaint is about. The chosen photos are then
// claimed for the complaint: an uncaptioned photo turn whose photos all went
// to a complaint stays quiet, and an internal work that an earlier photo turn
// opened with those photos loses them, with a note saying where they went.

const (
	// personalZaloCasePhotoPeerWindow bounds how far back photos of other
	// members can be evidence for a complaint.
	personalZaloCasePhotoPeerWindow = 15 * time.Minute
	personalZaloCasePhotoLimit      = 8
	personalZaloCasePhotoStashTTL   = 15 * time.Minute
	personalZaloCasePhotoClaimTTL   = internbotRecentWindow + time.Hour
	personalZaloCasePhotoPickBudget = 8 * time.Second
	personalZaloCasePhotoChatLines  = 12
)

// personalZaloCasePhoto is a photo that may be evidence for a complaint.
type personalZaloCasePhoto struct {
	MessageID  string    `json:"message_id"`
	SenderName string    `json:"sender_name,omitempty"`
	URL        string    `json:"url"`
	Read       string    `json:"read,omitempty"`
	At         time.Time `json:"at"`
	// Own: sent by the person whose turn records the complaint.
	Own bool `json:"own,omitempty"`
}

// personalZaloCasePhotoChat identifies the chat a claim belongs to.
type personalZaloCasePhotoChat struct {
	TenantID, ChannelID, ThreadType, ThreadID string
}

func personalZaloCasePhotoChatOf(req personalZaloChatbotRequest) personalZaloCasePhotoChat {
	return personalZaloCasePhotoChat{TenantID: req.TenantID, ChannelID: req.ChannelID, ThreadType: req.ThreadType, ThreadID: req.ThreadID}
}

// personalZaloCasePhotoChatOfPermission is the chat a complaint_record token
// pins: the group, or the 1:1 chat with the sender.
func personalZaloCasePhotoChatOfPermission(p *engine.GroupPermissionContext) personalZaloCasePhotoChat {
	if p.ZaloGroupID != "" {
		return personalZaloCasePhotoChat{TenantID: p.TenantID, ChannelID: p.ChannelID, ThreadType: personalZaloThreadGroup, ThreadID: p.ZaloGroupID}
	}
	return personalZaloCasePhotoChat{TenantID: p.TenantID, ChannelID: p.ChannelID, ThreadType: personalZaloThreadUser, ThreadID: p.ZaloUserID}
}

func (chat personalZaloCasePhotoChat) claimKey(messageID string) string {
	return "personal_zalo_photo_claim:" + personalZaloIdentityDigest(strings.Join(
		[]string{chat.TenantID, chat.ChannelID, chat.ThreadType, chat.ThreadID, messageID}, "\x00"))
}

func personalZaloCasePhotoStashKey(tenantID, turnID string) string {
	return "personal_zalo_case_photos:" + personalZaloIdentityDigest(tenantID+"\x00"+turnID)
}

// personalZaloCasePhotoClaim says which complaint a photo went to.
type personalZaloCasePhotoClaim struct {
	TurnID string `json:"turn_id"`
	Ref    string `json:"ref,omitempty"`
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
// (this turn's included), and other members' photos of the last minutes.
// Photos already claimed by another complaint are left out.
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
	for _, message := range req.RecentMessages {
		if message.FromAccount || inTurn[message.MessageID] || message.SenderID == "" {
			continue
		}
		own := message.SenderID == req.SenderID
		if own && message.SentAt.Before(start.Add(-complaintImageWindow)) {
			continue
		}
		// Peers: shortly before the turn, or written while it was collected.
		if !own && (req.ThreadType != personalZaloThreadGroup || message.SentAt.Before(start.Add(-personalZaloCasePhotoPeerWindow))) {
			continue
		}
		if personalZaloMessagePhotoURL(message) != "" {
			recent = append(recent, message)
		}
	}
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
	claims := personalZaloCasePhotoClaims(ctx, personalZaloCasePhotoChatOf(req), photos)
	turnID := personalZaloComplaintTurnID(req)
	kept := photos[:0]
	for _, photo := range photos {
		if claim, ok := claims[photo.MessageID]; ok && claim.TurnID != turnID {
			continue
		}
		photo.Read = clipPersonalZaloInternbotText(strings.Join(strings.Fields(reads[photo.MessageID]), " "), personalZaloImageReadChars)
		kept = append(kept, photo)
	}
	if len(kept) > personalZaloCasePhotoLimit {
		kept = kept[len(kept)-personalZaloCasePhotoLimit:]
	}
	return kept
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
	data, err := json.Marshal(personalZaloCasePhotoStash{Photos: photos, Chat: personalZaloCasePhotoChatText(ctx, req)})
	if err != nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = db.RedisClient.Set(writeCtx, personalZaloCasePhotoStashKey(req.TenantID, turnID), data, personalZaloCasePhotoStashTTL).Err()
}

type personalZaloCasePhotoStash struct {
	Photos []personalZaloCasePhoto `json:"photos"`
	Chat   string                  `json:"chat"`
}

func readPersonalZaloCasePhotoStash(ctx context.Context, tenantID, turnID string) personalZaloCasePhotoStash {
	var stash personalZaloCasePhotoStash
	if db.RedisClient == nil || turnID == "" {
		return stash
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := db.RedisClient.Get(readCtx, personalZaloCasePhotoStashKey(tenantID, turnID)).Bytes()
	if err == nil {
		_ = json.Unmarshal(raw, &stash)
	}
	return stash
}

// selectPersonalZaloCasePhotos keeps the sender's own photos sent since
// their last report and the other members' photos the model picks as
// evidence for this complaint.
func selectPersonalZaloCasePhotos(ctx context.Context, tenantID, complaint, chat string, photos []personalZaloCasePhoto, since time.Time) []personalZaloCasePhoto {
	var selected, peers []personalZaloCasePhoto
	for _, photo := range photos {
		switch {
		case photo.Own && !photo.At.Before(since):
			selected = append(selected, photo)
		case !photo.Own:
			peers = append(peers, photo)
		}
	}
	if len(peers) > 0 {
		selected = append(selected, pickPersonalZaloCasePhotos(ctx, tenantID, complaint, chat, peers)...)
	}
	slices.SortStableFunc(selected, func(a, b personalZaloCasePhoto) int { return a.At.Compare(b.At) })
	return selected
}

// pickPersonalZaloCasePhotos asks the PromptComplaintPhotos model which of
// the other members' photos belong to the complaint. On any failure no
// photo is picked: a wrong photo on a complaint is worse than none.
var pickPersonalZaloCasePhotos = func(ctx context.Context, tenantID, complaint, chat string, peers []personalZaloCasePhoto) []personalZaloCasePhoto {
	provider, err := engine.ResolveTaskClient(tenantID, engine.PromptComplaintPhotos)
	if err != nil {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, personalZaloCasePhotoPickBudget)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(callCtx, engine.TaskPromptText(tenantID, engine.PromptComplaintPhotos), personalZaloCasePhotoPickInput(complaint, chat, peers))
	engine.RecordAITask(ctx, tenantID, engine.PromptComplaintPhotos, provider, response, err)
	if err != nil {
		return nil
	}
	var picked []personalZaloCasePhoto
	for _, index := range parsePersonalZaloCasePhotoPick(response.Content, len(peers)) {
		picked = append(picked, peers[index])
	}
	return picked
}

// personalZaloCasePhotoPickInput is what the photo picker reads: the
// complaint, the recent chat and the numbered photos of other members.
func personalZaloCasePhotoPickInput(complaint, chat string, peers []personalZaloCasePhoto) string {
	var input strings.Builder
	fmt.Fprintf(&input, "Khiếu nại đang ghi: %s\n", engine.UntrustedText(clipPersonalZaloInternbotText(engine.RedactPersonalZaloSecrets(complaint), 1500)))
	if chat = strings.TrimSpace(chat); chat != "" {
		fmt.Fprintf(&input, "\nĐoạn chat gần đây:\n%s\n", chat)
	}
	input.WriteString("\nẢnh của người khác trong nhóm:\n")
	for i, photo := range peers {
		read := photo.Read
		if read == "" {
			read = "chưa đọc được nội dung ảnh"
		}
		name := engine.UntrustedText(photo.SenderName)
		if name == "" {
			name = "Thành viên"
		}
		fmt.Fprintf(&input, "[%d] %s %s: %s\n", i+1, pkg.ToVN(photo.At).Format("15:04"), name, engine.UntrustedText(read))
	}
	return input.String()
}

// parsePersonalZaloCasePhotoPick reads "ANH: 1,2" into zero-based indexes.
func parsePersonalZaloCasePhotoPick(answer string, count int) []int {
	var line string
	for _, candidate := range strings.Split(answer, "\n") {
		if after, ok := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(candidate)), "ANH:"); ok {
			line = after
			break
		}
	}
	var out []int
	seen := map[int]bool{}
	for _, field := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		n, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || n < 1 || n > count || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n-1)
	}
	return out
}

func personalZaloCaseImages(photos []personalZaloCasePhoto) []models.CaseImage {
	images := make([]models.CaseImage, 0, len(photos))
	for _, photo := range photos {
		images = append(images, models.CaseImage{
			SourceMessageID: photo.MessageID, URL: photo.URL, At: photo.At,
			Description: clipPersonalZaloInternbotText(engine.RedactPersonalZaloSecrets(photo.Read), 300),
		})
	}
	return images
}

func personalZaloCasePhotoClaims(ctx context.Context, chat personalZaloCasePhotoChat, photos []personalZaloCasePhoto) map[string]personalZaloCasePhotoClaim {
	claims := map[string]personalZaloCasePhotoClaim{}
	if db.RedisClient == nil || len(photos) == 0 {
		return claims
	}
	keys := make([]string, len(photos))
	for i, photo := range photos {
		keys[i] = chat.claimKey(photo.MessageID)
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	values, err := db.RedisClient.MGet(readCtx, keys...).Result()
	if err != nil {
		return claims
	}
	for i, value := range values {
		text, ok := value.(string)
		var claim personalZaloCasePhotoClaim
		if ok && json.Unmarshal([]byte(text), &claim) == nil && claim.TurnID != "" {
			claims[photos[i].MessageID] = claim
		}
	}
	return claims
}

// finishPersonalZaloCasePhotos runs after a complaint is saved with photos:
// they are claimed for it, and an open internal work of the chat that holds
// one of them loses it, with a note that it belongs to the complaint. It
// returns a line for the staff about such works ("" when none).
func finishPersonalZaloCasePhotos(ctx context.Context, chat personalZaloCasePhotoChat, turnID, source string, photos []personalZaloCasePhoto, complaint models.CustomerCase) string {
	if len(photos) == 0 || turnID == "" {
		return ""
	}
	ref := complaint.DisplayRef()
	if db.RedisClient != nil {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		data, _ := json.Marshal(personalZaloCasePhotoClaim{TurnID: turnID, Ref: ref})
		pipe := db.RedisClient.Pipeline()
		for _, photo := range photos {
			pipe.Set(writeCtx, chat.claimKey(photo.MessageID), data, personalZaloCasePhotoClaimTTL)
		}
		if _, err := pipe.Exec(writeCtx); err != nil {
			log.Printf("[case-photos] claim photos for %s: %v", ref, err)
		}
		cancel()
	}
	ids := make([]string, len(photos))
	for i, photo := range photos {
		ids[i] = photo.MessageID
	}
	var described []string
	for _, photo := range photos {
		who := strings.TrimSpace(photo.SenderName)
		if who == "" {
			who = "khách"
		}
		described = append(described, "ảnh "+pkg.ToVN(photo.At).Format("15:04")+" của "+who)
	}
	note := "Bot xác định " + strings.Join(described, ", ") + " là bằng chứng của khiếu nại #" + ref +
		", không phải của việc này, nên đã gỡ ảnh khỏi việc và gắn vào khiếu nại. Kiểm tra lại tên và nội dung việc nếu việc được tạo từ ảnh đó."
	noteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	works, err := casework.DetachPhotosBelongingElsewhere(noteCtx, casework.PhotoNote{
		TenantID: chat.TenantID, ChannelID: chat.ChannelID, ThreadType: chat.ThreadType, ThreadID: chat.ThreadID,
		MessageIDs: ids, TurnID: turnID, Source: source, Text: note, At: time.Now(),
	})
	if err != nil {
		log.Printf("[case-photos] note works for %s: %v", ref, err)
	}
	if len(works) == 0 {
		return ""
	}
	refs := make([]string, len(works))
	for i, work := range works {
		refs[i] = "#" + work.DisplayRef()
	}
	return "Ảnh của khiếu nại này trước đó đã bị gắn vào việc " + strings.Join(refs, ", ") + "; bot đã gỡ ảnh khỏi việc đó và ghi chú lại."
}

// personalZaloPhotoTurnClaimed reports an uncaptioned photo turn whose
// photos were all claimed by a complaint another turn recorded, typically
// another member's caption written while this turn was collected. Such a
// turn needs no draft or work of its own.
func personalZaloPhotoTurnClaimed(ctx context.Context, req personalZaloChatbotRequest) bool {
	var photos []personalZaloCasePhoto
	for _, message := range personalZaloTurnMessages(req) {
		text := strings.TrimSpace(message.Text)
		if text != "" && text != personalZaloImageLabel {
			return false
		}
		if personalZaloMessagePhotoURL(message) != "" {
			photos = append(photos, personalZaloCasePhoto{MessageID: message.MessageID})
		}
	}
	if len(photos) == 0 {
		return false
	}
	claims := personalZaloCasePhotoClaims(ctx, personalZaloCasePhotoChatOf(req), photos)
	turnID := personalZaloComplaintTurnID(req)
	for _, photo := range photos {
		if claim, ok := claims[photo.MessageID]; !ok || claim.TurnID == turnID {
			return false
		}
	}
	return true
}

// personalZaloComplaintToolPhotos are the photos of a complaint_record call
// on personal Zalo, from what the turn stashed when it was signed.
func personalZaloComplaintToolPhotos(ctx context.Context, p *engine.GroupPermissionContext, report customercases.Report) ([]models.CaseImage, []personalZaloCasePhoto) {
	stash := readPersonalZaloCasePhotoStash(ctx, p.TenantID, p.ComplaintTurnID)
	if len(stash.Photos) == 0 {
		return nil, nil
	}
	since := time.Now().Add(-complaintImageWindow)
	if last := customercases.LastBotReportAt(ctx, report.TenantID, report.SubjectType, report.SubjectID, p.ZaloUserID); last.After(since) {
		since = last
	}
	complaint := strings.TrimSpace(strings.Join([]string{report.Title, report.Detail, report.Evidence}, "\n"))
	photos := selectPersonalZaloCasePhotos(ctx, p.TenantID, complaint, stash.Chat, stash.Photos, since)
	return personalZaloCaseImages(photos), photos
}
