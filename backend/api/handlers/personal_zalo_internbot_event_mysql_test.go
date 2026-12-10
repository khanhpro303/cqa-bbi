package handlers

import (
	"net/http"
	"os"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestInternbotWorkEventReservationMySQL(t *testing.T) {
	redisAddress := os.Getenv("TEST_REDIS_ADDR")
	if redisAddress == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	if os.Getenv("MESSENGER_LABELS_TEST_DSN") == "" {
		t.Setenv("MESSENGER_LABELS_TEST_DSN", os.Getenv("CQA_TEST_MYSQL_DSN"))
	}
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.CustomerCase{}, &models.CustomerCaseEvent{}); err != nil {
		t.Fatal(err)
	}
	previousRedis := db.RedisClient
	cache := redis.NewClient(&redis.Options{Addr: redisAddress})
	db.RedisClient = cache
	t.Cleanup(func() { db.RedisClient = previousRedis; _ = cache.Close() })
	ctx := t.Context()
	req := personalZaloChatbotRequest{TenantID: pkg.NewUUID(), ChannelID: pkg.NewUUID(), ThreadType: "group", ThreadID: "10001"}
	item := models.CustomerCase{ID: pkg.NewUUID(), TenantID: req.TenantID, ChannelID: req.ChannelID,
		SubjectType: req.ThreadType, SubjectID: req.ThreadID, CaseKind: "internal_work", Images: "[]"}
	if err := database.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	a, b := pkg.NewUUID(), pkg.NewUUID()
	for _, id := range []string{a, b} {
		event := models.CustomerCaseEvent{ID: id, TenantID: req.TenantID, CaseID: item.ID, Kind: "followup", Actor: "bot", Images: "[]"}
		if err := database.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	draft := func(owner string, events ...string) personalZaloInternbotClaims {
		return personalZaloInternbotClaims{RegisteredClaims: jwt.RegisteredClaims{ID: owner}, WorkEvents: events}
	}
	if got := authorizeInternbotWorkEvents(ctx, req, draft("first", a)); got != http.StatusOK {
		t.Fatalf("first authorization = %d", got)
	}
	if got := authorizeInternbotWorkEvents(ctx, req, draft("first", a)); got != http.StatusOK {
		t.Fatalf("retry with the original signed draft = %d", got)
	}
	if got := authorizeInternbotWorkEvents(ctx, req, draft("second", a, b)); got != http.StatusTooEarly {
		t.Fatalf("overlapping undelivered bundle = %d", got)
	}
	if ok, err := internbotWorkEventDelivery(ctx, req, []string{a}, true); err != nil || !ok {
		t.Fatalf("confirm original = %v, %v", ok, err)
	}
	if got := authorizeInternbotWorkEvents(ctx, req, draft("second", a, b)); got != http.StatusConflict {
		t.Fatalf("stale bundle = %d", got)
	}
	if got := authorizeInternbotWorkEvents(ctx, req, draft("refreshed", b)); got != http.StatusOK {
		t.Fatalf("still-pending event = %d", got)
	}
}
