<template>
  <div class="rec-job">
    <div class="job-header mb-4">
      <div class="d-flex align-center min-width-0">
        <v-btn icon="mdi-arrow-left" variant="text" size="small" :to="`/${tenantId}/jobs`" aria-label="Quay lại" />
        <h1 class="text-h5 font-weight-bold ml-2 text-truncate">{{ job.name }}</h1>
      </div>
      <div class="d-flex ga-2 flex-wrap">
        <v-btn variant="outlined" prepend-icon="mdi-refresh" size="small" :loading="loading" @click="load">Tải lại</v-btn>
        <template v-if="canEdit">
          <v-btn variant="outlined" prepend-icon="mdi-pencil" size="small" :to="`/${tenantId}/jobs/${job.id}/edit`">Sửa</v-btn>
          <v-btn variant="outlined" size="small" :prepend-icon="job.is_active ? 'mdi-pause' : 'mdi-play-circle-outline'" :loading="toggling" @click="toggleActive">
            {{ job.is_active ? 'Tạm dừng lịch' : 'Bật lại lịch' }}
          </v-btn>
          <v-btn variant="tonal" color="primary" prepend-icon="mdi-shield-search" size="small" :loading="starting === 'check'" :disabled="running" @click="start('check')">
            Kiểm tra (không gửi)
          </v-btn>
          <v-btn color="primary" prepend-icon="mdi-send" size="small" :loading="starting === 'now'" :disabled="running" data-testid="rec-send-now" @click="confirmNow = true">
            Gửi ngay
          </v-btn>
        </template>
      </div>
    </div>

    <v-card class="pa-4 mb-4">
      <div class="text-subtitle-1 font-weight-bold mb-4"><v-icon start size="small">mdi-information</v-icon>Thông tin tác vụ</div>
      <div class="info-grid">
        <div><div class="info-label">Loại tác vụ</div><v-chip color="primary" variant="tonal" size="small">Gửi đối soát định kỳ</v-chip></div>
        <div><div class="info-label">Gửi từ</div><div class="text-body-2">{{ senderText }}</div></div>
        <div><div class="info-label">Lịch gửi</div><div class="text-body-2">{{ config ? describeRecSchedule(config.schedule) : '—' }}</div></div>
        <div>
          <div class="info-label">Trạng thái</div>
          <v-chip :color="job.is_active ? 'success' : 'grey'" variant="tonal" size="small">{{ job.is_active ? 'Đang bật' : 'Đang tạm dừng' }}</v-chip>
        </div>
        <div>
          <div class="info-label">Lượt gửi tới</div>
          <div class="text-body-2">
            <template v-if="nextRun">{{ formatRunAt(nextRun.at) }}<br><span class="text-medium-emphasis">file tháng {{ nextRun.period }}</span></template>
            <span v-else class="text-medium-emphasis">{{ job.is_active ? '—' : 'Lịch đang tạm dừng' }}</span>
          </div>
        </div>
        <div><div class="info-label">File</div><div class="text-body-2">{{ config ? monthsBackLabel(config.period.months_back) : '—' }}</div></div>
        <div><div class="info-label">Lời nhắn</div><div class="text-body-2">{{ config ? messageModeLabel(config.message.mode) : '—' }}</div></div>
        <div><div class="info-label">Khách nhận</div><div class="text-body-2">{{ config?.recipients.length || 0 }} khách</div></div>
      </div>
      <p class="text-caption text-medium-emphasis mt-4 mb-0">
        Tới lịch, hệ thống kiểm tra lại từng khách (nhãn Cần quản lý, mã KH, liên kết Zalo hoặc nhóm CRM), lấy file đúng mã KH và đúng tháng trong
        thư mục "Đối soát &lt;mã KH&gt;" trên Drive rồi gửi. Mỗi khách nhận một lần trong một lượt; khách thiếu file hoặc chưa đủ điều kiện được bỏ qua kèm lý do.
      </p>
    </v-card>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">{{ loadError }}</v-alert>
    <v-alert v-if="overview?.config_error" type="error" variant="tonal" class="mb-4">Cấu hình lỗi: {{ overview.config_error }}. Hãy bấm Sửa để chỉnh lại.</v-alert>
    <v-alert v-if="overview && !overview.source_ready" type="warning" variant="tonal" class="mb-4">
      Máy chủ chưa bật nguồn file đối soát trên Google Drive nên chưa gửi được. Nhờ quản trị kỹ thuật bật (giống tool gửi đối soát của chatbot).
    </v-alert>
    <v-alert v-if="running" type="info" variant="tonal" class="mb-4">Đang chạy. Mỗi khách mất vài giây (Zalo cá nhân giãn cách để tránh bị chặn); trang tự cập nhật.</v-alert>
    <v-alert v-if="startMessage" :type="startMessageType" variant="tonal" closable class="mb-4" @click:close="startMessage = ''">{{ startMessage }}</v-alert>
    <v-alert v-if="latestRunError" type="error" variant="tonal" class="mb-4">
      <div class="font-weight-bold">Lần chạy gần nhất lỗi · {{ formatTime(latestRunError.at) }}</div>
      <div class="mt-1">{{ latestRunError.message }}</div>
    </v-alert>

    <div v-ascii-reveal class="scorecards mb-4">
      <v-card v-for="tile in tiles" :key="tile.key" class="pa-4" data-ascii="surface">
        <div class="d-flex justify-space-between align-start">
          <div>
            <div class="info-label">{{ tile.label }}</div>
            <div class="stat-value" data-ascii-value>{{ tile.value }}</div>
          </div>
          <v-icon :color="tile.color" size="28">{{ tile.icon }}</v-icon>
        </div>
        <div class="text-caption text-medium-emphasis mt-1">{{ tile.hint }}</div>
      </v-card>
    </div>

    <v-card>
      <v-tabs v-model="tab" color="primary">
        <v-tab value="rounds" prepend-icon="mdi-send-check">Các lượt gửi</v-tab>
        <v-tab value="check" prepend-icon="mdi-shield-search">Kiểm tra gần nhất</v-tab>
        <v-tab value="recipients" prepend-icon="mdi-account-multiple">Khách nhận ({{ config?.recipients.length || 0 }})</v-tab>
        <v-tab value="history" prepend-icon="mdi-history">Lịch sử chạy</v-tab>
      </v-tabs>
      <v-divider />

      <div v-if="tab === 'rounds'" class="pa-4">
        <div v-if="!rounds.length" class="empty-state text-medium-emphasis">
          <v-icon size="32">mdi-send-clock</v-icon>
          <span>Chưa gửi lượt nào. Tới lịch hệ thống sẽ tự gửi, hoặc bấm "Gửi ngay".</span>
        </div>
        <template v-else>
          <div class="d-flex align-center flex-wrap ga-2 mb-3">
            <v-select
              v-model="selectedRound"
              :items="roundItems"
              label="Lượt gửi"
              density="compact"
              variant="outlined"
              hide-details
              style="max-width: 420px; min-width: 260px"
            />
            <v-spacer />
            <v-btn
              v-if="canEdit && retryable > 0"
              color="primary"
              variant="tonal"
              size="small"
              prepend-icon="mdi-replay"
              :loading="starting === 'retry'"
              :disabled="running"
              @click="start('retry', selectedRound)"
            >
              Gửi lại {{ retryable }} khách lỗi/bỏ qua
            </v-btn>
            <v-btn
              v-if="canEdit && heldRows > 0"
              color="warning"
              variant="tonal"
              size="small"
              prepend-icon="mdi-hand-back-left-outline"
              :loading="starting === 'held'"
              :disabled="running"
              data-testid="recsend-held"
              @click="heldConfirm = true"
            >
              AI đang giữ {{ heldRows }} khách · Gửi lại
            </v-btn>
          </div>
          <SendRows :rows="rows" :loading="rowsLoading" />
          <p class="text-caption text-medium-emphasis mt-2 mb-0">
            "Chưa xác nhận" là Zalo/máy chủ không trả lời rõ đã nhận hay chưa: hệ thống không tự gửi lại để tránh khách nhận 2 lần. Hãy kiểm tra trên Zalo rồi gửi tay nếu cần.
          </p>
        </template>
      </div>

      <div v-else-if="tab === 'check'" class="pa-4">
        <div v-if="!overview?.latest_check" class="empty-state text-medium-emphasis">
          <v-icon size="32">mdi-shield-search</v-icon>
          <span>Chưa kiểm tra lần nào. Bấm "Kiểm tra (không gửi)" để xem khách nào có file và đủ điều kiện nhận.</span>
        </div>
        <template v-else>
          <div class="text-body-2 mb-3">
            Kiểm tra lúc {{ formatTime(overview.latest_check.last_at) }} · file tháng {{ formatPeriod(overview.latest_check.period) }}:
            <b class="text-success">{{ overview.latest_check.counts.ready || 0 }} sẵn sàng</b>,
            <b :class="(overview.latest_check.counts.problem || 0) ? 'text-warning' : ''">{{ overview.latest_check.counts.problem || 0 }} cần xử lý</b>
          </div>
          <SendRows :rows="checkRows" :loading="checkLoading" check />
        </template>
      </div>

      <div v-else-if="tab === 'recipients'" class="pa-4">
        <v-table density="compact">
          <thead><tr><th>Mã KH</th><th>Tên</th><th>Nhận qua</th></tr></thead>
          <tbody>
            <tr v-for="r in config?.recipients || []" :key="recipientKey(r)">
              <td class="font-weight-medium">{{ r.code }}</td>
              <td>{{ r.name || '—' }}</td>
              <td>{{ r.label || viaLabel(r.via) }}</td>
            </tr>
          </tbody>
        </v-table>
      </div>

      <div v-else class="pa-4">
        <v-table density="compact">
          <thead><tr><th>Bắt đầu</th><th>Cách chạy</th><th>Kết quả</th><th>Tóm tắt</th></tr></thead>
          <tbody>
            <tr v-if="!runs.length"><td colspan="4" class="text-medium-emphasis">Chưa chạy lần nào.</td></tr>
            <tr v-for="run in runs" :key="run.id">
              <td class="text-no-wrap">{{ formatTime(run.started_at) }}</td>
              <td>{{ modeText(run) }}</td>
              <td><v-chip size="x-small" variant="tonal" :color="runColor(run.status)">{{ runLabel(run.status) }}</v-chip></td>
              <td class="text-body-2">{{ runMessage(run) }}</td>
            </tr>
          </tbody>
        </v-table>
      </div>
    </v-card>

    <v-dialog v-model="heldConfirm" max-width="460">
      <v-card>
        <v-card-title class="text-h6">Gửi cho khách AI đang giữ?</v-card-title>
        <v-card-text>
          AI giữ lại {{ heldRows }} khách vì trái với điều nhân viên đã dạy, hoặc vì AI chưa kiểm tra được. Lý do ở cột File / lý do của từng khách.
          Gửi lúc này là bạn đã xem lại và đồng ý, AI không hỏi thêm.
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="heldConfirm = false">Huỷ</v-btn>
          <v-btn color="warning" variant="flat" data-testid="recsend-held-send" @click="sendHeld">Vẫn gửi</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="confirmNow" max-width="520">
      <v-card>
        <v-card-title class="text-h6">Gửi đối soát ngay?</v-card-title>
        <v-card-text>
          Gửi file <b>tháng {{ nowPeriod }}</b> cho <b>{{ config?.recipients.length || 0 }} khách</b> ngay bây giờ, qua {{ senderText }}.
          Khách đã nhận trong lượt hôm nay sẽ không nhận lại; khách thiếu file hoặc chưa đủ điều kiện sẽ được bỏ qua kèm lý do.
          <div class="text-caption text-medium-emphasis mt-2">Muốn xem trước mà không gửi? Bấm "Kiểm tra (không gửi)".</div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmNow = false">Huỷ</v-btn>
          <v-btn color="primary" variant="flat" prepend-icon="mdi-send" @click="confirmNow = false; start('now')">Gửi ngay</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import SendRows from './RecSendRows.vue'
import {
  SEND_STATUS, describeRecSchedule, formatDay, formatPeriod, formatRunAt, messageModeLabel, monthsBackLabel,
  parseRecConfig, recipientKey, senderKindLabel, viaLabel, type RecConfig, type RunPlan, type SenderOption,
} from '../../utils/reconciliation-send'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ job: any; tenantId: string }>()
const emit = defineEmits<{ updated: [job: any] }>()
const authStore = useAuthStore()

interface Round { occurrence: string; check: boolean; period: string; counts: Record<string, number>; held?: number; last_at: string }
interface Overview {
  running: boolean; source_ready: boolean; timezone: string; config?: RecConfig; config_error?: string
  next_runs?: RunPlan[]; rounds: Round[]; latest_check: Round | null
}

const canEdit = computed(() => authStore.canEdit('jobs') && authStore.canEdit('crm'))
const overview = ref<Overview | null>(null)
const runs = ref<any[]>([])
const senders = ref<SenderOption[]>([])
const loading = ref(false)
const loadError = ref('')
const tab = ref('rounds')
const selectedRound = ref('')
const rows = ref<any[]>([])
const rowsLoading = ref(false)
const checkRows = ref<any[]>([])
const checkLoading = ref(false)
const starting = ref('')
const startMessage = ref('')
const startMessageType = ref<'success' | 'error'>('success')
const toggling = ref(false)
const confirmNow = ref(false)

const config = computed<RecConfig | null>(() => overview.value?.config ? parseRecConfig(overview.value.config) : parseRecConfig(props.job.rules_config))
const running = computed(() => !!overview.value?.running || runs.value.some(r => r.status === 'running'))
const nextRun = computed(() => overview.value?.next_runs?.[0] || null)
const rounds = computed(() => overview.value?.rounds || [])

const senderText = computed(() => {
  const s = config.value?.sender
  if (!s?.kind) return '—'
  const match = senders.value.find(x => x.kind === s.kind && (x.channel_id || x.route_id) === (s.channel_id || s.route_id))
  return match ? `${senderKindLabel(s.kind)}: ${match.name}` : senderKindLabel(s.kind)
})

const nowPeriod = computed(() => {
  const back = config.value?.period.months_back || 0
  const d = new Date()
  const m = new Date(d.getFullYear(), d.getMonth() - back, 1)
  return `${String(m.getMonth() + 1).padStart(2, '0')}/${m.getFullYear()}`
})

const roundItems = computed(() => rounds.value.map(r => {
  const sent = r.counts.sent || 0
  const total = Object.values(r.counts).reduce((a, b) => a + b, 0)
  return { value: r.occurrence, title: `Ngày ${formatDay(r.occurrence)} · file tháng ${formatPeriod(r.period)} · đã gửi ${sent}/${total}` }
}))

const currentRound = computed(() => rounds.value.find(r => r.occurrence === selectedRound.value) || rounds.value[0] || null)
// What the AI held (engine.HeldReasonCode) waits for a person, apart from the
// customers a plain retry sends to again.
const heldRows = computed(() => currentRound.value?.held || 0)
const retryable = computed(() => {
  const c = currentRound.value?.counts || {}
  return Math.max(0, (c.failed || 0) + (c.skipped || 0) - heldRows.value)
})
const heldConfirm = ref(false)
function sendHeld() {
  heldConfirm.value = false
  start('retry', selectedRound.value, true)
}

const tiles = computed(() => {
  const c = rounds.value[0]?.counts || {}
  const hint = rounds.value[0] ? `Lượt ${formatDay(rounds.value[0].occurrence)}` : 'Chưa có lượt gửi'
  return [
    { key: 'sent', label: 'Đã gửi', value: c.sent || 0, hint, ...pick('sent') },
    { key: 'unconfirmed', label: 'Chưa xác nhận', value: c.unconfirmed || 0, hint: 'Cần xem trên Zalo', ...pick('unconfirmed') },
    { key: 'failed', label: 'Lỗi', value: c.failed || 0, hint: 'Gửi lại được', ...pick('failed') },
    { key: 'skipped', label: 'Bỏ qua', value: c.skipped || 0, hint: c.skipped && rounds.value[0]?.held ? `AI giữ lại ${rounds.value[0].held} khách` : 'Thiếu file hoặc chưa đủ điều kiện', ...pick('skipped') },
  ]
})
function pick(status: string) {
  const s = SEND_STATUS[status]
  return { color: s.color, icon: s.icon }
}

const latestRunError = computed(() => {
  const run = runs.value[0]
  if (!run || run.status !== 'error') return null
  return { at: run.started_at, message: run.error_message || runMessage(run) }
})

function base() { return `/tenants/${props.tenantId}/jobs/${props.job.id}` }

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [ov, rs, job] = await Promise.all([
      api.get(`${base()}/reconciliation-send`),
      api.get(`${base()}/runs`),
      api.get(base()),
    ])
    overview.value = ov.data
    runs.value = rs.data || []
    emit('updated', job.data)
    if (!selectedRound.value || !rounds.value.some(r => r.occurrence === selectedRound.value)) {
      selectedRound.value = rounds.value[0]?.occurrence || ''
    } else {
      loadRows()
    }
    if (tab.value === 'check') loadCheckRows()
  } catch (err: any) {
    loadError.value = err?.response?.data?.error || 'Không tải được dữ liệu tác vụ.'
  } finally {
    loading.value = false
  }
  schedulePoll()
}

async function loadSenders() {
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/jobs/reconciliation-send/setup`)
    senders.value = data.senders || []
  } catch { senders.value = [] }
}

async function loadRows() {
  if (!selectedRound.value) { rows.value = []; return }
  rowsLoading.value = true
  try {
    const { data } = await api.get(`${base()}/reconciliation-send/sends`, { params: { occurrence: selectedRound.value } })
    rows.value = data.sends || []
  } catch { rows.value = [] } finally { rowsLoading.value = false }
}

async function loadCheckRows() {
  const occ = overview.value?.latest_check?.occurrence
  if (!occ) { checkRows.value = []; return }
  checkLoading.value = true
  try {
    const { data } = await api.get(`${base()}/reconciliation-send/sends`, { params: { occurrence: occ } })
    checkRows.value = data.sends || []
  } catch { checkRows.value = [] } finally { checkLoading.value = false }
}

watch(selectedRound, loadRows)
watch(tab, t => { if (t === 'check') loadCheckRows() })

async function start(mode: 'now' | 'check' | 'retry', occurrence = '', held = false) {
  starting.value = held ? 'held' : mode
  startMessage.value = ''
  try {
    await api.post(`${base()}/reconciliation-send/run`, held ? { mode, occurrence, held } : { mode, occurrence })
    startMessageType.value = 'success'
    startMessage.value = mode === 'check'
      ? 'Đang kiểm tra từng khách (không gửi gì). Kết quả ở tab "Kiểm tra gần nhất".'
      : 'Đã bắt đầu gửi. Kết quả hiện ở tab "Các lượt gửi".'
    if (mode === 'check') tab.value = 'check'
    else tab.value = 'rounds'
    if (overview.value) overview.value.running = true
    setTimeout(load, 1500)
  } catch (err: any) {
    startMessageType.value = 'error'
    startMessage.value = err?.response?.data?.error || 'Không chạy được.'
  } finally {
    starting.value = ''
  }
}

async function toggleActive() {
  toggling.value = true
  try {
    const { data } = await api.post(`${base()}/reconciliation-send/active`, { active: !props.job.is_active })
    emit('updated', { ...props.job, is_active: data.is_active })
    await load()
  } finally {
    toggling.value = false
  }
}

let pollTimer: ReturnType<typeof setTimeout> | undefined
function schedulePoll() {
  clearTimeout(pollTimer)
  if (running.value) pollTimer = setTimeout(load, 4000)
}
onUnmounted(() => clearTimeout(pollTimer))

function parseSummary(run: any): any {
  try { return typeof run.summary === 'string' ? JSON.parse(run.summary || '{}') : (run.summary || {}) } catch { return {} }
}
function runMessage(run: any) {
  return parseSummary(run).message || run.error_message || ''
}
function modeText(run: any) {
  const mode = parseSummary(run).mode
  return mode === 'check' ? 'Kiểm tra' : mode === 'now' ? 'Gửi ngay' : mode === 'retry' ? 'Gửi lại' : mode === 'scheduled' ? 'Theo lịch' : '—'
}
function runColor(status: string) {
  return status === 'success' ? 'success' : status === 'partial' ? 'warning' : status === 'running' ? 'info' : status === 'error' ? 'error' : 'grey'
}
function runLabel(status: string) {
  return status === 'success' ? 'Xong' : status === 'partial' ? 'Một phần' : status === 'running' ? 'Đang chạy' : status === 'error' ? 'Lỗi' : status === 'cancelled' ? 'Đã huỷ' : status
}
function formatTime(v?: string) {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString('vi-VN', { hour12: false })
}

load()
loadSenders()
</script>

<style scoped>
.job-header { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.info-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 16px; }
.info-label { font-size: 0.75rem; color: rgba(var(--v-theme-on-surface), 0.6); margin-bottom: 4px; }
.scorecards { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 16px; }
.stat-value { font-size: 1.75rem; font-weight: 700; line-height: 1.2; }
.empty-state { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 32px 16px; text-align: center; }
.min-width-0 { min-width: 0; }
</style>
