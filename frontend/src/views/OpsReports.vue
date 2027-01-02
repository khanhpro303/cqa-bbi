<template>
  <div>
    <ModuleHero :scene="tab === 'journal' ? 'journal' : 'ops-reports'" :title="tab === 'journal' ? 'Nhật ký thu chi' : 'Báo cáo vận hành'">
      <template v-if="tab !== 'journal'" #actions>
        <v-select
          data-guide="reports"
          class="w-100"
          v-model="selectedId"
          :items="reportItems"
          item-title="title"
          item-value="value"
          label="Ngày báo cáo"
          density="compact"
          hide-details
          style="max-width: 320px"
          :loading="listLoading"
          :no-data-text="'Chưa có báo cáo'"
        />
      </template>
    </ModuleHero>
    <v-tabs v-model="tab" color="primary" class="mb-5 border-b" density="comfortable">
      <v-tab value="reports" class="text-none" data-guide="reports-daily">Báo cáo vận hành</v-tab>
      <v-tab value="journal" class="text-none" data-guide="reports-journal">Nhật ký thu chi</v-tab>
    </v-tabs>
    <SePayJournal v-if="tab === 'journal'" :key="tenantId" :tenant-id="tenantId" />
    <section v-else>
    <v-alert v-if="!listLoading && !reports.length" type="info" variant="tonal">
      Chưa có báo cáo nào. Tạo công việc loại "Báo cáo vận hành hằng ngày" ở trang
      <router-link :to="`/${tenantId}/jobs/create`">Công việc</router-link>, chọn nơi nhận (nhóm Zalo, Telegram, email) và lịch chạy.
    </v-alert>

    <div v-if="loading" class="text-center py-8"><v-progress-circular indeterminate /></div>
    <v-alert v-else-if="error" type="error" variant="tonal">{{ error }}</v-alert>

    <template v-else-if="detail">
      <div class="text-body-2 text-grey-darken-1 mb-3">
        Ngày {{ displayDate(r.date) }} · tạo lúc {{ formatTime(detail.created_at) }}<span v-if="detail.job_name"> · {{ detail.job_name }}</span>
      </div>
      <v-alert v-if="r.warnings?.length" type="warning" variant="tonal" density="compact" class="mb-4">
        <div v-for="w in r.warnings" :key="w">{{ w }}</div>
      </v-alert>

      <!-- Zalo -->
      <template v-if="r.zalo?.included">
        <div class="d-flex align-center ga-2 text-h6 mb-2"><img :src="ZALO_LOGO_URL" alt="" width="22" height="22" />Zalo</div>
        <v-row v-ascii-reveal dense class="mb-2">
          <v-col v-for="tile in zaloTiles" :key="tile.label" cols="6" sm="4" md="2">
            <v-card variant="outlined" class="pa-3 h-100" data-ascii="surface">
              <div class="text-caption text-grey-darken-1">{{ tile.label }}</div>
              <div class="text-h5 font-weight-bold" data-ascii-value>{{ tile.value }}</div>
              <div v-if="tile.sub" class="text-caption text-grey">{{ tile.sub }}</div>
            </v-card>
          </v-col>
        </v-row>
        <p v-if="r.zalo.customers_only" class="text-caption text-medium-emphasis mb-3">Chỉ tính chat với khách, không tính chat của nhân viên với bot và nhóm nội bộ.</p>
        <v-card v-if="r.zalo.overview" variant="tonal" color="primary" class="pa-4 mb-4">
          <div class="text-subtitle-2 mb-1">Tổng quan</div>
          <div v-ascii-reveal="r.zalo.overview" class="text-body-2" style="white-space: pre-wrap">{{ r.zalo.overview }}</div>
        </v-card>

        <div class="d-flex align-center flex-wrap ga-2 mb-2">
          <div class="text-subtitle-1 font-weight-bold">Từng nhóm khách ({{ r.zalo.chats.length }})</div>
          <v-spacer />
          <v-chip-group v-model="chatFilter" mandatory selected-class="text-primary">
            <v-chip value="all" size="small" variant="outlined">Tất cả</v-chip>
            <v-chip value="attention" size="small" variant="outlined">Cần xử lý</v-chip>
            <v-chip value="orders" size="small" variant="outlined">Có đơn</v-chip>
          </v-chip-group>
          <v-text-field v-model="search" density="compact" hide-details placeholder="Tìm nhóm, mã KH" prepend-inner-icon="mdi-magnify" style="max-width: 240px" />
        </div>
        <v-expansion-panels variant="accordion" class="mb-6">
          <v-expansion-panel v-for="c in filteredChats" :key="c.channel_id + c.conversation_id + c.name">
            <v-expansion-panel-title>
              <div class="d-flex align-center flex-wrap ga-2" style="min-width: 0">
                <span class="font-weight-medium text-truncate">{{ c.name }}</span>
                <span v-if="c.customer_code" class="text-caption text-grey">{{ c.customer_code }}</span>
                <v-chip v-if="openCases(c)" size="x-small" color="error" variant="tonal" prepend-icon="mdi-alert-circle">{{ openCases(c) }} khiếu nại mở</v-chip>
                <v-chip v-if="c.open_issues.length" size="x-small" color="warning" variant="tonal">{{ c.open_issues.length }} chưa xử lý</v-chip>
                <v-chip v-if="c.orders.length + c.chat_orders.length" size="x-small" color="success" variant="tonal">{{ c.orders.length + c.chat_orders.length }} đơn</v-chip>
                <span class="text-caption text-grey">{{ c.customer_messages }} tin khách · {{ c.staff_messages }} NV · {{ c.bot_messages }} bot</span>
              </div>
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <div v-ascii-reveal="c.summary" class="text-body-2 mb-2">{{ c.summary || 'Chưa có tóm tắt.' }}
                <span class="text-caption text-grey">({{ c.summary_source === 'ai' ? 'AI tóm tắt trong báo cáo' : c.summary_source === 'sessions' ? 'tóm tắt phiên chat' : 'không có tóm tắt' }})</span>
              </div>
              <div v-if="c.open_issues.length" class="mb-2"><b>Chưa xử lý:</b>
                <ul class="ml-5"><li v-for="x in c.open_issues" :key="x">{{ x }}</li></ul>
              </div>
              <div v-if="c.resolved_issues.length" class="mb-2"><b>Đã xử lý:</b>
                <ul class="ml-5"><li v-for="x in c.resolved_issues" :key="x">{{ x }}</li></ul>
              </div>
              <div v-if="c.cases.length || c.chat_complaints.length" class="mb-2"><b>Khiếu nại:</b>
                <ul class="ml-5">
                  <li v-for="cs in c.cases" :key="cs.id">{{ cs.title }} <span class="text-caption text-grey">({{ severityName(cs.severity) }}, {{ caseStatus(cs) }})</span></li>
                  <li v-for="x in c.chat_complaints" :key="x">{{ x }} <span class="text-caption text-grey">(chưa ghi case)</span></li>
                </ul>
              </div>
              <div v-if="c.orders.length || c.chat_orders.length"><b>Đơn đã xác nhận:</b>
                <ul class="ml-5">
                  <li v-for="o in c.orders" :key="o.code">{{ o.code }}<span v-if="o.total"> · {{ money(o.total) }}</span> <span class="text-caption text-grey">({{ o.source === 'bot_order' ? 'bot tạo đơn' : 'khách xác nhận trong nhóm' }})</span></li>
                  <li v-for="x in c.chat_orders" :key="x">{{ x }} <span class="text-caption text-grey">(theo tin nhắn)</span></li>
                </ul>
              </div>
              <div v-if="c.channel_name" class="text-caption text-grey mt-2"><ChannelLabel :channel-id="c.channel_id" :name="c.channel_name" size="16" /></div>
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
      </template>

      <!-- Messenger -->
      <template v-if="r.messenger?.included">
        <div class="d-flex align-center ga-2 text-h6 mb-2"><img :src="channelLogoUrl('facebook')" alt="" width="22" height="22" />Messenger</div>
        <v-card v-if="chartUrl" variant="outlined" class="pa-2 mb-4">
          <img :src="chartUrl" alt="Biểu đồ tin nhắn khách Messenger theo mức tiềm năng" style="width: 100%; max-width: 1200px; display: block" />
        </v-card>
        <v-card v-if="r.messenger.note" variant="tonal" color="primary" class="pa-4 mb-4">
          <div class="text-subtitle-2 mb-1">Nhận xét</div>
          <div v-ascii-reveal="r.messenger.note" class="text-body-2" style="white-space: pre-wrap">{{ r.messenger.note }}</div>
        </v-card>
        <v-table density="compact" class="mb-6">
          <thead>
            <tr>
              <th>Fanpage</th><th class="text-right">Hội thoại</th><th class="text-right">Tin khách</th><th class="text-right">Tin NV</th>
              <th>Tiềm năng (hội thoại)</th><th>Nhu cầu</th><th class="text-right">Đúng hạn</th><th class="text-right">Trung vị</th><th class="text-right">Quá hạn</th><th class="text-right">QC</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in r.messenger.pages" :key="p.channel_id">
              <td><ChannelLabel :channel-id="p.channel_id" channel-type="facebook" :name="p.name" size="20" /></td>
              <td class="text-right">{{ p.conversations }}</td>
              <td class="text-right">{{ p.customer_messages }}</td>
              <td class="text-right">{{ p.agent_messages }}</td>
              <td class="text-caption">{{ countsText(p.lead_conversations, leadNames, leadOrder) }}</td>
              <td class="text-caption">{{ countsText(p.needs, needNames, needOrder) }}</td>
              <td class="text-right">{{ p.quality?.on_time_percent != null ? Math.round(p.quality.on_time_percent) + '%' : '–' }}</td>
              <td class="text-right">{{ p.quality?.median_seconds != null ? duration(p.quality.median_seconds) : '–' }}</td>
              <td class="text-right">{{ p.quality ? p.quality.overdue : '–' }}</td>
              <td class="text-right">{{ p.quality?.qc_average_score != null ? p.quality.qc_average_score.toFixed(1) : '–' }}</td>
            </tr>
          </tbody>
        </v-table>
      </template>

      <v-expansion-panels class="mb-6">
        <v-expansion-panel>
          <v-expansion-panel-title>Nội dung tin gửi đi</v-expansion-panel-title>
          <v-expansion-panel-text>
            <div v-for="(m, i) in detail.messages" :key="i" class="mb-4 pa-3 bg-grey-lighten-4 rounded text-body-2" style="white-space: pre-wrap">{{ m }}</div>
          </v-expansion-panel-text>
        </v-expansion-panel>
      </v-expansion-panels>
    </template>
    </section>
  </div>
</template>

<script setup lang="ts">
import { ZALO_LOGO_URL, channelLogoUrl } from '../utils/channel'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import api from '../api'

import SePayJournal from '../components/ops-report/SePayJournal.vue'
import ChannelLabel from '../components/channels/ChannelLabel.vue'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import { vAsciiReveal } from '../utils/asciiReveal'

const route = useRoute()
const tab = ref(route.query.tab === 'journal' ? 'journal' : 'reports')
watch(() => route.query.tab, wanted => { if (wanted === 'journal' || wanted === 'reports') tab.value = wanted })
const router = useRouter()
const tenantId = computed(() => route.params.tenantId as string)

const reports = ref<any[]>([])
const listLoading = ref(false)
const selectedId = ref<string | null>(null)
const detail = ref<any>(null)
const loading = ref(false)
const error = ref('')
const chartUrl = ref('')
const search = ref('')
const chatFilter = ref('all')

const r = computed(() => detail.value?.report || {})

const leadOrder = ['converted', 'high', 'medium', 'low', 'spam', 'unknown']
const leadNames: Record<string, string> = { converted: 'Đã chốt', high: 'Cao', medium: 'TB', low: 'Thấp', spam: 'Spam', unknown: 'Chưa phân loại' }
const needOrder = ['complaint', 'warranty', 'order', 'price', 'stock', 'advice', 'other', 'unknown']
const needNames: Record<string, string> = { complaint: 'Khiếu nại', warranty: 'Bảo hành', order: 'Đặt hàng', price: 'Giá', stock: 'Còn hàng', advice: 'Tư vấn', other: 'Khác', unknown: 'Chưa rõ' }

function displayDate(d: string) {
  if (!d) return ''
  const [y, m, day] = d.split('-')
  return `${day}/${m}/${y}`
}
function formatTime(t: string) {
  return t ? new Date(t).toLocaleString('vi-VN') : ''
}
function money(v: number) {
  return Math.round(v).toLocaleString('vi-VN') + 'đ'
}
function duration(s: number) {
  if (s < 60) return `${Math.round(s)} giây`
  if (s < 3600) return `${Math.round(s / 60)} phút`
  return `${(s / 3600).toFixed(1)} giờ`
}
function severityName(s: string) {
  return s === 'high' ? 'mức cao' : s === 'low' ? 'mức thấp' : 'mức TB'
}
function caseStatus(cs: any) {
  if (cs.resolved || cs.status === 'resolved') return 'đã xử lý'
  if (cs.status === 'in_progress') return 'đang xử lý'
  if (cs.status === 'cancelled') return 'đã huỷ'
  return cs.opened ? 'mới mở' : 'đang mở'
}
function openCases(c: any) {
  return (c.cases || []).filter((cs: any) => cs.status === 'open' || cs.status === 'in_progress').length
}
function countsText(counts: Record<string, number> | undefined, names: Record<string, string>, order: string[]) {
  if (!counts) return '–'
  const parts = order.filter(k => counts[k] > 0).map(k => `${names[k]} ${counts[k]}`)
  return parts.length ? parts.join(' · ') : '–'
}

const reportItems = computed(() => reports.value.map(x => ({
  value: x.id,
  title: `${displayDate(x.report_date)} · ${x.zalo?.chats || 0} nhóm Zalo · ${x.messenger_customer_messages || 0} tin Messenger`,
})))

const zaloTiles = computed(() => {
  const t = r.value.zalo?.totals || {}
  return [
    { label: 'Nhóm/khách trao đổi', value: t.chats || 0, sub: `${t.ai_summarized || 0} do AI tóm tắt` },
    { label: 'Tin khách', value: t.customer_messages || 0, sub: `${t.staff_messages || 0} NV · ${t.bot_messages || 0} bot` },
    { label: 'Khiếu nại mới', value: t.complaints_new || 0, sub: `${t.complaints_open || 0} đang mở` },
    { label: 'Khiếu nại đã xử lý', value: t.complaints_resolved || 0 },
    { label: 'Vấn đề chưa xử lý', value: t.open_issues || 0, sub: `${t.resolved_issues || 0} đã xử lý` },
    { label: 'Đơn đã xác nhận', value: t.orders_confirmed || 0 },
  ]
})

const filteredChats = computed(() => {
  const q = search.value.trim().toLowerCase()
  return (r.value.zalo?.chats || []).filter((c: any) => {
    if (chatFilter.value === 'attention' && !(openCases(c) || c.open_issues.length || c.chat_complaints.length)) return false
    if (chatFilter.value === 'orders' && !(c.orders.length || c.chat_orders.length)) return false
    if (!q) return true
    return `${c.name} ${c.customer_code || ''}`.toLowerCase().includes(q)
  })
})

async function loadList() {
  listLoading.value = true
  try {
    const params: Record<string, string> = {}
    if (typeof route.query.job === 'string') params.job_id = route.query.job
    const { data } = await api.get(`/tenants/${tenantId.value}/ops-reports`, { params })
    reports.value = data || []
    const wanted = typeof route.query.id === 'string' ? route.query.id : ''
    selectedId.value = wanted || reports.value[0]?.id || null
  } finally {
    listLoading.value = false
  }
}

function releaseChart() {
  if (chartUrl.value) URL.revokeObjectURL(chartUrl.value)
  chartUrl.value = ''
}

async function loadDetail(id: string) {
  loading.value = true
  error.value = ''
  releaseChart()
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/ops-reports/${id}`)
    detail.value = data
    if (data.report?.messenger?.included) {
      const resp = await api.get(`/tenants/${tenantId.value}/ops-reports/${id}/chart.png`, { responseType: 'blob' })
      if (resp.status === 200 && resp.data?.size) chartUrl.value = URL.createObjectURL(resp.data)
    }
  } catch (e: any) {
    error.value = e?.response?.data?.error || 'Không tải được báo cáo'
  } finally {
    loading.value = false
  }
}

watch(selectedId, (id) => {
  if (!id) { detail.value = null; return }
  if (route.query.id !== id) router.replace({ query: { ...route.query, id } })
  loadDetail(id)
})

onMounted(loadList)
onUnmounted(releaseChart)
</script>
