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


export function followUpVariables(trigger: CampaignFollowUpTrigger): string[] {
  if (trigger === 'delivery_created') return ['{so_bang_ke}', '{ngay}']
  const variables = ['{ma_don}', '{khach_hang}', '{ngay_moc}', '{ngay}', '{trang_thai}', '{trang_thai_cu}']
  const delivery = trigger.startsWith('delivery_')
  if (delivery) variables.push('{so_bang_ke}')
  if (delivery || trigger === 'order_packed') variables.push('{phieu_xuat}')
  return variables
}
