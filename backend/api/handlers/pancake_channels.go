package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pancake"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const pancakePageTaken = "Trang này đã được kết nối trong CQA"

// tryPancakePage asks Pancake for the Page's conversations. A test puts its own
// in.
var tryPancakePage = func(ctx context.Context, creds channels.PancakeCredentials) error {
	return channels.NewPancakeAdapter(creds).HealthCheck(ctx)
}

// askPancakeForPage tries a Page and its token before they are stored. refused
// says whether Pancake said no to them, rather than gave no clear answer.
func askPancakeForPage(c *gin.Context, channelType string, creds channels.PancakeCredentials) (refused bool, err error) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), channelHealthCheckTimeout)
	defer cancel()
	if err = tryPancakePage(ctx, creds); err == nil {
		return false, nil
	}
	log.Printf("[channels] Pancake did not open %s page: %v", channelType, err)
	kind := pancake.ErrorKind(err)
	return kind == "auth" || kind == "permission" || kind == "not_found", err
}

// pancakePageCredentials are the credentials to store for a Page CQA reaches
// through Pancake, once Pancake took them. Otherwise it has answered. channelID
// is the channel they are for, "" for a new one.
func pancakePageCredentials(c *gin.Context, cfg *config.Config, tenantID, channelType, channelID string, raw json.RawMessage) (creds channels.PancakeCredentials, encrypted []byte, ok bool) {
	refuse := func(status int, code, details string) {
		c.JSON(status, gin.H{"error": code, "details": details})
	}
	creds, err := channels.ParsePancakeCredentials(channelType, raw)
	switch {
	case errors.Is(err, channels.ErrPancakePage):
		refuse(http.StatusBadRequest, "pancake_page_invalid", fmt.Sprintf("Page ID của %s trên Pancake phải bắt đầu bằng %s", channelTypeNames(channelType), channels.PancakePagePrefix(channelType)))
		return creds, nil, false
	case err != nil:
		refuse(http.StatusBadRequest, "invalid_credentials", "Thiếu Page access token của Pancake, hoặc token quá dài")
		return creds, nil, false
	}
	var taken int64
	if err := db.DB.WithContext(c.Request.Context()).Model(&models.Channel{}).
		Where("tenant_id = ? AND channel_type = ? AND external_id = ? AND id <> ?", tenantID, channelType, creds.PageID, channelID).
		Count(&taken).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error"})
		return creds, nil, false
	}
	if taken > 0 {
		refuse(http.StatusConflict, "pancake_page_connected", pancakePageTaken)
		return creds, nil, false
	}
	if refused, err := askPancakeForPage(c, channelType, creds); refused {
		refuse(http.StatusBadRequest, "pancake_token_refused", "Pancake không nhận Page ID hoặc Page access token này")
		return creds, nil, false
	} else if err != nil {
		refuse(http.StatusBadGateway, "pancake_unavailable", "Chưa hỏi được Pancake, vui lòng thử lại")
		return creds, nil, false
	}
	stored, _ := json.Marshal(creds)
	if encrypted, err = pkg.Encrypt(stored, cfg.EncryptionKey); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "encryption_failed"})
		return creds, nil, false
	}
	return creds, encrypted, true
}
