package orderactions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// testDatabase gives each test its own MySQL database. It runs only when
// MESSENGER_LABELS_TEST_DSN points at a MySQL server (same as the other
// MySQL integration tests).
func testDatabase(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("MESSENGER_LABELS_TEST_DSN")
	if dsn == "" {
		t.Skip("MySQL integration requires MESSENGER_LABELS_TEST_DSN")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	cfg.DBName, cfg.ParseTime = "", true
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("cannot connect to test MySQL")
	}
	name := "cqa_orderactions_" + strings.ReplaceAll(pkg.NewUUID(), "-", "")[:16]
	if err := admin.Exec("CREATE DATABASE `" + name + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE `" + name + "`") })
	cfg.DBName = name
	database, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AutoMigrate(&models.OrderAction{}, &models.OrderCart{}, &models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	saved := db.DB
	db.DB = database
	t.Cleanup(func() { db.DB = saved })
}

type fakeWriter struct {
	calls    int
	method   string
	endpoint string
	body     any
	err      error
	response string
}

func (w *fakeWriter) WriteJSON(_ context.Context, method string, endpoint string, body any) (json.RawMessage, error) {
	w.calls++
	w.method = method
	w.endpoint = endpoint
	w.body = body
	if w.err != nil {
		return nil, w.err
	}
	return json.RawMessage(w.response), nil
}

func TestCommitApprovalActions(t *testing.T) {
	testDatabase(t)
	for _, tc := range []struct {
		kind     string
		endpoint string
		status   string
	}{
		{KindApprove, "saorders/25458/duyet", ApprovalStatusApproved},
		{KindUnapprove, "saorders/25458/huy_duyet", ApprovalStatusPending},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			action := draft(t, tc.kind)
			writer := &fakeWriter{response: fmt.Sprintf(`{"code":200,"message":"Success","data":{"id":25458,"MA_HOA_DON":"CQA-260101-ABCDEF","TRANG_THAI_DUYET":%q}}`, tc.status)}
			outcome, err := Commit(context.Background(), action.ID, "u", writer, allowCommit)
			if err != nil || outcome.Status != StatusDone || outcome.OrderCode != action.OrderCode {
				t.Fatalf("outcome = %+v, err = %v", outcome, err)
			}
			body, ok := writer.body.(map[string]any)
			if writer.method != "POST" || writer.endpoint != tc.endpoint || !ok || len(body) != 0 {
				t.Errorf("write = %s %s %#v", writer.method, writer.endpoint, writer.body)
			}
		})
	}
}

func TestCommitApprovalUnverifiedResponseIsUnknown(t *testing.T) {
	testDatabase(t)
	responses := []string{
		`{"code":200,"data":{"id":25458,"MA_HOA_DON":"CQA-260101-ABCDEF","TRANG_THAI_DUYET":"1"}}`,
		`{"code":200,"data":{"id":999,"MA_HOA_DON":"CQA-260101-ABCDEF","TRANG_THAI_DUYET":"2"}}`,
		`{"code":200,"data":{"id":25458,"MA_HOA_DON":"OTHER","TRANG_THAI_DUYET":"2"}}`,
		`{"code":200,"message":"Success"}`,
		`not-json`,
	}
	for _, response := range responses {
		action := draft(t, KindApprove)
		outcome, err := Commit(context.Background(), action.ID, "u", &fakeWriter{response: response}, allowCommit)
		if err != nil || outcome.Status != StatusUnknown || status(t, action.ID) != StatusUnknown {
			t.Errorf("response %q: outcome=%+v err=%v stored=%s", response, outcome, err, status(t, action.ID))
		}
	}
}

func draft(t *testing.T, kind string) *models.OrderAction {
	t.Helper()
	action := &models.OrderAction{
		TenantID: "tenant", Kind: kind, WorkKey: "zalo_session:c:u", ZaloUserID: "u",
		CustomerCode: "KH125", OrderID: 25458, OrderCode: "CQA-260101-ABCDEF",
		Payload: `{"MA_HOA_DON":"CQA-260101-ABCDEF"}`,
	}
	if err := Save(context.Background(), action); err != nil {
		t.Fatal(err)
	}
	return action
}

func status(t *testing.T, id string) string {
	t.Helper()
	var action models.OrderAction
	if err := db.DB.First(&action, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return action.Status
}

func TestCommitWritesExactlyOnce(t *testing.T) {
	testDatabase(t)
	action := draft(t, KindCreate)
	writer := &fakeWriter{response: `{"code":200,"message":"Success","data":{"id":25460,"MA_HOA_DON":"CQA-260101-ABCDEF"}}`}

	if _, err := Commit(context.Background(), action.ID, "someone-else", writer, allowCommit); !errors.Is(err, ErrNotClaimable) {
		t.Fatalf("another user confirmed: %v", err)
	}
	outcome, err := Commit(context.Background(), action.ID, "u", writer, allowCommit)
	if err != nil || outcome.Status != StatusDone || outcome.OrderCode != "CQA-260101-ABCDEF" || writer.endpoint != "saorders/create" {
		t.Fatalf("first confirm: %+v %v %s", outcome, err, writer.endpoint)
	}
	if _, err := Commit(context.Background(), action.ID, "u", writer, allowCommit); !errors.Is(err, ErrNotClaimable) {
		t.Fatalf("redelivered confirm: %v", err)
	}
	if writer.calls != 1 || status(t, action.ID) != StatusDone {
		t.Fatalf("writes=%d status=%s", writer.calls, status(t, action.ID))
	}
}

// allowCommit stands for a caller whose chat keeps its authority.
func allowCommit(context.Context) (bool, error) { return true, nil }

// The caller's live check runs after Commit's own reads, right before the
// write: a chat that lost its authority writes nothing.
func TestCommitRechecksAuthorityBeforeTheWrite(t *testing.T) {
	testDatabase(t)
	action := draft(t, KindCreate)
	writer := &fakeWriter{response: `{"code":200,"message":"Success","data":{"id":25460,"MA_HOA_DON":"CQA-260101-ABCDEF"}}`}
	checked := 0
	revoked := func(context.Context) (bool, error) {
		checked++
		if got := status(t, action.ID); got != StatusExecuting {
			t.Errorf("checked while the draft was %s", got)
		}
		return false, nil
	}
	if _, err := Commit(context.Background(), action.ID, "u", writer, revoked); !errors.Is(err, ErrNoLongerAllowed) {
		t.Fatalf("revoked chat committed: %v", err)
	}
	if checked != 1 || writer.calls != 0 || status(t, action.ID) != StatusDeclined {
		t.Fatalf("checks=%d writes=%d status=%s", checked, writer.calls, status(t, action.ID))
	}
	if _, err := Commit(context.Background(), action.ID, "u", writer, nil); err == nil || writer.calls != 0 {
		t.Fatalf("commit without a check: %v", err)
	}

	// An authority that could not be read (a database error) writes
	// nothing and hands the draft back as it was: the customer's next
	// confirmation commits it.
	unread := draft(t, KindCreate)
	var before models.OrderAction
	if err := db.DB.First(&before, "id = ?", unread.ID).Error; err != nil {
		t.Fatal(err)
	}
	failing := func(context.Context) (bool, error) { return false, errors.New("injected database error") }
	if _, err := Commit(context.Background(), unread.ID, "u", writer, failing); !errors.Is(err, ErrHandedBack) || errors.Is(err, ErrNoLongerAllowed) {
		t.Fatalf("unreadable authority: %v", err)
	}
	var after models.OrderAction
	if err := db.DB.First(&after, "id = ?", unread.ID).Error; err != nil {
		t.Fatal(err)
	}
	if writer.calls != 0 || after.Status != StatusPending || after.ConfirmedAt != nil ||
		after.OrderCode != before.OrderCode || after.Payload != before.Payload {
		t.Fatalf("draft after an unreadable authority: writes=%d %+v", writer.calls, after)
	}
	if outcome, err := Commit(context.Background(), unread.ID, "u", writer, allowCommit); err != nil || outcome.Status != StatusDone || writer.calls != 1 {
		t.Fatalf("next confirmation: %+v %v writes=%d", outcome, err, writer.calls)
	}
}

// A draft saved while another draft of the chat was claimed replaces it.
// When the claimed draft's authority cannot be read, it is superseded, not
// pending again: it can never be confirmed once the newer draft is handled.
// No clock decides it: the newer draft here carries an older timestamp, as
// if saved by a process whose clock lags.
func TestUnreadableAuthorityNeverRevivesAReplacedDraft(t *testing.T) {
	testDatabase(t)
	ctx := context.Background()
	claimed := draft(t, KindCreate)
	var newer *models.OrderAction
	failing := func(context.Context) (bool, error) {
		newer = draft(t, KindCreate) // the customer asks for a new draft meanwhile
		if err := db.DB.Model(&models.OrderAction{}).Where("id = ?", newer.ID).
			Update("created_at", claimed.CreatedAt.Add(-time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
		return false, errors.New("injected database error")
	}
	writer := &fakeWriter{response: `{"code":200,"message":"Success","data":{"id":25460,"MA_HOA_DON":"CQA-260101-ABCDEF"}}`}
	if _, err := Commit(ctx, claimed.ID, "u", writer, failing); err == nil || errors.Is(err, ErrHandedBack) || errors.Is(err, ErrNoLongerAllowed) {
		t.Fatalf("unreadable authority after a newer draft: %v", err)
	}
	if writer.calls != 0 || status(t, claimed.ID) != StatusSuperseded {
		t.Fatalf("replaced draft: writes=%d status=%s", writer.calls, status(t, claimed.ID))
	}
	if pending, ok, err := Pending(ctx, "tenant", "zalo_session:c:u"); err != nil || !ok || pending.ID != newer.ID {
		t.Fatalf("pending draft = %+v %v %v, want the newer one", pending, ok, err)
	}
	if !Decline(ctx, newer.ID, "u") {
		t.Fatal("decline the newer draft")
	}
	if pending, ok, err := Pending(ctx, "tenant", "zalo_session:c:u"); err != nil || ok {
		t.Fatalf("a replaced draft is pending again: %+v %v", pending, err)
	}
	if _, err := Commit(ctx, claimed.ID, "u", writer, allowCommit); !errors.Is(err, ErrNotClaimable) || writer.calls != 0 {
		t.Fatalf("replaced draft confirmed: %v writes=%d", err, writer.calls)
	}

	// The chat's current draft shares its timestamp with an older one: it
	// is handed back pending all the same, and a draft saved after the
	// hand-back supersedes it as usual.
	older := draft(t, KindCreate)
	current := draft(t, KindCreate)
	if err := db.DB.Model(&models.OrderAction{}).Where("id = ?", older.ID).Update("created_at", current.CreatedAt).Error; err != nil {
		t.Fatal(err)
	}
	unreadable := func(context.Context) (bool, error) { return false, errors.New("injected database error") }
	if _, err := Commit(ctx, current.ID, "u", writer, unreadable); !errors.Is(err, ErrHandedBack) || status(t, current.ID) != StatusPending {
		t.Fatalf("current draft after an unreadable authority: %v status=%s", err, status(t, current.ID))
	}
	later := draft(t, KindCreate)
	if status(t, current.ID) != StatusSuperseded || status(t, later.ID) != StatusPending {
		t.Fatalf("after a later draft: current=%s later=%s", status(t, current.ID), status(t, later.ID))
	}
}

func TestCommitOutcomes(t *testing.T) {
	testDatabase(t)
	rejected := draft(t, KindUpdate)
	writer := &fakeWriter{err: fmt.Errorf("%w: HTTP 400", pkg.ErrCloudifyRejected)}
	if outcome, _ := Commit(context.Background(), rejected.ID, "u", writer, allowCommit); outcome.Status != StatusFailed || writer.endpoint != "saorders/25458/update" {
		t.Errorf("rejected write: %+v %s", outcome, writer.endpoint)
	}
	timedOut := draft(t, KindCreate)
	writer = &fakeWriter{err: context.DeadlineExceeded}
	if outcome, _ := Commit(context.Background(), timedOut.ID, "u", writer, allowCommit); outcome.Status != StatusUnknown || !strings.Contains(outcome.Message, "CQA-260101-ABCDEF") {
		t.Errorf("timed-out write: %+v", outcome)
	}
}

func TestSaveSupersedesAndExpiry(t *testing.T) {
	testDatabase(t)
	first := draft(t, KindCreate)
	second := draft(t, KindCreate)
	if status(t, first.ID) != StatusSuperseded {
		t.Errorf("older draft should be superseded, got %s", status(t, first.ID))
	}
	if pending, ok, err := Pending(context.Background(), "tenant", "zalo_session:c:u"); err != nil || !ok || pending.ID != second.ID {
		t.Errorf("pending draft = %+v %v %v", pending, ok, err)
	}
	db.DB.Model(&models.OrderAction{}).Where("id = ?", second.ID).Update("expires_at", time.Now().Add(-time.Minute))
	if _, ok, err := Pending(context.Background(), "tenant", "zalo_session:c:u"); err != nil || ok {
		t.Error("expired draft must not be pending")
	}
	if _, err := Commit(context.Background(), second.ID, "u", &fakeWriter{}, allowCommit); !errors.Is(err, ErrNotClaimable) {
		t.Errorf("expired draft committed: %v", err)
	}
	third := draft(t, KindCancel)
	if !Decline(context.Background(), third.ID, "u") || status(t, third.ID) != StatusDeclined {
		t.Error("decline failed")
	}
}

// A commit interrupted after its claim (a crash, or every attempt to record
// the outcome refused) must not leave the draft "processing" until it
// expires: the sweep marks it unknown, which tells the chat to check Cloudify.
func TestSweepStaleCommitsMarksInterruptedDraftsUnknown(t *testing.T) {
	testDatabase(t)
	stale, running := draft(t, KindCreate), draft(t, KindUpdate)
	for id, confirmed := range map[string]time.Time{
		stale.ID:   time.Now().Add(-staleCommitAfter - time.Minute),
		running.ID: time.Now().Add(-time.Minute),
	} {
		if err := db.DB.Model(&models.OrderAction{}).Where("id = ?", id).
			UpdateColumns(map[string]any{"status": StatusExecuting, "confirmed_at": confirmed, "updated_at": confirmed}).Error; err != nil {
			t.Fatal(err)
		}
	}

	n, err := SweepStaleCommits(t.Context())

	if err != nil || n != 1 {
		t.Fatalf("swept %d: %v", n, err)
	}
	if got := status(t, stale.ID); got != StatusUnknown {
		t.Fatalf("interrupted commit: %s", got)
	}
	if got := status(t, running.ID); got != StatusExecuting {
		t.Fatalf("a commit still running must be left alone: %s", got)
	}
	var swept models.OrderAction
	if err := db.DB.First(&swept, "id = ?", stale.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reply := ConfirmedDraftReply(swept); !strings.Contains(reply, "chưa xác định") {
		t.Fatalf("the chat must be told to check Cloudify, got %q", reply)
	}
}

// A draft Commit could not read is never claimed: nothing leaves it
// "executing" without a recorded outcome.
func TestCommitReadsTheDraftBeforeClaimingIt(t *testing.T) {
	testDatabase(t)
	action := draft(t, KindCreate)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := Commit(ctx, action.ID, "u", &fakeWriter{}, allowCommit); err == nil {
		t.Fatal("an unreadable draft must be an error")
	}
	if got := status(t, action.ID); got != StatusPending {
		t.Fatalf("the draft must stay pending, got %s", got)
	}
}

// A Commit slower than the sweep cutoff never writes a draft the sweep
// already closed as unknown, and never overwrites that state.
func TestCommitDoesNotWriteADraftTheSweepClosed(t *testing.T) {
	testDatabase(t)
	action := draft(t, KindCreate)
	writer := &fakeWriter{response: `{"code":200,"data":{"id":1,"MA_HOA_DON":"CQA-260101-ABCDEF"}}`}
	sweptDuringCommit := func(context.Context) (bool, error) {
		err := db.DB.Model(&models.OrderAction{}).Where("id = ?", action.ID).
			Updates(map[string]any{"status": StatusUnknown, "error": staleCommitError}).Error
		return true, err
	}

	_, err := Commit(t.Context(), action.ID, "u", writer, sweptDuringCommit)

	if !errors.Is(err, ErrNotClaimable) || writer.calls != 0 {
		t.Fatalf("err=%v writes=%d", err, writer.calls)
	}
	if got := status(t, action.ID); got != StatusUnknown {
		t.Fatalf("status %s", got)
	}
}

// The sweep closes the cart of an interrupted commit: it is never checked
// out again, and its chat is free to open a new cart.
func TestSweptCommitClosesItsCart(t *testing.T) {
	testDatabase(t)
	action := draft(t, KindCreate)
	key := action.WorkKey
	cart := models.OrderCart{ID: pkg.NewUUID(), TenantID: action.TenantID, OpenKey: &key, Status: CartOpen,
		DraftID: action.ID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := db.DB.Create(&cart).Error; err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-staleCommitAfter - time.Minute)
	if err := db.DB.Model(&models.OrderAction{}).Where("id = ?", action.ID).
		UpdateColumns(map[string]any{"cart_id": cart.ID, "status": StatusExecuting, "confirmed_at": stale, "updated_at": stale}).Error; err != nil {
		t.Fatal(err)
	}

	if n, err := SweepStaleCommits(t.Context()); err != nil || n != 1 {
		t.Fatalf("swept %d: %v", n, err)
	}

	var after models.OrderCart
	if err := db.DB.First(&after, "id = ?", cart.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != CartUncertain || after.OpenKey != nil {
		t.Fatalf("cart %s open_key=%v", after.Status, after.OpenKey)
	}
	if status(t, action.ID) != StatusUnknown {
		t.Fatalf("draft %s", status(t, action.ID))
	}
}

// Unreadable debt-hold settings are not "the rule is off": nothing is
// written and the draft is handed back for the next confirmation.
func TestCommitHandsBackWhenDebtHoldSettingsAreUnreadable(t *testing.T) {
	testDatabase(t)
	action := draft(t, KindCreate)
	if err := db.DB.Migrator().DropTable(&models.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	writer := &fakeWriter{response: `{"code":200,"message":"Success","data":{"id":25460,"MA_HOA_DON":"CQA-260101-ABCDEF"}}`}
	if _, err := Commit(context.Background(), action.ID, "u", writer, allowCommit); !errors.Is(err, ErrHandedBack) {
		t.Fatalf("commit with unreadable settings: %v", err)
	}
	if writer.calls != 0 || status(t, action.ID) != StatusPending {
		t.Fatalf("writes=%d status=%s, want nothing written and the draft pending", writer.calls, status(t, action.ID))
	}
}
