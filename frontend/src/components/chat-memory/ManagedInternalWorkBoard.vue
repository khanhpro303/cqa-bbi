<template>
  <section aria-label="Bảng việc nội bộ">
    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">
      {{ loadError }}
      <template #append><v-btn size="small" variant="text" @click="load">Thử lại</v-btn></template>
    </v-alert>
    <div class="d-flex flex-wrap align-center ga-2 mb-3">
      <v-text-field v-model="search" label="Tìm việc, mã hoặc nhân viên" prepend-inner-icon="mdi-magnify" clearable hide-details density="compact" class="board-search" />
      <v-select v-model="assigneeFilter" :items="assigneeOptions" label="Người phụ trách" hide-details density="compact" clearable class="board-filter" />
      <v-select v-model="scopeFilter" :items="scopeOptions" label="Phạm vi" hide-details density="compact" class="board-filter" />
      <v-checkbox v-model="overdueOnly" label="Quá hạn" hide-details density="compact" />
      <v-spacer />
      <v-btn v-if="options.can_create" color="primary" prepend-icon="mdi-plus" data-testid="managed-work-create" @click="openCreate">Tạo việc</v-btn>
    </div>
    <div class="d-flex align-center ga-2 mb-3 text-caption text-medium-emphasis">
      <span>{{ filteredItems.length }} việc</span><span v-if="overdueCount">· {{ overdueCount }} quá hạn</span>
      <v-progress-circular v-if="loading" indeterminate size="16" width="2" />
    </div>
    <div class="managed-board" data-testid="managed-work-board">
      <section v-for="column in columns" :key="column.status" class="managed-column" :class="{ 'managed-column--over': dropStatus === column.status }"
        :data-status="column.status" @dragover.prevent="dropStatus = column.status" @dragleave.self="dropStatus = ''" @drop.prevent="dropOn(column.status)">
        <header class="d-flex align-center ga-2 mb-3"><span class="status-dot" :class="`status-dot--${column.status}`" /><h2 class="text-subtitle-2">{{ column.title }}</h2><v-chip size="x-small" variant="tonal">{{ itemsByStatus(column.status).length }}</v-chip></header>
        <div class="managed-cards" role="list">
          <v-card v-for="item in itemsByStatus(column.status)" :key="item.id" role="listitem" tabindex="0" draggable="true" variant="flat" class="managed-card"
            :class="{ 'managed-card--overdue': isOverdue(item), 'managed-card--dragging': draggedId === item.id }"
            :aria-label="`${item.title}, ${item.assignee_name || 'chưa giao'}, ${column.title}`" :data-testid="`managed-work-${item.id}`"
            @click="openDetail(item)" @keydown.enter.prevent="openDetail(item)" @keydown.space.prevent="openDetail(item)" @dragstart="draggedId = item.id" @dragend="stopDrag">
            <v-card-text class="pa-3">
              <div class="d-flex align-center ga-2 mb-2">
                <code class="text-caption">#{{ item.receipt_code || item.work_ref || item.id.slice(0, 8) }}</code>
                <v-chip v-if="item.batch_id" size="x-small" color="deep-purple" variant="tonal">Cùng đợt</v-chip><v-spacer />
                <v-menu @click.stop><template #activator="{ props: menuProps }"><v-btn v-bind="menuProps" icon="mdi-dots-horizontal" size="x-small" variant="text" aria-label="Chuyển trạng thái" /></template>
                  <v-list density="compact"><v-list-item v-for="target in columns" :key="target.status" :disabled="target.status === item.status" @click="move(item, target.status)">{{ target.title }}</v-list-item></v-list>
                </v-menu>
              </div>
              <h3 class="text-body-2 font-weight-bold mb-1">{{ item.title }}</h3>
              <p v-if="item.detail" class="text-caption text-medium-emphasis managed-detail">{{ item.detail }}</p>
              <div v-if="item.attachment_count" class="text-caption mt-2"><v-icon size="14">mdi-paperclip</v-icon> {{ item.attachment_count }} tệp</div>
              <v-divider class="my-3" />
              <div class="d-flex align-center ga-2"><v-avatar size="26" color="teal-lighten-4"><span class="text-caption font-weight-bold">{{ initials(item.assignee_name) }}</span></v-avatar>
                <span class="text-caption text-truncate">{{ item.assignee_name || 'Chưa giao' }}</span><v-spacer />
                <span class="text-caption" :class="{ 'text-error font-weight-bold': isOverdue(item) }"><v-icon size="13">mdi-clock-outline</v-icon> {{ formatDateTime(item.due_at, 'Chưa có hạn') }}</span>
              </div>
              <div v-if="item.eta || (item.next_reminder_at && isActive(item.status))" class="mt-2 text-caption text-medium-emphasis">
                <div v-if="item.eta">Dự kiến xong {{ formatDateTime(item.eta) }}</div><div v-if="item.next_reminder_at && isActive(item.status)">Nhắc {{ formatDateTime(item.next_reminder_at) }}</div>
              </div>
            </v-card-text>
          </v-card>
          <div v-if="!itemsByStatus(column.status).length" class="empty-column text-caption text-medium-emphasis">Chưa có việc</div>
        </div>
      </section>
    </div>
    <CaseDialog v-model="detailDialog" :tenant-id="tenantId" :case-id="selectedId" case-kind="internal_work" :can-manage-assignees="false" :managed-version="selectedVersion" @saved="load" />
    <v-dialog v-model="createDialog" max-width="720" persistent>
      <v-card><v-card-title>Tạo việc nội bộ</v-card-title><v-card-text>
        <v-alert v-if="createError" type="error" variant="tonal" density="compact" class="mb-3">{{ createError }}</v-alert>
        <v-form ref="createFormRef" @submit.prevent="createWork">
          <v-text-field v-model="draft.title" label="Tên việc" maxlength="200" :rules="requiredRules" autofocus />
          <v-textarea v-model="draft.detail" label="Kết quả cần bàn giao" maxlength="2000" rows="3" />
          <v-autocomplete v-model="draft.assigneeIds" :items="employeeOptions" item-title="title" item-value="value" label="Người phụ trách" multiple chips closable-chips :rules="[value => value.length > 0 || 'Chọn ít nhất một người']" />
          <v-select v-model="draft.deliveryGroupId" :items="deliveryGroupOptions" item-title="title" item-value="value" label="Gửi qua" :hint="deliveryHint" persistent-hint />
          <v-select v-if="reminderChannelOptions.length > 1" v-model="draft.reminderChannelId" :items="reminderChannelOptions"
            label="Nhắc nhân viên qua" hint="Chọn một tài khoản để nhắc riêng từng người." persistent-hint data-testid="managed-work-create-reminder-channel" />
          <v-row><v-col cols="12" md="6"><v-text-field v-model="draft.dueAt" label="Hạn hoàn thành" type="datetime-local" /></v-col><v-col cols="12" md="6"><v-text-field v-model="draft.reminderAt" label="Nhắc lúc" type="datetime-local" :disabled="!draft.dueAt" /></v-col></v-row>
          <v-select v-model="draft.reminderEveryMinutes" :items="recurrenceOptions" label="Lặp lại tới khi hoàn thành" :disabled="!draft.reminderAt" />
          <v-file-input v-model="draft.attachments" label="PDF hoặc ảnh JPG/PNG (tối đa 3 tệp, 5 MB mỗi tệp)" accept="application/pdf,image/jpeg,image/png" multiple show-size :rules="attachmentRules"
            hint="Ảnh trên 1 MB được gửi bằng liên kết thay vì gửi trực tiếp qua Zalo." persistent-hint />
        </v-form>
      </v-card-text><v-card-actions><v-spacer /><v-btn :disabled="creating" @click="createDialog = false">Hủy</v-btn><v-btn color="primary" :loading="creating" data-testid="managed-work-create-submit" @click="createWork">Tạo việc</v-btn></v-card-actions></v-card>
    </v-dialog>
    <v-snackbar v-model="snack" :color="snackColor" timeout="3500">{{ snackText }}</v-snackbar>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import CaseDialog from './CaseDialog.vue'
import { inheritedReminderChannelLabel, managedReminderChannelLabel, type ManagedReminderChannel } from './labels'

export interface ManagedWorkItem {
  id: string; status: 'open' | 'in_progress' | 'resolved' | 'cancelled'; title: string; detail?: string; receipt_code?: string; work_ref?: string; batch_id?: string
  creator_user_id?: string; assignee_id?: string; assignee_name?: string; due_at?: string | null; eta?: string | null; position?: number; version: number; next_reminder_at?: string | null; attachment_count?: number
}
interface EmployeeOption { user_id: string; whitelist_id: string; name: string; job_title?: string; department?: string }
interface DeliveryGroupOption { id: string; name: string }
interface WorkOptions { can_create: boolean; employees: EmployeeOption[]; groups: DeliveryGroupOption[]; reminder_channels: ManagedReminderChannel[] }
const props = defineProps<{ tenantId: string }>()
const authStore = useAuthStore()
const items = ref<ManagedWorkItem[]>([])
const options = ref<WorkOptions>({ can_create: false, employees: [], groups: [], reminder_channels: [] })
const loading = ref(false), loadError = ref(''), search = ref(''), assigneeFilter = ref(''), scopeFilter = ref('all'), overdueOnly = ref(false)
const draggedId = ref(''), dropStatus = ref(''), detailDialog = ref(false), selectedId = ref(''), selectedVersion = ref(0), createDialog = ref(false), creating = ref(false), createError = ref('')
const createFormRef = ref<{ validate: () => Promise<{ valid: boolean }> } | null>(null)
const clientRequestId = ref(''), snack = ref(false), snackText = ref(''), snackColor = ref('success')
const emptyDraft = () => ({ title: '', detail: '', assigneeIds: [] as string[], deliveryGroupId: '', reminderChannelId: '', dueAt: '', reminderAt: '', reminderEveryMinutes: 0, attachments: [] as File[] })
const draft = ref(emptyDraft())
const columns = [{ status: 'open' as const, title: 'Cần làm' }, { status: 'in_progress' as const, title: 'Đang làm' }, { status: 'resolved' as const, title: 'Đã xong' }]
const scopeOptions = [{ title: 'Tất cả được xem', value: 'all' }, { title: 'Việc của tôi', value: 'mine' }, { title: 'Tôi đã giao', value: 'created' }]
// The backend accepts 60 minutes to 7 days between reminders.
const recurrenceOptions = [{ title: 'Không lặp', value: 0 }, { title: 'Mỗi giờ', value: 60 }, { title: 'Mỗi ngày', value: 1440 }, { title: 'Mỗi tuần', value: 10080 }]
const requiredRules = [(value: string) => Boolean(value.trim()) || 'Thông tin này là bắt buộc']
// Mirrors casework.ManagedUploadMaxBytes. Zalo sends PDF, JPG and PNG
// directly; images over 1 MB reach the assignee as a CQA link instead.
const maxAttachmentBytes = 5_000_000
const attachmentRules = [
  (value: File[]) => value.length <= 3 || 'Chọn tối đa 3 tệp',
  (value: File[]) => value.every(file => file.size <= maxAttachmentBytes) || 'Mỗi tệp tối đa 5 MB',
  (value: File[]) => value.every(file => ['application/pdf', 'image/jpeg', 'image/png'].includes(file.type)) || 'Chỉ hỗ trợ PDF, JPG hoặc PNG',
]
const employeeOptions = computed(() => options.value.employees.map(employee => ({ title: [employee.name, employee.job_title, employee.department].filter(Boolean).join(' · '), value: employee.user_id })))
const deliveryGroupOptions = computed(() => [{ title: 'Nhắn riêng từng người', value: '' }, ...options.value.groups.map(group => ({ title: group.name, value: group.id }))])
const reminderChannelOptions = computed(() => [
  { title: inheritedReminderChannelLabel, value: '' },
  ...options.value.reminder_channels.map(channel => ({ title: managedReminderChannelLabel(channel), value: channel.id })),
])
const selectedDeliveryGroup = computed(() => options.value.groups.find(group => group.id === draft.value.deliveryGroupId))
const deliveryHint = computed(() => selectedDeliveryGroup.value ? 'Đồng nghiệp sẽ tag người phụ trách và gửi tệp trực tiếp trong nhóm.' : 'Đồng nghiệp sẽ nhắn riêng và gửi tệp trực tiếp cho từng người.')
const assigneeOptions = computed(() => [...new Map(items.value.filter(item => item.assignee_id).map(item => [item.assignee_id, { title: item.assignee_name || item.assignee_id, value: item.assignee_id }])).values()])
const filteredItems = computed(() => {
  const query = search.value.trim().toLocaleLowerCase('vi'), currentUserId = authStore.user?.id || ''
  return items.value.filter(item => item.status !== 'cancelled'
    && (!query || [item.title, item.detail, item.receipt_code, item.work_ref, item.assignee_name].join(' ').toLocaleLowerCase('vi').includes(query))
    && (!assigneeFilter.value || item.assignee_id === assigneeFilter.value)
    && (scopeFilter.value !== 'mine' || item.assignee_id === currentUserId)
    && (scopeFilter.value !== 'created' || item.creator_user_id === currentUserId)
    && (!overdueOnly.value || isOverdue(item)))
})
const overdueCount = computed(() => filteredItems.value.filter(isOverdue).length)
let loadSeq = 0
async function load() {
  const seq = ++loadSeq; loading.value = true; loadError.value = ''
  try {
    const [listResponse, optionsResponse] = await Promise.all([api.get(`/tenants/${props.tenantId}/managed-internal-work`), api.get(`/tenants/${props.tenantId}/managed-internal-work/options`)])
    if (seq !== loadSeq) return
    items.value = Array.isArray(listResponse.data?.items) ? listResponse.data.items : []
    options.value = {
      can_create: Boolean(optionsResponse.data?.can_create),
      employees: Array.isArray(optionsResponse.data?.employees) ? optionsResponse.data.employees : [],
      groups: Array.isArray(optionsResponse.data?.groups) ? optionsResponse.data.groups : [],
      reminder_channels: Array.isArray(optionsResponse.data?.reminder_channels) ? optionsResponse.data.reminder_channels : [],
    }
  } catch (error) { if (seq === loadSeq) loadError.value = apiError(error, 'Không tải được bảng việc nội bộ.') }
  finally { if (seq === loadSeq) loading.value = false }
}
function itemsByStatus(status: ManagedWorkItem['status']) { return filteredItems.value.filter(item => item.status === status).sort((a, b) => (a.position || 0) - (b.position || 0) || dateNumber(a.due_at) - dateNumber(b.due_at)) }
function isActive(status: string) { return status === 'open' || status === 'in_progress' }
function isOverdue(item: ManagedWorkItem) { return isActive(item.status) && Boolean(item.due_at) && dateNumber(item.due_at) < Date.now() }
function dateNumber(value?: string | null) { const parsed = value ? Date.parse(value) : Number.MAX_SAFE_INTEGER; return Number.isFinite(parsed) ? parsed : Number.MAX_SAFE_INTEGER }
function initials(name?: string) { return (name || '?').trim().split(/\s+/).slice(-2).map(part => part[0]).join('').toUpperCase() }
function formatDateTime(value?: string | null, fallback = '—') { return value ? new Date(value).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' }) : fallback }
function stopDrag() { draggedId.value = ''; dropStatus.value = '' }
function dropOn(status: ManagedWorkItem['status']) { const item = items.value.find(candidate => candidate.id === draggedId.value); stopDrag(); if (item) void move(item, status) }
async function move(item: ManagedWorkItem, status: ManagedWorkItem['status']) {
  if (item.status === status) return
  const previous = { ...item }; item.status = status
  try {
    const endpoint = previous.version > 0 ? `/tenants/${props.tenantId}/managed-internal-work/${item.id}` : `/tenants/${props.tenantId}/internal-work/${item.id}`
    const body = previous.version > 0 ? { version: previous.version, status } : { status }
    const { data } = await api.patch(endpoint, body); Object.assign(item, data?.item || data); showSnack(`Đã chuyển sang ${columns.find(column => column.status === status)?.title || status}`, 'success')
  }
  catch (error) { Object.assign(item, previous); if (isAxiosError(error) && error.response?.status === 409) await load(); showSnack(apiError(error, 'Không lưu được trạng thái. Bảng đã được khôi phục.'), 'error') }
}
function openDetail(item: ManagedWorkItem) { selectedId.value = item.id; selectedVersion.value = item.version || 0; detailDialog.value = true }
function openCreate() { draft.value = emptyDraft(); createError.value = ''; clientRequestId.value = crypto.randomUUID(); createDialog.value = true }
async function createWork() {
  const validation = await createFormRef.value?.validate(); if (!validation?.valid || creating.value) return
  if (draft.value.reminderAt && !draft.value.dueAt) { createError.value = 'Cần chọn hạn hoàn thành trước khi đặt lịch nhắc.'; return }
  if (draft.value.deliveryGroupId && !selectedDeliveryGroup.value) { createError.value = 'Nhóm nội bộ không còn khả dụng. Chọn lại nơi gửi.'; return }
  if (draft.value.reminderChannelId && !options.value.reminder_channels.some(channel => channel.id === draft.value.reminderChannelId)) {
    createError.value = 'Kênh nhắc không còn khả dụng. Chọn lại kênh nhắc.'
    return
  }
  creating.value = true; createError.value = ''
  try {
    const body = new FormData()
    body.append('title', draft.value.title.trim())
    body.append('detail', draft.value.detail.trim())
    body.append('client_request_id', clientRequestId.value)
    draft.value.assigneeIds.forEach(id => body.append('assignee_ids', id))
    if (draft.value.deliveryGroupId) body.append('delivery_group_id', draft.value.deliveryGroupId)
    if (draft.value.reminderChannelId) body.append('reminder_channel_id', draft.value.reminderChannelId)
    if (draft.value.dueAt) body.append('due_at', new Date(draft.value.dueAt).toISOString())
    if (draft.value.reminderAt) body.append('reminder_at', new Date(draft.value.reminderAt).toISOString())
    if (draft.value.reminderEveryMinutes) body.append('reminder_every_minutes', String(draft.value.reminderEveryMinutes))
    draft.value.attachments.forEach(file => body.append('attachments', file))
    const deliveryName = selectedDeliveryGroup.value?.name
    await api.post(`/tenants/${props.tenantId}/managed-internal-work`, body); createDialog.value = false; showSnack(deliveryName ? `Đã tạo việc và sẽ gửi trong nhóm ${deliveryName}.` : 'Đã tạo việc và sẽ nhắn riêng người phụ trách.', 'success'); await load()
  } catch (error) { createError.value = apiError(error, 'Không tạo được việc.') } finally { creating.value = false }
}
function apiError(error: unknown, fallback: string) { if (!isAxiosError(error)) return fallback; const message = error.response?.data?.message || error.response?.data?.error; if (error.response?.status === 403) return 'Bạn không có quyền thực hiện thao tác này.'; if (error.response?.status === 409) return 'Việc vừa được người khác cập nhật. Vui lòng thử lại.'; return typeof message === 'string' && message ? message : fallback }
function showSnack(message: string, color: string) { snackText.value = message; snackColor.value = color; snack.value = true }
watch(() => props.tenantId, () => void load()); onMounted(() => void load())
defineExpose({ load, items, options, move, createWork, draft })
</script>

<style scoped>
.board-search { flex: 1 1 280px; max-width: 440px; }.board-filter { flex: 0 1 220px; }.managed-board { display: grid; grid-template-columns: repeat(3, minmax(260px, 1fr)); gap: 14px; align-items: start; }
.managed-column { min-height: 480px; padding: 14px; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); border-radius: 16px; background: rgba(var(--v-theme-on-surface), 0.035); }
.managed-column--over { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), 0.07); }.managed-cards { display: grid; align-content: start; gap: 10px; min-height: 400px; }
.managed-card { cursor: grab; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); box-shadow: 0 4px 14px rgba(20, 45, 36, 0.06); }.managed-card--overdue { border-left: 3px solid rgb(var(--v-theme-error)); }.managed-card--dragging { opacity: 0.45; }
.managed-detail { display: -webkit-box; overflow: hidden; -webkit-line-clamp: 2; -webkit-box-orient: vertical; }.status-dot { width: 9px; height: 9px; border-radius: 50%; background: #82908a; }.status-dot--in_progress { background: #e08b2d; }.status-dot--resolved { background: #21966d; }.empty-column { display: grid; min-height: 140px; place-items: center; }
@media (max-width: 960px) { .managed-board { grid-template-columns: 1fr; }.managed-column { min-height: 220px; }.managed-cards { min-height: 120px; } }
</style>
