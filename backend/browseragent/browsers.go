package browseragent

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/browseragent/playwright"
	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/gorm"
)

const (
	// Steel ends a browser after this time. It is the longest its entry plan allows.
	remoteTime = time.Hour
	// A connection test has no task on record that could end its browser later.
	testTime = 3 * time.Minute
	// A browser with less time left than this is replaced instead of reused.
	remoteMargin = 2 * time.Minute
)

// Browsers opens the browser of a task: at Steel for a company that saved a
// Steel key, otherwise the runner's own Chromium.
type Browsers struct {
	Runner   *playwright.Client
	Logins   Logins
	Policies *Policies
}

// Ready reports why a new task would fail before it can open a browser.
func (b Browsers) Ready(ctx context.Context, task models.BrowserTask) error {
	key, err := b.Logins.Key(ctx, task.TenantID)
	if err != nil {
		return err
	}
	if key == "" {
		if b.Runner.RemoteOnly() {
			return steelMissing
		}
		return nil
	}
	login, err := b.login(ctx, task)
	if err != nil || login == nil {
		return err
	}
	if login.Status == LoginNeeded && !held(*login) {
		return loginRequired
	}
	return nil
}

func (b Browsers) login(ctx context.Context, task models.BrowserTask) (*models.BrowserLogin, error) {
	policy, err := b.Policies.Load(ctx, task.TenantID)
	if err != nil {
		return nil, err
	}
	return b.Logins.forTask(ctx, policy.Grants[task.AgentID], task)
}

func (b Browsers) Open(ctx context.Context, task models.BrowserTask, lease playwright.Lease) (Browser, error) {
	key, err := b.Logins.Key(ctx, task.TenantID)
	if err != nil {
		return nil, err
	}
	if key == "" {
		if b.Runner.RemoteOnly() {
			return nil, steelMissing
		}
		return b.Runner.Open(ctx, lease)
	}

	login, err := b.login(ctx, task)
	if err != nil {
		return nil, err
	}
	loginID := ""
	if login != nil {
		loginID = login.ID
	}

	session, until, err := b.parked(ctx, key, task, loginID)
	if err != nil {
		return nil, err
	}
	reused := session.ID != ""
	if !reused {
		if session, until, err = b.create(ctx, key, task, login); err != nil {
			return nil, err
		}
	}
	end := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := b.end(ctx, key, task.TenantID, task.ID, session.ID, until); err != nil {
			log.Printf("[browser-tasks] Steel browser of task %s still open: %v", task.ID, err)
		}
	}

	lease.Origins = slices.Clone(lease.Origins)
	if login != nil {
		// A signed-in website may pass through its sign-in page on the way.
		if origin, ok := PageOrigin(login.LoginURL); ok && !slices.Contains(lease.Origins, origin) && len(lease.Origins) < MaxTaskOrigins {
			lease.Origins = append(lease.Origins, origin)
		}
	}
	lease.Remote = &playwright.Remote{ID: session.ID, Endpoint: session.Endpoint, ExpiresAt: until.UnixMilli()}
	opened, err := b.Runner.Open(ctx, lease)
	if err != nil {
		// Keep a browser that holds the task's page: the task tries again.
		if !reused || b.setParked(context.WithoutCancel(ctx), task, session.ID, true) != nil {
			end()
		}
		return nil, err
	}
	return remoteBrowser{Session: opened, origins: lease.Origins, end: end,
		parked: func(ctx context.Context) error { return b.setParked(ctx, task, session.ID, true) }}, nil
}

// parked returns the Steel browser that kept the page for an approval. Any
// other browser that the task still has is left from a run that broke off, so
// it ends here.
func (b Browsers) parked(ctx context.Context, key string, task models.BrowserTask, loginID string) (steel.Session, time.Time, error) {
	if task.RemoteSession == "" || task.RemoteUntil == nil {
		return steel.Session{}, time.Time{}, nil
	}
	if task.RemoteParked && time.Until(*task.RemoteUntil) > remoteMargin && task.RemoteLogin == loginID {
		session, err := b.Logins.Steel.Get(ctx, key, task.RemoteSession)
		if err != nil && !errors.Is(err, steel.ErrNotFound) {
			return steel.Session{}, time.Time{}, setupError(err)
		}
		if err == nil && session.Live() {
			err := b.setParked(ctx, task, session.ID, false)
			return session, *task.RemoteUntil, err
		}
	}
	err := b.end(ctx, key, task.TenantID, task.ID, task.RemoteSession, *task.RemoteUntil)
	return steel.Session{}, time.Time{}, setupError(err)
}

// setParked fails when another run of the task already took the browser.
func (b Browsers) setParked(ctx context.Context, task models.BrowserTask, sessionID string, parked bool) error {
	res := b.Logins.DB.WithContext(ctx).Model(&models.BrowserTask{}).
		Where("tenant_id = ? AND id = ? AND remote_session = ? AND remote_parked = ?", task.TenantID, task.ID, sessionID, !parked).
		UpdateColumn("remote_parked", parked)
	if res.Error == nil && res.RowsAffected == 0 {
		return playwright.ErrDisconnected
	}
	return res.Error
}

func (b Browsers) create(ctx context.Context, key string, task models.BrowserTask, login *models.BrowserLogin) (steel.Session, time.Time, error) {
	// Ask the runner first: a Steel browser costs money from its first second.
	health, err := b.Runner.Health(ctx)
	if err != nil {
		return steel.Session{}, time.Time{}, err
	}
	if !health.RemoteBrowsers {
		return steel.Session{}, time.Time{}, runnerOutdated
	}
	if health.Active >= health.Capacity {
		return steel.Session{}, time.Time{}, playwright.ErrCapacity
	}
	if login != nil && login.SavingUntil != nil {
		if err := b.Logins.refresh(ctx, key, login); err != nil {
			return steel.Session{}, time.Time{}, err
		}
		if login.SavingUntil != nil {
			return steel.Session{}, time.Time{}, playwright.ErrCapacity
		}
	}
	if err := b.Runner.Start(ctx); err != nil {
		return steel.Session{}, time.Time{}, err
	}
	// MySQL keeps milliseconds. The time also tells this hold on the sign-in
	// from a later one of the same task.
	options := steel.Options{Timeout: remoteTime}
	if task.Status == "" {
		options.Timeout = testTime
	}
	until := time.Now().Add(options.Timeout).Truncate(time.Millisecond)
	loginID := ""
	if login != nil {
		err := b.Logins.hold(ctx, login, task.ID, until)
		if errors.Is(err, ErrLoginInUse) {
			return steel.Session{}, time.Time{}, playwright.ErrCapacity
		}
		if err != nil {
			return steel.Session{}, time.Time{}, err
		}
		// Save the cookies again afterwards: many websites renew them.
		options.ProfileID, options.SaveProfile, loginID = login.ProfileID, true, login.ID
	}
	// Finish the request even when the caller has gone: otherwise Steel could
	// open a browser that nobody knows to end.
	session, err := b.Logins.Steel.Create(context.WithoutCancel(ctx), key, options)
	if err == nil {
		err = b.Logins.DB.WithContext(ctx).Model(&models.BrowserTask{}).Where("tenant_id = ? AND id = ?", task.TenantID, task.ID).
			UpdateColumns(map[string]any{"remote_session": session.ID, "remote_login": loginID, "remote_until": until, "remote_parked": false}).Error
	}
	if err == nil {
		return session, until, nil
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_ = b.end(cleanup, key, task.TenantID, task.ID, session.ID, until)
	switch {
	case errors.Is(err, steel.ErrBusy):
		return steel.Session{}, time.Time{}, playwright.ErrCapacity
	case errors.Is(err, steel.ErrProfile) && login != nil:
		_, _ = b.Logins.locked(cleanup, login.TenantID, login.ID, func(_ *gorm.DB, row *models.BrowserLogin) error {
			row.Status = LoginNeeded
			return nil
		})
		return steel.Session{}, time.Time{}, loginRequired
	}
	return steel.Session{}, time.Time{}, setupError(err)
}

// end stops paying for the browser and frees its sign-in. When Steel does not
// confirm, the task keeps its record, so that Sweep or its next run tries again.
func (b Browsers) end(ctx context.Context, key, tenant, taskID, sessionID string, until time.Time) error {
	if sessionID != "" {
		if err := b.Logins.saving(ctx, key, tenant, taskID, until); err != nil {
			return err
		}
		if err := b.Logins.Steel.Release(ctx, key, sessionID); err != nil {
			return err
		}
		if err := b.Logins.DB.WithContext(ctx).Model(&models.BrowserTask{}).
			Where("tenant_id = ? AND id = ? AND remote_session = ?", tenant, taskID, sessionID).
			UpdateColumns(map[string]any{"remote_session": "", "remote_login": "", "remote_until": nil, "remote_parked": false}).Error; err != nil {
			return err
		}
	}
	return b.Logins.free(ctx, tenant, taskID, until)
}

func (b Browsers) endTask(ctx context.Context, key string, task models.BrowserTask) error {
	return setupError(b.end(ctx, key, task.TenantID, task.ID, task.RemoteSession, *task.RemoteUntil))
}

// openTasks returns the tasks whose Steel browser may still run.
func (b Browsers) openTasks(ctx context.Context) *gorm.DB {
	return b.Logins.DB.WithContext(ctx).Select("tenant_id", "id", "lease", "remote_session", "remote_until").
		Where("remote_until > ? AND remote_session <> ''", time.Now())
}

// Release ends the browser of a task that waited for a person.
func (b Browsers) Release(ctx context.Context, tenant, taskID string, lease uint64) error {
	err := b.Runner.Release(ctx, tenant, taskID, lease)
	var task models.BrowserTask
	loadErr := b.openTasks(ctx).Where("tenant_id = ? AND id = ? AND lease = ?", tenant, taskID, lease).Take(&task).Error
	if errors.Is(loadErr, gorm.ErrRecordNotFound) {
		return err
	}
	if loadErr != nil {
		return errors.Join(err, loadErr)
	}
	key, keyErr := b.Logins.Key(ctx, tenant)
	if keyErr != nil {
		return errors.Join(err, keyErr)
	}
	return errors.Join(err, b.endTask(ctx, key, task))
}

// Sweep ends the browsers of tasks that are over but could not end their
// browser themselves, for example because CQA restarted.
func (b Browsers) Sweep(ctx context.Context) error {
	var tasks []models.BrowserTask
	if err := b.openTasks(ctx).Where("status NOT IN ?", []string{Queued, Running, WaitingForHuman}).
		Order("remote_until").Limit(20).Find(&tasks).Error; err != nil || len(tasks) == 0 {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var failed error
	for _, task := range tasks {
		key, err := b.Logins.Key(ctx, task.TenantID)
		if err == nil {
			err = b.endTask(ctx, key, task)
		}
		failed = errors.Join(failed, err)
	}
	return failed
}

// SaveKey changes the company's key. Browsers opened with the old key end
// first, because only that key can end them.
func (b Browsers) SaveKey(ctx context.Context, tenant, key string) error {
	old, err := b.Logins.Key(ctx, tenant)
	if err != nil {
		return err
	}
	if err := b.Logins.SaveKey(ctx, tenant, key); err != nil {
		return err
	}
	if old != "" && old != key {
		b.endAll(ctx, tenant, old)
	}
	return nil
}

// endAll ends every open browser of a company, as far as Steel answers.
func (b Browsers) endAll(ctx context.Context, tenant, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	var tasks []models.BrowserTask
	_ = b.openTasks(ctx).Where("tenant_id = ?", tenant).Find(&tasks).Error
	for _, task := range tasks {
		_ = b.endTask(ctx, key, task)
	}
	var logins []models.BrowserLogin
	_ = b.Logins.DB.WithContext(ctx).Where("tenant_id = ? AND session_id <> ''", tenant).Find(&logins).Error
	for _, login := range logins {
		_ = b.Logins.Steel.Release(ctx, key, login.SessionID)
		_ = b.Logins.closeWindow(ctx, tenant, login.ID, login.SessionID, LoginNeeded)
	}
}

// Forget prepares the end of a company: the returned function ends its browsers
// and deletes its cookies at Steel once the company is deleted here. Steel drops
// what it can't reach by itself: browsers within an hour, unused profiles after
// 30 days.
func (b Browsers) Forget(ctx context.Context, tenant string) func() {
	key, err := b.Logins.Key(ctx, tenant)
	if err != nil || key == "" {
		return func() {}
	}
	var tasks []models.BrowserTask
	_ = b.openTasks(ctx).Where("tenant_id = ?", tenant).Find(&tasks).Error
	var logins []models.BrowserLogin
	_ = b.Logins.DB.WithContext(ctx).Where("tenant_id = ?", tenant).Find(&logins).Error
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		for _, task := range tasks {
			_ = b.Logins.Steel.Release(ctx, key, task.RemoteSession)
		}
		for _, login := range logins {
			if login.SessionID != "" {
				_ = b.Logins.Steel.Release(ctx, key, login.SessionID)
			}
			if login.ProfileID != "" {
				_ = b.Logins.Steel.DeleteProfile(ctx, key, login.ProfileID)
			}
		}
	}
}

// remoteBrowser also ends the Steel browser when the task closes it. A task
// that waits for approval parks it instead, which keeps the page.
type remoteBrowser struct {
	*playwright.Session
	origins []string
	parked  func(context.Context) error
	end     func()
}

// CallTool withholds a page of a website that nobody approved. The runner's
// guard keeps such pages from opening. This check does not depend on it.
func (r remoteBrowser) CallTool(ctx context.Context, name string, args json.RawMessage) (playwright.Result, error) {
	result, err := r.Session.CallTool(ctx, name, args)
	if err != nil {
		return result, err
	}
	page, err := url.Parse(ReadSnapshot(result.Text).URL)
	if err != nil || page.Host != "" && (page.Scheme != "https" ||
		!slices.Contains(r.origins, "https://"+strings.TrimSuffix(strings.ToLower(page.Host), ":443"))) {
		return playwright.Result{Text: "The browser is on a website that is not approved for this task.", IsError: true}, nil
	}
	return result, nil
}

func (r remoteBrowser) Park(ctx context.Context) error {
	if err := r.Session.Park(ctx); err != nil {
		return err
	}
	return r.parked(ctx)
}

func (r remoteBrowser) Close() error {
	err := r.Session.Close()
	r.end()
	return err
}
