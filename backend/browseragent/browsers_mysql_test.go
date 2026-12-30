package browseragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/browseragent/steel/steeltest"
	"github.com/vietbui/chat-quality-agent/db/models"
)

const testEncryptionKey = "0123456789abcdef0123456789abcdef"

// remoteRunner records the leases that reach the runner.
type remoteRunner struct {
	mu     sync.Mutex
	leases []playwright.Lease
	busy   bool
	page   string
	// A runner from before Kitesurf, how its next connection fails, and the
	// tasks it was told to end, as "task/lease". It takes no such lease again.
	outdated bool
	refusal  string
	silent   bool // it opens sessions but answers no tool call
	released []string
}

func (r *remoteRunner) last() playwright.Lease {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leases[len(r.leases)-1]
}

func newRemoteRunner(t *testing.T) (*remoteRunner, *playwright.Client) {
	t.Helper()
	state := &remoteRunner{}
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "browser_snapshot"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		state.mu.Lock()
		refusal := state.refusal
		state.mu.Unlock()
		if refusal != "" {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: refusal}}}, nil, nil
		}
		text := "### Page\n- Page URL: " + state.page + "\n### Snapshot\n```yaml\n- heading \"Private\"\n```"
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	})
	tools := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		switch {
		case r.URL.Path == "/health":
			active := 0
			if state.busy {
				active = 1
			}
			_ = json.NewEncoder(w).Encode(playwright.Health{Active: active, Capacity: 1, TaskOrigins: true, RemoteBrowsers: true, RemoteAuth: !state.outdated})
		case r.URL.Path == "/sessions":
			var lease playwright.Lease
			_ = json.NewDecoder(r.Body).Decode(&lease)
			state.leases = append(state.leases, lease)
			if slices.Contains(state.released, lease.TaskID+"/"+lease.LeaseID) {
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"session_id": uuid.NewString(), "remote": lease.Remote != nil})
		case strings.HasSuffix(r.URL.Path, "/mcp"):
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			if state.silent && bytes.Contains(body, []byte(`"tools/call"`)) {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			state.mu.Unlock() // a tool of this server reads the state
			tools.ServeHTTP(w, r)
			state.mu.Lock()
		case strings.HasPrefix(r.URL.Path, "/tasks/"):
			_, task, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/tasks/"), "/")
			state.released = append(state.released, task)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(api.Close)
	client, err := playwright.NewClient(api.URL, "test-only-remote-browser-runner-token")
	if err != nil {
		t.Fatal(err)
	}
	return state, client
}

func TestSteelBrowsersMySQL(t *testing.T) {
	store := mysqlFixture(t)
	ctx := t.Context()
	if err := store.DB.AutoMigrate(&models.BrowserLogin{}); err != nil {
		t.Fatal(err)
	}
	vendor := steeltest.New(t)
	runner, client := newRemoteRunner(t)
	policies := &Policies{DB: store.DB}
	logins := Logins{DB: store.DB, Steel: vendor.Client, EncryptionKey: testEncryptionKey}
	browsers := Browsers{Runner: client, Logins: logins, Policies: policies}
	tenant, agent := uuid.NewString(), uuid.NewString()

	newTask := func(entry string) models.BrowserTask {
		t.Helper()
		task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: agent, Runtime: "native", Goal: "read", EntryURL: entry}
		if err := store.Create(ctx, &task); err != nil {
			t.Fatal(err)
		}
		return task
	}
	open := func(task models.BrowserTask) (Browser, error) {
		t.Helper()
		current, err := store.Get(ctx, tenant, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return browsers.Open(ctx, current, playwright.Lease{
			TenantID: tenant, TaskID: task.ID, LeaseID: strconv.FormatUint(current.Lease+1, 10), Origins: TaskOrigins(current),
		})
	}
	must := func(b Browser, err error) Browser {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	// Without a key the runner's own Chromium opens, as before.
	public := newTask("https://public.example.org/")
	must(open(public)).Close()
	if runner.last().Remote != nil || len(vendor.Browsers()) != 0 {
		t.Fatal("a company without a Steel key must not use Steel")
	}
	if err := browsers.SaveKey(ctx, tenant, "wrong"); !errors.Is(err, steel.ErrKey) {
		t.Fatal(err)
	}
	if err := browsers.SaveKey(ctx, tenant, steeltest.Key); err != nil {
		t.Fatal(err)
	}
	var stored models.AppSetting
	if err := store.DB.Where("tenant_id = ? AND setting_key = ?", tenant, steelKeySetting).Take(&stored).Error; err != nil ||
		stored.ValuePlain != "" || strings.Contains(string(stored.ValueEncrypted), steeltest.Key) {
		t.Fatal("the key must be stored encrypted", err)
	}

	// A public website: a new browser that ends with the task.
	browser := must(open(public))
	if lease := runner.last(); lease.Remote == nil || lease.Remote.ID != "browser-1" || lease.Remote.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("%+v", lease)
	}
	browser.Close()
	if b := vendor.Browsers()[0]; b.Live || b.Saves {
		t.Fatalf("%+v", b)
	}

	// A person signs in once.
	login, err := logins.Create(ctx, tenant, "ERP", "https://id.example.org/login", "https://erp.example.org/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := policies.Save(ctx, tenant, Policy{Enabled: true, OpenSites: true, MaxTokens: 40000, MaxSeconds: 600,
		Grants: map[string]Grant{agent: {Enabled: true, Runtime: "native", Logins: []string{login.ID}}}}); err != nil {
		t.Fatal(err)
	}
	erp := newTask("https://erp.example.org/orders")
	if _, err := open(erp); !errors.Is(err, loginRequired) {
		t.Fatal(err)
	}
	if err := browsers.Ready(ctx, erp); !errors.Is(err, loginRequired) {
		t.Fatal(err)
	}
	view, _, err := logins.SignIn(ctx, tenant, login.ID, "lan")
	if err != nil || !strings.HasPrefix(view, "https://") {
		t.Fatal(view, err)
	}
	if again, _, err := logins.SignIn(ctx, tenant, login.ID, "lan"); err != nil || again != view {
		t.Fatal("asking again must return the same window", again, err)
	}
	// The window gives full control, so a colleague neither sees nor saves it.
	if _, _, err := logins.SignIn(ctx, tenant, login.ID, "minh"); !errors.Is(err, ErrLoginInUse) {
		t.Fatal(err)
	}
	if _, err := logins.Finish(ctx, tenant, login.ID, "minh", true); !errors.Is(err, ErrLoginInUse) {
		t.Fatal(err)
	}
	if b := vendor.Browsers()[1]; !b.Saves || b.Page != "https://id.example.org/login" {
		t.Fatalf("%+v", b)
	}
	if err := logins.Delete(ctx, tenant, login.ID); !errors.Is(err, ErrLoginInUse) {
		t.Fatal(err)
	}
	if _, err := logins.Finish(ctx, uuid.NewString(), login.ID, "lan", true); err == nil {
		t.Fatal("another company closed the window")
	}
	saved, err := logins.Finish(ctx, tenant, login.ID, "lan", true)
	if err != nil || saved.Status != LoginSaving || vendor.Browsers()[1].Live {
		t.Fatalf("%+v %v", saved, err)
	}
	if _, err := open(erp); !errors.Is(err, playwright.ErrCapacity) {
		t.Fatal("a task waits while Steel saves the cookies", err)
	}
	vendor.SetProfile(saved.ProfileID, steel.ProfileReady)

	// The task gets the signed-in browser. It may pass the sign-in website.
	browser = must(open(erp))
	lease := runner.last()
	if b := vendor.Browsers()[2]; b.ProfileID != saved.ProfileID || !b.Saves ||
		strings.Join(lease.Origins, " ") != "https://erp.example.org https://id.example.org" {
		t.Fatalf("%+v %+v", b, lease)
	}
	other := newTask("https://erp.example.org/stock")
	if _, err := open(other); !errors.Is(err, playwright.ErrCapacity) || len(vendor.Browsers()) != 3 {
		t.Fatal("one task at a time may use a sign-in", err)
	}
	if _, _, err := logins.SignIn(ctx, tenant, login.ID, "lan"); !errors.Is(err, ErrLoginInUse) {
		t.Fatal(err)
	}

	// Waiting for approval keeps the page, and the approved task gets it back.
	wait := func(b Browser) {
		t.Helper()
		if err := b.(interface{ Park(context.Context) error }).Park(ctx); err != nil {
			t.Fatal(err)
		}
		b.(interface{ Detach() }).Detach()
	}
	wait(browser)
	wait(must(open(erp)))
	if runner.last().Remote.ID != "browser-3" || len(vendor.Browsers()) != 3 {
		t.Fatal("an approved task must continue in its own browser")
	}
	// Taking the sign-in away from the agent ends the signed-in browser.
	policy, _ := policies.Load(ctx, tenant)
	grant := policy.Grants[agent]
	grant.Logins = nil
	policy.Grants[agent] = grant
	if policy, err = policies.Save(ctx, tenant, policy); err != nil {
		t.Fatal(err)
	}
	must(open(erp)).Close()
	if b := vendor.Browsers(); b[2].Live || b[3].ProfileID != "" {
		t.Fatalf("%+v", b)
	}
	grant.Logins = []string{login.ID}
	policy.Grants[agent] = grant
	if _, err = policies.Save(ctx, tenant, policy); err != nil {
		t.Fatal(err)
	}

	// Steel still saves the cookies of the last task, then the next one runs.
	if _, err := open(other); !errors.Is(err, playwright.ErrCapacity) {
		t.Fatal(err)
	}
	vendor.SetProfile(saved.ProfileID, steel.ProfileReady)
	wait(must(open(other)))
	if err := browsers.Release(ctx, tenant, other.ID, 0); err != nil {
		t.Fatal(err)
	}
	if task, _ := store.Get(ctx, tenant, other.ID); task.RemoteSession != "" || vendor.Browsers()[4].Live {
		t.Fatalf("a rejected task must end its browser: %+v", task)
	}

	// No browser is bought while the runner is full.
	runner.busy = true
	if _, err := open(public); !errors.Is(err, playwright.ErrCapacity) || len(vendor.Browsers()) != 5 {
		t.Fatal(err)
	}
	runner.busy = false

	// Steel dropped the profile: the task says so and a person signs in again.
	vendor.SetProfile(saved.ProfileID, "")
	if _, err := open(other); !errors.Is(err, loginRequired) {
		t.Fatal(err)
	}
	if rows, err := logins.List(ctx, tenant); err != nil || rows[0].Status != LoginNeeded {
		t.Fatalf("%+v %v", rows, err)
	}
	vendor.Refuse(http.StatusPaymentRequired)
	if _, err := open(public); !errors.Is(err, steelNoCredit) {
		t.Fatal(err)
	}
	if _, _, err := logins.SignIn(ctx, tenant, login.ID, "lan"); err != nil {
		t.Fatal(err)
	}
	if row, err := logins.Finish(ctx, tenant, login.ID, "minh", false); err != nil || row.Status != LoginNeeded {
		t.Fatalf("%+v %v", row, err)
	}
	row, _ := logins.List(ctx, tenant)
	if err := logins.Delete(ctx, tenant, login.ID); err != nil || vendor.Profile(row[0].ProfileID) != "" {
		t.Fatal("deleting a sign-in must delete its cookies", err)
	}
}

func TestSteelBrowsersDoNotStayOpenMySQL(t *testing.T) {
	store := mysqlFixture(t)
	ctx := t.Context()
	if err := store.DB.AutoMigrate(&models.BrowserLogin{}); err != nil {
		t.Fatal(err)
	}
	vendor := steeltest.New(t)
	runner, client := newRemoteRunner(t)
	policies := &Policies{DB: store.DB}
	logins := Logins{DB: store.DB, Steel: vendor.Client, EncryptionKey: testEncryptionKey}
	browsers := Browsers{Runner: client, Logins: logins, Policies: policies}
	tenant, agent := uuid.NewString(), uuid.NewString()
	check := func(ok bool, format string, args ...any) {
		t.Helper()
		if !ok {
			t.Fatalf(format, args...)
		}
	}
	check(browsers.SaveKey(ctx, tenant, steeltest.Key) == nil, "key")
	login, err := logins.Create(ctx, tenant, "ERP", "https://erp.example.org/login", "")
	check(err == nil, "%v", err)
	_, _, err = logins.SignIn(ctx, tenant, login.ID, "lan")
	check(err == nil, "%v", err)
	login, err = logins.Finish(ctx, tenant, login.ID, "lan", true)
	check(err == nil, "%v", err)
	profile := login.ProfileID
	vendor.SetProfile(profile, steel.ProfileReady)
	_, err = policies.Save(ctx, tenant, Policy{Enabled: true, OpenSites: true, MaxTokens: 40000, MaxSeconds: 600,
		Grants: map[string]Grant{agent: {Enabled: true, Runtime: "native", Logins: []string{login.ID}}}})
	check(err == nil, "%v", err)
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: agent, Runtime: "native", Goal: "read", EntryURL: "https://erp.example.org/"}
	check(store.Create(ctx, &task) == nil, "create")
	lease := 0
	open := func() Browser {
		t.Helper()
		lease++
		try := func() (Browser, error) {
			current, err := store.Get(ctx, tenant, task.ID)
			check(err == nil, "%v", err)
			return browsers.Open(ctx, current, playwright.Lease{TenantID: tenant, TaskID: task.ID, LeaseID: strconv.Itoa(lease), Origins: TaskOrigins(current)})
		}
		browser, err := try()
		if errors.Is(err, playwright.ErrCapacity) { // Steel saves the cookies of the last browser
			vendor.SetProfile(profile, steel.ProfileReady)
			browser, err = try()
		}
		check(err == nil, "%v", err)
		return browser
	}
	held := func() bool {
		t.Helper()
		rows, err := logins.List(ctx, tenant)
		check(err == nil && len(rows) == 1, "%v", err)
		return active(rows[0].TaskUntil)
	}

	// The next run of a task does not reuse the browser of a run that broke off.
	// The late end of that run leaves the new browser and its sign-in alone.
	first := open()
	second := open()
	b := vendor.Browsers()
	check(len(b) == 3 && !b[1].Live && b[2].Live, "%+v", b)
	first.Close()
	check(vendor.Browsers()[2].Live && held(), "the first run ended the browser of the second")

	// The agent never reads a page of a website that nobody approved.
	_, err = second.ListTools(ctx)
	check(err == nil, "%v", err)
	for page, withheld := range map[string]bool{"https://erp.example.org/a?token=1": false, "about:blank": false, "https://mail.example.org/": true, "http://erp.example.org/": true} {
		runner.page = page
		result, err := second.CallTool(ctx, "browser_snapshot", json.RawMessage(`{}`))
		check(err == nil && result.IsError == withheld && strings.Contains(result.Text, "Private") != withheld, "%s: %+v %v", page, result, err)
	}

	// Steel does not answer when the task ends. The browser stays on record
	// until the sweep ends it, but not while the task still works.
	vendor.Down(true)
	second.Close()
	vendor.Down(false)
	check(browsers.Sweep(ctx) == nil && vendor.Browsers()[2].Live && held(), "a queued task keeps its record")
	check(store.DB.Model(&task).Update("status", Failed).Error == nil, "status")
	check(browsers.Sweep(ctx) == nil && !vendor.Browsers()[2].Live && !held(), "the sweep must end the browser")
	check(store.DB.Model(&task).Update("status", Queued).Error == nil, "status")

	// A connection test has no record to sweep, so Steel ends its browser soon.
	vendor.SetProfile(profile, steel.ProfileReady)
	trial, err := browsers.Open(ctx, models.BrowserTask{ID: uuid.NewString(), TenantID: tenant, AgentID: agent, EntryURL: task.EntryURL}, playwright.Lease{TenantID: tenant, TaskID: "trial", LeaseID: "1", Origins: []string{"https://erp.example.org"}})
	check(err == nil && vendor.Browsers()[3].TimeoutMS == testTime.Milliseconds(), "%+v %v", vendor.Browsers()[3], err)
	trial.Close()

	// Only the old key can end the browsers it opened.
	open()
	check(errors.Is(browsers.SaveKey(ctx, tenant, "wrong"), steel.ErrKey) && vendor.Browsers()[4].Live, "a refused key changes nothing")
	check(browsers.SaveKey(ctx, tenant, steeltest.OtherKey) == nil && !vendor.Browsers()[4].Live && !held(), "%+v", vendor.Browsers()[4])
	for _, b := range vendor.Browsers() {
		check(!b.Stale, "a browser started before Steel had stored the last cookies: %+v", b)
	}

	// Another person never starts in a colleague's account.
	vendor.SetProfile(profile, steel.ProfileReady)
	_, _, err = logins.SignIn(ctx, tenant, login.ID, "lan")
	check(err == nil && vendor.Browsers()[5].ProfileID == profile, "%+v %v", vendor.Browsers()[5], err)
	_, err = logins.Finish(ctx, tenant, login.ID, "lan", false)
	check(err == nil, "%v", err)
	_, _, err = logins.SignIn(ctx, tenant, login.ID, "minh")
	check(err == nil && vendor.Browsers()[6].ProfileID != profile && vendor.Profile(profile) == "", "%+v %v", vendor.Browsers()[6], err)

	// Deleting the company ends the open window and removes its cookies.
	forget := browsers.Forget(ctx, tenant)
	check(store.DB.Where("tenant_id = ?", tenant).Delete(&models.BrowserLogin{}).Error == nil, "delete")
	forget()
	check(!vendor.Browsers()[6].Live && vendor.Profile(vendor.Browsers()[6].ProfileID) == "", "%+v", vendor.Browsers()[6])
}

func TestSteelSignInIsNeverOldMySQL(t *testing.T) {
	store := mysqlFixture(t)
	ctx := t.Context()
	if err := store.DB.AutoMigrate(&models.BrowserLogin{}); err != nil {
		t.Fatal(err)
	}
	vendor := steeltest.New(t)
	logins := Logins{DB: store.DB, Steel: vendor.Client, EncryptionKey: testEncryptionKey}
	tenant := uuid.NewString()
	check := func(ok bool, format string, args ...any) {
		t.Helper()
		if !ok {
			t.Fatalf(format, args...)
		}
	}
	check(logins.SaveKey(ctx, tenant, steeltest.Key) == nil, "key")
	login, err := logins.Create(ctx, tenant, "ERP", "https://erp.example.org/login", "")
	check(err == nil, "%v", err)
	status := func(want string) models.BrowserLogin {
		t.Helper()
		rows, err := logins.List(ctx, tenant)
		check(err == nil && len(rows) == 1 && rows[0].Status == want, "want %q: %+v %v", want, rows, err)
		return rows[0]
	}
	signIn := func() string {
		t.Helper()
		_, _, err := logins.SignIn(ctx, tenant, login.ID, "lan")
		check(err == nil, "%v", err)
		row, err := logins.Finish(ctx, tenant, login.ID, "lan", true)
		check(err == nil && row.Status == LoginSaving, "%+v %v", row, err)
		return row.ProfileID
	}
	profile := signIn()
	status(LoginSaving)
	vendor.SetProfile(profile, steel.ProfileReady)
	status(LoginReady)

	// Signing in again: Steel shows the profile as ready all the time.
	check(signIn() == profile && vendor.Profile(profile) == steel.ProfileReady, "%s", profile)
	row := status(LoginSaving)
	check(errors.Is(logins.hold(ctx, &row, "task", time.Now().Add(time.Hour)), ErrLoginInUse), "a task took the old cookies")
	vendor.SetProfile(profile, steel.ProfileReady)
	row = status(LoginReady)
	check(row.SavingUntil == nil, "%+v", row)

	// Steel opens no browser, so the saved cookies stay in use.
	vendor.Refuse(http.StatusTooManyRequests)
	_, _, err = logins.SignIn(ctx, tenant, login.ID, "lan")
	check(errors.Is(err, steel.ErrBusy), "%v", err)
	status(LoginReady)

	// One person gives up while Steel still opens the window, and a second asks
	// for one. The first browser must not end up with the second person.
	secondWaits, firstDone, secondDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	vendor.BeforeCreate(func() {
		if _, err := logins.Finish(ctx, tenant, login.ID, "lan", false); err != nil {
			t.Error(err)
		}
		vendor.BeforeCreate(func() { close(secondWaits); <-firstDone })
		go func() {
			_, _, err := logins.SignIn(ctx, tenant, login.ID, "minh")
			secondDone <- err
		}()
		<-secondWaits
	})
	_, _, err = logins.SignIn(ctx, tenant, login.ID, "lan")
	close(firstDone)
	second := <-secondDone
	check(errors.Is(err, ErrLoginClosed) && second == nil, "%v %v", err, second)
	row = status(LoginNeeded)
	live := 0
	for _, b := range vendor.Browsers() {
		if b.Live {
			live++
			check(b.ID == row.SessionID && b.ProfileID == row.ProfileID && b.ProfileID != profile, "%+v %+v", b, row)
		}
	}
	check(live == 1 && row.SignedInBy == "minh", "%d %+v", live, row)
}

// A task that needs a person's setup ends with the reason instead of retrying.
func TestTaskEndsWhenSetupIsMissingMySQL(t *testing.T) {
	s := mysqlFixture(t)
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), Goal: "inspect"}
	switchAgents(t, s, task.TenantID, true)
	if err := s.Create(t.Context(), &task); err != nil {
		t.Fatal(err)
	}
	r := Runner{Store: s,
		Resolve: func(context.Context, models.BrowserTask) (Model, error) { return nil, nil },
		Open:    func(context.Context, playwright.Lease) (Browser, error) { return nil, loginRequired }}
	if err := r.Run(t.Context(), task.TenantID, task.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(t.Context(), task.TenantID, task.ID); err != nil || got.Status != Failed || got.ErrorCode != "browser_login_required" {
		t.Fatalf("%+v %v", got, err)
	}
}

// CQA's own runner has no Chromium, so a company without a vendor key can't
// start a task on it.
func TestEmbeddedRunnerNeedsSteelKeyMySQL(t *testing.T) {
	store := mysqlFixture(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.mjs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := playwright.NewEmbedded(t.Context(), dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	browsers := Browsers{Runner: client, Policies: &Policies{DB: store.DB}, Logins: Logins{DB: store.DB, EncryptionKey: testEncryptionKey}}
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: uuid.NewString(), EntryURL: "https://erp.example.com/"}
	if err := browsers.Ready(t.Context(), task); !errors.Is(err, vendorMissing) {
		t.Fatal(err)
	}
	if _, err := browsers.Open(t.Context(), task, playwright.Lease{}); !errors.Is(err, vendorMissing) {
		t.Fatal(err)
	}
}
