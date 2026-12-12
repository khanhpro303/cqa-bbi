package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// KnowledgeDocument is one business document the chatbot may answer from
// (policies, warranty, shipping, product guides...). MySQL holds the
// extracted text and the chunks; the vector index only holds one embedding
// per chunk and can be rebuilt from MySQL at any time.
type KnowledgeDocument struct {
	ID       string `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID string `gorm:"type:char(36);not null;index:idx_kbdoc_tenant_status,priority:1" json:"tenant_id"`
	Title    string `gorm:"type:varchar(255);not null" json:"title"`
	FileName string `gorm:"type:varchar(255)" json:"file_name"`
	MimeType string `gorm:"type:varchar(100)" json:"mime_type"`
	// Source is "upload", "text", "url" or "astra_import".
	Source    string `gorm:"type:varchar(30);not null;default:'upload'" json:"source"`
	SourceURL string `gorm:"type:varchar(2048)" json:"source_url,omitempty"`
	SizeBytes int64  `json:"size_bytes"`
	// Audience is "public" (customer bot and staff bot) or "internal" (staff
	// bot only).
	Audience string `gorm:"type:varchar(20);not null;default:'public'" json:"audience"`
	Enabled  bool   `gorm:"not null;default:true" json:"enabled"`
	// Tags group documents by topic (for example "công nợ", "bảo hành").
	// A specialist agent with knowledge tags searches only documents that
	// carry one of them. Stored normalized (knowledge.NormalizeTags).
	Tags KnowledgeTagList `gorm:"type:json" json:"tags"`
	// Status: processing | ready | failed | archived.
	Status string `gorm:"type:varchar(20);not null;default:'processing';index:idx_kbdoc_tenant_status,priority:2" json:"status"`
	// Error is why the document failed, or a notice on a ready document
	// (for example "read with the built-in reader because Unstructured
	// failed").
	Error string `gorm:"type:text" json:"error,omitempty"`
	// Parser is how the source was read ("unstructured", "local", or "firecrawl").
	Parser string `gorm:"type:varchar(20)" json:"parser"`
	// TextContent preserves the original input for manually entered documents.
	TextContent *string `gorm:"type:mediumtext" json:"-"`
	// Summaries are loaded on the document detail endpoint only.
	Summary          string     `gorm:"type:text" json:"-"`
	SummaryStatus    string     `gorm:"type:varchar(20);not null;default:'';index" json:"summary_status,omitempty"`
	SummaryError     string     `gorm:"type:varchar(30);not null;default:''" json:"-"`
	SummaryAttempted bool       `gorm:"not null;default:false" json:"-"`
	SummaryStartedAt *time.Time `json:"-"`
	CharCount        int        `json:"char_count"`
	ChunkCount       int        `json:"chunk_count"`
	IndexedAt        *time.Time `json:"indexed_at"`
	IndexRetryAt     *time.Time `gorm:"index" json:"-"` // Next attempt for failed rows, claim expiry for processing rows.
	IndexRetryCount  int        `gorm:"not null;default:0" json:"-"`
	CreatedBy        string     `gorm:"type:varchar(255)" json:"created_by"`
	ArchivedAt       *time.Time `json:"archived_at"`
	CreatedAt        time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt        time.Time  `gorm:"not null" json:"updated_at"`
}

func (KnowledgeDocument) TableName() string { return "knowledge_documents" }

// KnowledgeTagList is a JSON array column that reads NULL (documents saved
// before tags existed) as an empty list and always encodes as an array.
type KnowledgeTagList []string

func (l *KnowledgeTagList) Scan(v interface{}) error {
	var raw []byte
	switch t := v.(type) {
	case nil:
		*l = KnowledgeTagList{}
		return nil
	case []byte:
		raw = t
	case string:
		raw = []byte(t)
	default:
		return fmt.Errorf("KnowledgeTagList: unsupported scan type %T", v)
	}
	if len(raw) == 0 {
		*l = KnowledgeTagList{}
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	*l = KnowledgeTagList(out)
	return nil
}

func (l KnowledgeTagList) Value() (driver.Value, error) {
	if len(l) == 0 {
		return "[]", nil
	}
	b, err := json.Marshal([]string(l))
	return string(b), err
}

func (l KnowledgeTagList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(l))
}

// KnowledgeChunk is one searchable passage of a document. Its ID is also the
// vector ID in the index.
type KnowledgeChunk struct {
	ID         string    `gorm:"type:char(36);primaryKey" json:"id"`
	TenantID   string    `gorm:"type:char(36);not null;index" json:"tenant_id"`
	DocumentID string    `gorm:"type:char(36);not null;index:idx_kbchunk_doc,priority:1" json:"document_id"`
	Position   int       `gorm:"not null;index:idx_kbchunk_doc,priority:2" json:"position"`
	Content    string    `gorm:"type:mediumtext;not null" json:"content"`
	Indexed    bool      `gorm:"not null;default:false" json:"indexed"`
	CreatedAt  time.Time `gorm:"not null" json:"created_at"`
}

func (KnowledgeChunk) TableName() string { return "knowledge_chunks" }

// KnowledgeDocumentImage is a tenant-owned attachment stored with its document.
type KnowledgeDocumentImage struct {
	ID         string            `gorm:"type:char(36);primaryKey" json:"id"`
	DocumentID string            `gorm:"type:char(36);not null;index:idx_kbimg_tenant_doc,priority:2" json:"document_id"`
	TenantID   string            `gorm:"type:char(36);not null;index:idx_kbimg_tenant_doc,priority:1" json:"-"`
	FileName   string            `gorm:"type:varchar(255)" json:"file_name"`
	Caption    string            `gorm:"type:varchar(500)" json:"caption"`
	MediaType  string            `gorm:"type:varchar(32);not null" json:"media_type"`
	Width      int               `gorm:"not null;default:0" json:"width"`
	Height     int               `gorm:"not null;default:0" json:"height"`
	Data       []byte            `gorm:"type:mediumblob;not null" json:"-"`
	Enabled    bool              `gorm:"not null;default:true" json:"enabled"`
	SortOrder  int               `gorm:"not null;default:0" json:"sort_order"`
	CreatedAt  time.Time         `gorm:"not null" json:"created_at"`
	UpdatedAt  time.Time         `gorm:"not null" json:"updated_at"`
	Document   KnowledgeDocument `gorm:"foreignKey:DocumentID;references:ID;constraint:OnDelete:CASCADE" json:"-"`
}

func (KnowledgeDocumentImage) TableName() string { return "knowledge_document_images" }
