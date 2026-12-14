import type { CampaignFollowUpTrigger } from './types'

export const campaignFollowUpTriggers: { value: CampaignFollowUpTrigger; titleKey: string }[] = [
  { value: 'delivery_created', titleKey: 'campaign_follow_up_trigger_delivery_created' },
  { value: 'created', titleKey: 'campaign_follow_up_trigger_created' },
  { value: 'order_approved', titleKey: 'campaign_follow_up_trigger_order_approved' },
  { value: 'order_packed', titleKey: 'campaign_follow_up_trigger_order_packed' },
  { value: 'status_changed', titleKey: 'campaign_follow_up_trigger_status_changed' },
  { value: 'updated', titleKey: 'campaign_follow_up_trigger_updated' },
  { value: 'delivery_started', titleKey: 'campaign_follow_up_trigger_delivery_started' },
  { value: 'delivery_completed', titleKey: 'campaign_follow_up_trigger_delivery_completed' },
  { value: 'delivery_status', titleKey: 'campaign_follow_up_trigger_delivery_status' },
]

export const orderStatusOptions = [
  { value: '0', titleKey: 'campaign_follow_up_order_status_0' },
  { value: '1', titleKey: 'campaign_follow_up_order_status_1' },
  { value: '2', titleKey: 'campaign_follow_up_order_status_2' },
  { value: '3', titleKey: 'campaign_follow_up_order_status_3' },
  { value: '4', titleKey: 'campaign_follow_up_order_status_4' },
  { value: '5', titleKey: 'campaign_follow_up_order_status_5' },
]

export const deliveryStatusOptions = [
  { value: 'CHO_GIAO', titleKey: 'campaign_follow_up_delivery_status_waiting' },
  { value: 'DANG_GIAO', titleKey: 'campaign_follow_up_delivery_status_delivering' },
  { value: 'DA_GIAO', titleKey: 'campaign_follow_up_delivery_status_delivered' },
  { value: 'KHONG_THANH_CONG', titleKey: 'campaign_follow_up_delivery_status_failed' },
]


// New delivery list notices: list variables fill in once; a template line that
// holds a customer variable repeats for each customer on the list.
export const internalDeliveryListVariables = [
  '{so_bang_ke}', '{ngay}', '{so_khach}', '{so_don}', '{tong_gia_tri}', '{tong_tien_thu}', '{danh_sach_ma_khach}',
]
export const internalDeliveryCustomerVariables = [
  '{ma_khach}', '{ten_khach}', '{so_don_khach}', '{ma_don_khach}', '{gia_tri_khach}', '{tien_thu_khach}',
]

export interface InternalDeliveryPreviewCustomer {
  code: string
  name: string
  orders: string[]
  value: string
  collect: string
}

export interface InternalDeliveryPreview {
  listCode: string
  date: string
  value: string
  collect: string
  customers: InternalDeliveryPreviewCustomer[]
}

// Mirrors the backend renderer (renderInternalDelivery) for the form preview.
export function renderInternalDeliveryPreview(template: string, sample: InternalDeliveryPreview): string {
  const list: Record<string, string> = {
    '{so_bang_ke}': sample.listCode,
    '{ngay}': sample.date,
    '{so_khach}': String(sample.customers.length),
    '{so_don}': String(sample.customers.reduce((sum, customer) => sum + customer.orders.length, 0)),
    '{tong_gia_tri}': sample.value,
    '{tong_tien_thu}': sample.collect,
    '{danh_sach_ma_khach}': sample.customers.map((customer) => customer.code).join(', '),
  }
  const fill = (line: string, values: Record<string, string>) =>
    Object.entries(values).reduce((text, [variable, value]) => text.replaceAll(variable, value), line)
  return template.split('\n').flatMap((line) => {
    if (!internalDeliveryCustomerVariables.some((variable) => line.includes(variable))) return [fill(line, list)]
    return sample.customers.map((customer) => fill(fill(line, {
      '{ma_khach}': customer.code,
      '{ten_khach}': customer.name,
      '{so_don_khach}': String(customer.orders.length),
      '{ma_don_khach}': customer.orders.join(', '),
      '{gia_tri_khach}': customer.value,
      '{tien_thu_khach}': customer.collect,
    }), list))
  }).join('\n').trim()
}

export function followUpVariables(trigger: CampaignFollowUpTrigger): string[] {
  if (trigger === 'delivery_created') return [...internalDeliveryListVariables, ...internalDeliveryCustomerVariables]
  const variables = ['{ma_don}', '{khach_hang}', '{ngay_moc}', '{ngay}', '{trang_thai}', '{trang_thai_cu}']
  const delivery = trigger.startsWith('delivery_')
  if (delivery) variables.push('{so_bang_ke}')
  if (delivery || trigger === 'order_packed') variables.push('{phieu_xuat}')
  return variables
}
