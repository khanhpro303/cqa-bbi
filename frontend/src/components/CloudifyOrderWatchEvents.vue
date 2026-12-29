<template>
  <ol v-if="events.length" class="watch-events" role="list" aria-label="Thay đổi gần đây" data-testid="watch-events">
    <li v-for="event in rows" :key="event.ID" class="watch-event" data-testid="watch-event">
      <div class="event-main">
        <div class="event-order">
          <CloudifyEventCodes
            v-if="event.orderCodes.length"
            :codes="event.orderCodes"
            :possibly-truncated="event.possiblyTruncated"
            :label="event.orderCodesLabel"
            data-testid="event-orders"
          />
          <span v-else>{{ event.DeliveryListCode || '—' }}</span>
        </div>
        <div class="event-change" data-testid="event-change">
          <v-tooltip v-if="event.change.current" location="top" max-width="320" open-on-hover open-on-focus open-on-click>
            <template #activator="{ props: activator }">
              <v-chip
                v-bind="activator"
                size="x-small"
                :color="event.change.color"
                variant="tonal"
                tag="button"
                type="button"
                :aria-label="event.change.label"
              >{{ event.change.current }}</v-chip>
            </template>
            {{ event.change.label }}
          </v-tooltip>
          <v-chip v-else size="x-small" :color="event.change.color" variant="tonal">{{ event.change.label }}</v-chip>
        </div>
      </div>
      <div class="event-meta text-medium-emphasis">
        <span v-if="event.CustomerCode">KH <strong>{{ event.CustomerCode }}</strong></span>
        <time v-if="event.time" :datetime="event.CreatedAt">{{ event.time }} · {{ event.date }}</time>
        <span v-if="event.DeliveryListCode && event.orderCodes.length" data-testid="event-delivery-list">{{ event.DeliveryListCode }}</span>
        <div v-if="event.slipCodes.length" class="event-slips">
          <span>Phiếu xuất</span>
          <CloudifyEventCodes :codes="event.slipCodes" label="phiếu xuất" data-testid="event-export-slips" />
        </div>
        <v-tooltip v-if="event.province" location="top" max-width="320" open-on-hover open-on-focus open-on-click>
          <template #activator="{ props: activator }">
            <button
              v-bind="activator"
              type="button"
              class="event-province"
              :class="{ 'text-warning font-weight-medium': event.province.unknown }"
              data-testid="event-province"
              :data-province-source="event.DeliveryProvinceSource"
            >{{ event.province.label }}</button>
          </template>
          {{ event.province.detail }}
        </v-tooltip>
      </div>
      <div v-if="event.delivery.label !== '—' || event.personalDeliveries.length" class="event-deliveries">
        <div v-if="event.delivery.label !== '—'" class="event-channel" data-testid="event-oa">
          <span class="event-channel-label"><img :src="ZALO_LOGO_URL" alt="" width="13" height="13" />Zalo OA</span>
          <v-tooltip v-if="event.delivery.detail" location="top" max-width="320" open-on-hover open-on-focus open-on-click>
            <template #activator="{ props: activator }">
              <v-chip
                v-bind="activator"
                size="x-small"
                :color="event.delivery.color"
                variant="tonal"
                tag="button"
                type="button"
                tabindex="0"
                :aria-label="`${event.delivery.label}. ${event.delivery.detail}`"
                :data-delivery-status="event.DeliveryStatus"
              >
                {{ event.delivery.label }}
              </v-chip>
            </template>
            {{ event.delivery.detail }}
          </v-tooltip>
          <v-chip v-else size="x-small" :color="event.delivery.color" variant="tonal" :data-delivery-status="event.DeliveryStatus">{{ event.delivery.label }}</v-chip>
        </div>
        <div v-if="event.personalDeliveries.length" class="event-channel" data-testid="event-personal">
          <span class="event-channel-label"><img :src="ZALO_LOGO_URL" alt="" width="13" height="13" />Zalo cá nhân</span>
          <v-tooltip
            v-for="delivery in event.personalDeliveries"
            :key="delivery.route"
            :disabled="!delivery.detail"
            location="top"
            max-width="320"
            open-on-hover
            open-on-focus
            open-on-click
          >
            <template #activator="{ props: activator }">
              <v-chip
                v-bind="delivery.detail ? activator : {}"
                size="x-small"
                :color="delivery.color"
                variant="tonal"
                :tag="delivery.detail ? 'button' : 'span'"
                :type="delivery.detail ? 'button' : undefined"
                :tabindex="delivery.detail ? 0 : undefined"
                :aria-label="delivery.detail ? `${delivery.label}. ${delivery.detail}` : undefined"
                :data-personal-zalo-route="delivery.route"
                :data-personal-zalo-status="delivery.status"
              >
                {{ delivery.label }}
              </v-chip>
            </template>
            {{ delivery.detail }}
          </v-tooltip>
        </div>
      </div>
    </li>
  </ol>
  <p v-else class="text-caption text-medium-emphasis">Chưa có thay đổi nào.</p>
</template>

<script lang="ts">
export interface CloudifyWatchEvent {
  ID: string
  Kind: string
  OrderCode: string
  OrderCodes?: string[]
  CustomerCode: string
  PrevStatus: string
  Status: string
  DeliveryStatus: string
  DeliveryNote: string
  DeliveryListCode?: string
  ExportSlipCodes?: string
  DeliveryProvinceCode?: string
  DeliveryProvinceSource?: string
  PersonalZaloDeliveries?: Array<{
    route: 'chatbot' | 'internbot' | 'personal_zalo'
    status: 'sent' | 'pending' | 'failed' | 'skipped' | 'partial'
    reasons?: string[]
  }>
  CreatedAt: string
}
</script>

<script setup lang="ts">
import { computed } from 'vue'
import CloudifyEventCodes from './CloudifyEventCodes.vue'
import { deliveryNoticeKinds, orderNoticeKinds } from './cloudifyOrderWatchKinds'
import { ZALO_LOGO_URL } from '../utils/channel'

const props = withDefaults(defineProps<{
  events: CloudifyWatchEvent[]
  provinces?: Record<string, string>
  unknownExtraDays?: number
}>(), { provinces: () => ({}), unknownExtraDays: 0 })

const statusMeta: Record<string, { label: string; color: string }> = {
  '0': { label: 'Chưa thực hiện', color: 'blue-grey' },
  '1': { label: 'Đang thực hiện', color: 'warning' },
  '2': { label: 'Hoàn thành', color: 'success' },
  '3': { label: 'Hủy bỏ', color: 'error' },
  '4': { label: 'Chờ giao', color: 'indigo' },
  '5': { label: 'Đang giao', color: 'teal' },
}

function resolveStatus(value: string): { label: string; color: string } {
  const trimmed = value.trim()
  if (statusMeta[trimmed]) return statusMeta[trimmed]
  const lowered = trimmed.toLowerCase()
  for (const meta of Object.values(statusMeta)) {
    if (meta.label.toLowerCase() === lowered) return meta
  }
  return { label: trimmed, color: 'blue-grey' }
}
// Line statuses of a Cloudify delivery list (bảng kê giao hàng).
const deliveryStatusNames: Record<string, string> = {
  CHO_GIAO: 'Chờ giao',
  DANG_GIAO: 'Đang giao',
  DA_GIAO: 'Đã giao',
  HOAN_THANH: 'Hoàn thành',
  KHONG_THANH_CONG: 'Giao không thành công',
}

const skipReasons: Record<string, { label: string; detail: string }> = {
  watch_off: { label: 'Tắt theo dõi', detail: 'Đã tắt theo dõi nên không gửi' },
  notify_off: { label: 'Tắt thông báo', detail: 'Chưa bật nhắn khách' },
  stale: { label: 'Quá cũ', detail: 'Thay đổi quá cũ nên đã bỏ qua' },
  no_zalo_group: { label: 'Không có nhóm OA', detail: 'Không tìm thấy nhóm CRM liên kết mã KH thuộc kênh Zalo OA.' },
  missing_exact_customer_ma: { label: 'Thiếu mã KH', detail: 'Thiếu mã khách hàng chính xác trên Cloudify' },
  empty_template: { label: 'Mẫu tin trống', detail: 'Mẫu tin không có nội dung' },
  order_customer_changed: { label: 'Đổi khách', detail: 'Đơn đã đổi khách hàng' },
  order_code_changed: { label: 'Đổi mã đơn', detail: 'Đơn đã đổi mã' },
  order_cancelled: { label: 'Đơn đã hủy', detail: 'Đơn đã bị hủy' },
  order_approval_changed: { label: 'Đã hủy duyệt', detail: 'Cloudify đã hủy duyệt trước khi gửi' },
  order_total_changed: { label: 'Đổi tổng tiền', detail: 'Đơn đã đổi tổng tiền' },
  chatbot_order: { label: 'Đơn chatbot', detail: 'Đơn do chatbot tạo nên CQA bỏ qua thông báo đơn mới tự động.' },
  covered_by_delivery_completed: { label: 'Gộp vào báo đã giao', detail: 'Trạng thái dòng hàng này được xử lý trong mốc Bảng kê hoàn thành (đã giao).' },
  follow_up_delivery_corrected: { label: 'Điều chỉnh bảng kê', detail: 'Bảng kê đã hoàn thành được cập nhật để theo dõi nội bộ.' },
  internal_follow_up_only: { label: 'Chỉ theo dõi nội bộ', detail: 'Sự kiện bảng kê này chỉ dùng để theo dõi nội bộ.' },
  on_delivery_list: { label: 'Đã có bảng kê', detail: 'Đơn đã lên bảng kê giao hàng nên khách nhận Thông báo 3.1, không gửi thêm 3.2.' },
  no_personal_recipient: { label: 'Không có nhóm nhận', detail: 'Không tìm thấy nhóm Zalo cá nhân đủ điều kiện nhận thông báo này.' },
  personal_notice_unavailable: { label: 'Kênh gửi chưa sẵn sàng', detail: 'Luồng gửi thông báo qua Zalo cá nhân chưa sẵn sàng khi xử lý sự kiện.' },
  personal_target_changed: { label: 'Nhóm nhận đã thay đổi', detail: 'Nhóm nhận hoặc cấu hình của tài khoản Zalo đã thay đổi trước khi gửi.' },
  receipt_config_changed: { label: 'Đổi cấu hình phiếu', detail: 'Cấu hình VietQR của phiếu xác nhận đã thay đổi hoặc bị gỡ trước khi gửi.' },
  draft_unavailable: { label: 'Không đủ điều kiện tạo nháp', detail: 'Đơn không còn đủ điều kiện để tạo bản nháp xác nhận cho Internbot.' },
  incomplete_notice_group: { label: 'Thiếu đơn trong thông báo gộp', detail: 'Các đơn trong thông báo gộp không còn đầy đủ để gửi cùng nhau.' },
}

const timeFormat = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const dateFormat = new Intl.DateTimeFormat('vi-VN', { day: '2-digit', month: '2-digit', year: '2-digit' })

function splitSavedCodes(value: string) {
  return [...new Set(value.split(',').map(code => code.trim()).filter(Boolean))]
}

const rows = computed(() => props.events.map(event => {
  const date = new Date(event.CreatedAt)
  const validDate = Number.isFinite(date.getTime())
  const isDelivery = deliveryNoticeKinds.some(kind => kind.value === event.Kind)
  return {
    ...event,
    orderCodes: event.OrderCodes?.length ? event.OrderCodes : splitSavedCodes(event.OrderCode),
    slipCodes: splitSavedCodes(event.ExportSlipCodes ?? ''),
    orderCodesLabel: isDelivery ? 'mã đơn hoặc phiếu xuất' : 'mã đơn',
    // Legacy delivery events may have only the 64-character database preview.
    possiblyTruncated: !event.OrderCodes?.length && isDelivery && [...event.OrderCode].length === 64,
    time: validDate ? timeFormat.format(date) : '',
    date: validDate ? dateFormat.format(date) : '',
    change: eventChange(event),
    delivery: deliveryBadge(event),
    personalDeliveries: personalDeliveryBadges(event),
    province: provinceLine(event),
  }
}))

// Where the approval's delivery date got its province (backend DeliveryProvince*).
function provinceLine(event: CloudifyWatchEvent) {
  const source = event.DeliveryProvinceSource
  if (event.Kind !== 'order_approved' || !source) return null
  if (source === 'unknown') {
    return {
      unknown: true,
      label: `Chưa rõ tỉnh · +${props.unknownExtraDays} ngày`,
      detail: `AI không đọc được tỉnh từ địa chỉ giao trên đơn và khách chưa có tỉnh, nên ngày giao dự kiến cộng ${props.unknownExtraDays} ngày (vùng xa nhất). Hãy điền tỉnh/thành giao hàng hoặc địa chỉ khách trên Cloudify.`,
    }
  }
  const name = props.provinces[event.DeliveryProvinceCode ?? ''] ?? event.DeliveryProvinceCode ?? ''
  return source === 'order'
    ? { unknown: false, label: `${name} · từ đơn`, detail: 'Tỉnh do AI đọc từ tỉnh/thành và địa chỉ giao hàng trên đơn.' }
    : { unknown: false, label: `${name} · từ khách`, detail: 'Đơn không ghi rõ nơi giao nên lấy tỉnh AI đã xác định cho địa chỉ của khách.' }
}

function eventChange(event: CloudifyWatchEvent) {
  if (event.Kind === 'created') return { label: 'Đơn mới', color: 'info' }
  if (event.Kind === 'order_approved') return { label: 'Đã duyệt · Bắt đầu soạn', current: 'Đã duyệt', color: 'primary' }
  if (event.Kind === 'order_packed') return { label: 'Đã đóng gói · Sẵn sàng giao', current: 'Đã đóng gói', color: 'deep-purple' }
  if (event.Kind === 'delivery_started') return { label: 'Lên bảng kê giao', color: 'teal' }
  if (event.Kind === 'delivery_carrier') return { label: 'ĐVVC đã lấy hàng', color: 'teal' }
  if (event.Kind === 'delivery_completed') return { label: 'Đã giao', color: 'success' }
  if (event.Kind === 'delivery_status') {
    const previous = deliveryStatusNames[event.PrevStatus] ?? event.PrevStatus
    const current = deliveryStatusNames[event.Status] ?? event.Status
    if (previous && current) return { label: `${previous} → ${current}`, current, color: 'teal' }
    return { label: current || 'Đổi trạng thái giao', color: 'teal' }
  }
  if (event.Kind === 'status_changed') {
    const previous = resolveStatus(event.PrevStatus).label
    const current = resolveStatus(event.Status)
    if (previous && current.label) return { label: `${previous} → ${current.label}`, current: current.label, color: current.color }
    return { label: current.label || 'Đổi trạng thái', color: current.color }
  }
  return { label: 'Đơn được sửa', color: 'purple' }
}

function deliveryBadge(event: CloudifyWatchEvent) {
  const detail = event.DeliveryNote
  switch (event.DeliveryStatus) {
    case 'sent':
      return detail?.includes(', failed ')
        ? { label: 'Gửi một phần', color: 'warning', detail: `Gửi một phần · ${detail}` }
        : { label: 'Đã gửi', color: 'success', detail }
    case 'pending':
      return { label: 'Chờ gửi', color: 'info', detail }
    case 'failed':
      return { label: 'Gửi lỗi', color: 'error', detail }
    case 'skipped':
      return { color: 'default', ...skipBadge(event.Kind, detail ? [detail] : []) }
    default:
      return { label: '—', color: 'default', detail }
  }
}

function skipBadge(kind: string, reasons: string[]) {
  const details = reasons.flatMap(reason => {
    if (reason === 'kind_off' || reason === 'legacy_oa_kind_off') {
      const option = [...orderNoticeKinds, ...deliveryNoticeKinds].find(item => item.value === kind)
      const name = option ? `mốc “${option.title}”` : 'mốc này'
      if (reason === 'legacy_oa_kind_off') {
        return [{
          label: 'Bỏ qua',
          detail: `Lịch sử Zalo cá nhân chưa ghi lý do. Khi xử lý qua OA, ${name} chưa được bật thông báo.`,
        }]
      }
      return [{
        label: option ? `Chưa bật báo ${option.badgeTitle}` : 'Chưa bật báo mốc này',
        detail: `Khi xử lý, ${name} chưa được bật thông báo.`,
      }]
    }
    return Object.hasOwn(skipReasons, reason) ? [skipReasons[reason]] : []
  })
  if (details.length === 1) return details[0]!
  if (details.length > 1) {
    return { label: 'Nhiều lý do bỏ qua', detail: details.map(({ detail }) => detail.endsWith('.') ? detail : `${detail}.`).join(' ') }
  }
  return { label: 'Bỏ qua', detail: '' }
}

function personalDeliveryBadges(event: CloudifyWatchEvent) {
  const routes = {
    chatbot: 'Chatbot',
    internbot: 'Internbot',
  }
  const statuses = {
    sent: { label: 'Đã gửi', color: 'success' },
    pending: { label: 'Chờ gửi', color: 'info' },
    failed: { label: 'Gửi lỗi', color: 'error' },
    skipped: { label: 'Bỏ qua', color: 'default' },
    partial: { label: 'Gửi một phần', color: 'warning' },
  }
  return (event.PersonalZaloDeliveries ?? []).map(delivery => {
    const status = statuses[delivery.status]
    const badge = delivery.status === 'skipped' ? skipBadge(event.Kind, delivery.reasons ?? []) : status
    return {
      ...delivery,
      label: delivery.route === 'personal_zalo'
        ? badge.label
        : `${routes[delivery.route]} · ${badge.label}`,
      detail: 'detail' in badge ? badge.detail : '',
      color: status.color,
    }
  })
}
</script>

<style scoped>
.watch-events {
  min-width: 0;
  margin: 0;
  padding: 0;
  border-top: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
  list-style: none;
  font-size: 0.78rem;
}

.watch-event {
  display: grid;
  min-width: 0;
  gap: 4px;
  padding: 7px 0;
  border-bottom: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
  overflow-wrap: anywhere;
}

.event-main {
  display: grid;
  grid-template-columns: minmax(0, 1fr) fit-content(46%);
  align-items: start;
  gap: 8px;
}

.event-order {
  min-width: 0;
  font-weight: 600;
}

.event-change {
  min-width: 0;
  justify-self: end;
  text-align: right;
}

.event-meta, .event-slips, .event-deliveries, .event-channel {
  display: flex;
  min-width: 0;
  max-width: 100%;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 3px 8px;
}

.event-meta, .event-channel-label {
  font-size: 0.72rem;
}

.event-slips, .event-channel {
  gap: 2px 5px;
}

.event-deliveries {
  column-gap: 12px;
}

.event-channel-label img {
  margin-inline-end: 4px;
  vertical-align: -2px;
}

.event-channel-label {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.event-meta time {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.event-province {
  appearance: none;
  min-height: 24px;
  padding: 0;
  border: 0;
  border-radius: 3px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  text-decoration: underline dotted;
  text-underline-offset: 2px;
  cursor: pointer;
}

.watch-events :deep(.v-chip) {
  max-width: 100%;
  height: auto;
  min-height: 20px;
  padding: 2px 6px;
  font-size: 0.71rem;
  line-height: 1.18;
  white-space: normal;
}

.watch-events :deep(.v-chip__content) {
  min-width: 0;
  display: block;
  overflow-wrap: anywhere;
}

.watch-events :deep(button.v-chip) {
  min-height: 24px;
}

.watch-events :deep(button:focus-visible) {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
</style>
