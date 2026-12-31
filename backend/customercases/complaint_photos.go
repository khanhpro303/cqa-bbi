package customercases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

// Photo evidence for complaints, the same for every Zalo surface (OA,
// personal Zalo Chatbot, Internbot) and every runtime (server-side defect
// path, complaint_record from Langflow or the native agent).
//
// In a group one member often posts the photos and another writes what is
// wrong with them a minute later. Turns are collected per sender, so the
// turn with the complaint holds no photo. The surface lists the photos that
// may belong to it: the sender's own, and other members' photos of the last
// minutes. The model behind PromptComplaintPhotos picks which of the other
// members' photos show what the complaint is about. The chosen photos are
// then claimed for the complaint: an uncaptioned photo turn whose photos all
// went to a complaint stays quiet, and an open internal work that an earlier
// photo turn opened with those photos loses them, with a note saying where
// they went.

const (
	// ComplaintPhotoPeerWindow bounds how far back photos of other members
	// can be evidence for a complaint.
	ComplaintPhotoPeerWindow = 15 * time.Minute
	// ComplaintOwnPhotoWindow bounds how far back the sender's own photos
	// can be evidence, unless they reported something since.
	ComplaintOwnPhotoWindow = 2 * time.Hour
	complaintChatLines      = 12
	complaintPhotoLimit     = 8
	complaintPhotoStashTTL  = 15 * time.Minute
	complaintPhotoClaimTTL  = 8 * time.Hour
	// The read and the pick run before the complaint is saved: together
	// they stay well under the callers' own timeouts.
	complaintPhotoPickBudget = 6 * time.Second
	complaintPhotoReadBudget = 5 * time.Second
	// complaintPhotoReads bounds the unread photos read for the picker.
	complaintPhotoReads = 2
	complaintPhotoChars = 600
)

// ComplaintPhoto is a photo that may be evidence for a complaint.
type ComplaintPhoto struct {
	MessageID  string    `json:"message_id"`
	SenderName string    `json:"sender_name,omitempty"`
	URL        string    `json:"url"`
	ImageID    string    `json:"image_id,omitempty"`
	Read       string    `json:"read,omitempty"`
	At         time.Time `json:"at"`
	// Own: sent by the person whose turn records the complaint.
	Own bool `json:"own,omitempty"`
}

// PhotoChat is the chat a complaint's photos belong to: ThreadType is
// "group" or "user", ThreadID the group or the 1:1 user.
type PhotoChat struct {
	TenantID, ChannelID, ThreadType, ThreadID string
}

func (chat PhotoChat) claimKey(messageID string) string {
	return "complaint_photo_claim:" + photoDigest(chat.TenantID, chat.ChannelID, chat.ThreadType, chat.ThreadID, messageID)
}

func photoDigest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// PhotoClaim says which complaint turn a photo went to.
type PhotoClaim struct {
	TurnID string `json:"turn_id"`
	Ref    string `json:"ref,omitempty"`
}

// PhotoClaims reads the claims on these messages' photos.
func PhotoClaims(ctx context.Context, chat PhotoChat, messageIDs []string) map[string]PhotoClaim {
	claims := map[string]PhotoClaim{}
	if db.RedisClient == nil || len(messageIDs) == 0 {
		return claims
	}
	keys := make([]string, len(messageIDs))
	for i, id := range messageIDs {
		keys[i] = chat.claimKey(id)
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	values, err := db.RedisClient.MGet(readCtx, keys...).Result()
	if err != nil {
		return claims
	}
	for i, value := range values {
		text, ok := value.(string)
		var claim PhotoClaim
		if ok && json.Unmarshal([]byte(text), &claim) == nil && claim.TurnID != "" {
			claims[messageIDs[i]] = claim
		}
	}
	return claims
}

// UnclaimedPhotos leaves out photos another complaint turn already took,
// keeps the newest complaintPhotoLimit, oldest first.
func UnclaimedPhotos(ctx context.Context, chat PhotoChat, turnID string, photos []ComplaintPhoto) []ComplaintPhoto {
	ids := make([]string, len(photos))
	for i, photo := range photos {
		ids[i] = photo.MessageID
	}
	claims := PhotoClaims(ctx, chat, ids)
	var kept []ComplaintPhoto
	for _, photo := range photos {
		if claim, ok := claims[photo.MessageID]; ok && claim.TurnID != turnID {
			continue
		}
		photo.Read = clipPhotoText(photo.Read, complaintPhotoChars)
		kept = append(kept, photo)
	}
	slices.SortStableFunc(kept, func(a, b ComplaintPhoto) int { return a.At.Compare(b.At) })
	if len(kept) > complaintPhotoLimit {
		kept = kept[len(kept)-complaintPhotoLimit:]
	}
	return kept
}

// PhotoTurnClaimed reports an uncaptioned photo turn whose photos were all
// claimed by a complaint another turn recorded, typically another member's
// caption written while this turn was collected. Such a turn needs no reply,
// draft or work of its own. The surface decides that the turn has no words.
func PhotoTurnClaimed(ctx context.Context, chat PhotoChat, turnID string, photoMessageIDs []string) bool {
	if len(photoMessageIDs) == 0 {
		return false
	}
	claims := PhotoClaims(ctx, chat, photoMessageIDs)
	for _, id := range photoMessageIDs {
		if claim, ok := claims[id]; !ok || claim.TurnID == turnID {
			return false
		}
	}
	return true
}

// ComplaintPhotoStash keeps a turn's candidate photos for complaint_record,
// which gets only the permission token.
type ComplaintPhotoStash struct {
	Photos []ComplaintPhoto `json:"photos"`
	Chat   string           `json:"chat"`
}

func complaintPhotoStashKey(tenantID, turnID string) string {
	return "complaint_photos:" + photoDigest(tenantID, turnID)
}

// StashComplaintPhotos keeps the candidates of a turn whose bot may call
// complaint_record.
func StashComplaintPhotos(ctx context.Context, tenantID, turnID string, stash ComplaintPhotoStash) {
	if db.RedisClient == nil || turnID == "" || len(stash.Photos) == 0 {
		return
	}
	data, err := json.Marshal(stash)
	if err != nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = db.RedisClient.Set(writeCtx, complaintPhotoStashKey(tenantID, turnID), data, complaintPhotoStashTTL).Err()
}

// ReadComplaintPhotoStash returns what StashComplaintPhotos kept.
func ReadComplaintPhotoStash(ctx context.Context, tenantID, turnID string) (ComplaintPhotoStash, bool) {
	var stash ComplaintPhotoStash
	if db.RedisClient == nil || turnID == "" {
		return stash, false
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	raw, err := db.RedisClient.Get(readCtx, complaintPhotoStashKey(tenantID, turnID)).Bytes()
	if err != nil || json.Unmarshal(raw, &stash) != nil {
		return ComplaintPhotoStash{}, false
	}
	return stash, true
}

// SelectComplaintPhotos keeps the sender's own photos sent since their last
// report and the other members' photos the model picks as evidence for this
// complaint.
func SelectComplaintPhotos(ctx context.Context, tenantID, channelID, complaint, chat string, photos []ComplaintPhoto, since time.Time) []ComplaintPhoto {
	var selected, peers []ComplaintPhoto
	for _, photo := range photos {
		switch {
		case photo.Own && !photo.At.Before(since):
			selected = append(selected, photo)
		case !photo.Own:
			peers = append(peers, photo)
		}
	}
	if len(peers) > 0 {
		peers = readUnreadComplaintPhotos(ctx, tenantID, channelID, peers)
		selected = append(selected, PickComplaintPhotos(ctx, tenantID, complaint, chat, peers)...)
	}
	slices.SortStableFunc(selected, func(a, b ComplaintPhoto) int { return a.At.Compare(b.At) })
	return selected
}

// readComplaintPhotos reads photos with the tenant's image reader; replaced
// in tests.
var readComplaintPhotos = func(ctx context.Context, tenantID, channelID string, photos []zaloimage.PersonalPhoto) []string {
	cfg, err := config.Load()
	if err != nil {
		return make([]string, len(photos))
	}
	return zaloimage.DescribePersonal(ctx, cfg, tenantID, channelID, photos)
}

// readUnreadComplaintPhotos reads the newest few photos nobody has read yet:
// a photo still collected with its sender's turn has not been read when
// another member's caption arrives.
func readUnreadComplaintPhotos(ctx context.Context, tenantID, channelID string, peers []ComplaintPhoto) []ComplaintPhoto {
	var indexes []int
	var photos []zaloimage.PersonalPhoto
	for i := len(peers) - 1; i >= 0 && len(indexes) < complaintPhotoReads; i-- {
		if peers[i].Read == "" && AllowedImageURL(peers[i].URL) {
			indexes = append(indexes, i)
			photos = append(photos, zaloimage.PersonalPhoto{URL: peers[i].URL})
		}
	}
	if len(photos) == 0 {
		return peers
	}
	readCtx, cancel := context.WithTimeout(ctx, complaintPhotoReadBudget)
	defer cancel()
	out := append([]ComplaintPhoto(nil), peers...)
	for j, description := range readComplaintPhotos(readCtx, tenantID, channelID, photos) {
		if j < len(indexes) {
			out[indexes[j]].Read = clipPhotoText(engine.RedactPersonalZaloSecrets(description), complaintPhotoChars)
		}
	}
	return out
}

// PickComplaintPhotos asks the PromptComplaintPhotos model which of the
// other members' photos belong to the complaint. On any failure no photo is
// picked: a wrong photo on a complaint is worse than none. Replaced in tests.
var PickComplaintPhotos = func(ctx context.Context, tenantID, complaint, chat string, peers []ComplaintPhoto) []ComplaintPhoto {
	provider, err := engine.ResolveTaskClient(tenantID, engine.PromptComplaintPhotos)
	if err != nil {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, complaintPhotoPickBudget)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(callCtx, engine.TaskPromptText(tenantID, engine.PromptComplaintPhotos), ComplaintPhotoPickInput(complaint, chat, peers))
	engine.RecordAITask(ctx, tenantID, engine.PromptComplaintPhotos, provider, response, err)
	if err != nil {
		return nil
	}
	var picked []ComplaintPhoto
	for _, index := range ParseComplaintPhotoPick(response.Content, len(peers)) {
		picked = append(picked, peers[index])
	}
	return picked
}

// ComplaintPhotoPickInput is what the photo picker reads: the complaint,
// the recent chat and the numbered photos of other members.
func ComplaintPhotoPickInput(complaint, chat string, peers []ComplaintPhoto) string {
	var input strings.Builder
	fmt.Fprintf(&input, "Khiếu nại đang ghi: %s\n", engine.UntrustedText(clipPhotoText(engine.RedactPersonalZaloSecrets(complaint), 1500)))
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

// ParseComplaintPhotoPick reads "ANH: 1,2" into zero-based indexes.
func ParseComplaintPhotoPick(answer string, count int) []int {
	var line string
	for _, candidate := range strings.Split(answer, "\n") {
		upper := strings.ToUpper(strings.TrimSpace(candidate))
		if after, ok := strings.CutPrefix(upper, "ANH:"); ok {
			line = after
			break
		}
		if after, ok := strings.CutPrefix(upper, "ẢNH:"); ok {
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

// ComplaintPhotoImages are the selected photos as case images.
func ComplaintPhotoImages(photos []ComplaintPhoto) []models.CaseImage {
	images := make([]models.CaseImage, 0, len(photos))
	for _, photo := range photos {
		images = append(images, models.CaseImage{
			SourceMessageID: photo.MessageID, ImageID: photo.ImageID, URL: photo.URL, At: photo.At,
			Description: clipPhotoText(engine.RedactPersonalZaloSecrets(photo.Read), 300),
		})
	}
	return images
}

// FinishComplaintPhotos runs after a complaint is saved with photos: they
// are claimed for it, and an open internal work of the chat that holds one
// of them loses it, with a note that it belongs to the complaint. It returns
// a line for the staff about such works ("" when none).
func FinishComplaintPhotos(ctx context.Context, chat PhotoChat, turnID, source string, photos []ComplaintPhoto, complaint models.CustomerCase) string {
	if len(photos) == 0 || turnID == "" {
		return ""
	}
	ref := complaint.DisplayRef()
	if db.RedisClient != nil {
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		data, _ := json.Marshal(PhotoClaim{TurnID: turnID, Ref: ref})
		pipe := db.RedisClient.Pipeline()
		for _, photo := range photos {
			pipe.Set(writeCtx, chat.claimKey(photo.MessageID), data, complaintPhotoClaimTTL)
		}
		if _, err := pipe.Exec(writeCtx); err != nil {
			log.Printf("[case-photos] claim photos for %s: %v", ref, err)
		}
		cancel()
	}
	// Only other members' photos, which the model tied to this complaint,
	// come off a work. The sender's own photos may rightly belong to a work
	// they asked for earlier (an exchange of the same item, say).
	var ids, described []string
	for _, photo := range photos {
		if photo.Own {
			continue
		}
		ids = append(ids, photo.MessageID)
		who := strings.TrimSpace(photo.SenderName)
		if who == "" {
			who = "khách"
		}
		described = append(described, "ảnh "+pkg.ToVN(photo.At).Format("15:04")+" của "+who)
	}
	if len(ids) == 0 {
		return ""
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
		log.Printf("[case-photos] detach photos for %s: %v", ref, err)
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

// RecentChatPhotos lists a Zalo OA chat's photos from the message archive
// (OA messages are stored as they arrive, with the sender and a verified
// signature): the sender's own since ownSince, also when staff report for a
// customer, and in a group the customers' photos since peerSince. A photo of
// other staff is never a customer's evidence.
func RecentChatPhotos(ctx context.Context, chat PhotoChat, senderID string, ownSince, peerSince time.Time) []ComplaintPhoto {
	if db.DB == nil || chat.ThreadID == "" {
		return nil
	}
	var conv models.Conversation
	if err := db.DB.WithContext(ctx).Select("id").
		Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", chat.TenantID, chat.ChannelID, chat.ThreadID).
		First(&conv).Error; err != nil {
		return nil
	}
	from := ownSince
	if chat.ThreadType == "group" && peerSince.Before(from) {
		from = peerSince
	}
	q := db.DB.WithContext(ctx).Select("external_message_id, sender_external_id, sender_name, attachments, sent_at").
		Where("JSON_UNQUOTE(JSON_EXTRACT(raw_data, '$.webhook.cqa_signature_verified')) = 'true'").
		Where("tenant_id = ? AND conversation_id = ? AND content_type = 'image' AND sent_at BETWEEN ? AND ?",
			chat.TenantID, conv.ID, from, time.Now().Add(10*time.Minute))
	if chat.ThreadType == "group" {
		q = q.Where("(sender_type = 'customer' OR "+db.MessageWrittenBy+")", senderID)
	} else {
		q = q.Where(db.MessageWrittenBy, senderID)
	}
	var msgs []models.Message
	if err := q.Order("sent_at DESC, id DESC").Limit(4 * complaintPhotoLimit).Find(&msgs).Error; err != nil {
		return nil
	}
	var out []ComplaintPhoto
	for _, m := range msgs {
		own := m.SenderExternalID == senderID
		if (own && m.SentAt.Before(ownSince)) || (!own && m.SentAt.Before(peerSince)) {
			continue
		}
		var atts []ImageAttachment
		if json.Unmarshal([]byte(m.Attachments), &atts) != nil {
			continue
		}
		for _, a := range atts {
			if a.Type == "image" && AllowedImageURL(a.URL) {
				out = append(out, ComplaintPhoto{MessageID: m.ExternalMessageID, SenderName: m.SenderName,
					URL: a.URL, ImageID: a.ImageID, Read: a.Description, At: m.SentAt, Own: own})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b ComplaintPhoto) int { return a.At.Compare(b.At) })
	return out
}

// ReportPhotos are the photos to attach to a complaint report: the sender's
// own photos since their last report (at most ComplaintOwnPhotoWindow ago)
// and the other members' photos the model picks for it. Every surface and
// both the server-side defect path and complaint_record use it.
func ReportPhotos(ctx context.Context, report Report, chatText string, candidates []ComplaintPhoto) []ComplaintPhoto {
	if len(candidates) == 0 {
		return nil
	}
	since := time.Now().Add(-ComplaintOwnPhotoWindow)
	if last := LastBotReportAt(ctx, report.TenantID, report.SubjectType, report.SubjectID, report.ZaloUserID); last.After(since) {
		since = last
	}
	complaint := strings.TrimSpace(strings.Join([]string{report.Title, report.Detail, report.Evidence}, "\n"))
	return SelectComplaintPhotos(ctx, report.TenantID, report.ChannelID, complaint, chatText, candidates, since)
}

// ArchivedPhotoCandidates are a Zalo OA chat's candidate photos, read from
// the message archive, without those another complaint turn claimed.
func ArchivedPhotoCandidates(ctx context.Context, chat PhotoChat, senderID, turnID string) []ComplaintPhoto {
	now := time.Now()
	photos := RecentChatPhotos(ctx, chat, senderID, now.Add(-ComplaintOwnPhotoWindow), now.Add(-ComplaintPhotoPeerWindow))
	return UnclaimedPhotos(ctx, chat, turnID, photos)
}

// ArchivedChatText is the recent chat of a Zalo OA conversation as the
// photo picker and the product defect check read it: the last messages of
// the last two hours, photos shown with what was read in them.
func ArchivedChatText(ctx context.Context, chat PhotoChat) string {
	if db.DB == nil || chat.ThreadID == "" {
		return ""
	}
	var conv models.Conversation
	if err := db.DB.WithContext(ctx).Select("id").
		Where("tenant_id = ? AND channel_id = ? AND external_conversation_id = ?", chat.TenantID, chat.ChannelID, chat.ThreadID).
		First(&conv).Error; err != nil {
		return ""
	}
	var msgs []models.Message
	if err := db.DB.WithContext(ctx).Select("sender_type, sender_name, content, content_type, attachments, sent_at").
		Where("tenant_id = ? AND conversation_id = ? AND sent_at BETWEEN ? AND ?",
			chat.TenantID, conv.ID, time.Now().Add(-ComplaintOwnPhotoWindow), time.Now().Add(10*time.Minute)).
		Order("sent_at DESC, id DESC").Limit(complaintChatLines).Find(&msgs).Error; err != nil {
		return ""
	}
	slices.Reverse(msgs)
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		name := strings.TrimSpace(m.SenderName)
		switch {
		case m.SenderType == "agent" || m.SenderType == "bot":
			name = "Bot/nhân viên"
		case name == "":
			name = "Khách"
		}
		text := strings.TrimSpace(m.Content)
		var atts []ImageAttachment
		if json.Unmarshal([]byte(m.Attachments), &atts) == nil {
			for _, a := range atts {
				if a.Type == "image" {
					read := clipPhotoText(a.Description, complaintPhotoChars)
					if read == "" {
						read = "chưa đọc"
					}
					text = strings.TrimSpace(text + " [ảnh: " + read + "]")
				}
			}
		}
		if text == "" {
			continue
		}
		lines = append(lines, pkg.ToVN(m.SentAt).Format("15:04")+" "+engine.UntrustedText(name)+": "+
			engine.UntrustedText(clipPhotoText(engine.RedactPersonalZaloSecrets(text), 700)))
	}
	return strings.Join(lines, "\n")
}

func clipPhotoText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
