import { defineConfig } from 'vitepress'

export default defineConfig({
  title: 'BBI CRM Agent',
  description: 'Hướng dẫn CQA cho chăm sóc khách hàng, kinh doanh, giao hàng, trợ lý AI và quản trị công ty.',
  lang: 'vi-VN',
  base: '/cqa-bbi/',

  head: [
    ['meta', { name: 'theme-color', content: '#151218' }],
    ['link', { rel: 'icon', type: 'image/png', sizes: '32x32', href: '/cqa-bbi/brand/favicon-32.png' }],
    ['link', { rel: 'apple-touch-icon', sizes: '180x180', href: '/cqa-bbi/brand/apple-touch-icon.png' }],
  ],

  themeConfig: {
    logo: '/brand/icon-192.png',
    nav: [
      { text: 'Theo công việc', link: '/guide/introduction' },
      { text: 'Thiết lập', link: '/guide/initial-setup' },
      { text: 'Tra cứu API', link: '/reference/api' },
      { text: 'Trợ giúp', link: '/faq' },
    ],

    sidebar: [
      {
        text: 'Bắt đầu',
        items: [
          { text: 'Tìm theo công việc', link: '/guide/introduction' },
          { text: 'Lần đầu đăng nhập', link: '/usage/new-user-guide' },
          { text: 'Trang chủ', link: '/usage/dashboard' },
          { text: 'Thiết lập ban đầu', link: '/guide/initial-setup' },
        ],
      },
      {
        text: 'Hội thoại và CSKH',
        collapsed: false,
        items: [
          { text: 'Tin nhắn', link: '/usage/messages' },
          { text: 'Chất lượng CSKH Messenger', link: '/usage/service-quality' },
          { text: 'Nhãn Meta Inbox', link: '/usage/meta-inbox-labels' },
          { text: 'Tag Pancake', link: '/usage/pancake' },
          { text: 'Quản trị', link: '/usage/customer-insights' },
          { text: 'Khiếu nại', link: '/admin/complaint-cases' },
          { text: 'Việc nội bộ', link: '/usage/internal-work' },
          { text: 'Tin báo nhân viên', link: '/admin/staff-alerts' },
        ],
      },
      {
        text: 'CRM và bán hàng',
        collapsed: false,
        items: [
          { text: 'CRM Khách hàng', link: '/usage/crm' },
          { text: 'Chiến dịch CRM', link: '/usage/campaigns' },
          { text: 'Nhiệm vụ bán hàng', link: '/usage/sales-missions' },
          { text: 'Gợi ý sản phẩm', link: '/admin/recommendations' },
          { text: 'Khuyến mãi B2B', link: '/admin/b2b-promotions' },
          { text: 'Loại trừ mã khách khỏi cache', link: '/admin/customer-cache-exclusion' },
        ],
      },
      {
        text: 'Đơn hàng và giao nhận',
        collapsed: true,
        items: [
          { text: 'Theo dõi đơn hàng', link: '/usage/orders' },
          { text: 'Báo đơn Cloudify qua Zalo', link: '/admin/cloudify-order-notify' },
          { text: 'Giao hàng Dropship', link: '/usage/dropship' },
          { text: 'Vận chuyển qua Goship', link: '/admin/goship-shipping' },
          { text: 'Gửi đối soát cho khách', link: '/usage/reconciliation' },
          { text: 'Báo tiền chuyển khoản SePay', link: '/admin/sepay-transfer-notify' },
        ],
      },
      {
        text: 'Tác vụ và báo cáo',
        collapsed: true,
        items: [
          { text: 'Tác vụ AI', link: '/usage/jobs' },
          { text: 'Kết quả và lịch sử chạy', link: '/usage/results' },
          { text: 'Báo cáo vận hành và thu chi', link: '/usage/ops-reports' },
          { text: 'Thông báo và lịch sử gửi', link: '/usage/notifications' },
          { text: 'Nhật ký hệ thống', link: '/usage/activity-logs' },
          { text: 'Nhật ký chi phí', link: '/usage/cost-logs' },
        ],
      },
      {
        text: 'Trợ lý cho nhân viên',
        collapsed: true,
        items: [
          { text: 'Hỏi CQA trong app', link: '/admin/app-chat' },
          { text: 'Đề xuất hôm nay', link: '/usage/work-suggestions' },
          { text: 'Trợ lý của tôi', link: '/admin/my-assistants' },
          { text: 'Trí nhớ AI', link: '/admin/agent-memory-permissions' },
          { text: 'Hỏi bot về số liệu trong app', link: '/admin/app-read' },
          { text: 'Bot nhân viên', link: '/admin/private-bot-overview' },
          { text: 'Chatbot Đồng nghiệp', link: '/admin/dong-nghiep' },
          { text: 'Kết nối MCP với AI bên ngoài', link: '/admin/mcp' },
        ],
      },
      {
        text: 'Cấu hình chatbot và AI',
        collapsed: true,
        items: [
          { text: 'Cấu hình AI và model', link: '/usage/ai-settings' },
          { text: 'AI Engines', link: '/usage/ai-engines' },
          { text: 'Agents AI và bộ điều phối', link: '/admin/agents' },
          { text: 'Chuyển từ Langflow sang native', link: '/admin/langflow-to-native' },
          { text: 'Tài liệu chatbot và sản phẩm', link: '/admin/knowledge-base' },
          { text: 'Kho Google Drive', link: '/admin/drive-knowledge' },
          { text: 'Tra cứu pháp luật', link: '/admin/legal-search' },
          { text: 'Cách bot nhận tin', link: '/admin/chat-intake' },
          { text: 'Trợ lý trong nhóm khách', link: '/admin/group-assistant' },
          { text: 'Phân quyền chatbot Zalo', link: '/admin/chatbot-security' },
          { text: 'Giao việc cho agent', link: '/admin/agent-tasks' },
          { text: 'Soạn và gửi mail cho khách', link: '/admin/customer-email' },
          { text: 'Tác vụ trình duyệt', link: '/admin/browser-tasks' },
          { text: 'Phiên agent', link: '/admin/agent-sessions' },
        ],
      },
      {
        text: 'Bot tra cứu và xử lý đơn',
        collapsed: true,
        items: [
          { text: 'Tìm sản phẩm', link: '/admin/product-query-flow' },
          { text: 'Tra tồn kho', link: '/admin/inventory-query-flow' },
          { text: 'Tra đơn hàng', link: '/admin/order-query-flow' },
          { text: 'Tra công nợ', link: '/admin/debt-query-flow' },
          { text: 'Tạo, sửa và hủy đơn', link: '/admin/order-drafts' },
        ],
      },
      {
        text: 'Kết nối kênh',
        collapsed: true,
        items: [
          { text: 'Kênh chat và Zalo OA', link: '/usage/channels' },
          { text: 'Zalo cá nhân', link: '/usage/personal-zalo' },
          { text: 'Facebook Messenger', link: '/usage/facebook' },
          { text: 'Facebook App Review', link: '/usage/facebook-app-review' },
        ],
      },
      {
        text: 'Quản trị công ty',
        collapsed: true,
        items: [
          { text: 'Quản lý công ty', link: '/admin/multi-tenant' },
          { text: 'Người dùng và phân quyền', link: '/admin/users' },
          { text: 'Cài đặt, lịch và vùng giao hàng', link: '/usage/general-settings' },
          { text: 'Dữ liệu demo', link: '/admin/demo-data' },
        ],
      },
      {
        text: 'Cài đặt và tích hợp',
        collapsed: true,
        items: [
          { text: 'Cài đặt máy chủ', link: '/guide/installation' },
          { text: 'Tên miền và SSL', link: '/guide/domain-ssl' },
          { text: 'Cập nhật phiên bản', link: '/guide/updates' },
          { text: 'Biến môi trường', link: '/reference/env-vars' },
          { text: 'Redis', link: '/admin/redis' },
          { text: 'REST API', link: '/reference/api' },
          { text: 'API chiến dịch CRM', link: '/api/crm-campaigns' },
        ],
      },
      {
        text: 'Hỗ trợ',
        items: [
          { text: 'Câu hỏi và xử lý lỗi', link: '/faq' },
          { text: 'Lịch sử cập nhật', link: '/changelog' },
        ],
      },
    ],

    socialLinks: [
      { icon: 'github', link: 'https://github.com/khanhpro303/cqa-bbi' },
    ],

    search: {
      provider: 'local',
      options: {
        translations: {
          button: { buttonText: 'Tìm kiếm', buttonAriaLabel: 'Tìm trong tài liệu' },
          modal: {
            displayDetails: 'Hiện chi tiết',
            resetButtonTitle: 'Xóa từ khóa',
            backButtonTitle: 'Quay lại',
            noResultsText: 'Không tìm thấy kết quả cho',
            footer: { selectText: 'chọn', navigateText: 'di chuyển', closeText: 'đóng' },
          },
        },
      },
    },

    footer: {
      message: 'Phát hành theo giấy phép MIT',
      copyright: 'Copyright 2026 BBI Co Ltd',
    },
  },
})
