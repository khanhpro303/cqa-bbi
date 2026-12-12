<template>
  <section class="managed-work" aria-label="Bảng việc nội bộ">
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
    <div class="managed-board" :class="{ 'managed-board--dragging': activeDrag?.lifted }" data-testid="managed-work-board">
      <section
        v-for="column in columns"
        :key="column.status"
        class="managed-column"
        :class="{ 'managed-column--over': dropTarget?.status === column.status && activeDrag?.status !== column.status }"
        :data-status="column.status"
        @dragenter="dragOver($event, column.status)"
        @dragover="dragOver($event, column.status)"
        @dragleave="leaveColumn($event, column.status)"
        @drop="dropOn($event, column.status)"
      >
        <header class="managed-column-header">
          <v-icon class="managed-column-icon" size="17">{{ column.icon }}</v-icon>
          <h2 class="text-subtitle-2 font-weight-bold">{{ column.title }}</h2>
          <v-chip class="ml-auto" size="x-small" variant="tonal">{{ visibleCards[column.status].length }}</v-chip>
        </header>
        <div class="managed-cards" role="list" :aria-label="column.title">
          <div
            v-for="(item, index) in visibleCards[column.status]"
            :key="item.id"
            :data-work-id="item.id"
            class="managed-card-slot"
            :class="{
              'managed-card-slot--before': dropTarget?.anchorId === item.id && !dropTarget.after,
              'managed-card-slot--after': dropTarget?.anchorId === item.id && dropTarget.after,
            }"
            role="listitem"
          >
            <article
              tabindex="0"
              draggable="true"
              class="managed-card"
              :class="{ 'managed-card--overdue': isOverdue(item), 'managed-card--lifted': activeDrag?.id === item.id && activeDrag.lifted }"
              :aria-label="`${item.title}, ${item.assignee_name || 'chưa giao'}, ${column.title}`"
              :data-testid="`managed-work-${item.id}`"
              @click="openDetail(item)"
              @keydown.enter.self.prevent="openDetail(item)"
              @keydown.space.self.prevent="openDetail(item)"
              @dragstart="startDrag($event, item.id, column.status)"
              @dragend="stopDrag"
            >
              <div class="managed-card-top">
                <code class="managed-card-ref text-truncate" :title="item.receipt_code || item.work_ref">#{{ item.receipt_code || item.work_ref || item.id.slice(0, 8) }}</code>
                <v-chip v-if="item.batch_id" size="x-small" color="deep-purple" variant="tonal">Cùng đợt</v-chip>
                <span v-if="item.attachment_count" class="managed-attachments text-caption text-medium-emphasis">
                  <v-icon size="14">mdi-paperclip</v-icon> {{ item.attachment_count }} tệp
                </span>
                <v-menu>
                  <template #activator="{ props: menuProps }">
                    <v-btn v-bind="menuProps" class="managed-card-menu" icon="mdi-dots-horizontal" size="x-small" variant="text"
                      :ripple="false" aria-label="Thao tác với thẻ" @click.stop />
                  </template>
                  <v-list density="compact">
                    <v-list-item v-for="target in columns" :key="target.status" :disabled="target.status === item.status" @click="move(item, target.status)">{{ target.title }}</v-list-item>
                    <v-divider />
                    <v-list-item prepend-icon="mdi-arrow-up" :disabled="index === 0"
                      @click="reorderCard(column.status, item.id, visibleCards[column.status][index - 1]?.id, false)">Lên một vị trí</v-list-item>
                    <v-list-item prepend-icon="mdi-arrow-down" :disabled="index === visibleCards[column.status].length - 1"
                      @click="reorderCard(column.status, item.id, visibleCards[column.status][index + 1]?.id, true)">Xuống một vị trí</v-list-item>
                  </v-list>
                </v-menu>
              </div>
              <div class="managed-card-summary">
                <h3 class="managed-card-title" :title="item.title">{{ item.title }}</h3>
                <p v-if="item.detail" class="managed-detail text-caption text-medium-emphasis" :title="item.detail">{{ item.detail }}</p>
              </div>
              <footer class="managed-card-footer">
                <div class="managed-card-assignment text-caption">
                  <v-avatar size="26" color="teal-lighten-4"><span class="text-caption font-weight-bold">{{ initials(item.assignee_name) }}</span></v-avatar>
                  <span class="text-truncate" :title="item.assignee_name">{{ item.assignee_name || 'Chưa giao' }}</span>
                  <span class="managed-card-due" :class="{ 'text-error font-weight-bold': isOverdue(item) }">
                    <v-icon size="13">mdi-clock-outline</v-icon> {{ formatDateTime(item.due_at, 'Chưa có hạn') }}
                  </span>
                </div>
                <div v-if="item.eta || (item.next_reminder_at && isActive(item.status))" class="managed-card-schedule text-caption text-medium-emphasis">
                  <div v-if="item.eta">Dự kiến xong {{ formatDateTime(item.eta) }}</div>
                  <div v-if="item.next_reminder_at && isActive(item.status)">Nhắc {{ formatDateTime(item.next_reminder_at) }}</div>
                </div>
              </footer>
            </article>
          </div>
          <div v-if="!visibleCards[column.status].length" class="empty-column text-caption text-medium-emphasis">Chưa có việc</div>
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
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { readJsonStorage, writeJsonStorage } from '../../utils/storage'
import CaseDialog from './CaseDialog.vue'
import { inheritedReminderChannelLabel, managedReminderChannelLabel, type ManagedReminderChannel } from './labels'

export interface ManagedWorkItem {
  id: string; status: 'open' | 'in_progress' | 'resolved' | 'cancelled'; title: string; detail?: string; receipt_code?: string; work_ref?: string; batch_id?: string
  creator_user_id?: string; assignee_id?: string; assignee_name?: string; due_at?: string | null; eta?: string | null; position?: number; version: number; next_reminder_at?: string | null; attachment_count?: number
}
interface EmployeeOption { user_id: string; whitelist_id: string; name: string; job_title?: string; department?: string }
interface DeliveryGroupOption { id: string; name: string }
interface WorkOptions { can_create: boolean; employees: EmployeeOption[]; groups: DeliveryGroupOption[]; reminder_channels: ManagedReminderChannel[] }
type BoardStatus = Exclude<ManagedWorkItem['status'], 'cancelled'>
type BoardOrder = Partial<Record<BoardStatus, string[]>>
type DropTarget = { status: BoardStatus; anchorId?: string; after?: boolean }
const props = defineProps<{ tenantId: string }>()
const authStore = useAuthStore()
const items = ref<ManagedWorkItem[]>([])
const options = ref<WorkOptions>({ can_create: false, employees: [], groups: [], reminder_channels: [] })
const loading = ref(false), loadError = ref(''), search = ref(''), assigneeFilter = ref(''), scopeFilter = ref('all'), overdueOnly = ref(false)
const detailDialog = ref(false), selectedId = ref(''), selectedVersion = ref(0), createDialog = ref(false), creating = ref(false), createError = ref('')
const activeDrag = ref<{ id: string; status: BoardStatus; lifted: boolean } | null>(null)
const dropTarget = ref<DropTarget | null>(null)
const boardOrder = ref<BoardOrder>({})
let liftFrame = 0
const createFormRef = ref<{ validate: () => Promise<{ valid: boolean }> } | null>(null)
const clientRequestId = ref(''), snack = ref(false), snackText = ref(''), snackColor = ref('success')
const emptyDraft = () => ({ title: '', detail: '', assigneeIds: [] as string[], deliveryGroupId: '', reminderChannelId: '', dueAt: '', reminderAt: '', reminderEveryMinutes: 0, attachments: [] as File[] })
const draft = ref(emptyDraft())
const columns = [
  { status: 'open', title: 'Cần làm', icon: 'mdi-clipboard-list-outline' },
  { status: 'in_progress', title: 'Đang làm', icon: 'mdi-progress-clock' },
  { status: 'resolved', title: 'Đã xong', icon: 'mdi-check-circle-outline' },
] as const
const orderStorageKey = computed(() => {
  const userId = authStore.user?.id
  return userId ? `cqa:internal-work:order:${props.tenantId}:${userId}` : ''
})
watch(orderStorageKey, key => {
  stopDrag()
  const saved = key ? readJsonStorage<Partial<Record<BoardStatus, unknown>>>(key) : null
  const order: BoardOrder = {}
  for (const { status } of columns) {
    const ids = saved?.[status]
    if (Array.isArray(ids)) order[status] = ids.filter(id => typeof id === 'string')
  }
  boardOrder.value = order
}, { immediate: true })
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
const orderedCards = computed(() => {
  const grouped: Record<BoardStatus, ManagedWorkItem[]> = { open: [], in_progress: [], resolved: [] }
  for (const item of items.value) {
    if (item.status !== 'cancelled') grouped[item.status].push(item)
  }
  for (const { status } of columns) {
    const cards = grouped[status].sort((a, b) => (a.position || 0) - (b.position || 0) || dateNumber(a.due_at) - dateNumber(b.due_at))
    const ranks = new Map(boardOrder.value[status]?.map((id, index) => [id, index]))
    const ranked = cards.filter(card => ranks.has(card.id)).sort((a, b) => ranks.get(a.id)! - ranks.get(b.id)!)
    // Keep new cards in their default slots, while restoring the order of previously arranged cards.
    let index = 0
    grouped[status] = cards.map(card => ranks.has(card.id) ? ranked[index++]! : card)
  }
  return grouped
})
const visibleCards = computed(() => {
  const visible = new Set(filteredItems.value.map(item => item.id))
  const { open, in_progress, resolved } = orderedCards.value
  return {
    open: open.filter(item => visible.has(item.id)),
    in_progress: in_progress.filter(item => visible.has(item.id)),
    resolved: resolved.filter(item => visible.has(item.id)),
  }
})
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
function isActive(status: string) { return status === 'open' || status === 'in_progress' }
function isOverdue(item: ManagedWorkItem) { return isActive(item.status) && Boolean(item.due_at) && dateNumber(item.due_at) < Date.now() }
function dateNumber(value?: string | null) { const parsed = value ? Date.parse(value) : Number.MAX_SAFE_INTEGER; return Number.isFinite(parsed) ? parsed : Number.MAX_SAFE_INTEGER }
function initials(name?: string) { return (name || '?').trim().split(/\s+/).slice(-2).map(part => part[0]).join('').toUpperCase() }
function formatDateTime(value?: string | null, fallback = '—') { return value ? new Date(value).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' }) : fallback }
function startDrag(event: DragEvent, id: string, status: BoardStatus) {
  if (!event.dataTransfer) return
  event.dataTransfer.setData('application/x-cqa-internal-work', id)
  event.dataTransfer.effectAllowed = 'move'
  activeDrag.value = { id, status, lifted: false }
  // The browser captures its preview after dragstart. Keep the source mounted for dragend.
  liftFrame = requestAnimationFrame(() => {
    if (activeDrag.value?.id === id) activeDrag.value.lifted = true
    liftFrame = 0
  })
}
function stopDrag() {
  cancelAnimationFrame(liftFrame)
  liftFrame = 0
  activeDrag.value = null
  dropTarget.value = null
}
function getDropTarget(event: DragEvent, status: BoardStatus): DropTarget {
  if (activeDrag.value?.status !== status || !(event.target instanceof Element)) return { status }
  const list = event.target.closest('.managed-cards')
  const slot = event.target.closest('.managed-card-slot')
    || Array.from(list?.children ?? []).find(child => event.clientY < child.getBoundingClientRect().bottom)
    || list?.lastElementChild
  if (!(slot instanceof HTMLElement) || !slot.dataset.workId || slot.dataset.workId === activeDrag.value.id) return { status }
  const rect = slot.getBoundingClientRect()
  return { status, anchorId: slot.dataset.workId, after: event.clientY > rect.top + rect.height / 2 }
}
function dragOver(event: DragEvent, status: BoardStatus) {
  if (!activeDrag.value) return
  event.preventDefault()
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
  const target = getDropTarget(event, status)
  const previous = dropTarget.value
  if (previous?.status !== target.status || previous.anchorId !== target.anchorId || previous.after !== target.after) {
    dropTarget.value = target
  }
}
function leaveColumn(event: DragEvent, status: BoardStatus) {
  if (dropTarget.value?.status !== status) return
  if (event.currentTarget instanceof Element && event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return
  dropTarget.value = null
}
function dropOn(event: DragEvent, status: BoardStatus) {
  if (!activeDrag.value) return
  event.preventDefault()
  const id = activeDrag.value.id
  const target = getDropTarget(event, status)
  const item = items.value.find(candidate => candidate.id === id)
  stopDrag()
  if (!item) return
  if (item.status !== status) {
    void move(item, status)
    return
  }
  reorderCard(status, id, target.anchorId, Boolean(target.after))
}
function reorderCard(status: BoardStatus, id: string, anchorId: string | undefined, after: boolean) {
  if (!anchorId || id === anchorId) return
  const visibleIds = visibleCards.value[status].map(card => card.id)
  const visibleIndex = visibleIds.indexOf(id)
  const visibleAnchor = visibleIds.indexOf(anchorId)
  const visibleInsertion = visibleAnchor + (after ? 1 : 0)
  if (visibleIndex < 0 || visibleAnchor < 0 || visibleInsertion === visibleIndex || visibleInsertion === visibleIndex + 1) return
  const ids = orderedCards.value[status].map(card => card.id)
  const oldIndex = ids.indexOf(id)
  ids.splice(oldIndex, 1)
  const anchorIndex = ids.indexOf(anchorId)
  const newIndex = anchorIndex + (after ? 1 : 0)
  ids.splice(newIndex, 0, id)
  boardOrder.value[status] = ids
  if (orderStorageKey.value) writeJsonStorage(orderStorageKey.value, boardOrder.value)
}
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
watch(() => props.tenantId, () => {
  stopDrag()
  items.value = []
  void load()
})
onMounted(() => void load())
onBeforeUnmount(stopDrag)
defineExpose({ load, items, options, move, createWork, draft })
</script>

<style scoped>
.managed-work {
  container: managed-work / inline-size;
}
.board-search { flex: 1 1 280px; max-width: 440px; }
.board-filter { flex: 0 1 220px; }

.managed-board {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 12px;
}
.managed-column {
  --column-accent: var(--v-theme-on-surface);
  display: flex;
  flex-direction: column;
  min-inline-size: 0;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 16px;
  background: rgba(var(--v-theme-on-surface), 0.035);
}
.managed-column[data-status="in_progress"] { --column-accent: var(--v-theme-warning); }
.managed-column[data-status="resolved"] { --column-accent: var(--v-theme-success); }
.managed-column--over {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.06);
}
.managed-column-header {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.managed-column-header h2 { margin: 0; }
.managed-column-icon {
  box-sizing: content-box;
  padding: 6px;
  border-radius: 8px;
  color: rgb(var(--column-accent));
  background: rgba(var(--column-accent), 0.12);
}
.managed-cards {
  flex: 1;
  min-block-size: 0;
  max-block-size: min(29rem, 58dvh);
  overflow-y: auto;
  scrollbar-gutter: stable;
  padding: 8px 4px 0 8px;
}
.managed-card-slot {
  position: relative;
  padding-bottom: 10px;
}
.managed-card-slot--before::before,
.managed-card-slot--after::after {
  content: '';
  position: absolute;
  z-index: 1;
  inset-inline: 4px;
  height: 3px;
  border-radius: 3px;
  background: rgb(var(--v-theme-primary));
  pointer-events: none;
}
.managed-card-slot--before::before { top: -6px; }
.managed-card-slot--after::after { bottom: 4px; }

.managed-card {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr) auto;
  gap: 8px;
  block-size: 14rem;
  padding: 12px;
  color: rgb(var(--v-theme-on-surface));
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 12px;
  box-shadow: 0 1px 3px rgba(var(--v-theme-on-surface), 0.06);
  cursor: grab;
}
.managed-card:hover { box-shadow: 0 2px 8px rgba(var(--v-theme-on-surface), 0.12); }
.managed-card:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}
.managed-card--overdue { border-inline-start: 3px solid rgb(var(--v-theme-error)); }
.managed-board--dragging .managed-card { pointer-events: none; }
.managed-card--lifted { visibility: hidden; }

.managed-card-top,
.managed-card-assignment {
  display: flex;
  align-items: center;
  min-inline-size: 0;
  gap: 6px;
}
.managed-card-ref {
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.72);
}
.managed-attachments {
  flex: none;
  white-space: nowrap;
}
.managed-card-menu {
  flex: none;
  margin-inline-start: auto;
}
.managed-card-summary {
  min-inline-size: 0;
  overflow: hidden;
}
.managed-card-title,
.managed-detail {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
  overflow-wrap: anywhere;
}
.managed-card-title {
  margin: 0;
  font-size: 0.9375rem;
  font-weight: 700;
  line-height: 1.28;
}
.managed-detail {
  margin: 4px 0 0;
  line-height: 1.4;
}
.managed-card-footer {
  min-inline-size: 0;
  padding-top: 8px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.managed-card-assignment > :first-child { flex: none; }
.managed-card-due {
  flex: none;
  margin-inline-start: auto;
  white-space: nowrap;
}
.managed-card-schedule {
  margin-top: 2px;
  line-height: 1.4;
}
.empty-column {
  display: grid;
  min-block-size: 6rem;
  place-items: center;
}

@container managed-work (min-width: 51rem) {
  .managed-board { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .managed-column { block-size: clamp(23rem, calc(100dvh - 17rem), 48rem); }
  .managed-cards { max-block-size: none; }
}
</style>
