package handlers

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const driveFilesPerPage = 20

// DriveKnowledge serves the Drive tab of the knowledge page: the connected
// folder, its notes and which access tag opens them to whom.
type DriveKnowledge struct {
	service *drivekb.Service
	// googleReady: the app is registered with Google, so that an account can be
	// connected for new notes.
	googleReady bool
}

func NewDriveKnowledge(cfg *config.Config) *DriveKnowledge {
	return &DriveKnowledge{service: drivekb.New(cfg), googleReady: NewGoogleAuthHandler(cfg).enabled()}
}

type driveDepartment struct {
	Name   string `json:"name"`
	People int    `json:"people"`
}

type driveTagCount struct {
	Tag   string `json:"tag"`
	Files int    `json:"files"`
}

// driveMember is a person the admin can preview the notes as.
type driveMember struct {
	UserID     string `json:"user_id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Department string `json:"department"`
	// GoogleLinked is whether the Google guard checks them. Their address is
	// theirs alone: an admin can add people to a company without asking them.
	GoogleLinked bool `json:"google_linked"`
}

type driveRight struct {
	models.KnowledgeAccessTag
	Files int `json:"files"`
}

func (h *DriveKnowledge) Get(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	src, err := drivekb.GetSource(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	if src == nil {
		src = &models.DriveKnowledgeSource{
			MaxFileKB: drivekb.DefaultSettings.MaxFileKB, LoadFromHour: drivekb.DefaultSettings.LoadFromHour, LoadToHour: drivekb.DefaultSettings.LoadToHour,
		}
	}
	rights, err := drivekb.ListRights(ctx, db.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	// This runs again every few seconds while a sync works: only what the
	// states and counts need.
	var files []models.DriveKnowledgeFile
	if err := driveNotes(c).Select("md5", "tags_md5", "loaded_md5", "tag_error", "access_tags", "live_tags", "size_bytes", "error", "loaded_at", "google_readers").
		Find(&files).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	members, err := driveMembers(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	rules := drivekb.Rules{Tags: rights, GoogleGuard: src.GoogleGuard}
	// The sharing is known once the folder was listed with the guard on.
	var sharing *drivekb.SharingSummary
	if src.GoogleGuard && src.PageToken != "" {
		sharing = &drivekb.SharingSummary{}
	}
	known := drivekb.RightTags(rights)
	rightsCopy, err := drivekb.RightsCopyOf(ctx, src)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	states, tagFiles := map[string]int{}, map[string]int{}
	var loadedAt *time.Time
	for _, f := range files {
		states[drivekb.FileState(f, known, src.MaxFileKB)]++
		for _, tag := range f.AccessTags {
			tagFiles[tag]++
		}
		if sharing != nil && rules.Guards(f) {
			sharing.Add(f)
		}
		if f.LoadedAt != nil && (loadedAt == nil || f.LoadedAt.After(*loadedAt)) {
			loadedAt = f.LoadedAt
		}
	}
	saved := make([]driveRight, len(rights))
	for i, r := range rights {
		saved[i] = driveRight{KnowledgeAccessTag: r, Files: tagFiles[r.Tag]}
		delete(tagFiles, r.Tag)
	}
	// Not an unknown tag that waits for its rights: it has none on purpose.
	pending := driveTagCount{Tag: drivekb.PendingTag, Files: tagFiles[drivekb.PendingTag]}
	delete(tagFiles, drivekb.PendingTag)
	unknown := make([]driveTagCount, 0, len(tagFiles))
	for tag, n := range tagFiles {
		unknown = append(unknown, driveTagCount{Tag: tag, Files: n})
	}
	slices.SortFunc(unknown, func(a, b driveTagCount) int { return strings.Compare(a.Tag, b.Tag) })
	c.JSON(http.StatusOK, gin.H{
		"source": src, "running": src.LeaseUntil != nil && src.LeaseUntil.After(time.Now()), "loaded_at": loadedAt,
		"states": states, "rights": saved, "unknown_tags": unknown, "departments": driveDepartments(members), "tag_prefix": drivekb.AccessTagPrefix,
		"members": members, "sharing": sharing, "pending_tag": pending, "rights_copy": rightsCopy,
	})
}

// driveNotes selects the ledger rows of notes that are still in the folder.
func driveNotes(c *gin.Context) *gorm.DB {
	return db.DB.WithContext(c.Request.Context()).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL", middleware.GetTenantID(c), false)
}

// driveDepartments lists the departments set on the Users page, by their
// normalized name, with how many members each has.
func driveDepartments(members []driveMember) []driveDepartment {
	out := []driveDepartment{}
	for _, m := range members {
		name := knowledge.NormalizeTag(m.Department)
		if name == "" {
			continue
		}
		if i := slices.IndexFunc(out, func(d driveDepartment) bool { return d.Name == name }); i >= 0 {
			out[i].People++
		} else {
			out = append(out, driveDepartment{Name: name, People: 1})
		}
	}
	slices.SortFunc(out, func(a, b driveDepartment) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func driveMembers(c *gin.Context) ([]driveMember, error) {
	out := []driveMember{}
	err := db.DB.WithContext(c.Request.Context()).Table("user_tenants AS m").
		Select("u.id AS user_id, u.name, u.email, COALESCE(p.department, '') AS department, g.user_id IS NOT NULL AS google_linked").
		Joins("JOIN users AS u ON u.id = m.user_id").
		Joins("LEFT JOIN internal_work_staff_profiles AS p ON p.tenant_id = m.tenant_id AND p.user_id = m.user_id").
		Joins("LEFT JOIN google_identities AS g ON g.user_id = m.user_id").
		Where("m.tenant_id = ?", middleware.GetTenantID(c)).Order("u.name, u.email").Scan(&out).Error
	return out, err
}

// Save connects a folder, or changes only the limits when neither the folder
// nor the key file is sent.
func (h *DriveKnowledge) Save(c *gin.Context) {
	var req struct {
		Credentials  string `json:"credentials"`
		Folder       string `json:"folder"`
		MaxFileKB    int    `json:"max_file_kb"`
		LoadFromHour int    `json:"load_from_hour"`
		LoadToHour   int    `json:"load_to_hour"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	settings := drivekb.Settings{MaxFileKB: req.MaxFileKB, LoadFromHour: req.LoadFromHour, LoadToHour: req.LoadToHour}
	if !settings.Valid() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_settings"})
		return
	}
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	credentials, folder := strings.TrimSpace(req.Credentials), strings.TrimSpace(req.Folder)
	action, err := "knowledge.drive.settings_updated", error(nil)
	if credentials == "" && folder == "" {
		err = h.service.SaveSettings(ctx, tenantID, settings)
	} else {
		folderID, ok := drivekb.ParseFolderID(folder)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_folder"})
			return
		}
		action = "knowledge.drive.connected"
		err = h.service.Connect(ctx, tenantID, []byte(credentials), folderID, settings)
	}
	if err != nil {
		writeDriveError(c, err)
		return
	}
	logDrive(c, action, folder)
	h.Get(c)
}

func (h *DriveKnowledge) Disconnect(c *gin.Context) {
	if err := h.service.Disconnect(c.Request.Context(), middleware.GetTenantID(c)); err != nil {
		writeDriveError(c, err)
		return
	}
	logDrive(c, "knowledge.drive.disconnected", "")
	h.Get(c)
}

// SaveGoogleGuard switches the check of whom notes are shared with on Google.
func (h *DriveKnowledge) SaveGoogleGuard(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	if err := h.service.SetGoogleGuard(c.Request.Context(), middleware.GetTenantID(c), *req.Enabled); err != nil {
		writeDriveError(c, err)
		return
	}
	logDrive(c, "knowledge.drive.google_guard", strconv.FormatBool(*req.Enabled))
	h.Get(c)
}

func (h *DriveKnowledge) Sync(c *gin.Context) {
	if err := h.service.RequestSync(c.Request.Context(), middleware.GetTenantID(c)); err != nil {
		writeDriveError(c, err)
		return
	}
	logDrive(c, "knowledge.drive.sync_requested", "")
	c.JSON(http.StatusAccepted, gin.H{"requested": true})
}

func writeDriveError(c *gin.Context, err error) {
	var known *drivekb.CodeError
	switch {
	case errors.Is(err, drivekb.ErrNotConnected):
		c.JSON(http.StatusConflict, gin.H{"error": "not_connected"})
	case errors.As(err, &known):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": known.Code})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
	}
}

func logDrive(c *gin.Context, action, detail string) {
	db.LogActivity(middleware.GetTenantID(c), middleware.GetUserID(c), middleware.GetUserEmail(c), action, "knowledge_drive", "", detail, "", c.ClientIP())
}

type driveFileView struct {
	models.DriveKnowledgeFile
	State string `json:"state"`
	// Live is true when some reader gets this note now, possibly in an
	// older version while the new one waits.
	Live bool   `json:"live"`
	URL  string `json:"url"`
}

var errDriveReader = errors.New("unknown reader")

// driveReader is whom an admin previews the notes as: a member with their
// userID, or a kind of reader (customer, staff, or department with a
// department). Kinds of staff stand for people who linked no Google account;
// only a member shows what the Google guard does.
func driveReader(database *gorm.DB, tenantID, kind, userID, department string) (drivekb.Reader, error) {
	switch kind {
	case "customer":
		return drivekb.Reader{Customer: true}, nil
	case "staff":
		return drivekb.Reader{Staff: true, GoogleUnlinked: true}, nil
	case "department":
		return drivekb.Reader{Staff: true, GoogleUnlinked: true, Department: department}, nil
	case "member":
		reader, err := drivekb.MemberReader(database.Statement.Context, database, tenantID, userID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = errDriveReader
		}
		return reader, err
	}
	return drivekb.Reader{}, errDriveReader
}

func writeDriveReaderError(c *gin.Context, err error) {
	if errors.Is(err, errDriveReader) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_reader"})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
}

// Files lists the notes by state or text, or as one reader (driveReader) would
// see them.
func (h *DriveKnowledge) Files(c *gin.Context) {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	src, err := drivekb.GetSource(ctx, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	if src == nil {
		c.JSON(http.StatusOK, gin.H{"items": []driveFileView{}, "total": 0})
		return
	}
	rights, err := drivekb.ListRights(ctx, db.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	known := drivekb.RightTags(rights)
	rules := drivekb.Rules{Tags: rights, GoogleGuard: src.GoogleGuard}
	var reader drivekb.Reader
	if c.Query("reader") != "" {
		if reader, err = driveReader(db.DB.WithContext(ctx), tenantID, c.Query("reader"), c.Query("user_id"), c.Query("department")); err != nil {
			writeDriveReaderError(c, err)
			return
		}
	}
	var files []models.DriveKnowledgeFile
	if err := driveNotes(c).Order("path, file_id").Find(&files).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
		return
	}
	state, search := c.Query("state"), knowledge.NormalizeTag(c.Query("q"))
	matched := []driveFileView{}
	for _, f := range files {
		view := driveFileView{
			DriveKnowledgeFile: f, State: drivekb.FileState(f, known, src.MaxFileKB), Live: drivekb.IsLive(f, known),
			URL: drivekb.FileURL(f.FileID),
		}
		if (c.Query("reader") != "" && !rules.CanRead(f, reader)) || (state != "" && view.State != state) ||
			(search != "" && !strings.Contains(knowledge.NormalizeTag(f.Path+" "+f.Title), search)) {
			continue
		}
		matched = append(matched, view)
	}
	page, _ := strconv.Atoi(c.Query("page"))
	start := min(max(page-1, 0)*driveFilesPerPage, len(matched))
	c.JSON(http.StatusOK, gin.H{
		"items": matched[start:min(start+driveFilesPerPage, len(matched))], "total": len(matched), "per_page": driveFilesPerPage,
	})
}

const maxDriveQuery = 500

type drivePassageView struct {
	FileID  string  `json:"file_id"`
	Name    string  `json:"name"`
	Path    string  `json:"path"`
	URL     string  `json:"url"`
	Heading string  `json:"heading"`
	Content string  `json:"content"`
	Score   float64 `json:"score"`
	ByWords bool    `json:"by_words"`
}

type driveClosedView struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
}

// Search tries what one reader (driveReader) would find. Trying it as someone
// else shows only the text that the admin may read too, and the names of the
// other notes: running this page is not a right to read every note.
func (h *DriveKnowledge) Search(c *gin.Context) {
	var req struct {
		Query      string `json:"query"`
		Reader     string `json:"reader"`
		UserID     string `json:"user_id"`
		Department string `json:"department"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" || utf8.RuneCountInString(query) > maxDriveQuery {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_query"})
		return
	}
	tenantID, adminID := middleware.GetTenantID(c), middleware.GetUserID(c)
	found, err := h.service.Search(c.Request.Context(), tenantID, drivekb.Question{
		Text: query, Limit: 5,
		Asker: func(tx *gorm.DB) (drivekb.Reader, error) {
			return driveReader(tx, tenantID, req.Reader, req.UserID, req.Department)
		},
		Viewer: func(tx *gorm.DB) (drivekb.Reader, error) {
			admin, err := driveReader(tx, tenantID, "member", adminID, "")
			if errors.Is(err, errDriveReader) {
				return drivekb.Reader{}, nil // not a member: reads nothing
			}
			return admin, err
		},
	})
	if err != nil {
		writeDriveReaderError(c, err)
		return
	}
	passages, closed := make([]drivePassageView, len(found.Passages)), make([]driveClosedView, len(found.Closed))
	for i, p := range found.Passages {
		passages[i] = drivePassageView{
			FileID: p.File.FileID, Name: p.File.Name, Path: p.File.Path, URL: drivekb.FileURL(p.File.FileID),
			Heading: p.Heading, Content: p.Content, Score: p.Score, ByWords: p.ByWords,
		}
	}
	for i, f := range found.Closed {
		closed[i] = driveClosedView{FileID: f.FileID, Name: f.Name, URL: drivekb.FileURL(f.FileID)}
	}
	c.JSON(http.StatusOK, gin.H{"passages": passages, "closed": closed, "problem": found.Problem})
}

func (h *DriveKnowledge) SaveRight(c *gin.Context) {
	var req struct {
		Tag         string   `json:"tag"`
		Audience    string   `json:"audience"`
		Departments []string `json:"departments"`
		// Purpose is left as it is when it is missing.
		Purpose *string `json:"purpose"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_body"})
		return
	}
	tags, err := knowledge.NormalizeTags([]string{strings.TrimPrefix(strings.TrimSpace(req.Tag), drivekb.AccessTagPrefix)})
	if err != nil || len(tags) != 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_tag"})
		return
	}
	if tags[0] == drivekb.PendingTag {
		// The bot gives it to notes that nobody may read yet.
		c.JSON(http.StatusBadRequest, gin.H{"error": "pending_tag"})
		return
	}
	changed := []string{"audience", "departments", "updated_by", "updated_at"}
	if req.Purpose != nil {
		purpose, err := drivekb.CleanPurpose(*req.Purpose)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_purpose"})
			return
		}
		req.Purpose, changed = &purpose, append(changed, "purpose")
	}
	departments := models.KnowledgeTagList{}
	switch req.Audience {
	case models.AccessInternal, models.AccessExternal:
	case models.AccessDepartment:
		for _, name := range req.Departments {
			name = knowledge.NormalizeTag(name)
			if name != "" && utf8.RuneCountInString(name) <= 120 && !slices.Contains(departments, name) {
				departments = append(departments, name)
			}
		}
		if len(departments) == 0 || len(departments) > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "departments_required"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_audience"})
		return
	}
	row := models.KnowledgeAccessTag{
		TenantID: middleware.GetTenantID(c), Tag: tags[0], Audience: req.Audience, Departments: departments, Purpose: req.Purpose,
		UpdatedBy: middleware.GetUserEmail(c),
	}
	if err := h.changeRights(c, func(tx *gorm.DB) (bool, []string, error) {
		return true, nil, tx.Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns(changed)}).Create(&row).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	logDrive(c, "knowledge.access_tag_saved", strings.TrimSpace(row.Tag+": "+row.Audience+" "+strings.Join(departments, ", ")))
	h.Get(c)
}

// changeRights changes the rights table and has it copied into the vault.
// change reports whether it changed a right and which tags it removed. The
// copy goes on after the answer: the rights count whether Google Drive takes it.
func (h *DriveKnowledge) changeRights(c *gin.Context, change func(tx *gorm.DB) (changed bool, removed []string, err error)) error {
	ctx, tenantID := c.Request.Context(), middleware.GetTenantID(c)
	changed := false
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		applied, removed, err := change(tx)
		if err != nil || !applied {
			return err
		}
		changed = true
		return h.service.RequestRightsCopy(tx, tenantID, removed...)
	})
	if err == nil && changed {
		go h.service.CopyRightsNow(context.WithoutCancel(ctx), tenantID)
	}
	return err
}

func (h *DriveKnowledge) DeleteRight(c *gin.Context) {
	tag := knowledge.NormalizeTag(c.Query("tag"))
	found := false
	if err := h.changeRights(c, func(tx *gorm.DB) (bool, []string, error) {
		deleted := tx.Where("tenant_id = ? AND tag = ?", middleware.GetTenantID(c), tag).Delete(&models.KnowledgeAccessTag{})
		found = deleted.RowsAffected > 0
		return found, []string{tag}, deleted.Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	if found {
		logDrive(c, "knowledge.access_tag_deleted", tag)
	}
	h.Get(c)
}
