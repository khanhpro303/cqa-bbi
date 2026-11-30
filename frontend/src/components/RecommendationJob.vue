<template>
  <div class="rec-job">
    <div class="job-header mb-4">
      <div class="d-flex align-center min-width-0">
        <v-btn icon="mdi-arrow-left" variant="text" size="small" :to="`/${tenantId}/jobs`" aria-label="Quay lại" />
        <h1 class="text-h5 font-weight-bold ml-2">{{ job.name }}</h1>
      </div>
      <div class="d-flex ga-2 flex-wrap">
        <v-btn v-if="authStore.canView('ai_agents')" variant="outlined" prepend-icon="mdi-tune" size="small" :to="`/${tenantId}/recommendations`">Thông số gợi ý</v-btn>
        <v-btn v-if="canEditSchedule" variant="outlined" prepend-icon="mdi-calendar-clock" size="small" @click="openSchedule">Sửa lịch chạy</v-btn>
        <v-btn variant="outlined" prepend-icon="mdi-refresh" size="small" :loading="loading" @click="load">Tải lại</v-btn>
        <v-btn v-if="canRun" color="primary" prepend-icon="mdi-play" size="small" :loading="starting || isRunning" :disabled="isRunning" @click="runNow">Chạy ngay</v-btn>
      </div>
    </div>

    <v-card class="pa-4 mb-4">
      <div class="text-subtitle-1 font-weight-bold mb-4"><v-icon start size="small">mdi-information</v-icon>Thông tin tác vụ</div>
      <div class="info-grid">
        <div><div class="info-label">Loại tác vụ</div><v-chip color="primary" variant="tonal" size="small">Gợi ý sản phẩm</v-chip></div>
        <div><div class="info-label">Lịch chạy</div><div class="text-body-2">{{ describeSchedule(job.schedule_cron, !!job.is_active) }}</div></div>
        <div><div class="info-label">Trạng thái</div><v-chip :color="job.is_active ? 'success' : 'grey'" variant="tonal" size="small">{{ job.is_active ? 'Đang bật' : 'Đang tắt' }}</v-chip></div>
        <div>
          <div class="info-label">Lần chạy cuối</div>
          <div class="text-body-2">
            {{ formatTime(lastRunAt) }}
            <v-chip v-if="lastRunStatus" :color="statusColor(lastRunStatus)" variant="tonal" size="x-small">{{ statusLabel(lastRunStatus) }}</v-chip>
          </div>
        </div>
        <div>
          <div class="info-label">Nguồn dữ liệu</div>
          <div class="text-body-2">
            <template v-if="savedSalesTenant">Lịch sử bán hàng của mã <b>{{ savedSalesTenant }}</b></template>
            <span v-else class="text-warning">Chưa gắn DB bán hàng</span>
          </div>
        </div>
        <div><div class="info-label">Khoảng lịch sử</div><div class="text-body-2">{{ historyText }}</div></div>
        <div><div class="info-label">Đầu ra</div><div class="text-body-2">Bot dùng khi gọi công cụ <b>recommend_products</b></div></div>
        <div><div class="info-label">Ngày tạo</div><div class="text-body-2">{{ formatTime(job.created_at) }}</div></div>
      </div>
      <p class="text-caption text-medium-emphasis mt-4 mb-0">
        Bot không tự tính lại mỗi lần chat mà dùng kết quả của lần chạy thành công gần nhất.
        Mỗi lần chạy, tác vụ đọc lại lịch sử nhập hàng của khách rồi tính ba thứ: khách nào sắp đến hạn nhập lại, hàng nào hay được mua kèm nhau,
        và "khẩu vị" của từng khách (họ hay nhập loại hàng nào).
      </p>

      <template v-if="authStore.canView('ai_agents')">
        <v-divider class="my-4" />
        <div class="text-subtitle-2 font-weight-bold mb-2">Nguồn dữ liệu</div>
        <div class="d-flex align-center flex-wrap ga-3">
          <v-text-field
            v-model="salesTenant"
            :disabled="!isOwner"
            label="Mã tenant trong DB bán hàng"
            density="compact"
            variant="outlined"
            hide-details
            style="flex: 0 1 260px; min-width: 200px; max-width: 100%"
            placeholder="vd: bbi"
          />
          <v-btn v-if="isOwner" variant="tonal" color="primary" :loading="savingSales" @click="saveSalesTenant">Lưu</v-btn>
        </div>
        <div class="text-caption text-medium-emphasis mt-2">
          Tác vụ chỉ đọc lịch sử bán hàng của mã này. Chỉ chủ sở hữu đổi được, và chỉ chọn trong các mã máy chủ cho phép<span v-if="salesAllowed.length"> ({{ salesAllowed.join(', ') }})</span>.
          Để trống thì bot không biết lịch sử mua của khách. Đổi mã thì dữ liệu của mã cũ bị ẩn ngay.
        </div>
      </template>
    </v-card>

    <div class="scorecards mb-4">
      <v-card v-for="tile in tiles" :key="tile.label" class="pa-4">
        <div class="stat-content">
          <div><div class="info-label">{{ tile.label }}</div><div class="stat-value">{{ tile.value }}</div></div>
          <v-icon :color="tile.color" size="30">{{ tile.icon }}</v-icon>
        </div>
        <div class="text-caption text-medium-emphasis mt-1">{{ tile.hint }}</div>
      </v-card>
    </div>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4" role="alert">{{ loadError }}</v-alert>
    <v-alert v-if="latestError" type="error" variant="tonal" class="mb-4" data-testid="latest-run-error">
      <div class="font-weight-bold">Lần chạy gần nhất bị lỗi · {{ formatTime(latestError.at) }}</div>
      <div class="error-text mt-1">{{ latestError.message }}</div>
      <div class="text-caption mt-1">Bot vẫn dùng kết quả của lần chạy thành công trước đó.</div>
    </v-alert>
    <v-alert v-if="isRunning" type="info" variant="tonal" class="mb-4">Đang chạy. Thường mất vài phút; trang tự cập nhật khi xong.</v-alert>
    <v-alert v-for="w in latestWarnings" :key="w" type="warning" variant="tonal" density="compact" class="mb-2">{{ w }}</v-alert>

    <v-card class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2 mb-3">
        <div class="text-subtitle-1 font-weight-bold"><v-icon start size="small">mdi-chart-line</v-icon>{{ metricTitle }} qua các lần chạy</div>
        <v-spacer />
        <v-btn-toggle v-model="metric" mandatory density="compact" variant="outlined" color="primary" divided>
          <v-btn v-for="m in metrics" :key="m.value" :value="m.value" size="small">{{ m.short }}</v-btn>
        </v-btn-toggle>
      </div>
      <div v-if="trend.length >= 2" class="chart-box"><Line :data="chartData" :options="chartOptions" /></div>
      <div v-else class="empty-state text-medium-emphasis">
        <v-icon size="32">mdi-chart-line</v-icon>
        <span>Cần ít nhất 2 lần chạy thành công để vẽ biểu đồ.</span>
      </div>
    </v-card>

    <v-card>
      <v-tabs v-model="tab" color="primary">
        <v-tab v-if="canSeeCustomers" value="cycles" prepend-icon="mdi-calendar-refresh">Khách cần nhắc nhập</v-tab>
        <v-tab v-if="canSeeCobuy" value="cobuy" prepend-icon="mdi-cart-plus">Hàng hay mua kèm</v-tab>
        <v-tab value="history" prepend-icon="mdi-history">Lịch sử chạy</v-tab>
      </v-tabs>
      <v-divider />

      <div v-if="tab === 'cycles'" class="pa-4">
        <div class="d-flex align-center flex-wrap ga-2 mb-2">
          <v-chip-group v-model="cycleStatus" mandatory selected-class="text-primary">
            <v-chip v-for="f in cycleFilters" :key="f.value" :value="f.value" size="small" variant="outlined">
              {{ f.title }}<span v-if="f.count != null" class="ml-1 text-grey">({{ num(f.count) }})</span>
            </v-chip>
          </v-chip-group>
          <v-spacer />
          <v-text-field v-model="cycleQuery" density="compact" variant="outlined" hide-details clearable prepend-inner-icon="mdi-magnify" placeholder="Mã KH hoặc tên dòng" class="search-field" />
        </div>
        <p class="text-caption text-medium-emphasis mb-3">
          Ví dụ: khách nhập một dòng trung bình 14 ngày một lần, lần cuối cách đây 12 ngày, thì dòng đó "Sắp đến hạn"; quá 14 ngày là "Quá hạn".
          Gấp nhất ở trên, tối đa {{ num(cycleLimit) }} dòng.
        </p>
        <div class="table-scroll">
          <v-table density="compact" hover class="rec-table">
            <thead>
              <tr><th>Khách</th><th>Dòng sản phẩm</th><th class="text-right">Bao lâu nhập 1 lần</th><th class="text-right">Số lần đã nhập</th><th class="text-right">SL trung bình/ngày nhập</th><th>Lần cuối</th><th>Nên nhập lại từ</th><th>Trạng thái</th></tr>
            </thead>
            <tbody>
              <tr v-if="cyclesLoading"><td colspan="8" class="text-grey table-empty-cell">Đang tải...</td></tr>
              <tr v-else-if="cyclesError"><td colspan="8" class="text-error table-empty-cell">{{ cyclesError }}</td></tr>
              <tr v-else-if="!cycles.length"><td colspan="8" class="text-grey table-empty-cell">Không có dòng nào.</td></tr>
              <tr v-for="r in cycles" v-else :key="r.customer_code + '\0' + r.line">
                <td>
                  <div class="cell-ellipsis cell-customer" :title="customerTitle(r)">
                    <span class="font-weight-medium">{{ r.customer_code }}</span><span v-if="customerName(r.customer_code, r.name)" class="text-medium-emphasis"> · {{ customerName(r.customer_code, r.name) }}</span>
                  </div>
                </td>
                <td><div class="cell-ellipsis cell-line" :title="r.line">{{ r.line }}</div></td>
                <td class="text-right tabular">
                  <span v-if="r.variation > 0.5" class="text-medium-emphasis mr-1" title="Các lần nhập không đều">~</span>{{ dec(r.interval_days) }} ngày
                </td>
                <td class="text-right tabular">{{ num(r.orders) }}</td>
                <td class="text-right tabular" :title="dec(r.avg_qty, 3)">{{ dec(r.avg_qty, 0) }}</td>
                <td class="tabular">{{ formatDate(r.last_order_at) }}</td>
                <td class="tabular">{{ formatDate(r.next_due_at) }}</td>
                <td><v-chip size="small" :color="cycleColor(r.status)" variant="tonal">{{ cycleName(r.status) }}</v-chip></td>
              </tr>
            </tbody>
          </v-table>
        </div>
      </div>

      <div v-else-if="tab === 'cobuy'" class="pa-4">
        <div class="d-flex align-center flex-wrap ga-2 mb-2">
          <v-select v-model="cobuySort" :items="cobuySorts" density="compact" variant="outlined" hide-details class="sort-select" />
          <v-spacer />
          <v-text-field v-model="cobuyQuery" density="compact" variant="outlined" hide-details clearable prepend-inner-icon="mdi-magnify" placeholder="Tên dòng" class="search-field" />
        </div>
        <p class="text-caption text-medium-emphasis mb-3">
          Cách đọc: "Khi nhập A thì 70% cũng nhập B" nghĩa là cứ 10 lần khách nhập dòng A thì 7 lần họ nhập thêm dòng B trong cùng ngày.
          "Gấp mấy lần bình thường" lớn hơn 1 là hai dòng đi cùng nhau thật, không phải do B bán chạy sẵn. Tối đa {{ num(cobuyLimit) }} cặp.
        </p>
        <div class="table-scroll">
          <v-table density="compact" hover class="rec-table">
            <thead>
              <tr><th>Khi khách nhập (A)</th><th>Thường nhập kèm (B)</th><th class="text-right">Tỉ lệ nhập kèm</th><th class="text-right">Gấp mấy lần bình thường</th><th class="text-right">Số lần nhập chung</th><th class="text-right">Số lần nhập A</th><th class="text-right">SL B trung bình/lần mua kèm</th></tr>
            </thead>
            <tbody>
              <tr v-if="cobuyLoading"><td colspan="7" class="text-grey table-empty-cell">Đang tải...</td></tr>
              <tr v-else-if="cobuyError"><td colspan="7" class="text-error table-empty-cell">{{ cobuyError }}</td></tr>
              <tr v-else-if="!cobuyRules.length"><td colspan="7" class="text-grey table-empty-cell">Chưa có cặp nào. Hãy chạy tác vụ, hoặc nới ngưỡng "Hàng hay mua kèm" ở trang Thông số gợi ý.</td></tr>
              <tr v-for="r in cobuyRules" v-else :key="r.line_a + '\0' + r.line_b">
                <td><div class="cell-ellipsis cell-line" :title="r.line_a">{{ r.line_a }}</div></td>
                <td><div class="cell-ellipsis cell-line" :title="r.line_b">{{ r.line_b }}</div></td>
                <td class="text-right tabular">{{ pct(r.confidence) }}</td>
                <td class="text-right tabular">{{ dec(r.lift) }}×</td>
                <td class="text-right tabular">{{ num(r.pair_baskets) }}</td>
                <td class="text-right tabular">{{ num(r.a_baskets) }}</td>
                <td class="text-right tabular" :title="dec(r.avg_qty_b, 3)">{{ dec(r.avg_qty_b, 0) }}</td>
              </tr>
            </tbody>
          </v-table>
        </div>
      </div>

      <div v-else class="pa-4">
        <div class="d-flex align-center justify-space-between ga-3 mb-3">
          <p class="text-caption text-medium-emphasis mb-0">Các lần chạy gần đây, mới nhất ở trên.</p>
          <v-switch v-model="errorsOnly" label="Chỉ lần lỗi" color="error" density="compact" hide-details class="flex-grow-0" />
        </div>
        <div v-if="displayedRuns.length" class="table-scroll">
          <v-table density="comfortable" hover class="history-table">
            <thead><tr><th>Bắt đầu</th><th>Trạng thái</th><th>Thời gian chạy</th><th>Kết quả</th></tr></thead>
            <tbody>
              <tr v-for="item in displayedRuns" :key="item.id">
                <td class="text-no-wrap tabular">{{ formatTime(item.started_at) }}</td>
                <td class="text-no-wrap"><v-chip :color="statusColor(item.status)" size="small" variant="tonal">{{ statusLabel(item.status) }}</v-chip></td>
                <td class="text-no-wrap tabular">{{ runDuration(item) }}</td>
                <td class="history-result">
                  <div v-if="item.error_message" class="text-error error-text" role="alert">{{ item.error_message }}</div>
                  <template v-else-if="item.status === 'success'">
                    <div class="text-body-2">{{ runText(item) }}</div>
                    <div v-for="w in parseRunSummary(item.summary).warnings || []" :key="w" class="text-caption text-warning">{{ w }}</div>
                  </template>
                  <span v-else class="text-body-2 text-medium-emphasis">{{ item.status === 'running' ? 'Đang chạy...' : '—' }}</span>
                </td>
              </tr>
            </tbody>
          </v-table>
        </div>
        <div v-else class="empty-state text-medium-emphasis"><v-icon size="36">mdi-history</v-icon><span>{{ errorsOnly ? 'Không có lần chạy lỗi.' : 'Chưa chạy lần nào. Bấm Chạy ngay để chạy lần đầu.' }}</span></div>
      </div>
    </v-card>

    <v-dialog v-model="scheduleOpen" max-width="520" :persistent="savingSchedule">
      <v-card>
        <v-card-title>Lịch chạy</v-card-title>
        <v-card-text>
          <v-switch v-model="schedule.enabled" color="primary" hide-details density="compact" label="Tự chạy theo lịch" />
          <p class="text-caption text-medium-emphasis mb-4">Tắt thì tác vụ chỉ chạy khi bấm Chạy ngay. Nên chạy ban đêm, lúc ít người dùng.</p>
          <template v-if="!advanced">
            <v-text-field v-model="schedule.time" type="time" label="Chạy hằng ngày lúc" density="compact" variant="outlined" :disabled="!schedule.enabled" />
            <v-btn variant="text" size="small" class="px-0" @click="advanced = true">Lịch khác (cron, cho người rành kỹ thuật)</v-btn>
          </template>
          <template v-else>
            <v-text-field v-model="schedule.cron" label="Biểu thức cron (5 trường)" density="compact" variant="outlined" :disabled="!schedule.enabled" placeholder="30 1 * * *"
              hint="Ví dụ: 30 1 * * * = 1 giờ 30 sáng mỗi ngày; 0 2 * * 1 = 2 giờ sáng thứ Hai hằng tuần." persistent-hint />
            <v-btn variant="text" size="small" class="px-0 mt-2" @click="useDailyTime">Quay lại chọn giờ</v-btn>
          </template>
          <v-alert v-if="scheduleError" type="error" variant="tonal" density="compact" class="mt-3">{{ scheduleError }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn :disabled="savingSchedule" @click="scheduleOpen = false">Đóng</v-btn>
          <v-btn color="primary" variant="flat" :loading="savingSchedule" @click="saveSchedule">Lưu lịch</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <v-snackbar v-model="snack.show" :color="snack.color" timeout="3500">{{ snack.text }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Line } from 'vue-chartjs'
import { Chart as ChartJS, CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Filler } from 'chart.js'
import { useTheme } from 'vuetify'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { cronDailyTime, dailyTimeCron, describeSchedule, parseRunSummary, trendPoints, type RecommendRun, type TrendMetric } from '../utils/recommend-job'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Filler)

const props = defineProps<{ job: Record<string, any>; tenantId: string }>()
const emit = defineEmits<{ updated: [job: Record<string, any>] }>()
const router = useRouter()
const theme = useTheme()
const authStore = useAuthStore()
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const canAgents = computed(() => authStore.canView('ai_agents'))
// Customers' cycles are their purchase history: owner/admin with ai_agents + orders.
const canSeeCustomers = computed(() => isAdmin.value && canAgents.value && authStore.canView('orders'))
const canSeeCobuy = computed(() => isAdmin.value && canAgents.value)
const canRun = computed(() => authStore.canEdit('jobs') && authStore.canEdit('ai_agents'))
const canEditSchedule = computed(() => authStore.canEdit('ai_agents'))
const base = computed(() => `/tenants/${props.tenantId}/recommendations`)

const status = ref<any>({})
const counts = ref<any>({})
const salesTenant = ref('')
const savedSalesTenant = ref('')
const salesAllowed = ref<string[]>([])
const savingSales = ref(false)
const historyMonths = ref(0)
const runs = ref<RecommendRun[]>([])
const loading = ref(false)
const starting = ref(false)
const loadError = ref('')
const tab = ref('history')
const errorsOnly = ref(false)
const snack = ref({ show: false, text: '', color: 'success' })
let disposed = false
let pollTimer: ReturnType<typeof setTimeout> | undefined

const latestRun = computed(() => runs.value[0])
const statusFinishedAt = computed(() => {
  const t = status.value?.finished_at
  return t && !String(t).startsWith('0001-') ? String(t) : ''
})
const lastRunAt = computed(() => latestRun.value?.started_at || props.job.last_run_at || statusFinishedAt.value || '')
const lastRunStatus = computed(() => {
  if (latestRun.value?.status) return latestRun.value.status
  if (props.job.last_run_status) return props.job.last_run_status
  if (statusFinishedAt.value) return status.value?.ok ? 'success' : 'error'
  return ''
})
const latestError = computed(() => {
  if (latestRun.value && isFailure(latestRun.value.status)) {
    return { at: latestRun.value.started_at, message: latestRun.value.error_message || 'Không rõ lỗi' }
  }
  if (!latestRun.value && statusFinishedAt.value && !status.value?.ok) {
    return { at: statusFinishedAt.value, message: status.value?.error || 'Không rõ lỗi' }
  }
  return null
})
const isRunning = computed(() => runs.value.some(r => r.status === 'running'))
const displayedRuns = computed(() => errorsOnly.value ? runs.value.filter(r => isFailure(r.status)) : runs.value)
const latestWarnings = computed(() => {
  if (latestRun.value) {
    return latestRun.value.status === 'success' ? parseRunSummary(latestRun.value.summary).warnings || [] : []
  }
  if (statusFinishedAt.value && status.value?.ok) return status.value?.warnings || []
  return []
})
const historyText = computed(() => {
  const since = status.value.history_since
  if (historyMonths.value && since) return `${historyMonths.value} tháng gần nhất (từ ${formatDate(since)})`
  return historyMonths.value ? `${historyMonths.value} tháng gần nhất` : '—'
})

const num = (v: any) => (typeof v === 'number' && Number.isFinite(v) ? v.toLocaleString('vi-VN') : '—')
const dec = (v: any, maxDigits?: number) => {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '—'
  const digits = maxDigits ?? (v > 0 && v < 1 ? 2 : 1)
  return v.toLocaleString('vi-VN', { maximumFractionDigits: digits })
}
function customerName(code?: string | null, name?: string | null) {
  const trimmed = (name || '').trim()
  if (!trimmed) return ''
  const c = (code || '').trim()
  if (c) {
    const upper = trimmed.toUpperCase()
    const cUpper = c.toUpperCase()
    if (upper === cUpper) return ''
    for (const sep of [' - ', ' — ', ' – ']) {
      if (upper.startsWith(cUpper + sep)) {
        return trimmed.slice(c.length + sep.length).trim()
      }
    }
  }
  return trimmed
}
function customerTitle(r: { customer_code?: string; name?: string | null }) {
  const clean = customerName(r.customer_code, r.name)
  return clean ? `${r.customer_code} - ${clean}` : r.customer_code || ''
}
const tiles = computed(() => [
  { label: 'Khách cần nhắc nhập', value: num(counts.value.due_customers), icon: 'mdi-account-clock', color: 'warning', hint: `${num(counts.value.due_cycles)} dòng sắp đến hạn hoặc quá hạn` },
  { label: 'Chu kỳ nhập đã tính', value: num(counts.value.cycles), icon: 'mdi-calendar-refresh', color: 'primary', hint: `Từ ${num(counts.value.customers)} khách có lịch sử nhập` },
  { label: 'Cặp hàng hay mua kèm', value: num(counts.value.cobuy_rules), icon: 'mdi-cart-plus', color: 'info', hint: 'Dùng để gợi ý thêm hàng khi lên đơn' },
  { label: 'Khách đã có "khẩu vị"', value: num(counts.value.profiles), icon: 'mdi-account-heart', color: 'success', hint: `${num(counts.value.lines)} dòng sản phẩm, ${num(counts.value.vector_lines)} dòng đã có vector` },
])

const metrics: { value: TrendMetric; short: string; title: string }[] = [
  { value: 'due_customers', short: 'Cần nhắc', title: 'Khách cần nhắc nhập' },
  { value: 'cycles', short: 'Chu kỳ', title: 'Chu kỳ nhập đã tính' },
  { value: 'cobuy_rules', short: 'Mua kèm', title: 'Cặp hàng hay mua kèm' },
  { value: 'profiles', short: 'Khẩu vị', title: 'Khách đã có "khẩu vị"' },
]
const metric = ref<TrendMetric>('due_customers')
const metricTitle = computed(() => metrics.find(m => m.value === metric.value)?.title || '')
const trend = computed(() => trendPoints(runs.value, metric.value))
const chartData = computed(() => {
  const color = String(theme.current.value.colors.primary || '#1976D2')
  return {
    labels: trend.value.map(p => shortTime(p.at)),
    datasets: [{ label: metricTitle.value, data: trend.value.map(p => p.value), borderColor: color, backgroundColor: color, borderWidth: 2, pointRadius: 4, pointHoverRadius: 6, tension: 0.3, fill: false }],
  }
})
const chartOptions = {
  responsive: true,
  maintainAspectRatio: false,
  interaction: { mode: 'index' as const, intersect: false },
  plugins: { legend: { display: false } },
  scales: { x: { grid: { display: false } }, y: { beginAtZero: true, ticks: { precision: 0 } } },
}

const cycleNames: Record<string, string> = { due_soon: 'Sắp đến hạn', overdue: 'Quá hạn', lapsed: 'Có vẻ đã ngừng nhập', not_due: 'Chưa đến hạn' }
const cycleColors: Record<string, string> = { due_soon: 'warning', overdue: 'error', lapsed: 'grey', not_due: 'success' }
const cycleName = (s: string) => cycleNames[s] || s
const cycleColor = (s: string) => cycleColors[s] || 'grey'
const cycles = ref<any[]>([])
const cycleCounts = ref<Record<string, number>>({})
const cycleLimit = ref(200)
const cycleStatus = ref('due')
const cycleQuery = ref('')
const cyclesLoading = ref(false)
const cyclesError = ref('')
const cycleFilters = computed(() => [
  { title: 'Cần nhắc', value: 'due', count: (cycleCounts.value.due_soon || 0) + (cycleCounts.value.overdue || 0) },
  { title: 'Quá hạn', value: 'overdue', count: cycleCounts.value.overdue || 0 },
  { title: 'Sắp đến hạn', value: 'due_soon', count: cycleCounts.value.due_soon || 0 },
  { title: 'Có vẻ đã ngừng nhập', value: 'lapsed', count: cycleCounts.value.lapsed || 0 },
  { title: 'Chưa đến hạn', value: 'not_due', count: cycleCounts.value.not_due || 0 },
  { title: 'Tất cả', value: '', count: null },
])
const cobuyRules = ref<any[]>([])
const cobuyLimit = ref(200)
const cobuyQuery = ref('')
const cobuySort = ref('pairs')
const cobuySorts = [
  { title: 'Nhập chung nhiều lần nhất', value: 'pairs' },
  { title: 'Tỉ lệ nhập kèm cao nhất', value: 'confidence' },
  { title: 'Gấp nhiều lần bình thường nhất', value: 'lift' },
]
const cobuyLoading = ref(false)
const cobuyError = ref('')

const scheduleOpen = ref(false)
const advanced = ref(false)
const savingSchedule = ref(false)
const scheduleError = ref('')
const schedule = ref({ enabled: false, time: '01:30', cron: '30 1 * * *' })

function toast(text: string, color = 'success') { snack.value = { show: true, text, color } }
function errText(e: any) { return e?.response?.data?.message || e?.response?.data?.error || e?.message || 'Lỗi' }
function pct(v: number) { return `${Math.round((v || 0) * 100)}%` }
function isValidDate(t?: string | null): t is string {
  return !!t && !String(t).startsWith('0001-') && Number.isFinite(new Date(t).getTime())
}
function formatDate(t?: string | null) {
  return isValidDate(t)
    ? new Intl.DateTimeFormat('vi-VN', { timeZone: 'Asia/Ho_Chi_Minh', year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date(t))
    : '—'
}
function formatTime(t?: string | null) {
  if (!isValidDate(t)) return '—'
  return new Intl.DateTimeFormat('vi-VN', { timeZone: 'Asia/Ho_Chi_Minh', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }).format(new Date(t))
}
function shortTime(t: string) {
  const parts = new Intl.DateTimeFormat('en-GB', { timeZone: 'Asia/Ho_Chi_Minh', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).formatToParts(new Date(t))
  const part = (type: string) => parts.find(p => p.type === type)?.value || ''
  return `${part('day')}/${part('month')} ${part('hour')}:${part('minute')}`
}
function isFailure(s?: string) { return ['error', 'failed', 'partial_error'].includes(s || '') }
function statusColor(s?: string) { return s === 'success' ? 'success' : isFailure(s) ? 'error' : s === 'running' ? 'info' : 'grey' }
function statusLabel(s?: string) { return s === 'success' ? 'Thành công' : isFailure(s) ? 'Lỗi' : s === 'running' ? 'Đang chạy' : s === 'cancelled' ? 'Đã huỷ' : 'Không rõ' }
function runDuration(r: RecommendRun) {
  if (!isValidDate(r.finished_at) || !isValidDate(r.started_at)) return '—'
  const s = Math.max(0, Math.round((new Date(r.finished_at).getTime() - new Date(r.started_at).getTime()) / 1000))
  if (!Number.isFinite(s)) return '—'
  return s >= 60 ? `${Math.floor(s / 60)} phút${s % 60 ? ` ${s % 60} giây` : ''}` : `${s} giây`
}
function runText(r: RecommendRun) {
  const s = parseRunSummary(r.summary)
  if (typeof s.due_customers !== 'number') return s.message || 'Đã làm mới dữ liệu gợi ý'
  return `${num(s.due_customers)} khách cần nhắc nhập · ${num(s.cycles)} chu kỳ · ${num(s.cobuy_rules)} cặp mua kèm · ${num(s.profiles)} khách có khẩu vị · ${num(s.purchases)} dòng lịch sử`
}

let loadSeq = 0
async function load() {
  if (disposed) return
  const seq = ++loadSeq
  const wasRunning = isRunning.value
  clearTimeout(pollTimer)
  loading.value = true
  loadError.value = ''
  const tenant = props.tenantId
  const allowAgents = canAgents.value
  const [runsRes, statusRes, settingsRes] = await Promise.allSettled([
    api.get<RecommendRun[]>(`/tenants/${tenant}/jobs/${props.job.id}/runs`),
    allowAgents ? api.get(`${base.value}/status`) : Promise.reject(new Error('ai_agents')),
    allowAgents ? api.get(`${base.value}/settings`) : Promise.reject(new Error('ai_agents')),
  ])
  if (disposed || seq !== loadSeq || tenant !== props.tenantId) return
  if (runsRes.status === 'fulfilled') runs.value = runsRes.value.data || []
  else loadError.value = 'Không tải được lịch sử chạy: ' + errText(runsRes.reason)
  if (statusRes.status === 'fulfilled') {
    status.value = statusRes.value.data.status || {}
    counts.value = statusRes.value.data.counts || {}
  } else if (allowAgents) {
    loadError.value = 'Không tải được số liệu: ' + errText(statusRes.reason)
  }
  if (settingsRes.status === 'fulfilled') {
    salesTenant.value = settingsRes.value.data.sales_tenant || ''
    savedSalesTenant.value = salesTenant.value
    salesAllowed.value = settingsRes.value.data.sales_tenants_allowed || []
    historyMonths.value = settingsRes.value.data.settings?.history_months || 0
  }
  loading.value = false
  if (wasRunning && !isRunning.value) {
    cycles.value = []
    cobuyRules.value = []
  }
  if (tab.value === 'cycles') void loadCycles()
  if (tab.value === 'cobuy') void loadCobuy()
  if (isRunning.value) pollTimer = setTimeout(() => void load(), 5000)
}

async function saveSalesTenant() {
  savingSales.value = true
  try {
    const { data } = await api.put(`${base.value}/sales-source`, { sales_tenant: salesTenant.value })
    salesTenant.value = data.sales_tenant || ''
    savedSalesTenant.value = salesTenant.value
    toast('Đã lưu. Áp dụng từ lần chạy tác vụ tiếp theo.')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    savingSales.value = false
  }
}

let cycleSeq = 0
let cycleTimer: ReturnType<typeof setTimeout> | undefined
async function loadCycles() {
  if (!canSeeCustomers.value) return
  const seq = ++cycleSeq
  cyclesLoading.value = true
  cyclesError.value = ''
  try {
    const { data } = await api.get(`${base.value}/cycles`, { params: { status: cycleStatus.value, q: cycleQuery.value || '' } })
    if (disposed || seq !== cycleSeq) return
    cycles.value = data.cycles || []
    cycleCounts.value = data.counts || {}
    cycleLimit.value = data.limit || 200
  } catch (e) {
    if (!disposed && seq === cycleSeq) cyclesError.value = errText(e)
  } finally {
    if (!disposed && seq === cycleSeq) cyclesLoading.value = false
  }
}
let cobuySeq = 0
let cobuyTimer: ReturnType<typeof setTimeout> | undefined
async function loadCobuy() {
  if (!canSeeCobuy.value) return
  const seq = ++cobuySeq
  cobuyLoading.value = true
  cobuyError.value = ''
  try {
    const { data } = await api.get(`${base.value}/cobuy`, { params: { q: cobuyQuery.value || '', sort: cobuySort.value } })
    if (disposed || seq !== cobuySeq) return
    cobuyRules.value = data.rules || []
    cobuyLimit.value = data.limit || 200
  } catch (e) {
    if (!disposed && seq === cobuySeq) cobuyError.value = errText(e)
  } finally {
    if (!disposed && seq === cobuySeq) cobuyLoading.value = false
  }
}
watch([cycleStatus, cycleQuery], () => { clearTimeout(cycleTimer); cycleTimer = setTimeout(loadCycles, 300) })
watch([cobuyQuery, cobuySort], () => { clearTimeout(cobuyTimer); cobuyTimer = setTimeout(loadCobuy, 300) })
watch(tab, (t) => {
  if (t === 'cycles' && !cycles.value.length) void loadCycles()
  if (t === 'cobuy' && !cobuyRules.value.length) void loadCobuy()
})

async function runNow() {
  if (starting.value || isRunning.value) return
  starting.value = true
  try {
    await api.post(`/tenants/${props.tenantId}/jobs/${props.job.id}/trigger`)
    toast('Đã bắt đầu chạy. Trang tự cập nhật khi xong.')
    tab.value = 'history'
  } catch (e: any) {
    toast(e?.response?.status === 409 ? 'Đang có một lần chạy khác, chờ xong rồi thử lại.' : errText(e), 'error')
  } finally {
    starting.value = false
    await load()
  }
}

function openSchedule() {
  const cron = props.job.schedule_cron || '30 1 * * *'
  const time = cronDailyTime(cron)
  schedule.value = { enabled: !!props.job.is_active, time: time || '01:30', cron }
  advanced.value = !time
  scheduleError.value = ''
  scheduleOpen.value = true
}
function useDailyTime() {
  schedule.value.time = cronDailyTime(schedule.value.cron) || '01:30'
  advanced.value = false
}
async function saveSchedule() {
  const cron = advanced.value ? schedule.value.cron.trim() : dailyTimeCron(schedule.value.time)
  if (!cron) {
    scheduleError.value = 'Hãy chọn giờ chạy.'
    return
  }
  savingSchedule.value = true
  scheduleError.value = ''
  try {
    const { data } = await api.put(`${base.value}/schedule`, { enabled: schedule.value.enabled, cron, job_id: props.job.id })
    scheduleOpen.value = false
    toast('Đã lưu lịch chạy')
    if (data.job_id && data.job_id !== props.job.id) {
      const { data: other } = await api.get(`/tenants/${props.tenantId}/jobs/${data.job_id}`)
      await router.replace(`/${props.tenantId}/jobs/${data.job_id}`)
      emit('updated', other)
      return
    }
    emit('updated', { ...props.job, is_active: data.enabled, schedule_cron: data.cron })
  } catch (e) {
    scheduleError.value = errText(e)
  } finally {
    savingSchedule.value = false
  }
}

watch(() => [props.tenantId, props.job.id], () => {
  runs.value = []; status.value = {}; counts.value = {}; cycles.value = []; cobuyRules.value = []
  salesTenant.value = ''; savedSalesTenant.value = ''; salesAllowed.value = []
  tab.value = canSeeCustomers.value ? 'cycles' : canSeeCobuy.value ? 'cobuy' : 'history'
  void load()
}, { immediate: true })
onUnmounted(() => { disposed = true; clearTimeout(pollTimer); clearTimeout(cycleTimer); clearTimeout(cobuyTimer) })
</script>

<style scoped>
.rec-job { min-width: 0; max-width: 100%; }
.job-header { display: flex; justify-content: space-between; align-items: center; gap: 16px; flex-wrap: wrap; }
.job-header h1 { overflow-wrap: anywhere; }
.min-width-0 { min-width: 0; }
.info-grid, .scorecards { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 24px; }
.info-label { color: rgb(var(--v-theme-on-surface), .6); font-size: 14px; margin-bottom: 5px; }
.stat-content { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.stat-value { font-size: 24px; font-weight: 700; line-height: 1.3; }
.stat-content .v-icon { opacity: .65; }
.chart-box { height: 260px; }
.table-scroll { overflow-x: auto; -webkit-overflow-scrolling: touch; }
.rec-table :deep(th), .rec-table :deep(td) { white-space: nowrap; vertical-align: middle; }
.rec-table :deep(tbody tr), .rec-table :deep(tbody td) { height: 44px; }
.rec-table :deep(td.table-empty-cell) { white-space: normal; }
.history-table :deep(th) { white-space: nowrap; }
.history-table :deep(td) { vertical-align: middle; padding-top: 10px !important; padding-bottom: 10px !important; }
.history-result { min-width: 280px; }
.cell-ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cell-customer { max-width: clamp(160px, 18vw, 240px); }
.cell-line { max-width: clamp(160px, 20vw, 260px); }
.tabular { font-variant-numeric: tabular-nums; }
.search-field { flex: 0 0 260px; max-width: 100%; }
.sort-select { flex: 0 1 285px; min-width: 220px; max-width: 100%; }
.error-text { white-space: pre-wrap; overflow-wrap: anywhere; }
.empty-state { padding: 36px 16px; display: flex; align-items: center; justify-content: center; flex-direction: column; gap: 12px; text-align: center; }
@media (max-width: 960px) { .info-grid, .scorecards { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; } }
@media (max-width: 600px) { .search-field { flex: 1 1 100%; } .sort-select { flex: 1 1 100%; min-width: 0; } }
@media (max-width: 480px) { .job-header h1 { font-size: 20px !important; } .info-grid, .scorecards { gap: 12px; } .info-label { font-size: 12px; } }
</style>
