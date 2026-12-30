package browseragent

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf/kitesurftest"
	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/browseragent/steel/steeltest"
	"github.com/vietbui/chat-quality-agent/db/models"
)

type kitesurfFixture struct {
	t        *testing.T
	store    Store
	cloud    *kitesurftest.Server
	steel    *steeltest.Server
	runner   *remoteRunner
	policies *Policies
	browsers Browsers
	tenant   string
	agent    string
}

func newKitesurfFixture(t *testing.T) *kitesurfFixture {
	t.Helper()
	store := mysqlFixture(t)
	if err := store.DB.AutoMigrate(&models.BrowserLogin{}); err != nil {
		t.Fatal(err)
	}
	f := &kitesurfFixture{t: t, store: store, cloud: kitesurftest.New(t), steel: steeltest.New(t), policies: &Policies{DB: store.DB},
		tenant: uuid.NewString(), agent: uuid.NewString()}
	var client *playwright.Client
	f.runner, client = newRemoteRunner(t)
	f.browsers = Browsers{Runner: client, Policies: f.policies, Kitesurf: f.cloud.Client,
		Logins: Logins{DB: store.DB, Steel: f.steel.Client, EncryptionKey: testEncryptionKey}}
	return f
}

func (f *kitesurfFixture) check(ok bool, format string, args ...any) {
	f.t.Helper()
	if !ok {
		f.t.Fatalf(format, args...)
	}
}

func (f *kitesurfFixture) prefer(vendor string, logins ...string) {
	f.t.Helper()
	policy, err := f.policies.Load(f.t.Context(), f.tenant)
	f.check(err == nil, "%v", err)
	policy.Enabled, policy.OpenSites, policy.Vendor = true, true, vendor
	policy.Grants[f.agent] = Grant{Enabled: true, Runtime: "native", Logins: logins}
	_, err = f.policies.Save(f.t.Context(), f.tenant, policy)
	f.check(err == nil, "%v", err)
}

func (f *kitesurfFixture) task(entry string) models.BrowserTask {
	f.t.Helper()
	task := models.BrowserTask{ID: uuid.NewString(), TenantID: f.tenant, AgentID: f.agent, Runtime: "native", Goal: "read", EntryURL: entry}
	f.check(f.store.Create(f.t.Context(), &task) == nil, "create")
	f.check(f.store.DB.Model(&task).UpdateColumn("lease", 1).Error == nil, "lease")
	return task
}

func (f *kitesurfFixture) saved(task models.BrowserTask) models.BrowserTask {
	f.t.Helper()
	current, err := f.store.Get(f.t.Context(), f.tenant, task.ID)
	f.check(err == nil, "%v", err)
	return current
}

// open is the next run of the task. An approved task keeps its lease number.
func (f *kitesurfFixture) open(task models.BrowserTask) (Browser, error) {
	current := f.saved(task)
	return f.browsers.Open(f.t.Context(), current, playwright.Lease{TenantID: f.tenant, TaskID: task.ID,
		LeaseID: strconv.FormatUint(current.Lease, 10), Origins: TaskOrigins(current)})
}

// wait leaves the browser to the runner, like a task that asks for approval.
func (f *kitesurfFixture) wait(b Browser, err error) {
	f.t.Helper()
	f.check(err == nil, "%v", err)
	f.check(b.(interface{ Park(context.Context) error }).Park(f.t.Context()) == nil, "park")
	b.(interface{ Detach() }).Detach()
}

func TestKitesurfBrowsersMySQL(t *testing.T) {
	f := newKitesurfFixture(t)
	ctx := t.Context()
	wrong := kitesurf.Key{AccountID: kitesurftest.Key.AccountID, APIToken: "wrong"}
	f.check(errors.Is(f.browsers.SaveKitesurfKey(ctx, f.tenant, wrong), kitesurf.ErrKey), "a wrong key was saved")
	keys, err := f.browsers.Keys(ctx, f.tenant)
	f.check(err == nil && !keys.Any(), "%+v %v", keys, err)
	f.check(f.browsers.SaveKitesurfKey(ctx, f.tenant, kitesurftest.Key) == nil, "key")
	var stored models.AppSetting
	err = f.store.DB.Where("tenant_id = ? AND setting_key = ?", f.tenant, kitesurfKeySetting).Take(&stored).Error
	f.check(err == nil && stored.ValuePlain == "" && !strings.Contains(string(stored.ValueEncrypted), kitesurftest.Key.APIToken), "the key must be stored encrypted")

	// The only vendor with a key is used without choosing it.
	public := f.task("https://public.example.org/")
	browser, err := f.open(public)
	f.check(err == nil, "%v", err)
	remote := f.runner.last().Remote
	f.check(remote != nil && remote.Endpoint == f.cloud.Client.Endpoint(kitesurftest.Key) && remote.KeepAlive &&
		remote.Authorization == kitesurftest.Key.Authorization() && len(remote.ID) <= 64 && isKitesurf(remote.ID), "%+v", remote)
	f.check(f.saved(public).RemoteSession == remote.ID, "the task must know its browser")
	_ = browser.Close()
	f.check(f.saved(public).RemoteSession == "", "the browser ended")

	// An approved task gets its own browser back, also after the company changed
	// to another vendor. The next task goes there.
	f.wait(f.open(public))
	parked := f.runner.last().Remote.ID
	f.check(f.browsers.SaveKey(ctx, f.tenant, steeltest.Key) == nil, "steel key")
	f.prefer(VendorSteel)
	f.wait(f.open(public))
	f.check(f.runner.last().Remote.ID == parked && len(f.steel.Browsers()) == 0, "%+v", f.runner.last().Remote)
	other := f.task("https://other.example.org/")
	browser, err = f.open(other)
	f.check(err == nil && f.runner.last().Remote.ID == "browser-1" && f.runner.last().Remote.Authorization == "", "%+v %v", f.runner.last().Remote, err)
	_ = browser.Close()

	// The other way round: a page kept at Steel stays there.
	f.wait(f.open(other))
	f.prefer(VendorKitesurf)
	browser, err = f.open(other)
	f.check(err == nil && f.runner.last().Remote.ID == "browser-2", "%+v %v", f.runner.last().Remote, err)
	_ = browser.Close()
	f.check(!f.steel.Browsers()[1].Live, "the Steel browser must end")

	// Rejecting the task ends the browser at the runner. Steel is not asked.
	f.steel.Down(true)
	f.check(f.browsers.Release(ctx, f.tenant, public.ID, 1) == nil && f.saved(public).RemoteSession == "", "release")
	f.check(slices.Contains(f.runner.released, public.ID+"/1"), "%v", f.runner.released)
	f.steel.Down(false)

	// No key change touches a page that waits for approval. The runner holds it
	// without the key, and refuses a lease that it was told to end.
	waiting := f.task("https://public.example.org/")
	f.wait(f.open(waiting))
	parked = f.runner.last().Remote.ID
	f.check(f.browsers.SaveKey(ctx, f.tenant, steeltest.OtherKey) == nil, "steel key change")
	f.check(f.browsers.SaveKitesurfKey(ctx, f.tenant, kitesurftest.OtherKey) == nil, "kitesurf key change")
	f.wait(f.open(waiting))
	remote = f.runner.last().Remote
	f.check(remote.ID == parked && remote.Authorization == kitesurftest.OtherKey.Authorization(), "%+v", remote)
	// A runner that does not answer for a moment still has the page.
	f.runner.silent = true
	_, err = f.open(waiting)
	f.check(errors.Is(err, playwright.ErrDisconnected) && f.saved(waiting).RemoteParked, "%v", err)
	f.runner.silent = false
	f.wait(f.open(waiting))
	f.check(f.runner.last().Remote.ID == parked, "%+v", f.runner.last().Remote)
	// Without a Kitesurf key the approved task loads its page at Steel.
	f.check(f.browsers.SaveKitesurfKey(ctx, f.tenant, kitesurf.Key{}) == nil, "kitesurf key removal")
	browser, err = f.open(waiting)
	f.check(err == nil && f.runner.last().Remote.ID == "browser-3", "%+v %v", f.runner.last().Remote, err)
	_ = browser.Close()

	// The sweep ends what a task that is over left behind.
	f.check(f.browsers.SaveKitesurfKey(ctx, f.tenant, kitesurftest.Key) == nil, "key")
	over := f.task("https://public.example.org/")
	f.wait(f.open(over))
	f.check(f.store.DB.Model(&models.BrowserTask{}).Where("id = ?", over.ID).Update("status", Failed).Error == nil, "status")
	f.check(f.browsers.Sweep(ctx) == nil && f.saved(over).RemoteSession == "", "sweep")
	f.check(slices.Contains(f.runner.released, over.ID+"/1"), "%v", f.runner.released)

	// Deleting the company ends its browsers, but not before the company is gone.
	last := f.task("https://public.example.org/")
	f.wait(f.open(last))
	forget := f.browsers.Forget(ctx, f.tenant)
	f.check(!slices.Contains(f.runner.released, last.ID+"/1"), "too early")
	forget()
	f.check(slices.Contains(f.runner.released, last.ID+"/1"), "%v", f.runner.released)

	// Without either key the runner's own Chromium opens, as before.
	f.check(f.browsers.SaveKitesurfKey(ctx, f.tenant, kitesurf.Key{}) == nil && f.browsers.SaveKey(ctx, f.tenant, "") == nil, "clear")
	browser, err = f.open(other)
	f.check(err == nil && f.runner.last().Remote == nil, "%+v %v", f.runner.last(), err)
	_ = browser.Close()
}

// Only Steel keeps sign-ins, so a task that needs one never runs at Kitesurf.
func TestSavedSignInOpensAtSteelMySQL(t *testing.T) {
	f := newKitesurfFixture(t)
	ctx := t.Context()
	f.check(f.browsers.SaveKey(ctx, f.tenant, steeltest.Key) == nil, "steel key")
	f.check(f.browsers.SaveKitesurfKey(ctx, f.tenant, kitesurftest.Key) == nil, "kitesurf key")
	logins := f.browsers.Logins
	login, err := logins.Create(ctx, f.tenant, "ERP", "https://erp.example.org/login", "")
	f.check(err == nil, "%v", err)
	_, _, err = logins.SignIn(ctx, f.tenant, login.ID, "lan")
	f.check(err == nil, "%v", err)
	login, err = logins.Finish(ctx, f.tenant, login.ID, "lan", true)
	f.check(err == nil, "%v", err)
	f.steel.SetProfile(login.ProfileID, steel.ProfileReady)
	f.prefer(VendorKitesurf, login.ID)

	erp, public := f.task("https://erp.example.org/orders"), f.task("https://public.example.org/")
	browser, err := f.open(erp)
	f.check(err == nil && f.runner.last().Remote.ID == "browser-2" && f.steel.Browsers()[1].ProfileID == login.ProfileID, "%+v %v", f.runner.last().Remote, err)
	_ = browser.Close()
	browser, err = f.open(public)
	f.check(err == nil && isKitesurf(f.runner.last().Remote.ID), "%+v %v", f.runner.last().Remote, err)
	_ = browser.Close()

	f.check(f.browsers.SaveKey(ctx, f.tenant, "") == nil, "clear")
	f.check(errors.Is(f.browsers.Ready(ctx, erp), steelMissing) && f.browsers.Ready(ctx, public) == nil, "ready")
	_, err = f.open(erp)
	f.check(errors.Is(err, steelMissing), "a task that needs a sign-in must not work signed out: %v", err)
}

func TestKitesurfRefusalReachesTheTaskMySQL(t *testing.T) {
	f := newKitesurfFixture(t)
	f.check(f.browsers.SaveKitesurfKey(t.Context(), f.tenant, kitesurftest.Key) == nil, "key")
	task := f.task("https://public.example.org/")
	for text, want := range map[string]error{
		"Error: WebSocket error: wss://api 401 Unauthorized\n{}":                                         kitesurfKeyBad,
		"Error: WebSocket error: wss://api 429 Too Many Requests\nBrowser time limit exceeded for today": kitesurfLimit,
		"Error: WebSocket error: wss://api 429 Too Many Requests\nCall log:":                             playwright.ErrCapacity,
	} {
		f.runner.refusal = text
		_, err := f.open(task)
		f.check(errors.Is(err, want), "%q: %v", text, err)
		f.check(f.saved(task).RemoteSession == "", "a refused browser needs no cleanup")
	}
	// An outage is no reason to give up: the task tries again.
	f.runner.refusal = "Error: WebSocket error: wss://api 502 Bad Gateway"
	_, err := f.open(task)
	var setup SetupError
	f.check(err != nil && !errors.As(err, &setup) && !errors.Is(err, playwright.ErrCapacity), "%v", err)

	f.runner.refusal, f.runner.outdated = "", true
	opened := len(f.runner.leases)
	_, err = f.open(task)
	f.check(errors.Is(err, runnerOutdated) && len(f.runner.leases) == opened, "an old runner would connect without the key: %v", err)
}
