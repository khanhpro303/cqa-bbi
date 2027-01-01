package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
)

// Internal work alerts tell staff about a new item on the "Việc nội bộ"
// page. They have their own channel setting (MetaInternalWorkAlerts) and do
// not depend on the complaint or handover settings, although a stream may
// use the same Zalo group as a complaint stream.
//
// Who is told, in order:
//  1. the person the work was assigned to (a tagged staff member), when
//     NotifyAssignee is on and that person is a Zalo whitelist employee;
//  2. otherwise the stream's chosen employee, or else the stream's group;
//  3. a stream with neither (or no stream at all) uses the default
//     employee or group of the setting.
//
// AlsoGroup posts to the stream's group as well when a person was told.
const (
	MetaInternalWorkAlerts = "internal_work_alerts"
	// PromptInternalWorkStream picks a stream for a new work item when the
	// channel has two or more streams.
	PromptInternalWorkStream = "internal_work_stream"
	// PromptInternalWorkAlert is the message staff receive.
	PromptInternalWorkAlert = "internal_work_alert"

	MaxInternalWorkStreams = 12

	internalWorkAlertSource  = "internal_work"
	internalWorkAlertSubject = "Việc nội bộ mới"
	internalWorkAlertTimeout = 45 * time.Second
)

var internalWorkStreamKey = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// InternalWorkStream is one stream of internal work (kho, giao hàng...).
type InternalWorkStream struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// GroupID is an internal CRM group linked to a Zalo OA.
	GroupID string `json:"group_id,omitempty"`
	// PersonalZaloGroupID is the raw thread ID on this personal account.
	PersonalZaloGroupID string `json:"personal_zalo_group_id,omitempty"`
	// StaffID is a Zalo whitelist employee (zalo_whitelist.id).
	StaffID string `json:"staff_id,omitempty"`
}

// InternalWorkAlertSettings is a channel's internal work alert setting.
type InternalWorkAlertSettings struct {
	Enabled                    bool                 `json:"enabled"`
	NotifyAssignee             bool                 `json:"notify_assignee"`
	AlsoGroup                  bool                 `json:"also_group"`
	IncludeHandover            bool                 `json:"include_handover"`
	DefaultGroupID             string               `json:"default_group_id"`
	DefaultPersonalZaloGroupID string               `json:"default_personal_zalo_group_id,omitempty"`
	DefaultStaffID             string               `json:"default_staff_id"`
	Streams                    []InternalWorkStream `json:"streams"`
	// AutoDeadline gives work recorded from this channel's chats a due time,
	// whether or not staff are messaged about it (Enabled).
	AutoDeadline bool `json:"auto_deadline,omitempty"`
}

// PersonalGroupIDs lists the distinct personal groups to validate and confirm.
func (s InternalWorkAlertSettings) PersonalGroupIDs() []string {
	var ids []string
	add := func(id string) {
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(s.DefaultPersonalZaloGroupID)
	for _, st := range s.Streams {
		add(st.PersonalZaloGroupID)
	}
	return ids
}

// Stream returns the stream with key k.
func (s InternalWorkAlertSettings) Stream(k string) (InternalWorkStream, bool) {
	for _, st := range s.Streams {
		if st.Key == k {
			return st, true
		}
	}
	return InternalWorkStream{}, false
}

// ParseInternalWorkAlertSettings reads the setting from channel metadata JSON.
// Missing or invalid values mean off.
func ParseInternalWorkAlertSettings(metadata string) InternalWorkAlertSettings {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(metadata), &m) != nil {
		return InternalWorkAlertSettings{NotifyAssignee: true}
	}
	raw, ok := m[MetaInternalWorkAlerts]
	if !ok {
		return InternalWorkAlertSettings{NotifyAssignee: true}
	}
	var decoded interface{}
	if json.Unmarshal(raw, &decoded) != nil {
		return InternalWorkAlertSettings{NotifyAssignee: true}
	}
	settings, err := NormalizeInternalWorkAlertSettings(decoded)
	if err != nil {
		return InternalWorkAlertSettings{NotifyAssignee: true}
	}
	return settings
}

// NormalizeInternalWorkAlertSettings validates the setting as saved from the
// channel page. notify_assignee is on when missing. It does not check that
// the groups and employees exist; the channel handler does.
func NormalizeInternalWorkAlertSettings(raw interface{}) (InternalWorkAlertSettings, error) {
	out := InternalWorkAlertSettings{NotifyAssignee: true, Streams: []InternalWorkStream{}}
	if raw == nil {
		return out, nil
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return out, errors.New("internal_work_alerts must be an object")
	}
	readBool := func(key string, dst *bool) error {
		v, present := m[key]
		if !present || v == nil {
			return nil
		}
		b, ok := v.(bool)
		if !ok {
			return fmt.Errorf("%s must be true or false", key)
		}
		*dst = b
		return nil
	}
	readID := func(fields map[string]any, key string, dst *string) error {
		v, present := fields[key]
		if !present || v == nil {
			return nil
		}
		s, ok := v.(string)
		if !ok || len(strings.TrimSpace(s)) > 64 {
			return fmt.Errorf("%s is invalid", key)
		}
		*dst = strings.TrimSpace(s)
		return nil
	}
	for key, dst := range map[string]*bool{"enabled": &out.Enabled, "notify_assignee": &out.NotifyAssignee,
		"also_group": &out.AlsoGroup, "include_handover": &out.IncludeHandover,
		"auto_deadline": &out.AutoDeadline} {
		if err := readBool(key, dst); err != nil {
			return out, err
		}
	}
	if err := readID(m, "default_group_id", &out.DefaultGroupID); err != nil {
		return out, err
	}
	if err := readID(m, "default_personal_zalo_group_id", &out.DefaultPersonalZaloGroupID); err != nil {
		return out, err
	}
	if out.DefaultGroupID != "" && out.DefaultPersonalZaloGroupID != "" {
		return out, errors.New("choose one default internal work group")
	}
	if err := readID(m, "default_staff_id", &out.DefaultStaffID); err != nil {
		return out, err
	}
	if v, present := m["streams"]; present && v != nil {
		list, ok := v.([]interface{})
		if !ok {
			return out, errors.New("streams must be a list")
		}
		if len(list) > MaxInternalWorkStreams {
			return out, fmt.Errorf("at most %d streams", MaxInternalWorkStreams)
		}
		seen := map[string]bool{}
		for _, item := range list {
			sm, ok := item.(map[string]interface{})
			if !ok {
				return out, errors.New("each stream must be an object")
			}
			str := func(key string) string {
				s, _ := sm[key].(string)
				return strings.TrimSpace(s)
			}
			st := InternalWorkStream{Key: str("key"), Name: str("name"), Description: str("description"),
				StaffID: str("staff_id")}
			if st.Name == "" {
				continue
			}
			if err := readID(sm, "group_id", &st.GroupID); err != nil {
				return out, err
			}
			if err := readID(sm, "personal_zalo_group_id", &st.PersonalZaloGroupID); err != nil {
				return out, err
			}
			if st.GroupID != "" && st.PersonalZaloGroupID != "" {
				return out, fmt.Errorf("choose one group for stream %q", st.Name)
			}
			if !internalWorkStreamKey.MatchString(st.Key) || seen[st.Key] {
				return out, fmt.Errorf("stream %q has an invalid key", st.Name)
			}
			if utf8.RuneCountInString(st.Name) > 60 || utf8.RuneCountInString(st.Description) > 400 ||
				len(st.StaffID) > 64 {
				return out, fmt.Errorf("stream %q is too long", st.Name)
			}
			seen[st.Key] = true
			out.Streams = append(out.Streams, st)
		}
	}
	return out, nil
}

// internalWorkAlertsFor returns the channel's setting when new work should be
// announced: alerts are on and, for work the bot handed over (the handover
// alert already reached staff), the channel asked for those too.
func internalWorkAlertsFor(ctx context.Context, tenantID, channelID string, handover bool) (models.Channel, InternalWorkAlertSettings, bool) {
	var channel models.Channel
	if db.DB == nil || tenantID == "" || channelID == "" {
		return channel, InternalWorkAlertSettings{}, false
	}
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", channelID, tenantID).Take(&channel).Error; err != nil {
		return channel, InternalWorkAlertSettings{}, false
	}
	settings := ParseInternalWorkAlertSettings(channel.Metadata)
	if !settings.Enabled || (handover && !settings.IncludeHandover) {
		return channel, settings, false
	}
	return channel, settings, true
}

// announceNewInternalWork is called for every work item TrackInternalWork
// creates; tests replace it. The channel check runs before the turn goes on,
// the delivery after.
var announceNewInternalWork = func(ctx context.Context, work models.CustomerCase, handover bool) {
	channel, settings, ok := internalWorkAlertsFor(ctx, work.TenantID, work.ChannelID, handover)
	if !ok {
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), internalWorkAlertTimeout)
		defer cancel()
		NotifyNewInternalWork(bg, channel, settings, work)
	}()
}

// announceInternalWorkNote is announceNewInternalWork for a message the model
// put on an open work by itself: same setting, also after the turn goes on.
var announceInternalWorkNote = func(ctx context.Context, turn InternalWorkTurn, result casework.Result) {
	channel, settings, ok := internalWorkAlertsFor(ctx, turn.TenantID, turn.ChannelID, false)
	if !ok || !internalWorkNoteNeedsAlert(ctx, turn) {
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), internalWorkAlertTimeout)
		defer cancel()
		NotifyInternalWorkFollowup(bg, channel, settings, result)
	}()
}

// internalWorkNoteNeedsAlert keeps staff who talk among themselves from being
// alerted about their own chat, unless the message tags someone.
func internalWorkNoteNeedsAlert(ctx context.Context, turn InternalWorkTurn) bool {
	if len(usableInternalWorkMentions(turn)) > 0 {
		return true
	}
	sender := []casework.AssigneeCandidate{{ZaloID: turn.SenderID, Name: turn.ReporterName}}
	staff, err := verifyInternalWorkStaff(ctx, turn.TenantID, turn.ChannelID, turn.Source, sender)
	return err != nil || len(staff) == 0
}

// internalWorkAlertTarget is one person or group to tell.
type internalWorkAlertTarget struct {
	Kind                string // assignee | staff | group
	StaffID             string // zalo_whitelist.id (assignee, staff)
	UserID              string // CQA user of the assignee, when the whitelist row is unknown
	AssigneeZaloID      string // sender ID from a tag, verified again before delivery
	GroupID             string // CRM group ID
	PersonalZaloGroupID string // raw group ID on the personal account
}

// planInternalWorkAlert lists who to tell, best first, for a work item in
// stream (nil: no stream). The first person target that can be reached is
// used; the group is a fallback or an additional recipient.
func planInternalWorkAlert(s InternalWorkAlertSettings, stream *InternalWorkStream, work models.CustomerCase) (people []internalWorkAlertTarget, group internalWorkAlertTarget) {
	staffID, groupID, personalID := s.DefaultStaffID, s.DefaultGroupID, s.DefaultPersonalZaloGroupID
	if stream != nil && (stream.StaffID != "" || stream.GroupID != "" || stream.PersonalZaloGroupID != "") {
		staffID, groupID, personalID = stream.StaffID, stream.GroupID, stream.PersonalZaloGroupID
	}
	if s.NotifyAssignee && (work.AssigneeWhitelistID != "" || work.AssigneeID != "") {
		people = append(people, internalWorkAlertTarget{Kind: "assignee", StaffID: work.AssigneeWhitelistID, UserID: work.AssigneeID, AssigneeZaloID: work.AssigneeZaloID})
	}
	if staffID != "" {
		people = append(people, internalWorkAlertTarget{Kind: "staff", StaffID: staffID})
	}
	return people, internalWorkAlertTarget{Kind: "group", GroupID: groupID, PersonalZaloGroupID: personalID}
}

// NotifyNewInternalWork tells staff about a new internal work item. It
// claims the item first (last_alert_at), so a retried turn does not alert
// twice. Release it only after definite failure. An uncertain send may have
// reached the recipient and a retry can select a different stream.
func NotifyNewInternalWork(ctx context.Context, channel models.Channel, settings InternalWorkAlertSettings, work models.CustomerCase) bool {
	if db.DB == nil || work.ID == "" {
		return false
	}
	now := time.Now()
	claim := db.DB.WithContext(ctx).Model(&models.CustomerCase{}).
		Where("id = ? AND tenant_id = ? AND case_kind = ? AND last_alert_at IS NULL", work.ID, work.TenantID, "internal_work").
		Update("last_alert_at", now)
	if claim.Error != nil || claim.RowsAffected != 1 {
		return false
	}
	delivered, unconfirmed := deliverInternalWorkAlert(ctx, channel, settings, work)
	if !delivered && !unconfirmed {
		db.DB.WithContext(context.WithoutCancel(ctx)).Model(&models.CustomerCase{}).
			Where("id = ? AND tenant_id = ?", work.ID, work.TenantID).Update("last_alert_at", nil)
	}
	return delivered
}

// InternalWorkNotice renders the receipt and text of one committed case event.
func InternalWorkNotice(result casework.Result) string {
	ref := result.Work.DisplayRef()
	if result.Quiet || result.Event.ID == "" || result.Event.CaseID != result.Work.ID || ref == "" {
		return ""
	}
	// Only new work and new facts are announced; an automatic assignment from
	// a tag is visible in the work history.
	if result.Event.Kind != "opened" && result.Event.Kind != "followup" {
		return ""
	}
	heading := "Việc #" + ref
	if result.Event.Kind == "followup" {
		heading = "Cập nhật việc #" + ref
	}
	detail := strings.Join(strings.Fields(RedactPersonalZaloSecrets(result.Event.Text)), " ")
	if detail == "" {
		return heading
	}
	heading += " — "
	// A colleague's note is worth little without knowing who wrote it.
	if result.Event.Actor == "staff" && result.Event.ActorName != "" {
		heading += result.Event.ActorName + ": "
	}
	return heading + clipRunes(detail, 550)
}

// DeliverInternalWorkNotice records confirmed delivery against the event.
// The sender owns its transport's per-destination receipt and reservation.
func DeliverInternalWorkNotice(ctx context.Context, result casework.Result, send func() bool) bool {
	if db.DB == nil || InternalWorkNotice(result) == "" {
		return false
	}
	event := db.DB.WithContext(ctx).Model(&models.CustomerCaseEvent{}).
		Where("tenant_id = ? AND case_id = ? AND id = ?", result.Work.TenantID, result.Work.ID, result.Event.ID)
	var saved models.CustomerCaseEvent
	if err := event.Select("staff_notified").Take(&saved).Error; err != nil {
		log.Printf("[internal-work-alert] cannot read event %s: %v", result.Event.ID, err)
		return false
	}
	if saved.StaffNotified {
		return true
	}
	if !send() {
		return false
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := db.DB.WithContext(saveCtx).Model(&models.CustomerCaseEvent{}).
		Where("tenant_id = ? AND case_id = ? AND id = ?", result.Work.TenantID, result.Work.ID, result.Event.ID).
		Update("staff_notified", true).Error; err != nil {
		log.Printf("[internal-work-alert] cannot mark event %s delivered: %v", result.Event.ID, err)
	}
	return true
}

// WithInternalWorkNotice attaches a committed event to an existing handover
// destination without relying on the draft revision or case timestamps.
func (alert HandoverAlert) WithInternalWorkNotice(result casework.Result) HandoverAlert {
	alert.WorkRef = result.Work.DisplayRef()
	alert.WorkUpdate = result.Event.Kind == "followup"
	alert.WorkSummary = clipRunes(RedactPersonalZaloSecrets(result.Event.Text), 550)
	alert.DedupeKey = "work-event:" + result.Event.ID
	alert.trackWorkDelivery = true
	return alert
}

// NotifyInternalWorkFollowup routes a committed update to the configured work
// recipients, using the event rather than the ticket's new-work cooldown.
func NotifyInternalWorkFollowup(ctx context.Context, channel models.Channel, settings InternalWorkAlertSettings, result casework.Result) bool {
	if !settings.Enabled || result.Work.ChannelID != channel.ID || result.Work.TenantID != channel.TenantID {
		return false
	}
	return DeliverInternalWorkNotice(ctx, result, func() bool {
		delivered, _ := deliverInternalWorkAlert(ctx, channel, settings, result.Work, result)
		return delivered
	})
}

func deliverInternalWorkAlert(ctx context.Context, channel models.Channel, settings InternalWorkAlertSettings, work models.CustomerCase, updates ...casework.Result) (delivered, unconfirmed bool) {
	if channel.TenantID != work.TenantID || channel.ID != work.ChannelID {
		return false, false
	}
	var stream *InternalWorkStream
	if key := pickInternalWorkStream(ctx, work, settings.Streams); key != "" {
		if st, ok := settings.Stream(key); ok {
			stream = &st
		}
		if settings.AutoDeadline && len(updates) == 0 {
			saveInternalWorkStream(ctx, work, key) // Its reminders go the same way.
		}
	}
	people, group := planInternalWorkAlert(settings, stream, work)
	return sendInternalWorkToStaff(ctx, channel, work, internalWorkMessage{people: people, group: group, alsoGroup: settings.AlsoGroup,
		key: "internal_work:" + work.ID,
		body: func(_ models.Channel, dest internalWorkAlertTarget) string {
			return buildInternalWorkAlert(ctx, channel, work, stream, dest.Kind)
		}}, updates...)
}

// internalWorkMessage is one message about a work and who may receive it: the
// first person who can be reached, else the group (or both with alsoGroup).
type internalWorkMessage struct {
	people    []internalWorkAlertTarget
	group     internalWorkAlertTarget
	alsoGroup bool
	key       string // transport receipt of a message without a saved update
	body      func(target models.Channel, dest internalWorkAlertTarget) string
	// allowed, when set, is asked right before each attempt to send.
	allowed func(ctx context.Context) error
}

func sendInternalWorkToStaff(ctx context.Context, channel models.Channel, work models.CustomerCase, message internalWorkMessage, updates ...casework.Result) (delivered, unconfirmed bool) {
	people, group := message.people, message.group
	allowed := func() error {
		if message.allowed == nil {
			return nil
		}
		return message.allowed(ctx)
	}
	groupID := group.GroupID
	if group.PersonalZaloGroupID != "" {
		groupID = group.PersonalZaloGroupID
	}

	send := func(target models.Channel, recipient string, dest internalWorkAlertTarget) error {
		isGroup := dest.Kind == "group"
		deliver := func(body, deliveryKey string) error {
			if !isGroup && target.ID != channel.ID {
				if uid := workPeerOnChannel(ctx, channel, dest); uid != "" {
					target, recipient = channel, uid
				}
			}
			if err := allowed(); err != nil {
				return err
			}
			// Only work DMs can switch accounts. Both attempts share one receipt.
			if !isGroup && target.ChannelType == "zalo_oa" {
				oa, setupErr := aiFailureSenderFor(target)
				err := setupErr
				if setupErr == nil {
					observeWorkAlertMessages(oa, work, target.ID, recipient, false)
					err = oa.SendTextMessage(ctx, recipient, body)
				}
				recordInternalWorkAlertLog(ctx, work.TenantID, target.ChannelType, recipient, body, err)
				if err == nil {
					return nil
				}
				if setupErr == nil && !StaffMessageRejected(err) {
					return channels.ErrInternalWorkSendUnconfirmed
				}
				bot, uid := workPersonalBackup(ctx, channel.TenantID, dest)
				if uid == "" {
					return err
				}
				target, recipient = bot, uid
				if err := allowed(); err != nil {
					return err
				}
			}
			if isGroup {
				err := sendInternalWorkGroupAlert(ctx, work, target, recipient, deliveryKey, body)
				recordInternalWorkAlertLog(ctx, work.TenantID, target.ChannelType, recipient, body, err)
				return err
			}
			messageID, err := sendPersonalInternalWorkDM(ctx, target, recipient, deliveryKey, body)
			recordInternalWorkAlertLog(ctx, work.TenantID, target.ChannelType, recipient, body, err)
			if err == nil {
				linkWorkAlertMessage(ctx, work, target.ID, recipient, false, messageID)
			}
			return err
		}
		if len(updates) == 0 {
			return deliver(message.body(target, dest), message.key)
		}
		result := updates[0]
		body := InternalWorkNotice(result)
		key := "internal_work_followup:" + zaloWorkDigest(work.TenantID, result.Event.ID, target.ID, fmt.Sprint(isGroup), recipient)
		if !isGroup && db.RedisClient != nil {
			// Honor unexpired receipts from the previous sender before switching
			// to an employee-scoped key that survives address changes.
			state, err := db.RedisClient.Get(ctx, key).Result()
			if err == nil && state == "confirmed" {
				return nil
			}
			if !errors.Is(err, redis.Nil) {
				return channels.ErrInternalWorkSendUnconfirmed
			}
			employee := dest.StaffID
			if dest.Kind == "assignee" {
				employee = firstNonEmpty(work.AssigneeID, work.AssigneeWhitelistID)
			}
			key = "internal_work_followup:" + zaloWorkDigest(work.TenantID, result.Event.ID, "dm", employee)
		}
		// A pending or uncertain receipt must not redirect this update to
		// another employee or the fallback group on replay.
		sendErr := channels.ErrInternalWorkSendUnconfirmed
		if deliverUnansweredHandover(ctx, db.RedisClient, key, func() error {
			sendErr = deliver(body, key)
			return sendErr
		}) {
			return nil
		}
		return sendErr
	}
	var attempted internalWorkAlertTarget
	for _, person := range people {
		target, ok := workAlertEmployee(ctx, channel.TenantID, person)
		if !ok {
			log.Printf("[internal-work-alert] work %s: cannot verify %s identity", work.ID, person.Kind)
			continue
		}
		if (target.StaffID != "" && attempted.StaffID == target.StaffID) || (target.UserID != "" && attempted.UserID == target.UserID) {
			continue
		}
		sender, recipient, err := resolveWorkAlertStaff(ctx, channel, target)
		if err != nil {
			if uid := workPeerOnChannel(ctx, channel, target); uid != "" {
				sender, recipient, err = channel, uid, nil
			}
		}
		if err != nil {
			log.Printf("[internal-work-alert] work %s: %s not reachable: %v", work.ID, target.Kind, err)
			continue
		}
		attempted = target
		err = send(sender, recipient, target)
		if errors.Is(err, channels.ErrInternalWorkSendUnconfirmed) {
			return false, true
		}
		if err == nil {
			delivered = true
			break
		}
	}
	if groupID != "" && (!delivered || message.alsoGroup) {
		// When a saved update is meant to reach both destinations, keep it
		// pending until the group is also covered. The person's receipt is
		// checked separately on retry.
		if len(updates) != 0 {
			delivered = false
		}
		sourceGroupID := work.ZaloGroupID
		if sourceGroupID == "" && work.SubjectType == "group" {
			sourceGroupID = work.SubjectID
		}
		target, recipient, err := ResolveInternalAlertGroup(ctx, channel, group.GroupID, group.PersonalZaloGroupID, sourceGroupID, nil)
		if err != nil {
			log.Printf("[internal-work-alert] work %s: group %s not usable: %v", work.ID, groupID, err)
			recordInternalWorkAlertLog(ctx, work.TenantID, "zalo", groupID, "", err)
		} else {
			groupErr := send(target, recipient.ID, group)
			delivered = delivered || groupErr == nil
			unconfirmed = errors.Is(groupErr, personalzaloalerts.ErrUnconfirmed) || errors.Is(groupErr, channels.ErrInternalWorkSendUnconfirmed)
		}
	}
	if !delivered && len(people) == 0 && groupID == "" {
		log.Printf("[internal-work-alert] channel %s: work %s has no assignee and no one is set to receive it", channel.ID, work.ID)
	}
	return delivered, unconfirmed
}

// StaffMessageRejected reports whether err says a message to staff surely did
// not arrive: Zalo refused it, or the channel cannot send. Any other error may
// hide a message that did.
func StaffMessageRejected(err error) bool {
	if err == nil || errors.Is(err, channels.ErrPartiallySent) || errors.Is(err, channels.ErrInternalWorkSendUnconfirmed) {
		return false
	}
	var rejection *channels.ZaloAPIError
	return errors.As(err, &rejection) || errors.Is(err, channels.ErrZaloReauthRequired) || errors.Is(err, channels.ErrInternalWorkUnavailable)
}

func workAlertEmployee(ctx context.Context, tenantID string, person internalWorkAlertTarget) (internalWorkAlertTarget, bool) {
	if person.StaffID == "" {
		return person, person.UserID != ""
	}
	var staff models.ZaloWhitelist
	err := db.DB.WithContext(ctx).Select("user_id").Where("tenant_id = ? AND id = ? AND status = ? AND TRIM(zalo_user_id) <> ''",
		tenantID, person.StaffID, "active").Take(&staff).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && person.Kind == "assignee" && person.UserID != "" {
		// A removed whitelist entry may still have a current CQA user binding.
		person.StaffID = ""
		return person, true
	}
	if err != nil || (person.UserID != "" && staff.UserID != "" && person.UserID != staff.UserID) {
		return person, false
	}
	person.UserID = firstNonEmpty(staff.UserID, person.UserID)
	return person, true
}

// Resolve the same employee on another account without reusing a Zalo UID.
func workPeerOnChannel(ctx context.Context, ch models.Channel, person internalWorkAlertTarget) string {
	if person.UserID != "" {
		peer, err := casework.ResolveManagedWorkDeliveryTarget(ctx, ch.TenantID, ch.ID, person.UserID)
		if err != nil || peer.AccountExternalID != ch.ExternalID || peer.ChannelType != ch.ChannelType {
			return ""
		}
		return peer.RecipientID
	}
	// An employee without a CQA login can still have an explicitly verified
	// link from this personal account to the exact whitelist row.
	if person.StaffID == "" || ch.ChannelType != "personal_zalo_import" {
		return ""
	}
	tx := db.DB.WithContext(ctx)
	var current models.Channel
	if err := tx.Where("tenant_id = ? AND id = ? AND channel_type = ? AND external_id = ?", ch.TenantID, ch.ID, ch.ChannelType, ch.ExternalID).
		Take(&current).Error; err != nil || !casework.ManagedWorkDeliveryChannelEligible(current) {
		return ""
	}
	var link models.PersonalZaloIdentityLink
	if err := tx.Where("tenant_id = ? AND channel_id = ? AND account_external_id = ? AND kind = ? AND target_id = ?",
		ch.TenantID, ch.ID, ch.ExternalID, "staff", person.StaffID).
		Where("verified_at IS NOT NULL AND sender_id IS NOT NULL").Take(&link).Error; err != nil || link.SenderID == nil {
		return ""
	}
	uid := *link.SenderID
	verified, err := casework.VerifiedMentionAssignee(tx, ch.TenantID, ch.ID, uid, "")
	if err != nil || verified.AssigneeWhitelistID != person.StaffID || !personalzaloalerts.ApprovedPeer(ctx, ch, uid) {
		return ""
	}
	return uid
}

func workPersonalBackup(ctx context.Context, tenantID string, person internalWorkAlertTarget) (models.Channel, string) {
	if current, ok := workAlertEmployee(ctx, tenantID, person); !ok || current != person {
		return models.Channel{}, ""
	}
	var bots []models.Channel
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_type = ? AND is_active = ? AND personal_zalo_auto_reply_enabled = ?",
		tenantID, "personal_zalo_import", true, true).Find(&bots).Error; err != nil {
		return models.Channel{}, ""
	}
	var selected models.Channel
	var recipient string
	for _, bot := range bots {
		if !casework.ManagedWorkDeliveryChannelEligible(bot) {
			continue
		}
		if uid := workPeerOnChannel(ctx, bot, person); uid != "" {
			if recipient != "" {
				return models.Channel{}, "" // No unique chatbot for this employee.
			}
			selected, recipient = bot, uid
		}
	}
	return selected, recipient
}

// Only the transport varies by account. Both use the same routing, message
// template, delivery claims and follow-up receipts.
func sendInternalWorkAlert(ctx context.Context, target models.Channel, recipient string, isGroup bool, deliveryKey, body string) error {
	if target.ChannelType == "zalo_oa" {
		return sendAIFailureZalo(ctx, target, recipient, isGroup, body)
	}
	if !isGroup {
		_, err := sendPersonalInternalWorkDM(ctx, target, recipient, deliveryKey, body)
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	return personalzaloalerts.SendGroupNotice(ctx, cfg, target, recipient, deliveryKey, body)
}

// sendInternalWorkGroupAlert posts to a group and links the message to work, so
// staff there can reply to it.
func sendInternalWorkGroupAlert(ctx context.Context, work models.CustomerCase, target models.Channel, groupID, deliveryKey, body string) error {
	if target.ChannelType == "zalo_oa" {
		oa, err := aiFailureSenderFor(target)
		if err != nil {
			return err
		}
		observeWorkAlertMessages(oa, work, target.ID, groupID, true)
		return oa.SendGroupMessage(ctx, groupID, body)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	messageID, err := personalzaloalerts.SendTrackedGroupNotice(ctx, cfg, target, groupID, deliveryKey, body)
	if err == nil && messageID != "" {
		linkWorkAlertMessage(ctx, work, target.ID, groupID, true, messageID)
	}
	return err
}

func sendPersonalInternalWorkDM(ctx context.Context, target models.Channel, recipient, deliveryKey, body string) (messageID string, err error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	return channels.SendPersonalZaloInternalWork(ctx, cfg, target, channels.PersonalZaloInternalWorkMessage{
		RecipientID: recipient, DeliveryID: "work-" + zaloWorkDigest(deliveryKey, target.ID, recipient), Text: body,
	})
}

// A personal whitelist ID is scoped to its own sending account. Preserve
// existing OA recipients and the OA mapping for assignees without a local DM.
func resolveWorkAlertStaff(ctx context.Context, source models.Channel, target internalWorkAlertTarget) (models.Channel, string, error) {
	if target.Kind == "staff" && target.StaffID != "" {
		account, uid, _, err := ResolveZaloStaffRecipientChannel(ctx, source.TenantID, ZaloStaffRecipient{Kind: "staff", ID: target.StaffID})
		return account, uid, err
	}
	preferOA := ""
	if source.ChannelType == "zalo_oa" {
		preferOA = source.ID
	} else if source.ChannelType == "personal_zalo_import" && target.StaffID != "" && personalWorkZaloID.MatchString(source.ExternalID) {
		// The whitelist row may belong to an OA. A verified link on this
		// account lets us reach the tagged assignee using their local ID.
		if id := target.AssigneeZaloID; personalWorkZaloID.MatchString(id) && id != source.ExternalID {
			var active models.Channel
			tx := db.DB.WithContext(ctx)
			if err := tx.Where("tenant_id = ? AND id = ? AND channel_type = ? AND external_id = ? AND is_active = ?",
				source.TenantID, source.ID, source.ChannelType, source.ExternalID, true).Take(&active).Error; err == nil {
				verified, err := casework.VerifiedMentionAssignee(tx, source.TenantID, source.ID, id, "")
				if err == nil && verified.AssigneeWhitelistID == target.StaffID && verified.AssigneeZaloID == id && personalzaloalerts.ApprovedPeer(ctx, active, id) {
					return active, id, nil
				}
			}
		}
		account, recipient, _, err := ResolveZaloStaffRecipientChannel(ctx, source.TenantID, ZaloStaffRecipient{Kind: "staff", ID: target.StaffID})
		if err == nil && account.ChannelType == "personal_zalo_import" && account.ID == source.ID && account.ExternalID == source.ExternalID &&
			personalWorkZaloID.MatchString(recipient) && (target.AssigneeZaloID == "" || target.AssigneeZaloID == recipient) {
			return account, recipient, nil
		}
	}
	return resolveInternalWorkStaff(ctx, source.TenantID, preferOA, target)
}

var personalWorkZaloID = regexp.MustCompile(`^[0-9]{1,64}$`)

// resolveInternalWorkStaff finds the Zalo OA and the OA-scoped user id that
// reach one employee. A whitelist row without an OA uses the work's OA, or the
// tenant's only active OA. An assignee known only on a personal Zalo account
// (or only as a CQA user) is reached through their OA whitelist entry of the
// same CQA user.
func resolveInternalWorkStaff(ctx context.Context, tenantID, preferOA string, target internalWorkAlertTarget) (models.Channel, string, error) {
	userID := strings.TrimSpace(target.UserID)
	if target.StaffID != "" {
		var staff models.ZaloWhitelist
		err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ? AND status = ?", tenantID, target.StaffID, "active").
			Where("COALESCE(TRIM(zalo_user_id), '') <> ''").Take(&staff).Error
		if err == nil {
			if oa, recipient, err := reachWhitelistStaff(ctx, tenantID, preferOA, staff); err == nil {
				return oa, recipient, nil
			}
			if userID == "" {
				userID = strings.TrimSpace(staff.UserID)
			}
		}
		if target.Kind != "assignee" || userID == "" {
			return models.Channel{}, "", errors.New("employee is not an active Zalo whitelist entry of an active OA")
		}
	}
	if userID == "" {
		return models.Channel{}, "", errors.New("no employee")
	}
	var rows []models.ZaloWhitelist
	if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND user_id = ? AND status = ?", tenantID, userID, "active").
		Where("COALESCE(TRIM(zalo_user_id), '') <> ''").
		Order(clause.Expr{SQL: "CASE WHEN channel_id = ? THEN 0 ELSE 1 END, updated_at DESC, id ASC", Vars: []any{preferOA}}).
		Limit(10).Find(&rows).Error; err != nil {
		return models.Channel{}, "", err
	}
	for _, staff := range rows {
		if oa, recipient, err := reachWhitelistStaff(ctx, tenantID, preferOA, staff); err == nil {
			return oa, recipient, nil
		}
	}
	return models.Channel{}, "", errors.New("the assignee has no active Zalo OA whitelist entry")
}

func reachWhitelistStaff(ctx context.Context, tenantID, preferOA string, staff models.ZaloWhitelist) (models.Channel, string, error) {
	oaID := strings.TrimSpace(staff.ChannelID)
	if oaID == "" {
		oaID = preferOA
	}
	oa, err := singleActiveOA(ctx, tenantID, oaID)
	if err != nil {
		return oa, "", err
	}
	return oa, strings.TrimSpace(staff.ZaloUserID), nil
}

func singleActiveOA(ctx context.Context, tenantID, oaID string) (models.Channel, error) {
	query := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_type = ? AND is_active = ?", tenantID, "zalo_oa", true)
	if oaID != "" {
		query = query.Where("id = ?", oaID)
	}
	var oas []models.Channel
	if err := query.Limit(2).Find(&oas).Error; err != nil || len(oas) != 1 {
		return models.Channel{}, errors.New("must resolve to one active Zalo OA")
	}
	return oas[0], nil
}

// pickInternalWorkStream returns the stream key for a work item: the only
// stream, or the AI's choice among several ("" when none fits or it fails).
var pickInternalWorkStream = func(ctx context.Context, work models.CustomerCase, streams []InternalWorkStream) string {
	switch len(streams) {
	case 0:
		return ""
	case 1:
		return streams[0].Key
	}
	provider, err := ResolveTaskClient(work.TenantID, PromptInternalWorkStream)
	if err != nil || provider.Client == nil {
		log.Printf("[internal-work-alert] stream model unavailable: %v", err)
		return ""
	}
	_, detail := splitRelatedWork(work.Detail)
	var input strings.Builder
	fmt.Fprintf(&input, "<viec>\nTên việc: %s\nChi tiết: %s\nTrích tin nhắn: %s\n</viec>\n<luong>\n",
		UntrustedText(work.Title), UntrustedText(zaloHandoverPhrase(detail, 800)), UntrustedText(zaloHandoverPhrase(work.Evidence, 300)))
	for _, st := range streams {
		fmt.Fprintf(&input, "%s: %s", st.Key, UntrustedText(st.Name))
		if d := UntrustedText(st.Description); d != "" {
			fmt.Fprintf(&input, " — %s", d)
		}
		input.WriteString("\n")
	}
	input.WriteString("</luong>")
	modelCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	response, err := provider.Client.AnalyzeChat(modelCtx, BuildTaskPrompt(work.TenantID, PromptInternalWorkStream, nil), input.String())
	RecordAITask(ctx, work.TenantID, PromptInternalWorkStream, provider, response, err)
	if err != nil {
		ReportAIFailure(ctx, AIFailure{TenantID: work.TenantID, ChannelID: work.ChannelID, Task: PromptInternalWorkStream, Err: err})
		return ""
	}
	return parseInternalWorkStream(response.Content, streams)
}

func parseInternalWorkStream(raw string, streams []InternalWorkStream) string {
	var out struct {
		Stream string `json:"stream"`
	}
	if json.Unmarshal([]byte(extractJSONObject(raw)), &out) != nil {
		return ""
	}
	key := strings.TrimSpace(out.Stream)
	for _, st := range streams {
		if st.Key == key {
			return key
		}
	}
	return ""
}

// buildInternalWorkAlert fills the AI Engine message template. kind says
// who the message reaches (assignee, staff, group).
func buildInternalWorkAlert(ctx context.Context, channel models.Channel, work models.CustomerCase, stream *InternalWorkStream, kind string) string {
	loc, err := time.LoadLocation(tenantTimezone(work.TenantID))
	if err != nil || loc == nil {
		loc = time.Local
	}
	source := "Chat riêng"
	if work.SubjectType == "group" {
		source = "Nhóm Zalo"
		var group models.CRMGroup
		if db.DB != nil && db.DB.WithContext(ctx).Select("name").
			Where("tenant_id = ? AND zalo_group_id = ?", work.TenantID, work.ZaloGroupID).Take(&group).Error == nil &&
			strings.TrimSpace(group.Name) != "" {
			source = "Nhóm " + strings.TrimSpace(group.Name)
		}
	}
	streamName := ""
	if stream != nil {
		streamName = stream.Name
	}
	return renderInternalWorkAlert(TaskPromptText(work.TenantID, PromptInternalWorkAlert), work, channel.Name, source, streamName, kind, time.Now().In(loc))
}

// renderInternalWorkAlert fills the message template. Pure for unit tests.
func renderInternalWorkAlert(template string, work models.CustomerCase, channelName, source, streamName, kind string, at time.Time) string {
	ref := work.DisplayRef()
	if ref == "" {
		ref = work.ID[:min(8, len(work.ID))]
	}
	vars := map[string]string{
		"ma_viec":         ref,
		"luong":           streamName,
		"tieu_de":         clipRunes(work.Title, 250),
		"chi_tiet":        clipRunes(work.Detail, 800),
		"nguoi_phu_trach": strings.TrimSpace(work.AssigneeName),
		"nguon":           source,
		"nguoi_nhan":      strings.TrimSpace(work.ReporterName),
		"kenh":            strings.TrimSpace(channelName),
		"gio":             at.Format("15:04 02/01/2006"),
	}
	hasAssignee := work.AssigneeName != "" || work.AssigneeID != "" || work.AssigneeWhitelistID != ""
	show := map[string]bool{
		"neu_luong":          streamName != "",
		"neu_chi_tiet":       strings.TrimSpace(work.Detail) != "" && strings.TrimSpace(work.Detail) != strings.TrimSpace(work.Title),
		"neu_phu_trach":      hasAssignee && vars["nguoi_phu_trach"] != "",
		"neu_chua_phu_trach": !hasAssignee,
		"neu_giao_ban":       kind == "assignee",
		"neu_nguoi_nhan":     vars["nguoi_nhan"] != "",
	}
	return strings.TrimSpace(FillMessageTemplate(template, vars, show))
}

func clipRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func recordInternalWorkAlertLog(ctx context.Context, tenantID, channelType, recipient, body string, sendErr error) {
	if db.DB == nil {
		return
	}
	now := time.Now()
	entry := models.NotificationLog{
		ID: uuid.NewString(), TenantID: tenantID, ChannelType: channelType, Source: internalWorkAlertSource,
		Recipient: recipient, Subject: internalWorkAlertSubject, Body: body, Status: "sent", SentAt: now, CreatedAt: now,
	}
	if sendErr != nil {
		entry.Status, entry.ErrorMessage = "failed", sendErr.Error()
		log.Printf("[internal-work-alert] alert to %s failed: %v", recipient, sendErr)
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := db.DB.WithContext(logCtx).Create(&entry).Error; err != nil {
		log.Printf("[internal-work-alert] failed to write notification log: %v", err)
	}
}

// ValidateInternalWorkAlertTargets checks every group and employee of the
// setting can receive alerts under the merged channel settings.
func ValidateInternalWorkAlertTargets(ctx context.Context, channel models.Channel, s InternalWorkAlertSettings, pending map[string]any) error {
	checkGroup := func(label, id, personalID string) error {
		if id == "" && personalID == "" {
			return nil
		}
		if _, _, err := ResolveInternalAlertGroup(ctx, channel, id, personalID, "", pending); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		return nil
	}
	checkStaff := func(label, id string) error {
		if id == "" {
			return nil
		}
		if _, _, err := resolveWorkAlertStaff(ctx, channel, internalWorkAlertTarget{Kind: "staff", StaffID: id}); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		return nil
	}
	if err := checkGroup("default group", s.DefaultGroupID, s.DefaultPersonalZaloGroupID); err != nil {
		return err
	}
	if err := checkStaff("default employee", s.DefaultStaffID); err != nil {
		return err
	}
	for _, st := range s.Streams {
		if err := checkGroup(st.Name, st.GroupID, st.PersonalZaloGroupID); err != nil {
			return err
		}
		if err := checkStaff(st.Name, st.StaffID); err != nil {
			return err
		}
	}
	return nil
}
