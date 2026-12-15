package engine

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
)

func TestRecentArrivalPhotosStayInSignedAttempt(t *testing.T) {
	old := db.RedisClient
	db.RedisClient = unansweredHandoverTestRedis(t)
	t.Cleanup(func() { db.RedisClient = old })
	for _, personal := range []bool{false, true} {
		p := GroupPermissionContext{TenantID: "tenant", ChannelID: "channel", ZaloUserID: "customer", TurnID: uuid.NewString(), PersonalZalo: personal, AgentType: "public", Groups: []GroupPermission{{Resources: []ResourcePermission{{Resource: "inventory", IsEnabled: true}}}}}
		if !personal {
			p.ArrivalAttemptID = uuid.NewString()
		}
		ctx := t.Context()
		RecordRecentArrivalSKUs(ctx, &p, []string{"old"})
		RecordRecentArrivalSKUs(ctx, &p, []string{"A", "B"})
		for _, change := range []func(*GroupPermissionContext){func(q *GroupPermissionContext) { q.GroupGuest = true }, func(q *GroupPermissionContext) { q.ChannelID = "new" }, func(q *GroupPermissionContext) { q.TurnID = "new" }, func(q *GroupPermissionContext) { q.ArrivalAttemptID = "other" }, func(q *GroupPermissionContext) { q.Groups = nil }} {
			q := p
			change(&q)
			if len(TakeRecentArrivalSKUs(ctx, &q)) > 0 {
				t.Fatal("cross-attempt results")
			}
		}
		if !slices.Equal(TakeRecentArrivalSKUs(ctx, &p), []string{"A", "B"}) || len(TakeRecentArrivalSKUs(ctx, &p)) != 0 {
			t.Fatal("expected one use of latest result")
		}
	}
}

func TestRecentArrivalLookupNewestAttemptWins(t *testing.T) {
	old := db.RedisClient
	db.RedisClient = unansweredHandoverTestRedis(t)
	t.Cleanup(func() { db.RedisClient = old })
	p := GroupPermissionContext{
		TenantID: "tenant", ChannelID: "channel", ZaloUserID: "customer",
		TurnID: uuid.NewString(), ArrivalAttemptID: uuid.NewString(), AgentType: "public",
		Groups: []GroupPermission{{Resources: []ResourcePermission{{Resource: "inventory", IsEnabled: true}}}},
	}
	ctx := t.Context()
	older := BeginRecentArrivalLookup(ctx, &p)
	if older == "" || !AuthorizeRecentArrivalLookup(ctx, &p, older) {
		t.Fatal("could not authorize older lookup")
	}
	newer := BeginRecentArrivalLookup(ctx, &p)
	if newer == "" || newer == older || HasRecentArrivalLookup(ctx, &p) {
		t.Fatal("a new unvalidated lookup must clear earlier evidence")
	}
	if CompleteRecentArrivalLookup(ctx, &p, older, []string{"STALE"}) {
		t.Fatal("an older request restored stale candidates")
	}
	if !AuthorizeRecentArrivalLookup(ctx, &p, newer) || !HasRecentArrivalLookup(ctx, &p) {
		t.Fatal("valid newest lookup did not record evidence")
	}
	if !CompleteRecentArrivalLookup(ctx, &p, newer, []string{"CURRENT"}) || !RecentArrivalMatched(ctx, &p) {
		t.Fatal("newest lookup did not complete")
	}
	if got := TakeRecentArrivalSKUs(ctx, &p); !slices.Equal(got, []string{"CURRENT"}) {
		t.Fatalf("candidates=%v", got)
	}
	if !HasRecentArrivalLookup(ctx, &p) || RecentArrivalMatched(ctx, &p) {
		t.Fatal("consuming photos removed handover evidence or left reusable candidates")
	}
}
