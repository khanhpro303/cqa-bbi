package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

var errDuplicateLogin = errors.New("two browser sign-ins for one website")

// registerSteel adds the company's Steel key and saved website sign-ins to the
// shared browser settings. Whoever manages AI Engines manages the sign-ins.
// Only an owner changes the key, like the other vendor keys: all cookies are in
// the Steel account it belongs to.
func (a BrowserTaskAPI) registerSteel(engines *gin.RouterGroup) {
	write := middleware.RequirePermission(models.PermAIEngines, "w")
	engines.PUT("/steel", middleware.RequireRole("owner"), write, a.saveSteelKey)
	engines.GET("/logins", a.listLogins)
	engines.POST("/logins", write, a.createLogin)
	engines.DELETE("/logins/:loginId", write, a.deleteLogin)
	engines.POST("/logins/:loginId/session", write, a.openLogin)
	engines.POST("/logins/:loginId/finish", write, a.finishLogin(true))
	engines.DELETE("/logins/:loginId/session", write, a.finishLogin(false))
}

func steelError(c *gin.Context, err error) {
	status, message := http.StatusBadGateway, "Chưa kết nối được với Steel. Vui lòng thử lại."
	code := "browser_configuration"
	var setup browseragent.SetupError
	switch {
	case errors.As(err, &setup):
		status, code = http.StatusBadRequest, string(setup)
		message = map[string]string{
			"steel_not_configured":    "Chưa có API key Steel. Thêm trong Thiết lập dùng chung của Browser MCP.",
			"steel_key_invalid":       "Steel không nhận API key này. Kiểm tra lại key.",
			"steel_no_credit":         "Tài khoản Steel đã hết tiền. Nạp thêm tại app.steel.dev.",
			"browser_login_required":  "Website này cần đăng nhập lại. Vào Thiết lập dùng chung của Browser MCP để đăng nhập.",
			"browser_runner_outdated": "Runner chưa hỗ trợ Steel. Hãy cập nhật browser-mcp-runner.",
		}[code]
	case errors.Is(err, steel.ErrKey):
		status, message = http.StatusBadRequest, "Steel không nhận API key này. Kiểm tra lại key."
	case errors.Is(err, steel.ErrBusy), errors.Is(err, playwright.ErrCapacity):
		status, message = http.StatusTooManyRequests, "Steel đang bận hoặc đang lưu đăng nhập. Thử lại sau vài giây."
	case errors.Is(err, browseragent.ErrLoginInUse):
		status, message = http.StatusConflict, "Đăng nhập này đang được dùng. Đợi tác vụ hoặc cửa sổ đăng nhập kết thúc."
	case errors.Is(err, browseragent.ErrLoginClosed):
		status, message = http.StatusConflict, "Cửa sổ đăng nhập đã đóng. Hãy mở lại."
	case errors.Is(err, browseragent.ErrLoginInput):
		status, message = http.StatusBadRequest, "Nhập tên và URL HTTPS công khai, không kèm token. Tối đa 32 đăng nhập."
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "Không tìm thấy đăng nhập này."
	}
	c.JSON(status, gin.H{"error": code, "message": message})
}

// canOpen is false for a company that has no browser at all: no Steel key, on a
// server without its own Chromium.
func (a BrowserTaskAPI) canOpen(ctx context.Context, tenant string) bool {
	if a.Browsers == nil || !a.Client.RemoteOnly() {
		return true
	}
	key, err := a.Browsers.Logins.Key(ctx, tenant)
	return err != nil || key != ""
}

// ForgetTenant runs around the deletion of a company and removes its sign-ins
// at Steel after it. The key is gone by then, so it reads everything first.
func (a *BrowserTaskAPI) ForgetTenant(c *gin.Context) {
	if a == nil || a.Browsers == nil {
		return
	}
	forget := a.Browsers.Forget(c.Request.Context(), middleware.GetTenantID(c))
	c.Next()
	if c.Writer.Status() == http.StatusOK {
		go forget()
	}
}

func logBrowserSetup(c *gin.Context, action, id, detail string) {
	db.LogActivity(middleware.GetTenantID(c), middleware.GetUserID(c), middleware.GetUserEmail(c), action, "settings", id, detail, "", c.ClientIP())
}

func (a BrowserTaskAPI) saveSteelKey(c *gin.Context) {
	var input struct {
		APIKey   string `json:"api_key"`
		ClearKey bool   `json:"clear_key"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	key := ""
	if c.ShouldBindJSON(&input) == nil {
		key = strings.TrimSpace(input.APIKey)
	}
	if input.ClearKey == (key != "") || len(key) > 1024 || strings.ContainsFunc(key, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r) }) {
		configError(c, http.StatusBadRequest, "API key Steel không hợp lệ.")
		return
	}
	if err := a.Browsers.SaveKey(c.Request.Context(), middleware.GetTenantID(c), key); err != nil {
		steelError(c, err)
		return
	}
	logBrowserSetup(c, "browser.steel_key_updated", "browser_steel_key", "")
	c.JSON(http.StatusOK, gin.H{"has_key": key != ""})
}

func loginView(c *gin.Context, login models.BrowserLogin) gin.H {
	state := login.Status
	if browseragent.SigningIn(login) {
		state = "signing_in"
	} else if state == browseragent.LoginNeeded {
		state = "needed"
	}
	return gin.H{"id": login.ID, "name": login.Name, "login_url": login.LoginURL, "site_url": login.SiteURL,
		"site": browseragent.LoginSite(login), "state": state, "signed_in_at": login.SignedInAt,
		// Only this person can go on in the open window.
		"mine": login.SignedInBy == middleware.GetUserID(c)}
}

func (a BrowserTaskAPI) listLogins(c *gin.Context) {
	rows, err := a.Browsers.Logins.List(c.Request.Context(), middleware.GetTenantID(c))
	if err != nil {
		browserTaskError(c, err)
		return
	}
	views := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		views = append(views, loginView(c, row))
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"logins": views})
}

func (a BrowserTaskAPI) createLogin(c *gin.Context) {
	var input struct {
		Name     string `json:"name"`
		LoginURL string `json:"login_url"`
		SiteURL  string `json:"site_url"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(&input) != nil {
		steelError(c, browseragent.ErrLoginInput)
		return
	}
	login, err := a.Browsers.Logins.Create(c.Request.Context(), middleware.GetTenantID(c), input.Name, strings.TrimSpace(input.LoginURL), strings.TrimSpace(input.SiteURL))
	if err != nil {
		steelError(c, err)
		return
	}
	logBrowserSetup(c, "browser.login_created", login.ID, login.Name)
	c.JSON(http.StatusCreated, loginView(c, login))
}

func (a BrowserTaskAPI) deleteLogin(c *gin.Context) {
	id := c.Param("loginId")
	if err := a.Browsers.Logins.Delete(c.Request.Context(), middleware.GetTenantID(c), id); err != nil {
		steelError(c, err)
		return
	}
	logBrowserSetup(c, "browser.login_deleted", id, "")
	c.Status(http.StatusNoContent)
}

func (a BrowserTaskAPI) openLogin(c *gin.Context) {
	id := c.Param("loginId")
	view, until, err := a.Browsers.Logins.SignIn(c.Request.Context(), middleware.GetTenantID(c), id, middleware.GetUserID(c))
	if err != nil {
		steelError(c, err)
		return
	}
	logBrowserSetup(c, "browser.login_opened", id, "")
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"view_url": view, "expires_at": until})
}

func (a BrowserTaskAPI) finishLogin(save bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		login, err := a.Browsers.Logins.Finish(c.Request.Context(), middleware.GetTenantID(c), c.Param("loginId"), middleware.GetUserID(c), save)
		if err != nil {
			steelError(c, err)
			return
		}
		if save {
			logBrowserSetup(c, "browser.login_saved", login.ID, login.Name)
		}
		c.JSON(http.StatusOK, loginView(c, login))
	}
}

// loginOptions lists the sign-ins an agent's manager can choose from.
func (a BrowserTaskAPI) loginOptions(c *gin.Context) ([]gin.H, error) {
	options := []gin.H{}
	if a.Browsers == nil {
		return options, nil
	}
	rows, err := a.Browsers.Logins.List(c.Request.Context(), middleware.GetTenantID(c))
	for _, row := range rows {
		view := loginView(c, row)
		options = append(options, gin.H{"id": view["id"], "name": view["name"], "site": view["site"], "state": view["state"]})
	}
	return options, err
}

// checkLogins drops deleted sign-ins from the grant and refuses two for the
// same website, because a task could not tell which one to use.
func (a BrowserTaskAPI) checkLogins(ctx context.Context, tenant string, grant *browseragent.Grant) error {
	if len(grant.Logins) == 0 || a.Browsers == nil {
		grant.Logins = nil
		return nil
	}
	rows, err := a.Browsers.Logins.List(ctx, tenant)
	if err != nil {
		return err
	}
	chosen := map[string]bool{}
	for _, id := range grant.Logins {
		chosen[id] = true
	}
	sites := map[string]bool{}
	grant.Logins = nil
	for _, row := range rows {
		if !chosen[row.ID] {
			continue
		}
		if site := browseragent.LoginSite(row); sites[site] {
			return errDuplicateLogin
		} else {
			sites[site] = true
		}
		grant.Logins = append(grant.Logins, row.ID)
	}
	return nil
}
