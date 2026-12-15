package customercases

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

func TestParseComplaintPhotoPick(t *testing.T) {
	for answer, want := range map[string][]int{
		"ANH: 1,2":            {0, 1},
		"anh: 2":              {1},
		"Lý do...\nANH: 3, 1": {2, 0},
		"ANH: 0":              nil,
		"Ảnh: 1":              {0},
		"ẢNH: 2":              {1},
		"ANH: 9, 2, 2":        {1},
		"không chắc":          nil,
	} {
		if got := ParseComplaintPhotoPick(answer, 3); !reflect.DeepEqual(got, want) {
			t.Errorf("%q -> %v, want %v", answer, got, want)
		}
	}
}

// The EG04 incident replayed on a Zalo OA group: the OA archive is the
// candidate source, everything after it is the code personal Zalo runs too.
func TestOAComplaintTakesAnotherMembersPhotosMySQL(t *testing.T) {
	connectTestMySQL(t)
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR not set")
	}
	previous := db.RedisClient
	client := redis.NewClient(&redis.Options{Addr: addr})
	db.RedisClient = client
	t.Cleanup(func() { db.RedisClient = previous; _ = client.Close() })

	ctx := t.Context()
	tenantID, channelID := setupTenant(t)
	group := "g-" + pkg.NewUUID()[:8]
	convID := pkg.NewUUID()
	now := time.Now()
	if err := db.DB.Create(&models.Conversation{ID: convID, TenantID: tenantID, ChannelID: channelID, ExternalConversationID: group, Metadata: "{}", CreatedAt: now, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	add := func(id, sender, name, contentType, content, attachments string, at time.Time) {
		if err := db.DB.Create(&models.Message{ID: pkg.NewUUID(), TenantID: tenantID, ConversationID: convID, ExternalMessageID: id,
			SenderType: "customer", SenderExternalID: sender, SenderName: name, Content: content, ContentType: contentType, Attachments: attachments,
			SentAt: at, RawData: `{"webhook":{"cqa_signature_verified":true}}`, CreatedAt: now}).Error; err != nil {
			t.Fatal(err)
		}
	}
	const read = "Hai mũ bảo hiểm EGO E8 nhìn từ sau, đuôi gió bị bể"
	add("m-old", "zu-c", "Khách cũ", "image", "", `[{"type":"image","url":"https://f1.zdn.vn/old.jpg"}]`, now.Add(-40*time.Minute))
	add("m-own", "zu-a", "Spidvn", "image", "", `[{"type":"image","url":"https://f1.zdn.vn/own.jpg","description":"phiếu giao hàng"}]`, now.Add(-90*time.Minute))
	add("m-ask", "zu-a", "Spidvn", "text", "Nào giao đơn thêm giúp Spid: 1 SP002920 Phụ Kiện BULLDOG Pom", `[]`, now.Add(-11*time.Minute))
	add("m-e8", "zu-b", "Diệp Mai", "image", "", `[{"type":"image","url":"https://f1.zdn.vn/e8.jpg","description":"`+read+`","image_id":"img-e8"}]`, now.Add(-time.Minute))
	add("m-cap", "zu-a", "Spidvn", "text", "2con E8 SV Plus này bị bể đuôi gió", `[]`, now)

	chat := PhotoChat{TenantID: tenantID, ChannelID: channelID, ThreadType: "group", ThreadID: group}
	candidates := ArchivedPhotoCandidates(ctx, chat, "zu-a", "turn-cap")
	ids := []string{}
	for _, photo := range candidates {
		ids = append(ids, photo.MessageID)
	}
	if !reflect.DeepEqual(ids, []string{"m-own", "m-e8"}) || !candidates[0].Own || candidates[1].Own || candidates[1].Read != read {
		t.Fatalf("candidates = %+v", candidates)
	}
	text := ArchivedChatText(ctx, chat)
	if !strings.Contains(text, "Diệp Mai: [ảnh: "+read+"]") || !strings.Contains(text, "BULLDOG Pom") || !strings.Contains(text, "bể đuôi gió") {
		t.Fatalf("chat text:\n%s", text)
	}

	saved := PickComplaintPhotos
	t.Cleanup(func() { PickComplaintPhotos = saved })
	var pickerInput string
	PickComplaintPhotos = func(_ context.Context, _, complaint, chat string, peers []ComplaintPhoto) []ComplaintPhoto {
		pickerInput = ComplaintPhotoPickInput(complaint, chat, peers)
		return peers[:1]
	}
	report := Report{TenantID: tenantID, ChannelID: channelID, SubjectType: "group", SubjectID: group, ZaloUserID: "zu-a",
		ZaloGroupID: group, Detail: "2con E8 SV Plus này bị bể đuôi gió"}
	photos := ReportPhotos(ctx, report, text, candidates)
	if len(photos) != 2 || photos[1].MessageID != "m-e8" || !strings.Contains(pickerInput, "Diệp Mai: "+read) {
		t.Fatalf("photos = %+v\npicker input:\n%s", photos, pickerInput)
	}
	images := ComplaintPhotoImages(photos)
	if images[1].ImageID != "img-e8" || images[1].SourceMessageID != "m-e8" {
		t.Fatalf("images = %+v", images)
	}

	if PhotoTurnClaimed(ctx, chat, "turn-e8", []string{"m-e8"}) {
		t.Fatal("claimed before the complaint is saved")
	}
	FinishComplaintPhotos(ctx, chat, "turn-cap", "zalo_oa", photos[1:], models.CustomerCase{ID: "case-1", ReceiptCode: func() *string { s := "KH1"; return &s }()})
	if !PhotoTurnClaimed(ctx, chat, "turn-e8", []string{"m-e8"}) {
		t.Fatal("Diệp Mai's uncaptioned photo turn must go quiet")
	}
	if PhotoTurnClaimed(ctx, chat, "turn-cap", []string{"m-e8"}) {
		t.Fatal("the complaint's own turn is not quiet")
	}
	for _, photo := range ArchivedPhotoCandidates(ctx, chat, "zu-a", "turn-later") {
		if photo.MessageID == "m-e8" {
			t.Fatal("a later complaint must not take a claimed photo")
		}
	}
}
