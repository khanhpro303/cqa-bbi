package cloudifyorders

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestOwnerNoticeReplyRequiresExactPeerAccountAndQuoteMySQL(t *testing.T) {
	if dsn := os.Getenv("CQA_TEST_MYSQL_DSN"); dsn != "" {
		t.Setenv("MESSENGER_LABELS_TEST_DSN", dsn)
	}
	database := ownerTestDatabase(t)
	if err := database.AutoMigrate(&models.CloudifyOwnerNoticeMessage{}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	channel := models.Channel{ID: "personal", TenantID: "tenant", ExternalID: "9001"}
	if err := RecordOwnerNoticeMessage(ctx, database, channel, "111", strings.Repeat("a", 64), "msg-1", now); err != nil {
		t.Fatal(err)
	}

	assertReply := func(name, peer, quote string, at time.Time, want bool) {
		t.Helper()
		got, err := IsOwnerNoticeReply(ctx, database, channel, peer, quote, at)
		if err != nil || got != want {
			t.Fatalf("%s: got %v, err %v, want %v", name, got, err, want)
		}
	}
	assertReply("exact quote", "111", "msg-1", now.Add(time.Minute), true)
	assertReply("another peer", "112", "msg-1", now.Add(time.Minute), false)
	assertReply("no quote", "111", "", now.Add(time.Minute), false)
	for _, elapsed := range []time.Duration{-time.Minute, time.Minute, 16 * time.Minute} {
		notice, err := RecentOwnerNotice(ctx, database, channel, "111", now.Add(elapsed))
		if want := elapsed == time.Minute; err != nil || (!notice.SentAt.IsZero()) != want {
			t.Fatalf("recent notice at %v = %+v, err=%v, want match=%v", elapsed, notice, err, want)
		}
	}

	otherAccount := channel
	otherAccount.ExternalID = "9002"
	got, err := IsOwnerNoticeReply(ctx, database, otherAccount, "111", "msg-1", now.Add(time.Minute))
	if err != nil || got {
		t.Fatalf("same peer on another account matched: %v, %v", got, err)
	}
	if err := RecordOwnerNoticeMessage(ctx, database, channel, "111", strings.Repeat("b", 64), "bad id with spaces", now); err != nil {
		t.Fatal(err)
	}
	assertReply("invalid message id not matchable", "111", "bad id with spaces", now.Add(time.Minute), false)
}

func TestPreviewOwnerNoticesUsesSavedTemplates(t *testing.T) {
	settings := ParseSettings(map[string]string{
		KeyTplOwnerCreated: "Mẫu riêng {ma_don} · {khach_hang} · {nhom} · {tong_tien}",
		KeyTplOwnerUpdated: "Mẫu sửa {ma_don} · {nhom}",
	})
	preview, err := PreviewOwnerNotices(t.Context(), settings, "Nhóm S079", time.Date(2026, 12, 16, 0, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(preview[KindCreated], "Mẫu riêng DH-MAU-001 · Khách hàng mẫu · Nhóm S079 · 250.000") ||
		!strings.HasPrefix(preview[KindCreated], OwnerNoticePrefix) {
		t.Fatalf("created preview = %q", preview[KindCreated])
	}
	if !strings.Contains(preview[KindUpdated], "Mẫu sửa DH-MAU-001 · Nhóm S079") {
		t.Fatalf("updated preview = %q", preview[KindUpdated])
	}
}
