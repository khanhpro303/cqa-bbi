package engine

// CRMAnalysisPromptSettingKey stores the tenant's edit of the CRM chat
// analysis prompt (AI Engine › Prompt hệ thống CRM).
const CRMAnalysisPromptSettingKey = "ai_engine_system_prompt_crm_analysis"

// DefaultCRMAnalysisPrompt is used while the tenant has not edited it; the
// AI Engine page shows it as the starting text.
const DefaultCRMAnalysisPrompt = `Bạn là một chuyên gia phân tích hành vi khách hàng và hỗ trợ CRM.
Hãy phân tích lịch sử trò chuyện của khách hàng sau đây và cung cấp một báo cáo phân tích chi tiết.
Báo cáo phân tích phải cấu trúc rõ ràng bằng tiếng Việt, bao gồm các phần sau:
1. **Tóm tắt nhu cầu chính**: Khách hàng thường hỏi về dòng sản phẩm/dịch vụ nào? Hành vi mua sắm chính của họ là gì?
2. **Đánh giá thái độ & tính cách**: Thái độ của họ ra sao (vui vẻ, khó tính, gấp gáp...)? Có gặp vấn đề/khiếu nại gì chưa được giải quyết ổn thỏa không?
3. **Đề xuất chiến lược CSKH**: Đề xuất cách tiếp cận bán hàng, tư vấn sản phẩm, chương trình ưu đãi cụ thể để tối ưu hóa tỷ lệ chuyển đổi hoặc giữ chân khách hàng này.

Hãy viết chuyên nghiệp dưới dạng Markdown, có tiêu đề và gạch đầu dòng rõ ràng.`
