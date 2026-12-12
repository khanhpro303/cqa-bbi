package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
)

const (
	summaryJobTimeout = 30 * time.Minute
	summarySaveBudget = 10 * time.Second
	summaryPollPeriod = 3 * time.Second
	summaryQueued     = "queued"
	summaryMaxRunes   = 2 * MaxTextChars // Allow for overlap in the stored passages.
	summaryInputRunes = 24000
	summaryNotesRunes = 1200
	summaryFinalRunes = 4000
)

var (
	ErrSummaryNoText = errors.New("document has no extracted text")
	ErrSummaryNoAI   = errors.New("tenant AI provider has no credentials")
	ErrSummarySize   = errors.New("document exceeds the summary size limit")
	ErrSummaryBusy   = errors.New("summary workers are busy")
	summaryWorkers   = make(chan struct{}, 3)
)

// DocumentSummary is the reading view of a document, independent of its index.
type DocumentSummary struct {
	Status string `json:"status"`
	Text   string `json:"text,omitempty"`
	Error  string `json:"error,omitempty"`
}

func ReadDocumentSummary(doc *models.KnowledgeDocument) DocumentSummary {
	switch {
	case doc.Summary != "":
		return DocumentSummary{Status: StatusReady, Text: doc.Summary}
	case doc.SummaryStatus == StatusProcessing:
		return DocumentSummary{Status: StatusProcessing}
	case doc.SummaryStartedAt != nil:
		if time.Since(*doc.SummaryStartedAt) < summaryJobTimeout {
			return DocumentSummary{Status: StatusProcessing}
		}
		return DocumentSummary{Status: StatusFailed, Error: "summary_timeout"}
	case doc.SummaryStatus == summaryQueued:
		return DocumentSummary{Status: summaryQueued}
	case doc.SummaryStatus == StatusFailed || doc.SummaryAttempted:
		return DocumentSummary{Status: StatusFailed, Error: doc.SummaryError}
	default:
		return DocumentSummary{Status: "missing"}
	}
}

// StartDocumentSummary starts a manual request or returns the current job.
func StartDocumentSummary(ctx context.Context, doc *models.KnowledgeDocument, cfg *config.Config) (DocumentSummary, error) {
	current := ReadDocumentSummary(doc)
	if current.Status == StatusReady || current.Status == StatusProcessing || current.Status == summaryQueued {
		return current, nil
	}
	if doc.ChunkCount == 0 {
		return current, ErrSummaryNoText
	}
	if doc.CharCount > summaryMaxRunes {
		return current, ErrSummarySize
	}
	call, err := resolveDocumentSummaryCall(doc.TenantID, cfg)
	if err != nil {
		return current, err
	}
	return claimDocumentSummary(ctx, doc, cfg, call)
}

// RunDocumentSummaries picks up queued creates after their passages are saved.
// The queue is independent of indexing and remains available after a restart.
func RunDocumentSummaries(ctx context.Context, cfg *config.Config) {
	ticker := time.NewTicker(summaryPollPeriod)
	defer ticker.Stop()
	for ctx.Err() == nil {
		processDocumentSummaries(ctx, cfg)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func processDocumentSummaries(ctx context.Context, cfg *config.Config) {
	var docs []models.KnowledgeDocument
	expired := time.Now().Add(-summaryJobTimeout - summarySaveBudget)
	err := db.DB.WithContext(ctx).Omit("TextContent", "Summary").
		Where("(summary_status = ? AND (chunk_count > 0 OR status <> ?)) OR (summary_status = ? AND summary_started_at <= ?)",
			summaryQueued, StatusProcessing, StatusProcessing, expired).
		Order("summary_status, created_at, id").Limit(16).Find(&docs).Error
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[knowledge] read queued document summaries: %v", err)
		}
		return
	}
	for i := range docs {
		if ctx.Err() != nil {
			return
		}
		doc := &docs[i]
		if doc.SummaryStartedAt != nil {
			finishDocumentSummary(db.DB, *doc, *doc.SummaryStartedAt, "", context.DeadlineExceeded)
			continue
		}
		if _, err := claimDocumentSummary(ctx, doc, cfg, nil); errors.Is(err, ErrSummaryBusy) {
			return // Leave the remaining documents queued for the next poll.
		} else if err != nil && ctx.Err() == nil {
			log.Printf("[knowledge] claim summary for %s: %v", doc.ID, err)
		}
	}
}

func claimDocumentSummary(ctx context.Context, doc *models.KnowledgeDocument, cfg *config.Config, call summaryCall) (DocumentSummary, error) {
	select {
	case summaryWorkers <- struct{}{}:
	default:
		return DocumentSummary{}, ErrSummaryBusy
	}

	// MySQL's default datetime precision is milliseconds. Match the stored
	// claim in the completion update so an expired job can't replace a new one.
	started := time.Now().UTC().Truncate(time.Millisecond)
	claim := db.DB.WithContext(ctx).Model(&models.KnowledgeDocument{}).
		Where("tenant_id = ? AND id = ? AND summary_status = ?", doc.TenantID, doc.ID, doc.SummaryStatus).
		Where("(summary IS NULL OR summary = '') AND (summary_started_at IS NULL OR summary_started_at <= ?)", started.Add(-summaryJobTimeout))
	if doc.SummaryStatus == summaryQueued {
		claim = claim.Where("updated_at = ?", doc.UpdatedAt)
	}
	result := claim.UpdateColumns(map[string]interface{}{
		"summary_status": StatusProcessing, "summary_started_at": started, "summary_attempted": true, "summary_error": "",
	})
	if result.Error != nil {
		<-summaryWorkers
		return DocumentSummary{}, result.Error
	}
	if result.RowsAffected == 0 {
		<-summaryWorkers
		saved := models.KnowledgeDocument{}
		if err := db.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", doc.TenantID, doc.ID).First(&saved).Error; err != nil {
			return DocumentSummary{}, err
		}
		return ReadDocumentSummary(&saved), nil
	}
	job := *doc
	job.SummaryStartedAt = &started
	go runDocumentSummary(job, cfg, call)
	return DocumentSummary{Status: StatusProcessing}, nil
}

type summaryCall func(context.Context, string, string) (ai.AIResponse, error)

// recordedSummaryCall asks the summary model and bills each call to the
// knowledge summary task in the cost logs.
func recordedSummaryCall(tenantID string, resolved engine.TenantAIProvider) summaryCall {
	return func(ctx context.Context, system, input string) (ai.AIResponse, error) {
		resp, err := resolved.Client.AnalyzeChat(ctx, system, input)
		engine.RecordAITask(engine.WithAIUsageScope(ctx, engine.AIUsageScope{Source: "job"}), tenantID, engine.AITaskKnowledgeSummary, resolved, resp, err)
		return resp, err
	}
}

func resolveDocumentSummaryCall(tenantID string, cfg *config.Config) (summaryCall, error) {
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.AITaskKnowledgeSummary)
	if err != nil {
		return nil, err
	}
	if resolved.Client == nil {
		return nil, ErrSummaryNoAI
	}
	return recordedSummaryCall(tenantID, resolved), nil
}

func runDocumentSummary(doc models.KnowledgeDocument, cfg *config.Config, call summaryCall) {
	defer func() { <-summaryWorkers }()
	started := *doc.SummaryStartedAt
	ctx, cancel := context.WithDeadline(context.Background(), started.Add(summaryJobTimeout))
	defer cancel()

	summary, err := generateDocumentSummary(ctx, doc, cfg, call)
	finishDocumentSummary(db.DB, doc, started, summary, err)
}

func generateDocumentSummary(ctx context.Context, doc models.KnowledgeDocument, cfg *config.Config, call summaryCall) (string, error) {
	if doc.ChunkCount == 0 {
		return "", ErrSummaryNoText
	}
	if doc.CharCount > summaryMaxRunes {
		return "", ErrSummarySize
	}
	if call == nil {
		var err error
		call, err = resolveDocumentSummaryCall(doc.TenantID, cfg)
		if err != nil {
			return "", err
		}
	}
	var passages []string
	// Read only the passages that belong to the active claim. A text edit
	// replaces its passages and clears the claim in the same transaction.
	if err := db.DB.WithContext(ctx).Model(&models.KnowledgeChunk{}).
		Joins("JOIN knowledge_documents AS doc ON doc.id = knowledge_chunks.document_id AND doc.tenant_id = knowledge_chunks.tenant_id").
		Where("doc.tenant_id = ? AND doc.id = ? AND doc.summary_started_at = ?", doc.TenantID, doc.ID, doc.SummaryStartedAt).
		Order("knowledge_chunks.position, knowledge_chunks.id").Pluck("knowledge_chunks.content", &passages).Error; err != nil {
		return "", err
	}
	return summarizePassages(ctx, call, doc.TenantID, doc.Title, passages)
}

func finishDocumentSummary(database *gorm.DB, doc models.KnowledgeDocument, started time.Time, summary string, cause error) {
	status, code, message := StatusReady, "", ""
	if cause != nil {
		status = StatusFailed
		code, message = documentSummaryFailure(cause)
	}

	// Finalize even after a timeout. An edit or a newer claim invalidates this result.
	saveCtx, cancelSave := context.WithTimeout(context.Background(), summarySaveBudget)
	result := database.WithContext(saveCtx).Model(&models.KnowledgeDocument{}).
		Where("tenant_id = ? AND id = ? AND summary_status = ? AND summary_started_at = ?", doc.TenantID, doc.ID, StatusProcessing, started).
		UpdateColumns(map[string]interface{}{
			"summary": summary, "summary_status": status, "summary_error": code, "summary_started_at": nil,
		})
	cancelSave()
	if result.Error != nil {
		log.Printf("[knowledge] save summary outcome for %s: %v", doc.ID, result.Error)
		return
	}
	if result.RowsAffected == 0 || cause == nil {
		return
	}

	// Audit-log availability should not prevent the document from showing its outcome.
	logCtx, cancelLog := context.WithTimeout(context.Background(), summarySaveBudget)
	defer cancelLog()
	if err := database.WithContext(logCtx).Create(&models.ActivityLog{
		ID: pkg.NewUUID(), TenantID: doc.TenantID, UserEmail: "system",
		Action: "knowledge.document_summary.error", ResourceType: "knowledge_document", ResourceID: doc.ID,
		Detail: doc.Title, ErrorMessage: message, CreatedAt: time.Now(),
	}).Error; err != nil {
		log.Printf("[knowledge] write summary error activity for %s (%s): %v", doc.ID, code, err)
	}
}

func documentSummaryFailure(err error) (code, message string) {
	switch {
	case errors.Is(err, ErrSummaryNoText):
		return "summary_no_text", "Không có văn bản để tóm tắt."
	case errors.Is(err, ErrSummaryNoAI):
		return "summary_no_ai", "Chưa cấu hình khóa API cho AI."
	case errors.Is(err, ErrSummarySize):
		return "summary_too_large", "Tài liệu vượt giới hạn độ dài để tóm tắt."
	case errors.Is(err, context.DeadlineExceeded):
		return "summary_timeout", "Tác vụ tóm tắt quá thời gian."
	default:
		return "summary_failed", "Không tạo được bản tóm tắt AI."
	}
}

func summarizePassages(ctx context.Context, call summaryCall, tenantID, title string, passages []string) (string, error) {
	sections := summarySections(passages)
	if len(sections) == 0 {
		return "", ErrSummaryNoText
	}
	notesPrompt := engine.KnowledgeSummaryPrompt(tenantID, engine.KnowledgeSummaryNotesStep)

	// Reduce all sections in order before the final pass. Each round shrinks
	// the total size, including documents near the maximum extraction size.
	for len(sections) > 1 {
		notes := make([]string, len(sections))
		group, groupCtx := errgroup.WithContext(ctx)
		group.SetLimit(3)
		for i, section := range sections {
			if groupCtx.Err() != nil {
				break
			}
			group.Go(func() error {
				note, err := generateSummaryText(groupCtx, call, notesPrompt, title, section, summaryNotesRunes)
				notes[i] = note
				return err
			})
		}
		if err := group.Wait(); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		sections = summarySections(notes)
	}
	return generateSummaryText(ctx, call, engine.KnowledgeSummaryPrompt(tenantID, engine.KnowledgeSummaryFinalStep), title, sections[0], summaryFinalRunes)
}

// SummarizeProductPage uses the workspace's knowledge-summary model for the product preview.
func SummarizeProductPage(ctx context.Context, tenantID string, cfg *config.Config, productName string, page ScrapedPage) (string, error) {
	text := strings.TrimSpace(page.Text)
	if text == "" {
		return "", ErrSummaryNoText
	}
	resolved, err := engine.ResolveTenantAIProvider(tenantID, cfg, engine.AITaskKnowledgeSummary)
	if err != nil {
		return "", err
	}
	if resolved.Client == nil {
		return "", ErrSummaryNoAI
	}
	return generateSummaryText(ctx, recordedSummaryCall(tenantID, resolved),
		engine.KnowledgeSummaryPrompt(tenantID, engine.KnowledgeProductSummaryStep), productName, truncateRunes(text, summaryInputRunes), 1500)
}

// generateSummaryText runs one summary step with its full system prompt.
func generateSummaryText(ctx context.Context, call summaryCall, systemPrompt, title, content string, limit int) (string, error) {
	input, err := json.Marshal(map[string]string{"title": title, "content": content})
	if err != nil {
		return "", err
	}
	result, err := call(ctx, systemPrompt, string(input))
	if err != nil {
		return "", err
	}
	answer := strings.TrimSpace(result.Content)
	if answer == "" {
		return "", errors.New("empty AI summary")
	}
	return truncateRunes(answer, limit), nil
}

func summarySections(passages []string) []string {
	var sections []string
	var section strings.Builder
	size := 0
	for _, passage := range passages {
		for _, part := range splitLong(passage, summaryInputRunes) {
			n := utf8.RuneCountInString(part)
			if n == 0 {
				continue
			}
			if size > 0 && size+2+n > summaryInputRunes {
				sections = append(sections, section.String())
				section.Reset()
				size = 0
			}
			if size > 0 {
				section.WriteString("\n\n")
				size += 2
			}
			section.WriteString(part)
			size += n
		}
	}
	if size > 0 {
		sections = append(sections, section.String())
	}
	return sections
}
