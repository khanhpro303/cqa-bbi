package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/orderactions"
)

const handoverNoteMessage = "Đơn vừa tạo cho TEST001 có FF900. Nhờ kho đóng riêng quà OF606."

func installZaloHandoverNoteRedis(t *testing.T) *catalogReplayRedis {
	t.Helper()
	cache := &catalogReplayRedis{values: make(map[string]string)}
	client := redis.NewClient(&redis.Options{Addr: "fixture"})
	client.AddHook(cache)
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() {
		db.RedisClient = previous
		_ = client.Close()
	})
	return cache
}

func signZaloHandoverNotePermission(t *testing.T, preview bool) string {
	t.Helper()
	p := engine.GroupPermissionContext{
		TenantID: stockFixtureTenant, AgentType: "public", ChannelID: "channel", ZaloUserID: "requester",
		CustomerCode: "TEST001", AgentKey: "sales", AgentTools: []string{"lookup_order", zaloOrderUpdateTool},
		Groups: []engine.GroupPermission{{GroupID: "grp-1", Resources: []engine.ResourcePermission{
			{Resource: "orders", IsEnabled: true, ScopeType: "own"},
			{Resource: resourceOrderUpdate, IsEnabled: true, ScopeType: "own"},
		}}},
	}
	if preview {
		installPersonalGroupGrantFixture(t, "channel", "grp-1", []string{"TEST001"})
		p.Simulate = true
		p.PersonalZalo = true
		p.ZaloGroupID = "customer-group"
		p.PersonalZaloOrderScope = "internbot-scope"
		p.TurnID = internbotERPReadPrefix + "handover-note"
	}
	token, err := engine.SignPermissionToken(p, stockFixtureSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func zaloHandoverNoteClassifier(_ context.Context, _, _ string, _ []string) (zaloHandoverOrderTarget, bool) {
	return zaloHandoverOrderTarget{
		ExistingOrder: true, Today: true, Evidence: "vừa tạo", CustomerCode: "TEST001",
		CustomerEvidence: "TEST001", Product: "FF900", NoteExcerpts: []string{"Nhờ kho đóng riêng quà OF606."},
	}, true
}

func installZaloHandoverOrderRows(t *testing.T, rows []map[string]any) *int {
	t.Helper()
	previous := http.DefaultTransport
	reads := 0
	http.DefaultTransport = warehouseFixtureTransport(func(req *http.Request) (*http.Response, error) {
		var body []byte
		switch req.URL.Path {
		case "/web/session/authenticate":
			body = []byte(`{"result":{"uid":1,"session_id":"fixture"}}`)
		case "/rest_api/private/saorders/search":
			reads++
			var query map[string]any
			if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
				return nil, err
			}
			selected := rows
			if code, _ := query["SO_DON_HANG"].(string); code != "" {
				selected = nil
				for _, row := range rows {
					if strings.EqualFold(getMapString(row, "SO_DON_HANG"), code) {
						selected = append(selected, row)
					}
				}
			}
			var err error
			body, err = json.Marshal(map[string]any{"data": selected})
			if err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unexpected upstream path %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	return &reads
}

func handoverOrderRow(id int, code, customer, created string, quantity float64) map[string]any {
	return map[string]any{
		"id": id, "SO_DON_HANG": code, "MA_HOA_DON": code,
		"MA_KHACH_HANG": []any{id, customer + " - Customer"}, "TEN_KHACH_HANG": "Customer",
		"THOI_GIAN_TAO": created,
		"DON_DAT_HANG_CHI_TIET": []any{map[string]any{
			"MA_HANG": []any{id, "FF900"}, "TEN_HANG": "Mũ FF900", "DVT": []any{1, "Cái"},
			"SO_LUONG": quantity, "DON_GIA": 1000,
		}},
	}
}

func TestZaloHandoverAmbiguousLiveMenuIsScopedAndComparable(t *testing.T) {
	setupWarehouseFixture(t)
	installZaloHandoverNoteRedis(t)
	reads := installZaloHandoverOrderRows(t, []map[string]any{
		handoverOrderRow(101, "DH-101", "TEST001", "2026-12-07 09:10:00", 2),
		handoverOrderRow(102, "DH-102", "TEST001", "2026-12-07 10:20:00", 3),
		handoverOrderRow(999, "DH-999", "TEST999", "2026-12-07 11:30:00", 9),
	})

	outcome := handleZaloHandoverOrderAction(t.Context(), stockFixtureTenant, "fixture-public-token",
		signZaloHandoverNotePermission(t, false), handoverNoteMessage, time.Now(), zaloHandoverNoteClassifier)
	if !outcome.Handled || outcome.OrderDraft || !strings.Contains(outcome.Reply, "DH-101") ||
		!strings.Contains(outcome.Reply, "DH-102") || !strings.Contains(outcome.Reply, "09:10 07/12/2026") ||
		!strings.Contains(outcome.Reply, "2 sản phẩm") || !strings.Contains(outcome.Reply, "3 × FF900") ||
		!strings.Contains(outcome.Reply, "Sau khi chọn, em sẽ gửi nội dung ghi chú để anh/chị xác nhận") {
		t.Fatalf("unexpected ambiguous menu: %+v", outcome)
	}
	if strings.Contains(outcome.Reply, "DH-999") || strings.Contains(outcome.Reply, "9 sản phẩm") ||
		strings.Contains(strings.ToLower(outcome.Reply), "đã cập nhật") {
		t.Fatalf("out-of-scope order leaked into menu: %q", outcome.Reply)
	}
	if *reads != 1 {
		t.Fatalf("ERP reads = %d, want one scoped lookup", *reads)
	}
}

func TestZaloHandoverAmbiguousInternbotReturnsInternalComparisonOnly(t *testing.T) {
	setupWarehouseFixture(t)
	installZaloHandoverNoteRedis(t)
	installZaloHandoverOrderRows(t, []map[string]any{
		handoverOrderRow(201, "DH-201", "TEST001", "2026-12-07 09:15:00", 1),
		handoverOrderRow(202, "DH-202", "TEST001", "2026-12-07 10:25:00", 4),
	})

	outcome := handleZaloHandoverOrderAction(t.Context(), stockFixtureTenant, "fixture-public-token",
		signZaloHandoverNotePermission(t, true), handoverNoteMessage, time.Now(), zaloHandoverNoteClassifier)
	if outcome.Handled || outcome.OrderDraft || outcome.Reply != "" {
		t.Fatalf("Internbot must not send a customer chooser: %+v", outcome)
	}
	if !strings.Contains(outcome.StaffEvidence, "DH-201") || !strings.Contains(outcome.StaffEvidence, "DH-202") ||
		!strings.Contains(outcome.StaffEvidence, "09:15 07/12/2026") || !strings.Contains(outcome.StaffEvidence, "4 × FF900") {
		t.Fatalf("internal comparison is incomplete: %q", outcome.StaffEvidence)
	}
}

func TestZaloHandoverUniqueInternbotStagesPreviewWithoutConfirmableDraft(t *testing.T) {
	setupWarehouseFixture(t)
	cache := installZaloHandoverNoteRedis(t)
	reads := installZaloHandoverOrderRows(t, []map[string]any{
		handoverOrderRow(301, "DH-301", "TEST001", "2026-12-07 11:35:00", 2),
	})

	outcome := handleZaloHandoverOrderAction(t.Context(), stockFixtureTenant, "fixture-public-token",
		signZaloHandoverNotePermission(t, true), handoverNoteMessage, time.Now(), zaloHandoverNoteClassifier)
	if !outcome.Handled || !outcome.OrderDraft || !strings.Contains(outcome.Reply, "DH-301") ||
		!strings.Contains(outcome.Reply, "11:35 07/12/2026") || !strings.Contains(outcome.Reply, "Nhờ kho đóng riêng quà OF606.") ||
		!strings.Contains(outcome.Reply, "Cloudify chưa thay đổi") {
		t.Fatalf("unexpected Internbot preview: %+v", outcome)
	}
	if strings.Contains(outcome.Reply, "XÁC NHẬN") || strings.Contains(outcome.Reply, "BỎ NHÁP") {
		t.Fatalf("Internbot preview became confirmable: %q", outcome.Reply)
	}
	if *reads != 2 {
		t.Fatalf("ERP reads = %d, want lookup plus bound draft re-read", *reads)
	}
	for key := range cache.values {
		if !strings.HasPrefix(key, "internbot-order-preview:") {
			t.Fatalf("Internbot staged non-preview state %q", key)
		}
	}
	if len(cache.values) != 1 {
		t.Fatalf("expected only one supervisor preview, got %v", cache.values)
	}
}

func TestZaloOrderChoiceKeyBindsTenantGroupAndSender(t *testing.T) {
	base := engine.GroupPermissionContext{TenantID: "tenant-a", ChannelID: "oa-channel", ZaloGroupID: "group-a", ZaloUserID: "sender-a"}
	cases := []engine.GroupPermissionContext{
		func() engine.GroupPermissionContext { p := base; p.ZaloUserID = "sender-b"; return p }(),
		func() engine.GroupPermissionContext { p := base; p.TenantID = "tenant-b"; return p }(),
		func() engine.GroupPermissionContext { p := base; p.ZaloGroupID = "group-b"; return p }(),
	}
	want := zaloOrderChoiceKey(&base)
	for _, other := range cases {
		if got := zaloOrderChoiceKey(&other); got == want {
			t.Fatalf("choice key collision: base=%+v other=%+v key=%q", base, other, got)
		}
	}
}

func TestZaloOrderChoiceRejectsWrongBatchAndPreexistingReply(t *testing.T) {
	created := time.Now().Truncate(time.Second)
	raw, err := json.Marshal(zaloOrderChoiceState{ID: "BATCH001", Created: created, Note: "Đóng riêng quà."})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, batch string
		sentAt      time.Time
	}{
		{name: "wrong batch", batch: "BATCH999", sentAt: created.Add(time.Second)},
		{name: "reply predates choice", batch: "BATCH001", sentAt: created.Add(-time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var state zaloOrderChoiceState
			if validZaloOrderChoice(raw, tc.batch, tc.sentAt, &state) {
				t.Fatalf("accepted invalid choice: batch=%q sent=%v state=%+v", tc.batch, tc.sentAt, state)
			}
		})
	}
	stale, err := json.Marshal(zaloOrderChoiceState{
		ID: "BATCH001", Created: time.Now().Add(-zaloOrderChoiceLifetime - time.Second), Note: "Đóng riêng quà.",
	})
	if err != nil {
		t.Fatal(err)
	}
	var state zaloOrderChoiceState
	if validZaloOrderChoice(stale, "BATCH001", time.Now(), &state) {
		t.Fatalf("accepted expired choice: %+v", state)
	}
}

func TestGroundedZaloHandoverOrderNoteRejectsInventedPassage(t *testing.T) {
	const message = "Đơn vừa tạo có FF900. Nhờ kho đóng riêng quà OF606 gửi về Ninh Bình."
	if got := groundedZaloHandoverOrderNote(message, []string{"Nhờ kho đóng riêng quà OF606", "gửi về Ninh Bình."}); got != "Nhờ kho đóng riêng quà OF606\ngửi về Ninh Bình." {
		t.Fatalf("grounded note = %q", got)
	}
	if got := groundedZaloHandoverOrderNote(message, []string{"Nhờ kho đóng riêng quà OF606", "gọi trước khi giao"}); got != "" {
		t.Fatalf("accepted AI-invented note passage %q", got)
	}
}

func TestZaloHandoverNoteDraftUsesSameERPRowAndKeepsPriorNotePrivate(t *testing.T) {
	row := handoverOrderRow(101, "DH101", "TEST001", "2026-12-07 09:10:00", 2)
	const existingNote = "Riêng kho: thông tin nội bộ"
	row["DON_DAT_HANG_CHI_TIET"].([]any)[0].(map[string]any)["GHI_CHU"] = existingNote
	p := &engine.GroupPermissionContext{TenantID: "fixture", AgentType: "public", CustomerCode: "TEST001"}
	deps := orderDraftDeps{findOrder: func(context.Context, string) (map[string]any, error) {
		return row, nil
	}}
	args := orderDraftArgs{OrderCode: "DH101", Note: "Đóng riêng quà OF606."}
	target := zaloOrderChoiceOrder{Code: "DH101", Customer: "TEST001", RowID: 101}
	run := func(target zaloOrderChoiceOrder, args orderDraftArgs) (map[string]any, models.OrderAction, error) {
		ctx := context.WithValue(t.Context(), zaloOrderDraftTargetKey{}, target)
		ctx = context.WithValue(ctx, zaloOrderDraftComparisonKey{}, true)
		var action models.OrderAction
		payload, err := buildUpdateDraft(ctx, p, "own", args, &action, deps)
		return payload, action, err
	}
	payload, action, err := run(target, args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(action.Summary, args.Note) || strings.Contains(action.Summary, existingNote) ||
		!strings.Contains(action.Summary, orderactions.ConfirmationInstruction) {
		t.Fatalf("unexpected customer draft: %s", action.Summary)
	}
	if got := payload["DON_DAT_HANG_CHI_TIET"].([]orderLine)[0].Note; !strings.Contains(got, existingNote) || !strings.Contains(got, args.Note) {
		t.Fatalf("draft failed to keep prior note: %q", got)
	}
	if proof := payload[orderactions.ZaloOrderNoteRevisionField]; proof != orderactions.ZaloOrderNoteRevision(row) {
		t.Fatalf("draft proof does not bind to its ERP row: %v", proof)
	}
	if _, _, err := run(zaloOrderChoiceOrder{Code: target.Code, Customer: target.Customer, RowID: 102}, args); err == nil {
		t.Fatal("accepted a different ERP row sharing the selected code")
	}
	args.Note = strings.Repeat("x", orderNoteMaxRunes)
	if _, _, err := run(target, args); err == nil {
		t.Fatal("accepted an automatic note that would truncate a prior note")
	}
}
