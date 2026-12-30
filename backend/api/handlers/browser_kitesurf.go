package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const runnerWithoutKitesurf = "Runner chưa hỗ trợ Kitesurf. Hãy cập nhật browser-mcp-runner."

// registerKitesurf adds the company's Cloudflare key to the shared browser
// settings. Like the Steel key, only an owner changes it.
func (a BrowserTaskAPI) registerKitesurf(engines *gin.RouterGroup) {
	engines.PUT("/kitesurf", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), a.saveKitesurfKey)
}

func (a BrowserTaskAPI) saveKitesurfKey(c *gin.Context) {
	var input struct {
		kitesurf.Key
		ClearKey bool `json:"clear_key"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	bad := c.ShouldBindJSON(&input) != nil
	key := kitesurf.Key{AccountID: strings.ToLower(strings.TrimSpace(input.AccountID)), APIToken: strings.TrimSpace(input.APIToken)}
	if bad || input.ClearKey == key.Set() || key.Set() && !key.Valid() {
		configError(c, http.StatusBadRequest, "Account ID gồm 32 ký tự 0-9, a-f. API token không có khoảng trắng.")
		return
	}
	if key.Set() {
		// Every task of a company with this key would end at an old runner. One
		// that does not answer now cannot say, and new tasks wait for it anyway.
		if status, err := a.Client.Health(c.Request.Context()); err == nil && !status.RemoteAuth {
			configError(c, http.StatusBadRequest, runnerWithoutKitesurf)
			return
		}
	}
	if err := a.Browsers.SaveKitesurfKey(c.Request.Context(), middleware.GetTenantID(c), key); err != nil {
		kitesurfError(c, err)
		return
	}
	logBrowserSetup(c, "browser.kitesurf_key_updated", "browser_kitesurf_key", "")
	a.keySaved(c, key.Set())
}

func kitesurfError(c *gin.Context, err error) {
	status, message := http.StatusBadGateway, "Chưa kết nối được với Cloudflare. Vui lòng thử lại."
	switch {
	case errors.Is(err, kitesurf.ErrKey):
		status, message = http.StatusBadRequest, browserSetupMessages["kitesurf_key_invalid"]
	case errors.Is(err, kitesurf.ErrLimit):
		status, message = http.StatusTooManyRequests, browserSetupMessages["kitesurf_limit"]
	case errors.Is(err, kitesurf.ErrBusy):
		status, message = http.StatusTooManyRequests, "Cloudflare đang giới hạn số trình duyệt. Thử lại sau vài phút."
	}
	configError(c, status, message)
}
