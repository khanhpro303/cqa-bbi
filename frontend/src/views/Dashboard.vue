<template>
  <div class="home">
    <ModuleHero scene="dashboard" :title="$t('dashboard')" />

    <!-- Demo Reset Banner -->
    <v-alert v-if="demoStatus && demoStatus.is_demo" type="warning" variant="tonal" density="compact">
      <div class="home-demo">
        <v-icon size="small" aria-hidden="true">mdi-information</v-icon>
        <span>Bạn đang sử dụng dữ liệu demo. Khi sẵn sàng, hãy xóa để bắt đầu với dữ liệu thật.</span>
        <v-btn v-if="authStore.tenantPerms.role === 'owner'" color="error" variant="text" size="small" class="text-none" @click="resetDialog = true">
          <v-icon start size="small">mdi-delete</v-icon>
          Xóa dữ liệu demo
        </v-btn>
      </div>
    </v-alert>

    <!-- Reset confirm dialog -->
    <v-dialog v-model="resetDialog" max-width="480">
      <v-card class="cqa-dialog">
        <v-card-title class="text-error">Xóa toàn bộ dữ liệu demo</v-card-title>
        <v-card-text>
          <v-alert type="error" variant="tonal" class="mb-3">
            Tất cả dữ liệu sẽ bị xóa bao gồm: kênh chat, tin nhắn, công việc, kết quả đánh giá, nhật ký chi phí. Chỉ giữ lại danh sách thành viên.
          </v-alert>
          <div class="text-body-2">Hành động này không thể hoàn tác. Bạn có chắc chắn?</div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="resetDialog = false">Hủy</v-btn>
          <v-btn color="error" variant="flat" :loading="resettingDemo" @click="resetDemo">Xóa tất cả</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- The company: its photos, and beside them the switch of every bot -->
    <div class="home-top" :class="{ 'home-top--split': canViewChatbot }">
      <BannerCarousel
        :images="bannerImages"
        :loading="!dashboardLoaded"
        :can-edit="isAdmin"
        :tenant-id="tenantId"
        @update:images="onBannerImagesUpdated"
      />
      <AgentSwitchCard
        v-if="canViewChatbot"
        :active="chatbotActive"
        :loaded="chatbotStatusLoaded"
        :loading="chatbotStatusLoading"
        :failed="chatbotStatusError"
        :busy="togglingChatbot"
        :can-toggle="canToggleChatbot"
        @toggle="askToggleChatbot"
        @retry="fetchChatbotStatus"
      />
    </div>

    <AgentSwitchDialog
      v-if="canViewChatbot"
      v-model="confirmChatbot"
      :tenant-id="tenantId"
      :turn-on="pendingChatbot"
      :busy="togglingChatbot"
      @confirm="toggleChatbot"
    />

    <!-- The range and the numbers. Messages (30 days), jobs and channels do not follow the range. -->
    <v-card class="cqa-floating home-overview">
      <v-progress-linear v-if="isRefreshing" class="home-refresh" indeterminate color="primary" height="2" aria-hidden="true" />
      <div class="home-range">
        <ViewModeToggle :model-value="datePreset ?? ''" :label="$t('dash_range')" :options="datePresets" @update:model-value="choosePreset" />
        <div class="home-days">
          <v-text-field v-model="dateFrom" type="date" :aria-label="$t('date_from')" density="compact" hide-details @change="applyCustomDates" />
          <span aria-hidden="true">–</span>
          <v-text-field v-model="dateTo" type="date" :aria-label="$t('date_to')" density="compact" hide-details @change="applyCustomDates" />
        </div>
        <p v-if="dateRangeInvalid" class="cqa-state is-error" role="status">
          {{ $t('dashboard_date_range_invalid') }}
        </p>
      </div>
      <HomeFigures :stats="stats" :channels="channelCounts" :total-messages="totalMessages" :cost="vnd(costPeriod)" :loading="showInitialSkeleton" />
    </v-card>

    <div class="home-work">
      <!-- Recent Activity (QC + Classification mixed) -->
      <div class="home-cell">
        <v-card class="dashboard-chart home-activity" data-testid="dashboard-activity">
          <div ref="activityHeaderRef" class="dashboard-chart__heading">
            <span class="dashboard-chart__icon" aria-hidden="true"><v-icon size="20">mdi-bell-ring</v-icon></span>
            <h2>{{ $t('recent_activity') }}</h2>
          </div>
          <div v-if="showInitialSkeleton" class="activity-list" role="status" :aria-label="$t('loading')">
            <div v-for="(widthPct, idx) in activitySkeletonWidths" :key="idx" class="activity-skel">
              <span class="dash-skel" style="width: 28px; height: 28px; border-radius: 9px;" />
              <span class="dash-skel dash-skel--pill" :style="{ width: `${widthPct}%`, height: '14px' }" />
              <span class="dash-skel dash-skel--pill ms-auto" style="width: 50px; height: 12px;" />
            </div>
          </div>
          <div
            v-else-if="recentActivity.length"
            ref="activityListRef"
            class="activity-list"
            :style="{ gap: `${activityRowGap}px` }"
          >
            <component
              :is="item.conversation_id ? 'button' : 'div'"
              v-for="item in recentActivity"
              :key="item.id"
              :type="item.conversation_id ? 'button' : undefined"
              class="activity-row"
              :class="item._type === 'qc' ? (item.severity === 'NGHIEM_TRONG' ? 'is-error' : 'is-warning') : 'is-class'"
              @click="goToConversation(item.conversation_id, item._type === 'qc' ? 'evaluation' : 'classification')"
            >
              <span class="activity-mark" aria-hidden="true">
                <v-icon size="18">{{ item._type === 'qc' ? 'mdi-alert-circle-outline' : 'mdi-tag-outline' }}</v-icon>
              </span>
              <!-- QC Alert row -->
              <template v-if="item._type === 'qc'">
                <span class="cqa-pill activity-badge flex-shrink-0" :class="item.severity === 'NGHIEM_TRONG' ? 'is-error' : 'is-warning'">
                  {{ item.severity === 'NGHIEM_TRONG' ? 'Nghiêm trọng' : 'Cần cải thiện' }}
                </span>
                <span class="activity-evidence" :title="evidencePreview(item.evidence) || item.rule_name">{{ evidencePreview(item.evidence) || item.rule_name }}</span>
              </template>
              <!-- Classification row -->
              <template v-else>
                <span class="activity-customer" :title="item.customer_name || '—'">{{ item.customer_name || '—' }}</span>
                <span class="activity-tag">
                  <span class="activity-label flex-shrink-0">Phân loại:</span>
                  <span class="cqa-pill activity-class-chip" :title="item.rule_name">
                    <span class="activity-class-chip__text">{{ item.rule_name }}</span>
                  </span>
                </span>
              </template>
              <span class="activity-time flex-shrink-0">{{ timeAgo(item.created_at) }}</span>
            </component>
          </div>
          <div v-else class="cqa-empty home-activity__empty">
            <v-icon size="40" color="success" aria-hidden="true">mdi-check-circle</v-icon>
            <span>Chưa có hoạt động nào trong khoảng thời gian này.</span>
          </div>
        </v-card>
      </div>

      <!-- AI Cost + Service Status -->
      <div class="home-cell">
        <div ref="rightContentRef" class="home-side">
          <!-- AI Cost Summary -->
          <v-card class="dashboard-chart dashboard-chart--cost home-cost" data-testid="dashboard-cost">
            <div class="dashboard-chart__heading">
              <span class="dashboard-chart__icon" aria-hidden="true"><v-icon size="20">mdi-currency-usd</v-icon></span>
              <h2>{{ $t('ai_cost') }}</h2>
            </div>
            <dl class="home-cost__totals">
              <div v-for="total in costTotals" :key="total.label">
                <dt>{{ $t(total.label) }}</dt>
                <dd v-if="showInitialSkeleton" class="dash-skel-line" aria-hidden="true">
                  <span class="dash-skel" style="width: 88px; height: 0.85em;" />
                </dd>
                <dd v-else>{{ vnd(total.usd) }}</dd>
              </div>
            </dl>

            <!-- Cost by day table -->
            <div v-if="showInitialSkeleton" role="status" :aria-label="$t('loading')">
              <div v-for="n in 6" :key="n" class="home-cost__skel">
                <span class="dash-skel dash-skel--pill" style="width: 58px; height: 13px;" />
                <span class="dash-skel dash-skel--pill" style="width: 46px; height: 13px;" />
                <span class="dash-skel dash-skel--pill" style="width: 70px; height: 13px;" />
              </div>
            </div>
            <v-table v-else-if="costByDay.length" density="compact" class="cqa-keep-table home-cost__days">
              <thead>
                <tr>
                  <th>{{ $t('date') }}</th>
                  <th class="text-right">Tokens</th>
                  <th class="text-right">{{ $t('cost') }} (VNĐ)</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="day in costByDay.slice(0, 7)" :key="day.date">
                  <td>{{ formatDashboardDate(day.date, true) }}</td>
                  <td class="text-right">{{ (day.input_tokens + day.output_tokens).toLocaleString('vi-VN') }}</td>
                  <td class="text-right">{{ vnd(day.total_cost) }}</td>
                </tr>
              </tbody>
            </v-table>
            <div v-else class="home-cost__empty">{{ $t('no_data') }}</div>
          </v-card>

          <!-- Service Status -->
          <v-card class="dashboard-chart home-services" data-testid="dashboard-services">
            <div class="dashboard-chart__heading">
              <span class="dashboard-chart__icon" aria-hidden="true"><v-icon size="20">mdi-check-circle</v-icon></span>
              <h2>{{ $t('service_status') }}</h2>
            </div>
            <ul role="list">
              <li v-for="svc in services" :key="svc.name">
                <span>{{ svc.name }}</span>
                <span class="cqa-pill" :class="svc.ok ? 'is-success' : 'is-error'">{{ svc.ok ? $t('normal') : $t('error') }}</span>
              </li>
            </ul>
          </v-card>
        </div>
      </div>
    </div>

    <!-- Charts Row -->
    <div class="home-charts" :class="{ 'home-charts--pair': authStore.canView('logs') }">
      <v-card class="dashboard-chart">
        <div class="dashboard-chart__heading">
          <span class="dashboard-chart__icon" aria-hidden="true">
            <v-icon size="20">mdi-message-text-clock-outline</v-icon>
          </span>
          <h2>{{ $t('messages_by_day') }}</h2>
        </div>
        <DashboardChartSkeleton
          v-if="showInitialSkeleton"
          variant="line"
          :legend-count="3"
          :label="$t('loading')"
        />
        <DailyTrendChart
          v-else-if="messagesByDay.length"
          :label="$t('messages_by_day')"
          :dates="messageDates"
          :series="messageSeries"
        />
        <div v-else class="dashboard-chart__state">
          <v-icon size="28" aria-hidden="true">mdi-chart-box-outline</v-icon>
          <span>{{ $t('no_data') }}</span>
        </div>
      </v-card>
      <AiCostCarousel v-if="authStore.canView('logs')" :tenant-id="tenantId" :exchange-rate="exchangeRate" />
    </div>

    <SePayCashflowCard
      v-if="showSePay && dashboardRange"
      :key="tenantId"
      :tenant-id="tenantId"
      :range="dashboardRange"
      :can-configure="authStore.canView('settings')"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useChatbotStore } from '../stores/chatbot'
import AgentSwitchCard from '../components/dashboard/AgentSwitchCard.vue'
import AiCostCarousel from '../components/dashboard/AiCostCarousel.vue'
import AgentSwitchDialog from '../components/ai-agents/AgentSwitchDialog.vue'
import BannerCarousel from '../components/dashboard/BannerCarousel.vue'
import type { TenantBanner } from '../components/dashboard/banners'
import DailyTrendChart from '../components/dashboard/DailyTrendChart.vue'
import DashboardChartSkeleton from '../components/dashboard/DashboardChartSkeleton.vue'
import HomeFigures from '../components/dashboard/HomeFigures.vue'
import SePayCashflowCard from '../components/dashboard/SePayCashflowCard.vue'
import {
  BASE_ACTIVITY_ROW_GAP,
  DEFAULT_ACTIVITY_LIMIT,
  DEFAULT_ACTIVITY_ROW_HEIGHT,
  computeActivityCapacity,
} from '../components/dashboard/activityLayout'
import {
  readCachedBannerImages,
  readCachedDemoStatus,
  writeCachedBannerImages,
  writeCachedDemoStatus,
} from '../components/dashboard/dashboardCache'
import { formatDashboardDate } from '../components/dashboard/chartDate'
import { evidencePreview } from '../utils/evidence-transcript'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import ViewModeToggle from '../components/ViewModeToggle.vue'
import '../components/dashboard/dashboard-charts.css'
import '../components/dashboard/dashboard-skeleton.css'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)

const authStore = useAuthStore()
const showSePay = computed(() => !!tenantId.value && authStore.canView('jobs'))
const chatbotStore = useChatbotStore()
const isAdmin = computed(() => {
  const role = authStore.tenantPerms.role
  return role === 'owner' || role === 'admin'
})

const canViewChatbot = computed(() => authStore.canView('ai_engines'))
const chatbotActive = computed(() => chatbotStore.isActive(tenantId.value))
// Whoever may edit AI Engines can stop the agents. Starting them asks for the
// same grant as the switch on the AI Agents page.
const canToggleChatbot = computed(() => authStore.canEdit('ai_engines') &&
  (chatbotActive.value || (isAdmin.value && authStore.canEdit('ai_agent_management'))))
const chatbotStatusLoaded = computed(() => chatbotStore.isLoaded(tenantId.value))
const chatbotStatusLoading = computed(() => chatbotStore.isLoading(tenantId.value))
const chatbotStatusError = computed(() => chatbotStore.hasError(tenantId.value))
const togglingChatbot = computed(() => chatbotStore.isMutating(tenantId.value))

async function fetchChatbotStatus() {
  if (!canViewChatbot.value) return
  await chatbotStore.fetchStatus(tenantId.value)
}

// Permissions can arrive after mount; load as soon as the panel becomes visible.
watch([tenantId, canViewChatbot], ([id, canView]) => {
  if (id && canView) fetchChatbotStatus()
}, { immediate: true })

const confirmChatbot = ref(false)
const pendingChatbot = ref(false)

function askToggleChatbot(value: boolean) {
  if (!canToggleChatbot.value || value === chatbotActive.value) return
  pendingChatbot.value = value
  confirmChatbot.value = true
}

async function toggleChatbot() {
  try {
    await chatbotStore.updateStatus(tenantId.value, pendingChatbot.value)
    confirmChatbot.value = false
  } catch (e: any) {
    alert(t('chatbot_toggle_error') + ': ' + (e.response?.data?.error || e.message))
  }
}

const stats = ref([
  { label: 'total_conversations', value: 0, icon: 'mdi-message-text', color: 'primary' },
  { label: 'issues_today', value: 0, icon: 'mdi-alert-circle', color: 'error' },
  { label: 'active_jobs', value: 0, icon: 'mdi-briefcase-check', color: 'success' },
  { label: 'active_channels', value: 0, icon: 'mdi-connection', color: 'info' },
])

const qcAlerts = ref<any[]>([])
const classRecent = ref<any[]>([])
const activityHeaderRef = ref<HTMLElement | null>(null)
const activityListRef = ref<HTMLElement | null>(null)
const rightContentRef = ref<HTMLElement | null>(null)
const activityLimit = ref(DEFAULT_ACTIVITY_LIMIT)
const activityRowGap = ref(BASE_ACTIVITY_ROW_GAP)

const allRecentActivity = computed(() => {
  const qc = qcAlerts.value.map(a => ({ ...a, _type: 'qc' }))
  const cls = classRecent.value.map(a => ({ ...a, _type: 'class' }))
  return [...qc, ...cls]
    .sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
})

const recentActivity = computed(() =>
  allRecentActivity.value.slice(0, activityLimit.value)
)

const costPeriod = ref(0)
const costToday = ref(0)
const costMonth = ref(0)
const costByDay = ref<any[]>([])
const costTotals = computed(() => [
  { label: 'cost_today', usd: costToday.value },
  { label: 'cost_this_month', usd: costMonth.value },
])
const exchangeRate = ref(26000)
const vnd = (usd: number) => `${Math.round(usd * exchangeRate.value).toLocaleString('vi-VN')}đ`
const bannerImages = ref<TenantBanner[]>(readCachedBannerImages(tenantId.value))
const dashboardLoaded = ref(false)
const dashboardLoading = ref(true)
const showInitialSkeleton = computed(() => !dashboardLoaded.value && dashboardLoading.value)
const isRefreshing = computed(() => dashboardLoaded.value && dashboardLoading.value)
const activitySkeletonWidths = [62, 74, 54, 68, 58]
const services = ref([
  { name: 'API Server', ok: true },
  { name: 'Database', ok: true },
  { name: 'Scheduler', ok: true },
])
const messagesByDay = ref<any[]>([])
const channelCounts = ref<any[]>([])
const totalMessages = computed(() => messagesByDay.value.reduce((sum, d) => sum + (d.count || 0), 0))

function onBannerImagesUpdated(images: TenantBanner[]) {
  bannerImages.value = images
  writeCachedBannerImages(tenantId.value, images)
}

// Date filter + presets
const now = new Date()
const dateFrom = ref(formatDate(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 27)))
const dateTo = ref(formatDate(now))
const datePreset = ref<string | null>('28days')
const dashboardRange = ref<{ from?: string; to?: string } | null>(null)
const dateRangeInvalid = computed(() => !!dateFrom.value && !!dateTo.value && dateFrom.value > dateTo.value)

const datePresets = [
  { label: 'Hôm nay', value: 'today' },
  { label: '7 ngày', value: '7days' },
  { label: '28 ngày', value: '28days' },
  { label: 'Tháng này', value: 'month' },
  { label: 'Quý này', value: 'quarter' },
  { label: 'Năm này', value: 'year' },
]

function formatDate(d: Date) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

function applyPreset(preset: string) {
  const d = new Date()
  const y = d.getFullYear()
  const m = d.getMonth()
  dateTo.value = formatDate(d)

  switch (preset) {
    case 'today':
      dateFrom.value = formatDate(new Date(y, m, d.getDate()))
      break
    case '7days':
      dateFrom.value = formatDate(new Date(y, m, d.getDate() - 6))
      break
    case '28days':
      dateFrom.value = formatDate(new Date(y, m, d.getDate() - 27))
      break
    case 'week': {
      const day = d.getDay() || 7
      dateFrom.value = formatDate(new Date(y, m, d.getDate() - day + 1))
      break
    }
    case 'month':
      dateFrom.value = formatDate(new Date(y, m, 1))
      break
    case 'quarter': {
      const qm = Math.floor(m / 3) * 3
      dateFrom.value = formatDate(new Date(y, qm, 1))
      break
    }
    case 'year':
      dateFrom.value = formatDate(new Date(y, 0, 1))
      break
  }
  loadDashboard()
}

function choosePreset(preset: string) {
  datePreset.value = preset
  applyPreset(preset)
}

function applyCustomDates() {
  datePreset.value = null
  if (!dateRangeInvalid.value) loadDashboard()
}

const messageDates = computed(() => messagesByDay.value.map(day => day.date))
const messageSeries = computed(() => [
  { label: t('total_messages'), values: messagesByDay.value.map(day => day.count) },
  { label: t('dashboard_chat_count'), values: messagesByDay.value.map(day => day.chat_count || 0) },
  { label: t('dashboard_staff_replies'), values: messagesByDay.value.map(day => day.reply_count || 0) },
])

let dashboardRequestId = 0

async function loadDashboard() {
  const id = tenantId.value
  if (!id) return
  const requestId = ++dashboardRequestId
  dashboardLoading.value = true
  try {
    const params: { from?: string; to?: string } = dateRangeInvalid.value ? { ...dashboardRange.value } : {}
    if (!dateRangeInvalid.value) {
      if (dateFrom.value) params.from = dateFrom.value
      if (dateTo.value) params.to = dateTo.value
    }
    dashboardRange.value = params

    const { data } = await api.get(`/tenants/${id}/dashboard`, { params })
    if (requestId !== dashboardRequestId || tenantId.value !== id) return

    stats.value[0].value = data.total_conversations
    stats.value[1].value = data.issues_today
    stats.value[2].value = data.active_jobs
    stats.value[3].value = data.active_channels

    costPeriod.value = data.cost_period ?? data.cost_today ?? 0
    costToday.value = data.cost_today || 0
    costMonth.value = data.cost_this_month || 0
    costByDay.value = data.cost_by_day || []
    exchangeRate.value = data.exchange_rate || 26000
    onBannerImagesUpdated(data.banners ?? [])

    qcAlerts.value = data.qc_alerts || []
    classRecent.value = data.classification_recent || []
    messagesByDay.value = data.messages_by_day || []
    channelCounts.value = data.conversations_by_channel || []
    dashboardLoaded.value = true
  } catch {
    // Dashboard data not available yet
  } finally {
    if (requestId === dashboardRequestId) dashboardLoading.value = false
  }
}

// Demo data state
const demoStatus = ref<{ has_data: boolean; is_demo: boolean } | null>(readCachedDemoStatus(tenantId.value))
const resettingDemo = ref(false)
const resetDialog = ref(false)

async function loadDemoStatus() {
  const id = tenantId.value
  if (!id) return
  try {
    const { data } = await api.get(`/tenants/${id}/demo/status`)
    if (tenantId.value !== id) return
    demoStatus.value = data
    if (data && typeof data.is_demo === 'boolean') {
      writeCachedDemoStatus(id, data)
    }
  } catch { /* ignore */ }
}

async function resetDemo() {
  if (authStore.tenantPerms.role !== 'owner') return
  resettingDemo.value = true
  try {
    await api.delete(`/tenants/${tenantId.value}/demo/reset`)
    resetDialog.value = false
    await loadDemoStatus()
    await loadDashboard()
  } catch (e: any) {
    alert(e.response?.data?.error || 'Reset failed')
  } finally {
    resettingDemo.value = false
  }
}

watch(tenantId, (id) => {
  if (!id) return
  bannerImages.value = readCachedBannerImages(id)
  demoStatus.value = readCachedDemoStatus(id)
  dashboardLoaded.value = false
  for (const stat of stats.value) stat.value = 0
  costPeriod.value = 0
  costToday.value = 0
  costMonth.value = 0
  costByDay.value = []
  exchangeRate.value = 26000
  qcAlerts.value = []
  classRecent.value = []
  activityLimit.value = DEFAULT_ACTIVITY_LIMIT
  activityRowGap.value = BASE_ACTIVITY_ROW_GAP
  messagesByDay.value = []
  channelCounts.value = []
  loadDemoStatus()
  loadDashboard()
})

let activityResizeObserver: ResizeObserver | null = null

function updateActivityCapacity() {
  const headerEl = activityHeaderRef.value
  const listEl = activityListRef.value
  const rightEl = rightContentRef.value
  if (!headerEl || !listEl || !rightEl) {
    activityLimit.value = DEFAULT_ACTIVITY_LIMIT
    activityRowGap.value = BASE_ACTIVITY_ROW_GAP
    return
  }

  const activityCardEl = headerEl.parentElement
  const activityColEl = activityCardEl?.parentElement
  const rightColEl = rightEl.parentElement
  if (!activityCardEl || !activityColEl || !rightColEl) {
    activityLimit.value = DEFAULT_ACTIVITY_LIMIT
    activityRowGap.value = BASE_ACTIVITY_ROW_GAP
    return
  }

  const leftColRect = activityColEl.getBoundingClientRect()
  const rightColRect = rightColEl.getBoundingClientRect()
  const rightRect = rightEl.getBoundingClientRect()
  const isSideBySide =
    rightRect.height > 0 &&
    leftColRect.width > 0 &&
    rightColRect.width > 0 &&
    Math.abs(leftColRect.top - rightColRect.top) < 8 &&
    (rightColRect.left >= leftColRect.right - 8 || leftColRect.left >= rightColRect.right - 8)

  if (!isSideBySide) {
    activityLimit.value = DEFAULT_ACTIVITY_LIMIT
    activityRowGap.value = BASE_ACTIVITY_ROW_GAP
    return
  }

  const cardRect = activityCardEl.getBoundingClientRect()
  const listRect = listEl.getBoundingClientRect()
  const cardStyle = typeof getComputedStyle === 'function' ? getComputedStyle(activityCardEl) : null
  const paddingBottom = cardStyle ? parseFloat(cardStyle.paddingBottom) : NaN
  const borderBottom = cardStyle ? parseFloat(cardStyle.borderBottomWidth) : NaN
  const bottomChrome =
    (Number.isFinite(paddingBottom) ? paddingBottom : 16) +
    (Number.isFinite(borderBottom) ? borderBottom : 0)
  const topChrome = Math.max(0, listRect.top - cardRect.top)

  const firstRow = listEl.querySelector('.activity-row') as HTMLElement | null
  const measuredRowHeight = firstRow ? firstRow.getBoundingClientRect().height : 0
  const rowHeight = measuredRowHeight > 0 ? measuredRowHeight : DEFAULT_ACTIVITY_ROW_HEIGHT

  const { limit, rowGap } = computeActivityCapacity({
    isSideBySide,
    rightColumnHeight: rightRect.height,
    topChromeHeight: topChrome,
    bottomChromeHeight: bottomChrome,
    rowHeight,
    totalItems: allRecentActivity.value.length,
  })
  activityLimit.value = limit
  activityRowGap.value = rowGap
}

watch(
  [dashboardLoaded, () => costByDay.value.length, () => allRecentActivity.value.length],
  () => {
    updateActivityCapacity()
  },
  { flush: 'post' }
)

onMounted(() => {
  loadDemoStatus()
  loadDashboard()
  if (typeof ResizeObserver !== 'undefined') {
    activityResizeObserver = new ResizeObserver(() => {
      updateActivityCapacity()
    })
    if (rightContentRef.value) activityResizeObserver.observe(rightContentRef.value)
    if (activityHeaderRef.value) activityResizeObserver.observe(activityHeaderRef.value)
  }
})

onBeforeUnmount(() => {
  activityResizeObserver?.disconnect()
  activityResizeObserver = null
})

function timeAgo(dateStr: string) {
  const diff = Date.now() - new Date(dateStr).getTime()
  const mins = Math.floor(diff / 60000)
  if (mins < 60) return `${mins} phút trước`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours} giờ trước`
  return `${Math.floor(hours / 24)} ngày trước`
}

function goToConversation(convId: string, tab?: string) {
  if (convId) {
    const query: Record<string, string> = { conv: convId }
    if (tab) query.tab = tab
    router.push({ path: `/${tenantId.value}/messages`, query })
  }
}
</script>

<style scoped>
/* Parts are sized by the width of the page, not of the window: the assistant's
   panel can take a third of it (DESIGN.md). */
.home { --home-gap: 20px; container: home / inline-size; display: flex; flex-direction: column; gap: var(--home-gap); letter-spacing: normal; }
.home > :first-child, .home .cqa-floating { margin-bottom: 0; }
.home-top, .home-work, .home-charts, .home-side { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--home-gap); }
.home-cell { min-width: 0; }
/* Their rows already stretch them. */
.home-charts > .dashboard-chart { height: auto; }

.home-demo { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; font-size: 0.875rem; line-height: 1.5; }
.home-demo > span { flex: 1 1 240px; color: rgb(var(--v-theme-on-surface)); }

/* ---------- Range ---------- */
.home-refresh { position: absolute; inset: 0 0 auto; z-index: 1; }
.home-range {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 16px;
  padding: 14px 20px;
  border-bottom: 1px solid var(--cqa-line);
}
.home-range > p { flex-basis: 100%; margin: 0; font-size: 0.8125rem; }
.home-days { display: flex; align-items: center; gap: 8px; color: var(--cqa-muted); }
.home-days > .v-text-field { width: 150px; }
.home-days :deep(.v-field) { border-radius: 10px; font-size: 0.875rem; --v-field-padding-start: 12px; --v-field-padding-end: 8px; }
.home-days :deep(input::-webkit-calendar-picker-indicator) { opacity: 0.65; cursor: pointer; }
/* iOS zooms into a field with smaller text, and writes its dates longer ("28 thg 11, 2026"). */
@media (pointer: coarse) {
  .home-days > .v-text-field { width: 160px; }
  .home-days :deep(.v-field) { font-size: 1rem; --v-field-padding-end: 4px; }
}

/* ---------- Recent activity ---------- */
.home-activity.v-card { --chart-accent: rgb(var(--v-theme-primary)); --chart-tint: rgba(var(--v-theme-primary), 0.1); }
.home-activity__empty { flex: 1; justify-content: center; }
.activity-list { display: flex; flex: 1; flex-direction: column; gap: 4px; min-width: 0; container: activity / inline-size; }
.activity-skel { display: flex; align-items: center; gap: 10px; min-height: 40px; padding: 6px 8px; }
.activity-row {
  --tone: var(--v-theme-on-surface);
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
  min-height: 40px;
  padding: 6px 8px;
  border: 0;
  border-radius: 10px;
  background: transparent;
  color: inherit;
  font: inherit;
  font-size: 0.875rem;
  line-height: 1.4;
  text-align: start;
}
.activity-row.is-error { --tone: var(--v-theme-error); }
.activity-row.is-warning { --tone: var(--v-theme-warning); }
.activity-row.is-class { --tone: 126, 87, 194; }
button.activity-row { cursor: pointer; transition: background-color 0.15s ease; }
button.activity-row:hover { background: rgba(var(--tone), 0.08); }
button.activity-row:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.activity-mark {
  display: grid;
  place-items: center;
  flex: none;
  width: 28px;
  height: 28px;
  border-radius: 9px;
  background: rgba(var(--tone), 0.12);
  color: color-mix(in srgb, rgb(var(--tone)) 70%, rgb(var(--v-theme-on-surface)));
}
.activity-badge { white-space: nowrap; }
.activity-evidence, .activity-customer, .activity-class-chip__text { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.activity-evidence { flex: 1 1 0%; }
.activity-customer { flex: 0 1 auto; max-width: clamp(72px, 34%, 220px); font-weight: 600; }
.activity-tag { display: flex; flex: 1 1 0%; align-items: center; gap: 6px; min-width: 0; }
.activity-label, .activity-time { color: var(--cqa-muted); font-size: 0.75rem; white-space: nowrap; }
.activity-class-chip { --tone: 126, 87, 194; min-width: 0; }
.activity-time { padding-inline-start: 4px; font-variant-numeric: tabular-nums; }
/* A phone: who or how bad, and when, over the words themselves. */
@container activity (max-width: 440px) {
  .activity-row { display: grid; grid-template-columns: 28px minmax(0, 1fr) auto; gap: 4px 10px; padding: 10px 6px; }
  .activity-mark { grid-row: 1 / span 2; align-self: start; }
  .activity-badge { grid-area: 1 / 2; justify-self: start; }
  .activity-customer { grid-area: 1 / 2; max-width: none; }
  .activity-time { grid-area: 1 / 3; }
  .activity-evidence, .activity-tag { grid-area: 2 / 2 / auto / -1; }
  .activity-evidence { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; white-space: normal; overflow-wrap: anywhere; }
}

/* ---------- AI cost ---------- */
.home-cost.v-card { height: auto; }
/* Side by side, or one under the other when an amount is too long. */
.home-cost__totals { display: flex; flex-wrap: wrap; gap: 10px; margin: 0 0 8px; }
.home-cost__totals > div { flex: 1 1 calc(50% - 5px); padding: 12px 14px; border-radius: var(--cqa-radius-inner); background: var(--cqa-tint); }
.home-cost__totals dt { color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }
.home-cost__totals dd { margin: 2px 0 0; font-size: clamp(1rem, 5cqi, 1.25rem); font-weight: 700; line-height: 1.3; letter-spacing: -0.01em; font-variant-numeric: tabular-nums; white-space: nowrap; }
.home-cost__days { background: transparent; font-variant-numeric: tabular-nums; }
.home-cost__days :is(th, td) { padding-inline: 14px !important; border-color: var(--cqa-line) !important; }
.home-cost__days th { color: var(--cqa-muted); font-size: 0.75rem !important; font-weight: 600 !important; }
.home-cost__days td { font-size: 0.8125rem; }
.home-cost__days td:last-child { font-weight: 600; }
.home-cost__days td:nth-child(2) { color: var(--cqa-muted); }
.home-cost__skel { display: flex; align-items: center; justify-content: space-between; height: 36px; padding: 0 14px; }
.home-cost__empty { padding: 16px; color: var(--cqa-muted); font-size: 0.8125rem; text-align: center; }

/* ---------- Services ---------- */
.home-services.v-card { --chart-accent: rgb(var(--v-theme-success)); --chart-tint: rgba(var(--v-theme-success), 0.12); height: auto; }
.home-services ul { display: grid; margin: 0; padding: 0; list-style: none; }
.home-services li { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: 40px; font-size: 0.875rem; }
.home-services li + li { border-top: 1px solid var(--cqa-line); }

@container home (min-width: 860px) {
  .home-top--split { grid-template-columns: minmax(0, 1fr) 320px; }
  .home-work { grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr); }
  .home-charts--pair { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
/* The ranges no longer fit: the fade says that there are more to the side. */
@container home (max-width: 490px) {
  .home-range > .view-mode-toggle { mask-image: linear-gradient(to right, #000 calc(100% - 28px), transparent); }
  /* Room at the end, so the last choice slides clear of the fade. */
  .home-range > .view-mode-toggle::after { content: ''; flex: 0 0 20px; }
}
@container home (max-width: 340px) { .home-cost__days :is(th, td) { padding-inline: 8px !important; } }
@container home (max-width: 600px) {
  .home-range { padding: 14px; }
  .home-days { width: 100%; }
  .home-days > .v-text-field { width: 0; flex: 1; }
}
@container home (max-width: 320px) {
  .home-days { flex-wrap: wrap; }
  .home-days > span { display: none; }
  .home-days > .v-text-field { flex-basis: 100%; }
}
@media (max-width: 599.98px) { .home { --home-gap: 16px; } }
</style>
