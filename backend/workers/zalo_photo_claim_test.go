package workers

import (
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// A Zalo OA group behaves like personal Zalo: once another member's caption
// recorded a complaint with the photos, the uncaptioned photo turn is quiet.
func TestZaloOAPhotoTurnClaimed(t *testing.T) {
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	previous := db.RedisClient
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })

	channel := models.Channel{ID: "c-" + time.Now().Format("150405.000000"), TenantID: "t"}
	chat := zaloOAPhotoChat(channel, "g-1", "zu-b")
	if chat.ThreadType != "group" || chat.ThreadID != "g-1" {
		t.Fatalf("chat = %+v", chat)
	}
	var payload ZaloWebhookPayload
	payload.Message.MsgID = "m-e8"
	media := []models.WorkAttachmentSource{{MessageID: "m-e8", Type: "image", URL: "https://f1.zdn.vn/e8.jpg"}}
	if zaloOAPhotoTurnClaimed(t.Context(), chat, payload, media, "turn-e8") {
		t.Fatal("quiet before any complaint")
	}
	customercases.FinishComplaintPhotos(t.Context(), chat, "turn-cap", "zalo_oa",
		[]customercases.ComplaintPhoto{{MessageID: "m-e8", URL: "https://f1.zdn.vn/e8.jpg", At: time.Now()}},
		models.CustomerCase{ID: "case-1"})
	if !zaloOAPhotoTurnClaimed(t.Context(), chat, payload, media, "turn-e8") {
		t.Fatal("the photo turn must stay quiet once its photos went to the complaint")
	}
	payload.Message.Text = "mũ này lỗi nè"
	if zaloOAPhotoTurnClaimed(t.Context(), chat, payload, media, "turn-e8") {
		t.Fatal("a photo with its own words is still its own turn")
	}
	payload.Message.Text = ""
	if zaloOAPhotoTurnClaimed(t.Context(), zaloOAPhotoChat(channel, "", "zu-b"), payload, media, "turn-e8") {
		t.Fatal("1:1 turns are not quieted")
	}
}
