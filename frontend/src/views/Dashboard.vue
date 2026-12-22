<template>
  <div>
    <!-- Demo Reset Banner -->
    <v-alert v-if="demoStatus && demoStatus.is_demo" type="warning" variant="tonal" class="mb-4" density="compact">
      <div class="d-flex align-center">
        <v-icon start size="small">mdi-information</v-icon>
        <span class="text-body-2 flex-grow-1">Bạn đang sử dụng dữ liệu demo. Khi sẵn sàng, hãy xóa để bắt đầu với dữ liệu thật.</span>
        <v-btn v-if="authStore.tenantPerms.role === 'owner'" color="error" variant="text" size="small" @click="resetDialog = true">
          <v-icon start size="small">mdi-delete</v-icon>
          Xóa dữ liệu demo
        </v-btn>
      </div>
    </v-alert>

    <!-- Reset confirm dialog -->
    <v-dialog v-model="resetDialog" max-width="480">
      <v-card>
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

    <!-- AI Agents switch: every bot of the tenant stops and starts with it -->
    <v-card v-if="canViewChatbot" class="pa-4 mb-4" variant="tonal" :color="chatbotActive ? 'primary' : 'grey-lighten-2'">
      <!-- Same switch as on the AI Agents page -->
      <div class="d-flex align-center flex-wrap ga-3">
        <v-icon :color="chatbotActive ? 'primary' : 'grey'" size="large">mdi-robot</v-icon>
        <div>
          <div class="text-subtitle-2 font-weight-bold" :class="chatbotActive ? 'text-primary' : 'text-grey-darken-1'">{{ $t('chatbot_master_label') }}</div>
          <div class="text-caption text-grey-darken-1">{{ $t('chatbot_master_desc') }}</div>
        </div>
        <v-spacer />
        <div class="d-flex align-center" style="min-height: 36px;">
          <template v-if="chatbotStatusLoaded">
            <span class="text-body-2 font-weight-medium mr-2" :class="chatbotActive ? 'text-success' : 'text-grey'">
              {{ chatbotActive ? $t('chatbot_status_on') : $t('chatbot_status_off') }}
            </span>
            <v-switch
              :model-value="chatbotActive"
              color="success"
              hide-details
              density="compact"
              :loading="togglingChatbot"
              :disabled="togglingChatbot || !canToggleChatbot"
              :aria-label="$t('chatbot_master_label')"
              data-testid="dashboard-agent-switch"
              @update:model-value="v => askToggleChatbot(!!v)"
            />
            <v-btn v-if="chatbotStatusError" icon="mdi-refresh" size="small" variant="text" color="warning" :title="$t('error')" :loading="chatbotStatusLoading" @click="fetchChatbotStatus" />
          </template>
          <v-btn v-else-if="chatbotStatusError" icon="mdi-refresh" size="small" variant="text" color="warning" :title="$t('error')" :loading="chatbotStatusLoading" @click="fetchChatbotStatus" />
          <span
            v-else
            class="dash-skel dash-skel--pill"
            style="width: 96px; height: 22px;"
            role="status"
            :aria-label="$t('loading')"
          />
        </div>
      </div>
    </v-card>

    <AgentSwitchDialog
      v-if="canViewChatbot"
      v-model="confirmChatbot"
      :tenant-id="tenantId"
      :turn-on="pendingChatbot"
      :busy="togglingChatbot"
      @confirm="toggleChatbot"
    />

    <!-- Banner image carousel -->
    <BannerCarousel
      :offsets="bannerOffsets"
      :images="bannerImages"
      :offsets-loading="!bannerOffsetsReady"
      :can-edit="isAdmin"
      :tenant-id="tenantId"
      @update:offsets="onBannerOffsetsUpdated"
      @update:images="onBannerImagesUpdated"
    />

    <h1 class="text-h6 font-weight-bold d-md-none mb-3">{{ $t('dashboard') }}</h1>
    <div class="d-flex flex-wrap align-center mb-4 ga-2">
      <h1 class="text-h5 font-weight-bold d-none d-md-block">{{ $t('dashboard') }}</h1>
      <v-spacer class="d-none d-md-block" />
      <v-chip-group v-model="datePreset">
        <v-chip v-for="p in datePresets" :key="p.value" :value="p.value" size="small" variant="outlined" @click="applyPreset(p.value)">
          {{ p.label }}
        </v-chip>
      </v-chip-group>
      <!-- Desktop: inline with chips -->
      <v-text-field v-model="dateFrom" type="date" :aria-label="$t('date_from')" density="compact" hide-details style="max-width: 160px" class="d-none d-md-block" @change="applyCustomDates" />
      <v-text-field v-model="dateTo" type="date" :aria-label="$t('date_to')" density="compact" hide-details style="max-width: 160px" class="d-none d-md-block" @change="applyCustomDates" />
    </div>
    <!-- Mobile: separate row -->
    <v-row dense class="mb-4 d-md-none">
      <v-col cols="6">
        <v-text-field v-model="dateFrom" type="date" :aria-label="$t('date_from')" density="compact" hide-details @change="applyCustomDates" />
      </v-col>
      <v-col cols="6">
        <v-text-field v-model="dateTo" type="date" :aria-label="$t('date_to')" density="compact" hide-details @change="applyCustomDates" />
      </v-col>
    </v-row>

    <p v-if="dateRangeInvalid" class="text-body-2 text-error mb-3" role="status">
      {{ $t('dashboard_date_range_invalid') }}
    </p>

    <div class="dashboard-refresh-slot" aria-hidden="true">
      <v-progress-linear v-if="isRefreshing" indeterminate color="primary" height="2" rounded />
    </div>

    <!-- Stat cards -->
    <v-row class="mb-6">
      <v-col v-for="stat in stats" :key="stat.label" cols="6" sm="4" md="3">
        <v-card class="pa-4">
          <div class="d-flex justify-space-between align-center">
            <div>
              <div class="text-body-2 text-grey">{{ $t(stat.label) }}</div>
              <div v-if="showInitialSkeleton" class="text-h5 font-weight-bold mt-1 dash-skel-line" aria-hidden="true">
                <span class="dash-skel" style="width: 56px; height: 0.85em;" />
              </div>
              <div v-else class="text-h5 font-weight-bold mt-1">{{ stat.value }}</div>
            </div>
            <v-icon :color="stat.color" size="32" class="opacity-50">{{ stat.icon }}</v-icon>
          </div>
        </v-card>
      </v-col>
    </v-row>

    <!-- Channel counts + extra stats -->
    <v-row class="mb-4">
      <template v-if="showInitialSkeleton">
        <v-col v-for="n in 2" :key="`ch-skel-${n}`" cols="6" sm="3">
          <v-card class="pa-4">
            <div class="d-flex justify-space-between align-center">
              <div>
                <div class="text-body-2 text-grey dash-skel-line" aria-hidden="true">
                  <span class="dash-skel dash-skel--pill" style="width: 72px; height: 0.9em;" />
                </div>
                <div class="text-h5 font-weight-bold mt-1 dash-skel-line" aria-hidden="true">
                  <span class="dash-skel" style="width: 48px; height: 0.85em;" />
                </div>
              </div>
              <span class="dash-skel dash-skel--circle" style="width: 32px; height: 32px;" aria-hidden="true" />
            </div>
          </v-card>
        </v-col>
      </template>
      <template v-else>
        <v-col v-for="ch in channelCounts" :key="ch.channel_type" cols="6" sm="3">
          <v-card class="pa-4">
            <div class="d-flex justify-space-between align-center">
              <div>
                <div class="text-body-2 text-grey">
                  {{ ch.channel_type === 'facebook' ? 'Facebook' : (ch.channel_type === 'personal_zalo_import' ? $t('channel_personal_zalo') : 'Zalo OA') }}
                </div>
                <div class="text-h5 font-weight-bold mt-1">{{ ch.count }}</div>
              </div>
              <img
                v-if="isZaloOaChannel(ch.channel_type)"
                :src="ZALO_LOGO_URL"
                alt="Zalo OA"
                width="32"
                height="32"
                style="width: 32px; height: 32px; border-radius: 8px; object-fit: cover;"
              />
              <v-icon v-else :color="ch.channel_type === 'facebook' ? 'blue' : 'teal'" size="32" class="opacity-50">
                {{ ch.channel_type === 'facebook' ? 'mdi-facebook-messenger' : 'mdi-cellphone-link' }}
              </v-icon>
            </div>
          </v-card>
        </v-col>
      </template>
      <v-col cols="6" sm="3">
        <v-card class="pa-4">
          <div class="d-flex justify-space-between align-center">
            <div>
              <div class="text-body-2 text-grey">{{ $t('total_messages') }}</div>
              <div v-if="showInitialSkeleton" class="text-h5 font-weight-bold mt-1 dash-skel-line" aria-hidden="true">
                <span class="dash-skel" style="width: 68px; height: 0.85em;" />
              </div>
              <div v-else class="text-h5 font-weight-bold mt-1">{{ totalMessages.toLocaleString() }}</div>
            </div>
            <v-icon color="primary" size="32" class="opacity-50">mdi-email-multiple</v-icon>
          </div>
        </v-card>
      </v-col>
      <v-col cols="6" sm="3">
        <v-card class="pa-4">
          <div class="d-flex justify-space-between align-center">
            <div>
              <div class="text-body-2 text-grey">{{ $t('ai_cost') }}</div>
              <div v-if="showInitialSkeleton" class="text-h5 font-weight-bold mt-1 dash-skel-line" aria-hidden="true">
                <span class="dash-skel" style="width: 88px; height: 0.85em;" />
              </div>
              <div v-else class="text-h5 font-weight-bold mt-1">{{ Math.round(costPeriod * exchangeRate).toLocaleString('vi-VN') }}đ</div>
            </div>
            <v-icon color="warning" size="32" class="opacity-50">mdi-currency-usd</v-icon>
          </div>
        </v-card>
      </v-col>
    </v-row>

    <v-row>
      <!-- Recent Activity (QC + Classification mixed) -->
      <v-col cols="12" md="7">
        <v-card class="pa-4 h-100 d-flex flex-column">
          <div ref="activityHeaderRef" class="text-subtitle-1 font-weight-bold mb-3 flex-shrink-0">
            <v-icon start size="small" color="primary">mdi-bell-ring</v-icon>
            {{ $t('recent_activity') }}
          </div>
          <div v-if="showInitialSkeleton" class="flex-grow-1" role="status" :aria-label="$t('loading')">
            <div
              v-for="(widthPct, idx) in activitySkeletonWidths"
              :key="idx"
              class="d-flex align-center pa-2 mb-1 rounded dashboard-activity-skel"
            >
              <span class="dash-skel dash-skel--pill mr-2 flex-shrink-0" style="width: 78px; height: 20px;" />
              <span class="dash-skel dash-skel--pill" :style="{ width: `${widthPct}%`, height: '14px' }" />
              <v-spacer />
              <span class="dash-skel dash-skel--pill ml-2 flex-shrink-0" style="width: 50px; height: 12px;" />
            </div>
          </div>
          <div
            v-else-if="recentActivity.length"
            ref="activityListRef"
            class="activity-list flex-grow-1"
            :style="{ gap: `${activityRowGap}px` }"
          >
            <div
              v-for="item in recentActivity"
              :key="item.id"
              class="activity-row pa-2 rounded"
              :class="item._type === 'qc' ? 'activity-row--qc' : 'activity-row--class'"
              @click="goToConversation(item.conversation_id, item._type === 'qc' ? 'evaluation' : 'classification')"
            >
              <!-- QC Alert row -->
              <template v-if="item._type === 'qc'">
                <v-chip
                  size="x-small"
                  :color="item.severity === 'NGHIEM_TRONG' ? 'error' : 'warning'"
                  variant="tonal"
                  class="activity-badge flex-shrink-0"
                >
                  {{ item.severity === 'NGHIEM_TRONG' ? 'Nghiêm trọng' : 'Cần cải thiện' }}
                </v-chip>
                <span class="text-body-2 activity-evidence" :title="evidencePreview(item.evidence) || item.rule_name">{{ evidencePreview(item.evidence) || item.rule_name }}</span>
              </template>
              <!-- Classification row -->
              <template v-else>
                <span class="text-body-2 font-weight-medium activity-customer" :title="item.customer_name || '—'">{{ item.customer_name || '—' }}</span>
                <span class="text-caption activity-label text-grey-darken-1 flex-shrink-0">Phân loại:</span>
                <v-chip
                  size="x-small"
                  color="deep-purple"
                  variant="tonal"
                  class="activity-class-chip"
                  :title="item.rule_name"
                >
                  <span class="activity-class-chip__text">{{ item.rule_name }}</span>
                </v-chip>
              </template>
              <span class="text-caption text-grey activity-time flex-shrink-0">{{ timeAgo(item.created_at) }}</span>
            </div>
          </div>
          <div v-else class="text-center pa-6 flex-grow-1 d-flex flex-column justify-center align-center">
            <v-icon size="40" color="success" class="mb-2">mdi-check-circle</v-icon>
            <div class="text-grey">Chưa có hoạt động nào trong khoảng thời gian này.</div>
          </div>
        </v-card>
      </v-col>

      <!-- AI Cost + Service Status -->
      <v-col cols="12" md="5">
        <div ref="rightContentRef">
          <!-- AI Cost Summary -->
          <v-card class="pa-4 mb-4">
            <div class="text-subtitle-1 font-weight-bold mb-3">
              <v-icon start size="small" color="warning">mdi-currency-usd</v-icon>
              {{ $t('ai_cost') }}
            </div>
            <div class="d-flex ga-4 mb-3">
              <div>
                <div class="text-caption text-grey">{{ $t('cost_today') }}</div>
                <div v-if="showInitialSkeleton" class="text-h6 font-weight-bold dash-skel-line" aria-hidden="true">
                  <span class="dash-skel" style="width: 78px; height: 0.85em;" />
                </div>
                <div v-else class="text-h6 font-weight-bold">{{ Math.round(costToday * exchangeRate).toLocaleString('vi-VN') }}đ</div>
              </div>
              <div>
                <div class="text-caption text-grey">{{ $t('cost_this_month') }}</div>
                <div v-if="showInitialSkeleton" class="text-h6 font-weight-bold dash-skel-line" aria-hidden="true">
                  <span class="dash-skel" style="width: 88px; height: 0.85em;" />
                </div>
                <div v-else class="text-h6 font-weight-bold">{{ Math.round(costMonth * exchangeRate).toLocaleString('vi-VN') }}đ</div>
              </div>
            </div>

            <!-- Cost by day table -->
            <div v-if="showInitialSkeleton" class="dashboard-cost-table-skel" role="status" :aria-label="$t('loading')">
              <div class="dashboard-cost-table-skel__row dashboard-cost-table-skel__head">
                <span class="dash-skel dash-skel--pill" style="width: 40px; height: 11px;" />
                <span class="dash-skel dash-skel--pill" style="width: 48px; height: 11px;" />
                <span class="dash-skel dash-skel--pill" style="width: 64px; height: 11px;" />
              </div>
              <div v-for="n in 5" :key="n" class="dashboard-cost-table-skel__row">
                <span class="dash-skel dash-skel--pill" style="width: 58px; height: 13px;" />
                <span class="dash-skel dash-skel--pill" style="width: 46px; height: 13px;" />
                <span class="dash-skel dash-skel--pill" style="width: 70px; height: 13px;" />
              </div>
            </div>
            <v-table v-else-if="costByDay.length" density="compact" class="text-body-2">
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
                  <td class="text-right text-caption">{{ (day.input_tokens + day.output_tokens).toLocaleString() }}</td>
                  <td class="text-right">{{ Math.round(day.total_cost * exchangeRate).toLocaleString('vi-VN') }}đ</td>
                </tr>
              </tbody>
            </v-table>
            <div v-else class="text-center text-grey text-caption pa-2">{{ $t('no_data') }}</div>
          </v-card>

          <!-- Service Status -->
          <v-card class="pa-4">
            <div class="text-subtitle-1 font-weight-bold mb-3">
              <v-icon start size="small" color="success">mdi-check-circle</v-icon>
              {{ $t('service_status') }}
            </div>
            <v-list density="compact">
              <v-list-item v-for="svc in services" :key="svc.name" class="px-0">
                <v-list-item-title class="text-body-2">{{ svc.name }}</v-list-item-title>
                <template #append>
                  <v-chip size="x-small" :color="svc.ok ? 'success' : 'error'" variant="tonal" class="flex-shrink-0 text-no-wrap">
                    {{ svc.ok ? $t('normal') : $t('error') }}
                  </v-chip>
                </template>
              </v-list-item>
            </v-list>
          </v-card>
        </div>
      </v-col>
    </v-row>

    <!-- Charts Row -->
    <v-row class="mt-4">
      <v-col cols="12" lg="6">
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
      </v-col>
      <v-col v-if="authStore.canView('logs')" cols="12" lg="6">
        <AiCostCarousel :tenant-id="tenantId" :exchange-rate="exchangeRate" />
      </v-col>
    </v-row>

    <v-row v-if="showSePay && dashboardRange" class="mt-4">
      <v-col cols="12">
        <SePayCashflowCard
          :key="tenantId"
          :tenant-id="tenantId"
          :range="dashboardRange"
          :can-configure="authStore.canView('settings')"
        />
      </v-col>
    </v-row>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useChatbotStore } from '../stores/chatbot'
import AiCostCarousel from '../components/dashboard/AiCostCarousel.vue'
import AgentSwitchDialog from '../components/ai-agents/AgentSwitchDialog.vue'
import BannerCarousel from '../components/dashboard/BannerCarousel.vue'
import type { TenantBanner } from '../components/dashboard/banners'
import DailyTrendChart from '../components/dashboard/DailyTrendChart.vue'
import DashboardChartSkeleton from '../components/dashboard/DashboardChartSkeleton.vue'
import SePayCashflowCard from '../components/dashboard/SePayCashflowCard.vue'
import {
  BASE_ACTIVITY_ROW_GAP,
  DEFAULT_ACTIVITY_LIMIT,
  DEFAULT_ACTIVITY_ROW_HEIGHT,
  computeActivityCapacity,
} from '../components/dashboard/activityLayout'
import {
  readCachedBannerImages,
  readCachedBannerOffsets,
  readCachedDemoStatus,
  writeCachedBannerImages,
  writeCachedBannerOffsets,
  writeCachedDemoStatus,
} from '../components/dashboard/dashboardCache'
import { formatDashboardDate } from '../components/dashboard/chartDate'
import { ZALO_LOGO_URL, isZaloOaChannel } from '../utils/channel'
import { evidencePreview } from '../utils/evidence-transcript'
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
const exchangeRate = ref(26000)
const initialCachedOffsets = readCachedBannerOffsets(tenantId.value)
const bannerOffsets = ref<string | null>(initialCachedOffsets ?? null)
const bannerOffsetsReady = ref(initialCachedOffsets !== undefined)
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

function onBannerOffsetsUpdated(value: string) {
  bannerOffsets.value = value
  bannerOffsetsReady.value = true
}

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
    const nextOffsets = data.banner_offsets ?? null
    bannerOffsets.value = nextOffsets
    bannerOffsetsReady.value = true
    writeCachedBannerOffsets(id, nextOffsets)
    onBannerImagesUpdated(data.banners ?? [])

    qcAlerts.value = data.qc_alerts || []
    classRecent.value = data.classification_recent || []
    messagesByDay.value = data.messages_by_day || []
    channelCounts.value = data.conversations_by_channel || []
    dashboardLoaded.value = true
  } catch {
    // Dashboard data not available yet
  } finally {
    if (requestId === dashboardRequestId) {
      bannerOffsetsReady.value = true
      dashboardLoading.value = false
    }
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
  const cachedOffsets = readCachedBannerOffsets(id)
  bannerOffsets.value = cachedOffsets ?? null
  bannerOffsetsReady.value = cachedOffsets !== undefined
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
.dashboard-refresh-slot {
  height: 2px;
  margin-top: -10px;
  margin-bottom: 8px;
}

.dashboard-activity-skel {
  min-height: 36px;
  background: rgba(var(--v-theme-on-surface), 0.03);
}

.activity-list {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.activity-row {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  max-width: 100%;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.activity-row--qc {
  background: rgba(var(--v-theme-error), 0.08);
}

.activity-row--qc:hover {
  background: rgba(var(--v-theme-error), 0.13);
}

.activity-row--class {
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.activity-row--class:hover {
  background: rgba(var(--v-theme-on-surface), 0.08);
}

.activity-badge {
  white-space: nowrap;
}

.activity-evidence {
  flex: 1 1 0%;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.activity-customer {
  flex: 0 1 auto;
  min-width: 0;
  max-width: clamp(72px, 30%, 200px);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.activity-label {
  white-space: nowrap;
}

.activity-class-chip {
  flex: 0 1 auto;
  min-width: 0;
  max-width: 100%;
}

.activity-class-chip :deep(.v-chip__content) {
  min-width: 0;
  max-width: 100%;
  overflow: hidden;
}

.activity-class-chip__text {
  display: block;
  min-width: 0;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.activity-time {
  margin-left: auto;
  padding-left: 4px;
  white-space: nowrap;
}

.dashboard-cost-table-skel__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: 32px;
  padding: 0 8px;
}

.dashboard-cost-table-skel__head {
  height: 28px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}
</style>
