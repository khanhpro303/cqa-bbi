package models

import "time"

// Audiences of an access tag. Internal and external are separate on purpose:
// a customer never reads anything that is not marked external.
const (
	// AccessDepartment is readable by staff of the listed departments.
	AccessDepartment = "department"
	// AccessInternal is readable by every active staff member.
	AccessInternal = "internal"
	// AccessExternal is written for customers. Staff can read it too.
	AccessExternal = "external"
)

// KnowledgeAccessTag says who may read the documents carrying one access tag.
// A tag without a row opens nothing.
type KnowledgeAccessTag struct {
	TenantID string `gorm:"type:char(36);primaryKey" json:"-"`
	// Tag is normalized (knowledge.NormalizeTag), without the "quyen/" prefix.
	Tag      string `gorm:"type:varchar(48) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;primaryKey" json:"tag"`
	Audience string `gorm:"type:varchar(20);not null" json:"audience"`
	// Departments are normalized InternalWorkStaffProfile.Department values,
	// used by the department audience only.
	Departments KnowledgeTagList `gorm:"type:json" json:"departments"`
	// Purpose says what the tag is for, to people and to the bot that writes
	// notes. It opens nothing. Nil was never set in the app: the vault's own
	// table may have words for it (KnowledgeRightsCopy).
	Purpose   *string   `gorm:"type:varchar(300)" json:"purpose"`
	UpdatedBy string    `gorm:"type:varchar(255)" json:"updated_by"`
	CreatedAt time.Time `gorm:"not null" json:"created_at"`
	UpdatedAt time.Time `gorm:"not null" json:"updated_at"`
}

func (KnowledgeAccessTag) TableName() string { return "knowledge_access_tags" }

// KnowledgeRightsCopy is how far the access tags of a tenant got into the table
// in its vault's MEMORY.md (drivekb.RequestRightsCopy). One per tenant.
type KnowledgeRightsCopy struct {
	TenantID string `gorm:"type:char(36);primaryKey" json:"-"`
	// FolderID is the folder this is about. It says nothing about another one.
	FolderID string `gorm:"type:varchar(128);not null;default:''" json:"-"`
	// Removed are the tags deleted in the app that may still be in the table.
	Removed KnowledgeTagList `gorm:"type:json" json:"-"`
	// Asked counts the requests, so that a copy that ends knows whether it has
	// seen the last one.
	Asked int `gorm:"not null;default:0" json:"-"`
	// Attempts counts the tries since the last request.
	Attempts int `gorm:"not null;default:0" json:"-"`
	// NextAt is when to copy next, nil when nothing waits.
	NextAt   *time.Time `gorm:"index" json:"next_at"`
	CopiedAt *time.Time `json:"copied_at"`
	// Error is why the last try failed, a code the UI translates.
	Error     string    `gorm:"type:varchar(60);not null;default:''" json:"error"`
	UpdatedAt time.Time `gorm:"not null" json:"-"`
}

func (KnowledgeRightsCopy) TableName() string { return "knowledge_rights_copies" }

// DriveKnowledgeSource is the Google Drive folder a tenant reads Markdown
// notes from (package drivekb). One per tenant.
type DriveKnowledgeSource struct {
	TenantID string `gorm:"type:char(36);primaryKey" json:"-"`
	// CredentialsEncrypted is the Google service-account JSON. It is empty
	// after a disconnect; the row stays until its files are purged.
	CredentialsEncrypted []byte `gorm:"type:blob" json:"-"`
	ClientEmail          string `gorm:"type:varchar(255);not null;default:''" json:"client_email"`
	FolderID             string `gorm:"type:varchar(128);not null;default:''" json:"folder_id"`
	FolderName           string `gorm:"type:varchar(255);not null;default:''" json:"folder_name"`
	// SharedDriveID is set when the folder lives in a shared drive.
	SharedDriveID string `gorm:"type:varchar(128);not null;default:''" json:"-"`
	Enabled       bool   `gorm:"not null;default:false" json:"enabled"`
	// GoogleGuard also checks whom each note is shared with on Google Drive,
	// for staff who linked a Google account (drivekb.Rules).
	GoogleGuard bool `gorm:"not null;default:false" json:"google_guard"`

	// The limits have no column default: gorm would store it in place of a
	// chosen 0 (midnight).
	MaxFileKB int `gorm:"not null" json:"max_file_kb"`
	// Content is loaded between these hours in the tenant's timezone. Equal
	// hours mean all day.
	LoadFromHour int `gorm:"not null" json:"load_from_hour"`
	LoadToHour   int `gorm:"not null" json:"load_to_hour"`

	// PageToken is Google's bookmark in the change feed. Empty asks for a
	// complete listing.
	PageToken string `gorm:"type:varchar(255);not null;default:''" json:"-"`
	// SyncRequestedAt is set by "sync now" and cleared once everything that
	// was due has been handled.
	SyncRequestedAt *time.Time `json:"sync_requested_at"`
	CheckedAt       *time.Time `json:"checked_at"`
	// NextCheckAt delays the next check after an error.
	NextCheckAt  *time.Time `json:"-"`
	ReconciledAt *time.Time `json:"reconciled_at"`
	// Error is a code the UI translates (drivekb.Err*).
	Error      string `gorm:"type:varchar(60);not null;default:''" json:"error"`
	ErrorCount int    `gorm:"not null;default:0" json:"-"`

	// One worker holds the lease, so several app processes never sync the
	// same tenant at once.
	LeaseToken string     `gorm:"type:char(36);not null;default:''" json:"-"`
	LeaseUntil *time.Time `gorm:"index" json:"-"`
	CreatedAt  time.Time  `gorm:"not null" json:"created_at"`
	UpdatedAt  time.Time  `gorm:"not null" json:"updated_at"`
}

func (DriveKnowledgeSource) TableName() string { return "drive_knowledge_sources" }

// DriveKnowledgeFile is the ledger entry of one Markdown note, or of one
// folder on the way to it. A note is readable when it is not removed, its
// tags were read from the current version (TagsMD5 = MD5) and the reader
// holds one of LiveTags.
type DriveKnowledgeFile struct {
	TenantID   string    `gorm:"type:char(36);primaryKey" json:"-"`
	FileID     string    `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;primaryKey" json:"file_id"`
	ParentID   string    `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null;default:''" json:"-"`
	IsFolder   bool      `gorm:"not null;default:false" json:"-"`
	Name       string    `gorm:"type:varchar(512);not null" json:"name"`
	Path       string    `gorm:"type:text" json:"path"`
	SizeBytes  int64     `gorm:"not null;default:0" json:"size_bytes"`
	MD5        string    `gorm:"column:md5;type:char(32);not null;default:''" json:"-"`
	ModifiedAt time.Time `gorm:"not null" json:"modified_at"`
	// RemovedAt hides the note at once. Its data is purged after a grace
	// period, so a mistaken delete can be undone without loading again.
	RemovedAt *time.Time `gorm:"index" json:"removed_at"`

	// AccessTags and TopicTags come from the front matter of version TagsMD5.
	TagsMD5    string           `gorm:"column:tags_md5;type:char(32);not null;default:''" json:"-"`
	AccessTags KnowledgeTagList `gorm:"type:json" json:"access_tags"`
	TopicTags  KnowledgeTagList `gorm:"type:json" json:"topic_tags"`
	TagError   string           `gorm:"type:varchar(60);not null;default:''" json:"-"`
	// Departments is the "phong-ban" list of version TagsMD5, or of the last
	// version whose front matter could be read, for the staff settings
	// (drivekb.Departments). It never decides who may read.
	Departments KnowledgeTagList `gorm:"type:json" json:"-"`

	// LiveTags are the access tags of the loaded content. Losing a tag takes
	// effect at once; gaining one waits until that version is loaded, so a
	// new reader never sees the text from before they were added.
	LiveTags KnowledgeTagList `gorm:"type:json" json:"-"`
	// GoogleReaders is whom Google Drive shares the note with, as entries of
	// drivekb. NULL is unknown: the guard is off, or Google did not say.
	GoogleReaders *KnowledgeTagList `gorm:"type:json" json:"-"`
	// LoadedMD5 and Version identify the loaded content and its chunk set.
	// IndexKey names the vector store and embedding model it was loaded for;
	// another store or model loads the note again.
	LoadedMD5 string `gorm:"column:loaded_md5;type:char(32);not null;default:''" json:"-"`
	Version   string `gorm:"type:char(36);not null;default:''" json:"-"`
	IndexKey  string `gorm:"type:char(16);not null;default:''" json:"-"`
	// AttemptVersion is the chunk set of a load that did not finish. It is
	// kept until the next one, which reuses its embeddings.
	AttemptVersion string     `gorm:"type:char(36);not null;default:''" json:"-"`
	Title          string     `gorm:"type:varchar(255);not null;default:''" json:"title"`
	CharCount      int        `gorm:"not null;default:0" json:"char_count"`
	ChunkCount     int        `gorm:"not null;default:0" json:"chunk_count"`
	LoadedAt       *time.Time `json:"loaded_at"`

	Error      string     `gorm:"type:varchar(60);not null;default:''" json:"error"`
	RetryAt    *time.Time `json:"-"`
	RetryCount int        `gorm:"not null;default:0" json:"-"`
	CreatedAt  time.Time  `gorm:"not null" json:"-"`
	UpdatedAt  time.Time  `gorm:"not null" json:"-"`
}

func (DriveKnowledgeFile) TableName() string { return "drive_knowledge_files" }

// DriveKnowledgeChunk is one searchable passage. Vector is kept so that a
// passage whose text did not change is never embedded twice.
type DriveKnowledgeChunk struct {
	ID       string `gorm:"type:char(36);primaryKey"`
	TenantID string `gorm:"type:char(36);not null;index:idx_drivekb_chunk_file,priority:1;index:idx_drivekb_chunk_hash,priority:1"`
	FileID   string `gorm:"type:varchar(128) CHARACTER SET ascii COLLATE ascii_bin;not null;index:idx_drivekb_chunk_file,priority:2"`
	Version  string `gorm:"type:char(36);not null;index:idx_drivekb_chunk_file,priority:3"`
	Position int    `gorm:"not null"`
	// Heading is the path of headings above the passage ("A > B").
	Heading string `gorm:"type:varchar(500);not null;default:''"`
	Content string `gorm:"type:mediumtext;not null"`
	// Tags are the access tags the passage is indexed under, one vector each.
	Tags KnowledgeTagList `gorm:"type:json"`
	// EmbedHash identifies the embedded text and the embedding model.
	EmbedHash string    `gorm:"type:char(64);not null;index:idx_drivekb_chunk_hash,priority:2"`
	Vector    []byte    `gorm:"type:mediumblob"`
	CreatedAt time.Time `gorm:"not null"`
}

func (DriveKnowledgeChunk) TableName() string { return "drive_knowledge_chunks" }
