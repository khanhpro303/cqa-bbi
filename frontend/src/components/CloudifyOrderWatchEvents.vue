<template>
  <v-table v-if="events.length" density="compact" class="watch-events" aria-label="Thay đổi gần đây" data-testid="watch-events">
    <thead>
      <tr><th scope="col">Lúc</th><th scope="col">Đơn</th><th scope="col">Khách</th><th scope="col">Thay đổi</th><th scope="col">Gửi Zalo OA</th><th scope="col">Zalo cá nhân</th></tr>
    </thead>
    <tbody>
      <tr v-for="event in rows" :key="event.ID">
        <td class="event-time">
          <time :datetime="event.CreatedAt">
            <span>{{ event.time }}</span>
            <span class="text-medium-emphasis">{{ event.date }}</span>
          </time>
        </td>
        <td>
          <span>{{ event.OrderCode }}</span>
          <span v-if="event.ExportSlipCodes" class="d-block text-medium-emphasis" data-testid="event-export-slips">{{ event.ExportSlipCodes }}</span>
          <span v-if="event.DeliveryListCode" class="d-block text-medium-emphasis" data-testid="event-delivery-list">{{ event.DeliveryListCode }}</span>
          <v-tooltip v-if="event.province" location="top" max-width="320" open-on-focus open-on-click>
            <template #activator="{ props: activator }">
              <span
                v-bind="activator"
                class="d-block event-province"
                :class="{ 'text-warning font-weight-medium': event.province.unknown, 'text-medium-emphasis': !event.province.unknown }"
                tabindex="0"
                data-testid="event-province"
                :data-province-source="event.DeliveryProvinceSource"
              >{{ event.province.label }}</span>
            </template>
            {{ event.province.detail }}
          </v-tooltip>
        </td>
        <td>{{ event.CustomerCode }}</td>
        <td>
          <v-tooltip v-if="event.change.current" location="top" max-width="320" open-on-focus open-on-click>
            <template #activator="{ props: activator }">
              <v-chip v-bind="activator" size="x-small" :color="event.change.color" variant="tonal" tabindex="0" :aria-label="event.change.label">
                <span class="event-transition">{{ event.change.label }}</span>
                <span class="event-current">{{ event.change.current }}</span>
              </v-chip>
            </template>
            {{ event.change.label }}
          </v-tooltip>
          <v-chip v-else size="x-small" :color="event.change.color" variant="tonal">{{ event.change.label }}</v-chip>
        </td>
        <td>
          <v-tooltip v-if="event.delivery.detail" location="top" max-width="320" open-on-focus open-on-click>
            <template #activator="{ props: activator }">
              <v-chip
                v-bind="activator"
                size="x-small"
                :color="event.delivery.color"
                variant="tonal"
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
        </td>
        <td>
          <span v-if="!event.personalDeliveries.length" class="text-medium-emphasis">—</span>
          <div v-else class="d-flex flex-column align-start ga-1">
            <v-chip
              v-for="(delivery, index) in event.personalDeliveries"
              :key="`${delivery.route}-${index}`"
              size="x-small"
              :color="delivery.color"
              variant="tonal"
              :data-personal-zalo-route="delivery.route"
              :data-personal-zalo-status="delivery.status"
            >
              {{ delivery.label }} · {{ delivery.statusLabel }}
            </v-chip>
          </div>
        </td>
      </tr>
    </tbody>
  </v-table>
  <p v-else class="text-caption text-medium-emphasis">Chưa có thay đổi nào.</p>
</template>

<script lang="ts">
export interface CloudifyWatchEvent {
  ID: string
  Kind: string
  OrderCode: string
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
  }>
  CreatedAt: string
}
</script>

<script setup lang="ts">
import { computed } from 'vue'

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
  kind_off: { label: 'Loại không báo', detail: 'Loại sự kiện này chưa được bật thông báo' },
  stale: { label: 'Quá cũ', detail: 'Thay đổi quá cũ nên đã bỏ qua' },
  no_zalo_group: { label: 'Không có nhóm OA', detail: 'Không tìm thấy nhóm CRM liên kết mã KH thuộc kênh Zalo OA. Nhóm Zalo cá nhân được hiển thị ở cột bên cạnh.' },
  missing_exact_customer_ma: { label: 'Thiếu mã KH', detail: 'Thiếu mã khách hàng chính xác trên Cloudify' },
  empty_template: { label: 'Mẫu tin trống', detail: 'Mẫu tin không có nội dung' },
  order_customer_changed: { label: 'Đổi khách', detail: 'Đơn đã đổi khách hàng' },
  order_code_changed: { label: 'Đổi mã đơn', detail: 'Đơn đã đổi mã' },
  order_cancelled: { label: 'Đơn đã hủy', detail: 'Đơn đã bị hủy' },
  order_approval_changed: { label: 'Đã hủy duyệt', detail: 'Cloudify đã hủy duyệt trước khi gửi' },
  order_total_changed: { label: 'Đổi tổng tiền', detail: 'Đơn đã đổi tổng tiền' },
  chatbot_order: { label: 'Đơn chatbot', detail: 'Đơn do chatbot tạo' },
}

const timeFormat = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
const dateFormat = new Intl.DateTimeFormat('vi-VN', { day: '2-digit', month: '2-digit', year: '2-digit' })

const rows = computed(() => props.events.map(event => {
  const date = new Date(event.CreatedAt)
  const validDate = Number.isFinite(date.getTime())
  return {
    ...event,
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
      return { color: 'default', ...(skipReasons[detail] ?? { label: 'Bỏ qua', detail }) }
    default:
      return { label: '—', color: 'default', detail }
  }
}

function personalDeliveryBadges(event: CloudifyWatchEvent) {
  const routes = {
    chatbot: 'Chatbot',
    internbot: 'Internbot',
    personal_zalo: 'Zalo cá nhân',
  }
  const statuses = {
    sent: { label: 'Đã gửi', color: 'success' },
    pending: { label: 'Chờ gửi', color: 'info' },
    failed: { label: 'Gửi lỗi', color: 'error' },
    skipped: { label: 'Bỏ qua', color: 'default' },
    partial: { label: 'Gửi một phần', color: 'warning' },
  }
  return (event.PersonalZaloDeliveries ?? []).map(delivery => ({
    ...delivery,
    label: routes[delivery.route],
    statusLabel: statuses[delivery.status].label,
    color: statuses[delivery.status].color,
  }))
}
</script>

<style scoped>
.watch-events {
  --v-table-header-height: 32px;
  --v-table-row-height: 34px;
  font-size: 0.75rem;
}

.watch-events :deep(td),
.watch-events :deep(th) {
  padding-inline: 5px;
  white-space: nowrap;
}

.watch-events :deep(.v-chip) {
  font-size: 0.69rem;
  height: 21px;
  max-width: 190px;
}

.watch-events :deep(.v-chip__content) {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
}

.event-time time {
  display: grid;
  line-height: 1.12;
  font-variant-numeric: tabular-nums;
}

.event-current {
  display: none;
}

@media (max-width: 520px) {
  .watch-events :deep(table) {
    table-layout: fixed;
    font-size: 0.7rem;
  }

  .watch-events :deep(th:nth-child(1)) { width: 14%; }
  .watch-events :deep(th:nth-child(2)) { width: 27%; }
  .watch-events :deep(th:nth-child(3)) { width: 11%; }
  .watch-events :deep(th:nth-child(4)),
  .watch-events :deep(th:nth-child(5)) { width: 24%; }

  .watch-events :deep(td),
  .watch-events :deep(th) {
    padding-inline: 3px;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .event-transition {
    display: none;
  }

  .event-current {
    display: inline;
  }

  .watch-events :deep(.v-chip) {
    max-width: 100%;
    padding-inline: 5px;
  }
}
</style>
