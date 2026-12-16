<template>
  <div data-testid="browser-tasks-panel">
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" data-testid="browser-tasks-error">
      {{ error }}
      <template #append>
        <v-btn size="small" variant="text" @click="refresh">Thử lại</v-btn>
      </template>
    </v-alert>
    <v-alert v-if="unavailable" type="info" variant="tonal" class="mb-3" data-testid="browser-tasks-disabled">
      Tác vụ trình duyệt chưa được bật cho workspace này. Hãy cấu hình agent và kết nối Browser MCP trước khi sử dụng.
    </v-alert>

    <v-card class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2">
        <div class="flex-grow-1">
          <div class="text-subtitle-1 font-weight-bold">Tác vụ trình duyệt</div>
          <div class="text-body-2 text-medium-emphasis">
            Theo dõi tác vụ của Native và Langflow, duyệt thao tác nhạy cảm và xử lý trường hợp cần kiểm tra thủ công.
          </div>
        </div>
        <v-btn variant="outlined" prepend-icon="mdi-cog-outline" data-testid="browser-config-agent" @click="configDialog = true">
          Cấu hình agent
        </v-btn>
        <v-btn v-if="canEdit && !unavailable" color="primary" prepend-icon="mdi-plus" data-testid="browser-task-create-open" @click="createDialog = true">
          Tạo tác vụ
        </v-btn>
      </div>
    </v-card>

    <v-card>
      <v-progress-linear v-if="loading" indeterminate color="primary" />
      <div v-if="!loading && tasks.length === 0" class="pa-8 text-center text-medium-emphasis" data-testid="browser-tasks-empty">
        Chưa có tác vụ trình duyệt.
      </div>
      <v-table v-else density="comfortable" hover>
        <thead>
          <tr>
            <th>Mục tiêu</th>
            <th>Agent</th>
            <th>Runtime</th>
            <th>Trạng thái</th>
            <th>Cập nhật</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="task in tasks"
            :key="task.id"
            :data-testid="`browser-task-${task.id}`"
          >
            <td class="py-3">
              <v-btn
                variant="text"
                class="task-select px-0"
                :data-testid="`browser-task-open-${task.id}`"
                @click="selectTask(task.id)"
              >
                <span class="font-weight-medium task-goal">{{ task.goal }}</span>
              </v-btn>
              <div class="text-caption text-medium-emphasis">{{ task.entry_url }}</div>
            </td>
            <td>{{ agentName(task.agent_id) }}</td>
            <td><v-chip size="x-small" variant="tonal">{{ runtimeLabel(task.runtime) }}</v-chip></td>
            <td><v-chip size="small" variant="tonal" :color="statusMeta(task.status).color">{{ statusMeta(task.status).label }}</v-chip></td>
            <td class="text-no-wrap">{{ formatTime(task.updated_at) }}</td>
          </tr>
        </tbody>
      </v-table>
    </v-card>

    <v-dialog v-model="detailDialog" max-width="920" scrollable>
      <v-card v-if="selected">
        <v-card-title class="d-flex align-center ga-2">
          <span class="text-truncate flex-grow-1">{{ selected.goal || 'Chi tiết tác vụ' }}</span>
          <v-chip size="small" variant="tonal" :color="statusMeta(selected.status).color">{{ statusMeta(selected.status).label }}</v-chip>
        </v-card-title>
        <v-card-text>
          <v-alert v-if="selected.error_code" type="warning" variant="tonal" density="compact" class="mb-3">
            {{ errorLabel(selected.error_code) }}
          </v-alert>
          <div class="d-flex flex-wrap ga-4 text-body-2 mb-4">
            <span><strong>Agent</strong> {{ agentName(selected.agent_id) }}</span>
            <span><strong>Runtime</strong> {{ runtimeLabel(selected.runtime) }}</span>
            <span><strong>Token</strong> {{ selected.tokens || 0 }}</span>
            <span><strong>Bước</strong> {{ selected.position || 0 }}</span>
          </div>
          <v-progress-linear :model-value="progressPercent" color="primary" height="8" rounded class="mb-4" />

          <v-alert v-if="selected.status === 'waiting_for_human' && selected.approval" type="warning" variant="tonal" class="mb-4" data-testid="browser-approval">
            <div class="font-weight-bold mb-1">Đang chờ duyệt thao tác</div>
            <div v-if="approvalStepGoal" class="text-body-2 mb-1"><strong>Bước</strong> {{ approvalStepGoal }}</div>
            <div class="text-body-2 mb-2">{{ selected.approval.tool }} tại {{ selected.approval.url }}</div>
            <div v-if="selected.approval.target_labels?.length" class="text-body-2 mb-2">
              <strong>Đối tượng</strong> {{ selected.approval.target_labels.join(', ') }}
            </div>
            <div v-if="selected.approval.requested_at" class="text-caption text-medium-emphasis mb-2">
              Yêu cầu lúc {{ formatTime(selected.approval.requested_at) }}
            </div>
            <pre class="arguments">{{ prettyJSON(selected.approval.arguments) }}</pre>
            <div v-if="canEdit" class="d-flex ga-2 mt-3">
              <v-btn color="primary" size="small" data-testid="browser-approve" :loading="acting" @click="decide('approve')">Duyệt và chạy</v-btn>
              <v-btn color="error" variant="outlined" size="small" data-testid="browser-reject" :disabled="acting" @click="decide('reject')">Từ chối</v-btn>
            </div>
          </v-alert>

          <v-alert v-if="selected.status === 'needs_review'" type="warning" variant="tonal" class="mb-4" data-testid="browser-needs-review">
            Tác vụ có hành động chưa thể xác minh. Hãy kiểm tra hệ thống đích trước khi xác nhận đã rà soát.
            <v-textarea v-if="canEdit" v-model="reviewNote" label="Ghi chú kiểm tra" rows="2" class="mt-3" maxlength="160" counter="160" />
            <v-btn
              v-if="canEdit"
              class="mt-3"
              size="small"
              color="warning"
              variant="flat"
              data-testid="browser-review-acknowledge"
              :loading="acting"
              :disabled="!reviewNote.trim()"
              @click="acknowledgeReview"
            >
              Xác nhận đã kiểm tra
            </v-btn>
          </v-alert>

          <div class="text-subtitle-2 mb-2">Tiến độ</div>
          <v-list density="compact" class="mb-4">
            <v-list-item v-for="step in selected.steps || []" :key="`${step.revision}-${step.position}`">
              <template #prepend><v-icon :color="stepColor(step.status)" size="small">{{ stepIcon(step.status) }}</v-icon></template>
              <v-list-item-title>{{ stepGoal(step) }}</v-list-item-title>
              <v-list-item-subtitle>Lần thử {{ step.attempts || 0 }} · {{ step.tool_calls || 0 }} lần gọi trình duyệt</v-list-item-subtitle>
              <pre v-if="stepData(step) !== undefined" class="arguments mt-2" data-testid="browser-step-data">{{ prettyJSON(stepData(step)) }}</pre>
            </v-list-item>
          </v-list>

          <div class="text-subtitle-2 mb-2">Nhật ký</div>
          <v-list density="compact">
            <v-list-item v-for="log in logs" :key="log.id">
              <v-list-item-title>{{ logLabel(log.kind) }}</v-list-item-title>
              <v-list-item-subtitle>{{ log.detail || '—' }} · {{ formatTime(log.created_at) }}</v-list-item-subtitle>
            </v-list-item>
            <v-list-item v-if="logs.length === 0" title="Chưa có nhật ký." />
          </v-list>
        </v-card-text>
        <v-card-actions>
          <v-btn v-if="selected.agent_id" variant="text" @click="$emit('open-agent', selected.agent_id)">Mở cấu hình agent</v-btn>
          <v-spacer />
          <v-btn variant="text" @click="detailDialog = false">Đóng</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="createDialog" max-width="640">
      <v-card>
        <v-card-title>Tạo tác vụ trình duyệt</v-card-title>
        <v-card-text>
          <v-select v-model="draft.agent_id" :items="agentItems" label="Agent" data-testid="browser-create-agent" />
          <v-select v-model="draft.entry_url" :items="entryItems" label="Trang bắt đầu" :disabled="!draft.agent_id" data-testid="browser-create-entry" />
          <v-textarea v-model="draft.goal" label="Mục tiêu" rows="4" counter="4000" data-testid="browser-create-goal" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="createDialog = false">Hủy</v-btn>
          <v-btn color="primary" :loading="creating" :disabled="!validDraft" data-testid="browser-create-submit" @click="createTask">Bắt đầu</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="configDialog" max-width="560">
      <v-card>
        <v-card-title>Chọn agent cần cấu hình</v-card-title>
        <v-card-text>
          <v-select v-model="configAgentID" :items="allAgentItems" label="Agent" data-testid="browser-config-agent-select" />
          <v-alert type="info" variant="tonal" density="compact">
            Agent chưa được cấp website vẫn xuất hiện tại đây để người quản lý có thể mở và cấu hình.
          </v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="configDialog = false">Hủy</v-btn>
          <v-btn color="primary" :disabled="!configAgentID" data-testid="browser-config-agent-open" @click="openSelectedAgent">Mở agent</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import api from '../../api'
import type { Agent } from './types'

interface BrowserTask {
  id: string
  agent_id: string
  runtime: string
  goal: string
  status: string
  entry_url?: string
  error_code?: string
  created_at?: string
  updated_at?: string
}

interface BrowserStep {
  revision: number
  position: number
  status: string
  attempts?: number
  tool_calls?: number
  definition?: { goal?: string } | string
  evidence?: { data?: unknown } | string
}

interface BrowserApproval {
  id: string
  tool: string
  url: string
  arguments: unknown
  requested_at?: string
  target_labels?: string[]
}

interface BrowserTaskDetail extends BrowserTask {
  revision?: number
  position?: number
  tokens?: number
  steps?: BrowserStep[]
  approval?: BrowserApproval
}

interface BrowserLog {
  id: number | string
  kind: string
  detail?: string
  created_at?: string
}

interface AgentEntry {
  agent_id: string
  entries: string[]
}

const props = defineProps<{ tenantId: string, agents: Agent[], canEdit: boolean }>()
const emit = defineEmits<{
  (event: 'open-agent', id: string): void
  (event: 'notify', text: string, color?: string): void
}>()

const tasks = ref<BrowserTask[]>([])
const configuredAgents = ref<AgentEntry[]>([])
const selected = ref<BrowserTaskDetail | null>(null)
const logs = ref<BrowserLog[]>([])
const loading = ref(false)
const acting = ref(false)
const creating = ref(false)
const error = ref('')
const detailDialog = ref(false)
const createDialog = ref(false)
const configDialog = ref(false)
const configAgentID = ref('')
const unavailable = ref(false)
const reviewNote = ref('')
const draft = reactive({ agent_id: '', entry_url: '', goal: '' })
let stopped = false
let pollTimer: number | undefined
let requestVersion = 0
let detailVersion = 0

const activeStatuses = new Set(['queued', 'running', 'waiting_for_human'])
const eligibleAgentIDs = computed(() => new Set(configuredAgents.value.map(row => row.agent_id)))
const agentItems = computed(() => props.agents
  .filter(agent => eligibleAgentIDs.value.has(agent.id))
  .map(agent => ({ title: `${agent.name} · ${runtimeLabel(agent.runtime)}`, value: agent.id })))
const allAgentItems = computed(() => props.agents.map(agent => ({
  title: `${agent.name} · ${runtimeLabel(agent.runtime)}${eligibleAgentIDs.value.has(agent.id) ? ' · Đã cấp website' : ' · Chưa cấp website'}`,
  value: agent.id,
})))
const entryItems = computed(() => configuredAgents.value.find(row => row.agent_id === draft.agent_id)?.entries || [])
const validDraft = computed(() => props.canEdit && !unavailable.value && !!draft.agent_id && !!draft.entry_url && !!draft.goal.trim() && draft.goal.trim().length <= 4000)
const progressPercent = computed(() => {
  const steps = selected.value?.steps || []
  if (!steps.length) return selected.value?.status === 'succeeded' ? 100 : 0
  const done = steps.filter(step => step.status === 'succeeded' || step.status === 'superseded').length
  return Math.round(done * 100 / steps.length)
})
const approvalStepGoal = computed(() => {
  const task = selected.value
  if (!task) return ''
  const step = (task.steps || []).find(row => row.revision === task.revision && row.position === task.position)
  return step ? stepGoal(step) : ''
})

watch(() => draft.agent_id, () => {
  if (!entryItems.value.includes(draft.entry_url)) draft.entry_url = entryItems.value[0] || ''
})

function baseURL(): string {
  return `/tenants/${props.tenantId}/browser-tasks`
}

function runtimeLabel(runtime: string): string {
  return runtime === 'native' ? 'Native' : 'Langflow'
}

function agentName(id: string): string {
  return props.agents.find(agent => agent.id === id)?.name || id
}

function statusMeta(status: string): { label: string, color: string } {
  return ({
    queued: { label: 'Đang xếp hàng', color: 'info' },
    running: { label: 'Đang chạy', color: 'primary' },
    waiting_for_human: { label: 'Chờ duyệt', color: 'warning' },
    succeeded: { label: 'Hoàn thành', color: 'success' },
    failed: { label: 'Thất bại', color: 'error' },
    needs_review: { label: 'Cần kiểm tra', color: 'warning' },
    reviewed: { label: 'Đã kiểm tra', color: 'grey' },
  } as Record<string, { label: string, color: string }>)[status] || { label: status, color: 'grey' }
}

function stepIcon(status: string): string {
  return status === 'succeeded' ? 'mdi-check-circle' : status === 'failed' ? 'mdi-alert-circle' : 'mdi-circle-outline'
}

function stepColor(status: string): string {
  return status === 'succeeded' ? 'success' : status === 'failed' ? 'error' : 'grey'
}

function stepGoal(step: BrowserStep): string {
  if (typeof step.definition === 'object') return step.definition?.goal || `Bước ${step.position}`
  if (typeof step.definition === 'string') {
    try { return JSON.parse(step.definition)?.goal || `Bước ${step.position}` } catch { return `Bước ${step.position}` }
  }
  return `Bước ${step.position}`
}

function logLabel(kind: string): string {
  return ({
    created: 'Đã tạo tác vụ', planned: 'Đã lập kế hoạch', tool: 'Đã gọi trình duyệt',
    approval_requested: 'Đang chờ duyệt', approval_approved: 'Đã duyệt', approval_rejected: 'Đã từ chối',
    approved_action_started: 'Bắt đầu thao tác đã duyệt', approved_action_completed: 'Hoàn tất thao tác đã duyệt',
    checkpoint: 'Đã lưu tiến độ', succeeded: 'Tác vụ hoàn thành', failed: 'Tác vụ thất bại',
    needs_review: 'Cần kiểm tra thủ công', review_acknowledged: 'Đã xác nhận kiểm tra',
  } as Record<string, string>)[kind] || kind
}

function errorLabel(code: string): string {
  return ({
    runner_busy: 'Browser MCP đang xử lý tối đa số tác vụ cùng lúc. Tác vụ sẽ tự chạy lại khi có chỗ trống.',
    parked_capacity: 'Số phiên đang chờ người duyệt đã đạt giới hạn. Hãy xử lý các yêu cầu chờ duyệt trước.',
  } as Record<string, string>)[code] || `Mã lỗi ${code}`
}

function stepData(step: BrowserStep): unknown {
  if (typeof step.evidence === 'object') return step.evidence?.data
  if (typeof step.evidence === 'string') {
    try { return JSON.parse(step.evidence)?.data } catch { return undefined }
  }
  return undefined
}

function prettyJSON(value: unknown): string {
  try { return JSON.stringify(value, null, 2) } catch { return String(value ?? '') }
}

function formatTime(value?: string): string {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : new Intl.DateTimeFormat('vi-VN', { dateStyle: 'short', timeStyle: 'short' }).format(date)
}

function responseStatus(cause: unknown): number | undefined {
  return (cause as { response?: { status?: number } })?.response?.status
}

async function loadList(silent = false) {
  const version = ++requestVersion
  if (!silent) loading.value = true
  try {
    const { data } = await api.get(baseURL())
    if (version !== requestVersion || stopped) return
    tasks.value = Array.isArray(data.tasks) ? data.tasks : []
    configuredAgents.value = Array.isArray(data.agents) ? data.agents : []
    if (selected.value) {
      const current = tasks.value.find(task => task.id === selected.value?.id)
      if (!current) {
        detailVersion++
        selected.value = null
        logs.value = []
        detailDialog.value = false
      } else {
        selected.value = { ...selected.value, ...current }
        if (current.status !== 'waiting_for_human') delete selected.value.approval
      }
    }
    error.value = ''
    unavailable.value = false
  } catch (cause) {
    if (responseStatus(cause) === 404) {
      tasks.value = []
      configuredAgents.value = []
      detailVersion++
      selected.value = null
      logs.value = []
      detailDialog.value = false
      unavailable.value = true
      error.value = ''
    } else if (!silent) {
      error.value = 'Không tải được danh sách tác vụ trình duyệt.'
    }
  } finally {
    if (!silent && version === requestVersion) loading.value = false
  }
}

async function loadSelected() {
  const task = selected.value
  if (!task) return
  const version = ++detailVersion
  try {
    const [{ data: detail }, nextLogs] = await Promise.all([
      api.get(`${baseURL()}/${task.id}`),
      loadLogs(task.id),
    ])
    if (version !== detailVersion || selected.value?.id !== task.id || stopped) return
    const current = tasks.value.find(row => row.id === task.id) || task
    const merged: BrowserTaskDetail = { ...current, ...detail }
    if (!Object.prototype.hasOwnProperty.call(detail, 'approval')) delete merged.approval
    selected.value = merged
    logs.value = nextLogs
  } catch {
    if (version === detailVersion && selected.value?.id === task.id) {
      error.value = 'Không tải được chi tiết tác vụ.'
    }
  }
}

async function loadLogs(taskID: string): Promise<BrowserLog[]> {
  const result: BrowserLog[] = []
  const seen = new Set<number | string>()
  let cursor = '0'
  for (let page = 0; page < 50; page++) {
    const { data } = await api.get(`${baseURL()}/${taskID}/logs`, { params: { after: cursor } })
    const rows: BrowserLog[] = Array.isArray(data.logs) ? data.logs : []
    for (const row of rows) {
      if (!seen.has(row.id)) {
        seen.add(row.id)
        result.push(row)
      }
    }
    const next = String(data.next_after ?? cursor)
    if (rows.length < 100 || next === cursor) break
    cursor = next
  }
  return result
}

async function refresh() {
  await loadList()
  if (selected.value) await loadSelected()
}

async function selectTask(id: string) {
  detailVersion++
  selected.value = tasks.value.find(task => task.id === id) || null
  logs.value = []
  reviewNote.value = ''
  detailDialog.value = true
  await loadSelected()
}

async function decide(decision: 'approve' | 'reject') {
  const task = selected.value
  if (!props.canEdit || !task?.approval) return
  acting.value = true
  try {
    await api.post(`${baseURL()}/${task.id}/approval`, { approval_id: task.approval.id, decision })
    emit('notify', decision === 'approve' ? 'Đã duyệt thao tác.' : 'Đã từ chối thao tác.', 'success')
    await Promise.all([loadList(true), loadSelected()])
  } catch (cause) {
    if (responseStatus(cause) === 409) {
      emit('notify', 'Yêu cầu duyệt đã thay đổi hoặc hết hạn. Dữ liệu vừa được làm mới.', 'warning')
      await Promise.all([loadList(true), loadSelected()])
    } else {
      emit('notify', 'Không cập nhật được yêu cầu duyệt.', 'error')
    }
  } finally {
    acting.value = false
  }
}

async function acknowledgeReview() {
  const task = selected.value
  const note = reviewNote.value.trim()
  if (!props.canEdit || !task || !note || note.length > 160) return
  acting.value = true
  try {
    await api.post(`${baseURL()}/${task.id}/review`, { decision: 'acknowledge', note })
    reviewNote.value = ''
    emit('notify', 'Đã ghi nhận kết quả kiểm tra thủ công.', 'success')
    await Promise.all([loadList(true), loadSelected()])
  } catch (cause) {
    if (responseStatus(cause) === 409) {
      emit('notify', 'Trạng thái tác vụ đã thay đổi. Dữ liệu vừa được làm mới.', 'warning')
      await Promise.all([loadList(true), loadSelected()])
    } else {
      emit('notify', 'Không ghi nhận được kết quả kiểm tra.', 'error')
    }
  } finally {
    acting.value = false
  }
}

async function createTask() {
  if (!validDraft.value) return
  creating.value = true
  try {
    const { data } = await api.post(baseURL(), {
      agent_id: draft.agent_id,
      entry_url: draft.entry_url,
      goal: draft.goal.trim(),
    })
    createDialog.value = false
    draft.goal = ''
    emit('notify', 'Đã đưa tác vụ trình duyệt vào hàng đợi.', 'success')
    await loadList(true)
    if (data?.id) await selectTask(data.id)
  } catch {
    emit('notify', 'Không tạo được tác vụ trình duyệt.', 'error')
  } finally {
    creating.value = false
  }
}

function openSelectedAgent() {
  if (!configAgentID.value) return
  configDialog.value = false
  emit('open-agent', configAgentID.value)
}

async function poll() {
  if (stopped) return
  if (!unavailable.value && tasks.value.some(task => activeStatuses.has(task.status))) {
    await loadList(true)
    if (selected.value && activeStatuses.has(selected.value.status)) await loadSelected()
  }
  if (!stopped) pollTimer = window.setTimeout(() => void poll(), 4000)
}

onMounted(async () => {
  await loadList()
  if (!stopped) pollTimer = window.setTimeout(() => void poll(), 4000)
})

onBeforeUnmount(() => {
  stopped = true
  requestVersion++
  if (pollTimer !== undefined) window.clearTimeout(pollTimer)
})

watch(() => props.tenantId, async () => {
  selected.value = null
  detailDialog.value = false
  await loadList()
})

defineExpose({
  tasks, configuredAgents, selected, logs, refresh, selectTask, decide, acknowledgeReview, createTask,
  draft, reviewNote, createDialog, detailDialog, progressPercent,
  configDialog, configAgentID, unavailable, errorLabel, stepData, openSelectedAgent,
  approvalStepGoal,
})
</script>

<style scoped>
.task-goal { max-width: 480px; }
.task-select {
  height: auto;
  min-height: 32px;
  text-transform: none;
  letter-spacing: normal;
  white-space: normal;
  justify-content: flex-start;
  text-align: left;
}
.arguments {
  max-height: 180px;
  overflow: auto;
  padding: 8px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
