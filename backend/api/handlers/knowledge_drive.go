package handlers

import (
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

const driveFilesPerPage = 50

// DriveKnowledge serves the Drive tab of the knowledge page: the connected
// folder, its notes and which access tag opens them to whom.
type DriveKnowledge struct{ service *drivekb.Service }

func NewDriveKnowledge(cfg *config.Config) *DriveKnowledge {
	return &DriveKnowledge{service: drivekb.New(cfg)}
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
	// GoogleEmail is empty until they link a Google account. The Google guard
	// does not check them before that.
	GoogleEmail string `json:"google_email"`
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
	departments, err := driveDepartments(c)
	if err != nil {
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
	unknown := make([]driveTagCount, 0, len(tagFiles))
	for tag, n := range tagFiles {
		unknown = append(unknown, driveTagCount{Tag: tag, Files: n})
	}
	slices.SortFunc(unknown, func(a, b driveTagCount) int { return strings.Compare(a.Tag, b.Tag) })
	c.JSON(http.StatusOK, gin.H{
		"source": src, "running": src.LeaseUntil != nil && src.LeaseUntil.After(time.Now()), "loaded_at": loadedAt,
		"states": states, "rights": saved, "unknown_tags": unknown, "departments": departments, "tag_prefix": drivekb.AccessTagPrefix,
		"members": members, "sharing": sharing,
	})
}

// driveNotes selects the ledger rows of notes that are still in the folder.
func driveNotes(c *gin.Context) *gorm.DB {
	return db.DB.WithContext(c.Request.Context()).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL", middleware.GetTenantID(c), false)
}

// driveDepartments lists the departments set on the Users page, by their
// normalized name, with how many members each has.
func driveDepartments(c *gin.Context) ([]driveDepartment, error) {
	var names []string
	if err := db.DB.WithContext(c.Request.Context()).Model(&models.InternalWorkStaffProfile{}).
		Joins("JOIN user_tenants ON user_tenants.tenant_id = internal_work_staff_profiles.tenant_id AND user_tenants.user_id = internal_work_staff_profiles.user_id").
		Where("internal_work_staff_profiles.tenant_id = ?", middleware.GetTenantID(c)).
		Order("internal_work_staff_profiles.user_id").Pluck("internal_work_staff_profiles.department", &names).Error; err != nil {
		return nil, err
	}
	out := []driveDepartment{}
	for _, name := range names {
		name = knowledge.NormalizeTag(name)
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
	return out, nil
}

func driveMembers(c *gin.Context) ([]driveMember, error) {
	out := []driveMember{}
	err := db.DB.WithContext(c.Request.Context()).Table("user_tenants AS m").
		Select("u.id AS user_id, u.name, u.email, COALESCE(p.department, '') AS department, COALESCE(g.email, '') AS google_email").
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

// Files lists the notes by state or text, or as one reader would see them:
// reader=member with a user_id, or a kind of reader (customer, staff, or
// department with a department). Kinds of staff stand for people who linked no
// Google account; only a member shows what the Google guard does.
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
	switch c.Query("reader") {
	case "":
	case "customer":
		reader = drivekb.Reader{Customer: true}
	case "staff":
		reader = drivekb.Reader{Staff: true, GoogleUnlinked: true}
	case "department":
		reader = drivekb.Reader{Staff: true, GoogleUnlinked: true, Department: c.Query("department")}
	case "member":
		reader, err = drivekb.MemberReader(ctx, db.DB, tenantID, c.Query("user_id"))
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_reader"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "query_failed"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_reader"})
		return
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
			URL: "https://drive.google.com/file/d/" + f.FileID + "/view",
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

func (h *DriveKnowledge) SaveRight(c *gin.Context) {
	var req struct {
		Tag         string   `json:"tag"`
		Audience    string   `json:"audience"`
		Departments []string `json:"departments"`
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
		TenantID: middleware.GetTenantID(c), Tag: tags[0], Audience: req.Audience, Departments: departments, UpdatedBy: middleware.GetUserEmail(c),
	}
	if err := db.DB.WithContext(c.Request.Context()).Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	logDrive(c, "knowledge.access_tag_saved", strings.TrimSpace(row.Tag+": "+row.Audience+" "+strings.Join(departments, ", ")))
	h.Get(c)
}

func (h *DriveKnowledge) DeleteRight(c *gin.Context) {
	tag := knowledge.NormalizeTag(c.Query("tag"))
	deleted := db.DB.WithContext(c.Request.Context()).Where("tenant_id = ? AND tag = ?", middleware.GetTenantID(c), tag).
		Delete(&models.KnowledgeAccessTag{})
	if deleted.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "save_failed"})
		return
	}
	if deleted.RowsAffected > 0 {
		logDrive(c, "knowledge.access_tag_deleted", tag)
	}
	h.Get(c)
}
