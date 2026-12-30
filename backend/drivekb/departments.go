package drivekb

import (
	"context"
	"log"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/knowledge"
)

const (
	// departmentsNote is the note, directly in the connected folder, whose
	// front matter lists the departments of the company under departmentsKey.
	departmentsNote = "MEMORY.md"
	departmentsKey  = "phong-ban"
	// isDepartmentsNote compares bytes: the column would also take
	// "MÉMORY.md" for the same path.
	isDepartmentsNote = "CAST(path AS BINARY) = CAST(? AS BINARY)"

	maxDepartments = 100
	// maxDepartmentName fits InternalWorkStaffProfile.Department.
	maxDepartmentName = 120
)

// departmentNames reads the list under departmentsKey, in the order and
// spelling of the note. An item that is not a usable name is left out.
func departmentNames(value any) []string {
	items, _ := value.([]any)
	var names []string
	for _, item := range items {
		name, _ := item.(string)
		name = strings.Join(strings.Fields(norm.NFC.String(name)), " ")
		if name == "" || utf8.RuneCountInString(name) > maxDepartmentName || len(names) == maxDepartments {
			continue
		}
		same := func(other string) bool { return knowledge.NormalizeTag(other) == knowledge.NormalizeTag(name) }
		if !slices.ContainsFunc(names, same) {
			names = append(names, name)
		}
	}
	return names
}

// readDepartments reads the list at every check, whether or not the note
// changed: a version of the app that did not know about the list may have read
// this version of the note before. It writes nothing but the list, so it never
// touches who may read the note. A failed read, or a front matter that cannot
// be read, keeps the list as it is, and the next check reads again. A version
// whose tags readTags could not record yet waits too, so that the list and the
// note's TagError are about the same version.
func (s *Service) readDepartments(ctx context.Context, src models.DriveKnowledgeSource, client *driveClient) error {
	var notes []models.DriveKnowledgeFile
	if err := db.DB.WithContext(ctx).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND tags_md5 = md5 AND "+isDepartmentsNote, src.TenantID, false, departmentsNote).
		Find(&notes).Error; err != nil {
		return err
	}
	for _, f := range notes {
		tags, err := fetchTags(ctx, client, f)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			log.Printf("[drivekb] tenant=%s departments: %v", src.TenantID, err)
			continue
		}
		if tags.Err == tagErrFrontMatter {
			// Departments tells from the note's TagError.
			log.Printf("[drivekb] tenant=%s departments: %s", src.TenantID, tags.Err)
			continue
		}
		if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
			return tx.Model(&models.DriveKnowledgeFile{}).
				Where("tenant_id = ? AND file_id = ? AND md5 = ?", f.TenantID, f.FileID, f.MD5).
				Update("departments", models.KnowledgeTagList(tags.Departments)).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

// DepartmentList is what departmentsNote says.
type DepartmentList struct {
	Names []string
	// Unreadable is set when the front matter of the current note cannot be
	// read. Names is then the last list that could, or empty if none was.
	Unreadable bool
}

// Departments returns the departments listed in the connected folder, for
// choosing a staff member's department instead of typing it. It is empty
// without a folder or a list. It is only a list of names: who may read a note
// is decided by the rights table (Rules), which an admin fills in.
func Departments(ctx context.Context, database *gorm.DB, tenantID string) (DepartmentList, error) {
	var notes []models.DriveKnowledgeFile
	// Google allows two files with one name in a folder: the latest counts.
	err := database.WithContext(ctx).Select("departments", "tag_error").
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND "+isDepartmentsNote, tenantID, false, departmentsNote).
		Order("modified_at DESC, file_id").Limit(1).Find(&notes).Error
	if err != nil || len(notes) == 0 {
		return DepartmentList{Names: []string{}}, err
	}
	return DepartmentList{Names: notes[0].Departments, Unreadable: notes[0].TagError == tagErrFrontMatter}, nil
}
