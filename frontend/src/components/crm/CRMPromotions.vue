<template>
  <v-card variant="outlined" :loading="loading || syncing">
    <v-card-text>
      <header class="d-flex align-center justify-space-between flex-wrap ga-3 mb-3">
        <div>
          <div class="d-flex align-center flex-wrap ga-2">
            <h2 class="text-subtitle-1 font-weight-bold">Khuyến mãi B2B</h2>
            <v-chip v-if="catalog" size="small" variant="tonal" :color="status[catalog.state].color">
              {{ status[catalog.state].label }}
            </v-chip>
          </div>
          <p class="text-caption text-medium-emphasis mt-1">
            Nguồn CDP · Đồng bộ thành công {{ catalog?.last_success_at ? formatDate(catalog.last_success_at) : 'chưa có' }}
          </p>
        </div>
        <div class="d-flex flex-wrap ga-2">
          <v-btn v-if="canViewJobs && catalog?.job?.id" size="small" variant="text"
            :to="{ name: 'job-detail', params: { tenantId, jobId: catalog.job.id } }">
            Lịch sử đồng bộ
          </v-btn>
          <v-btn v-if="canManage" size="small" variant="text" prepend-icon="mdi-cog-outline"
            :disabled="syncing" @click="openConfig()">
            Cấu hình
          </v-btn>
          <v-btn v-if="canManage && catalog && catalog.state !== 'unconfigured'" size="small"
            color="primary" variant="tonal" prepend-icon="mdi-sync" :loading="syncing" @click="syncNow">
            Đồng bộ ngay
          </v-btn>
          <v-btn icon="mdi-refresh" aria-label="Tải lại khuyến mãi B2B" size="small" variant="text"
            :disabled="loading || syncing" @click="loadCatalog" />
        </div>
      </header>

      <v-alert v-if="operation" :type="operation.type" variant="tonal" density="compact" class="mb-3">
        {{ operation.message }}
      </v-alert>
      <v-alert v-if="loadError" type="error" variant="tonal" density="compact">
        Không thể tải danh sách khuyến mãi B2B.
      </v-alert>
      <template v-else-if="catalog">
        <v-alert v-if="catalog.state !== 'current'" :type="status[catalog.state].alert" variant="tonal" density="compact" class="mb-3">
          {{ status[catalog.state].message }}
        </v-alert>

        <v-form v-if="catalog.state === 'current' || catalog.state === 'stale'"
          class="promo-filters mb-3" @submit.prevent="applyFilters">
          <v-text-field v-model="search" label="Tên chương trình, sản phẩm hoặc SKU" density="compact"
            variant="outlined" hide-details clearable maxlength="128" />
          <v-combobox v-model="customerCode" :items="customerCodes" label="Mã khách hàng" density="compact"
            variant="outlined" hide-details clearable maxlength="100" />
          <v-btn type="submit" variant="outlined" prepend-icon="mdi-filter-outline">Lọc</v-btn>
        </v-form>

        <template v-if="!loading">
          <section v-for="group in programGroups" :key="group.pending ? 'pending' : 'approved'" class="mb-4">
            <h3 class="text-subtitle-2 font-weight-bold mb-2">{{ group.title }}</h3>
            <v-alert v-if="group.pending && catalog.discovery_limited" type="warning" variant="tonal" density="compact" class="mb-2">
              Danh sách chờ duyệt chưa đầy đủ vì số chương trình CDP vượt giới hạn đồng bộ.
            </v-alert>
            <ul v-if="group.programs.length" class="promo-list" :aria-label="group.title">
              <li v-for="program in group.programs" :key="program.program_code" class="promo-program">
                <div class="d-flex align-center justify-space-between flex-wrap ga-2">
                  <div class="d-flex align-center flex-wrap ga-2">
                    <h4 class="text-body-1 font-weight-bold">{{ program.program_name }}</h4>
                    <v-chip size="x-small" variant="outlined">{{ program.program_code }}</v-chip>
                    <v-chip v-if="group.pending && program.source_status === 'inactive'" size="x-small" variant="tonal">
                      Chưa bật trên CDP
                    </v-chip>
                    <v-chip v-else-if="group.pending && Date.parse(program.starts_at) > Date.now()" size="x-small" variant="tonal">
                      Sắp áp dụng
                    </v-chip>
                  </div>
                  <v-btn v-if="group.pending && program.conditions?.length" size="small" color="primary" variant="tonal"
                    :disabled="catalog.state !== 'current' || syncing || configLoading" @click="openConfig(program)">
                    Duyệt cho đại lý
                  </v-btn>
                </div>
                <p class="text-caption text-medium-emphasis mt-1">
                  Hiệu lực {{ formatDate(program.starts_at) }} – {{ formatDate(program.ends_at) }}
                </p>
                <p v-if="!filters.customerCode && program.audience" class="text-caption text-medium-emphasis mt-1">
                  {{ program.audience.all_customers ? 'Tất cả đại lý đã xác minh' : `Đại lý ${program.audience.customer_codes?.join(', ') || 'được duyệt'}` }}
                </p>
                <ul v-if="program.conditions?.length" class="promo-conditions mt-2" aria-label="Điều kiện áp dụng">
                  <li v-for="(condition, index) in program.conditions" :key="index" class="text-body-2">
                    <span v-if="condition.condition_code" class="text-caption text-medium-emphasis mr-2">{{ condition.condition_code }}</span>
                    <span v-if="condition.buy_quantity || condition.buy_skus?.length">
                      {{ describePurchase(condition, program.sku_names) }}
                    </span>
                    <span v-if="condition.min_invoice_amount">
                      {{ condition.buy_quantity || condition.buy_skus?.length ? ' · Đơn từ ' : 'Đơn từ ' }}{{ formatMoney(condition.min_invoice_amount) }}
                    </span>
                    <span v-if="condition.gift_quantity && condition.gift_skus?.length === 1" class="font-weight-medium">
                      → Tặng {{ formatNumber(condition.gift_quantity) }} × {{ formatSKUs(condition.gift_skus, program.sku_names) }}
                    </span>
                    <span v-else-if="condition.gift_skus?.length" class="font-weight-medium">
                      → Quà tặng {{ formatSKUs(condition.gift_skus, program.sku_names) }}
                      <template v-if="condition.gift_quantity"> · Số lượng theo thể lệ {{ formatNumber(condition.gift_quantity) }}</template>
                    </span>
                    <span v-else-if="condition.gift_quantity" class="font-weight-medium">
                      → Tặng {{ formatNumber(condition.gift_quantity) }} món
                    </span>
                    <span v-if="condition.discount_value" class="font-weight-medium">
                      → Giảm {{ condition.discount_type === 'percent' ? `${formatNumber(condition.discount_value)}%` : formatMoney(condition.discount_value) }}
                      <template v-if="condition.discount_quantity"> cho tối đa {{ formatNumber(condition.discount_quantity) }} món</template>
                      <template v-if="condition.discount_skus?.length"> thuộc {{ formatSKUs(condition.discount_skus, program.sku_names) }}</template>
                    </span>
                    <v-chip v-if="condition.requires_confirmation" size="x-small" color="warning" variant="tonal" class="ml-2">
                      Cần xác nhận
                    </v-chip>
                  </li>
                </ul>
                <p v-else class="text-caption text-medium-emphasis mt-1">Chưa có thể lệ đủ để duyệt.</p>
              </li>
            </ul>
            <p v-else-if="catalog.state === 'current' && !(group.pending && catalog.discovery_limited)" role="status" class="text-body-2 text-medium-emphasis">
              {{ group.pending ? 'Chưa có chương trình mới cần duyệt.' : 'Chưa có chương trình phù hợp.' }}
            </p>
          </section>
        </template>
      </template>
    </v-card-text>

    <v-dialog v-if="canManage" v-model="configOpen" max-width="760" scrollable
      :persistent="saving || botAccessLoading.length > 0" aria-labelledby="promotion-config-title">
      <v-card :loading="configLoading">
        <v-card-title id="promotion-config-title" tag="h3">
          {{ reviewProgram ? 'Duyệt chương trình cho đại lý' : 'Cấu hình khuyến mãi B2B' }}
        </v-card-title>
        <v-card-text>
          <v-alert v-if="configError" type="error" variant="tonal" density="compact" class="mb-3">
            {{ configError }}
          </v-alert>
          <template v-if="configLoaded">
            <v-alert v-if="!configured" type="warning" variant="tonal" density="compact" class="mb-3">
              CQA chưa cấu hình kết nối chỉ đọc tới CDP.
            </v-alert>
            <v-switch v-if="!reviewProgram" v-model="scheduleEnabled" label="Tự động đồng bộ mỗi 10 phút" color="primary"
              density="compact" hide-details :disabled="saving || (!configured && !scheduleEnabled)" />
            <section v-if="!reviewProgram && botAccess" class="promo-bot-access mt-4" aria-labelledby="promotion-bot-access-title">
              <h4 id="promotion-bot-access-title" class="text-body-2 font-weight-bold">
                {{ $t('promo_bot_access_title') }}
              </h4>
              <p class="text-caption text-medium-emphasis mb-2">
                {{ $t('promo_bot_access_description') }}
              </p>
              <v-alert v-if="botAccessError" type="error" variant="tonal" density="compact" class="mb-2">
                {{ $t('promo_bot_access_save_failed') }}
              </v-alert>
              <v-switch v-for="mode in botAccessModes" :key="mode" :model-value="botAccess[mode]"
                :label="$t(`promo_bot_access_${mode}`)" color="primary" density="compact" hide-details
                :loading="botAccessLoading.includes(mode)" :disabled="saving || botAccessLoading.includes(mode)"
                @update:model-value="setBotAccess(mode, Boolean($event))" />
            </section>
            <p v-if="!reviewProgram && !drafts.length" class="text-body-2 text-medium-emphasis my-3">
              Chọn chương trình trong danh sách Chờ duyệt để thêm phạm vi áp dụng.
            </p>
            <div v-for="draft in visibleDrafts" :key="draft.programCode" class="promo-approval">
              <div class="d-flex align-center flex-wrap ga-2">
                <span class="text-body-2 font-weight-bold">{{ draft.programName || draft.programCode }}</span>
                <v-chip v-if="draft.programName" size="x-small" variant="outlined">{{ draft.programCode }}</v-chip>
                <v-spacer />
                <v-btn v-if="!reviewProgram" icon="mdi-close" :aria-label="`Bỏ duyệt ${draft.programCode}`" title="Bỏ duyệt" size="small" variant="text"
                  :disabled="saving" @click="drafts = drafts.filter(item => item.programCode !== draft.programCode)" />
              </div>
              <v-checkbox v-model="draft.allCustomers" label="Áp dụng cho tất cả đại lý đã xác minh"
                density="compact" hide-details :disabled="saving" />
              <v-text-field v-if="!draft.allCustomers" v-model="draft.customerCodes" label="Mã khách hàng áp dụng"
                density="compact" variant="outlined" hint="Phân cách bằng dấu phẩy" persistent-hint :disabled="saving" />
              <v-checkbox v-model="draft.poolBuySKUs" label="Cộng số lượng mua giữa các SKU đủ điều kiện"
                density="compact" hide-details :disabled="saving" />
              <v-checkbox v-model="draft.repeatGifts" label="Nhân số quà theo bội số lượng mua"
                density="compact" hide-details :disabled="saving" />
            </div>
          </template>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn :disabled="saving || botAccessLoading.length > 0" @click="configOpen = false">Đóng</v-btn>
          <v-btn v-if="configConflict" color="primary" variant="flat" @click="reloadAfterConflict">Tải lại danh sách</v-btn>
          <v-btn v-else color="primary" variant="flat" :loading="saving"
            :disabled="!configLoaded || botAccessLoading.length > 0" @click="saveConfig">
            {{ reviewProgram ? 'Lưu phê duyệt' : 'Lưu cấu hình' }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { isAxiosError } from 'axios'
import api from '../../api'

type CatalogState = 'unconfigured' | 'pending' | 'current' | 'stale' | 'unavailable'
type Approval = {
  program_code: string
  all_customers: boolean
  customer_codes: string[]
  pool_buy_skus?: boolean
  repeat_gifts: boolean
}
type Condition = {
  condition_code?: string
  buy_quantity?: number
  buy_skus?: string[]
  buy_quantity_pooled?: boolean
  gift_quantity?: number
  gift_skus?: string[]
  min_invoice_amount?: number
  discount_type?: string
  discount_value?: number
  discount_quantity?: number
  discount_skus?: string[]
  requires_confirmation?: boolean
}
type Program = {
  program_code: string
  program_name: string
  starts_at: string
  ends_at: string
  conditions: Condition[]
  source_status?: 'active' | 'inactive'
  audience?: Approval
  sku_names?: Record<string, string>
}
type Job = { id: string; is_active: boolean }
type Catalog = { state: CatalogState; last_success_at?: string; programs: Program[]; pending_programs?: Program[]; discovery_limited?: boolean; job?: Job }
type BotAccessMode = 'zalo_oa' | 'personal_zalo' | 'internbot'
type BotAccess = Record<BotAccessMode, boolean>
type Config = { configured: boolean; approvals: Approval[]; approval_revision?: number; job?: Job; bot_access?: BotAccess }
type Draft = { programCode: string; programName?: string; allCustomers: boolean; customerCodes: string; poolBuySKUs: boolean; repeatGifts: boolean }

const props = defineProps<{ tenantId: string; customerCodes: string[]; canManage: boolean; canViewJobs: boolean }>()
const status: Record<CatalogState, { label: string; color: string; alert: 'info' | 'warning'; message: string }> = {
  unconfigured: { label: 'Chưa cấu hình', color: 'grey', alert: 'info', message: 'Cần cấu hình nguồn đọc CDP.' },
  pending: { label: 'Chờ đồng bộ', color: 'info', alert: 'info', message: 'Đang chờ lần đồng bộ đầu tiên từ CDP.' },
  current: { label: 'Đã đồng bộ', color: 'success', alert: 'info', message: '' },
  stale: { label: 'Dữ liệu cũ', color: 'warning', alert: 'warning', message: 'Danh sách dưới đây từ lần đồng bộ thành công gần nhất. Cần xác nhận với nhân viên trước khi áp dụng.' },
  unavailable: { label: 'Chưa có dữ liệu', color: 'warning', alert: 'warning', message: 'Chưa lấy được dữ liệu khuyến mãi từ nguồn CDP.' },
}

const catalog = ref<Catalog | null>(null)
const programGroups = computed(() => {
  const current = catalog.value
  if (current?.state !== 'current' && current?.state !== 'stale') return []
  const approved = {
    title: current.state === 'stale' ? 'Đã duyệt · lần đồng bộ gần nhất' : 'Đã duyệt và đang áp dụng',
    pending: false,
    programs: current.programs,
  }
  if (!props.canManage) return [approved]
  return [{ title: 'Chờ duyệt', pending: true, programs: current.pending_programs ?? [] }, approved]
})
const loading = ref(false)
const syncing = ref(false)
const loadError = ref(false)
const operation = ref<{ message: string; type: 'success' | 'error' } | null>(null)
const search = ref<string | null>('')
const customerCode = ref<string | null>('')
const filters = ref({ search: '', customerCode: '' })

const configOpen = ref(false)
const configLoading = ref(false)
const configLoaded = ref(false)
const configError = ref('')
const configConflict = ref(false)
const configured = ref(false)
const scheduleEnabled = ref(false)
const savedScheduleEnabled = ref(false)
const approvalRevision = ref<number>()
const saving = ref(false)
const drafts = ref<Draft[]>([])
const reviewProgram = ref<Program>()
const botAccessModes: BotAccessMode[] = ['zalo_oa', 'personal_zalo', 'internbot']
const botAccess = ref<BotAccess | null>(null)
const botAccessLoading = ref<BotAccessMode[]>([])
const botAccessError = ref<BotAccessMode | ''>('')
const visibleDrafts = computed(() => reviewProgram.value
  ? drafts.value.filter(draft => draft.programCode === reviewProgram.value?.program_code)
  : drafts.value)
let listRequest: AbortController | undefined
let listPolling: number | undefined
let disposed = false

const dateFormat = new Intl.DateTimeFormat('vi-VN', { dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh' })
const numberFormat = new Intl.NumberFormat('vi-VN')
const moneyFormat = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' })
const formatDate = (iso: string) => dateFormat.format(new Date(iso))
const formatNumber = (value: number) => numberFormat.format(value)
const formatMoney = (value: number) => moneyFormat.format(value)
const formatSKUs = (skus: string[], names?: Record<string, string>) =>
  skus.map(sku => names?.[sku] ? `${names[sku]} (${sku})` : sku).join(', ')
const endpoint = () => `/tenants/${props.tenantId}/crm/promotions`

function describePurchase(condition: Condition, names?: Record<string, string>) {
  const skus = condition.buy_skus ?? []
  const products = formatSKUs(skus, names)
  if (!condition.buy_quantity) return `Hàng mua ${products}`
  const quantity = formatNumber(condition.buy_quantity)
  if (skus.length === 1) return `Mua ${quantity} × ${products}`
  if (condition.buy_quantity_pooled) return `Mua ${quantity} món trong nhóm ${products}`
  return `Ngưỡng mua ${quantity} món${products ? ` · SKU theo thể lệ ${products}` : ''}`
}

onMounted(() => {
  void loadCatalog()
  listPolling = window.setInterval(reloadIfVisible, 60_000)
  window.addEventListener('focus', reloadIfVisible)
})
onUnmounted(() => {
  disposed = true
  window.clearInterval(listPolling)
  window.removeEventListener('focus', reloadIfVisible)
  listRequest?.abort()
})

function reloadIfVisible() {
  if (!loading.value && !syncing.value && !saving.value && document.visibilityState === 'visible') void loadCatalog()
}

async function loadCatalog() {
  if (disposed) return
  listRequest?.abort()
  const request = new AbortController()
  listRequest = request
  loading.value = true
  loadError.value = false
  try {
    const { data } = await api.get<Catalog>(endpoint(), {
      params: { search: filters.value.search || undefined, customer_code: filters.value.customerCode || undefined },
      signal: request.signal,
    })
    if (!request.signal.aborted) catalog.value = data
  } catch {
    if (!request.signal.aborted) loadError.value = true
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

function applyFilters() {
  filters.value = { search: search.value?.trim() || '', customerCode: customerCode.value?.trim() || '' }
  void loadCatalog()
}

async function syncNow() {
  if (syncing.value) return
  syncing.value = true
  operation.value = null
  try {
    const { data } = await api.post<{ program_count: number }>(`${endpoint()}/sync`)
    operation.value = { type: 'success', message: `Đã đồng bộ ${formatNumber(data.program_count)} chương trình.` }
  } catch (error) {
    const running = isAxiosError(error) && error.response?.status === 409
    operation.value = { type: 'error', message: running ? 'Đang có lần đồng bộ chạy. Vui lòng thử lại sau.' : 'Đồng bộ khuyến mãi chưa thành công.' }
  } finally {
    await loadCatalog()
    syncing.value = false
  }
}

async function openConfig(program?: Program) {
  if (configLoading.value) return
  reviewProgram.value = program
  configOpen.value = true
  configLoaded.value = false
  configError.value = ''
  configConflict.value = false
  botAccess.value = null
  botAccessError.value = ''
  configLoading.value = true
  try {
    const { data } = await api.get<Config>(`${endpoint()}/config`)
    configured.value = data.configured
    scheduleEnabled.value = savedScheduleEnabled.value = data.job?.is_active ?? false
    approvalRevision.value = data.approval_revision
    botAccess.value = data.bot_access ?? null
    if (program && data.approvals?.some(approval => approval.program_code === program.program_code)) {
      configConflict.value = true
      configError.value = 'Chương trình vừa được duyệt. Tải lại danh sách để xem phạm vi áp dụng.'
      return
    }
    const programNames = new Map(catalog.value?.programs.map(item => [item.program_code, item.program_name]))
    if (program) programNames.set(program.program_code, program.program_name)
    drafts.value = (data.approvals ?? []).map(approval => ({
      programCode: approval.program_code,
      programName: programNames.get(approval.program_code),
      allCustomers: approval.all_customers,
      customerCodes: approval.customer_codes?.join(', ') || '',
      poolBuySKUs: approval.pool_buy_skus ?? false,
      repeatGifts: approval.repeat_gifts,
    }))
    if (program) {
      drafts.value.push({ programCode: program.program_code, programName: program.program_name, allCustomers: false, customerCodes: '', poolBuySKUs: false, repeatGifts: false })
    }
    configLoaded.value = true
  } catch {
    configError.value = 'Không thể tải cấu hình khuyến mãi B2B.'
  } finally {
    configLoading.value = false
  }
}

async function setBotAccess(mode: BotAccessMode, enabled: boolean) {
  const current = botAccess.value
  if (!current || saving.value || botAccessLoading.value.includes(mode) || current[mode] === enabled) return
  const previous = current[mode]
  current[mode] = enabled
  botAccessLoading.value.push(mode)
  botAccessError.value = ''
  try {
    const { data } = await api.put<{ mode: BotAccessMode; enabled: boolean }>(`${endpoint()}/bot-access/${mode}`, { enabled })
    current[mode] = data.enabled
  } catch {
    current[mode] = previous
    botAccessError.value = mode
  } finally {
    botAccessLoading.value = botAccessLoading.value.filter(item => item !== mode)
  }
}

function reloadAfterConflict() {
  configOpen.value = false
  void loadCatalog()
}

async function saveConfig() {
  if (saving.value || botAccessLoading.value.length || !configLoaded.value) return
  const approvals = drafts.value.map(draft => ({
    program_code: draft.programCode,
    all_customers: draft.allCustomers,
    customer_codes: draft.allCustomers ? [] : [...new Set(draft.customerCodes.split(',').map(code => code.trim().toUpperCase()).filter(Boolean))],
    pool_buy_skus: draft.poolBuySKUs,
    repeat_gifts: draft.repeatGifts,
  }))
  if (approvals.some(approval => !approval.all_customers && !approval.customer_codes.length)) {
    configError.value = 'Chọn đối tượng áp dụng cho từng chương trình.'
    return
  }
  saving.value = true
  configError.value = ''
  try {
    await api.put(`${endpoint()}/config`, {
      approvals,
      ...(!reviewProgram.value && scheduleEnabled.value !== savedScheduleEnabled.value
        ? { schedule_enabled: scheduleEnabled.value }
        : {}),
      ...(approvalRevision.value === undefined ? {} : { approval_revision: approvalRevision.value }),
    })
    configOpen.value = false
    operation.value = { message: reviewProgram.value ? 'Đã lưu phạm vi tư vấn cho đại lý.' : 'Đã lưu cấu hình khuyến mãi B2B.', type: 'success' }
    await loadCatalog()
  } catch (error) {
    const code = isAxiosError(error) ? error.response?.data?.error : undefined
    configConflict.value = code === 'approvals_changed' || code === 'promotion_not_discovered'
    configError.value = code === 'promotion_not_discovered'
      ? 'Chương trình chưa có trong bản đồng bộ mới nhất. Tải lại danh sách hoặc đồng bộ từ CDP rồi thử lại.'
      : code === 'approvals_changed'
        ? 'Phạm vi duyệt vừa thay đổi. Tải lại danh sách rồi chọn lại phạm vi áp dụng.'
        : 'Không thể lưu cấu hình khuyến mãi B2B. Kiểm tra đối tượng áp dụng.'
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.promo-filters {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
}

.promo-list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.promo-program, .promo-approval {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  overflow-wrap: anywhere;
  padding: 12px 0;
}

.promo-conditions {
  padding-left: 1.1rem;
}

@media (max-width: 600px) {
  .promo-filters {
    grid-template-columns: 1fr;
  }
}
</style>
