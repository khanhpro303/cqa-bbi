<template>
  <section
    ref="rootRef"
    class="work-board"
    :style="boardHeight ? { '--board-height': `${boardHeight}px` } : undefined"
    :aria-label="isComplaint ? 'Bảng khiếu nại' : 'Bảng việc nội bộ'"
  >
    <div class="work-board-toolbar">
      <v-text-field v-model="search" :placeholder="searchLabel" prepend-inner-icon="mdi-magnify" clearable hide-details
        density="compact" variant="solo-filled" flat class="board-search" :aria-label="searchLabel" />
      <v-menu v-model="filterMenu" :close-on-content-click="false" location="bottom start">
        <template #activator="{ props: menuProps }">
          <v-btn v-bind="menuProps" variant="tonal" class="board-filter-button" aria-label="Bộ lọc" data-testid="managed-work-filters">
            <v-icon>mdi-filter-variant</v-icon><span class="board-label ml-2">Bộ lọc</span>
            <span v-if="activeFilterCount" class="board-filter-count">{{ activeFilterCount }}</span>
          </v-btn>
        </template>
        <v-card min-width="300" class="pa-3">
          <v-select v-model="scopeFilter" :items="availableScopes" label="Phạm vi" hide-details density="compact" class="mb-3" />
          <UserSelect v-model="assigneeFilter" :items="assigneeOptions" label="Người phụ trách" hide-details density="compact" clearable />
          <div class="d-flex justify-end mt-3">
            <v-btn variant="text" size="small" :disabled="!activeFilterCount" @click="assigneeFilter = ''; scopeFilter = 'all'">Bỏ lọc</v-btn>
          </div>
        </v-card>
      </v-menu>
      <v-btn :color="overdueOnly ? 'error' : undefined" :variant="overdueOnly ? 'flat' : 'tonal'" prepend-icon="mdi-alarm"
        class="board-overdue" :aria-pressed="overdueOnly ? 'true' : 'false'" data-testid="managed-work-overdue" @click="overdueOnly = !overdueOnly">
        Quá hạn<span v-if="overdueCount" class="ml-1 font-weight-bold">{{ overdueCount }}</span>
      </v-btn>
      <div class="board-summary">
        <span>{{ filteredItems.length }} {{ itemLabel }}</span>
        <v-progress-circular v-if="loading" indeterminate size="14" width="2" />
      </div>
      <v-spacer class="board-spacer" />
      <slot name="view-switch" />
      <v-btn v-if="options.can_create" color="primary" aria-label="Tạo việc" data-testid="managed-work-create" data-guide="work-create" class="board-create" @click="openCreate()">
        <v-icon>mdi-plus</v-icon><span class="board-label ml-2">Tạo việc</span>
      </v-btn>
    </div>
    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-2 flex-0-0">
      {{ loadError }}
      <template #append><v-btn size="small" variant="text" @click="load">Thử lại</v-btn></template>
    </v-alert>

    <div
      ref="canvasRef"
      class="work-board-canvas"
      :class="{ 'work-board-canvas--dragging': drag?.lifted }"
      data-testid="managed-work-board"
      @dragenter="onDragOver"
      @dragover="onDragOver"
      @drop="onDrop"
    >
      <section
        v-for="list in lists"
        :key="list.id"
        class="work-list"
        :class="{
          'work-list--collapsed': isCollapsed(list.id),
          'work-list--over': drag?.kind === 'card' && dropTarget?.listId === list.id,
          'work-list--lifted': drag?.kind === 'list' && drag.id === list.id && drag.lifted,
          'work-list--drop-before': listDropBefore === list.id,
        }"
        :data-list-id="list.id"
        :data-status="list.status"
        :style="{ '--list-color': boardColorHex(list.color) }"
        :aria-label="list.name"
      >
        <header
          class="work-list-header"
          :draggable="canEditLists && renamingId !== list.id"
          :class="{ 'work-list-header--draggable': canEditLists }"
          @dragstart="startListDrag($event, list)"
          @dragend="stopDrag"
        >
          <template v-if="isCollapsed(list.id)">
            <v-btn icon="mdi-arrow-expand-horizontal" size="x-small" variant="text" :aria-label="`Mở rộng cột ${list.name}`" @click="toggleCollapse(list.id)" />
            <span class="work-list-count">{{ visibleCards[list.id]?.length ?? 0 }}</span>
            <h2 class="work-list-vertical-title" @click="toggleCollapse(list.id)">{{ list.name }}</h2>
          </template>
          <template v-else>
            <div class="work-list-heading">
              <input
                v-if="renamingId === list.id"
                ref="renameInputRef"
                v-model="renameDraft"
                class="work-list-rename"
                maxlength="60"
                aria-label="Tên cột"
                @keydown.enter.prevent="commitRename(list)"
                @keydown.esc.prevent="renamingId = ''"
                @blur="commitRename(list)"
              >
              <h2 v-else class="work-list-title" :class="{ 'work-list-title--editable': canEditLists }" :title="canEditLists ? 'Bấm để đổi tên' : list.name"
                @click="startRename(list)">{{ list.name }}</h2>
              <div v-if="list.name !== columnStatusLabels[list.status]" class="work-list-status">{{ columnStatusLabels[list.status] }}</div>
            </div>
            <span class="work-list-count" :aria-label="`${visibleCards[list.id]?.length ?? 0} ${itemLabel}`">{{ visibleCards[list.id]?.length ?? 0 }}</span>
            <v-btn icon="mdi-arrow-collapse-horizontal" size="x-small" variant="text" class="work-list-action" :aria-label="`Thu gọn cột ${list.name}`"
              @click="toggleCollapse(list.id)" />
            <v-menu location="bottom end">
              <template #activator="{ props: menuProps }">
                <v-btn v-bind="menuProps" icon="mdi-dots-horizontal" size="x-small" variant="text" class="work-list-action" :aria-label="`Thao tác với cột ${list.name}`" />
              </template>
              <v-list density="compact" min-width="240">
                <v-list-item v-if="list.status === 'open' && options.can_create" prepend-icon="mdi-plus" @click="openCreate(list)">Thêm việc vào cột này</v-list-item>
                <template v-if="canEditLists">
                  <v-list-item prepend-icon="mdi-pencil-outline" @click="startRename(list)">Đổi tên cột</v-list-item>
                  <v-list-item prepend-icon="mdi-arrow-left" :disabled="lists[0]?.id === list.id" @click="shiftList(list, -1)">Chuyển cột sang trái</v-list-item>
                  <v-list-item prepend-icon="mdi-arrow-right" :disabled="lists.at(-1)?.id === list.id" @click="shiftList(list, 1)">Chuyển cột sang phải</v-list-item>
                  <v-divider />
                  <v-list-subheader>Màu cột</v-list-subheader>
                  <div class="work-color-grid px-4 pb-2">
                    <button v-for="color in boardColors" :key="color.value" type="button" class="work-color-swatch"
                      :class="{ 'work-color-swatch--active': list.color === color.value }" :style="{ background: color.hex }"
                      :title="color.title" :aria-label="`Màu ${color.title}`" @click="recolorList(list, color.value)" />
                  </div>
                  <v-divider />
                  <v-list-item prepend-icon="mdi-delete-outline" base-color="error" @click="askDeleteList(list)">Xóa cột</v-list-item>
                </template>
                <v-list-item v-else disabled prepend-icon="mdi-lock-outline">Chủ sở hữu hoặc quản trị viên sửa cột</v-list-item>
              </v-list>
            </v-menu>
          </template>
        </header>

        <div v-if="!isCollapsed(list.id)" class="work-list-cards" role="list" :aria-label="list.name" :data-list-cards="list.id">
          <template v-for="(item, index) in visibleCards[list.id]" :key="item.id">
            <div v-if="placeholderBefore(list.id, item.id)" class="work-card-placeholder" :style="{ blockSize: `${placeholderHeight}px` }" aria-hidden="true" />
            <div class="work-card-slot" :data-work-id="item.id" role="listitem">
              <InternalWorkBoardCard
                :item="item"
                :lists="lists"
                :list-id="list.id"
                :list-name="list.name"
                :overdue="isOverdue(item)"
                :lifted="drag?.kind === 'card' && drag.id === item.id && drag.lifted"
                :saving="Boolean(saving[item.id])"
                :can-move="canMoveCard"
                :show-due-date="!isComplaint || !!item.complaint_due_at"
                :can-move-up="index > 0"
                :can-move-down="index < (visibleCards[list.id]?.length ?? 0) - 1"
                :tenant-id="isComplaint ? undefined : tenantId"
                @open="openDetail(item)"
                @open-related="openRelated"
                @related-failed="showSnack($event, 'error')"
                @due-saved="dueSaved"
                @move-to="listId => moveToList(item, listId)"
                @move-up="shiftCard(item, list, -1)"
                @move-down="shiftCard(item, list, 1)"
                @dragstart="startCardDrag($event, item, list.id)"
                @dragend="stopDrag"
              />
            </div>
          </template>
          <div v-if="placeholderBefore(list.id, null)" class="work-card-placeholder" :style="{ blockSize: `${placeholderHeight}px` }" aria-hidden="true" />
          <div v-if="!visibleCards[list.id]?.length && !placeholderBefore(list.id, null)" class="work-list-empty">Chưa có {{ itemLabel }}</div>
        </div>
        <footer v-if="!isCollapsed(list.id) && list.status === 'open' && options.can_create" class="work-list-footer">
          <v-btn variant="text" prepend-icon="mdi-plus" class="work-list-add-card" block @click="openCreate(list)">Thêm việc</v-btn>
        </footer>
      </section>

      <section v-if="canEditLists" class="work-list-new" :class="{ 'work-list--drop-before': listDropBefore === 'end' }">
        <v-btn v-if="!newList.open" variant="tonal" prepend-icon="mdi-plus" block class="work-list-new-button" data-testid="board-add-list" @click="openNewList">Thêm cột</v-btn>
        <v-form v-else class="work-list-new-form" @submit.prevent="addList">
          <v-text-field v-model="newList.name" label="Tên cột" maxlength="60" density="compact" hide-details="auto" autofocus
            :error-messages="newList.error" data-testid="board-new-list-name" @keydown.esc="newList.open = false" />
          <v-select v-model="newList.status" :items="columnStatusOptions" :label="`Thẻ trong cột này là ${itemLabel}`" density="compact" hide-details class="mt-2" />
          <div class="work-color-grid mt-2">
            <button v-for="color in boardColors" :key="color.value" type="button" class="work-color-swatch"
              :class="{ 'work-color-swatch--active': newList.color === color.value }" :style="{ background: color.hex }"
              :title="color.title" :aria-label="`Màu ${color.title}`" @click="newList.color = color.value" />
          </div>
          <p class="work-list-new-hint">Kéo thẻ vào cột này sẽ chuyển {{ itemLabel }} sang “{{ columnStatusLabels[newList.status] }}”.</p>
          <div class="d-flex ga-2">
            <v-btn type="submit" color="primary" :loading="newList.saving" data-testid="board-new-list-save">Thêm cột</v-btn>
            <v-btn variant="text" @click="newList.open = false">Hủy</v-btn>
          </div>
        </v-form>
      </section>
    </div>

    <CaseDialog
      v-model="detailDialog"
      :tenant-id="tenantId"
      :case-id="selectedId"
      :case-kind="caseKind"
      :can-manage-assignees="false"
      :can-delete="canDelete"
      :can-open-source="canOpenSource"
      :managed-version="selectedVersion"
      :deleted-session-id="deletedSessionId"
      @saved="load"
      @deleted="caseDeleted"
      @open-session="emit('open-session', $event)"
      @open-conversation="emit('open-conversation', $event)"
      @open-related="openRelated"
    />
    <v-dialog v-model="createDialog" max-width="720" persistent>
      <v-card><v-card-title>Tạo việc nội bộ</v-card-title><v-card-text>
        <v-alert v-if="createTarget" type="info" variant="tonal" density="compact" class="mb-3">Việc mới sẽ nằm ở cột “{{ createTarget.name }}”.</v-alert>
        <v-alert v-if="createError" type="error" variant="tonal" density="compact" class="mb-3">{{ createError }}</v-alert>
        <v-form ref="createFormRef" @submit.prevent="createWork">
          <v-text-field v-model="draft.title" label="Tên việc" maxlength="200" :rules="requiredRules" autofocus />
          <v-textarea v-model="draft.detail" label="Kết quả cần bàn giao" maxlength="2000" rows="3" />
          <UserSelect v-model="draft.assigneeIds" :items="employeeOptions" label="Người phụ trách" multiple :rules="[(value: string[]) => value.length > 0 || 'Chọn ít nhất một người']" />
          <v-select v-model="draft.deliveryGroupId" :items="deliveryGroupOptions" item-title="title" item-value="value" label="Gửi qua" :hint="deliveryHint" persistent-hint />
          <ChannelSelect v-if="!draft.deliveryGroupId && assignmentChannelOptions.length > 1" v-model="draft.assignmentChannelId"
            :items="assignmentChannelOptions" label="Kênh giao việc" data-testid="managed-work-create-assignment-channel" />
          <ChannelSelect v-if="reminderChannelOptions.length > 1" v-model="draft.reminderChannelId" :items="reminderChannelOptions"
            label="Nhắc nhân viên qua" hint="Chọn một tài khoản để nhắc riêng từng người." persistent-hint data-testid="managed-work-create-reminder-channel" />
          <v-row><v-col cols="12" md="6"><v-text-field v-model="draft.dueAt" label="Hạn hoàn thành" type="datetime-local" :hide-details="options.can_suggest_due ? 'auto' : false" data-testid="managed-work-create-due" />
            <v-btn v-if="options.can_suggest_due && !draft.dueAt" variant="tonal" size="small" color="primary" prepend-icon="mdi-creation-outline" class="mt-2 mb-4" :loading="suggestingDue"
              :disabled="!draft.title.trim()" data-testid="managed-work-suggest-due" @click="suggestDue">{{ $t('iw_due_suggest') }}</v-btn>
            <p v-if="suggestionText" class="text-caption text-medium-emphasis mt-1 mb-4" role="status" data-testid="managed-work-suggestion">{{ suggestionText }}</p>
          </v-col><v-col cols="12" md="6"><v-text-field v-model="draft.reminderAt" label="Nhắc lúc" type="datetime-local" :disabled="!draft.dueAt" /></v-col></v-row>
          <v-select v-model="draft.reminderEveryMinutes" :items="recurrenceOptions" label="Lặp lại tới khi hoàn thành" :disabled="!draft.reminderAt" />
          <v-file-input v-model="draft.attachments" label="PDF hoặc ảnh JPG/PNG (tối đa 3 tệp, 5 MB mỗi tệp)" accept="application/pdf,image/jpeg,image/png" multiple show-size :rules="attachmentRules"
            hint="Ảnh trên 1 MB được gửi bằng liên kết thay vì gửi trực tiếp qua Zalo." persistent-hint />
        </v-form>
      </v-card-text><v-card-actions><v-spacer /><v-btn :disabled="creating" @click="createDialog = false">Hủy</v-btn><v-btn color="primary" :loading="creating" data-testid="managed-work-create-submit" @click="createWork">Tạo việc</v-btn></v-card-actions></v-card>
    </v-dialog>
    <v-dialog v-model="confirm.open" max-width="440">
      <v-card>
        <v-card-title class="text-wrap">{{ confirm.title }}</v-card-title>
        <v-card-text>{{ confirm.text }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="answerConfirm(false)">Không</v-btn>
          <v-btn color="error" variant="flat" data-testid="board-confirm" @click="answerConfirm(true)">{{ confirm.action }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <v-snackbar v-model="snack" :color="snackColor" timeout="3500">{{ snackText }}</v-snackbar>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { readJsonStorage, writeJsonStorage } from '../../utils/storage'
import ChannelSelect from '../channels/ChannelSelect.vue'
import UserSelect from '../users/UserSelect.vue'
import CaseDialog from './CaseDialog.vue'
import InternalWorkBoardCard from './InternalWorkBoardCard.vue'
import { dateTimeInputValue, inheritedReminderChannelLabel, isCaseOverdue, managedReminderChannelLabel, type CustomerCase, type ManagedReminderChannel } from './labels'
import {
  arrangeBoard, boardColorHex, boardColors, defaultBoardLists, normalizeBoardLists, normalizeRanks, pinCard, positionBetween,
  setCardRanks, statusLabels, statusOptions, type BoardList, type BoardRanks, type WorkStatus,
} from './internal-work-board'

export interface ManagedWorkItem {
  id: string; status: WorkStatus; title: string; detail?: string; receipt_code?: string; work_ref?: string; batch_id?: string
  creator_user_id?: string; assignee_id?: string; assignee_name?: string; due_at?: string | null; eta?: string | null; position?: number; version: number
  next_reminder_at?: string | null; attachment_count?: number; created_at?: string
  assignee_avatar?: string
  customer_name?: string; customer_code?: string
  complaint_due_at?: string | null
  due_source?: CustomerCase['due_source']; due_reason?: string; can_manage?: boolean; can_progress?: boolean
}
interface EmployeeOption { user_id: string; whitelist_id: string; name: string; avatar?: string; job_title?: string; department?: string }
interface DeliveryGroupOption { id: string; name: string }
interface WorkOptions { can_create: boolean; can_suggest_due?: boolean; employees: EmployeeOption[]; groups: DeliveryGroupOption[]; reminder_channels: ManagedReminderChannel[] }
// originBefore is where the card was, so a drop outside every list puts it back.
type DragState = { kind: 'card'; id: string; fromList: string; originBefore: string | null; height: number; lifted: boolean } | { kind: 'list'; id: string; lifted: boolean }
// beforeId is the card the dragged card goes above; null means the end of the list.
type CardDropTarget = { listId: string; beforeId: string | null }

const props = withDefaults(defineProps<{
  tenantId: string
  caseKind?: 'internal_work' | 'complaint'
  canMoveCards?: boolean
  canDelete?: boolean
  canOpenSource?: boolean
  deletedCaseId?: string
  deletedSessionId?: string
}>(), { caseKind: 'internal_work', canMoveCards: true, canOpenSource: true })
const emit = defineEmits<{
  'deleted': [id: string]
  'open-session': [id: string]
  'open-conversation': [item: CustomerCase]
}>()
const authStore = useAuthStore()
const { t } = useI18n()
const isComplaint = computed(() => props.caseKind === 'complaint')
const itemLabel = computed(() => isComplaint.value ? 'khiếu nại' : 'việc')
const searchLabel = computed(() => isComplaint.value ? t('cc_search') : 'Tìm việc, mã hoặc nhân viên')
const columnStatusOptions = computed(() => isComplaint.value
  ? statusOptions.map(option => ({ ...option, title: t(`cc_status_${option.value}`) }))
  : statusOptions)
const columnStatusLabels = computed(() => isComplaint.value
  ? Object.fromEntries(columnStatusOptions.value.map(option => [option.value, option.title]))
  : statusLabels)
const initialLists = () => defaultBoardLists.map(list => ({
  ...list, name: columnStatusLabels.value[list.status] ?? list.name,
}))
const boardBase = computed(() => `/tenants/${props.tenantId}/${isComplaint.value ? 'customer-cases/board' : 'internal-work-board'}`)
const items = ref<ManagedWorkItem[]>([])
const lists = ref<BoardList[]>(initialLists())
const ranks = ref<BoardRanks>({})
// Cards with a move on its way to the server; they cannot be moved again until it answers.
const saving = ref<Record<string, true>>({})
const canEditLists = ref(false)
const options = ref<WorkOptions>({ can_create: false, employees: [], groups: [], reminder_channels: [] })
const loading = ref(false), loadError = ref(''), search = ref(''), assigneeFilter = ref(''), scopeFilter = ref('all'), overdueOnly = ref(false)
const detailDialog = ref(false), selectedId = ref(''), selectedVersion = ref(0), createDialog = ref(false), creating = ref(false), createError = ref('')
const createTarget = ref<BoardList | null>(null)
const drag = ref<DragState | null>(null)
const dropTarget = ref<CardDropTarget | null>(null)
const listDropBefore = ref<string | null>(null)
const renamingId = ref(''), renameDraft = ref('')
const renameInputRef = ref<HTMLInputElement[] | HTMLInputElement | null>(null)
const newList = ref({ open: false, name: '', status: 'open' as WorkStatus, color: 'blue', saving: false, error: '' })
const confirm = ref({ open: false, title: '', text: '', action: 'Đồng ý' })
let confirmResolve: ((value: boolean) => void) | null = null
const rootRef = ref<HTMLElement | null>(null), canvasRef = ref<HTMLElement | null>(null)
const boardHeight = ref(0)
const createFormRef = ref<{ validate: () => Promise<{ valid: boolean }> } | null>(null)
const clientRequestId = ref(''), snack = ref(false), snackText = ref(''), snackColor = ref('success')
const emptyDraft = () => ({ title: '', detail: '', assigneeIds: [] as string[], deliveryGroupId: '', assignmentChannelId: '', reminderChannelId: '', dueAt: '', reminderAt: '', reminderEveryMinutes: 0, attachments: [] as File[] })
const draft = ref(emptyDraft())

const scopeOptions = [{ title: 'Tất cả được xem', value: 'all' }, { title: 'Việc của tôi', value: 'mine' }, { title: 'Tôi đã giao', value: 'created' }]
const availableScopes = computed(() => isComplaint.value
  ? [scopeOptions[0]!, { title: 'Khiếu nại của tôi', value: 'mine' }]
  : scopeOptions)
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
const employeeOptions = computed(() => options.value.employees.map(employee => ({ title: [employee.name, employee.job_title, employee.department].filter(Boolean).join(' · '), value: employee.user_id, name: employee.name, avatar: employee.avatar, detail: [employee.job_title, employee.department].filter(Boolean).join(' · ') })))
const deliveryGroupOptions = computed(() => [{ title: 'Nhắn riêng từng người', value: '' }, ...options.value.groups.map(group => ({ title: group.name, value: group.id }))])
const reminderChannelOptions = computed(() => [
  { title: inheritedReminderChannelLabel, value: '' },
  ...options.value.reminder_channels.map(channel => ({ title: managedReminderChannelLabel(channel), value: channel.id, channel_type: channel.channel_type })),
])
const assignmentChannelOptions = computed(() => [
  { title: 'Tự chọn theo liên kết nhân viên', value: '' },
  ...reminderChannelOptions.value.slice(1),
])
const selectedDeliveryGroup = computed(() => options.value.groups.find(group => group.id === draft.value.deliveryGroupId))
const deliveryHint = computed(() => selectedDeliveryGroup.value ? 'Đồng nghiệp sẽ tag người phụ trách và gửi tệp trực tiếp trong nhóm.' : 'Đồng nghiệp sẽ nhắn riêng và gửi tệp trực tiếp cho từng người.')
const assigneeOptions = computed(() => [...new Map(items.value.flatMap(item => {
  if (!item.assignee_id) return []
  const name = item.assignee_name || item.assignee_id
  return [[item.assignee_id, { title: name, value: item.assignee_id, name, avatar: item.assignee_avatar }] as const]
})).values()])

// Cards of every status the board has a list for; cancelled work only shows with a "cancelled" list.
const boardStatuses = computed(() => new Set(lists.value.map(list => list.status)))
const filteredItems = computed(() => {
  const searchValue = search.value?.trim() || ''
  const query = (isComplaint.value ? searchValue.replace(/^#\s*/, '') : searchValue).toLocaleLowerCase('vi')
  const currentUserId = authStore.user?.id || ''
  const searchText = (item: ManagedWorkItem) => {
    const fields = [item.title, item.detail, item.receipt_code, item.work_ref, item.assignee_name]
    if (isComplaint.value) fields.push(item.customer_name, item.customer_code)
    return fields.join(' ').toLocaleLowerCase('vi')
  }
  return items.value.filter(item => boardStatuses.value.has(item.status)
    && (!query || searchText(item).includes(query))
    && (!assigneeFilter.value || item.assignee_id === assigneeFilter.value)
    && (scopeFilter.value !== 'mine' || item.assignee_id === currentUserId)
    && (scopeFilter.value !== 'created' || item.creator_user_id === currentUserId)
    && (!overdueOnly.value || isOverdue(item)))
})
const filterMenu = ref(false)
const activeFilterCount = computed(() => Number(Boolean(assigneeFilter.value)) + Number(scopeFilter.value !== 'all'))
const overdueCount = computed(() => filteredItems.value.filter(isOverdue).length)
const arrangement = computed(() => arrangeBoard(items.value, lists.value, ranks.value))
const visibleCards = computed(() => {
  const visible = new Set(filteredItems.value.map(item => item.id))
  const cards: Record<string, ManagedWorkItem[]> = {}
  for (const list of lists.value) cards[list.id] = (arrangement.value.cards[list.id] ?? []).filter(item => visible.has(item.id))
  return cards
})
const serverLists = computed(() => lists.value.length > 0 && !lists.value.some(list => list.id.startsWith('default-')))

// Collapsed columns are a personal view setting.
const canMoveCard = computed(() => !isComplaint.value || (props.canMoveCards && serverLists.value))
const collapsedKey = computed(() => authStore.user?.id
  ? `cqa:${isComplaint.value ? 'complaint' : 'internal-work'}:collapsed:${props.tenantId}:${authStore.user.id}`
  : '')
const collapsed = ref<string[]>([])
watch(collapsedKey, key => {
  const saved = key ? readJsonStorage<unknown>(key) : null
  collapsed.value = Array.isArray(saved) ? saved.filter((id): id is string => typeof id === 'string') : []
}, { immediate: true })
function isCollapsed(id: string) { return collapsed.value.includes(id) }
function toggleCollapse(id: string) {
  collapsed.value = isCollapsed(id) ? collapsed.value.filter(other => other !== id) : [...collapsed.value, id]
  if (collapsedKey.value) writeJsonStorage(collapsedKey.value, collapsed.value)
}

let loadSeq = 0, loadedSeq = 0
async function load() {
  const seq = ++loadSeq; loading.value = true; loadError.value = ''
  try {
    const [listResponse, optionsResponse] = await Promise.all([
      api.get(isComplaint.value ? boardBase.value : `/tenants/${props.tenantId}/managed-internal-work`),
      isComplaint.value ? undefined : api.get(`/tenants/${props.tenantId}/managed-internal-work/options`),
    ])
    if (seq !== loadSeq) return
    const cards = isComplaint.value ? listResponse.data?.data : listResponse.data?.items
    items.value = Array.isArray(cards) ? cards : []
    const savedLists = normalizeBoardLists(listResponse.data?.lists)
    lists.value = savedLists.length ? savedLists : initialLists()
    ranks.value = normalizeRanks(listResponse.data?.placements)
    loadedSeq = seq
    canEditLists.value = savedLists.length > 0 && listResponse.data?.can_edit_lists === true
    if (optionsResponse) options.value = {
      can_create: Boolean(optionsResponse.data?.can_create),
      can_suggest_due: optionsResponse.data?.can_suggest_due === true,
      employees: Array.isArray(optionsResponse.data?.employees) ? optionsResponse.data.employees : [],
      groups: Array.isArray(optionsResponse.data?.groups) ? optionsResponse.data.groups : [],
      reminder_channels: Array.isArray(optionsResponse.data?.reminder_channels) ? optionsResponse.data.reminder_channels : [],
    }
  } catch (error) { if (seq === loadSeq) loadError.value = apiError(error, isComplaint.value ? 'Không tải được bảng khiếu nại.' : 'Không tải được bảng việc nội bộ.') }
  finally { if (seq === loadSeq) { loading.value = false; void nextTick(measure) } }
}
function isOverdue(item: ManagedWorkItem) {
  return isCaseOverdue(item, !isComplaint.value)
}

// ---- Fit the board inside the window: the page stops scrolling and lists scroll on their own.
function measure() {
  const root = rootRef.value
  if (!root || !root.offsetParent) return
  const top = root.getBoundingClientRect().top + window.scrollY
  const below = Math.max(0, document.documentElement.scrollHeight - (top + root.offsetHeight))
  // A short window still gets a usable board; the page scrolls only below this floor.
  const height = Math.max(240, Math.floor(window.innerHeight - top - Math.min(below, 48)))
  if (Math.abs(height - boardHeight.value) > 1) boardHeight.value = height
}
let measureFrame = 0
function scheduleMeasure() {
  cancelAnimationFrame(measureFrame)
  measureFrame = requestAnimationFrame(measure)
}
let resizeObserver: ResizeObserver | null = null

// ---- Drag and drop
let liftFrame = 0, scrollFrame = 0
const pointer = { x: 0, y: 0, cards: null as HTMLElement | null }
function startCardDrag(event: DragEvent, item: ManagedWorkItem, listId: string) {
  if (!event.dataTransfer) return
  event.stopPropagation()
  if (saving.value[item.id]) {
    event.preventDefault()
    return
  }
  event.dataTransfer.setData('application/x-cqa-internal-work', item.id)
  event.dataTransfer.effectAllowed = 'move'
  const height = event.currentTarget instanceof HTMLElement ? event.currentTarget.getBoundingClientRect().height : 72
  const nextId = nextVisibleId(listId, item.id)
  drag.value = { kind: 'card', id: item.id, fromList: listId, originBefore: nextId, height: Math.round(height) || 72, lifted: false }
  dropTarget.value = { listId, beforeId: nextId }
  lift(item.id)
}
function startListDrag(event: DragEvent, list: BoardList) {
  if (!canEditLists.value || !event.dataTransfer || renamingId.value === list.id) return
  event.dataTransfer.setData('application/x-cqa-board-list', list.id)
  event.dataTransfer.effectAllowed = 'move'
  drag.value = { kind: 'list', id: list.id, lifted: false }
  lift(list.id)
}
function lift(id: string) {
  // The browser captures its drag preview after dragstart, so hide the source one frame later.
  cancelAnimationFrame(liftFrame)
  liftFrame = requestAnimationFrame(() => {
    if (drag.value?.id === id) drag.value.lifted = true
    liftFrame = 0
  })
  cancelAnimationFrame(scrollFrame)
  scrollFrame = requestAnimationFrame(autoScroll)
}
function stopDrag() {
  cancelAnimationFrame(liftFrame)
  cancelAnimationFrame(scrollFrame)
  liftFrame = scrollFrame = 0
  drag.value = null
  dropTarget.value = null
  listDropBefore.value = null
  pointer.cards = null
}
// Scrolls the board sideways, and a list up or down, while a dragged item nears an edge.
function autoScroll() {
  const canvas = canvasRef.value
  if (!drag.value || !canvas) return
  const edge = 72, maxStep = 22
  const rect = canvas.getBoundingClientRect()
  const step = (distance: number) => Math.ceil(maxStep * (1 - Math.max(0, distance) / edge))
  if (pointer.x && pointer.x < rect.left + edge) canvas.scrollLeft -= step(pointer.x - rect.left)
  else if (pointer.x && pointer.x > rect.right - edge) canvas.scrollLeft += step(rect.right - pointer.x)
  const cards = pointer.cards
  if (cards && drag.value.kind === 'card') {
    const box = cards.getBoundingClientRect()
    if (pointer.y < box.top + 48) cards.scrollTop -= step(pointer.y - box.top) / 2
    else if (pointer.y > box.bottom - 48) cards.scrollTop += step(box.bottom - pointer.y) / 2
  }
  scrollFrame = requestAnimationFrame(autoScroll)
}
function onDragOver(event: DragEvent) {
  if (!drag.value) return
  event.preventDefault()
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
  pointer.x = event.clientX
  pointer.y = event.clientY
  if (drag.value.kind === 'list') {
    listDropBefore.value = listDropTargetAt(event.clientX)
    return
  }
  const over = listUnder(event)
  pointer.cards = over ? listElement(over)?.querySelector<HTMLElement>('[data-list-cards]') ?? null : null
  const next = cardDropTarget(over, event.clientY)
  if (dropTarget.value?.listId !== next?.listId || dropTarget.value?.beforeId !== next?.beforeId) dropTarget.value = next
}
function listElement(listId: string) {
  return [...(canvasRef.value?.querySelectorAll<HTMLElement>('.work-list[data-list-id]') ?? [])].find(column => column.dataset.listId === listId)
}
// The list under the pointer: the column it is on, else the column within half
// the gap of it. Outside every list (past the last column, or on "Thêm cột") a
// drop does nothing.
function listUnder(event: DragEvent): string | null {
  const column = event.target instanceof Element ? event.target.closest<HTMLElement>('.work-list[data-list-id]') : null
  if (column) return column.dataset.listId!
  for (const other of canvasRef.value?.querySelectorAll<HTMLElement>('.work-list[data-list-id]') ?? []) {
    const rect = other.getBoundingClientRect()
    if (event.clientX >= rect.left - 6 && event.clientX <= rect.right + 6) return other.dataset.listId!
  }
  return null
}
function cardDropTarget(listId: string | null, clientY: number): CardDropTarget | null {
  if (drag.value?.kind !== 'card') return null
  // Outside the lists the placeholder goes back to where the card was.
  if (!listId) return { listId: drag.value.fromList, beforeId: drag.value.originBefore }
  return { listId, beforeId: isCollapsed(listId) ? null : cardDropBefore(listId, clientY) }
}
function cardDropBefore(listId: string, clientY: number): string | null {
  const container = [...(canvasRef.value?.querySelectorAll<HTMLElement>('[data-list-cards]') ?? [])].find(element => element.dataset.listCards === listId)
  if (!container || drag.value?.kind !== 'card') return null
  const draggedId = drag.value.id
  // Only a rendered placeholder moves the cards below it.
  const current = drag.value.lifted && dropTarget.value?.listId === listId ? dropTarget.value.beforeId : undefined
  // Cards under the placeholder sit lower by its height; measure them as if it were gone.
  const space = drag.value.height + 8
  let shifted = false
  for (const slot of container.querySelectorAll<HTMLElement>('[data-work-id]')) {
    const id = slot.dataset.workId!
    if (id === draggedId) continue
    if (current === id) shifted = true
    const rect = slot.getBoundingClientRect()
    if (clientY < rect.top + rect.height / 2 - (shifted ? space : 0)) return id
  }
  return null
}
function listDropTargetAt(clientX: number): string | null {
  const draggedId = drag.value?.id
  const columns = [...(canvasRef.value?.querySelectorAll<HTMLElement>('.work-list[data-list-id]') ?? [])].filter(column => column.dataset.listId !== draggedId)
  for (const column of columns) {
    const rect = column.getBoundingClientRect()
    if (clientX < rect.left + rect.width / 2) return column.dataset.listId!
  }
  return 'end'
}
function nextVisibleId(listId: string, id: string) {
  const cards = visibleCards.value[listId] ?? []
  const index = cards.findIndex(card => card.id === id)
  return index >= 0 ? cards[index + 1]?.id ?? null : null
}
const placeholderHeight = computed(() => drag.value?.kind === 'card' ? drag.value.height : 72)
function placeholderBefore(listId: string, beforeId: string | null) {
  return drag.value?.kind === 'card' && drag.value.lifted && dropTarget.value?.listId === listId && dropTarget.value.beforeId === beforeId
}
function onDrop(event: DragEvent) {
  const current = drag.value
  if (!current) return
  event.preventDefault()
  if (current.kind === 'list') {
    const before = listDropBefore.value
    stopDrag()
    if (before) void reorderLists(current.id, before === 'end' ? null : before)
    return
  }
  // Hit-test the drop itself: the last dragover may have been over another list.
  const over = listUnder(event)
  const target = !over ? null : dropTarget.value?.listId === over ? dropTarget.value : cardDropTarget(over, event.clientY)
  stopDrag()
  const item = items.value.find(candidate => candidate.id === current.id)
  const list = target && lists.value.find(candidate => candidate.id === target.listId)
  if (!item || !list || !target) return
  void placeCard(item, list, target.beforeId)
}

// ---- Card moves
/**
 * Puts a card above beforeId (null: at the end) of a list. A list of another
 * status changes the work's status in the same request, so the status and the
 * card's place are saved together or not at all.
 */
async function placeCard(item: ManagedWorkItem, list: BoardList, beforeId: string | null) {
  if (!canMoveCard.value || saving.value[item.id]) return
  const cards = (visibleCards.value[list.id] ?? []).filter(card => card.id !== item.id)
  const index = beforeId ? cards.findIndex(card => card.id === beforeId) : cards.length
  // The card it was dropped above left the list meanwhile: do not guess another place.
  if (index < 0) {
    showSnack('Bảng vừa thay đổi. Hãy kéo lại thẻ.', 'error')
    return
  }
  const prev = cards[index - 1], next = cards[index]
  const fromList = arrangement.value.listOf[item.id]
  if (fromList === list.id) {
    const own = visibleCards.value[list.id] ?? []
    const at = own.findIndex(card => card.id === item.id)
    if (at >= 0 && own[at - 1]?.id === prev?.id && own[at + 1]?.id === next?.id) return
  }
  if (list.status === 'cancelled' && item.status !== 'cancelled') {
    const yes = isComplaint.value
      ? await ask('Đóng khiếu nại này?', `“${item.title}” sẽ chuyển sang ${columnStatusLabels.value.cancelled}.`, 'Đóng khiếu nại')
      : await ask('Hủy việc này?', `“${item.title}” sẽ chuyển sang Đã hủy và bot ngừng nhắc việc này.`, 'Hủy việc')
    if (!yes) return
  }
  saving.value = { ...saving.value, [item.id]: true }
  try {
    // Without saved lists the board only changes status.
    if (!serverLists.value) {
      if (item.status !== list.status) await move(item, list.status, list.name)
      return
    }
    await saveCardMove(item, list, prev, next)
  } finally {
    const rest = { ...saving.value }
    delete rest[item.id]
    saving.value = rest
  }
}
async function saveCardMove(item: ManagedWorkItem, list: BoardList, prev?: ManagedWorkItem, next?: ManagedWorkItem) {
  const keys = arrangement.value.keyOf
  const previousItem = { ...item }, previousRanks = ranks.value[item.id]
  const loadedBefore = loadedSeq
  ranks.value = pinCard(ranks.value, item.id, list.id, positionBetween(prev && keys[prev.id], next && keys[next.id]))
  item.status = list.status
  try {
    const { data } = await api.put(`${boardBase.value}/cards/${item.id}`, {
      list_id: list.id, before_id: next?.id ?? '', from_status: previousItem.status, version: isComplaint.value ? 0 : previousItem.version,
    })
    if (previousItem.status !== list.status) showSnack(`Đã chuyển sang ${list.name}`, 'success')
    // A reload finished while saving may already show later changes by
    // others; read the board again rather than put this answer over it.
    if (loadedSeq !== loadedBefore || data?.renumbered) {
      await load()
      return
    }
    if (data?.item) {
      Object.assign(item, data.item)
      if (isComplaint.value) item.complaint_due_at = data.item.complaint_due_at ?? null
    }
    ranks.value = setCardRanks(ranks.value, item.id, data?.ranks)
  } catch (error) {
    // Roll back only what this move changed; a newer load already shows the server's state.
    if (loadedSeq === loadedBefore) {
      Object.assign(item, previousItem)
      const rest = { ...ranks.value }
      if (previousRanks) rest[item.id] = previousRanks
      else delete rest[item.id]
      ranks.value = rest
    }
    if (isAxiosError(error) && error.response?.status === 409) await load()
    showSnack(apiError(error, 'Không lưu được thẻ. Bảng đã được khôi phục.'), 'error')
  }
}
function moveToList(item: ManagedWorkItem, listId: string) {
  const list = lists.value.find(candidate => candidate.id === listId)
  if (list) void placeCard(item, list, null)
}
function shiftCard(item: ManagedWorkItem, list: BoardList, delta: -1 | 1) {
  const cards = visibleCards.value[list.id] ?? []
  const index = cards.findIndex(card => card.id === item.id)
  if (index < 0) return
  const before = delta < 0 ? cards[index - 1]?.id : cards[index + 2]?.id ?? null
  if (before === undefined) return
  void placeCard(item, list, before)
}
/** Changes only the work's status, through its usual versioned update. Returns whether it was saved. */
async function move(item: ManagedWorkItem, status: WorkStatus, listName = statusLabels[status]) {
  if (item.status === status) return true
  const previous = { ...item }; item.status = status
  try {
    const endpoint = previous.version > 0 ? `/tenants/${props.tenantId}/managed-internal-work/${item.id}` : `/tenants/${props.tenantId}/internal-work/${item.id}`
    const body = previous.version > 0 ? { version: previous.version, status } : { status }
    const { data } = await api.patch(endpoint, body); Object.assign(item, data?.item || data)
    showSnack(`Đã chuyển sang ${listName}`, 'success')
    return true
  } catch (error) {
    Object.assign(item, previous)
    if (isAxiosError(error) && error.response?.status === 409) await load()
    showSnack(apiError(error, 'Không lưu được trạng thái. Bảng đã được khôi phục.'), 'error')
    return false
  }
}

// ---- List changes (owners and admins)
const listsBase = () => `${boardBase.value}/lists`
function startRename(list: BoardList) {
  if (!canEditLists.value) return
  renamingId.value = list.id
  renameDraft.value = list.name
  void nextTick(() => {
    const input = Array.isArray(renameInputRef.value) ? renameInputRef.value[0] : renameInputRef.value
    input?.focus(); input?.select()
  })
}
async function commitRename(list: BoardList) {
  if (renamingId.value !== list.id) return
  renamingId.value = ''
  const name = renameDraft.value.trim().replace(/\s+/g, ' ')
  if (!name || name === list.name) return
  await saveList(list, { name })
}
function recolorList(list: BoardList, color: string) {
  if (list.color !== color) void saveList(list, { color })
}
async function saveList(list: BoardList, changes: { name?: string; color?: string }) {
  const previous = { ...list }
  Object.assign(list, changes)
  try {
    const { data } = await api.patch(`${listsBase()}/${list.id}`, changes)
    const [saved] = normalizeBoardLists([data?.list])
    if (saved) Object.assign(list, saved)
  } catch (error) {
    Object.assign(list, previous)
    showSnack(apiError(error, 'Không lưu được cột.'), 'error')
  }
}
async function reorderLists(id: string, beforeId: string | null) {
  const order = lists.value.filter(list => list.id !== id)
  const moving = lists.value.find(list => list.id === id)
  if (!moving) return
  const index = beforeId ? order.findIndex(list => list.id === beforeId) : order.length
  order.splice(index < 0 ? order.length : index, 0, moving)
  if (order.every((list, i) => list.id === lists.value[i]?.id)) return
  const previous = lists.value
  lists.value = order
  try {
    const { data } = await api.put(`${listsBase()}/order`, { list_ids: order.map(list => list.id) })
    const saved = normalizeBoardLists(data?.lists)
    if (saved.length) lists.value = saved
  } catch (error) {
    lists.value = previous
    if (isAxiosError(error) && error.response?.status === 409) await load()
    showSnack(apiError(error, 'Không lưu được thứ tự cột.'), 'error')
  }
}
function shiftList(list: BoardList, delta: -1 | 1) {
  const index = lists.value.findIndex(candidate => candidate.id === list.id)
  const target = index + delta
  if (index < 0 || target < 0 || target >= lists.value.length) return
  void reorderLists(list.id, delta < 0 ? lists.value[target]!.id : lists.value[target + 1]?.id ?? null)
}
function openNewList() {
  newList.value = { open: true, name: '', status: 'open', color: boardColors[(lists.value.length + 1) % boardColors.length]!.value, saving: false, error: '' }
  void nextTick(() => canvasRef.value?.scrollTo({ left: canvasRef.value.scrollWidth, behavior: 'smooth' }))
}
async function addList() {
  const name = newList.value.name.trim().replace(/\s+/g, ' ')
  if (!name) { newList.value.error = 'Nhập tên cột'; return }
  newList.value.saving = true; newList.value.error = ''
  try {
    const { data } = await api.post(listsBase(), { name, status: newList.value.status, color: newList.value.color })
    const [saved] = normalizeBoardLists([data?.list])
    if (saved) lists.value = [...lists.value, saved]
    newList.value.open = false
    showSnack(`Đã thêm cột ${name}`, 'success')
  } catch (error) {
    newList.value.error = apiError(error, 'Không thêm được cột.')
  } finally { newList.value.saving = false }
}
async function askDeleteList(list: BoardList) {
  const fallback = lists.value.find(other => other.id !== list.id && other.status === list.status)
  const where = fallback
    ? `Các thẻ trong cột sẽ về cột “${fallback.name}”.`
    : isComplaint.value ? 'Các khiếu nại đã đóng sẽ không còn hiện trên bảng.' : 'Các việc đã hủy sẽ không còn hiện trên bảng.'
  const statusHint = isComplaint.value ? 'Khiếu nại và trạng thái của khiếu nại vẫn giữ nguyên.' : 'Việc và trạng thái của việc không thay đổi.'
  if (!(await ask(`Xóa cột “${list.name}”?`, `${where} ${statusHint}`, 'Xóa cột'))) return
  try {
    await api.delete(`${listsBase()}/${list.id}`)
    lists.value = lists.value.filter(other => other.id !== list.id)
    showSnack(`Đã xóa cột ${list.name}`, 'success')
  } catch (error) {
    showSnack(apiError(error, 'Không xóa được cột.'), 'error')
  }
  await load()
}

// ---- Dialogs
function ask(title: string, text: string, action: string) {
  confirmResolve?.(false)
  confirm.value = { open: true, title, text, action }
  return new Promise<boolean>(resolve => { confirmResolve = resolve })
}
function answerConfirm(value: boolean) {
  confirm.value.open = false
  confirmResolve?.(value)
  confirmResolve = null
}
watch(() => confirm.value.open, open => { if (!open && confirmResolve) answerConfirm(false) })
function removeDeletedCase(id: string) {
  if (selectedId.value === id) {
    detailDialog.value = false
    selectedId.value = ''
    selectedVersion.value = 0
  }
  items.value = items.value.filter(item => item.id !== id)
  delete ranks.value[id]
  void load()
}

function dueSaved() {
  showSnack(t('cc_saved'), 'success')
  void load()
}
function caseDeleted(id: string) {
  removeDeletedCase(id)
  showSnack(t(isComplaint.value ? 'cc_deleted' : 'iw_deleted'), 'success')
  emit('deleted', id)
}

watch(() => props.deletedCaseId, id => {
  if (id) removeDeletedCase(id)
})

function openDetail(item: ManagedWorkItem) { selectedId.value = item.id; selectedVersion.value = item.version || 0; detailDialog.value = true }
/** Work linked from another one may be off the board: closed, or in a list that is gone. */
function openRelated(work: CustomerCase) {
  selectedId.value = work.id
  selectedVersion.value = items.value.find(item => item.id === work.id)?.version || 0
  detailDialog.value = true
}
/** The due time AI proposed for the work being typed; it stops being a proposal once the person changes it. */
const suggestion = ref<{ input: string; level: string; reason: string } | null>(null)
const suggestingDue = ref(false)
const suggestionInUse = computed(() => Boolean(suggestion.value) && suggestion.value!.input === draft.value.dueAt)
const suggestionText = computed(() => {
  if (!suggestion.value || !suggestionInUse.value) return ''
  if (!suggestion.value.input) return t('iw_due_suggest_none')
  return suggestion.value.reason ? t('iw_due_ai_reason', { reason: suggestion.value.reason }) : t('iw_due_ai_hint')
})
async function suggestDue() {
  if (suggestingDue.value) return
  const request = clientRequestId.value
  suggestingDue.value = true; createError.value = ''
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/managed-internal-work/suggest-due`, { title: draft.value.title.trim(), detail: draft.value.detail.trim() })
    // The form was closed, or the person typed a time meanwhile.
    if (request !== clientRequestId.value || draft.value.dueAt) return
    suggestion.value = { input: dateTimeInputValue(data.due_at), level: String(data.due_level || ''), reason: String(data.due_reason || '') }
    draft.value.dueAt = suggestion.value.input
    if (draft.value.dueAt && !draft.value.reminderAt) draft.value.reminderAt = dateTimeInputValue(data.remind_at)
  } catch (error) {
    if (request === clientRequestId.value) createError.value = apiError(error, t('iw_due_suggest_failed'))
  } finally { suggestingDue.value = false }
}
function openCreate(list?: BoardList) {
  draft.value = emptyDraft(); suggestion.value = null; createError.value = ''; clientRequestId.value = crypto.randomUUID()
  createTarget.value = list && serverLists.value && list.status === 'open' ? list : null
  createDialog.value = true
}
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
    if (!draft.value.deliveryGroupId && draft.value.assignmentChannelId) body.append('assignment_channel_id', draft.value.assignmentChannelId)
    if (draft.value.reminderChannelId) body.append('reminder_channel_id', draft.value.reminderChannelId)
    if (draft.value.dueAt) body.append('due_at', new Date(draft.value.dueAt).toISOString())
    if (draft.value.dueAt && suggestion.value && suggestionInUse.value) {
      body.append('due_source', 'ai')
      body.append('due_level', suggestion.value.level)
      body.append('due_reason', suggestion.value.reason)
    }
    if (draft.value.reminderAt) body.append('reminder_at', new Date(draft.value.reminderAt).toISOString())
    if (draft.value.reminderEveryMinutes) body.append('reminder_every_minutes', String(draft.value.reminderEveryMinutes))
    draft.value.attachments.forEach(file => body.append('attachments', file))
    const deliveryName = selectedDeliveryGroup.value?.name
    // New work goes to the end of the list it was added from, in the same request.
    if (createTarget.value) body.append('board_list_id', createTarget.value.id)
    await api.post(`/tenants/${props.tenantId}/managed-internal-work`, body); createDialog.value = false
    showSnack(deliveryName ? `Đã tạo việc và sẽ gửi trong nhóm ${deliveryName}.` : 'Đã tạo việc và sẽ nhắn riêng người phụ trách.', 'success')
    await load()
  } catch (error) {
    createError.value = apiError(error, 'Không tạo được việc.')
    if (isAxiosError(error) && error.response?.data?.error === 'board_stale' && createTarget.value) {
      // The list was deleted or changed meanwhile; nothing was created.
      createTarget.value = null
      createError.value = 'Cột vừa bị xóa hoặc thay đổi nên chưa tạo việc. Bấm Tạo việc lần nữa để tạo ở cột Cần làm đầu tiên.'
      void load()
    }
  } finally { creating.value = false }
}
function apiError(error: unknown, fallback: string) { if (!isAxiosError(error)) return fallback; const message = error.response?.data?.message || error.response?.data?.error; if (error.response?.status === 403) return 'Bạn không có quyền thực hiện thao tác này.'; if (error.response?.status === 409 && !error.response?.data?.message) return 'Việc vừa được người khác cập nhật. Vui lòng thử lại.'; return typeof message === 'string' && message ? message : fallback }
function showSnack(message: string, color: string) { snackText.value = message; snackColor.value = color; snack.value = true }

watch(() => props.tenantId, () => {
  stopDrag()
  items.value = []
  ranks.value = {}
  saving.value = {}
  void load()
})
onMounted(() => {
  void load()
  window.addEventListener('resize', scheduleMeasure)
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(scheduleMeasure)
    resizeObserver.observe(document.body)
    if (rootRef.value) resizeObserver.observe(rootRef.value)
  }
  scheduleMeasure()
})
onBeforeUnmount(() => {
  stopDrag()
  cancelAnimationFrame(measureFrame)
  window.removeEventListener('resize', scheduleMeasure)
  resizeObserver?.disconnect()
})
defineExpose({ load, items, lists, ranks, options, move, placeCard, reorderLists, createWork, draft, search })
</script>

<style scoped>
.work-board {
  display: flex;
  flex-direction: column;
  gap: 10px;
  block-size: var(--board-height, auto);
  min-block-size: 240px;
}
.work-board-toolbar {
  display: flex;
  flex: none;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.board-search { flex: 1 1 220px; max-width: 340px; }
.board-filter-button { flex: none; text-transform: none; letter-spacing: 0; }
.board-filter-count {
  display: inline-grid;
  place-items: center;
  min-inline-size: 18px;
  block-size: 18px;
  margin-inline-start: 6px;
  padding-inline: 5px;
  border-radius: 999px;
  font-size: 0.6875rem;
  font-weight: 700;
  color: rgb(var(--v-theme-on-primary));
  background: rgb(var(--v-theme-primary));
}
.board-overdue { flex: none; text-transform: none; letter-spacing: 0; }
.board-summary {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.62);
  white-space: nowrap;
}
.board-spacer { min-inline-size: 0; }

/* The canvas scrolls sideways; each list scrolls its own cards. */
.work-board-canvas {
  display: flex;
  flex: 1 1 auto;
  align-items: flex-start;
  gap: 12px;
  min-block-size: 0;
  padding: 12px;
  overflow-x: auto;
  overflow-y: hidden;
  border-radius: 14px;
  background:
    radial-gradient(circle at 0 0, rgba(var(--v-theme-primary), 0.035), transparent 40%),
    rgba(var(--v-theme-on-surface), 0.035);
  overscroll-behavior-x: contain;
}

.work-list {
  position: relative;
  display: flex;
  flex: 0 0 288px;
  flex-direction: column;
  max-block-size: 100%;
  min-block-size: 0;
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  box-shadow: inset 0 3px 0 var(--list-color), 0 0 0 2px transparent, 0 1px 2px rgba(9, 30, 66, 0.1);
  transition: box-shadow 120ms ease, background-color 120ms ease;
}
.work-list--over { box-shadow: inset 0 3px 0 var(--list-color), 0 0 0 2px var(--list-color), 0 6px 16px rgba(9, 30, 66, 0.12); }
.work-list--lifted { opacity: 0.35; }
.work-list--drop-before::before {
  content: '';
  position: absolute;
  inset-block: 0;
  inset-inline-start: -8px;
  inline-size: 4px;
  border-radius: 4px;
  background: rgb(var(--v-theme-primary));
}
.work-list--collapsed {
  flex-basis: 48px;
  align-self: stretch;
  max-block-size: 100%;
}

.work-list-header {
  display: flex;
  flex: none;
  align-items: flex-start;
  gap: 4px;
  padding: 12px 8px 8px 12px;
  border-radius: 12px 12px 0 0;
  background: color-mix(in srgb, var(--list-color) 9%, transparent);
}
.work-list-header--draggable { cursor: grab; }
.work-list--collapsed .work-list-header {
  flex: 1;
  flex-direction: column;
  align-items: center;
  padding: 10px 4px;
  border-radius: 12px;
  cursor: pointer;
}
.work-list-heading { flex: 1; min-inline-size: 0; padding-block: 3px; }
.work-list-title {
  margin: 0;
  overflow: hidden;
  font-size: 0.9375rem;
  font-weight: 700;
  line-height: 1.3;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.work-list-title--editable { cursor: text; border-radius: 4px; }
.work-list-title--editable:hover { background: rgba(var(--v-theme-on-surface), 0.06); }
.work-list-rename {
  inline-size: 100%;
  padding: 2px 6px;
  margin: -3px 0;
  font: inherit;
  font-size: 0.9375rem;
  font-weight: 700;
  color: inherit;
  border: 2px solid rgb(var(--v-theme-primary));
  border-radius: 6px;
  background: rgb(var(--v-theme-surface));
  outline: none;
}
.work-list-status {
  margin-top: 2px;
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.58);
}
.work-list-count {
  flex: none;
  min-inline-size: 24px;
  margin-top: 3px;
  padding: 0 7px;
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 700;
  line-height: 22px;
  text-align: center;
  color: var(--list-color);
  background: color-mix(in srgb, var(--list-color) 16%, transparent);
}
.work-list-action { flex: none; color: rgba(var(--v-theme-on-surface), 0.6); }
.work-list-vertical-title {
  margin: 4px 0 0;
  overflow: hidden;
  font-size: 0.875rem;
  font-weight: 700;
  white-space: nowrap;
  text-overflow: ellipsis;
  writing-mode: vertical-rl;
}

.work-list-cards {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: 8px;
  min-block-size: 56px;
  padding: 8px 8px 10px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.work-card-slot { flex: none; }
.work-board-canvas--dragging .work-card-slot :deep(.work-card) { pointer-events: none; }
.work-card-placeholder {
  flex: none;
  border: 2px dashed color-mix(in srgb, var(--list-color) 55%, transparent);
  border-radius: 10px;
  background: color-mix(in srgb, var(--list-color) 8%, transparent);
}
.work-list-empty {
  display: grid;
  min-block-size: 56px;
  place-items: center;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.5);
  border: 1px dashed rgba(var(--v-border-color), 0.24);
  border-radius: 10px;
}
.work-list-footer { flex: none; padding: 0 8px 8px; }
.work-list-add-card { justify-content: flex-start; color: rgba(var(--v-theme-on-surface), 0.7); text-transform: none; letter-spacing: 0; }

.work-list-new {
  position: relative;
  flex: 0 0 288px;
}
.work-list-new-button { justify-content: flex-start; min-block-size: 44px; text-transform: none; letter-spacing: 0; }
.work-list-new-form {
  padding: 12px;
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 1px 2px rgba(9, 30, 66, 0.1);
}
.work-list-new-hint { margin: 8px 0; font-size: 0.75rem; color: rgba(var(--v-theme-on-surface), 0.62); }
.work-color-grid { display: grid; grid-template-columns: repeat(5, 28px); gap: 6px; }
.work-color-swatch {
  inline-size: 28px;
  block-size: 20px;
  border: 0;
  border-radius: 5px;
  cursor: pointer;
}
.work-color-swatch--active { outline: 2px solid rgb(var(--v-theme-on-surface)); outline-offset: 2px; }
.work-color-swatch:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }

.board-create { text-transform: none; letter-spacing: 0; }
@media (max-width: 600px) {
  .board-search { flex: 1 1 100%; max-width: none; }
  .board-label, .board-summary, .board-spacer { display: none; }
  .board-filter-button, .board-create { min-inline-size: 0; padding-inline: 12px; }
  .board-filter-count { margin-inline-start: 4px; }
  .work-board-canvas { padding: 8px; scroll-snap-type: x mandatory; }
  .work-list:not(.work-list--collapsed), .work-list-new { flex-basis: min(84vw, 300px); }
  .work-list, .work-list-new { scroll-snap-align: start; }
}
</style>
