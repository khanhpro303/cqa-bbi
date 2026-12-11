package handlers

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/catalogimage"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/zaloimage"
)

var downloadCatalogImage = zaloimage.DownloadPersonalPhoto
var downloadOACatalogImage = zaloimage.NewDownloader(customercases.AllowedImageURL)

func catalogImageMCPTool() erpMCPTool {
	return newERPMCPTool(agents.ToolSearchProductByImage,
		"Tìm sản phẩm hoặc dòng hàng trong catalog từ ảnh khách hoặc nhân viên đã gửi. "+
			"Chỉ dùng khi cần nhận diện sản phẩm để trả lời. image_ref là mã ảnh trong danh sách của lượt hiện tại. "+
			"Bỏ qua khi chỉ cần đọc nội dung, xem tình trạng, ghi nhận hoặc lưu ảnh. "+
			"Kết quả là ứng viên tương tự, có mã cha để tra biến thể cả dòng qua search_product_variants khi cần; kết quả không xác minh size hay tồn.",
		"products", []string{"image_ref"}, "image_ref")
}

func isCatalogImageTool(tool erpMCPTool) bool {
	return tool.Name == agents.ToolSearchProductByImage
}

func catalogImageMCPVisible(ctx context.Context, tenantID string, perm *engine.GroupPermissionContext) bool {
	cfg, err := config.Load()
	if err != nil || !catalogimage.Configured(cfg, tenantID) {
		return false
	}
	return perm == nil || (catalogimage.AvailableForTurn(ctx, cfg, perm) && isERPActive(tenantID, perm.AgentType))
}

func handleCatalogImageTool(ctx context.Context, perm *engine.GroupPermissionContext, args map[string]json.RawMessage) gin.H {
	result := func(body any, failed bool) gin.H {
		data, _ := json.Marshal(body)
		return erpMCPResult(data, failed)
	}
	var ref string
	if len(args) != 1 || json.Unmarshal(args["image_ref"], &ref) != nil || !strings.HasPrefix(ref, "anh_") || len(ref) > 32 {
		return result(gin.H{"error": "invalid_image_ref", "message": "Chọn image_ref trong danh sách của lượt hiện tại."}, true)
	}
	if perm == nil || !isERPActive(perm.TenantID, perm.AgentType) {
		return result(gin.H{"state": "forbidden_scope"}, true)
	}
	cfg, err := config.Load()
	if err != nil {
		return result(gin.H{"state": "lookup_unavailable"}, false)
	}
	download := downloadOACatalogImage
	if perm.PersonalZalo {
		download = downloadCatalogImage
	}
	search := catalogimage.Search(ctx, cfg, perm, ref, download)
	if search.State == "no_visible_match" {
		engine.RecordZaloProductLookupMiss(ctx, perm)
	}
	// The OA worker requires a receipt for the same attempt before handing over.
	if search.State == "no_visible_match" && perm.UnansweredLookupID != "" && perm.AgentType == agents.TierPublic && !perm.PersonalZalo && !perm.DryRun && !perm.Simulate {
		engine.RecordUnansweredLookup(ctx, perm)
		return result(gin.H{"state": search.State, "handover_required": true}, false)
	}
	return result(search, search.State == "forbidden_scope")
}
