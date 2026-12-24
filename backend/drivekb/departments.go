package drivekb

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"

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

// Departments returns the departments listed in the connected folder, for
// choosing a staff member's department instead of typing it. It is empty
// without a folder or a list. It is only a list of names: who may read a note
// is decided by the rights table (Rules), which an admin fills in.
func Departments(ctx context.Context, database *gorm.DB, tenantID string) ([]string, error) {
	var notes []models.DriveKnowledgeFile
	// Google allows two files with one name in a folder: the latest counts.
	err := database.WithContext(ctx).Select("departments").
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND "+isDepartmentsNote, tenantID, false, departmentsNote).
		Order("modified_at DESC, file_id").Limit(1).Find(&notes).Error
	if err != nil || len(notes) == 0 {
		return []string{}, err
	}
	return notes[0].Departments, nil
}
