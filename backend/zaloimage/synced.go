package zaloimage

import (
	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/channels"
)

// ReadSyncedPhoto decodes the copy that the OA conversation sync saved.
func ReadSyncedPhoto(tenantID, conversationID, localPath string) (ai.ImageInput, error) {
	file, err := channels.OpenConversationAttachment("/var/lib/cqa/files", tenantID, conversationID, localPath, "", imageMaxBytes)
	if err != nil {
		return ai.ImageInput{}, err
	}
	defer file.Close()
	return decodeImage(file)
}
