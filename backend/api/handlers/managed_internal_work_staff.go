package handlers

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type managedWorkStaffProfile struct {
	JobTitle        string   `json:"job_title"`
	Department      string   `json:"department"`
	ManagerUserID   string   `json:"manager_user_id"`
	AssigneeUserIDs []string `json:"assignee_user_ids"`
}

var errManagedWorkStaffPolicy = errors.New("invalid staff policy")

func GetManagedInternalWorkStaff(c *gin.Context) {
	conn := db.DB.WithContext(c.Request.Context())
	tenantID := middleware.GetTenantID(c)
	profile, err := readManagedStaffProfile(conn, tenantID, c.Param("userId"))
	if err != nil {
		writeManagedWorkStaffError(c, err)
		return
	}
	departments, err := drivekb.Departments(c.Request.Context(), conn, tenantID)
	if err != nil {
		// The settings work without the list: the name is typed.
		log.Printf("[staff] tenant=%s departments: %v", tenantID, err)
	}
	c.JSON(http.StatusOK, struct {
		managedWorkStaffProfile
		// Departments are the names to choose from. None: the name is typed.
		Departments []string `json:"departments"`
		// DepartmentsUnreadable: the note with the list is broken, and
		// Departments is the last list that could be read.
		DepartmentsUnreadable bool `json:"departments_unreadable"`
	}{profile, departments.Names, departments.Unreadable})
}

type managedWorkStaffRow struct {
	UserID string `json:"user_id"`
	managedWorkStaffProfile
}

// ListManagedInternalWorkStaff returns the settings of every member at once,
// for the chart on the Users page. It only reads.
func ListManagedInternalWorkStaff(c *gin.Context) {
	conn := db.DB.WithContext(c.Request.Context())
	tenantID := middleware.GetTenantID(c)
	staff, err := listManagedStaffProfiles(conn, tenantID)
	if err != nil {
		writeManagedWorkStaffError(c, err)
		return
	}
	departments, err := drivekb.Departments(c.Request.Context(), conn, tenantID)
	if err != nil {
		log.Printf("[staff] tenant=%s departments: %v", tenantID, err)
	}
	c.JSON(http.StatusOK, gin.H{"staff": staff, "departments": departments.Names})
}

// listManagedStaffProfiles has one row per current member. Whoever has left
// is not in it, neither as a manager nor as an assignee.
func listManagedStaffProfiles(tx *gorm.DB, tenantID string) ([]managedWorkStaffRow, error) {
	var members []string
	if err := tx.Model(&models.UserTenant{}).Where("tenant_id = ?", tenantID).Order("user_id").Pluck("user_id", &members).Error; err != nil {
		return nil, err
	}
	var profiles []models.InternalWorkStaffProfile
	if err := tx.Where("tenant_id = ?", tenantID).Find(&profiles).Error; err != nil {
		return nil, err
	}
	var grants []models.InternalWorkAssignmentGrant
	if err := tx.Where("tenant_id = ?", tenantID).Order("assignee_user_id").Find(&grants).Error; err != nil {
		return nil, err
	}
	staff := make([]managedWorkStaffRow, len(members))
	rows := make(map[string]*managedWorkStaffRow, len(members))
	for i, id := range members {
		staff[i] = managedWorkStaffRow{UserID: id, managedWorkStaffProfile: managedWorkStaffProfile{AssigneeUserIDs: []string{}}}
		rows[id] = &staff[i]
	}
	for _, saved := range profiles {
		row := rows[saved.UserID]
		if row == nil {
			continue
		}
		row.JobTitle, row.Department = saved.JobTitle, saved.Department
		if rows[saved.ManagerUserID] != nil {
			row.ManagerUserID = saved.ManagerUserID
		}
	}
	for _, grant := range grants {
		if row := rows[grant.GrantorUserID]; row != nil && rows[grant.AssigneeUserID] != nil {
			row.AssigneeUserIDs = append(row.AssigneeUserIDs, grant.AssigneeUserID)
		}
	}
	return staff, nil
}

func SaveManagedInternalWorkStaff(c *gin.Context) {
	var profile managedWorkStaffProfile
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(&profile); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_staff_profile"})
		return
	}
	tenantID, userID := middleware.GetTenantID(c), c.Param("userId")
	actorID := middleware.GetUserID(c)
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var tenant models.Tenant
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
			return err
		}
		var actor models.UserTenant
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
			Where("tenant_id = ? AND user_id = ? AND role IN ?", tenantID, actorID, []string{"owner", "admin"}).Take(&actor).Error; err != nil {
			return err
		}
		return putManagedStaffProfile(tx, tenantID, userID, &profile)
	})
	if err != nil {
		writeManagedWorkStaffError(c, err)
		return
	}
	db.LogActivity(tenantID, actorID, middleware.GetUserEmail(c), "internal_work.staff_policy_updated", "user", userID, "", "", c.ClientIP())
	c.JSON(http.StatusOK, profile)
}

func readManagedStaffProfile(tx *gorm.DB, tenantID, userID string) (managedWorkStaffProfile, error) {
	result := managedWorkStaffProfile{AssigneeUserIDs: []string{}}
	var member models.UserTenant
	if err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Take(&member).Error; err != nil {
		return result, err
	}
	var saved models.InternalWorkStaffProfile
	err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Take(&saved).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return result, err
	}
	result.JobTitle, result.Department, result.ManagerUserID = saved.JobTitle, saved.Department, saved.ManagerUserID
	return result, tx.Model(&models.InternalWorkAssignmentGrant{}).
		Where("tenant_id = ? AND grantor_user_id = ?", tenantID, userID).
		Order("assignee_user_id").Pluck("assignee_user_id", &result.AssigneeUserIDs).Error
}

func putManagedStaffProfile(tx *gorm.DB, tenantID, userID string, profile *managedWorkStaffProfile) error {
	profile.JobTitle = strings.TrimSpace(profile.JobTitle)
	profile.Department = strings.TrimSpace(profile.Department)
	profile.ManagerUserID = strings.TrimSpace(profile.ManagerUserID)
	if utf8.RuneCountInString(profile.JobTitle) > 120 || utf8.RuneCountInString(profile.Department) > 120 || len(profile.AssigneeUserIDs) > 100 {
		return errManagedWorkStaffPolicy
	}
	// The tenant row serializes profile updates so two simultaneous manager
	// assignments cannot introduce a cycle.
	var members []string
	if err := tx.Model(&models.UserTenant{}).Where("tenant_id = ?", tenantID).Pluck("user_id", &members).Error; err != nil {
		return err
	}
	memberIDs := make(map[string]bool, len(members))
	for _, member := range members {
		memberIDs[member] = true
	}
	if !memberIDs[userID] {
		return gorm.ErrRecordNotFound
	}
	if profile.ManagerUserID != "" {
		if !memberIDs[profile.ManagerUserID] {
			return errManagedWorkStaffPolicy
		}
		if err := checkManagedStaffManagerChain(tx, tenantID, userID, profile.ManagerUserID); err != nil {
			return err
		}
	}
	grants := make([]models.InternalWorkAssignmentGrant, 0, len(profile.AssigneeUserIDs))
	ids := make([]string, 0, len(profile.AssigneeUserIDs))
	seen := make(map[string]bool)
	for _, id := range profile.AssigneeUserIDs {
		id = strings.TrimSpace(id)
		if !memberIDs[id] {
			return errManagedWorkStaffPolicy
		}
		if !seen[id] {
			grants = append(grants, models.InternalWorkAssignmentGrant{TenantID: tenantID, GrantorUserID: userID, AssigneeUserID: id})
			ids = append(ids, id)
			seen[id] = true
		}
	}
	profile.AssigneeUserIDs = ids
	saved := models.InternalWorkStaffProfile{
		TenantID: tenantID, UserID: userID, JobTitle: profile.JobTitle,
		Department: profile.Department, ManagerUserID: profile.ManagerUserID,
	}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"job_title", "department", "manager_user_id", "updated_at"}),
	}).Create(&saved).Error; err != nil {
		return err
	}
	if err := tx.Where("tenant_id = ? AND grantor_user_id = ?", tenantID, userID).Delete(&models.InternalWorkAssignmentGrant{}).Error; err != nil {
		return err
	}
	if len(grants) > 0 {
		return tx.Create(&grants).Error
	}
	return nil
}

func checkManagedStaffManagerChain(tx *gorm.DB, tenantID, userID, managerID string) error {
	var existing []models.InternalWorkStaffProfile
	if err := tx.Select("user_id", "manager_user_id").Where("tenant_id = ?", tenantID).Find(&existing).Error; err != nil {
		return err
	}
	managers := make(map[string]string, len(existing))
	for _, staff := range existing {
		managers[staff.UserID] = staff.ManagerUserID
	}
	seen := map[string]bool{userID: true}
	for current := managerID; current != ""; current = managers[current] {
		if seen[current] {
			return errManagedWorkStaffPolicy
		}
		seen[current] = true
	}
	return nil
}

func writeManagedWorkStaffError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case errors.Is(err, errManagedWorkStaffPolicy):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_staff_profile"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "staff_profile_unavailable"})
	}
}
