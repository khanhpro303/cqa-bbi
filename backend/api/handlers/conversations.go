package handlers

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/inbox"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
)

type conversationListFilters struct {
	ID          string
	ChannelID   string
	ChannelType string
	ThreadType  string
	Search      string
	Evaluation  string
	// OwnZaloOf leaves only the chats on this member's own Zalo.
	OwnZaloOf string
	// Group leaves only the Zalo groups of one kind (inboxGroupKinds): Among
	// holds their conversations.
	Group string
	Among []string
}

// inGroups fills Among for the kind of group that was asked for.
func (f conversationListFilters) inGroups(kinds map[string]string) conversationListFilters {
	f.Among = []string{}
	for id, kind := range kinds {
		if kind == f.Group {
			f.Among = append(f.Among, id)
		}
	}
	return f
}

func conversationListFiltersFromRequest(c *gin.Context) conversationListFilters {
	own := ""
	if c.Query("account") == inbox.AccountMine {
		own = middleware.GetUserID(c)
	}
	return conversationListFilters{
		OwnZaloOf:   own,
		ID:          c.Query("conversation_id"),
		ChannelID:   c.Query("channel_id"),
		ChannelType: c.Query("channel_type"),
		ThreadType:  c.Query("thread_type"),
		Search:      c.Query("search"),
		Evaluation:  c.Query("evaluation"),
		Group:       c.Query("group"),
	}
}

// conversationListQuery defines the shared scope and filters for both the list
// endpoint and the deep-link page lookup. Keeping these queries identical
// prevents a deep-link from calculating a page in one result set, then loading
// that page from a different (filtered) result set.
func conversationListQuery(database *gorm.DB, tenantID string, filters conversationListFilters) *gorm.DB {
	query := database.Where("conversations.tenant_id = ?", tenantID)

	if filters.ID != "" {
		query = query.Where("conversations.id = ?", filters.ID)
	}
	if filters.ChannelID != "" {
		query = query.Where("conversations.channel_id = ?", filters.ChannelID)
	}
	if filters.ChannelType != "" {
		query = query.Joins("JOIN channels ON channels.id = conversations.channel_id").
			Where("channels.channel_type = ?", filters.ChannelType)
	}
	if filters.OwnZaloOf != "" {
		query = query.Where("conversations.channel_id IN (?)", db.OwnZaloChannels(database, tenantID, filters.OwnZaloOf).Select("id"))
	}
	if filters.Group != "" {
		query = query.Where("conversations.id IN ?", filters.Among)
	}
	if filters.Search != "" {
		query = query.Where("conversations.customer_name LIKE ?", "%"+filters.Search+"%")
	}
	if filters.ThreadType == personalZaloThreadGroup {
		query = query.Where("conversations.external_conversation_id LIKE ?", "group:%")
	}

	if filters.Evaluation != "" {
		evalSubquery := "conversations.id IN (SELECT DISTINCT conversation_id FROM job_results WHERE tenant_id = ? AND result_type = 'conversation_evaluation')"
		switch filters.Evaluation {
		case "evaluated":
			query = query.Where(evalSubquery, tenantID)
		case "not_evaluated":
			query = query.Where("conversations.id NOT IN (SELECT DISTINCT conversation_id FROM job_results WHERE tenant_id = ? AND result_type = 'conversation_evaluation')", tenantID)
		case "PASS":
			query = query.Where("conversations.id IN (SELECT jr.conversation_id FROM job_results jr INNER JOIN (SELECT conversation_id, MAX(created_at) as mc FROM job_results WHERE tenant_id = ? AND result_type = 'conversation_evaluation' GROUP BY conversation_id) latest ON jr.conversation_id = latest.conversation_id AND jr.created_at = latest.mc WHERE jr.severity = 'PASS')", tenantID)
		case "FAIL":
			query = query.Where("conversations.id IN (SELECT jr.conversation_id FROM job_results jr INNER JOIN (SELECT conversation_id, MAX(created_at) as mc FROM job_results WHERE tenant_id = ? AND result_type = 'conversation_evaluation' GROUP BY conversation_id) latest ON jr.conversation_id = latest.conversation_id AND jr.created_at = latest.mc WHERE jr.severity = 'FAIL')", tenantID)
		}
	}

	return query
}

func ListConversations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "50"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 50
	}

	filters := conversationListFiltersFromRequest(c)
	view, err := openInbox(c.Request.Context(), tenantID, middleware.GetUserID(c))
	if err != nil {
		inboxFail(c, err)
		return
	}
	// Which group is of which kind, and how many of each hold something new.
	kinds, err := inboxGroupKinds(db.DB.WithContext(c.Request.Context()), tenantID)
	if err != nil {
		inboxFail(c, err)
		return
	}
	everywhere := filters
	everywhere.Group = ""
	filters = filters.inGroups(kinds)
	list := func(name string) *gorm.DB {
		return view.narrow(conversationListQuery(db.DB.WithContext(c.Request.Context()), tenantID, filters), name).Model(&models.Conversation{})
	}

	// The next part of the list goes on from the last row of the one before,
	// which stays right while new messages move conversations up.
	cursor := c.Query("cursor")
	if cursor == "" || c.Query("view") == "waiting" {
		// Colleagues are left out, except where their groups were asked for.
		answered, err := inboxAnswered(c.Request.Context(), tenantID, list("waiting"), filters.Group != inboxGroupInternal)
		if err != nil {
			inboxFail(c, err)
			return
		}
		if every := list; len(answered) > 0 {
			list = func(name string) *gorm.DB {
				if name != "waiting" {
					return every(name)
				}
				return every(name).Where("conversations.id NOT IN ?", answered)
			}
		}
	}
	query, counts := list(c.Query("view")), map[string]int64{}
	var total int64
	if cursor == "" {
		query = query.Offset((page - 1) * perPage)
		for _, name := range []string{"unread", "waiting"} {
			var n int64
			if err := list(name).Count(&n).Error; err != nil {
				inboxFail(c, err)
				return
			}
			counts[name] = n
		}
		var counted bool
		if total, counted = counts[c.Query("view")]; !counted {
			if err := list("").Count(&total).Error; err != nil {
				inboxFail(c, err)
				return
			}
		}
	} else {
		var ok bool
		if query, ok = afterInboxCursor(query, cursor); !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_cursor"})
			return
		}
	}

	var conversations []models.Conversation
	if err := query.Order("conversations.last_message_at DESC, conversations.id DESC").Limit(perPage + 1).Find(&conversations).Error; err != nil {
		inboxFail(c, err)
		return
	}
	next := ""
	if len(conversations) > perPage {
		conversations = conversations[:perPage]
		next = inboxCursor(conversations[perPage-1])
	}
	extras, err := view.rows(c.Request.Context(), tenantID, conversations)
	if err != nil {
		inboxFail(c, err)
		return
	}

	// Whether the page offers to show only the chats of their own Zalo.
	var ownZalo int64
	var groupUnread map[string]int
	if cursor == "" {
		if len(kinds) > 0 {
			var unread []string
			if err := view.narrow(conversationListQuery(db.DB.WithContext(c.Request.Context()), tenantID, everywhere), "unread").Model(&models.Conversation{}).
				Pluck("conversations.id", &unread).Error; err != nil {
				inboxFail(c, err)
				return
			}
			groupUnread = map[string]int{inboxGroupInternal: 0, inboxGroupCRM: 0, inboxGroupOther: 0}
			for _, id := range unread {
				if kind := kinds[id]; kind != "" {
					groupUnread[kind]++
				}
			}
		}
		if err := db.OwnZaloChannels(db.DB.WithContext(c.Request.Context()), tenantID, view.userID).Count(&ownZalo).Error; err != nil {
			inboxFail(c, err)
			return
		}
	}

	// Get channel info for each conversation
	channelMap := make(map[string]models.Channel)
	var channelIDs []string
	for _, conv := range conversations {
		if _, ok := channelMap[conv.ChannelID]; !ok {
			channelIDs = append(channelIDs, conv.ChannelID)
		}
	}
	if len(channelIDs) > 0 {
		var channels []models.Channel
		db.DB.Where("id IN ?", channelIDs).Find(&channels)
		for _, ch := range channels {
			channelMap[ch.ID] = ch
		}
	}
	accounts, err := inboxAccounts(c.Request.Context(), view.userID, channelMap)
	if err != nil {
		inboxFail(c, err)
		return
	}

	type ConvResponse struct {
		ID                string  `json:"id"`
		ChannelID         string  `json:"channel_id"`
		ChannelName       string  `json:"channel_name"`
		ChannelType       string  `json:"channel_type"`
		CustomerName      string  `json:"customer_name"`
		LastMessageAt     *string `json:"last_message_at"`
		MessageCount      int     `json:"message_count"`
		ThreadType        string  `json:"thread_type,omitempty"`
		GroupKind         string  `json:"group_kind,omitempty"`
		AccountExternalID string  `json:"account_external_id,omitempty"`
		OwnerUserID       string  `json:"owner_user_id,omitempty"`
		OwnerName         string  `json:"owner_name,omitempty"`
		OwnerEmail        string  `json:"owner_email,omitempty"`
		CreatedAt         string  `json:"created_at"`
		inboxAccount
		inboxRow
	}

	results := make([]ConvResponse, len(conversations))
	for i, conv := range conversations {
		var lastMsg *string
		if conv.LastMessageAt != nil {
			s := pkg.ToVN(*conv.LastMessageAt).Format("2006-01-02T15:04:05+07:00")
			lastMsg = &s
		}
		ch := channelMap[conv.ChannelID]
		meta := parseConversationMetadata(conv.Metadata)
		results[i] = ConvResponse{
			ID:                conv.ID,
			ChannelID:         conv.ChannelID,
			ChannelName:       ch.Name,
			ChannelType:       ch.ChannelType,
			CustomerName:      conv.CustomerName,
			LastMessageAt:     lastMsg,
			MessageCount:      conv.MessageCount,
			ThreadType:        meta.ThreadType,
			GroupKind:         kinds[conv.ID],
			AccountExternalID: meta.AccountExternalID,
			OwnerUserID:       meta.OwnerUserID,
			OwnerName:         meta.OwnerName,
			OwnerEmail:        meta.OwnerEmail,
			CreatedAt:         pkg.ToVN(conv.CreatedAt).Format("2006-01-02T15:04:05+07:00"),
			inboxAccount:      accounts[conv.ChannelID],
			inboxRow:          extras[conv.ID],
		}
	}

	answer := gin.H{"data": results, "page": page, "per_page": perPage, "next_cursor": next}
	if cursor == "" {
		answer["total"], answer["counts"], answer["own_zalo"] = total, counts, ownZalo > 0
		if groupUnread != nil {
			answer["group_unread"] = groupUnread
		}
	}
	c.JSON(http.StatusOK, answer)
}

func GetConversationMessages(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	conversationID := c.Param("conversationId")

	// Verify conversation belongs to tenant
	var conv models.Conversation
	if err := db.DB.Where("id = ? AND tenant_id = ?", conversationID, tenantID).First(&conv).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation_not_found"})
		return
	}

	var messages []models.Message
	query := db.DB.WithContext(c.Request.Context()).Where("conversation_id = ? AND tenant_id = ?", conversationID, tenantID)
	// The quality dashboard only needs a few evidence messages or one
	// transcript page. Never include raw provider payloads in those queries.
	ids, byID := c.GetQuery("message_ids")
	page, paged := c.GetQuery("transcript_page")
	const transcriptSize = 100
	limit, windowed := c.GetQuery("limit")
	windowed = windowed && !byID && !paged
	var window inboxWindow
	if byID || paged {
		query = query.Select("id, sender_type, sender_name, sender_external_id, content, content_type, sent_at, " + messageSenderUID)
		if byID {
			values := strings.Split(ids, ",")
			if paged || len(values) > 50 || ids == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_message_ids"})
				return
			}
			query = query.Where("id IN ?", values)
		} else {
			n, err := strconv.Atoi(page)
			if err != nil || n < 1 || n > 1000000 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_transcript_page"})
				return
			}
			query = query.Order("sent_at, id").Offset((n - 1) * transcriptSize).Limit(transcriptSize + 1)
		}
	} else {
		query = query.Order("sent_at ASC, created_at ASC, id ASC")
	}
	if windowed {
		n, err := strconv.Atoi(limit)
		if err != nil || n < 1 || n > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_limit"})
			return
		}
		var ok bool
		if window, ok, err = readInboxWindow(c, conv, n); err != nil {
			log.Printf("[messages] read a part: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "messages_query_failed"})
			return
		} else if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "message_not_found"})
			return
		}
		messages = window.messages
	} else if err := query.Find(&messages).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "messages_query_failed"})
		return
	}
	hasMore := paged && len(messages) > transcriptSize
	if hasMore {
		messages = messages[:transcriptSize]
	}
	senderAvatars, err := conversationMessageStaffAvatars(db.DB.WithContext(c.Request.Context()), conv, messages)
	if err != nil {
		log.Printf("[messages] staff avatar lookup failed: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
	}
	senders, keptAvatars := keptSenders(c.Request.Context(), conv, messages)
	var mentions map[string][]conversationMention
	var extras map[string]inboxMessage
	if !byID && !paged {
		if extras, err = inboxMessages(c.Request.Context(), conv, messages); err != nil {
			log.Printf("[messages] quoted messages lookup failed: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
		}
		mentions, err = conversationMessageMentions(c.Request.Context(), db.DB.WithContext(c.Request.Context()), conv, messages)
		if err != nil {
			log.Printf("[messages] tagged people lookup failed: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
		}
	}

	type MsgResponse struct {
		ID              string `json:"id"`
		SenderType      string `json:"sender_type"`
		SenderName      string `json:"sender_name"`
		SenderAvatarURL string `json:"sender_avatar_url,omitempty"`
		// SenderKey is the same for all messages of one person whose photo can
		// be asked for (GetConversationSenderAvatars).
		SenderKey   string `json:"sender_key,omitempty"`
		Content     string `json:"content"`
		ContentType string `json:"content_type"`
		Attachments string `json:"attachments"`
		SentAt      string `json:"sent_at"`

		Mentions []conversationMention `json:"mentions,omitempty"`
		*inboxMessage
	}

	results := make([]MsgResponse, len(messages))
	for i, msg := range messages {
		results[i] = MsgResponse{
			ID:              msg.ID,
			SenderType:      msg.SenderType,
			SenderName:      msg.SenderName,
			SenderAvatarURL: cmp.Or(senderAvatars[msg.ID], keptAvatars[msg.ID]),
			Content:         msg.Content,
			ContentType:     msg.ContentType,
			Attachments:     msg.Attachments,
			SentAt:          pkg.ToVN(msg.SentAt).Format("2006-01-02T15:04:05+07:00"),
			Mentions:        mentions[msg.ID],
		}
		if senderID := senders[msg.ID]; senderID != "" {
			results[i].SenderKey = conversationSenderKey(conv.ID, senderID)
		}
		if extra, ok := extras[msg.ID]; ok {
			results[i].inboxMessage = &extra
		}
	}

	response := gin.H{
		"conversation": gin.H{
			"id":                  conv.ID,
			"channel_id":          conv.ChannelID,
			"customer_name":       conv.CustomerName,
			"message_count":       conv.MessageCount,
			"thread_type":         parseConversationMetadata(conv.Metadata).ThreadType,
			"account_external_id": parseConversationMetadata(conv.Metadata).AccountExternalID,
			"owner_user_id":       parseConversationMetadata(conv.Metadata).OwnerUserID,
			"owner_name":          parseConversationMetadata(conv.Metadata).OwnerName,
			"owner_email":         parseConversationMetadata(conv.Metadata).OwnerEmail,
		},
		"messages": results,
	}
	if paged {
		response["has_more"] = hasMore
	}
	if windowed {
		response["has_before"], response["has_after"] = window.hasBefore, window.hasAfter
	}
	if !byID && !paged {
		response["send"] = inboxAbility(c.Request.Context(), requestPerson(c), conv)
		if waiting := []models.InboxOutgoing(nil); inboxSender != nil && (!windowed || window.latest) {
			if waiting, err = inboxSender.Waiting(c.Request.Context(), tenantID, conversationID); err != nil {
				log.Printf("[messages] messages being sent: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
			}
			response["outgoing"] = inboxOutgoingViews(waiting)
		}
	}
	if workID := strings.TrimSpace(c.Query("work_id")); workID != "" && !byID && !paged {
		if window.workIDs == nil {
			if window.workIDs, err = loadConversationWorkMessageIDs(c, db.DB.WithContext(c.Request.Context()), conv, workID, messages); err != nil {
				log.Printf("[messages] work sources lookup failed: tenant=%s conversation=%s err=%v", tenantID, conversationID, err)
			}
		}
		response["work_message_ids"] = window.workIDs
	}
	c.JSON(http.StatusOK, response)
}

func conversationMessageStaffAvatars(database *gorm.DB, conversation models.Conversation, messages []models.Message) (map[string]string, error) {
	if len(messages) == 0 {
		return nil, nil
	}
	var channel models.Channel
	if err := database.Select("id", "tenant_id", "channel_type", "external_id").
		Where("id = ? AND tenant_id = ?", conversation.ChannelID, conversation.TenantID).Take(&channel).Error; err != nil {
		return nil, err
	}
	if channel.ChannelType != "personal_zalo_import" && channel.ChannelType != "zalo_oa" {
		return nil, nil
	}
	personalZalo := channel.ChannelType == "personal_zalo_import"
	oaPeer := ""
	if personalZalo {
		accountExternalID := parseConversationMetadata(conversation.Metadata).AccountExternalID
		if accountExternalID != "" && accountExternalID != channel.ExternalID {
			return nil, nil
		}
	} else if conversation.ExternalConversationID == conversation.ExternalUserID {
		// The OA sync uses the peer's user_id as the key for direct conversations.
		oaPeer = conversation.ExternalUserID
	}

	senderByMessage := make(map[string]string)
	senderIDs := make([]string, 0)
	seen := make(map[string]struct{})
	for _, message := range messages {
		if message.SenderType == "system" {
			continue
		}
		senderID := conversationMessageSenderID(message, personalZalo, oaPeer)
		if senderID == "" || !personalZaloUIDPattern.MatchString(senderID) {
			continue
		}
		senderByMessage[message.ID] = senderID
		if _, exists := seen[senderID]; !exists {
			seen[senderID] = struct{}{}
			senderIDs = append(senderIDs, senderID)
		}
	}
	if len(senderIDs) == 0 {
		return nil, nil
	}

	avatarBySender, err := zaloStaffPhotos(database, channel, senderIDs)
	if err != nil {
		return nil, err
	}

	result := make(map[string]string)
	for messageID, senderID := range senderByMessage {
		if avatar := avatarBySender[senderID]; avatar != "" {
			result[messageID] = avatar
		}
	}
	return result, nil
}

// zaloStaffPhotos are the photos CQA has of the staff among the people of one
// Zalo channel, by their Zalo ID there.
func zaloStaffPhotos(database *gorm.DB, channel models.Channel, ids []string) (map[string]string, error) {
	photos := make(map[string]string)
	if channel.ChannelType == "personal_zalo_import" {
		identities, err := loadPersonalZaloCRMMemberIdentities(database, channel, ids)
		if err != nil {
			return nil, err
		}
		for id, identity := range identities {
			if identity.Role == personalZaloStaffIdentity {
				photos[id] = personalZaloMemberAvatar(identity.Avatar)
			}
		}
		return photos, nil
	}
	var staff []models.ZaloWhitelist
	if err := database.Select("zalo_user_id", "avatar").Where("tenant_id = ? AND channel_id = ? AND status = ? AND zalo_user_id IN ?",
		channel.TenantID, channel.ID, "active", ids).Find(&staff).Error; err != nil {
		return nil, err
	}
	for _, identity := range staff {
		photos[identity.ZaloUserID] = personalZaloMemberAvatar(identity.Avatar)
	}
	return photos, nil
}

func conversationMessageSenderID(message models.Message, personalZalo bool, oaPeer string) string {
	if senderID := strings.TrimSpace(message.SenderExternalID); senderID != "" {
		return senderID
	}
	if !personalZalo {
		if message.SenderType == "customer" {
			return oaPeer
		}
		return ""
	}
	if strings.TrimSpace(message.RawData) == "" {
		return ""
	}
	var raw struct {
		SenderUID string `json:"sender_uid"`
	}
	if err := json.Unmarshal([]byte(message.RawData), &raw); err != nil {
		return ""
	}
	return strings.TrimSpace(raw.SenderUID)
}

type conversationMetadataView struct {
	ThreadType        string
	AccountExternalID string
	OwnerUserID       string
	OwnerName         string
	OwnerEmail        string
}

func parseConversationMetadata(raw string) conversationMetadataView {
	if strings.TrimSpace(raw) == "" {
		return conversationMetadataView{}
	}

	var metadata map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		return conversationMetadataView{}
	}

	view := conversationMetadataView{
		ThreadType:        metadataString(metadata["thread_type"]),
		AccountExternalID: metadataString(metadata["account_external_id"]),
		OwnerUserID:       metadataString(metadata["owner_user_id"]),
		OwnerName:         metadataString(metadata["owner_name"]),
		OwnerEmail:        metadataString(metadata["owner_email"]),
	}
	if view.ThreadType == "" {
		view.ThreadType = "user"
	}
	return view
}

func metadataString(value interface{}) string {
	s, _ := value.(string)
	return s
}

// ListEvaluatedConversations returns a map of conversation_id -> verdict for all evaluated conversations.
func ListEvaluatedConversations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)

	type evalResult struct {
		ConversationID string
		Severity       string
	}
	var results []evalResult
	// Get latest evaluation per conversation (conversation_evaluation type, ordered by created_at desc)
	db.DB.Raw(`
		SELECT jr.conversation_id, jr.severity
		FROM job_results jr
		INNER JOIN (
			SELECT conversation_id, MAX(created_at) as max_created
			FROM job_results
			WHERE tenant_id = ? AND result_type = 'conversation_evaluation'
			GROUP BY conversation_id
		) latest ON jr.conversation_id = latest.conversation_id AND jr.created_at = latest.max_created
		WHERE jr.tenant_id = ? AND jr.result_type = 'conversation_evaluation'
	`, tenantID, tenantID).Scan(&results)

	evalMap := make(map[string]string)
	for _, r := range results {
		evalMap[r.ConversationID] = r.Severity
	}
	c.JSON(http.StatusOK, evalMap)
}

// GetConversationEvaluations returns ALL evaluation results for a conversation, grouped by job run.
func GetConversationEvaluations(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	convID := c.Param("conversationId")

	// Verify conversation belongs to tenant
	var conv models.Conversation
	if err := db.DB.Where("id = ? AND tenant_id = ?", convID, tenantID).First(&conv).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation_not_found"})
		return
	}

	// Get all results for this conversation
	var results []models.JobResult
	db.DB.Where("conversation_id = ? AND tenant_id = ?", convID, tenantID).
		Order("created_at DESC").Find(&results)

	if len(results) == 0 {
		c.JSON(http.StatusOK, gin.H{"has_evaluation": false, "groups": []interface{}{}})
		return
	}

	// Collect unique job_run_ids
	runIDSet := map[string]bool{}
	for _, r := range results {
		runIDSet[r.JobRunID] = true
	}
	var runIDs []string
	for id := range runIDSet {
		runIDs = append(runIDs, id)
	}

	// Fetch job_runs with job info
	type runInfo struct {
		RunID       string    `json:"run_id"`
		JobName     string    `json:"job_name"`
		JobType     string    `json:"job_type"`
		EvaluatedAt time.Time `json:"evaluated_at"`
	}
	var runs []runInfo
	db.DB.Model(&models.JobRun{}).
		Select("job_runs.id as run_id, jobs.name as job_name, jobs.job_type as job_type, job_runs.started_at as evaluated_at").
		Joins("LEFT JOIN jobs ON jobs.id = job_runs.job_id").
		Where("job_runs.id IN ?", runIDs).
		Order("job_runs.started_at DESC").
		Find(&runs)

	runMap := map[string]runInfo{}
	for _, r := range runs {
		runMap[r.RunID] = r
	}

	// Group results by job_run_id
	type evalGroup struct {
		JobRunID    string             `json:"job_run_id"`
		JobName     string             `json:"job_name"`
		JobType     string             `json:"job_type"`
		EvaluatedAt time.Time          `json:"evaluated_at"`
		Results     []models.JobResult `json:"results"`
	}
	groupMap := map[string]*evalGroup{}
	var groupOrder []string
	for _, r := range results {
		if _, ok := groupMap[r.JobRunID]; !ok {
			info := runMap[r.JobRunID]
			groupMap[r.JobRunID] = &evalGroup{
				JobRunID:    r.JobRunID,
				JobName:     info.JobName,
				JobType:     info.JobType,
				EvaluatedAt: info.EvaluatedAt,
			}
			groupOrder = append(groupOrder, r.JobRunID)
		}
		groupMap[r.JobRunID].Results = append(groupMap[r.JobRunID].Results, r)
	}

	var groups []evalGroup
	for _, id := range groupOrder {
		groups = append(groups, *groupMap[id])
	}

	c.JSON(http.StatusOK, gin.H{
		"has_evaluation": true,
		"groups":         groups,
	})
}

// GetConversationPage returns which page a conversation is on in the default sorted list.
func GetConversationPage(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	convID := c.Param("conversationId")
	perPage, _ := strconv.Atoi(c.DefaultQuery("per_page", "9"))
	if perPage < 1 || perPage > 100 {
		perPage = 9
	}

	// Find the target conversation
	var conv models.Conversation
	if err := db.DB.Where("id = ? AND tenant_id = ?", convID, tenantID).First(&conv).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "conversation_not_found"})
		return
	}

	// Count within the same scope as ListConversations, so deep links with a
	// channel/search/evaluation filter land on a page that exists in that list.
	var position int64
	filters := conversationListFiltersFromRequest(c)
	if filters.Group != "" {
		kinds, err := inboxGroupKinds(db.DB.WithContext(c.Request.Context()), tenantID)
		if err != nil {
			inboxFail(c, err)
			return
		}
		filters = filters.inGroups(kinds)
	}
	conversationListQuery(db.DB, tenantID, filters).
		Model(&models.Conversation{}).
		Where("tenant_id = ? AND last_message_at > ?", tenantID, conv.LastMessageAt).
		Count(&position)

	page := int(position)/perPage + 1

	c.JSON(http.StatusOK, gin.H{"page": page})
}

// ExportMessages exports conversations + messages as plain text or CSV within a date range.
// Query params: from, to (YYYY-MM-DD), format (txt|csv), channel_id, channel_type
func ExportMessages(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	format := c.DefaultQuery("format", "txt")

	// Parse date range
	fromStr := c.Query("from")
	toStr := c.Query("to")
	if fromStr == "" || toStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Cần chọn ngày bắt đầu (from) và ngày kết thúc (to)"})
		return
	}

	fromDate, err := time.Parse("2006-01-02", fromStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ngày bắt đầu không hợp lệ"})
		return
	}
	toDate, err := time.Parse("2006-01-02", toStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Ngày kết thúc không hợp lệ"})
		return
	}
	toDate = toDate.Add(24*time.Hour - time.Second) // include the whole end day

	// Query conversations in date range
	query := db.DB.Where("conversations.tenant_id = ? AND conversations.last_message_at >= ? AND conversations.last_message_at <= ?",
		tenantID, fromDate, toDate)

	if chID := c.Query("channel_id"); chID != "" {
		query = query.Where("conversations.channel_id = ?", chID)
	}
	if chType := c.Query("channel_type"); chType != "" {
		query = query.Joins("JOIN channels ON channels.id = conversations.channel_id").
			Where("channels.channel_type = ?", chType)
	}

	var conversations []models.Conversation
	query.Order("conversations.last_message_at ASC").Find(&conversations)

	if len(conversations) == 0 {
		c.JSON(http.StatusOK, gin.H{"error": "Không có cuộc chat nào trong khoảng thời gian này"})
		return
	}

	// Fetch all messages for these conversations
	convIDs := make([]string, len(conversations))
	for i, conv := range conversations {
		convIDs[i] = conv.ID
	}

	var allMessages []models.Message
	db.DB.Where("tenant_id = ? AND conversation_id IN ?", tenantID, convIDs).
		Order("conversation_id, sent_at ASC").
		Find(&allMessages)

	// Group messages by conversation
	msgMap := make(map[string][]models.Message)
	for _, msg := range allMessages {
		msgMap[msg.ConversationID] = append(msgMap[msg.ConversationID], msg)
	}

	if format == "csv" {
		exportMessagesCSV(c, conversations, msgMap, fromStr, toStr)
		return
	}

	// Default: plain text format optimized for AI reading
	exportMessagesTXT(c, conversations, msgMap, fromStr, toStr)
}

func exportMessagesTXT(c *gin.Context, conversations []models.Conversation, msgMap map[string][]models.Message, fromStr, toStr string) {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("=== EXPORT TIN NHẮN: %s đến %s ===\n", fromStr, toStr))
	sb.WriteString(fmt.Sprintf("Tổng số cuộc chat: %d\n\n", len(conversations)))

	for i, conv := range conversations {
		msgs := msgMap[conv.ID]
		var firstMsg time.Time
		if len(msgs) > 0 {
			firstMsg = msgs[0].SentAt
		}

		sb.WriteString(fmt.Sprintf("--- Cuộc chat #%d: %s ---\n", i+1, conv.CustomerName))
		sb.WriteString(fmt.Sprintf("Ngày: %s | Số tin nhắn: %d\n", pkg.ToVN(firstMsg).Format("02/01/2006 15:04"), len(msgs)))
		sb.WriteString("\n")

		for _, msg := range msgs {
			ts := pkg.ToVN(msg.SentAt).Format("15:04")
			name := msg.SenderName
			if name == "" {
				if msg.SenderType == "agent" {
					name = "OA"
				} else {
					name = conv.CustomerName
				}
			}
			content := msg.Content
			if content == "" && msg.ContentType != "text" {
				content = fmt.Sprintf("[%s]", msg.ContentType)
			}
			sb.WriteString(fmt.Sprintf("[%s] %s: %s\n", ts, name, content))
		}
		sb.WriteString("\n")
	}

	filename := fmt.Sprintf("messages_%s_%s.txt", fromStr, toStr)
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	c.String(http.StatusOK, sb.String())
}

func exportMessagesCSV(c *gin.Context, conversations []models.Conversation, msgMap map[string][]models.Message, fromStr, toStr string) {
	var sb strings.Builder
	sb.WriteString("\xEF\xBB\xBF") // UTF-8 BOM
	sb.WriteString("Khách hàng,Ngày chat,Người gửi,Loại,Thời gian,Nội dung\n")

	escape := func(s string) string {
		s = strings.ReplaceAll(s, `"`, `""`)
		s = strings.ReplaceAll(s, "\n", " ")
		s = strings.ReplaceAll(s, "\r", "")
		return `"` + s + `"`
	}

	for _, conv := range conversations {
		msgs := msgMap[conv.ID]
		var convDate string
		if len(msgs) > 0 {
			convDate = pkg.ToVN(msgs[0].SentAt).Format("02/01/2006")
		}

		for _, msg := range msgs {
			name := msg.SenderName
			if name == "" {
				if msg.SenderType == "agent" {
					name = "OA"
				} else {
					name = conv.CustomerName
				}
			}
			content := msg.Content
			if content == "" && msg.ContentType != "text" {
				content = fmt.Sprintf("[%s]", msg.ContentType)
			}
			sb.WriteString(fmt.Sprintf("%s,%s,%s,%s,%s,%s\n",
				escape(conv.CustomerName),
				escape(convDate),
				escape(name),
				escape(msg.SenderType),
				escape(pkg.ToVN(msg.SentAt).Format("15:04")),
				escape(content),
			))
		}
	}

	filename := fmt.Sprintf("messages_%s_%s.csv", fromStr, toStr)
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	c.String(http.StatusOK, sb.String())
}
