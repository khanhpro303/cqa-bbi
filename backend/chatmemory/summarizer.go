package chatmemory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/caselink"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/personalzaloalerts"
	"github.com/vietbui/chat-quality-agent/pkg"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

const (
	summarizeBatch       = 20
	maxSummaryAttempts   = 3
	maxTranscriptMsgs    = 200
	maxTranscriptChars   = 14000
	maxMessageChars      = 600
	maxCardRunes         = 500
	staleClaimAfter      = 30 * time.Minute
	vectorDeleteBatch    = 100
	promptContextMaxDays = 180
)

// Service runs the summarizer, the vector indexer and vector retention.
type Service struct {
	cfg   *config.Config
	index VectorIndex
	// summarize is the LLM call; replaced in tests.
	summarize func(ctx context.Context, tenantID, system, input string) (ai.AIResponse, string, string, error)
	// embed computes a summary vector; replaced in tests.
	embed func(ctx context.Context, tenantID, text string) ([]float32, error)
	// recordCase opens or updates a complaint case; replaced in tests.
	recordCase func(ctx context.Context, r customercases.Report) (customercases.Outcome, error)
}

// NewService builds the service from config. The vector index is nil when no
// store is configured; summaries are still produced.
func NewService(cfg *config.Config) *Service {
	s := &Service{cfg: cfg, index: NewVectorIndex(cfg)}
	s.summarize = s.callTenantLLM
	s.embed = s.embedText
	s.recordCase = customercases.Record
	return s
}

// NewVectorIndex returns the configured summary index, or nil.
func NewVectorIndex(cfg *config.Config) VectorIndex {
	mc := cfg.ChatMemory
	return NewNamedVectorIndex(cfg, mc.AstraCollection, mc.VectorizeIndex)
}

// NewNamedVectorIndex returns an index on the configured vector store
// (CHAT_MEMORY_VECTOR_STORE) for one collection: astraCollection when the
// store is Astra, vectorizeIndex when it is Cloudflare Vectorize. Other
// features (the chatbot knowledge base) use it to keep their vectors apart
// from the session summaries while sharing credentials and the embedding
// model.
func NewNamedVectorIndex(cfg *config.Config, astraCollection, vectorizeIndex string) VectorIndex {
	mc := cfg.ChatMemory
	store := mc.VectorStore
	if store == "" {
		if cfg.AstraDBAPIEndpoint != "" && cfg.AstraDBToken != "" {
			store = "astra"
		} else {
			store = "none"
		}
	}
	switch store {
	case "astra":
		if cfg.AstraDBAPIEndpoint == "" || cfg.AstraDBToken == "" {
			log.Printf("[chat-memory] vector store astra selected but ASTRA_DB_* is not configured; index disabled")
			return nil
		}
		return &AstraIndex{
			Endpoint: cfg.AstraDBAPIEndpoint, Token: cfg.AstraDBToken, Keyspace: cfg.AstraDBKeyspace,
			Collection: astraCollection, Dimensions: mc.EmbeddingDimensions,
		}
	case "vectorize":
		if mc.VectorizeAccountID == "" || mc.VectorizeAPIToken == "" || vectorizeIndex == "" {
			log.Printf("[chat-memory] vector store vectorize selected but CHAT_MEMORY_VECTORIZE_* is incomplete; index disabled")
			return nil
		}
		return &VectorizeIndex{AccountID: mc.VectorizeAccountID, APIToken: mc.VectorizeAPIToken, Index: vectorizeIndex}
	case "none":
		return nil
	default:
		log.Printf("[chat-memory] unknown CHAT_MEMORY_VECTOR_STORE %q; index disabled", store)
		return nil
	}
}

// Index exposes the configured vector index (nil when none).
func (s *Service) Index() VectorIndex { return s.index }

// Start runs the background loops until ctx is cancelled.
func (s *Service) Start(ctx context.Context) {
	if s.index != nil {
		go func() {
			ticker := time.NewTicker(5 * time.Minute)
			defer ticker.Stop()
			for ctx.Err() == nil {
				s.deletePendingVectors(ctx)
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	if !s.cfg.ChatMemory.Enabled {
		log.Printf("[chat-memory] disabled (CHAT_MEMORY_ENABLED=false)")
		return
	}
	indexName := "none"
	if s.index != nil {
		indexName = s.index.Name()
	}
	log.Printf("[chat-memory] started: idle=%s vector_store=%s retention=%dd",
		s.idleThreshold(), indexName, s.cfg.ChatMemory.VectorRetentionDays)
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		lastRetention := time.Time{}
		for {
			s.RunOnce(ctx)
			if time.Since(lastRetention) > 24*time.Hour {
				s.ApplyVectorRetention(ctx)
				ApplyMessageRetention(ctx, s.cfg.ChatMemory.MessageRetentionDays)
				applyZaloRetention(ctx, s.cfg.ChatMemory.PersonalMessageRetentionDays, "personal_zalo_import")
				lastRetention = time.Now()
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Service) idleThreshold() time.Duration {
	if m := s.cfg.ChatMemory.SummarizeIdleMinutes; m > 0 {
		return time.Duration(m) * time.Minute
	}
	timeout := s.cfg.ChatbotSessionTimeout
	if timeout <= 0 {
		timeout = 30
	}
	return time.Duration(timeout+10) * time.Minute
}

// RunOnce summarizes due sessions and indexes summaries not yet indexed.
func (s *Service) RunOnce(ctx context.Context) {
	if db.DB == nil {
		return
	}
	cutoff := time.Now().Add(-s.idleThreshold())
	var due []models.ChatSession
	err := db.DB.WithContext(ctx).
		// A personal Zalo session also waits for its tail and the import.
		Where("(status = 'open' AND source = '' AND last_activity_at < ?) OR (status = 'open' AND source <> '' AND last_activity_at < ? AND updated_at < ?) OR (status = 'summarizing' AND updated_at < ?)",
			cutoff, time.Now().Add(-personalSummarizeAfter), time.Now().Add(-personalImportRetry), time.Now().Add(-staleClaimAfter)).
		Where("attempts < ?", maxSummaryAttempts).
		Order("last_activity_at ASC").Limit(summarizeBatch).Find(&due).Error
	if err != nil {
		log.Printf("[chat-memory] list due sessions: %v", err)
		return
	}
	for _, sess := range due {
		if ctx.Err() != nil {
			return
		}
		if !claim(ctx, sess) {
			continue
		}
		if err := s.SummarizeSession(ctx, sess.ID); err != nil {
			log.Printf("[chat-memory] summarize session %s: %v", sess.ID, err)
		}
	}
	s.indexPending(ctx)
}

func claim(ctx context.Context, sess models.ChatSession) bool {
	res := db.DB.WithContext(ctx).Model(&models.ChatSession{}).
		Where("id = ? AND status = ? AND updated_at = ?", sess.ID, sess.Status, sess.UpdatedAt).
		Updates(map[string]interface{}{"status": "summarizing", "attempts": gorm.Expr("attempts + 1"), "updated_at": time.Now()})
	return res.Error == nil && res.RowsAffected == 1
}

// SummaryResult is the JSON the summarizer asks the model for.
type SummaryResult struct {
	Summary   string           `json:"summary"`
	NoInsight bool             `json:"no_insight"`
	Intents   []string         `json:"intents"`
	Products  []string         `json:"products"`
	Outcome   string           `json:"outcome"`
	Sentiment string           `json:"sentiment"`
	Issues    []SummaryIssue   `json:"issues"`
	Profile   *json.RawMessage `json:"profile"`
	Card      string           `json:"card"`
}

// SummaryIssue is one problem found in a session.
type SummaryIssue struct {
	Type     string `json:"type"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
	Evidence string `json:"evidence"`
	// NeedsCase: staff must handle and follow it up, so it goes to the
	// complaint cases (customercases).
	NeedsCase bool `json:"needs_case,omitempty"`
}

// SummarizeSession summarizes one claimed session and updates its profile.
func (s *Service) SummarizeSession(ctx context.Context, sessionID string) error {
	var sess models.ChatSession
	if err := db.DB.WithContext(ctx).Where("id = ?", sessionID).First(&sess).Error; err != nil {
		return err
	}
	fail := func(err error) error {
		status := "open"
		if sess.Attempts+1 >= maxSummaryAttempts {
			status = "failed"
		}
		db.DB.Model(&models.ChatSession{}).Where("id = ?", sess.ID).Updates(map[string]interface{}{
			"status": status, "summary_error": truncate(err.Error(), 1000), "updated_at": time.Now(),
		})
		return err
	}
	if sess.AgentType == "private" {
		// Staff in their own chat with the bot are nobody's customer: their
		// turns delimit customer sessions without creating a profile.
		return db.DB.WithContext(ctx).Model(&sess).Update("status", "skipped").Error
	}
	if IsPersonal(sess) {
		if sess.SubjectType == "group" {
			matches, err := personalSessionGroupScopeMatches(ctx, sess)
			if err != nil && !errors.Is(err, errAmbiguousPersonalGroupCustomer) {
				return fail(err)
			}
			if err != nil || !matches {
				return db.DB.WithContext(ctx).Model(&sess).Update("status", "skipped").Error
			}
		}
	}

	msgs, err := sessionMessages(ctx, sess)
	if err != nil {
		return fail(err)
	}
	if personalWaitsForImport(sess, msgs) && time.Since(sess.LastActivityAt) < personalImportMaxWait {
		// Not a failed attempt: try again once the import has run.
		db.DB.Model(&models.ChatSession{}).Where("id = ?", sess.ID).Updates(map[string]interface{}{
			"status": "open", "attempts": gorm.Expr("GREATEST(attempts - 1, 0)"),
			"summary_error": errWaitingForImport.Error(), "updated_at": time.Now(),
		})
		return nil
	}
	if msgs, err = withPersonalGroupStaff(ctx, sess, msgs); err != nil {
		return fail(err)
	}
	turns := customerTurns(msgs)
	if IsPersonal(sess) {
		turns = personalCustomerTurns(msgs)
	}
	if turns == 0 {
		return finishWithoutInsight(ctx, sess)
	}
	if IsPersonal(sess) {
		msgs = enrichPersonalSummaryImages(ctx, s.cfg, sess, msgs)
	}

	revision, err := profileRevision(db.DB.WithContext(ctx), sess.TenantID)
	if err != nil {
		return fail(err)
	}
	var profile models.ChatCustomerProfile
	profileQuery := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ?",
		sess.TenantID, sess.ChannelID, sess.SubjectType, sess.SubjectID)
	if IsPersonal(sess) || sess.SubjectType == "group" {
		profileQuery = personalCustomerScope(profileQuery, sess.CustomerCode, sess.CustomerCodes)
	}
	// Someone who was a verified customer or staff and is now a guest: their
	// profile holds what they could see then. This session neither reads it
	// nor changes it.
	setAside := false
	if isOAGuest(sess) {
		if setAside, err = hadOAAccess(ctx, sess.TenantID, sess.ChannelID, sess.SubjectID); err != nil {
			return fail(err)
		}
	}
	hasProfile := !setAside && profileQuery.First(&profile).Error == nil
	if !hasProfile {
		// A new Zalo group for a customer who had one before (the old CRM
		// group was archived or deleted) starts from that customer's profile.
		if seed, ok := profileByCustomerCode(ctx, sess.TenantID, sess.SubjectType, sess.CustomerCode, sess.ChannelID, sess.SubjectID); ok {
			profile = seed
		}
	}

	loc := tenantLocation(sess.TenantID)
	input := BuildSummaryInput(sess, profile.Profile, msgs, loc)
	resp, provider, model, err := s.summarize(ctx, sess.TenantID, SummarySystemPrompt(sess.TenantID), input)
	if err != nil {
		return fail(err)
	}
	result, err := ParseSummaryResult(resp.Content)
	if err != nil {
		return fail(err)
	}
	logUsage(sess, provider, model, resp)
	if turns == 1 && result.NoInsight {
		return finishWithoutInsight(ctx, sess)
	}

	now := time.Now().Truncate(time.Millisecond)
	intents, _ := json.Marshal(nonNil(result.Intents))
	products, _ := json.Marshal(nonNil(result.Products))
	issues, _ := json.Marshal(nonNilIssues(result.Issues))
	published := false
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		currentRevision, err := lockProfileRevision(tx, sess.TenantID)
		if err != nil {
			return err
		}
		current := tx.Model(&models.ChatSession{}).
			Where("tenant_id = ? AND id = ? AND status = ? AND attempts = ?", sess.TenantID, sess.ID, sess.Status, sess.Attempts)
		if currentRevision != revision {
			// The model saw an old profile. Release this claim for a retry
			// against current memory, without charging a failed attempt.
			return current.Updates(map[string]interface{}{
				"status": "open", "attempts": gorm.Expr("GREATEST(attempts - 1, 0)"),
				"updated_at": now,
			}).Error
		}
		res := current.Updates(map[string]interface{}{
			"status": "summarized", "summarized_at": now, "summary": result.Summary,
			"outcome": truncate(result.Outcome, 30), "sentiment": truncate(result.Sentiment, 20),
			"intents": string(intents), "products": string(products), "issues": string(issues),
			"summary_model": model, "summary_error": "", "updated_at": now,
		})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		published = true
		if setAside {
			return nil
		}
		return upsertProfile(tx, sess, profile, hasProfile, result, model)
	})
	if err != nil || !published {
		return err
	}

	handled := s.recordPublishedCases(ctx, sess, now, msgs, result)
	if sess.AlertedAt == nil {
		s.alertIssues(ctx, sess, result, handled)
	}
	return nil
}

func finishWithoutInsight(ctx context.Context, sess models.ChatSession) error {
	status := "skipped"
	if sess.SummarizedAt != nil {
		// A re-run with no remaining evidence keeps the last published summary.
		status = "summarized"
	}
	return db.DB.WithContext(ctx).Model(&models.ChatSession{}).
		Where("tenant_id = ? AND id = ? AND status = ? AND attempts = ?", sess.TenantID, sess.ID, sess.Status, sess.Attempts).
		Updates(map[string]any{"status": status, "summary_error": ""}).Error
}

// Case recording can copy the published summary. Hold the session lock
// until it completes, so deletion can remove any copy it leaves behind.
func (s *Service) recordPublishedCases(ctx context.Context, sess models.ChatSession, summarizedAt time.Time, msgs []models.Message, result SummaryResult) map[int]bool {
	if sess.Source == models.ChatSessionSourceInternbot || len(result.Issues) == 0 {
		return nil
	}
	var handled map[int]bool
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.ChatSession
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			First(&current, "tenant_id = ? AND id = ? AND status = 'summarized' AND summarized_at = ?", sess.TenantID, sess.ID, summarizedAt).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		handled = s.recordCases(ctx, sess, msgs, result)
		return nil
	})
	if err != nil {
		log.Printf("[chat-memory] record cases for published session %s: %v", sess.ID, err)
	}
	return handled
}

// A saved case owns its notifications, including failures. Only issues that
// did not become cases remain eligible for the general session alert.
func (s *Service) recordCases(ctx context.Context, sess models.ChatSession, msgs []models.Message, r SummaryResult) map[int]bool {
	handled := map[int]bool{}
	if sess.Source == models.ChatSessionSourceInternbot || sess.SubjectType != "user" {
		return handled
	}
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Select("id, tenant_id, metadata, channel_type, external_id, is_active").Where("id = ? AND tenant_id=?", sess.ChannelID, sess.TenantID).First(&ch).Error; err != nil {
		return handled
	}
	if !customercases.EnabledFor(ch.Metadata) || sess.AgentType == "private" {
		// The staff bot's sessions are staff talking to the bot.
		return handled
	}
	if IsPersonal(sess) {
		if ch.ChannelType != "personal_zalo_import" || !ch.IsActive || sess.AgentType != "public" || sess.SubjectID != sess.ZaloUserID || !personalzaloalerts.ApprovedPeer(ctx, ch, sess.SubjectID) {
			return handled
		}
		if sess.ConversationID == "" {
			sess.ConversationID = personalConversationID(db.DB.WithContext(ctx), sess.TenantID, sess.ChannelID, sess.SubjectType, sess.SubjectID)
		}
		msgs = verifiedPersonalEvidence(sess, ch, msgs)
		if len(msgs) == 0 {
			return handled
		}
	} else if ch.ChannelType != "zalo_oa" || !customerMessagesVerified(msgs) {
		// A message whose Zalo signature was not checked (webhook mode log
		// or off) may be forged: no case from it without staff reading it.
		return handled
	}
	for i, is := range r.Issues {
		if !caseIssue(is) {
			continue
		}
		evidence := summaryComplaintEvidence(msgs, is.Evidence, IsPersonal(sess))
		if len(evidence.Messages) == 0 {
			// Leave unattributed findings in the existing session alert.
			// A paraphrase can repeat a complaint already recorded live.
			continue
		}
		record := s.recordCase
		if record == nil {
			record = customercases.Record
		}
		out, err := record(ctx, customercases.Report{
			TenantID: sess.TenantID, ChannelID: sess.ChannelID, SubjectType: sess.SubjectType, SubjectID: sess.SubjectID,
			ZaloUserID: sess.ZaloUserID, ZaloGroupID: sess.ZaloGroupID, ReporterName: sess.CustomerName,
			CustomerName: sess.CustomerName, CustomerCode: sess.CustomerCode, ChatGroup: groupNameOf(sess), SessionID: sess.ID,
			Source: customercases.SourceSummary, Type: is.Type, Severity: is.Severity,
			Title: is.Detail, Detail: is.Detail, Evidence: is.Evidence,
			LinkEvidence: evidence,
		})
		if err != nil {
			log.Printf("[chat-memory] case for session %s: %v", sess.ID, err)
			continue
		}
		log.Printf("[chat-memory] session %s issue → case %s (%s, staff_notified=%t)", sess.ID, out.Case.ID, out.Action, out.StaffNotified)
		handled[i] = out.Case.ID != ""
	}
	return handled
}

// Only authenticated, live customer DMs can provide personal case evidence.
func verifiedPersonalEvidence(sess models.ChatSession, ch models.Channel, msgs []models.Message) []models.Message {
	out := make([]models.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.SenderType != "customer" {
			continue
		}
		var raw struct {
			Account string `json:"cqa_verified_personal_account"`
			Sender  string `json:"sender_uid"`
			Thread  string `json:"thread_id"`
		}
		if m.TenantID != sess.TenantID || sess.ConversationID == "" || m.ConversationID != sess.ConversationID || json.Unmarshal([]byte(m.RawData), &raw) != nil || raw.Account != ch.ExternalID || raw.Sender != sess.SubjectID || raw.Thread != sess.SubjectID {
			return nil
		}
		if m.ContentType != "" && m.ContentType != "text" {
			continue
		}
		out = append(out, m)
	}
	return out
}

// summaryComplaintEvidence identifies one signed inbound source by an exact
// excerpt. A summary cannot supply a case code or the content of a reply.
func summaryComplaintEvidence(msgs []models.Message, excerpt string, verifiedPersonal bool) caselink.Evidence {
	excerpt = strings.Join(strings.Fields(excerpt), " ")
	if utf8.RuneCountInString(excerpt) < 8 {
		return caselink.Evidence{}
	}
	var source caselink.Message
	for _, msg := range msgs {
		if msg.SenderType != "customer" || !engine.ValidZaloReplyID(msg.ExternalMessageID) {
			continue
		}
		var raw struct {
			Webhook struct {
				Verified bool `json:"cqa_signature_verified"`
				Message  struct {
					Text    string `json:"text"`
					QuoteID string `json:"quote_msg_id"`
				} `json:"message"`
			} `json:"webhook"`
		}
		text := msg.Content
		if !verifiedPersonal {
			if json.Unmarshal([]byte(msg.RawData), &raw) != nil || !raw.Webhook.Verified {
				continue
			}
			text = raw.Webhook.Message.Text
		}
		text = engine.RedactPersonalZaloSecrets(text)
		if !strings.Contains(strings.Join(strings.Fields(text), " "), excerpt) {
			continue
		}
		if source.ID != "" {
			return caselink.Evidence{}
		}
		source = caselink.Message{ID: msg.ExternalMessageID, Text: text}
		if id := strings.TrimSpace(raw.Webhook.Message.QuoteID); engine.ValidZaloReplyID(id) && id != source.ID {
			source.QuoteID = id
		}
	}
	if source.ID == "" {
		return caselink.Evidence{}
	}
	return caselink.Evidence{Messages: []caselink.Message{source}}
}

// customerMessagesVerified reports whether every customer message of the
// session came from a webhook with a verified Zalo signature (the worker
// stores the payload, with cqa_signature_verified, under raw_data.webhook).
func customerMessagesVerified(msgs []models.Message) bool {
	seen := false
	for _, m := range msgs {
		if m.SenderType != "customer" {
			continue
		}
		seen = true
		var raw struct {
			Webhook struct {
				Verified bool `json:"cqa_signature_verified"`
			} `json:"webhook"`
		}
		if json.Unmarshal([]byte(m.RawData), &raw) != nil || !raw.Webhook.Verified {
			return false
		}
	}
	return seen
}

// caseIssue reports whether a summary issue goes to the complaint cases.
func caseIssue(is SummaryIssue) bool {
	return is.NeedsCase && is.Type != "bot_failure"
}

func groupNameOf(sess models.ChatSession) string {
	if sess.SubjectType == "group" {
		return sess.CustomerName
	}
	return ""
}

// SessionMessages returns the transcript of a session, oldest first. Staff who
// wrote in a group are not "customer" in it, on every channel.
func SessionMessages(ctx context.Context, sess models.ChatSession) ([]models.Message, error) {
	msgs, err := sessionMessages(ctx, sess)
	if err != nil {
		return nil, err
	}
	return withPersonalGroupStaff(ctx, sess, msgs)
}

func sessionMessages(ctx context.Context, sess models.ChatSession) ([]models.Message, error) {
	from, to := sess.StartedAt.Add(-time.Minute), sess.LastActivityAt.Add(time.Minute)
	if IsPersonal(sess) {
		var err error
		from, to, err = personalTranscriptWindow(ctx, &sess)
		if err != nil {
			return nil, err
		}
		if sess.ConversationID == "" {
			// Not imported yet: an empty transcript waits for the import.
			return nil, nil
		}
	}
	if sess.ConversationID == "" {
		return nil, errors.New("session has no conversation")
	}
	var msgs []models.Message
	err := db.DB.WithContext(ctx).
		Select("id, tenant_id, conversation_id, external_message_id, sender_type, sender_external_id, sender_name, content, content_type, attachments, sent_at, raw_data").
		Where("tenant_id = ? AND conversation_id = ? AND sent_at BETWEEN ? AND ?",
			sess.TenantID, sess.ConversationID, from, to).
		Order("sent_at ASC, id ASC").Limit(maxTranscriptMsgs).Find(&msgs).Error
	return msgs, err
}

const maxPersonalSummaryImages = 12

var describePersonalSummaryImages = zaloimage.DescribePersonal

// enrichPersonalSummaryImages replaces Personal Zalo's raw customer-photo
// payload with bounded vision context before the transcript reaches the
// summary model. The imported messages and their archive metadata are not
// changed.
func enrichPersonalSummaryImages(ctx context.Context, cfg *config.Config, sess models.ChatSession, msgs []models.Message) []models.Message {
	enriched := append([]models.Message(nil), msgs...)
	type candidate struct {
		message int
		part    int
		photo   zaloimage.PersonalPhoto
	}
	var candidates []candidate
	captions := make(map[int]string)
	descriptions := make(map[int][]string)
	for i, message := range enriched {
		if message.SenderType != "customer" || message.ContentType != "image" {
			continue
		}
		caption := personalImageCaption(message.Content)
		captions[i] = caption
		addPhoto := func(url, localPath string) {
			part := len(descriptions[i])
			descriptions[i] = append(descriptions[i], "chưa đọc được nội dung ảnh")
			candidates = append(candidates, candidate{
				message: i,
				part:    part,
				photo: zaloimage.PersonalPhoto{
					URL:            url,
					LocalPath:      localPath,
					ConversationID: message.ConversationID,
					Caption:        caption,
					Staff:          message.SenderType != "customer",
				},
			})
		}
		for _, attachment := range engine.PersonalZaloMessageAttachments(message) {
			if attachment.Type == "image" && (attachment.URL != "" || attachment.LocalPath != "") {
				addPhoto(attachment.URL, attachment.LocalPath)
			}
		}
		if len(descriptions[i]) == 0 {
			if url := zaloimage.PersonalPhotoPreviewURL(message.Content); url != "" {
				addPhoto(url, "")
			}
		}
		if len(descriptions[i]) == 0 && caption == "" {
			descriptions[i] = []string{"chưa đọc được nội dung ảnh"}
		}
	}
	if len(candidates) > 0 {
		if len(candidates) > maxPersonalSummaryImages {
			candidates = candidates[len(candidates)-maxPersonalSummaryImages:]
		}
		photos := make([]zaloimage.PersonalPhoto, len(candidates))
		for i := range candidates {
			photos[i] = candidates[len(candidates)-1-i].photo
		}

		readCtx, cancel := context.WithTimeout(ctx, zaloimage.ReadTimeout)
		imageDescriptions := describePersonalSummaryImages(readCtx, cfg, sess.TenantID, sess.ChannelID, photos)
		cancel()
		for i := range candidates {
			ref := candidates[len(candidates)-1-i]
			if i >= len(imageDescriptions) {
				continue
			}
			description := strings.Join(strings.Fields(imageDescriptions[i]), " ")
			if description != "" {
				descriptions[ref.message][ref.part] = description
			}
		}
	}
	for message, caption := range captions {
		enriched[message].Content = personalImageSummary(caption, descriptions[message])
	}
	return enriched
}

func personalImageSummary(caption string, descriptions []string) string {
	caption = strings.Join(strings.Fields(caption), " ")
	if len(descriptions) > maxPersonalSummaryImages {
		descriptions = descriptions[len(descriptions)-maxPersonalSummaryImages:]
	}
	count := len(descriptions)
	if caption != "" {
		count++
	}
	if count == 0 {
		return "[Ảnh: chưa đọc được nội dung]"
	}
	entryBudget := (maxMessageChars - (count - 1)) / count
	entries := make([]string, 0, count)
	if caption != "" {
		entries = append(entries, boundedImageSummaryEntry("Lời kèm ảnh", caption, entryBudget))
	}
	for i, description := range descriptions {
		label := "Ảnh"
		if len(descriptions) > 1 {
			label = fmt.Sprintf("Ảnh %d", i+1)
		}
		entries = append(entries, boundedImageSummaryEntry(label,
			strings.Join(strings.Fields(description), " "), entryBudget))
	}
	return strings.Join(entries, "\n")
}

func boundedImageSummaryEntry(label, text string, budget int) string {
	prefix, suffix := "["+label+": ", "]"
	available := budget - len([]rune(prefix)) - len([]rune(suffix))
	if available < 1 {
		return truncateWithin("["+label+"]", budget)
	}
	return prefix + truncateWithin(text, available) + suffix
}

func truncateWithin(text string, budget int) string {
	runes := []rune(text)
	if len(runes) <= budget {
		return text
	}
	if budget <= 1 {
		return "…"
	}
	return string(runes[:budget-1]) + "…"
}

func personalImageCaption(content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	var payload struct {
		Caption     string "json:\"caption\""
		Description string "json:\"description\""
	}
	if json.Unmarshal([]byte(content), &payload) == nil {
		for _, value := range []string{payload.Caption, payload.Description} {
			if value = strings.TrimSpace(value); value != "" {
				return truncate(value, maxMessageChars)
			}
		}
		return ""
	}
	return truncate(content, maxMessageChars)
}

func customerTurns(msgs []models.Message) int {
	n := 0
	for _, m := range msgs {
		if m.SenderType == "customer" && strings.TrimSpace(m.Content) != "" {
			n++
		}
	}
	return n
}

func personalCustomerTurns(msgs []models.Message) int {
	n := 0
	for _, message := range msgs {
		if message.SenderType == "customer" &&
			(strings.TrimSpace(message.Content) != "" || message.ContentType == "image") {
			n++
		}
	}
	return n
}

// IsBotMessage reports whether m was sent by the chatbot (recorded live).
func IsBotMessage(m models.Message) bool {
	return m.SenderType != "customer" &&
		(strings.Contains(m.RawData, `"cqa_source": "chatbot"`) || strings.Contains(m.RawData, `"cqa_source":"chatbot"`))
}

// speakerLabel tells customer, chatbot and staff apart for the transcript.
func speakerLabel(m models.Message) string {
	if m.SenderType == "customer" {
		if m.SenderName != "" {
			return "Khách (" + m.SenderName + ")"
		}
		return "Khách"
	}
	if IsBotMessage(m) {
		return "Bot"
	}
	return "Nhân viên"
}

// BuildSummaryInput renders the model input: the current profile and the
// session transcript, newest messages kept when it is too long.
func BuildSummaryInput(sess models.ChatSession, currentProfile string, msgs []models.Message, loc *time.Location) string {
	replies := summaryZaloReplyContext(msgs, sess.SubjectID)
	var lines []string
	for i, m := range msgs {
		text := strings.TrimSpace(m.Content)
		if IsPersonal(sess) {
			text = engine.UntrustedText(engine.RedactPersonalZaloSecrets(text))
		}
		if text == "" {
			continue
		}
		if m.ContentType == "template" {
			text = "[tin dạng thẻ/danh sách] " + text
		}
		text = strings.ReplaceAll(truncate(text, maxMessageChars), "\n", " ")
		speaker := speakerLabel(m)
		if IsPersonal(sess) {
			speaker = personalSpeaker(sess, m)
			speaker = engine.UntrustedText(engine.RedactPersonalZaloSecrets(speaker))
		}
		line := fmt.Sprintf("[%s] %s: %s", m.SentAt.In(loc).Format("02/01 15:04"), speaker, text)
		if reply := replies[i]; reply != "" {
			line += "\n  " + reply
		}
		lines = append(lines, line)
	}
	total := 0
	start := len(lines)
	for start > 0 && total+len(lines[start-1]) < maxTranscriptChars {
		start--
		total += len(lines[start])
	}
	lines = lines[start:]

	var b strings.Builder
	b.WriteString("LOẠI CHAT: ")
	if sess.SubjectType == "group" {
		b.WriteString("nhóm Zalo")
		if sess.CustomerName != "" {
			name := sess.CustomerName
			if IsPersonal(sess) {
				name = engine.UntrustedText(engine.RedactPersonalZaloSecrets(name))
			}
			b.WriteString(" \"" + name + "\"")
		}
	} else {
		b.WriteString("chat riêng 1-1")
	}
	switch sess.Source {
	case models.ChatSessionSourcePersonalZalo:
		b.WriteString(", Zalo cá nhân (tin của tài khoản là nhân viên hoặc bot trả lời)")
	case models.ChatSessionSourceInternbot:
		b.WriteString(", Zalo cá nhân (nhân viên trả lời; bot chỉ soạn nháp riêng cho nhân viên, nháp không có trong đoạn chat)")
	}
	b.WriteString("\n\nHỒ SƠ HIỆN TẠI:\n")
	if strings.TrimSpace(currentProfile) == "" || currentProfile == "null" {
		b.WriteString("(chưa có)")
	} else {
		b.WriteString(currentProfile)
	}
	b.WriteString("\n\nPHIÊN CHAT:\n")
	b.WriteString(strings.Join(lines, "\n"))
	return b.String()
}

// summaryOutputFormat is the fixed part of the summary prompt: the JSON the
// code parses. The instructions before it are editable per tenant in the AI
// Engine page (chat_memory_summary, chat_memory_profile, chat_memory_issues).
const summaryOutputFormat = `ĐỊNH DẠNG TRẢ VỀ: DUY NHẤT một đối tượng JSON theo đúng mẫu, không thêm chữ nào khác:
{
  "summary": "...",
  "no_insight": false,
  "intents": ["..."],
  "products": ["..."],
  "outcome": "answered | partially_answered | unanswered | handover | order_intent | abandoned | other",
  "sentiment": "positive | neutral | negative",
  "issues": [{"type": "complaint | delivery | product_defect | price | payment | bot_failure | staff_request | other", "severity": "low | medium | high", "detail": "mô tả ngắn", "evidence": "trích lời khách", "needs_case": true | false}],
  "profile": {"address_form": "", "communication_style": "", "active_hours": "", "interests": [], "price_behavior": "", "service_notes": [], "risk_flags": []},
  "card": "tối đa 500 ký tự"
}`

// SummarySystemPrompt builds the tenant's summary prompt.
func SummarySystemPrompt(tenantID string) string {
	parts := []string{
		engine.TaskPromptInstructions(tenantID, engine.PromptChatMemorySummary),
		"HỒ SƠ KHÁCH:\n" + engine.TaskPromptInstructions(tenantID, engine.PromptChatMemoryProfile),
		"VẤN ĐỀ VÀ MỨC ĐỘ:\n" + engine.TaskPromptInstructions(tenantID, engine.PromptChatMemoryIssues),
		`PHIÊN CHỈ CÓ MỘT TIN KHÁCH:
- Chỉ đặt "no_insight": true nếu cả phiên không có thông tin bán hàng hoặc chăm sóc khách, ví dụ chỉ có lời chào, từ gọi bot, lời cảm ơn xã giao hoặc ảnh không đọc được và không có lời nhắn kèm. Vẫn ghi một câu ngắn vào "summary". Không dùng hồ sơ cũ làm bằng chứng rằng phiên này có thông tin.
- Nếu có thông tin, để "no_insight": false và tóm tắt ngắn gọn. Một câu hỏi về khuyến mãi, yêu cầu đặt hàng, xác nhận có ngữ cảnh hoặc ảnh thể hiện chi tiết đơn đều đủ. Giữ tên/mã sản phẩm, số lượng và trạng thái nếu thấy rõ.
- Phân biệt ảnh giỏ hàng, yêu cầu đặt hàng, đơn đã xác nhận và đã thanh toán. Chỉ ghi điều có bằng chứng. Nếu khách hỏi và chưa có phản hồi trong phiên, ghi "unanswered" và không tự suy ra lỗi của bot hoặc nhân viên.`,
	}
	return engine.ComposeTaskPrompt(strings.Join(parts, "\n\n"), summaryOutputFormat, nil)
}

// ParseSummaryResult extracts and validates the model's JSON answer.
func ParseSummaryResult(content string) (SummaryResult, error) {
	var r SummaryResult
	body := strings.TrimSpace(content)
	if i := strings.Index(body, "{"); i >= 0 {
		if j := strings.LastIndex(body, "}"); j > i {
			body = body[i : j+1]
		}
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return r, fmt.Errorf("summary is not valid JSON: %w", err)
	}
	r.Summary = strings.TrimSpace(r.Summary)
	if r.Summary == "" {
		return r, errors.New("summary is empty")
	}
	r.Card = truncate(strings.TrimSpace(r.Card), maxCardRunes)
	kept := r.Issues[:0]
	for _, is := range r.Issues {
		is.Severity = strings.ToLower(strings.TrimSpace(is.Severity))
		if strings.TrimSpace(is.Detail) == "" {
			continue
		}
		kept = append(kept, is)
	}
	r.Issues = kept
	return r, nil
}

func upsertProfile(tx *gorm.DB, sess models.ChatSession, existing models.ChatCustomerProfile, hasProfile bool, r SummaryResult, model string) error {
	profileJSON := existing.Profile
	if r.Profile != nil && len(*r.Profile) > 0 && string(*r.Profile) != "null" {
		profileJSON = string(*r.Profile)
	}
	if strings.TrimSpace(profileJSON) == "" {
		profileJSON = "{}"
	}
	card := r.Card
	if card == "" {
		card = existing.Card
	}
	now := time.Now()
	last := sess.LastActivityAt
	row := models.ChatCustomerProfile{
		ID:            pkg.NewUUID(),
		TenantID:      sess.TenantID,
		ChannelID:     sess.ChannelID,
		SubjectType:   sess.SubjectType,
		SubjectID:     sess.SubjectID,
		CustomerName:  sess.CustomerName,
		CustomerCode:  sess.CustomerCode,
		CustomerCodes: sess.CustomerCodes,
		Profile:       profileJSON,
		Card:          card,
		SessionsCount: 1,
		LastSessionID: sess.ID,
		LastSessionAt: &last,
		Model:         model,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if hasProfile && existing.CustomerName != "" && row.CustomerName == "" {
		row.CustomerName = existing.CustomerName
	}
	// Only a direct OA chat may keep its previous code across untagged sessions.
	if hasProfile && !IsPersonal(sess) && sess.SubjectType == "user" && existing.CustomerCode != "" && row.CustomerCode == "" {
		row.CustomerCode = existing.CustomerCode
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}, {Name: "channel_id"}, {Name: "subject_type"}, {Name: "subject_id"}},
		DoUpdates: append(clause.Assignments(map[string]interface{}{
			"profile": profileJSON, "card": card, "customer_name": row.CustomerName, "customer_code": row.CustomerCode,
			"sessions_count": gorm.Expr("sessions_count + 1"), "last_session_id": sess.ID, "last_session_at": last,
			"model": model, "updated_at": now,
		}), clause.AssignmentColumns([]string{"customer_codes"})...),
	}).Create(&row).Error
}

// sessionAlertIssues are the issues alerted as a session alert: high ones,
// except those already recorded as cases (handled).
func sessionAlertIssues(r SummaryResult, handled map[int]bool) []engine.SessionIssue {
	var serious []engine.SessionIssue
	for i, is := range r.Issues {
		if handled[i] {
			continue
		}
		if is.Severity == "high" {
			serious = append(serious, engine.SessionIssue{Type: is.Type, Severity: is.Severity, Detail: is.Detail, Evidence: is.Evidence})
		}
	}
	return serious
}

// Both Zalo surfaces use the configured destination or the channel default.
var notifyPersonalSessionIssues = engine.NotifyPersonalSessionIssues

func (s *Service) alertIssues(ctx context.Context, sess models.ChatSession, r SummaryResult, handled map[int]bool) {
	serious := sessionAlertIssues(r, handled)
	if len(serious) == 0 {
		return
	}
	var ch models.Channel
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id=?", sess.ChannelID, sess.TenantID).First(&ch).Error; err != nil {
		log.Printf("[chat-memory] alert: load channel %s: %v", sess.ChannelID, err)
		return
	}
	if !ChannelSettingsFrom(ch.Metadata).IssueAlerts {
		return
	}
	groupName := ""
	if sess.SubjectType == "group" {
		groupName = sess.CustomerName
	}
	alert := engine.SessionIssueAlert{
		TenantID: sess.TenantID, Channel: ch, SessionID: sess.ID, ZaloUserID: sess.ZaloUserID,
		CustomerName: sess.CustomerName, CustomerCode: sess.CustomerCode, ChatGroup: groupName,
		Summary: r.Summary, Issues: serious, SubjectType: sess.SubjectType, SubjectID: sess.SubjectID,
	}
	sent := notifyPersonalSessionIssues(ctx, alert)
	if sent {
		now := time.Now()
		db.DB.Model(&models.ChatSession{}).Where("id = ?", sess.ID).Update("alerted_at", now)
	}
}

// indexPending embeds and indexes summaries that are not in the index yet.
// Setting indexed_at back to NULL re-indexes a session, which is how the
// index is rebuilt after switching CHAT_MEMORY_VECTOR_STORE.
func (s *Service) indexPending(ctx context.Context) {
	if s.index == nil {
		return
	}
	q := db.DB.WithContext(ctx).Where("status = 'summarized' AND indexed_at IS NULL")
	if days := s.cfg.ChatMemory.VectorRetentionDays; days > 0 {
		q = q.Where("summarized_at > ?", time.Now().AddDate(0, 0, -days))
	}
	var pending []models.ChatSession
	if err := q.Order("summarized_at ASC").Limit(summarizeBatch).Find(&pending).Error; err != nil {
		log.Printf("[chat-memory] list unindexed sessions: %v", err)
		return
	}
	for _, sess := range pending {
		if sess.SummarizedAt == nil {
			continue
		}
		text := SummaryIndexText(sess)
		vec, err := s.embed(ctx, sess.TenantID, text)
		if err != nil {
			log.Printf("[chat-memory] embed session %s: %v", sess.ID, err)
			return // embedding endpoint down: try the batch again next run
		}
		doc := VectorDoc{ID: sess.ID, Vector: vec, Text: text, Metadata: map[string]string{
			"tenant_id": sess.TenantID, "channel_id": sess.ChannelID, "subject_type": sess.SubjectType,
			"subject_id": sess.SubjectID, "session_id": sess.ID, "summarized_at": sess.SummarizedAt.UTC().Format(time.RFC3339),
		}}
		err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var current models.ChatSession
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
				First(&current, "tenant_id = ? AND id = ? AND status = 'summarized' AND indexed_at IS NULL AND summarized_at = ?",
					sess.TenantID, sess.ID, sess.SummarizedAt).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			// Keep the row locked until the remote write returns. Deletion
			// either stops this upsert or queues a delete after it.
			if err := s.index.Upsert(ctx, []VectorDoc{doc}); err != nil {
				return err
			}
			return tx.Model(&current).Updates(map[string]interface{}{
				"vector_id": sess.ID, "indexed_at": time.Now(), "vector_deleted_at": nil,
			}).Error
		})
		if err != nil {
			log.Printf("[chat-memory] index session %s in %s: %v", sess.ID, s.index.Name(), err)
			return
		}
	}
}

// SummaryIndexText is the text embedded for a session.
func SummaryIndexText(sess models.ChatSession) string {
	var b strings.Builder
	b.WriteString(sess.Summary)
	var list []string
	if json.Unmarshal([]byte(sess.Intents), &list) == nil && len(list) > 0 {
		b.WriteString("\nÝ định: " + strings.Join(list, ", "))
	}
	list = nil
	if json.Unmarshal([]byte(sess.Products), &list) == nil && len(list) > 0 {
		b.WriteString("\nSản phẩm: " + strings.Join(list, ", "))
	}
	if sess.Outcome != "" {
		b.WriteString("\nKết quả: " + sess.Outcome)
	}
	return b.String()
}

// ApplyVectorRetention removes summary vectors older than the retention
// period from the index. The summaries stay in MySQL.
func (s *Service) ApplyVectorRetention(ctx context.Context) {
	days := s.cfg.ChatMemory.VectorRetentionDays
	if s.index == nil || days <= 0 || db.DB == nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	for {
		var old []models.ChatSession
		if err := db.DB.WithContext(ctx).Select("id, vector_id").
			Where("indexed_at IS NOT NULL AND vector_deleted_at IS NULL AND indexed_at < ?", cutoff).
			Limit(vectorDeleteBatch).Find(&old).Error; err != nil || len(old) == 0 {
			return
		}
		ids := make([]string, 0, len(old))
		sessionIDs := make([]string, 0, len(old))
		for _, o := range old {
			sessionIDs = append(sessionIDs, o.ID)
			if o.VectorID != "" {
				ids = append(ids, o.VectorID)
			}
		}
		if err := s.index.Delete(ctx, ids); err != nil {
			log.Printf("[chat-memory] vector retention delete: %v", err)
			return
		}
		db.DB.Model(&models.ChatSession{}).Where("id IN ?", sessionIDs).Update("vector_deleted_at", time.Now())
		log.Printf("[chat-memory] removed %d summary vectors older than %d days", len(ids), days)
		if len(old) < vectorDeleteBatch {
			return
		}
	}
}

// isOAGuest reports a 1:1 Zalo OA session of a sender who was not verified.
func isOAGuest(sess models.ChatSession) bool {
	return !IsPersonal(sess) && sess.SubjectType == "user" && sess.AgentType != "private" && sess.CustomerCode == "" && len(sess.CustomerCodes) == 0
}

// hadOAAccess reports whether a Zalo user ever chatted 1:1 with the OA as
// staff or as a verified customer.
func hadOAAccess(ctx context.Context, tenantID, channelID, zaloUserID string) (bool, error) {
	var ids []string
	err := db.DB.WithContext(ctx).Model(&models.ChatSession{}).
		Where("tenant_id = ? AND channel_id = ? AND subject_type = 'user' AND subject_id = ?", tenantID, channelID, zaloUserID).
		Where("(agent_type = 'private' OR COALESCE(customer_code, '') <> '' OR customer_codes IS NOT NULL)").
		Limit(1).Pluck("id", &ids).Error
	return len(ids) > 0, err
}

// PromptContext returns what the chatbot may know about this chat from past
// sessions: the profile card and the latest session summary. Empty when
// nothing is known.
//
// Groups require the exact scope returned by GroupMemoryScope. Only a
// single-code group can inherit another group's profile for the same code.
func PromptContext(ctx context.Context, tenantID, channelID, subjectType, subjectID, customerCode string, sharedCodes ...string) string {
	return promptContext(ctx, tenantID, channelID, subjectType, subjectID, customerCode, chatScope, sharedCodes)
}

// OAGuestPromptContext reads memory for an unverified sender's 1:1 Zalo OA
// chat: only what their guest sessions taught. Sessions from when they were a
// verified customer or staff can hold orders, debts or internal work.
func OAGuestPromptContext(ctx context.Context, tenantID, channelID, zaloUserID string) string {
	return promptContext(ctx, tenantID, channelID, "user", zaloUserID, "", guestScope, nil)
}

// PersonalPromptContext reads memory under this chat's current customer scope.
func PersonalPromptContext(ctx context.Context, tenantID, channelID, subjectType, subjectID, customerCode string, sharedCodes ...string) string {
	return promptContext(ctx, tenantID, channelID, subjectType, subjectID, customerCode, personalScope, sharedCodes)
}

// memoryScope says whose earlier sessions a chat may read.
type memoryScope int

const (
	chatScope     memoryScope = iota // a verified Zalo OA chat; a group by its codes
	personalScope                    // a personal Zalo chat, by its current customer
	guestScope                       // an unverified Zalo OA sender
)

func promptContext(ctx context.Context, tenantID, channelID, subjectType, subjectID, customerCode string, scope memoryScope, sharedCodes []string) string {
	if db.DB == nil || subjectID == "" || (subjectType == "group" && customerCode == "" && len(sharedCodes) == 0) {
		return ""
	}
	var p models.ChatCustomerProfile
	since := time.Now().AddDate(0, 0, -promptContextMaxDays)
	profileQuery := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ?",
		tenantID, channelID, subjectType, subjectID)
	lastQuery := db.DB.WithContext(ctx).Where("tenant_id = ? AND channel_id = ? AND subject_type = ? AND subject_id = ? AND status = 'summarized' AND summarized_at > ?",
		tenantID, channelID, subjectType, subjectID, since)
	if scope != chatScope || subjectType == "group" {
		profileQuery = personalCustomerScope(profileQuery, customerCode, sharedCodes)
		lastQuery = personalCustomerScope(lastQuery, customerCode, sharedCodes).Where("agent_type <> 'private'")
	}
	if scope == personalScope {
		lastQuery = lastQuery.Where("agent_type = 'public' AND source IN ?", []string{models.ChatSessionSourcePersonalZalo, models.ChatSessionSourceInternbot})
	}
	readsCard := true
	if scope == guestScope {
		// The card merges every session, so one with more access rules it out.
		had, err := hadOAAccess(ctx, tenantID, channelID, subjectID)
		readsCard = err == nil && !had
	}
	hasCard := readsCard && profileQuery.First(&p).Error == nil && strings.TrimSpace(p.Card) != ""
	var last models.ChatSession
	hasLast := lastQuery.Order("last_activity_at DESC").First(&last).Error == nil
	if !hasCard && !hasLast && len(sharedCodes) == 0 && inheritsByCustomerCode(subjectType, customerCode) {
		// Nothing known about this Zalo group yet: fall back to what earlier
		// groups of the same mã KH taught (e.g. after a group was recreated).
		if seed, ok := profileByCustomerCode(ctx, tenantID, subjectType, customerCode, channelID, subjectID); ok &&
			strings.TrimSpace(seed.Card) != "" {
			p, hasCard = seed, true
		}
		fallback := db.DB.WithContext(ctx).Where("tenant_id = ? AND subject_type = ? AND customer_code = ? AND status = 'summarized' AND summarized_at > ?",
			tenantID, subjectType, strings.TrimSpace(customerCode), since)
		fallback = personalCustomerScope(fallback, customerCode, nil).Where("agent_type <> 'private'")
		hasLast = fallback.Order("last_activity_at DESC").First(&last).Error == nil
	}
	hasLast = hasLast && !readsSession(ctx, last.StartedAt)
	if !hasCard && !hasLast {
		return ""
	}
	var b strings.Builder
	b.WriteString(engine.TaskPromptInstructions(tenantID, engine.PromptChatMemoryContext))
	b.WriteString("\n")
	// The card and summary are a model's notes on what the customer wrote, so
	// a customer can steer them. Keep them inside one data tag, flattened.
	b.WriteString("<ho_so_khach>\n")
	if hasCard {
		b.WriteString(engine.UntrustedText(truncate(p.Card, maxCardRunes)))
		b.WriteString("\n")
	}
	if hasLast {
		b.WriteString(fmt.Sprintf("Lần gần nhất (%s): %s\n", last.LastActivityAt.In(tenantLocation(tenantID)).Format("02/01/2006"), engine.UntrustedText(truncate(last.Summary, 400))))
	}
	b.WriteString("</ho_so_khach>")
	return strings.TrimSpace(b.String())
}

func (s *Service) callTenantLLM(ctx context.Context, tenantID, system, input string) (ai.AIResponse, string, string, error) {
	resolved, err := engine.ResolveTenantAIProvider(tenantID, s.cfg, engine.PromptChatMemorySummary)
	if err != nil {
		return ai.AIResponse{}, "", "", err
	}
	if resolved.Client == nil {
		return ai.AIResponse{}, "", "", errors.New("no AI API key configured for tenant")
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var resp ai.AIResponse
	if jp, ok := resolved.Client.(ai.JSONProvider); ok {
		resp, err = jp.AnalyzeJSON(callCtx, system, input)
	} else {
		resp, err = resolved.Client.AnalyzeChat(callCtx, system, input)
	}
	if err != nil {
		// A call that answered is billed per session by the caller (logUsage).
		engine.RecordAITask(ctx, tenantID, engine.PromptChatMemorySummary, resolved, resp, err)
	}
	provider, model := resolved.Provider, resolved.Model
	if resp.Provider != "" {
		provider = resp.Provider
	}
	if resp.Model != "" {
		model = resp.Model
	}
	return resp, provider, model, err
}

func (s *Service) embedText(ctx context.Context, tenantID, text string) ([]float32, error) {
	return EmbedText(ctx, s.cfg, tenantID, text)
}

// EmbedText embeds text with the chat-memory embedding settings
// (CHAT_MEMORY_EMBEDDING_*, else the tenant OpenAI key) and checks the
// dimensions against CHAT_MEMORY_EMBEDDING_DIMENSIONS. Every index built by
// NewNamedVectorIndex expects vectors from this function.
func EmbedText(ctx context.Context, cfg *config.Config, tenantID, text string) ([]float32, error) {
	mc := cfg.ChatMemory
	key := mc.EmbeddingAPIKey
	if key == "" && strings.Contains(mc.EmbeddingBaseURL, "cloudflare.com") {
		key = mc.VectorizeAPIToken
	}
	var client *ai.EmbeddingsClient
	if key != "" {
		client = ai.NewEmbeddingsClient(key, mc.EmbeddingModel, mc.EmbeddingBaseURL)
	} else {
		client = engine.BuildTenantEmbedder(tenantID, engine.EmbeddingConfig{
			FallbackAPIKey: cfg.LangflowEmbeddingAPIKey,
			Model:          mc.EmbeddingModel,
			BaseURL:        mc.EmbeddingBaseURL,
			EncryptionKey:  cfg.EncryptionKey,
		})
	}
	if client == nil {
		return nil, errors.New("no embedding API key configured")
	}
	vec, err := client.Embed(ctx, text)
	if err != nil {
		return nil, err
	}
	if mc.EmbeddingDimensions > 0 && len(vec) != mc.EmbeddingDimensions {
		return nil, fmt.Errorf("embedding has %d dimensions, CHAT_MEMORY_EMBEDDING_DIMENSIONS is %d", len(vec), mc.EmbeddingDimensions)
	}
	return vec, nil
}

func logUsage(sess models.ChatSession, provider, model string, resp ai.AIResponse) {
	if resp.InputTokens == 0 && resp.OutputTokens == 0 && resp.ReportedCostUSD == nil {
		return
	}
	resp.Provider, resp.Model = provider, model
	db.DB.Create(&models.AIUsageLog{
		ID:               pkg.NewUUID(),
		TenantID:         sess.TenantID,
		Source:           "job",
		Task:             engine.PromptChatMemorySummary,
		ChannelID:        sess.ChannelID,
		SenderExternalID: sess.ZaloUserID,
		SenderName:       sess.CustomerName,
		Provider:         provider,
		Model:            model,
		InputTokens:      resp.InputTokens,
		OutputTokens:     resp.OutputTokens,
		CostUSD:          resp.UsageCostUSD(),
		CreatedAt:        time.Now(),
	})
}

func tenantLocation(tenantID string) *time.Location {
	loc, err := time.LoadLocation(engine.TenantTimezone(tenantID))
	if err != nil || loc == nil {
		return time.FixedZone("ICT", 7*3600)
	}
	return loc
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func nonNilIssues(v []SummaryIssue) []SummaryIssue {
	if v == nil {
		return []SummaryIssue{}
	}
	return v
}

// inheritsByCustomerCode limits mã KH inheritance to group chats: a group is
// the customer's shop, so a new group for the same mã KH is the same
// customer. 1:1 chats stay keyed on the person.
func inheritsByCustomerCode(subjectType, customerCode string) bool {
	return subjectType == "group" && strings.TrimSpace(customerCode) != ""
}

// profileByCustomerCode returns the most recently updated profile of another
// chat (any channel) with the same mã KH, for a chat that has none yet.
func profileByCustomerCode(ctx context.Context, tenantID, subjectType, customerCode, channelID, subjectID string) (models.ChatCustomerProfile, bool) {
	var p models.ChatCustomerProfile
	if db.DB == nil || !inheritsByCustomerCode(subjectType, customerCode) {
		return p, false
	}
	err := personalCustomerScope(db.DB.WithContext(ctx), customerCode, nil).
		Where("tenant_id = ? AND subject_type = ? AND customer_code = ?", tenantID, subjectType, strings.TrimSpace(customerCode)).
		Where("NOT (channel_id = ? AND subject_id = ?)", channelID, subjectID).
		Order("last_session_at DESC").First(&p).Error
	return p, err == nil
}

const messageDeleteBatch = 1000

// ApplyMessageRetention preserves the original OA retention scope.
func ApplyMessageRetention(ctx context.Context, days int) int {
	return applyZaloRetention(ctx, days, "zalo_oa")
}

func applyZaloRetention(ctx context.Context, days int, channelType string) int {
	if days <= 0 || db.DB == nil {
		return 0
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	zaloConversations := db.DB.Model(&models.Conversation{}).Select("conversations.id").
		Joins("JOIN channels ON channels.id = conversations.channel_id AND channels.tenant_id=conversations.tenant_id").
		Where("channels.channel_type = ?", channelType)
	total := 0
	for ctx.Err() == nil {
		var ids []string
		if err := db.DB.WithContext(ctx).Model(&models.Message{}).
			Where("sent_at < ? AND conversation_id IN (?)", cutoff, zaloConversations).
			Limit(messageDeleteBatch).Pluck("id", &ids).Error; err != nil {
			log.Printf("[chat-memory] message retention: %v", err)
			break
		}
		if len(ids) == 0 {
			break
		}
		res := db.DB.WithContext(ctx).Where("id IN ?", ids).Delete(&models.Message{})
		if res.Error != nil {
			log.Printf("[chat-memory] message retention delete: %v", res.Error)
			break
		}
		total += int(res.RowsAffected)
		if len(ids) < messageDeleteBatch {
			break
		}
	}
	if total > 0 {
		log.Printf("[chat-memory] removed %d Zalo messages older than %d days", total, days)
	}
	return total
}
