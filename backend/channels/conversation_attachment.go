package channels

import (
	"os"
	"path/filepath"
)

// OpenConversationAttachment opens an archived file referenced by a trusted
// message row. The path must use the expected layout for that conversation.
func OpenConversationAttachment(baseDir, tenantID, conversationID, localPath, subdirectory string, maxBytes int64) (*os.File, error) {
	for _, part := range []string{tenantID, conversationID} {
		if !archivePathSegment(part) {
			return nil, ErrPersonalZaloAttachmentUnavailable
		}
	}
	if subdirectory != "" && !archivePathSegment(subdirectory) {
		return nil, ErrPersonalZaloAttachmentUnavailable
	}
	dir := filepath.Join(tenantID, conversationID, subdirectory)
	if !filepath.IsLocal(localPath) || filepath.Dir(localPath) != dir {
		return nil, ErrPersonalZaloAttachmentUnavailable
	}
	// Opening relative to this conversation's root also rejects file
	// symlinks that would resolve to a neighbor's directory.
	root, err := os.OpenRoot(filepath.Join(baseDir, dir))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(filepath.Base(localPath))
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		_ = file.Close()
		return nil, ErrPersonalZaloAttachmentUnavailable
	}
	return file, nil
}
