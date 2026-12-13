<template>
  <div class="sepay-job" data-testid="sepay-notify-job">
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
            {{ job.is_active ? 'Tạm dừng báo' : 'Bật lại' }}
          </v-btn>
          <v-btn color="primary" prepend-icon="mdi-send-check" size="small" :loading="testing" data-testid="sepay-test-send" @click="sendTest">
            Gửi thử
          </v-btn>
        </template>
      </div>
    </div>

    <v-card class="pa-4 mb-4">
      <div class="text-subtitle-1 font-weight-bold mb-4"><v-icon start size="small">mdi-information</v-icon>Thông tin tác vụ</div>
      <div class="info-grid">
        <div><div class="info-label">Loại tác vụ</div><v-chip color="primary" variant="tonal" size="small">Báo tiền chuyển khoản (SePay)</v-chip></div>
        <div><div class="info-label">Chạy khi nào</div><div class="text-body-2">Ngay khi SePay báo có giao dịch</div></div>
        <div><div class="info-label">Loại giao dịch</div><div class="text-body-2">{{ directionsText }}</div></div>
        <div><div class="info-label">Tài khoản</div><div class="text-body-2">{{ accountsText }}</div></div>
        <div><div class="info-label">Từ số tiền</div><div class="text-body-2">{{ config.min_amount > 0 ? formatVND(config.min_amount) : 'Mọi số tiền' }}</div></div>
        <div><div class="info-label">Nơi nhận tin</div><div class="text-body-2">{{ outputCount }} nơi nhận</div></div>
        <div>
          <div class="info-label">Trạng thái</div>
          <v-chip :color="job.is_active ? 'success' : 'grey'" variant="tonal" size="small">{{ job.is_active ? 'Đang bật' : 'Đang tạm dừng' }}</v-chip>
        </div>
        <div>
          <div class="info-label">Lần báo gần nhất</div>
          <div class="text-body-2">
            <template v-if="job.last_run_at">{{ formatTime(job.last_run_at) }} · {{ job.last_run_status === 'success' ? 'gửi được' : 'có lỗi' }}</template>
            <span v-else class="text-medium-emphasis">Chưa có</span>
          </div>
        </div>
      </div>
      <p class="text-caption text-medium-emphasis mt-4 mb-0">
        Mỗi giao dịch chỉ được báo một lần, kể cả khi SePay gửi lại. Nội dung tin sửa ở AI Engine › Prompt cho các tác vụ AI ›
        Cảnh báo › "Báo tiền vào tài khoản (SePay)". Kết nối SePay (địa chỉ webhook, khoá bảo mật) ở
        <router-link :to="`/${tenantId}/settings?tab=sepay`">Cài đặt › Ngân hàng (SePay)</router-link>.
      </p>
    </v-card>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">{{ loadError }}</v-alert>
    <v-alert v-if="overview && !overview.connected" type="warning" variant="tonal" class="mb-4">
      CQA chưa có khoá bảo mật SePay nên đang từ chối mọi webhook. Chủ tài khoản vào
      <router-link :to="`/${tenantId}/settings?tab=sepay`">Cài đặt › Ngân hàng (SePay)</router-link> để cài.
    </v-alert>
    <v-alert v-if="overview?.last_error" type="error" variant="tonal" class="mb-4">
      Lần gần nhất SePay gọi vào CQA bị từ chối ({{ formatTime(overview.last_error.at) }}): {{ overview.last_error.reason }}.
      Kiểm tra khoá bảo mật trong webhook trên my.sepay.vn có giống khoá trong Cài đặt CQA không.
    </v-alert>
    <v-alert v-if="message" :type="messageType" variant="tonal" closable class="mb-4" @click:close="message = ''">{{ message }}</v-alert>

    <v-card class="pa-4">
      <div class="d-flex align-center mb-3 flex-wrap ga-2">
        <div class="text-subtitle-1 font-weight-bold"><v-icon start size="small">mdi-bank-transfer</v-icon>Giao dịch SePay gần đây</div>
        <v-spacer />
        <span class="text-caption text-medium-emphasis">Tự cập nhật khi có giao dịch mới</span>
      </div>
      <div v-if="!loading && rows.length === 0" class="empty-state text-medium-emphasis">
        <v-icon size="40">mdi-bank-outline</v-icon>
        <div>Chưa nhận giao dịch nào từ SePay.</div>
        <div class="text-caption">Trên my.sepay.vn bật Test mode rồi bấm "Mô phỏng giao dịch" để thử.</div>
      </div>
      <div v-else-if="smAndDown" class="d-flex flex-column ga-3">
        <v-card v-for="row in rows" :key="row.id" variant="outlined" class="pa-3">
          <div class="d-flex justify-space-between align-center ga-2">
            <span class="font-weight-bold" :class="row.transfer_type === 'in' ? 'text-success' : 'text-error'">
              {{ row.transfer_type === 'in' ? '+' : '−' }}{{ formatVND(row.transfer_amount) }}
            </span>
            <v-chip size="small" variant="tonal" :color="status(row).color">{{ status(row).text }}</v-chip>
          </div>
          <div class="text-caption text-medium-emphasis mt-1">{{ formatTime(row.transaction_date) }} · {{ row.account_label || row.gateway }} {{ maskAccount(row.account_number) }}</div>
          <div class="text-body-2 mt-1 memo-mobile">{{ row.content || '(trống)' }}</div>
          <div v-if="row.code" class="text-caption text-medium-emphasis">Mã thanh toán: {{ row.code }}</div>
          <div v-if="row.delivery?.error && row.delivery.status !== 'sent'" class="text-caption text-error mt-1">{{ row.delivery.error }}</div>
          <div v-if="canEdit && (!row.delivery || row.delivery.status === 'failed' || row.delivery.status === 'partial')" class="mt-2">
            <v-btn v-if="row.delivery" size="small" variant="tonal" color="primary" :loading="busy === row.id" @click="resend(row)">Gửi lại</v-btn>
            <v-btn v-else size="small" variant="tonal" :loading="busy === row.id" @click="notifyNow(row)">Báo ngay</v-btn>
          </div>
        </v-card>
      </div>
      <v-table v-else density="compact" class="sepay-table">
        <thead>
          <tr>
            <th>Thời gian</th>
            <th>Tài khoản</th>
            <th class="text-right">Số tiền</th>
            <th>Nội dung chuyển khoản</th>
            <th>Báo vào nhóm</th>
            <th v-if="canEdit"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td class="text-no-wrap">{{ formatTime(row.transaction_date) }}</td>
            <td class="text-no-wrap">{{ row.account_label || row.gateway }} {{ maskAccount(row.account_number) }}</td>
            <td class="text-right text-no-wrap font-weight-medium" :class="row.transfer_type === 'in' ? 'text-success' : 'text-error'">
              {{ row.transfer_type === 'in' ? '+' : '−' }}{{ formatVND(row.transfer_amount) }}
            </td>
            <td class="memo">
              <div class="text-truncate" :title="row.content">{{ row.content || '(trống)' }}</div>
              <div v-if="row.code" class="text-caption text-medium-emphasis">Mã thanh toán: {{ row.code }}</div>
            </td>
            <td>
              <v-chip size="small" variant="tonal" :color="status(row).color">{{ status(row).text }}</v-chip>
              <div v-if="row.delivery?.error && row.delivery.status !== 'sent'" class="text-caption text-error mt-1 error-text" :title="row.delivery.error">{{ row.delivery.error }}</div>
            </td>
            <td v-if="canEdit" class="text-right text-no-wrap">
              <v-btn
                v-if="row.delivery?.status === 'failed' || row.delivery?.status === 'partial'"
                size="small"
                variant="text"
                color="primary"
                :loading="busy === row.id"
                @click="resend(row)"
              >
                Gửi lại
              </v-btn>
              <v-btn
                v-else-if="!row.delivery"
                size="small"
                variant="text"
                :loading="busy === row.id"
                @click="notifyNow(row)"
              >
                Báo ngay
              </v-btn>
            </td>
          </tr>
        </tbody>
      </v-table>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useDisplay } from 'vuetify'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import { formatVND, maskAccount, parseSePayConfig } from '../../utils/sepay-notify'

const props = defineProps<{ job: any; tenantId: string }>()
const emit = defineEmits<{ updated: [job: any] }>()
const authStore = useAuthStore()
const { smAndDown } = useDisplay()
const canEdit = computed(() => authStore.canEdit('jobs'))

interface Delivery { id: string; status: string; error?: string; attempts: number; sent_at?: string; created_at: string }
interface Row {
  id: string
  sepay_id: number
  gateway: string
  account_number: string
  account_label: string
  transaction_date: string
  transfer_type: 'in' | 'out'
  transfer_amount: number
  code: string
  content: string
  matched: boolean
  delivery: Delivery | null
  processed_at: string | null
}
interface Overview { transactions: Row[]; connected: boolean; last_error?: { at: string; reason: string } | null; last_received_at: string | null }

const overview = ref<Overview | null>(null)
const loading = ref(false)
const loadError = ref('')
const message = ref('')
const messageType = ref<'success' | 'error' | 'warning'>('success')
const testing = ref(false)
const toggling = ref(false)
const busy = ref('')

const config = computed(() => parseSePayConfig(props.job.rules_config))
const rows = computed(() => overview.value?.transactions || [])
const outputCount = computed(() => {
  try { return JSON.parse(props.job.outputs || '[]').length } catch { return 0 }
})
const directionsText = computed(() => config.value.directions.map(d => (d === 'in' ? 'Tiền vào' : 'Tiền ra')).join(', '))
const accountsText = computed(() => {
  if (!config.value.accounts.length) return 'Mọi tài khoản SePay gửi về'
  return config.value.accounts.map(a => (a.label ? `${a.label} (${maskAccount(a.number)})` : maskAccount(a.number))).join(', ')
})

function status(row: Row): { text: string; color: string } {
  const d = row.delivery
  if (d) {
    if (d.status === 'sent') return { text: d.attempts > 1 ? 'Đã báo (gửi lại)' : 'Đã báo', color: 'success' }
    if (d.status === 'partial') return { text: 'Báo thiếu nơi nhận', color: 'warning' }
    if (d.status === 'failed') return { text: 'Báo lỗi', color: 'error' }
    return { text: 'Chưa rõ đã gửi chưa', color: 'warning' }
  }
  if (!row.matched) return { text: 'Không thuộc bộ lọc', color: 'grey' }
  if (!row.processed_at) return { text: 'Đang xử lý', color: 'info' }
  if (!props.job.is_active) return { text: 'Tác vụ đang tạm dừng', color: 'grey' }
  return { text: 'Chưa báo', color: 'grey' }
}

function formatTime(iso: string) {
  if (!iso) return '—'
  return new Date(iso).toLocaleString('vi-VN', { timeZone: 'Asia/Ho_Chi_Minh', hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}

function errorText(err: any, fallback: string) {
  return err?.response?.data?.error || err?.response?.data?.details || fallback
}

function outcomeText(data: any, okText: string) {
  if (data?.status === 'sent') return { type: 'success' as const, text: okText }
  const errs = (data?.errors || []).join('; ')
  if (data?.status === 'partial') return { type: 'warning' as const, text: `Gửi được ${data.sent}/${data.outputs} nơi nhận. Lỗi: ${errs}` }
  return { type: 'error' as const, text: `Không gửi được. ${errs}` }
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const base = `/tenants/${props.tenantId}/jobs/${props.job.id}`
    const [{ data }, { data: job }] = await Promise.all([api.get(`${base}/sepay`), api.get(base)])
    overview.value = data
    emit('updated', job)
  } catch (err: any) {
    loadError.value = errorText(err, 'Không tải được giao dịch.')
  } finally {
    loading.value = false
  }
}

async function sendTest() {
  testing.value = true
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/${props.job.id}/sepay/test`)
    const r = outcomeText(data, 'Đã gửi tin thử (ghi rõ "TIN GỬI THỬ") tới mọi nơi nhận. Hãy mở nhóm để xem.')
    messageType.value = r.type
    message.value = r.text
  } catch (err: any) {
    const r = err?.response?.data?.status ? outcomeText(err.response.data, '') : { type: 'error' as const, text: errorText(err, 'Không gửi thử được.') }
    messageType.value = r.type
    message.value = r.text
  } finally {
    testing.value = false
  }
}

async function resend(row: Row) {
  if (!row.delivery) return
  busy.value = row.id
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/${props.job.id}/sepay/deliveries/${row.delivery.id}/resend`)
    const r = outcomeText(data, 'Đã gửi lại.')
    messageType.value = r.type
    message.value = r.text
    await load()
  } catch (err: any) {
    messageType.value = 'error'
    message.value = errorText(err, 'Không gửi lại được.')
  } finally {
    busy.value = ''
  }
}

async function notifyNow(row: Row) {
  busy.value = row.id
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/${props.job.id}/sepay/transactions/${row.id}/notify`)
    const r = outcomeText(data, 'Đã báo giao dịch này vào nhóm.')
    messageType.value = r.type
    message.value = r.text
    await load()
  } catch (err: any) {
    messageType.value = 'error'
    message.value = errorText(err, 'Không báo được.')
  } finally {
    busy.value = ''
  }
}

async function toggleActive() {
  toggling.value = true
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/${props.job.id}/sepay/active`, { active: !props.job.is_active })
    emit('updated', { ...props.job, is_active: data.is_active })
  } catch (err: any) {
    messageType.value = 'error'
    message.value = errorText(err, 'Không lưu được.')
  } finally {
    toggling.value = false
  }
}

useTenantEventRefresh(() => props.tenantId, 'job_events_updated', async () => {
  const { data } = await api.get(`/tenants/${props.tenantId}/jobs/${props.job.id}/sepay`)
  overview.value = data
})

onMounted(load)
</script>

<style scoped>
.job-header { display: flex; justify-content: space-between; align-items: center; gap: 12px; flex-wrap: wrap; }
.info-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 16px; }
.info-label { font-size: 0.75rem; color: rgba(var(--v-theme-on-surface), 0.6); margin-bottom: 4px; }
.empty-state { display: flex; flex-direction: column; align-items: center; gap: 8px; padding: 32px 16px; text-align: center; }
.min-width-0 { min-width: 0; }
.memo { max-width: 320px; }
.error-text { max-width: 260px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sepay-table { overflow-x: auto; }
.memo-mobile { word-break: break-word; }
</style>
