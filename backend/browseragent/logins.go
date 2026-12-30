package browseragent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/browseragent/kitesurf"
	"github.com/vietbui/chat-quality-agent/browseragent/steel"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	steelKeySetting = "browser_steel_key"
	signInTime      = 15 * time.Minute
	// Steel needs seconds to store the cookies. After this time CQA goes on.
	savingTime = 3 * time.Minute
	// The session ID of a window that Steel is still opening starts with this.
	opening   = "opening-"
	maxLogins = 32
)

// States of a saved sign-in. The empty state needs a person to sign in.
const (
	LoginNeeded = ""
	LoginSaving = "saving"
	LoginReady  = "ready"
)

var (
	ErrLoginInUse  = errors.New("browser sign-in is in use")
	ErrLoginClosed = errors.New("browser sign-in window has closed")
	ErrLoginInput  = errors.New("invalid browser sign-in")
)

// SetupError ends a task that can't run until a person changes the setup. Its
// text is the task's error code.
type SetupError string

func (e SetupError) Error() string { return "browser setup: " + string(e) }

const (
	vendorMissing  SetupError = "browser_not_configured"
	steelMissing   SetupError = "steel_not_configured"
	steelKeyBad    SetupError = "steel_key_invalid"
	steelNoCredit  SetupError = "steel_no_credit"
	kitesurfKeyBad SetupError = "kitesurf_key_invalid"
	kitesurfLimit  SetupError = "kitesurf_limit"
	loginRequired  SetupError = "browser_login_required"
	runnerOutdated SetupError = "browser_runner_outdated"
)

// setupError turns a refusal by a vendor that only a person can fix into the
// matching task error. Other errors stay, so the task tries again.
func setupError(err error) error {
	switch {
	case errors.Is(err, steel.ErrKey):
		return steelKeyBad
	case errors.Is(err, steel.ErrCredit):
		return steelNoCredit
	case errors.Is(err, kitesurf.ErrKey):
		return kitesurfKeyBad
	case errors.Is(err, kitesurf.ErrLimit):
		return kitesurfLimit
	}
	return err
}

// Logins keeps each company's Steel key and its saved website sign-ins.
type Logins struct {
	DB            *gorm.DB
	Steel         steel.Client
	EncryptionKey string
}

// Key returns the company's Steel key, or "" when it has none.
func (l Logins) Key(ctx context.Context, tenant string) (string, error) {
	return l.secret(ctx, tenant, steelKeySetting)
}

// SaveKey stores a key that Steel accepts. An empty key removes it.
func (l Logins) SaveKey(ctx context.Context, tenant, key string) error {
	if key != "" {
		if err := l.Steel.Check(ctx, key); err != nil {
			return err
		}
	}
	return l.saveSecret(ctx, tenant, steelKeySetting, key)
}

// secret reads an encrypted setting of the company, or "" when it has none.
func (l Logins) secret(ctx context.Context, tenant, setting string) (string, error) {
	var row models.AppSetting
	err := l.DB.WithContext(ctx).Select("value_encrypted").
		Where("tenant_id = ? AND setting_key = ?", tenant, setting).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	plain, err := pkg.Decrypt(row.ValueEncrypted, l.EncryptionKey)
	if err != nil {
		return "", nil // the server's encryption key changed: ask for the key again
	}
	return string(plain), nil
}

// saveSecret encrypts a setting of the company. An empty value removes it.
func (l Logins) saveSecret(ctx context.Context, tenant, setting, value string) error {
	if value == "" {
		return l.DB.WithContext(ctx).Where("tenant_id = ? AND setting_key = ?", tenant, setting).
			Delete(&models.AppSetting{}).Error
	}
	encrypted, err := pkg.Encrypt([]byte(value), l.EncryptionKey)
	if err != nil {
		return err
	}
	return l.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_encrypted", "value_plain", "updated_at"}),
	}).Create(&models.AppSetting{ID: uuid.NewString(), TenantID: tenant, SettingKey: setting, ValueEncrypted: encrypted}).Error
}

// LoginSite is the website whose tasks use the sign-in.
func LoginSite(login models.BrowserLogin) string {
	site, _ := PageOrigin(login.SiteURL)
	return site
}

func (l Logins) List(ctx context.Context, tenant string) ([]models.BrowserLogin, error) {
	rows := []models.BrowserLogin{}
	if err := l.DB.WithContext(ctx).Where("tenant_id = ?", tenant).Order("name, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Status != LoginSaving {
			continue
		}
		// The list stays readable when Steel does not answer.
		if key, err := l.Key(ctx, tenant); err == nil && key != "" {
			_ = l.refresh(ctx, key, &rows[i])
		}
	}
	return rows, nil
}

func (l Logins) Create(ctx context.Context, tenant, name, loginURL, siteURL string) (models.BrowserLogin, error) {
	name = strings.TrimSpace(name)
	if siteURL == "" {
		siteURL = loginURL
	}
	_, loginOK := PageOrigin(loginURL)
	_, siteOK := PageOrigin(siteURL)
	if name == "" || len([]rune(name)) > 120 || !loginOK || !siteOK {
		return models.BrowserLogin{}, ErrLoginInput
	}
	var count int64
	if err := l.DB.WithContext(ctx).Model(&models.BrowserLogin{}).Where("tenant_id = ?", tenant).Count(&count).Error; err != nil {
		return models.BrowserLogin{}, err
	}
	if count >= maxLogins {
		return models.BrowserLogin{}, ErrLoginInput
	}
	login := models.BrowserLogin{ID: uuid.NewString(), TenantID: tenant, Name: name, LoginURL: loginURL, SiteURL: siteURL}
	return login, l.DB.WithContext(ctx).Create(&login).Error
}

// locked changes one sign-in while no other request can.
func (l Logins) locked(ctx context.Context, tenant, id string, change func(*gorm.DB, *models.BrowserLogin) error) (models.BrowserLogin, error) {
	var login models.BrowserLogin
	err := l.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenant, id).Take(&login).Error; err != nil {
			return err
		}
		if err := change(tx, &login); err != nil {
			return err
		}
		return tx.Save(&login).Error
	})
	return login, err
}

func active(until *time.Time) bool { return until != nil && until.After(time.Now()) }

// held reports that a task has the sign-in. The extra minute lets Steel store
// the cookies of a browser that reached its time limit.
func held(login models.BrowserLogin) bool {
	return login.TaskUntil != nil && time.Since(*login.TaskUntil) < time.Minute
}

// SigningIn reports that a person has the sign-in window open.
func SigningIn(login models.BrowserLogin) bool {
	return login.SessionID != "" && active(login.SessionUntil)
}

// SignIn opens a browser on the sign-in page and returns the address where a
// person controls it. The address gives full control, so only the person who
// asked may see it. Asking again while the browser is open returns the same one.
// Another person starts signed out, never in a colleague's account.
func (l Logins) SignIn(ctx context.Context, tenant, id, user string) (string, time.Time, error) {
	key, err := l.Key(ctx, tenant)
	if err != nil {
		return "", time.Time{}, err
	}
	if key == "" {
		return "", time.Time{}, steelMissing
	}
	until := time.Now().Add(signInTime)
	window := opening + uuid.NewString()
	var open models.BrowserLogin
	before, replaced := LoginNeeded, ""
	login, err := l.locked(ctx, tenant, id, func(_ *gorm.DB, row *models.BrowserLogin) error {
		if held(*row) || SigningIn(*row) && row.SignedInBy != user {
			return ErrLoginInUse
		}
		if SigningIn(*row) {
			open = *row
			return nil
		}
		// The old cookies may already be replaced when this browser ends, so
		// tasks wait until a person confirms the new sign-in.
		before = row.Status
		if row.SignedInBy != user {
			before, replaced, row.ProfileID, row.SignedInBy = LoginNeeded, row.ProfileID, "", user
		}
		row.Status, row.SessionID, row.SessionUntil = LoginNeeded, window, &until
		return nil
	})
	if err != nil {
		return "", time.Time{}, err
	}
	if open.ID != "" {
		if strings.HasPrefix(open.SessionID, opening) {
			return "", time.Time{}, ErrLoginInUse
		}
		session, err := l.Steel.Get(ctx, key, open.SessionID)
		if err != nil {
			return "", time.Time{}, setupError(err)
		}
		if session.Live() {
			return session.ViewURL, *open.SessionUntil, nil
		}
		if err := l.closeWindow(ctx, tenant, id, open.SessionID, LoginNeeded); err != nil {
			return "", time.Time{}, err
		}
		return "", time.Time{}, ErrLoginClosed
	}

	if replaced != "" {
		_ = l.Steel.DeleteProfile(ctx, key, replaced)
	}
	options := steel.Options{Timeout: signInTime, ProfileID: login.ProfileID, SaveProfile: true}
	// Finish the request even when the person has gone: otherwise Steel could
	// open a browser that nobody knows to end.
	session, err := l.Steel.Create(context.WithoutCancel(ctx), key, options)
	if errors.Is(err, steel.ErrProfile) {
		before, options.ProfileID = LoginNeeded, ""
		session, err = l.Steel.Create(context.WithoutCancel(ctx), key, options)
	}
	if err == nil {
		err = l.Steel.Navigate(ctx, key, session.ID, login.LoginURL)
	}
	if err == nil {
		_, err = l.locked(ctx, tenant, id, func(_ *gorm.DB, row *models.BrowserLogin) error {
			if row.SessionID != window {
				return ErrLoginClosed
			}
			row.SessionID, row.SavingUntil = session.ID, nil
			if session.ProfileID != "" {
				row.ProfileID = session.ProfileID
			}
			return nil
		})
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if session.ID != "" {
			before = LoginNeeded
			_ = l.Steel.Release(cleanup, key, session.ID)
		}
		// Without a browser the saved cookies are as good as before.
		_ = l.closeWindow(cleanup, tenant, id, window, before)
		return "", time.Time{}, setupError(err)
	}
	return session.ViewURL, until, nil
}

func (l Logins) closeWindow(ctx context.Context, tenant, id, session, status string) error {
	_, err := l.locked(ctx, tenant, id, func(_ *gorm.DB, row *models.BrowserLogin) error {
		if row.SessionID == session {
			row.Status, row.SessionID, row.SessionUntil = status, "", nil
		}
		return nil
	})
	return err
}

// Finish ends the sign-in browser. With save, Steel stores the cookies and
// tasks can use them once it has; otherwise the sign-in stays needed. Only the
// person who signed in can save.
func (l Logins) Finish(ctx context.Context, tenant, id, user string, save bool) (models.BrowserLogin, error) {
	var login models.BrowserLogin
	if err := l.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, id).Take(&login).Error; err != nil {
		return login, err
	}
	if !SigningIn(login) {
		return login, ErrLoginClosed
	}
	if save && login.SignedInBy != user {
		return login, ErrLoginInUse
	}
	key, err := l.Key(ctx, tenant)
	if err != nil {
		return login, err
	}
	if key == "" {
		return login, steelMissing
	}
	var session steel.Session
	savedAt := ""
	if !strings.HasPrefix(login.SessionID, opening) {
		if session, err = l.Steel.Get(ctx, key, login.SessionID); err != nil && !errors.Is(err, steel.ErrNotFound) {
			return login, setupError(err)
		}
		if save {
			if savedAt, err = l.savedAt(ctx, key, login.ProfileID); err != nil {
				return login, setupError(err)
			}
		}
		if err := l.Steel.Release(ctx, key, login.SessionID); err != nil {
			return login, setupError(err)
		}
	}
	return l.locked(ctx, tenant, id, func(_ *gorm.DB, row *models.BrowserLogin) error {
		if row.SessionID != login.SessionID {
			return ErrLoginClosed
		}
		row.Status, row.SessionID, row.SessionUntil = LoginNeeded, "", nil
		if save && session.Live() && row.ProfileID != "" {
			now := time.Now()
			until := now.Add(savingTime)
			row.Status, row.SignedInAt, row.SavingUntil, row.SavedAt = LoginSaving, &now, &until, savedAt
		}
		return nil
	})
}

// savedAt returns when Steel last stored the cookies, or "" when it never has.
// Read it before a browser ends to notice the save that follows.
func (l Logins) savedAt(ctx context.Context, key, profileID string) (string, error) {
	profile, err := l.Steel.Profile(ctx, key, profileID)
	if err != nil && !errors.Is(err, steel.ErrNotFound) {
		return "", err
	}
	if profile.Status != steel.ProfileReady {
		return "", nil
	}
	return profile.UpdatedAt, nil
}

// refresh asks Steel whether it has stored the cookies.
func (l Logins) refresh(ctx context.Context, key string, login *models.BrowserLogin) error {
	profile, err := l.Steel.Profile(ctx, key, login.ProfileID)
	if err != nil && !errors.Is(err, steel.ErrNotFound) {
		return setupError(err)
	}
	next, waits := LoginNeeded, active(login.SavingUntil)
	switch profile.Status {
	case steel.ProfileReady:
		if waits && profile.UpdatedAt == login.SavedAt {
			return nil
		}
		next = LoginReady
	case steel.ProfileUploading:
		if waits {
			return nil
		}
	}
	updated, err := l.locked(ctx, login.TenantID, login.ID, func(_ *gorm.DB, row *models.BrowserLogin) error {
		if row.SavingUntil == nil || login.SavingUntil == nil || !row.SavingUntil.Equal(*login.SavingUntil) {
			return nil // another browser has ended since
		}
		row.SavingUntil = nil
		if row.Status != LoginNeeded {
			row.Status = next
		}
		return nil
	})
	if err == nil {
		*login = updated
	}
	return err
}

// Delete removes the sign-in here and its cookies at Steel.
func (l Logins) Delete(ctx context.Context, tenant, id string) error {
	key, err := l.Key(ctx, tenant)
	if err != nil {
		return err
	}
	_, err = l.locked(ctx, tenant, id, func(_ *gorm.DB, row *models.BrowserLogin) error {
		if held(*row) || SigningIn(*row) {
			return ErrLoginInUse
		}
		// Keep tasks and other managers away while Steel deletes the cookies.
		row.Status = LoginNeeded
		return nil
	})
	if err != nil {
		return err
	}
	var login models.BrowserLogin
	if err := l.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, id).Take(&login).Error; err != nil {
		return err
	}
	// Without a key CQA can't reach Steel, which drops an unused profile by
	// itself after 30 days.
	if key != "" && login.ProfileID != "" {
		if err := l.Steel.DeleteProfile(ctx, key, login.ProfileID); err != nil {
			return setupError(err)
		}
	}
	return l.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, id).Delete(&models.BrowserLogin{}).Error
}

// forTask returns the sign-in the agent may use on the task's website, or nil.
func (l Logins) forTask(ctx context.Context, grant Grant, task models.BrowserTask) (*models.BrowserLogin, error) {
	site, ok := PageOrigin(task.EntryURL)
	if !ok || len(grant.Logins) == 0 {
		return nil, nil
	}
	var rows []models.BrowserLogin
	if err := l.DB.WithContext(ctx).Where("tenant_id = ? AND id IN ?", task.TenantID, grant.Logins).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rows, func(login models.BrowserLogin) bool { return LoginSite(login) == site })
	if i < 0 {
		return nil, nil
	}
	return &rows[i], nil
}

// hold gives the sign-in to one task until the given time.
func (l Logins) hold(ctx context.Context, login *models.BrowserLogin, taskID string, until time.Time) error {
	updated, err := l.locked(ctx, login.TenantID, login.ID, func(_ *gorm.DB, row *models.BrowserLogin) error {
		if SigningIn(*row) || row.TaskID != taskID && held(*row) || row.SavingUntil != nil {
			return ErrLoginInUse
		}
		if row.Status != LoginReady {
			return loginRequired
		}
		row.TaskID, row.TaskUntil = taskID, &until
		return nil
	})
	if err == nil {
		*login = updated
	}
	return err
}

// holdOf selects the sign-in that hold gave to the task until the given time.
func (l Logins) holdOf(ctx context.Context, tenant, taskID string, until time.Time) *gorm.DB {
	return l.DB.WithContext(ctx).Model(&models.BrowserLogin{}).
		Where("tenant_id = ? AND task_id = ? AND task_until = ?", tenant, taskID, until)
}

// saving notes that Steel is about to store the cookies of the task's browser.
// Trying again keeps the first note, because the save may be done by then.
func (l Logins) saving(ctx context.Context, key, tenant, taskID string, until time.Time) error {
	if !active(&until) {
		return nil // the browser ended by itself, and so did its save
	}
	var login models.BrowserLogin
	err := l.holdOf(ctx, tenant, taskID, until).Where("saving_until IS NULL").Take(&login).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	savedAt, err := l.savedAt(ctx, key, login.ProfileID)
	if err != nil {
		return err
	}
	return l.holdOf(ctx, tenant, taskID, until).Where("saving_until IS NULL").
		Updates(map[string]any{"saved_at": savedAt, "saving_until": time.Now().Add(savingTime)}).Error
}

// free ends the hold. The next task still waits for a save that saving noted.
func (l Logins) free(ctx context.Context, tenant, taskID string, until time.Time) error {
	return l.holdOf(ctx, tenant, taskID, until).Updates(map[string]any{"task_id": "", "task_until": nil,
		"saving_until": gorm.Expr("IF(saving_until IS NULL, NULL, ?)", time.Now().Add(savingTime))}).Error
}
