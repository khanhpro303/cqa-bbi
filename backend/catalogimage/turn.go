// Package catalogimage scopes catalog image searches to attachments in a verified bot turn.
package catalogimage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/engine"
)

const ImageLifetime = 6 * time.Hour

const (
	turnLifetime     = 5 * time.Minute
	maxImages        = 8
	photosPerMessage = 4
)

// Message comes from authenticated attachments or scoped chat history. A
// message without URLs can still refer to its previously matched photos.
type Message struct {
	ID, Sender string
	SentAt     time.Time
	URLs       []string
}

type imageRef struct {
	URL       string
	Key       string
	LegacyKey string
	Photo     int
}

func Configured(cfg *config.Config, tenantID string) bool {
	if cfg == nil || tenantID == "" || tenantID != cfg.CatalogImageTenantID ||
		cfg.AstraDBAPIEndpoint == "" || cfg.AstraDBToken == "" {
		return false
	}
	collection := cfg.AstraDBCatalogImageCollection
	if !strings.HasPrefix(collection, "catalog_images_") || collection == cfg.AstraDBCollection || collection == cfg.AstraDBProductCollection {
		return false
	}
	_, err := engine.NewCatalogImageEncoder(cfg.CatalogImageEncoderURL)
	return err == nil
}

func turnKey(perm *engine.GroupPermissionContext) string {
	return "catalog_image_turn:" + digest([]string{perm.TenantID, perm.ChannelID, perm.AgentType, perm.AgentKey,
		perm.ZaloUserID, perm.ZaloGroupID, perm.PersonalZaloSessionID, perm.TurnID})
}

func digest(parts []string) string {
	body, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(body))
}

func permitted(cfg *config.Config, perm *engine.GroupPermissionContext) bool {
	if perm == nil || perm.ChannelID == "" || perm.TurnID == "" || perm.GroupGuest || db.RedisClient == nil ||
		!perm.ToolAllowed(agents.ToolSearchProductByImage) || !Configured(cfg, perm.TenantID) {
		return false
	}
	allowed, _, _ := perm.IsResourceAllowed("products")
	return allowed
}

// AvailableForTurn controls tool discovery when Langflow has a signed turn.
func AvailableForTurn(ctx context.Context, cfg *config.Config, perm *engine.GroupPermissionContext) bool {
	if !permitted(cfg, perm) {
		return false
	}
	count, err := db.RedisClient.Exists(ctx, turnKey(perm)).Result()
	return err == nil && count == 1 && BotToolAllowed(ctx, perm)
}

// PrepareTurn stores only scoped references. It performs no downloads,
// embeddings or Astra searches. Messages are ordered newest/current first.
func PrepareTurn(ctx context.Context, cfg *config.Config, perm *engine.GroupPermissionContext, conversationKey string, messages []Message) (string, func()) {
	noop := func() {}
	if len(messages) == 0 || conversationKey == "" || !permitted(cfg, perm) || !BotToolAllowed(ctx, perm) {
		return "", noop
	}
	cache := db.RedisClient
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	refs := make(map[string]imageRef, maxImages)
	var lines []string
	seen := make(map[string]bool)
	for _, msg := range messages {
		if msg.ID == "" || msg.SentAt.IsZero() || seen[msg.ID] {
			continue
		}
		seen[msg.ID] = true
		parts := []string{cfg.AstraDBCatalogImageCollection, perm.TenantID, perm.ChannelID}
		// Personal Zalo passes the original account/thread tuple to reuse
		// results saved with the previous catalog matcher.
		parts = append(parts, strings.Split(conversationKey, "\x00")...)
		parts = append(parts, msg.ID)
		messageDigest := digest(parts)
		keys := []string{"zalo_catalog_image:v2:" + messageDigest}
		for i := 1; i <= photosPerMessage; i++ {
			keys = append(keys, fmt.Sprintf("catalog_image_photo:%s:%d", messageDigest, i))
		}
		var cached []any
		if len(msg.URLs) == 0 {
			cached, _ = cache.MGet(ctx, keys...).Result()
		}
		for i := 1; i <= photosPerMessage && len(refs) < maxImages; i++ {
			var url string
			if i <= len(msg.URLs) {
				url = msg.URLs[i-1]
			}
			if url == "" && (len(cached) <= i || (cached[i] == nil && len(legacyMatches(cached[0], i)) == 0)) {
				continue
			}
			ref := fmt.Sprintf("anh_%s_%d", messageDigest[:16], i)
			refs[ref] = imageRef{URL: url, Key: keys[i], LegacyKey: keys[0], Photo: i}
			line := fmt.Sprintf("%s — tin %s, %s của %s, ảnh số %d", ref, msg.ID,
				msg.SentAt.In(time.FixedZone("ICT", 7*60*60)).Format("15:04:05"), msg.Sender, i)
			lines = append(lines, engine.UntrustedText(engine.RedactPersonalZaloSecrets(line)))
		}
		if len(refs) == maxImages {
			break
		}
	}
	if len(refs) == 0 {
		return "", noop
	}
	key := turnKey(perm)
	payload, err := json.Marshal(refs)
	if err != nil || cache.Set(ctx, key, payload, turnLifetime).Err() != nil {
		return "", noop
	}
	cleanup := func() {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 500*time.Millisecond)
		defer cancel()
		_ = cache.Del(cleanCtx, key).Err()
	}
	return "\n\n" + Guide + "\n<anh_co_the_tra_catalog>\n" + strings.Join(lines, "\n") + "\n</anh_co_the_tra_catalog>", cleanup
}

const Guide = "Chỉ gọi search_product_by_image khi cần xác định sản phẩm hoặc dòng hàng từ ảnh để trả lời câu hỏi hiện tại. " +
	"Chọn image_ref trong danh sách bên dưới theo đúng ảnh khách hoặc nhân viên đang nhắc, kể cả ảnh ở lượt trước. " +
	"Với ảnh chỉ cần đọc chữ, xem tình trạng, ghi nhận hoặc lưu, dùng nội dung ảnh đã đọc nếu có và bỏ qua tra catalog. " +
	"Ảnh tương tự chỉ gợi ý sản phẩm. Chỉ số độ giống không xác minh size, tồn kho hoặc lựa chọn của khách. " +
	"Khi khách hỏi còn mẫu nào theo một thuộc tính, dùng mã cha đã xác định để tra các biến thể cả dòng theo thuộc tính và tồn khả dụng. " +
	"Khi liệt kê các lựa chọn còn hàng, giữ nguyên phần tên hoặc mã phiên bản phân biệt từng biến thể mà ERP trả về. " +
	"Có thể ghi thêm cách gọi màu quen thuộc để khách dễ chọn."
