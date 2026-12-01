package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"gorm.io/gorm"
)

const (
	campaignOfferSourceMaxRunes = 24000
	campaignOfferUploadMaxBytes = 10 << 20
	campaignOfferMaxArchiveSize = 64 << 20
	campaignOfferScrapeTimeout  = 65 * time.Second
	campaignOfferExtractTimeout = 45 * time.Second
)

var (
	ErrCampaignOfferDocumentUnavailable = errors.New("campaign offer document is unavailable")
	ErrCampaignOfferSourceTooLong       = errors.New("campaign offer source is too long")
	errCampaignOfferArchiveTooLarge     = errors.New("expanded campaign offer archive is too large")
	// The built-in file parser does not take a context. Keep a slot occupied
	// until it finishes, even if the client's request has already timed out.
	campaignOfferExtractSlots = make(chan struct{}, 3)
)

type campaignOfferDocumentOption struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func campaignOfferDocuments(ctx context.Context, tenantID string) *gorm.DB {
	return db.DB.WithContext(ctx).Table("knowledge_documents AS d").
		Where("d.tenant_id = ? AND d.enabled = ? AND d.status = ? AND d.audience = ? AND d.archived_at IS NULL",
			tenantID, true, knowledge.StatusReady, knowledge.AudiencePublic)
}

func ListCampaignOfferDocuments(c *gin.Context) {
	query := campaignOfferDocuments(c.Request.Context(), middleware.GetTenantID(c))
	if id := strings.TrimSpace(c.Query("id")); id != "" {
		query = query.Where("d.id = ?", id)
	}
	if search := strings.TrimSpace(c.Query("q")); search != "" {
		if utf8.RuneCountInString(search) > 255 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_search"})
			return
		}
		query = query.Where("d.title LIKE ? ESCAPE '!'", "%"+escapeLike(search)+"%")
	}
	documents := make([]campaignOfferDocumentOption, 0)
	if err := query.Select("d.id, d.title").Order("d.title, d.id").Limit(200).Find(&documents).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"documents": documents})
}

// LoadCampaignOfferDocumentText reads the selected public document in stored
// order. It rechecks visibility every time the campaign uses the document.
func LoadCampaignOfferDocumentText(ctx context.Context, tenantID, documentID string) (string, error) {
	rows, err := campaignOfferDocuments(ctx, tenantID).Where("d.id = ?", documentID).
		Select("c.content").
		Joins("JOIN knowledge_chunks c ON c.document_id = d.id AND c.tenant_id = d.tenant_id").
		Order("c.position, c.id").Rows()
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var markdown strings.Builder
	runes := 0
	for rows.Next() {
		var chunk string
		if err := rows.Scan(&chunk); err != nil {
			return "", err
		}
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		if markdown.Len() > 0 {
			markdown.WriteString("\n\n")
			runes += 2
		}
		runes += utf8.RuneCountInString(chunk)
		if runes > campaignOfferSourceMaxRunes {
			return "", ErrCampaignOfferSourceTooLong
		}
		markdown.WriteString(chunk)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if markdown.Len() == 0 {
		return "", ErrCampaignOfferDocumentUnavailable
	}
	return markdown.String(), nil
}

func ScrapeCampaignOfferSource(c *gin.Context) {
	var request struct {
		URL string `json:"url"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	source, err := knowledge.ParseSourceURL(request.URL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_url"})
		return
	}
	client := configuredFirecrawlClient(c)
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), campaignOfferScrapeTimeout)
	defer cancel()
	page, err := client.ScrapePage(ctx, source.String())
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			c.JSON(http.StatusGatewayTimeout, gin.H{"error": "source_scrape_timeout"})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "source_scrape_failed", "message": err.Error()})
		return
	}
	writeCampaignOfferSource(c, page.Text, page.Title)
}

func ExtractCampaignOfferSource(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, campaignOfferUploadMaxBytes+(1<<20))
	fileHeader, err := c.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file_too_large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_required"})
		return
	}
	if fileHeader.Size > campaignOfferUploadMaxBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file_too_large"})
		return
	}
	name := filepath.Base(fileHeader.Filename)
	parser := tenantParser(middleware.GetTenantID(c))
	if !knowledge.SupportsExtension(parser, name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported_type", "supported": knowledge.AcceptedExtensions(parser)})
		return
	}
	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_unreadable"})
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, campaignOfferUploadMaxBytes+1))
	file.Close()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_unreadable"})
		return
	}
	if len(data) > campaignOfferUploadMaxBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "file_too_large"})
		return
	}
	if err := checkCampaignOfferArchive(name, data, campaignOfferMaxArchiveSize); err != nil {
		if errors.Is(err, errCampaignOfferArchiveTooLarge) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "archive_too_large"})
			return
		}
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "source_extraction_failed"})
		return
	}
	select {
	case campaignOfferExtractSlots <- struct{}{}:
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "source_extraction_busy"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), campaignOfferExtractTimeout)
	defer cancel()
	type extraction struct {
		text string
		err  error
	}
	result := make(chan extraction, 1)
	go func() {
		defer func() { <-campaignOfferExtractSlots }()
		text, _, _, err := knowledge.ExtractDocument(ctx, parser, name, data)
		result <- extraction{text: text, err: err}
	}()
	select {
	case <-ctx.Done():
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "source_extraction_timeout"})
	case extracted := <-result:
		if extracted.err != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "source_extraction_failed"})
			return
		}
		writeCampaignOfferSource(c, extracted.text, "")
	}
}

func checkCampaignOfferArchive(name string, data []byte, maxExpandedBytes uint64) error {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".docx", ".xlsx", ".pptx", ".odt", ".epub":
	default:
		return nil
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	remaining := maxExpandedBytes
	for _, entry := range archive.File {
		if entry.UncompressedSize64 > remaining {
			return errCampaignOfferArchiveTooLarge
		}
		remaining -= entry.UncompressedSize64
	}
	return nil
}

func writeCampaignOfferSource(c *gin.Context, raw, title string) {
	markdown := strings.TrimSpace(raw)
	if markdown == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "source_empty"})
		return
	}
	if utf8.RuneCountInString(markdown) > campaignOfferSourceMaxRunes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "source_too_long", "maxCharacters": campaignOfferSourceMaxRunes})
		return
	}
	c.JSON(http.StatusOK, struct {
		Markdown string `json:"markdown"`
		Title    string `json:"title,omitempty"`
	}{Markdown: markdown, Title: title})
}
