package engine

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/vietbui/chat-quality-agent/ai"
)

const (
	AITaskQC                    = "qc_analysis"
	AITaskClassification        = "classification"
	AITaskProductGrouping       = "product_grouping"
	AITaskCRMAnalysis           = "crm_analysis"
	AITaskOrderApproval         = "cloudify_order_approval"
	AITaskCustomerLocation      = "erp_customer_location"
	AITaskKnowledgeSummary      = "knowledge_document_summary"
	AITaskKnowledgeImageCaption = "knowledge_image_caption"
	AITaskAppChat               = "app_chat"
	// AITaskNaming is the one model that names things in the app: internal
	// work, complaints, in-app chats and agent runs, each with its own prompt.
	AITaskNaming             = "item_naming"
	AITaskModelSettingPrefix = "ai_task_model_"
	// AITaskAgentReply holds only backup models: each agent has its own model.
	AITaskAgentReply = "agent_reply"
)

type AITaskModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type AITaskModelSetting struct {
	Key string `json:"key"`
	AITaskModel
	Fallbacks []AITaskModel `json:"fallbacks"`
}

type AITaskModelOption struct {
	AITaskModelSetting
	Label      string `json:"label"`
	Group      string `json:"group"`
	Capability string `json:"capability"`
}

func AITaskModelOptions() []AITaskModelOption {
	return []AITaskModelOption{
		{AITaskModelSetting{Key: AITaskAgentReply}, "Agent trả lời: model dự phòng", "Chatbot", "agent"},
		{AITaskModelSetting{Key: AITaskQC}, "Chấm điểm chất lượng CSKH", "Phân tích", "text"},
		{AITaskModelSetting{Key: AITaskClassification}, "Phân loại hội thoại và Messenger Insights", "Phân tích", "text"},
		{AITaskModelSetting{Key: AITaskProductGrouping}, "Gom nhóm tên sản phẩm", "Phân tích", "text"},
		{AITaskModelSetting{Key: AITaskCRMAnalysis}, "Phân tích lịch sử chat CRM", "Phân tích", "text"},
		{AITaskModelSetting{Key: PromptIntentClassifier}, "Phân loại tin nhắn 1:1", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptGroupClassifier}, "Phân loại tin nhắn nhóm", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptZaloHandoverContext}, "Zalo soạn nội dung chuyển nhân viên", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptPZInternbotCollection}, "Zalo quyết định chờ gom tin", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptPZInternbotHandoverDraft}, "Internbot soạn lời chuyển nhân viên", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptPZInternbotWork}, "Internbot nối tiếp đầu việc", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptInternalWork}, "Zalo phân loại và phân công việc nội bộ", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptInternalWorkStream}, "Xếp việc nội bộ vào luồng", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptWorkSuggestions}, "Đề xuất hôm nay: đọc nhóm nội bộ", "Phân tích", "text"},
		{AITaskModelSetting{Key: PromptWorkSuggestionMatch}, "Đề xuất hôm nay: đối chiếu việc đang mở", "Phân tích", "text"},
		{AITaskModelSetting{Key: PromptAgentRouter}, "Bộ điều phối chọn agent", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptAgentGuideToolMapper}, "Agents: AI gắn công cụ cho hướng dẫn", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptAgentRunReview}, "Agents: AI soát phiên agent", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptAgentMemoryGuard}, "Trí nhớ dài hạn: AI kiểm tra tác vụ tự động", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptCasualReply}, "Trả lời xã giao", "Chatbot", "text"},
		{AITaskModelSetting{Key: AITaskAppChat}, "Chat trong app: trợ lý CQA", "Chatbot", "text"},
		{AITaskModelSetting{Key: AITaskNaming}, "Đặt tên: việc nội bộ, khiếu nại, cuộc chat, phiên agent", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptImageReader}, "Đọc ảnh khách gửi", "Chatbot", "vision"},
		{AITaskModelSetting{Key: PromptAssistantFileReader}, "Trợ lý riêng: đọc ảnh và bản scan", "Chatbot", "vision"},
		{AITaskModelSetting{Key: PromptComplaintMatch}, "Phân loại và gom khiếu nại", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptComplaintPhotos}, "Chọn ảnh bằng chứng khiếu nại trong nhóm", "Chatbot", "text"},
		{AITaskModelSetting{Key: PromptChatMemorySummary}, "Tóm tắt bộ nhớ khách hàng", "Chatbot", "text"},
		{AITaskModelSetting{Key: AITaskOrderApproval}, "Nhận diện duyệt đơn Cloudify", "ERP", "text"},
		{AITaskModelSetting{Key: PromptSePayReplyReader}, "SePay: đọc tin xác nhận khách", "ERP", "text"},
		{AITaskModelSetting{Key: AITaskCustomerLocation}, "Phân loại miền, tỉnh và tọa độ khách hàng", "ERP", "text"},
		{AITaskModelSetting{Key: PromptInventoryKeyword}, "Trích từ khóa tồn kho", "ERP", "text"},
		{AITaskModelSetting{Key: PromptProductCodeMatch}, "Đối chiếu mã sản phẩm", "ERP", "text"},
		{AITaskModelSetting{Key: PromptAttributeMatch}, "Đối chiếu thuộc tính sản phẩm", "ERP", "text"},
		{AITaskModelSetting{Key: AITaskKnowledgeSummary}, "Tóm tắt tài liệu kho tri thức", "Kho tri thức", "text"},
		{AITaskModelSetting{Key: AITaskKnowledgeImageCaption}, "Mô tả ảnh tài liệu kho tri thức", "Kho tri thức", "vision"},
		{AITaskModelSetting{Key: PromptOpsReportDigest}, "Báo cáo ngày: tóm tắt hội thoại Zalo", "Báo cáo", "text"},
		{AITaskModelSetting{Key: PromptOpsReportZaloOverview}, "Báo cáo ngày: tổng quan Zalo", "Báo cáo", "text"},
		{AITaskModelSetting{Key: PromptOpsReportMessengerNote}, "Báo cáo ngày: nhận xét Messenger", "Báo cáo", "text"},
		{AITaskModelSetting{Key: PromptCRMGroupCustomerMatch}, "Gợi ý mã KH cho nhóm Zalo", "CRM", "text"},
		{AITaskModelSetting{Key: PromptCRMCampaignOffer}, "Chào hàng sản phẩm mới: AI soạn tin", "CRM", "text"},
		{AITaskModelSetting{Key: PromptReconSendZaloAI}, "Đối soát định kỳ: AI soạn lời nhắn Zalo", "Đối soát", "text"},
		{AITaskModelSetting{Key: PromptReconSendEmailAI}, "Đối soát định kỳ: AI soạn email", "Đối soát", "text"},
		{AITaskModelSetting{Key: PromptSalesMissionFollowup}, "Bán hàng: nhắn tiếp khách sau chỉ thị", "Bán hàng", "text"},
		{AITaskModelSetting{Key: PromptSalesMissionOpening}, "Bán hàng: bot nhắn chào hàng trước", "Bán hàng", "text"},
		{AITaskModelSetting{Key: PromptSalesCustomerSummary}, "Bán hàng: tóm tắt hồ sơ khách", "Bán hàng", "text"},
		{AITaskModelSetting{Key: PromptSalesOpeningChoice}, "Bán hàng: đọc trả lời về chỗ mở lời", "Bán hàng", "text"},
	}
}

var aiTaskModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:@-]{0,99}$`)

// NormalizeAITaskModel validates a model override. An empty pair inherits the default.
func NormalizeAITaskModel(value AITaskModel) (AITaskModel, error) {
	value.Provider = strings.ToLower(strings.TrimSpace(value.Provider))
	value.Model = strings.TrimSpace(value.Model)
	if value == (AITaskModel{}) {
		return value, nil
	}
	if !ai.ValidProvider(value.Provider) {
		return value, fmt.Errorf("nhà cung cấp model không hợp lệ")
	}
	modelID := value.Model
	if value.Provider == "9router" {
		modelID = strings.TrimSuffix(modelID, "[1m]")
	}
	if !aiTaskModelID.MatchString(modelID) {
		return value, fmt.Errorf("mã model không hợp lệ")
	}
	return value, nil
}

func ParseAITaskModel(value string) (AITaskModel, error) {
	if strings.TrimSpace(value) == "" {
		return AITaskModel{}, nil
	}
	var setting AITaskModel
	if err := json.Unmarshal([]byte(value), &setting); err != nil {
		return AITaskModel{}, err
	}
	return NormalizeAITaskModel(setting)
}

// NormalizeAITaskModelSetting validates the ordered provider chain for one
// task. The top-level model may be empty to inherit the tenant default, while
// every fallback must explicitly select a provider and model.
func NormalizeAITaskModelSetting(value AITaskModelSetting) (AITaskModelSetting, error) {
	primary, err := NormalizeAITaskModel(value.AITaskModel)
	if err != nil {
		return value, err
	}
	value.AITaskModel = primary
	providers := make(map[string]bool, len(value.Fallbacks)+1)
	if primary.Provider != "" {
		providers[primary.Provider] = true
	}
	for i, fallback := range value.Fallbacks {
		normalized, err := NormalizeAITaskModel(fallback)
		if err != nil {
			return value, fmt.Errorf("provider dự phòng %d: %w", i+1, err)
		}
		if normalized.Provider == "" {
			return value, fmt.Errorf("provider dự phòng %d phải chọn nhà cung cấp và model", i+1)
		}
		if providers[normalized.Provider] {
			return value, fmt.Errorf("nhà cung cấp %s bị lặp trong thứ tự ưu tiên", normalized.Provider)
		}
		providers[normalized.Provider] = true
		value.Fallbacks[i] = normalized
	}
	if value.Fallbacks == nil {
		value.Fallbacks = []AITaskModel{}
	}
	return value, nil
}

// ParseAITaskModelSetting accepts both legacy {provider, model} values and the
// current value with an ordered fallbacks array.
func ParseAITaskModelSetting(value string) (AITaskModelSetting, error) {
	if strings.TrimSpace(value) == "" {
		return AITaskModelSetting{Fallbacks: []AITaskModel{}}, nil
	}
	var setting AITaskModelSetting
	if err := json.Unmarshal([]byte(value), &setting); err != nil {
		return AITaskModelSetting{}, err
	}
	return NormalizeAITaskModelSetting(setting)
}
