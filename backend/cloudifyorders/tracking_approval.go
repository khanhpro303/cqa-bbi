package cloudifyorders

import (
	"context"

	"gorm.io/gorm"
)

// LookupOrderApprovalStatuses reads approval for orders the watcher has not
// synchronized yet, such as orders just created in a chatbot conversation.
func LookupOrderApprovalStatuses(ctx context.Context, database *gorm.DB, tenantID, encryptionKey string, ids []int64) map[int64]string {
	fetcher, err := newCloudifyFetcher(database.WithContext(ctx), tenantID, encryptionKey)
	if err != nil {
		return nil
	}
	rows := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, map[string]any{"id": id})
	}
	return readMissingApprovalStatuses(ctx, fetcher, tenantID, rows)
}
