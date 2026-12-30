package drivekb

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// The vault as someone who teaches it sees it: read from Google Drive at that
// moment, so that nobody writes on top of a text they have not seen.

// Files directly in the connected folder that say how the vault works. Only
// the app itself adds lines to the last three (save.go).
const (
	vaultRules  = "AGENTS.md"
	vaultMemory = departmentsNote
	VaultIndex  = "INDEX.md"
	VaultMap    = "MOC.md"
	vaultLog    = "LOG.md"
)

const (
	// PendingTag is the vault's tag for a note whose rights nobody has decided
	// yet. It opens the note to no one.
	PendingTag = "cho-duyet"
	// archivedFolder starts the name of the folder for notes no longer in use.
	archivedFolder = "999-"
)

var ruleFiles = []string{vaultRules, vaultMemory, VaultIndex, VaultMap, vaultLog}

// SearchNotes finds passages for a trainer. In Zalo it looks only among the
// notes that Zalo may show, so that the others do not take their place.
func (s *Service) SearchNotes(ctx context.Context, tenantID string, who Trainer, text, exact string, limit int) (SearchResult, error) {
	asker := who.Asker
	if who.InZalo {
		asker = func(tx *gorm.DB) (Reader, error) {
			r, err := who.Asker(tx)
			if err != nil || !r.Staff || r.Customer {
				return Reader{}, err
			}
			return anyStaff, nil
		}
	}
	return s.Search(ctx, tenantID, Question{Text: text, Exact: exact, Asker: asker, Limit: limit})
}

// Trainer is who teaches the vault.
type Trainer struct {
	UserID string
	Asker  Asker
	// InZalo is a chat whose text others in the company may read, so it shows
	// only notes that are open to everyone who works here.
	InZalo bool
	// Page says that a draft made there can be shown on a page of the app: one
	// too long for Zalo, for customers, or that changes who reads the note.
	Page bool
}

// vaultView is what one trainer may know of the vault now.
type vaultView struct {
	src     models.DriveKnowledgeSource
	rules   Rules
	reader  Reader
	trainer Trainer
	files   []models.DriveKnowledgeFile
	// folders are the paths of the folders by ID, the connected one is "".
	folders map[string]string
}

func (s *Service) viewFor(ctx context.Context, tenantID string, who Trainer) (vaultView, error) {
	v := vaultView{trainer: who}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var sources []models.DriveKnowledgeSource
		if err := tx.Where("tenant_id = ? AND enabled = ?", tenantID, true).Limit(1).Find(&sources).Error; err != nil {
			return err
		}
		if len(sources) == 0 {
			return ErrNotConnected
		}
		v.src = sources[0]
		var err error
		if v.reader, err = who.Asker(tx); err != nil {
			return err
		}
		if v.rules, _, err = rulesOf(tx, tenantID); err != nil {
			return err
		}
		return tx.Where("tenant_id = ? AND removed_at IS NULL", tenantID).Order("path").Find(&v.files).Error
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return v, err
	}
	v.folders = map[string]string{v.src.FolderID: ""}
	for _, f := range v.files {
		if f.IsFolder {
			v.folders[f.FileID] = f.Path
		}
	}
	return v, nil
}

// canRead reports whether the trainer may see f where they are now.
func (v vaultView) canRead(f models.DriveKnowledgeFile) bool {
	return v.rules.CanRead(f, v.reader) && (!v.trainer.InZalo || v.rules.openToStaff(f))
}

// named lists the notes that a link to name may mean.
func (v vaultView) named(name string) (found []models.DriveKnowledgeFile) {
	key := noteKey(name)
	for _, f := range v.files {
		if !f.IsFolder && noteKey(f.Name) == key {
			found = append(found, f)
		}
	}
	return found
}

// knows reports whether the trainer may know what a link leads to.
func (v vaultView) knows(target string) bool {
	found := v.named(target)
	return len(found) > 0 && !slices.ContainsFunc(found, func(f models.DriveKnowledgeFile) bool {
		return !v.canRead(f) && !v.isRuleFile(f)
	})
}

// isRuleFile reports whether f is one of ruleFiles. That they exist is no
// secret to a trainer.
func (v vaultView) isRuleFile(f models.DriveKnowledgeFile) bool {
	return f.ParentID == v.src.FolderID && isRuleName(f.Name)
}

func isRuleName(name string) bool {
	return slices.ContainsFunc(ruleFiles, func(rule string) bool { return strings.EqualFold(rule, name) })
}

// ruleFileOf returns which of ruleFiles a note_id names, with or without .md.
// It is "" for the ID of a file, and for any other name.
func ruleFileOf(noteID string) string {
	name := strings.TrimSpace(noteID)
	for _, rule := range ruleFiles {
		if strings.EqualFold(name, rule) || strings.EqualFold(name+".md", rule) {
			return rule
		}
	}
	return ""
}

// RefuseRuleFile refuses a note_id that is the name, the ID or the link of one
// of the vault's own files, and says how to read it. It returns nil for any
// other.
func RefuseRuleFile(ctx context.Context, tenantID, noteID string) error {
	if rule := ruleFileOf(noteID); rule != "" {
		return refuseRuleFile(rule)
	}
	var files []models.DriveKnowledgeFile
	// The path of a file directly in the connected folder is its name.
	if err := db.DB.WithContext(ctx).Select("path").
		Where("tenant_id = ? AND file_id = ? AND is_folder = ? AND removed_at IS NULL", tenantID, idOf(noteID, "/file/d/"), false).
		Limit(1).Find(&files).Error; err != nil {
		return err
	}
	if len(files) == 1 && isRuleName(files[0].Path) {
		return refuseRuleFile(files[0].Path)
	}
	return nil
}

// refuseRuleFile says what the bot may do with a file of ruleFiles, which has
// no rights and opens as no note.
func refuseRuleFile(name string) error {
	name = strings.ToUpper(strings.TrimSuffix(strings.ToLower(name), ".md"))
	switch name + ".md" {
	case vaultRules, vaultMemory:
		return refuseNote("rule_file", "%[1]s.md là file nguyên tắc của kho, không phải ghi chú. Đọc bằng second_brain_read với file=%[1]s. App không cho bot sửa file này: người quản lý kho sửa trong Obsidian.", name)
	case vaultLog:
		return refuseNote("rule_file", "%s.md là nhật ký của kho, không phải ghi chú. App tự ghi khi lưu, bot không đọc và không sửa.", name)
	}
	return refuseNote("rule_file", "%[1]s.md là mục lục của kho, không phải ghi chú. Đọc bằng second_brain_read với file=%[1]s. Bot không sửa file này, app chỉ thêm dòng khi lưu ghi chú.", name)
}

// folder finds a folder by its path. New notes never go into the connected
// folder itself, which holds the vault's own files, nor among the archived.
func (v vaultView) folder(path string) (models.DriveKnowledgeFile, bool) {
	want := folderKey(path)
	for _, f := range v.files {
		if f.IsFolder && want != "" && folderKey(f.Path) == want && !archived(f.Path) {
			return f, true
		}
	}
	return models.DriveKnowledgeFile{}, false
}

func folderKey(path string) string {
	return strings.ToLower(norm.NFC.String(strings.Trim(strings.TrimSpace(path), "/")))
}

func archived(path string) bool {
	return slices.ContainsFunc(strings.Split(path, "/"), func(name string) bool { return strings.HasPrefix(name, archivedFolder) })
}

// ruleTexts finds the vault's own files as they are on Google Drive now.
func ruleTexts(ctx context.Context, client *driveClient, rootID string) (map[string]driveFile, error) {
	files, err := client.children(ctx, []string{rootID}, false)
	if err != nil {
		return nil, err
	}
	found := map[string]driveFile{}
	for _, f := range files {
		for _, name := range ruleFiles {
			if !f.isNote() || f.Trashed || !strings.EqualFold(f.Name, name) {
				continue
			}
			if _, again := found[name]; again {
				return nil, refuseNote("rule_file_not_unique", "Thư mục gốc có hai file %s, không biết theo file nào. Xoá bớt một file trên Google Drive rồi thử lại.", name)
			}
			found[name] = f
		}
	}
	return found, nil
}

// rulesVersion names the rules a draft was made by. It changes with them.
func rulesVersion(files map[string]driveFile) string {
	return digest(files[vaultRules].MD5, files[vaultMemory].MD5)[:12]
}

// Vault is what a trainer needs to know before they write a note.
type Vault struct {
	Rules, Memory string
	RulesVersion  string
	Folders       []string
	Tags          []models.KnowledgeAccessTag
	// CanEdit says that the app may write in the folder at all, CanCreate that
	// new notes can be made too.
	CanEdit, CanCreate bool
}

// editCheckWait is how long reading the vault waits for CanEdit.
const editCheckWait = 5 * time.Second

// askCanEdit asks beside other reads whether the notes in the folder of src may
// be changed. Without an answer it says yes: saving tells better.
func askCanEdit(ctx context.Context, client *driveClient, src models.DriveKnowledgeSource) <-chan bool {
	editable := make(chan bool, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, editCheckWait)
		defer cancel()
		ok, err := canEdit(ctx, client, src.FolderID)
		if err != nil {
			log.Printf("[drivekb] tenant=%s can edit: %v", src.TenantID, err)
		}
		editable <- ok || err != nil
	}()
	return editable
}

// Vault reads the rules of the vault.
func (s *Service) Vault(ctx context.Context, tenantID string, who Trainer) (Vault, error) {
	v, err := s.viewFor(ctx, tenantID, who)
	if err != nil {
		return Vault{}, err
	}
	client, err := s.sourceClient(v.src)
	if err != nil {
		return Vault{}, err
	}
	editable := askCanEdit(ctx, client, v.src)
	files, err := ruleTexts(ctx, client, v.src.FolderID)
	if err != nil {
		return Vault{}, err
	}
	if _, ok := files[vaultRules]; !ok {
		return Vault{}, refuseNote("no_rules", "Thư mục gốc của kho không có file %s nên bot không biết phải theo nguyên tắc nào. Thêm file đó rồi thử lại.", vaultRules)
	}
	out := Vault{RulesVersion: rulesVersion(files), Tags: v.rules.Tags}
	for name, into := range map[string]*string{vaultRules: &out.Rules, vaultMemory: &out.Memory} {
		f, ok := files[name]
		if !ok {
			continue
		}
		data, err := exactly(ctx, client, f)
		if err != nil {
			return Vault{}, err
		}
		*into = plainText(string(data))
	}
	for _, f := range v.files {
		if f.IsFolder && !archived(f.Path) {
			out.Folders = append(out.Folders, f.Path)
		}
	}
	author, err := s.authorFor(ctx, v.src)
	if err != nil {
		return Vault{}, err
	}
	out.CanEdit = <-editable
	out.CanCreate = out.CanEdit && author != nil
	return out, nil
}

// exactly downloads the version of a file that f describes.
func exactly(ctx context.Context, client *driveClient, f driveFile) ([]byte, error) {
	data, err := client.content(ctx, f.ID, 0, maxNoteBytes)
	if err == nil && checksum(data) != f.MD5 {
		err = errVersionChanged
	}
	return data, err
}

// Contents is the part of a table of contents that a trainer may know.
type Contents struct {
	Text string
	// Hidden counts the lines left out.
	Hidden int
}

// VaultContents reads VaultIndex or VaultMap.
func (s *Service) VaultContents(ctx context.Context, tenantID string, who Trainer, name string) (Contents, error) {
	v, err := s.viewFor(ctx, tenantID, who)
	if err != nil {
		return Contents{}, err
	}
	client, err := s.sourceClient(v.src)
	if err != nil {
		return Contents{}, err
	}
	files, err := ruleTexts(ctx, client, v.src.FolderID)
	if err != nil {
		return Contents{}, err
	}
	f, ok := files[name]
	if !ok {
		return Contents{}, refuseNote("not_found", "Thư mục gốc của kho không có file %s.", name)
	}
	data, err := exactly(ctx, client, f)
	if err != nil {
		return Contents{}, err
	}
	var out Contents
	out.Text, out.Hidden = linesFor(plainText(string(data)), v.knows)
	return out, nil
}

// LiveNote is a note as it is on Google Drive now. Text and rights come from
// the same bytes.
type LiveNote struct {
	// File is the note as the ledger would have it with this version loaded.
	File models.DriveKnowledgeFile
	// Text is the whole note, with its front matter, as plainText.
	Text string
	// Archived is a note that its own front matter puts out of use.
	Archived bool
	// Rights are what its access tags stand for, Open says that everyone who
	// works here may read it.
	Rights []models.KnowledgeAccessTag
	Open   bool

	data []byte
}

// ReadLive reads a note for a trainer. fileID may be its link.
func (s *Service) ReadLive(ctx context.Context, tenantID string, who Trainer, fileID string) (LiveNote, error) {
	v, err := s.viewFor(ctx, tenantID, who)
	if err != nil {
		return LiveNote{}, err
	}
	client, err := s.sourceClient(v.src)
	if err != nil {
		return LiveNote{}, err
	}
	return s.readLive(ctx, client, v, idOf(fileID, "/file/d/"))
}

func (s *Service) readLive(ctx context.Context, client *driveClient, v vaultView, fileID string) (LiveNote, error) {
	if rule := ruleFileOf(fileID); rule != "" {
		return LiveNote{}, refuseRuleFile(rule)
	}
	if !driveIDExpr.MatchString(fileID) {
		return LiveNote{}, ErrNoNote
	}
	for attempt := 0; ; attempt++ {
		f, err := client.file(ctx, fileID, sharingFields)
		if errors.Is(err, errNotFound) {
			return LiveNote{}, ErrNoNote
		}
		if err != nil {
			return LiveNote{}, err
		}
		parent, inVault := knownParent(f, v.folders)
		if !inVault || f.Trashed || f.hidden() || !f.isNote() {
			return LiveNote{}, ErrNoNote
		}
		if f.sizeBytes() > maxNoteBytes {
			return LiveNote{}, refuseNote("too_large", "Ghi chú này quá lớn để đọc trong chat.")
		}
		data, err := exactly(ctx, client, f)
		if errors.Is(err, errVersionChanged) && attempt < 2 {
			continue // someone is typing in it
		}
		if err != nil {
			return LiveNote{}, err
		}
		n := parseNote(data)
		note := LiveNote{Text: plainText(string(data)), Archived: strings.EqualFold(n.Status, "archived") || archived(v.folders[parent]), data: data, File: models.DriveKnowledgeFile{
			TenantID: v.src.TenantID, FileID: f.ID, ParentID: parent, Name: truncateRunes(f.Name, 512), Path: joinPath(v.folders[parent], f.Name),
			SizeBytes: f.sizeBytes(), MD5: f.MD5, TagsMD5: f.MD5, LoadedMD5: f.MD5, ModifiedAt: f.ModifiedTime,
			AccessTags: n.Access, LiveTags: n.Access, TagError: n.Err, Title: noteTitle(n, f.Name), CharCount: utf8.RuneCountInString(n.Body),
			GoogleReaders: googleReaders(f.Permissions, s.now()),
		}}
		note.Rights, note.Open = v.rightsOf(n.Access), v.rules.openToStaff(note.File)
		if v.canRead(note.File) {
			return note, nil
		}
		// A note without rights yet is open to nobody, but whoever had it
		// written here may go on with it, where nobody else looks on.
		if !v.trainer.InZalo && n.Err == "" && slices.Equal(n.Access, []string{PendingTag}) {
			mine, err := wroteNote(ctx, v.src, v.trainer.UserID, f.ID)
			if err != nil {
				return LiveNote{}, err
			}
			if mine {
				return note, nil
			}
		}
		if v.isRuleFile(note.File) {
			return LiveNote{}, refuseRuleFile(note.File.Name)
		}
		return LiveNote{}, ErrNoNote
	}
}

// wroteNote reports whether the app made the note on the word of userID.
func wroteNote(ctx context.Context, src models.DriveKnowledgeSource, userID, fileID string) (bool, error) {
	var n int64
	err := db.DB.WithContext(ctx).Model(&models.DriveNoteDraft{}).
		Where("tenant_id = ? AND file_id = ? AND user_id = ? AND folder_id = ? AND is_new = ? AND status = ?",
			src.TenantID, fileID, userID, src.FolderID, true, models.NoteSaved).Limit(1).Count(&n).Error
	return n > 0, err
}
