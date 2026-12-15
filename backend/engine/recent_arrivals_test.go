package engine

import (
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/db"
	"slices"
	"testing"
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
