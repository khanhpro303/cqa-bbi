<template>
  <div>
    <div class="d-flex align-center flex-wrap ga-2 mb-1">
      <h1 class="text-h5 font-weight-bold">Gợi ý sản phẩm</h1>
      <v-spacer />
      <v-btn v-if="canEdit" variant="tonal" color="primary" prepend-icon="mdi-refresh" :loading="refreshing" @click="refreshNow">Làm mới dữ liệu ngay</v-btn>
    </div>
    <div class="text-body-2 text-grey-darken-1 mb-4">
      Bot gọi công cụ <b>recommend_products</b> để gợi ý upsell, mở rộng mã và mẫu tương tự từ lịch sử nhập hàng của khách và giỏ hàng đang lên.
      Cách bot nói về gợi ý sửa ở AI Engine (mục "Gợi ý sản phẩm"); gán công cụ cho trợ lý ở trang Agents AI.
    </div>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">{{ loadError }}</v-alert>

    <!-- Status -->
    <v-card variant="outlined" class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2 mb-3">
        <div class="text-subtitle-1 font-weight-bold">Dữ liệu</div>
        <v-chip v-if="status.finished_at" size="small" :color="status.ok ? 'success' : 'error'" variant="tonal">
          {{ status.ok ? 'Làm mới lần cuối' : 'Lỗi lần cuối' }}: {{ formatTime(status.finished_at) }}
        </v-chip>
        <v-chip v-else size="small" variant="tonal">Chưa làm mới lần nào</v-chip>
      </div>
      <v-row dense>
        <v-col v-for="tile in tiles" :key="tile.label" cols="6" sm="4" md="2">
          <div class="text-caption text-grey-darken-1">{{ tile.label }}</div>
          <div class="text-h6 font-weight-bold">{{ tile.value }}</div>
        </v-col>
      </v-row>
      <v-alert v-if="status.error" type="error" variant="tonal" density="compact" class="mt-3">{{ status.error }}</v-alert>
      <v-alert v-for="w in status.warnings || []" :key="w" type="warning" variant="tonal" density="compact" class="mt-2">{{ w }}</v-alert>

      <v-divider class="my-4" />
      <div class="d-flex align-center flex-wrap ga-3 mb-3">
        <v-text-field v-model="salesTenant" :disabled="!isOwner" label="Mã tenant trong DB bán hàng" density="compact" hide-details style="max-width: 260px" placeholder="vd: bbi" />
        <v-btn v-if="isOwner" variant="text" color="primary" :loading="savingSales" @click="saveSalesTenant">Lưu</v-btn>
        <span class="text-caption text-grey">Chỉ chủ sở hữu đặt, trong các mã máy chủ cho phép<span v-if="salesAllowed.length"> ({{ salesAllowed.join(', ') }})</span>. Job chỉ đọc lịch sử bán hàng của mã này; để trống thì không đọc lịch sử. Đổi mã sẽ ẩn ngay dữ liệu của mã cũ.</span>
      </div>
      <div class="d-flex align-center flex-wrap ga-3">
        <v-switch v-model="schedule.enabled" :disabled="!canEdit" color="primary" hide-details density="compact" label="Tự làm mới hằng đêm" />
        <v-text-field v-model="schedule.cron" :disabled="!canEdit" label="Lịch (cron, giờ của tenant)" density="compact" hide-details style="max-width: 220px" placeholder="30 1 * * *" />
        <v-btn v-if="canEdit" variant="text" color="primary" :loading="savingSchedule" @click="saveSchedule">Lưu lịch</v-btn>
        <span class="text-caption text-grey">Mặc định 30 1 * * * (1 giờ 30 sáng). Job cũng hiện ở trang Công việc.</span>
      </div>
    </v-card>

    <!-- Settings -->
    <v-card variant="outlined" class="pa-4 mb-4">
      <div class="text-subtitle-1 font-weight-bold mb-3">Thông số thuật toán</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.half_life_days" type="number" label="Chu kỳ bán rã (ngày)" :disabled="!canEdit" density="compact"
            hint="Đơn cũ bằng số ngày này chỉ nặng bằng nửa đơn hôm nay (tầng 1.1, λ = ln2 / số ngày)." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.history_months" type="number" label="Số tháng lịch sử" :disabled="!canEdit" density="compact"
            hint="Job đêm đọc lịch sử bán hàng bao nhiêu tháng gần nhất." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <div class="text-caption text-grey-darken-1">Tỉ lệ trộn: lịch sử {{ pct(settings.user_weight) }} : giỏ hàng {{ pct(1 - settings.user_weight) }}</div>
          <v-slider v-model="settings.user_weight" :min="0" :max="1" :step="0.05" :disabled="!canEdit" hide-details color="primary" />
          <div class="text-caption text-grey">Tầng 2.1: query = khẩu vị khách × tỉ lệ + sản phẩm đang bàn × phần còn lại.</div>
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.candidates" type="number" label="Số ứng viên tương đồng" :disabled="!canEdit" density="compact"
            hint="Top N dòng gần nhất với query (nguồn cho Mở rộng mã và Tương tự)." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.upsell_min_similarity" type="number" step="0.01" label="Upsell: độ tương đồng tối thiểu" :disabled="!canEdit" density="compact"
            hint="Cosine với sản phẩm được nâng cấp (0–1). Mặc định 0.85." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="upliftPct" type="number" label="Upsell: giá cao hơn ít nhất (%)" :disabled="!canEdit" density="compact"
            hint="So theo giá bán thấp nhất của dòng. Mẫu mới (vòng đời 'Mới') chỉ cần không rẻ hơn." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.recent_days" type="number" label="Bỏ dòng vừa nhập trong (ngày)" :disabled="!canEdit" density="compact"
            hint="Tầng 3.1: không gợi ý lại dòng khách vừa nhập." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.expand_top_groups" type="number" label="Mở rộng mã: số nhóm hàng nhập nhiều nhất" :disabled="!canEdit" density="compact"
            hint="Chỉ tìm dòng chưa nhập trong các nhóm này." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="tolerancePct" type="number" label="Mở rộng mã: biên giá (%)" :disabled="!canEdit" density="compact"
            hint="Giá phải nằm trong khoảng giá khách hay nhập ở nhóm đó ± biên này. 0 = bỏ kiểm tra." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.max_per_stream" type="number" label="Số dòng tối đa mỗi nhóm" :disabled="!canEdit" density="compact" />
        </v-col>
        <v-col cols="12" md="4">
          <v-switch v-model="settings.upsell_require_same_group" :disabled="!canEdit" color="primary" density="compact" hide-details label="Upsell phải cùng nhóm hàng" />
          <v-switch v-model="settings.require_stock" :disabled="!canEdit" color="primary" density="compact" hide-details label="Chỉ gợi ý dòng còn hàng ở 1.KHO-TONG" />
        </v-col>
        <v-col cols="12" md="4">
          <v-combobox v-model="settings.excluded_groups" multiple chips closable-chips :disabled="!canEdit" label="Nhóm hàng không bao giờ gợi ý" density="compact"
            hint="Khuyến mãi, hàng mẫu, dịch vụ, vật tư..." persistent-hint />
        </v-col>
      </v-row>
      <div class="d-flex ga-2 mt-3">
        <v-btn v-if="canEdit" color="primary" :loading="saving" @click="saveSettings">Lưu thông số</v-btn>
        <v-btn v-if="canEdit" variant="text" @click="resetDefaults">Về mặc định</v-btn>
        <span class="text-caption text-grey align-self-center">Đổi chu kỳ bán rã hoặc số tháng có hiệu lực từ lần làm mới tiếp theo.</span>
      </div>
    </v-card>

    <!-- Test console (owner/admin: it reads any customer's history) -->
    <v-card v-if="isAdmin" variant="outlined" class="pa-4">
      <div class="text-subtitle-1 font-weight-bold mb-1">Thử gợi ý</div>
      <div class="text-caption text-grey mb-3">Chạy như nhân viên tra hộ (thấy số tồn và điểm). Bỏ trống khách để thử khách chưa có lịch sử.</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-autocomplete v-model="test.customer" v-model:search="customerSearch" :items="customers" item-title="label" item-value="customer_code"
            label="Khách hàng (mã KH)" density="compact" clearable no-filter :loading="customersLoading" no-data-text="Không có khách có lịch sử" />
        </v-col>
        <v-col cols="12" md="5">
          <v-combobox v-model="test.products" multiple chips closable-chips label="Sản phẩm đang bàn (tên dòng, mã cha hoặc SKU)" density="compact"
            hint="Gõ rồi Enter. Đóng vai giỏ hàng đang lên." persistent-hint />
        </v-col>
        <v-col cols="12" md="3">
          <v-select v-model="test.goal" :items="goals" label="Mục tiêu" density="compact" />
        </v-col>
      </v-row>
      <v-btn color="primary" class="mt-2" :loading="testing" prepend-icon="mdi-play" @click="runTest">Chạy thử</v-btn>

      <v-alert v-if="testError" type="error" variant="tonal" class="mt-4">{{ testError }}</v-alert>
      <template v-if="result">
        <v-alert v-if="result.status !== 'success'" type="info" variant="tonal" class="mt-4">{{ result.message }}</v-alert>
        <template v-else>
          <div class="text-caption text-grey mt-4">
            Query: {{ queryName(result.based_on) }}
            <span v-if="result.products_in_focus?.length"> · Sản phẩm đang bàn: {{ result.products_in_focus.join(', ') }}</span>
            <span v-if="result.debug?.anchors?.length"> · Mốc upsell: {{ result.debug.anchors.join(', ') }}</span>
            <span v-if="result.debug?.top_groups?.length"> · Nhóm nhập nhiều: {{ result.debug.top_groups.map((g: any) => `${g.group} ${pct(g.share)}`).join(', ') }}</span>
          </div>
          <div class="text-caption text-grey">
            {{ result.debug?.candidates }} ứng viên · loại bỏ: {{ droppedText(result.debug?.dropped) }}
            <span v-if="!result.debug?.stock_checked" class="text-warning"> · chưa kiểm tra được tồn kho</span>
          </div>
          <v-alert v-if="result.unresolved_products?.length" type="warning" variant="tonal" density="compact" class="mt-2">
            Không nhận ra: {{ result.unresolved_products.join(', ') }}
          </v-alert>
          <v-row class="mt-2">
            <v-col v-for="stream in streams" :key="stream.key" cols="12" md="4">
              <div class="text-subtitle-2 font-weight-bold mb-2">{{ stream.title }} ({{ (result[stream.key] || []).length }})</div>
              <div v-if="!(result[stream.key] || []).length" class="text-caption text-grey">Không có.</div>
              <v-card v-for="it in result[stream.key]" :key="it.line" variant="tonal" class="pa-3 mb-2">
                <div class="d-flex align-center ga-2">
                  <span class="font-weight-medium">{{ it.line }}</span>
                  <v-chip v-if="it.new_model" size="x-small" color="info" variant="tonal">Mới</v-chip>
                </div>
                <div class="text-caption text-grey">{{ it.parent_code }} · {{ it.brand }} · {{ (it.groups || []).join(', ') }}</div>
                <div class="text-body-2">{{ priceText(it) }}<span v-if="it.stock != null"> · tồn {{ it.stock }}</span></div>
                <div class="text-body-2 mt-1">{{ it.reason }}</div>
                <div class="text-caption text-grey">tương đồng query {{ it.similarity }}<span v-if="it.anchor_similarity"> · với mốc {{ it.anchor_similarity }}</span></div>
              </v-card>
            </v-col>
          </v-row>
          <template v-if="result.history">
            <div class="text-subtitle-2 font-weight-bold mt-4 mb-2">Lịch sử 12 tháng ({{ result.history.orders }} ngày nhập, {{ result.history.quantity }} sản phẩm)</div>
            <v-table density="compact">
              <thead><tr><th>Dòng</th><th class="text-right">SL</th><th class="text-right">Số lần</th><th>Lần cuối</th><th class="text-right">Doanh số</th></tr></thead>
              <tbody>
                <tr v-for="l in result.history.top_lines" :key="l.line">
                  <td>{{ l.line }} <span v-if="!l.still_sold" class="text-caption text-grey">(ngừng bán)</span></td>
                  <td class="text-right">{{ l.quantity }}</td><td class="text-right">{{ l.orders }}</td>
                  <td>{{ l.last_order }}</td><td class="text-right">{{ l.amount ? money(l.amount) : '' }}</td>
                </tr>
              </tbody>
            </v-table>
          </template>
        </template>
      </template>
    </v-card>

    <v-snackbar v-model="snack.show" :color="snack.color" timeout="3000">{{ snack.text }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import api from '../api'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const base = computed(() => `/tenants/${tenantId.value}/recommendations`)
const canEdit = computed(() => authStore.canEdit('ai_agents'))
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const salesTenant = ref('')
const salesAllowed = ref<string[]>([])
let unmounted = false
const savingSales = ref(false)

const settings = ref<any>({ excluded_groups: [] })
const defaults = ref<any>(null)
const status = ref<any>({})
const counts = ref<any>({})
const schedule = ref({ enabled: false, cron: '30 1 * * *' })
const loadError = ref('')
const saving = ref(false)
const savingSchedule = ref(false)
const refreshing = ref(false)
const snack = ref({ show: false, text: '', color: 'success' })

const upliftPct = computed({
  get: () => Math.round((settings.value.upsell_min_price_uplift || 0) * 100),
  set: (v: number) => { settings.value.upsell_min_price_uplift = (Number(v) || 0) / 100 },
})
const tolerancePct = computed({
  get: () => Math.round((settings.value.expand_price_tolerance || 0) * 100),
  set: (v: number) => { settings.value.expand_price_tolerance = (Number(v) || 0) / 100 },
})

const tiles = computed(() => [
  { label: 'Dòng sản phẩm', value: counts.value.lines ?? 0 },
  { label: 'Dòng có vector', value: counts.value.vector_lines ?? 0 },
  { label: 'Vector SKU đã lưu', value: counts.value.sku_vectors ?? 0 },
  { label: 'Dòng lịch sử bán', value: counts.value.purchases ?? 0 },
  { label: 'Khách có lịch sử', value: counts.value.customers ?? 0 },
  { label: 'Khách có vector khẩu vị', value: counts.value.profiles ?? 0 },
])

const goals = [
  { title: 'Tất cả', value: 'all' },
  { title: 'Upsell', value: 'upsell' },
  { title: 'Mở rộng mã', value: 'expand' },
  { title: 'Tương tự', value: 'similar' },
]
const streams = [
  { key: 'upsell', title: 'Upsell' },
  { key: 'expand', title: 'Mở rộng mã' },
  { key: 'similar', title: 'Tương tự' },
]

const test = ref<{ customer: string | null; products: string[]; goal: string }>({ customer: null, products: [], goal: 'all' })
const customers = ref<any[]>([])
const customerSearch = ref('')
const customersLoading = ref(false)
const testing = ref(false)
const testError = ref('')
const result = ref<any>(null)

function toast(text: string, color = 'success') {
  snack.value = { show: true, text, color }
}
function errText(e: any) {
  return e?.response?.data?.message || e?.response?.data?.error || e?.message || 'Lỗi'
}
function formatTime(t: string) {
  return t ? new Date(t).toLocaleString('vi-VN') : ''
}
function pct(v: number) {
  return `${Math.round((v || 0) * 100)}%`
}
function money(v: number) {
  return Math.round(v).toLocaleString('vi-VN') + 'đ'
}
function priceText(it: any) {
  if (!it.price_to || it.price_to === it.price_from) return money(it.price_from)
  return `${money(it.price_from)} – ${money(it.price_to)}`
}
function queryName(q: string) {
  return q === 'customer+basket' ? 'khẩu vị khách + sản phẩm đang bàn' : q === 'basket' ? 'chỉ sản phẩm đang bàn' : q === 'customer' ? 'chỉ khẩu vị khách' : q
}
const dropNames: Record<string, string> = {
  in_order: 'đang trong đơn', recent_purchase: 'vừa nhập', unpriced: 'chưa có giá', out_of_scope: 'ngoài phạm vi',
  out_of_stock: 'hết hàng', no_vector: 'chưa có vector',
}
function droppedText(d: Record<string, number> | undefined) {
  const parts = Object.entries(d || {}).filter(([, n]) => n > 0).map(([k, n]) => `${n} ${dropNames[k] || k}`)
  return parts.length ? parts.join(', ') : 'không'
}

async function loadStatus() {
  const { data } = await api.get(`${base.value}/status`)
  status.value = data.status || {}
  counts.value = data.counts || {}
  return data
}

async function load() {
  loadError.value = ''
  try {
    const [s, st] = await Promise.all([api.get(`${base.value}/settings`), loadStatus()])
    settings.value = { ...s.data.settings, excluded_groups: s.data.settings.excluded_groups || [] }
    defaults.value = s.data.defaults
    salesTenant.value = s.data.sales_tenant || ''
    salesAllowed.value = s.data.sales_tenants_allowed || []
    // The server lists the page's own job first.
    const job = (st.jobs || [])[0]
    if (job) schedule.value = { enabled: !!job.is_active, cron: job.schedule_cron || '30 1 * * *' }
  } catch (e) {
    loadError.value = errText(e)
  }
}

async function saveSalesTenant() {
  savingSales.value = true
  try {
    const { data } = await api.put(`${base.value}/sales-source`, { sales_tenant: salesTenant.value })
    salesTenant.value = data.sales_tenant || ''
    toast('Đã lưu. Áp dụng từ lần làm mới tiếp theo.')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    savingSales.value = false
  }
}

async function saveSettings() {
  saving.value = true
  try {
    const { data } = await api.put(`${base.value}/settings`, settings.value)
    settings.value = { ...data.settings, excluded_groups: data.settings.excluded_groups || [] }
    toast('Đã lưu thông số')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    saving.value = false
  }
}

function resetDefaults() {
  if (defaults.value) settings.value = { ...defaults.value, excluded_groups: [...(defaults.value.excluded_groups || [])] }
}

async function saveSchedule() {
  savingSchedule.value = true
  try {
    const { data } = await api.put(`${base.value}/schedule`, schedule.value)
    schedule.value = { enabled: data.enabled, cron: data.cron }
    toast('Đã lưu lịch')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    savingSchedule.value = false
  }
}

let pollTimer: ReturnType<typeof setTimeout> | undefined
async function refreshNow() {
  refreshing.value = true
  try {
    await api.post(`${base.value}/refresh`)
    if (unmounted) return
    toast('Đang làm mới. Trang sẽ cập nhật trong vài phút.')
    // Poll only the status (unsaved edits in the form stay) for up to 40
    // minutes, the job's time limit.
    const started = Date.now()
    const before = status.value.finished_at
    const poll = async () => {
      try {
        await loadStatus()
      } catch {
        // keep polling
      }
      if (unmounted) return
      if (status.value.finished_at !== before || Date.now() - started > 40 * 60000) {
        refreshing.value = false
        pollTimer = undefined
        return
      }
      pollTimer = setTimeout(poll, 10000)
    }
    pollTimer = setTimeout(poll, 10000)
  } catch (e: any) {
    toast(e?.response?.status === 409 ? 'Đang có một lần làm mới chạy, chờ xong rồi thử lại.' : errText(e), 'error')
    refreshing.value = false
  }
}

let customerTimer: ReturnType<typeof setTimeout> | undefined
async function loadCustomers(q: string) {
  customersLoading.value = true
  try {
    const { data } = await api.get(`${base.value}/customers`, { params: { q } })
    customers.value = (data.customers || []).map((c: any) => ({ ...c, label: `${c.customer_code}${c.name ? ' - ' + c.name : ''} (${c.orders} lần nhập)` }))
  } catch {
    customers.value = []
  } finally {
    customersLoading.value = false
  }
}
watch(customerSearch, (q) => {
  clearTimeout(customerTimer)
  customerTimer = setTimeout(() => loadCustomers(q || ''), 300)
})

async function runTest() {
  testing.value = true
  testError.value = ''
  result.value = null
  try {
    const { data } = await api.post(`${base.value}/test`, {
      customer_code: test.value.customer || '', products: test.value.products, goal: test.value.goal, with_history: !!test.value.customer,
    })
    result.value = data
  } catch (e) {
    testError.value = errText(e)
  } finally {
    testing.value = false
  }
}

onMounted(load)
watch(isAdmin, (v) => {
  if (v && !customers.value.length) loadCustomers('')
}, { immediate: true })
onBeforeUnmount(() => {
  unmounted = true
  clearTimeout(pollTimer)
  clearTimeout(customerTimer)
})
</script>
