package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"gorm.io/gorm"
)

// Opening a conversation waits at most this long for photos CQA has not stored.
const conversationMentionPhotoBudget = 1500 * time.Millisecond

// conversationMention is one person tagged in a message. Tag is the text as
// written, so the screen can find it. Name is set only for a linked person.
type conversationMention struct {
	Tag       string `json:"tag"`
	Name      string `json:"name,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

type mentionRef struct {
	UserID string `json:"user_id"`
	Tag    string `json:"tag"`
}

// conversationMessageMentions lists the people tagged in each message of a
// personal Zalo group, in reading order.
func conversationMessageMentions(ctx context.Context, database *gorm.DB, conversation models.Conversation, messages []models.Message) (map[string][]conversationMention, error) {
	groupID, isGroup := strings.CutPrefix(conversation.ExternalConversationID, "group:")
	if !isGroup || !slices.ContainsFunc(messages, func(m models.Message) bool { return strings.Contains(m.Content, "@") }) {
		return nil, nil
	}
	var channel models.Channel
	if err := database.Select("id", "tenant_id", "channel_type", "external_id", "metadata").
		Where("id = ? AND tenant_id = ?", conversation.ChannelID, conversation.TenantID).Take(&channel).Error; err != nil {
		return nil, err
	}
	// Zalo IDs only mean something within the account that saw them.
	account := parseConversationMetadata(conversation.Metadata).AccountExternalID
	if channel.ChannelType != "personal_zalo_import" || (account != "" && account != channel.ExternalID) {
		return nil, nil
	}
	var roster []models.CRMGroupZaloMember
	if err := database.Select("sender_id", "name", "avatar").
		Where("channel_id = ? AND account_external_id = ? AND zalo_group_id = ?", channel.ID, channel.ExternalID, groupID).
		Find(&roster).Error; err != nil {
		return nil, err
	}

	refs := conversationMentionRefs(messages, roster)
	ids := make([]string, 0)
	for _, tagged := range refs {
		for _, ref := range tagged {
			if !slices.Contains(ids, ref.UserID) {
				ids = append(ids, ref.UserID)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	people, err := loadMentionedPeople(database, channel, ids)
	if err != nil {
		return nil, err
	}
	for _, member := range roster {
		if person, tagged := people[member.SenderID]; tagged && person.AvatarURL == "" {
			person.AvatarURL = personalZaloMemberAvatar(member.Avatar)
			people[member.SenderID] = person
		}
	}
	loadMentionPhotos(ctx, channel, people)

	result := make(map[string][]conversationMention, len(refs))
	for messageID, tagged := range refs {
		for _, ref := range tagged {
			mention := people[ref.UserID]
			mention.Tag = ref.Tag
			result[messageID] = append(result[messageID], mention)
		}
	}
	return result, nil
}

// conversationMentionRefs reads the Zalo IDs the gateway stored with a message.
// Messages synced before it stored them are matched by name against the people
// known in this group.
func conversationMentionRefs(messages []models.Message, roster []models.CRMGroupZaloMember) map[string][]mentionRef {
	refs := make(map[string][]mentionRef)
	known := make(mentionNames)
	for _, member := range roster {
		known.add(member.Name, member.SenderID)
	}
	for _, message := range messages {
		if message.SenderType != "system" {
			known.add(message.SenderName, conversationMessageSenderID(message, true, ""))
		}
		if !strings.Contains(message.RawData, `"zalo_mentions"`) {
			continue
		}
		var raw struct {
			Mentions []mentionRef `json:"zalo_mentions"`
		}
		if json.Unmarshal([]byte(message.RawData), &raw) != nil {
			continue
		}
		for _, ref := range raw.Mentions {
			if name, tagged := strings.CutPrefix(ref.Tag, "@"); tagged && name != "" && personalZaloUIDPattern.MatchString(ref.UserID) {
				refs[message.ID] = append(refs[message.ID], ref)
				known.add(name, ref.UserID)
			}
		}
	}
	names := known.longestFirst()
	for _, message := range messages {
		if refs[message.ID] == nil && message.SenderType != "system" {
			if found := known.find(message.Content, names); len(found) > 0 {
				refs[message.ID] = found
			}
		}
	}
	return refs
}

// mentionNames maps a Zalo name to its owner, or to "" when people share it.
type mentionNames map[string]string

func (known mentionNames) add(name, userID string) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) < 2 || !personalZaloUIDPattern.MatchString(userID) {
		return
	}
	if owner, exists := known[name]; exists && owner != userID {
		userID = ""
	}
	known[name] = userID
}

func (known mentionNames) longestFirst() []string {
	names := make([]string, 0, len(known))
	for name := range known {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b))
	})
	return names
}

// find matches "@name" in text. A shared name stays plain text, and so does one
// that may be the start of a longer name ("Sales Admin" in "@Sales Admin 2", or
// a single word before a capital): no badge beats a wrong one.
func (known mentionNames) find(text string, names []string) []mentionRef {
	var found []mentionRef
	for offset := 0; ; {
		at := strings.IndexByte(text[offset:], '@')
		if at < 0 {
			return found
		}
		at += offset
		offset = at + 1
		if before, _ := utf8.DecodeLastRuneInString(text[:at]); unicode.IsLetter(before) || unicode.IsDigit(before) {
			continue
		}
		for _, name := range names {
			rest, matched := strings.CutPrefix(text[offset:], name)
			if next, _ := utf8.DecodeRuneInString(rest); !matched || unicode.IsLetter(next) || unicode.IsDigit(next) || unicode.IsMark(next) {
				continue
			}
			follow, _ := utf8.DecodeRuneInString(strings.TrimLeft(rest, " "))
			longer := strings.HasPrefix(rest, " ") && (unicode.IsDigit(follow) ||
				(!strings.Contains(name, " ") && (unicode.IsUpper(follow) || follow == '-')))
			if known[name] != "" && !longer {
				found = append(found, mentionRef{UserID: known[name], Tag: "@" + name})
				offset += len(name)
			}
			break
		}
	}
}

// loadMentionedPeople names linked people the way internal work names its
// assignee: the CQA user mapped to verified staff, then the staff or customer
// profile.
func loadMentionedPeople(database *gorm.DB, channel models.Channel, ids []string) (map[string]conversationMention, error) {
	identities, err := loadPersonalZaloCRMMemberIdentities(database, channel, ids)
	if err != nil {
		return nil, err
	}
	owners, err := db.ZaloAccountOwners(database, channel, ids...)
	if err != nil {
		return nil, err
	}
	var metadata struct {
		Assignees []engine.InternalWorkAssignee `json:"internal_work_assignees"`
	}
	if strings.TrimSpace(channel.Metadata) != "" {
		if err := json.Unmarshal([]byte(channel.Metadata), &metadata); err != nil {
			return nil, err
		}
	}
	userByZaloID := make(map[string]string)
	for id, userID := range owners {
		userByZaloID[id] = userID
	}
	for _, assignee := range metadata.Assignees {
		if assignee.UserID != "" && (identities[assignee.ZaloUserID].Role == personalZaloStaffIdentity || owners[assignee.ZaloUserID] != "") {
			userByZaloID[assignee.ZaloUserID] = assignee.UserID
		}
	}
	userNames := make(map[string]string)
	if len(userByZaloID) > 0 {
		userIDs := make([]string, 0, len(userByZaloID))
		for _, userID := range userByZaloID {
			userIDs = append(userIDs, userID)
		}
		var users []models.User
		if err := database.Select("users.id", "users.name").
			Joins("JOIN user_tenants ON user_tenants.user_id = users.id AND user_tenants.tenant_id = ?", channel.TenantID).
			Where("users.id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, err
		}
		for _, user := range users {
			userNames[user.ID] = strings.TrimSpace(user.Name)
		}
	}

	people := make(map[string]conversationMention, len(ids))
	for _, id := range ids {
		identity := identities[id]
		people[id] = conversationMention{
			Name:      cmp.Or(userNames[userByZaloID[id]], strings.TrimSpace(identity.Name)),
			AvatarURL: personalZaloMemberAvatar(identity.Avatar),
		}
	}
	return people, nil
}

// loadMentionPhotos asks the gateway for photos CQA has not stored. It keeps
// recent answers, so only the first look at a person can take time. Without it
// the badge shows initials.
func loadMentionPhotos(ctx context.Context, channel models.Channel, people map[string]conversationMention) {
	missing := make([]string, 0)
	for id, person := range people {
		if person.AvatarURL == "" {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return
	}
	cfg, err := config.Load()
	if err != nil || cfg.PersonalZaloGatewayBaseURL == "" {
		return
	}
	slices.Sort(missing)
	missing = missing[:min(len(missing), crmZaloProfileBatch)]
	ctx, cancel := context.WithTimeout(ctx, conversationMentionPhotoBudget)
	defer cancel()
	accounts, err := listPersonalZaloGatewayAccountsContext(ctx, cfg.PersonalZaloGatewayBaseURL)
	if err != nil {
		log.Printf("[messages] list Zalo accounts for tagged people: %v", personalZaloGatewayErrorCause(err))
		return
	}
	account := findPersonalZaloGatewayAccount(accounts, channel.TenantID, channel.ID)
	if account == nil || account.ID == "" || account.ZaloUID != channel.ExternalID {
		return
	}
	setPhoto := func(id, avatar string) {
		if person, tagged := people[id]; tagged && person.AvatarURL == "" {
			person.AvatarURL = personalZaloMemberAvatar(avatar)
			people[id] = person
		}
	}
	setPhoto(channel.ExternalID, account.AvatarURL)
	if len(missing) == 1 && people[missing[0]].AvatarURL != "" {
		return
	}
	profiles, err := readPersonalZaloProfiles(ctx, cfg.PersonalZaloGatewayBaseURL, account.ID, channel.ExternalID, missing)
	if err != nil {
		log.Printf("[messages] read photos of tagged people of channel %s: %v", channel.ID, personalZaloGatewayErrorCause(err))
		return
	}
	for _, profile := range profiles {
		setPhoto(profile.ID, profile.Avatar)
	}
}
