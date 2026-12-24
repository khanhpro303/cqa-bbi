package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/crypto/bcrypt"
)

const (
	testPassword = "Password1"
	claudeURI    = "https://claude.ai/api/mcp/auth_callback"
	verifier     = "a-verifier-of-the-app"
	// secret marks every stored value an outside AI must never read.
	secret = "LEAKED"
)

type harness struct {
	*testing.T
	router *gin.Engine
	tenant string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, true); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	h := &harness{T: t, router: gin.New()}
	SetupMCPRoutes(h.router)
	SetupOAuthRoutes(h.router)
	// The session cookie check is the web API's own; the header stands for it.
	web := h.router.Group("/api/v1/mcp/clients", func(c *gin.Context) { c.Set("user_id", c.GetHeader("X-Test-User")) })
	web.GET("", ListMCPClients)
	web.POST("", CreateMCPClient)
	web.DELETE("/:id", DeleteMCPClient)
	h.tenant = h.newTenant()
	return h
}

func (h *harness) save(rows ...any) {
	h.Helper()
	for _, row := range rows {
		if err := db.DB.Create(row).Error; err != nil {
			h.Fatalf("%T: %v", row, err)
		}
	}
}

func (h *harness) newTenant() string {
	h.Helper()
	id := pkg.NewUUID()
	h.save(&models.Tenant{ID: id, Name: "Công ty " + id[:4], Slug: id, Settings: `{"key":"` + secret + `"}`})
	return id
}

func (h *harness) newUser(role, permissions string, tenants ...string) models.User {
	h.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	user := models.User{ID: pkg.NewUUID(), PasswordHash: string(hash), Name: "Người dùng"}
	user.Email = user.ID + "@example.test"
	h.save(&user)
	for _, tenant := range tenants {
		h.save(&models.UserTenant{UserID: user.ID, TenantID: tenant, Role: role, Permissions: permissions})
	}
	return user
}

func (h *harness) do(method, path, contentType, body string, headers ...string) *httptest.ResponseRecorder {
	h.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

func (h *harness) form(path string, values url.Values) *httptest.ResponseRecorder {
	h.Helper()
	return h.do(http.MethodPost, path, "application/x-www-form-urlencoded", values.Encode())
}

func decode[T any](h *harness, w *httptest.ResponseRecorder, status int) T {
	h.Helper()
	var out T
	if w.Code != status {
		h.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		h.Fatalf("%v: %s", err, w.Body)
	}
	return out
}

type connection struct {
	ID           string `json:"id"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Error        string `json:"error"`
}

func (h *harness) create(user models.User, body string) *httptest.ResponseRecorder {
	h.Helper()
	return h.do(http.MethodPost, "/api/v1/mcp/clients", "application/json", body, "X-Test-User", user.ID)
}

// access is an access token of the person, as Codex uses it.
func (h *harness) access(user models.User) string {
	h.Helper()
	return decode[connection](h, h.create(user, `{"name":"Codex","kind":"token","current_password":"`+testPassword+`"}`), http.StatusCreated).AccessToken
}

func (h *harness) rpc(token, body string) *httptest.ResponseRecorder {
	h.Helper()
	return h.do(http.MethodPost, "/mcp", "application/json", body, "Authorization", "Bearer "+token)
}

// call returns the tool's answer, and whether it is an error.
func (h *harness) call(token, name, args string) (string, bool) {
	h.Helper()
	out := decode[struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *RPCError
	}](h, h.rpc(token, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args)), http.StatusOK)
	if out.Error != nil || len(out.Result.Content) != 1 {
		h.Fatalf("%s: %+v", name, out)
	}
	return out.Result.Content[0].Text, out.Result.IsError
}

func (h *harness) consent(conn connection, change ...string) url.Values {
	sum := sha256.Sum256([]byte(verifier))
	values := url.Values{"client_id": {conn.ClientID}, "redirect_uri": {claudeURI}, "state": {"a&b"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "password": {testPassword}}
	for i := 0; i < len(change); i += 2 {
		values.Set(change[i], change[i+1])
	}
	return values
}

// signIn answers the code the app receives.
func (h *harness) signIn(user models.User, conn connection) string {
	h.Helper()
	w := h.form("/oauth/authorize", h.consent(conn, "email", strings.ToUpper(user.Email)))
	back, err := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || err != nil || !strings.HasPrefix(back.String(), claudeURI+"?") {
		h.Fatalf("sign in: %d %q %s", w.Code, back, w.Body)
	}
	if query := back.Query(); query.Get("state") != "a&b" || query.Get("iss") != "http://example.com" || query.Get("code") == "" {
		h.Fatalf("back to app: %v", query)
	}
	return back.Query().Get("code")
}

func (h *harness) exchange(conn connection, code string, change ...string) *httptest.ResponseRecorder {
	h.Helper()
	values := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {conn.ClientID},
		"client_secret": {conn.ClientSecret}, "code_verifier": {verifier}, "redirect_uri": {claudeURI}}
	for i := 0; i < len(change); i += 2 {
		values.Set(change[i], change[i+1])
	}
	return h.form("/oauth/token", values)
}

func (h *harness) refresh(conn connection, refreshToken, clientSecret string) *httptest.ResponseRecorder {
	h.Helper()
	return h.form("/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken},
		"client_id": {conn.ClientID}, "client_secret": {clientSecret}})
}

func (h *harness) wantStatus(w *httptest.ResponseRecorder, status int, text string) {
	h.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), text) {
		h.Fatalf("status %d, want %d with %q: %s", w.Code, status, text, w.Body)
	}
}

const ping = `{"jsonrpc":"2.0","id":"p","method":"ping"}`

func TestSignInConnectionMySQL(t *testing.T) {
	h := newHarness(t)
	owner := h.newUser("owner", "", h.tenant)
	create := `{"name":"Claude","redirect_uris":["` + claudeURI + `"]}`
	conn := decode[connection](h, h.create(owner, create), http.StatusCreated)

	// The request is checked before anything is shown or sent back.
	page := h.do(http.MethodGet, "/oauth/authorize?"+h.consent(conn).Encode(), "", "")
	h.wantStatus(page, http.StatusOK, "chỉ đọc")
	h.wantStatus(page, http.StatusOK, "claude.ai")
	for _, change := range [][]string{{"redirect_uri", "https://evil.test/"}, {"code_challenge", ""}, {"code_challenge_method", "plain"}, {"client_id", "x"}} {
		h.wantStatus(h.form("/oauth/authorize", h.consent(conn, append(change, "email", owner.Email)...)), http.StatusBadRequest, "error")
	}

	// Someone else signing in would hand their data to the connection's creator.
	other := h.newUser("owner", "", h.tenant)
	h.wantStatus(h.form("/oauth/authorize", h.consent(conn, "email", other.Email)), http.StatusOK, "tài khoản khác")

	code := h.signIn(owner, conn)
	h.wantStatus(h.exchange(conn, code, "client_secret", "wrong"), http.StatusUnauthorized, "invalid_client")
	h.wantStatus(h.exchange(conn, code, "code_verifier", "wrong"), http.StatusBadRequest, "invalid_grant")
	h.wantStatus(h.exchange(conn, code, "redirect_uri", "https://evil.test/"), http.StatusBadRequest, "invalid_grant")
	tokens := decode[connection](h, h.exchange(conn, code), http.StatusOK)
	h.wantStatus(h.exchange(conn, code), http.StatusBadRequest, "invalid_grant") // once

	h.wantStatus(h.rpc(tokens.AccessToken, ping), http.StatusOK, `"id":"p"`)
	h.wantStatus(h.refresh(conn, tokens.RefreshToken, "wrong"), http.StatusUnauthorized, "invalid_client")
	h.wantStatus(h.refresh(conn, "", conn.ClientSecret), http.StatusBadRequest, "invalid_grant")
	renewed := decode[connection](h, h.refresh(conn, tokens.RefreshToken, conn.ClientSecret), http.StatusOK)
	h.wantStatus(h.rpc(tokens.AccessToken, ping), http.StatusUnauthorized, "invalid_token")
	h.wantStatus(h.rpc(renewed.AccessToken, ping), http.StatusOK, "result")
	h.wantStatus(h.do(http.MethodGet, "/api/v1/mcp/clients", "", "", "X-Test-User", owner.ID), http.StatusOK, `"kind":"oauth","redirect_uris":["`+claudeURI+`"],"connected":true`)

	// Unused for a month: sign in again.
	db.DB.Model(&models.OAuthToken{}).Where("client_id = ?", conn.ClientID).Update("expires_at", time.Now().Add(-idleLife-time.Minute))
	h.wantStatus(h.refresh(conn, renewed.RefreshToken, conn.ClientSecret), http.StatusBadRequest, "invalid_grant")

	// Revoking ends the access at once, and only its creator can.
	tokens = decode[connection](h, h.exchange(conn, h.signIn(owner, conn)), http.StatusOK)
	h.wantStatus(h.do(http.MethodDelete, "/api/v1/mcp/clients/"+conn.ID, "", "", "X-Test-User", other.ID), http.StatusNotFound, "not_found")
	pending := h.signIn(owner, conn)
	h.wantStatus(h.do(http.MethodDelete, "/api/v1/mcp/clients/"+conn.ID, "", "", "X-Test-User", owner.ID), http.StatusOK, "deleted")
	h.wantStatus(h.rpc(tokens.AccessToken, ping), http.StatusUnauthorized, "invalid_token")
	h.wantStatus(h.refresh(conn, tokens.RefreshToken, conn.ClientSecret), http.StatusBadRequest, "invalid_grant")
	h.wantStatus(h.exchange(conn, pending), http.StatusBadRequest, "invalid_grant")

	var actions []string
	db.DB.Model(&models.ActivityLog{}).Where("tenant_id = ? AND user_id = ?", h.tenant, owner.ID).Pluck("action", &actions)
	for _, action := range []string{"mcp.created", "mcp.connected", "mcp.revoked"} {
		if !slices.Contains(actions, action) {
			t.Errorf("activity log has no %s: %v", action, actions)
		}
	}
}

func TestSignInLocksAfterWrongPasswordsMySQL(t *testing.T) {
	h := newHarness(t)
	owner := h.newUser("owner", "", h.tenant)
	conn := decode[connection](h, h.create(owner, `{"name":"Claude","redirect_uris":["`+claudeURI+`"]}`), http.StatusCreated)
	for range oauthMaxAttempts {
		h.wantStatus(h.form("/oauth/authorize", h.consent(conn, "email", owner.Email, "password", "x")), http.StatusOK, "không đúng")
	}
	h.wantStatus(h.form("/oauth/authorize", h.consent(conn, "email", owner.Email)), http.StatusOK, "15 phút")
	for range oauthMaxAttempts {
		h.wantStatus(h.create(owner, `{"name":"Codex","kind":"token","current_password":"x"}`), http.StatusBadRequest, "wrong_current_password")
	}
	h.wantStatus(h.create(owner, `{"name":"Codex","kind":"token","current_password":"`+testPassword+`"}`), http.StatusTooManyRequests, "account_locked")
}

func TestAccessTokenConnectionMySQL(t *testing.T) {
	h := newHarness(t)
	owner := h.newUser("owner", "", h.tenant)
	h.wantStatus(h.create(owner, `{"name":"Codex","kind":"token"}`), http.StatusBadRequest, "wrong_current_password")
	h.wantStatus(h.create(owner, `{"name":"Claude"}`), http.StatusBadRequest, "invalid_redirect_uri")
	h.wantStatus(h.create(owner, `{"name":"x","redirect_uris":["http://evil.test/"]}`), http.StatusBadRequest, "invalid_redirect_uri")
	h.wantStatus(h.create(h.newUser("member", `{"messages":"r"}`, h.tenant), `{"name":"x","redirect_uris":["`+claudeURI+`"]}`), http.StatusForbidden, "permission_denied")

	token := h.access(owner)
	h.wantStatus(h.rpc(token, ping), http.StatusOK, "result")
	h.wantStatus(h.do(http.MethodGet, "/api/v1/mcp/clients", "", "", "X-Test-User", owner.ID), http.StatusOK, `"kind":"token","redirect_uris":[],"connected":true`)
	// It has no refresh token, and an empty one must not find it.
	var row models.OAuthToken
	db.DB.Where("access_token_hash = ?", hashToken(token)).First(&row)
	h.wantStatus(h.refresh(connection{ClientID: row.ClientID}, "", ""), http.StatusBadRequest, "invalid_grant")

	db.DB.Model(&row).Update("expires_at", time.Now().Add(-time.Minute))
	h.wantStatus(h.rpc(token, ping), http.StatusUnauthorized, "invalid_token")

	// A changed password signs outside apps out.
	token = h.access(owner)
	if err := db.RevokeMCPAccess(db.DB, owner.ID); err != nil {
		t.Fatal(err)
	}
	h.wantStatus(h.rpc(token, ping), http.StatusUnauthorized, "invalid_token")
}

func TestTransportMySQL(t *testing.T) {
	h := newHarness(t)
	token := h.access(h.newUser("owner", "", h.tenant))

	missing := h.do(http.MethodPost, "/mcp", "application/json", ping)
	h.wantStatus(missing, http.StatusUnauthorized, "bearer_token_required")
	if got := missing.Header().Get("WWW-Authenticate"); got != `Bearer realm="MCP", resource_metadata="http://example.com/.well-known/oauth-protected-resource"` {
		t.Errorf("WWW-Authenticate: %s", got)
	}
	h.wantStatus(h.rpc(token, `{"jsonrpc":"2.0","id":7,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`), http.StatusOK, `"id":7,"result":{"capabilities":{"tools":{}},`)
	h.wantStatus(h.rpc(token, `{"jsonrpc":"2.0","id":7,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`), http.StatusOK, `"protocolVersion":"2025-03-26"`)
	h.wantStatus(h.rpc(token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`), http.StatusAccepted, "")
	h.wantStatus(h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`), http.StatusOK, "-32601")
	h.wantStatus(h.rpc(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"cqa_trigger_job"}}`), http.StatusOK, "-32602")
	h.wantStatus(h.rpc(token, `{`), http.StatusBadRequest, "-32700")
	h.wantStatus(h.do(http.MethodGet, "/mcp", "", "", "Authorization", "Bearer "+token), http.StatusMethodNotAllowed, "")
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		h.wantStatus(h.do(http.MethodGet, path, "", ""), http.StatusOK, `"resource":"http://example.com/mcp"`)
	}
}

// seed fills a tenant with one row of everything, with secrets where the app
// really stores them. It returns the conversation and the job run.
func (h *harness) seed(tenant, customer string) (string, string) {
	h.Helper()
	now := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	channel := models.Channel{ID: pkg.NewUUID(), TenantID: tenant, ChannelType: "zalo_oa", Name: "OA " + customer, ExternalID: secret, CredentialsEncrypted: []byte(secret),
		IsActive: true, LastSyncAt: &now, LastSyncStatus: "error", LastSyncError: "access_token=" + secret, Metadata: `{"langflow_api_key":"` + secret + `"}`}
	conversation := models.Conversation{ID: pkg.NewUUID(), TenantID: tenant, ChannelID: channel.ID, ExternalConversationID: secret, ExternalUserID: secret,
		CustomerName: customer, LastMessageAt: &now, MessageCount: 3, Metadata: `{"token":"` + secret + `"}`}
	h.save(&channel, &conversation)
	for i, text := range []string{"tin đầu của " + customer, "giao trễ 100% đơn", "tin cuối"} {
		h.save(&models.Message{ID: fmt.Sprintf("%d%s", i, pkg.NewUUID()[1:]), TenantID: tenant, ConversationID: conversation.ID, ExternalMessageID: pkg.NewUUID(), SenderType: "customer",
			SenderName: customer, SenderExternalID: secret, Content: text, ContentType: "text", Attachments: `[{"url":"https://x/` + secret + `"}]`,
			RawData: `{"token":"` + secret + `"}`, SentAt: now.Add(-time.Duration(max(0, 1-i)) * time.Second)}) // the last two at the same time
	}
	job := models.Job{ID: pkg.NewUUID(), TenantID: tenant, Name: "QC " + customer, JobType: "qc_analysis", InputChannelIDs: "[]", RulesConfig: `[]`, RulesContent: secret,
		Outputs: `[{"type":"telegram","bot_token":"` + secret + `"}]`, IsActive: true, LastRunAt: &now}
	run := models.JobRun{ID: pkg.NewUUID(), JobID: job.ID, TenantID: tenant, StartedAt: now, Summary: "{}", ErrorMessage: secret}
	h.save(&job, &run)
	for _, kind := range []string{"qc_violation", "conversation_evaluation", "conversation_insight"} {
		h.save(&models.JobResult{ID: pkg.NewUUID(), JobRunID: run.ID, TenantID: tenant, ConversationID: conversation.ID, ResultType: kind, Severity: "NGHIEM_TRONG",
			RuleName: "Rule " + kind, Evidence: "bằng chứng " + customer, Detail: `{"explanation":"vì trễ","score":4,"raw":"` + secret + `"}`, AIRawResponse: secret, CreatedAt: now})
	}
	receipt := "KN" + tenant[:8]
	report, _ := json.Marshal(opsreport.Report{Date: "2026-01-02", Warnings: []string{"key=" + secret},
		Zalo: opsreport.ZaloSection{Included: true, Overview: "tổng quan " + customer, Totals: opsreport.ZaloTotals{Chats: 1},
			Chats: []opsreport.ZaloChat{{ConversationID: conversation.ID, Name: "chat " + customer, CustomerCode: secret}}},
		Messenger: opsreport.MessengerSection{Pages: []opsreport.PageReport{{Samples: []string{secret}}}}})
	h.save(&models.NotificationLog{ID: pkg.NewUUID(), TenantID: tenant, JobID: job.ID, ChannelType: "telegram", Recipient: secret, Subject: "báo cáo " + customer, Body: secret,
		Status: "failed", ErrorMessage: "https://api.telegram.org/bot" + secret, SentAt: now},
		&models.CustomerCase{ID: pkg.NewUUID(), TenantID: tenant, CaseKind: "complaint", ReceiptCode: &receipt, Title: "Khiếu nại " + customer, CustomerName: customer, Severity: "high",
			Status: "open", SubjectID: secret, ZaloUserID: secret, Evidence: secret, Images: `[{"url":"` + secret + `"}]`},
		&models.OpsReport{ID: pkg.NewUUID(), TenantID: tenant, ReportDate: "2026-01-02", Data: string(report), CreatedAt: now})
	return conversation.ID, run.ID
}

func (h *harness) work(tenant, assignee, title string, due time.Time) {
	h.Helper()
	id := pkg.NewUUID()
	h.save(&models.CustomerCase{ID: id, TenantID: tenant, CaseKind: "internal_work", Title: title, Status: "open", Images: "[]",
		AssigneeID: assignee, AssigneeName: "Nhân viên", SubjectID: secret, Evidence: secret},
		&models.ManagedInternalWork{CaseID: id, TenantID: tenant, BatchID: pkg.NewUUID(), DueAt: &due, DeliveryGroupZaloID: secret})
}

func TestToolsReadOneCompanyWithoutSecretsMySQL(t *testing.T) {
	h := newHarness(t)
	conversation, run := h.seed(h.tenant, "KHACH_A")
	other := h.newTenant()
	otherConversation, otherRun := h.seed(other, "KHACH_B")
	owner := h.newUser("owner", "", h.tenant)
	h.work(h.tenant, owner.ID, "việc trễ", time.Now().Add(-time.Hour))
	h.work(h.tenant, "", "việc sau", time.Now().Add(time.Hour))
	h.work(other, "", "việc KHACH_B", time.Now().Add(time.Hour))
	token := h.access(owner)

	args := map[string]string{
		"cqa_get_messages": `"conversation_id":"` + conversation + `"`, "cqa_search_messages": `"query":"100%"`,
		"cqa_get_job_results": `"job_run_id":"` + run + `"`, "cqa_search_violations": `"severity":"NGHIEM_TRONG","since":"2026-01-01"`,
	}
	wants := map[string]string{
		"cqa_list_tenants": `"id":"` + h.tenant, "cqa_get_tenant": `"channels_count":1,"jobs_count":1`, "cqa_list_channels": `"conversations_count":1`,
		"cqa_list_conversations": `"customer_name":"KHACH_A"`, "cqa_get_messages": `"attachments":1`, "cqa_search_messages": "giao trễ 100% đơn",
		"cqa_list_jobs": `"last_run_id":"` + run, "cqa_get_job_results": "Rule conversation_evaluation", "cqa_search_violations": `"explanation":"vì trễ","score":4`,
		"cqa_get_stats": `"messages":3`, "cqa_get_notification_logs": "báo cáo KHACH_A", "cqa_list_complaints": `"counts":{"open":1}`,
		"cqa_list_internal_work": "việc trễ", "cqa_get_ops_report": "chat KHACH_A",
	}
	for _, tool := range tools {
		text, failed := h.call(token, tool.name, strings.Replace(`{"tenant_id":"`+h.tenant+`",`+args[tool.name]+`}`, ",}", "}", 1))
		if failed || !strings.Contains(text, wants[tool.name]) || wants[tool.name] == "" {
			t.Errorf("%s: want %q in %s", tool.name, wants[tool.name], text)
		}
		for _, forbidden := range []string{secret, "KHACH_B", other, "conversation_insight"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s answers %q: %s", tool.name, forbidden, text)
			}
		}
		if tool.anyWorkspace {
			continue
		}
		if text, failed := h.call(token, tool.name, `{"tenant_id":"`+other+`"}`); !failed || !strings.Contains(text, "access denied") {
			t.Errorf("%s on another company: %s", tool.name, text)
		}
	}
	// Ids of another company, asked for within one's own.
	if text, failed := h.call(token, "cqa_get_messages", `{"tenant_id":"`+h.tenant+`","conversation_id":"`+otherConversation+`"}`); !failed {
		t.Errorf("messages of another company: %s", text)
	}
	if text, _ := h.call(token, "cqa_get_job_results", `{"tenant_id":"`+h.tenant+`","job_run_id":"`+otherRun+`"}`); !strings.Contains(text, `"results":[]`) {
		t.Errorf("results of another company: %s", text)
	}

	// Pages back through messages sent at the same second without losing one.
	var page struct {
		Messages []struct{ ID, Content string }
		HasOlder bool `json:"has_older"`
	}
	read, before := []string{}, ""
	for range 3 {
		text, _ := h.call(token, "cqa_get_messages", `{"tenant_id":"`+h.tenant+`","conversation_id":"`+conversation+`","limit":"1","before":"`+before+`"}`)
		if err := json.Unmarshal([]byte(text), &page); err != nil || len(page.Messages) != 1 {
			t.Fatalf("%v %s", err, text)
		}
		read, before = append(read, page.Messages[0].Content), page.Messages[0].ID
	}
	if !slices.Equal(read, []string{"tin cuối", "giao trễ 100% đơn", "tin đầu của KHACH_A"}) || page.HasOlder {
		t.Errorf("paging: %v %v", read, page.HasOlder)
	}
	if text, _ := h.call(token, "cqa_list_internal_work", `{"tenant_id":"`+h.tenant+`","overdue_only":true}`); strings.Contains(text, "việc sau") || !strings.Contains(text, `"overdue":true`) {
		t.Errorf("overdue: %s", text)
	}
	if text, failed := h.call(token, "cqa_search_messages", `{"tenant_id":"`+h.tenant+`","query":"ab"}`); !failed {
		t.Errorf("short search: %s", text)
	}
}

func TestToolsFollowThePersonsPermissionsMySQL(t *testing.T) {
	h := newHarness(t)
	h.seed(h.tenant, "KHACH_A")
	allowed := func(permissions string) []string {
		member := h.newUser("owner", "", h.tenant)
		token := h.access(member)
		// Rights are read on every call: taking one away works on open connections.
		db.DB.Model(&models.UserTenant{}).Where("user_id = ?", member.ID).Updates(map[string]any{"role": "member", "permissions": permissions})
		names := []string{}
		for _, tool := range tools {
			if text, failed := h.call(token, tool.name, `{"tenant_id":"`+h.tenant+`"}`); !failed || !strings.Contains(text, "access denied") {
				names = append(names, strings.TrimPrefix(tool.name, "cqa_"))
			}
		}
		return names
	}
	base := []string{"list_tenants", "get_tenant", "list_internal_work"}
	for permissions, more := range map[string][]string{
		`{"settings":"r"}`:                             nil,
		`{"settings":"r","channels":"r"}`:              {"list_channels"},
		`{"settings":"r","messages":"r"}`:              {"list_conversations", "get_messages", "search_messages", "get_stats"},
		`{"settings":"r","jobs":"r"}`:                  {"list_jobs", "get_notification_logs"},
		`{"settings":"r","jobs":"r","messages":"r"}`:   {"list_conversations", "get_messages", "search_messages", "get_stats", "list_jobs", "get_notification_logs", "get_job_results", "search_violations"},
		`{"settings":"r","logs":"r"}`:                  {"get_notification_logs"},
		`{"settings":"r","cases":"r"}`:                 {"list_complaints"},
		`{"settings":"r","reports":"r"}`:               {"get_ops_report"},
		`{"settings":"r","orders":"rw","crm":"rw"}`:    nil,
		`{"settings":"r","ai_configuration":"rw"}`:     nil,
		`{"settings":"r","ai_engines":"rw","jobs":""}`: nil,
	} {
		got, want := allowed(permissions), append(slices.Clone(base), more...)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s opens %v, want %v", permissions, got, want)
		}
	}
	// Without the right to connect at all, nothing, whatever else they may read.
	if got := allowed(`{"messages":"rw","jobs":"rw","cases":"rw","reports":"rw","channels":"rw","logs":"r"}`); !slices.Equal(got, []string{"list_tenants"}) {
		t.Errorf("no settings permission opens %v", got)
	}

	// The report quotes chats, which only people who may read chats see.
	reader := h.newUser("member", `{"settings":"r","reports":"r"}`, h.tenant)
	if text, failed := h.call(h.access(reader), "cqa_get_ops_report", `{"tenant_id":"`+h.tenant+`"}`); failed || strings.Contains(text, "KHACH_A") || !strings.Contains(text, `"totals"`) {
		t.Errorf("report without messages:r: %s", text)
	}
	// Internal work is only the person's own.
	h.work(h.tenant, reader.ID, "việc của tôi", time.Now())
	h.work(h.tenant, pkg.NewUUID(), "việc người khác", time.Now())
	if text, _ := h.call(h.access(reader), "cqa_list_internal_work", `{"tenant_id":"`+h.tenant+`"}`); strings.Contains(text, "việc người khác") || !strings.Contains(text, "việc của tôi") {
		t.Errorf("internal work: %s", text)
	}
}

func TestTextSearchesAreBoundedMySQL(t *testing.T) {
	h := newHarness(t)
	token := h.access(h.newUser("owner", "", h.tenant))
	for range cap(textSearches) {
		textSearches <- struct{}{}
	}
	text, failed := h.call(token, "cqa_search_messages", `{"tenant_id":"`+h.tenant+`","query":"giao trễ"}`)
	for range cap(textSearches) {
		<-textSearches
	}
	if !failed || !strings.Contains(text, "try again") {
		t.Errorf("busy: %s", text)
	}
	if _, err := openWorkspaces(context.Background(), pkg.NewUUID()); err != nil {
		t.Error(err)
	}
}
