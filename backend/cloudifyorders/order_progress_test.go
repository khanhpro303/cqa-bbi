package cloudifyorders

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestApprovalProgressUsesDedicatedERPState(t *testing.T) {
	pending, _ := ParseOrder(map[string]any{"id": 1.0, "TRANG_THAI": "1", "TRANG_THAI_DUYET": "Chưa duyệt"})
	approved := pending
	approved.ApprovalStatus = approvalStatus(map[string]any{"TRANG_THAI_DUYET": 2.0})
	prev := map[int64]Previous{1: {Status: pending.Status, Fingerprint: pending.Fingerprint, ApprovalStatus: pending.ApprovalStatus}}

	changes, updates := Diff(prev, []Order{approved}, DiffOptions{})
	if len(changes) != 1 || changes[0].Kind != KindOrderApproved || len(updates) != 1 {
		t.Fatalf("expected an approval event from the supplemental ERP state: %+v, %+v", changes, updates)
	}
	changes, _ = Diff(prev, []Order{approved}, DiffOptions{Seeding: true})
	if len(changes) != 0 {
		t.Fatalf("initial seed produced an approval event: %+v", changes)
	}
	unknown := pending
	unknown.ApprovalStatus = ""
	changes, updates = Diff(prev, []Order{unknown}, DiffOptions{})
	if len(changes) != 0 || len(updates) != 0 {
		t.Fatalf("missing ERP state should preserve the existing baseline: %+v, %+v", changes, updates)
	}
	changes, _ = Diff(map[int64]Previous{1: {Status: approved.Status, Fingerprint: approved.Fingerprint}}, []Order{approved}, DiffOptions{})
	if len(changes) != 0 {
		t.Fatalf("legacy snapshot without approval state must seed silently: %+v", changes)
	}
}

func TestProgressIgnoresOlderObservation(t *testing.T) {
	now := time.Now()
	prev := map[int64]Previous{1: {Status: "1", ApprovalStatus: approvalPending, UpdatedAt: now}}
	approved := Order{ID: 1, Status: "1", ApprovalStatus: approvalApproved, Fingerprint: "older"}
	changes, updates := Diff(prev, []Order{approved}, DiffOptions{observedAt: now.Add(-time.Second)})
	if len(changes) != 0 || len(updates) != 0 {
		t.Fatalf("an older read displaced the current snapshot: %+v, %+v", changes, updates)
	}
}

func TestProgressOrderDateUsesCloudifyPrecision(t *testing.T) {
	seed := time.Date(2026, 12, 8, 12, 0, 0, 0, vietnamTime)
	for date, want := range map[string]bool{
		"2026-12-08": true, "2026-12-07": false,
		"2026-12-08 13:00:00": true, "2026-12-08 11:00:00": false,
	} {
		if got := createdAfter(date, seed); got != want {
			t.Errorf("createdAfter(%q) = %v, want %v", date, got, want)
		}
	}
}

func TestCompletedExportCodes(t *testing.T) {
	slips := []ExportSlip{
		{Code: "PXK-DRAFT", PostingStatus: "chua_ghi_so", Type: "BAN_HANG"},
		{Code: "PXK-2", PostingStatus: "Đã ghi sổ", Type: "BAN_HANG"},
		{Code: "PXK-1", PostingStatus: "da_ghi_so", Type: "BAN_HANG"},
		{Code: "PXK-1", PostingStatus: "da_ghi_so", Type: "BAN_HANG"},
		{Code: "PXK-INTERNAL", PostingStatus: "da_ghi_so", Type: "DIEU_CHUYEN"},
		{Code: "PXK-UNKNOWN", Type: "BAN_HANG"},
	}
	if got := completedExportCodes(slips); !slices.Equal(got, []string{"PXK-1", "PXK-2"}) {
		t.Fatalf("completed export slips: %v", got)
	}
}

func TestApprovalOutboxDeduplicatesPollWebhookAndReapproval(t *testing.T) {
	database := testDatabase(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	row := sampleRow(1, "ĐH1", "1")
	row["TRANG_THAI_DUYET"] = "1"
	if _, err := Ingest(ctx, database, "tenant", []map[string]any{row}, SourcePoll, DiffOptions{Seeding: true}, now); err != nil {
		t.Fatal(err)
	}
	states := []struct{ status, source string }{
		{"2", SourceWebhook}, {"2", SourcePoll}, {"1", SourcePoll}, {"2", SourcePoll},
	}
	for idx, state := range states {
		row["TRANG_THAI_DUYET"] = state.status
		startedAt := now.Add(time.Duration(idx+1) * time.Minute)
		opts := DiffOptions{approvalObservedAt: startedAt.Add(time.Second)}
		if _, err := Ingest(ctx, database, "tenant", []map[string]any{row}, state.source, opts, startedAt); err != nil {
			t.Fatal(err)
		}
	}
	var notices int
	for _, event := range events(t, database, "tenant") {
		if event.Kind == KindOrderApproved {
			notices++
			if event.Source != SourceWebhook || event.InternbotDraftStatus != DeliveryPending {
				t.Fatalf("invalid approval event: %+v", event)
			}
			if event.ApprovalConfirmedAt == nil || !event.ApprovalConfirmedAt.Equal(now.Add(time.Minute+time.Second)) {
				t.Fatalf("deduplicated approval lost its original confirmation time: %v", event.ApprovalConfirmedAt)
			}
		}
	}
	if notices != 1 {
		t.Fatalf("approval notices = %d, want 1", notices)
	}
}
