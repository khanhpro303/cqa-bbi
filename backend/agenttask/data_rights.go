package agenttask

import (
	"context"
	"slices"
	"strings"

	"github.com/vietbui/chat-quality-agent/db/models"
)

// GivenFiles stands among a root's DataPermissions when the tree holds files
// its giver sent, or Google Drive notes that not all staff may read
// (markDrive). Nobody checked what the files hold, and each note has readers of
// its own, so only the giver and the workspace owner see such a tree
// (HoldsGivenFiles). It is no permission, and the giver's own view
// (DataVisible) leaves it out.
const GivenFiles = "given_files"

// HoldsGivenFiles reports whether root's tree holds what GivenFiles marks.
func HoldsGivenFiles(root models.AgentTask) bool {
	return slices.Contains(strings.Split(root.DataPermissions, ","), GivenFiles)
}

// DataVisible reports whether someone with the rights may reads may see the
// customer data the runs of root's tree read.
func DataVisible(root models.AgentTask, may func(permission, action string) bool) bool {
	return root.DataPermissions == "" ||
		!slices.ContainsFunc(strings.Split(root.DataPermissions, ","), func(permission string) bool {
			return permission != GivenFiles && !may(permission, "r")
		})
}

// DataHidden lists, by root, the trees of tasks that hold customer data
// someone with the rights may reads may not see (now).
func (s Store) DataHidden(ctx context.Context, tenantID string, tasks []models.AgentTask, may func(permission, action string) bool) (map[string]bool, error) {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.RootID
	}
	hidden := map[string]bool{}
	if len(ids) == 0 {
		return hidden, nil
	}
	var roots []models.AgentTask
	err := s.DB.WithContext(ctx).Select("id", "data_permissions").Where("tenant_id = ? AND id IN ? AND data_permissions <> ''", tenantID, ids).Find(&roots).Error
	for _, root := range roots {
		if !DataVisible(root, may) {
			hidden[root.ID] = true
		}
	}
	return hidden, err
}
