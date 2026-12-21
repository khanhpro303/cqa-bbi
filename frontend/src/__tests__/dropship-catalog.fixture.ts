import { normalizeCatalog, type ShippingCatalog } from '../components/dropship/shipping'

// A small copy of GET /dropship/catalog for the shipping UI tests.
export const catalogFixture: ShippingCatalog = normalizeCatalog({
  phases: [
    { key: 'booked', label: 'Đã tạo đơn', label_en: 'Booked', icon: 'mdi-a', tone: 'info', step: 0, terminal: false, problem: false },
    { key: 'pickup', label: 'Đang lấy hàng', label_en: 'Picking up', icon: 'mdi-b', tone: 'info', step: 1, terminal: false, problem: false },
    { key: 'in_transit', label: 'Đang vận chuyển', label_en: 'In transit', icon: 'mdi-c', tone: 'info', step: 2, terminal: false, problem: false },
    { key: 'delivering', label: 'Đang giao', label_en: 'Out for delivery', icon: 'mdi-d', tone: 'primary', step: 3, terminal: false, problem: false },
    { key: 'delivered', label: 'Đã giao', label_en: 'Delivered', icon: 'mdi-e', tone: 'success', step: 4, terminal: true, problem: false },
    { key: 'delivery_failed', label: 'Giao chưa thành công', label_en: 'Delivery failed', icon: 'mdi-f', tone: 'warning', step: 3, terminal: false, problem: true },
    { key: 'returned', label: 'Đã hoàn hàng', label_en: 'Returned', icon: 'mdi-g', tone: 'neutral', step: -1, terminal: true, problem: false },
    { key: 'exception', label: 'Sự cố', label_en: 'Exception', icon: 'mdi-h', tone: 'error', step: -1, terminal: false, problem: true },
  ],
  brands: [{ key: 'ghn', name: 'Giao Hàng Nhanh', short: 'GHN', color: '#f26522', logo: 'ghn.png' }],
  detail_fields: [
    { key: 'recipient_name', label: 'Người nhận', label_en: 'Recipient', format: 'text', staff: false, group: 'route' },
    { key: 'weight', label: 'Khối lượng', label_en: 'Weight', format: 'grams', staff: false, group: 'parcel' },
    { key: 'cod', label: 'Tiền thu hộ (COD)', label_en: 'Cash on delivery', format: 'money', staff: true, group: 'money' },
    { key: 'payer', label: 'Người trả phí', label_en: 'Fee payer', format: 'payer', staff: true, group: 'money' },
    { key: 'is_part_delivery', label: 'Giao một phần', label_en: 'Partial delivery', format: 'flag', staff: false, group: 'parcel' },
  ],
  sources: [
    {
      key: 'goship', name: 'Goship', kind: 'aggregator', brand: 'goship', summary: 'Một kết nối nhận webhook mọi hãng.',
      docs: 'https://doc.goship.io/api/shipment/shipment', recommended: true, sandbox_only: false, can_create: true,
      can_refresh: true, webhook_auth: 'hmac', booking: { locations: true, quotes: true, sender: true },
      fields: [
        { key: 'token', label: 'Token API', label_en: 'API token', secret: true, required: true, max_length: 2048 },
        { key: 'webhook_secret', label: 'Client Secret (ký webhook)', label_en: 'Client secret', secret: true, required: true, min_length: 24, max_length: 200 },
      ],
      actions: ['test', 'register_webhook', 'unregister_webhook', 'simulate_webhook', 'sync_shipments'],
      statuses: [{ code: '902', label: 'Đang lấy hàng', phase: 'pickup' }, { code: '905', label: 'Giao thành công', phase: 'delivered' }],
    },
    {
      key: 'ghn', name: 'Giao Hàng Nhanh', kind: 'direct', brand: 'ghn', summary: 'Kết nối trực tiếp GHN.',
      recommended: false, sandbox_only: false, can_create: true, can_refresh: true, webhook_auth: 'shared_secret',
      fields: [
        { key: 'shop_id', label: 'Shop ID', label_en: 'Shop ID', secret: false, required: true, max_length: 40 },
        { key: 'token', label: 'Token API', label_en: 'API token', secret: true, required: true },
      ],
      actions: [], statuses: [],
    },
  ],
})

