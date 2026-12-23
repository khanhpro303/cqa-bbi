<template>
  <v-card class="cqa-floating promos" tag="section" aria-label="Khuyến mãi B2B">
    <v-progress-linear v-if="loading || syncing" indeterminate color="primary" height="2" class="busy" />

    <header class="head">
      <ViewModeToggle v-model="selectedSource" label="Chọn nguồn chương trình khuyến mãi" :options="sources"
        :disabled="syncing || configOpen || configLoading || saving" />
      <div v-if="catalog" class="source">
        <span class="cqa-pill" :class="status[catalog.state].look">
          <v-icon size="14" aria-hidden="true">{{ status[catalog.state].icon }}</v-icon>{{ status[catalog.state].label }}
        </span>
        <span v-if="catalog.job">{{ catalog.job.is_active ? 'Tự động mỗi 10 phút' : 'Đồng bộ thủ công' }}</span>
        <span class="synced">Nguồn {{ sourceLabel }} · {{ catalog.last_success_at ? `cập nhật ${formatDate(catalog.last_success_at)}` : 'chưa đồng bộ thành công lần nào' }}</span>
      </div>
      <div class="actions">
        <v-btn v-if="canViewJobs && catalog?.job?.id" variant="text" class="text-none" prepend-icon="mdi-history"
          :to="{ name: 'job-detail', params: { tenantId, jobId: catalog.job.id } }">
          Lịch sử đồng bộ
        </v-btn>
        <v-btn v-if="canManage" variant="outlined" class="text-none" prepend-icon="mdi-cog-outline" :disabled="syncing" @click="openConfig()">
          Cấu hình
        </v-btn>
        <v-btn v-if="canManage && catalog && catalog.state !== 'unconfigured'" color="primary" variant="flat" class="text-none"
          prepend-icon="mdi-sync" :loading="syncing" @click="syncNow">
          Đồng bộ ngay
        </v-btn>
        <v-btn icon="mdi-refresh" aria-label="Tải lại khuyến mãi B2B" title="Tải lại khuyến mãi B2B" size="small" variant="text"
          :disabled="loading || syncing" @click="loadCatalog()" />
      </div>
    </header>

    <div class="notices">
      <v-alert v-if="operation" :type="operation.type" variant="tonal" density="compact" closable @click:close="operation = null">
        {{ operation.message }}
      </v-alert>
      <v-alert v-if="loadError" type="error" variant="tonal" density="compact">
        <div class="d-flex align-center justify-space-between flex-wrap ga-2">
          <span>Không thể tải danh sách khuyến mãi B2B.</span>
          <v-btn size="small" variant="text" color="error" class="text-none" @click="loadCatalog()">Thử lại</v-btn>
        </div>
      </v-alert>
      <template v-if="catalog">
        <v-alert v-if="catalog.state !== 'current'" :type="status[catalog.state].alert" variant="tonal" density="compact">
          {{ status[catalog.state].message }}
        </v-alert>
        <v-alert v-if="isWebDealer && catalog.incomplete_count" type="warning" variant="tonal" density="compact">
          {{ formatNumber(catalog.incomplete_count) }} chương trình có thể lệ thiếu hoặc không hợp lệ. Kiểm tra cấu hình trên Web Dealer để dùng khi tư vấn.
        </v-alert>
        <v-alert v-if="canReview && hasList && catalog.discovery_limited" type="warning" variant="tonal" density="compact">
          Danh sách chờ duyệt chưa đầy đủ vì số chương trình CDP vượt giới hạn đồng bộ.
        </v-alert>
      </template>
    </div>

    <template v-if="catalog && hasList">
      <StatusTiles v-model="scope" :items="scopes" label="Lọc theo trạng thái chương trình" testid="promo-scope" />

      <v-form class="cqa-tools filters" role="search" aria-label="Lọc chương trình khuyến mãi" @submit.prevent="applyFilters">
        <v-text-field v-model="search" class="by-name" aria-label="Tên chương trình, sản phẩm hoặc SKU" placeholder="Tên chương trình, sản phẩm hoặc SKU"
          prepend-inner-icon="mdi-magnify" density="compact" single-line hide-details clearable maxlength="128" />
        <v-combobox v-model="customerCode" :items="customerCodes" class="by-dealer" label="Mã khách hàng"
          prepend-inner-icon="mdi-store-outline" density="compact" single-line hide-details clearable maxlength="100" />
        <v-btn v-if="hasActiveFilters" variant="text" class="text-none" prepend-icon="mdi-close" @click="clearFilters">Xóa lọc</v-btn>
        <ViewModeToggle v-model="productView" class="products-as" label="Cách xem sản phẩm" :options="productViews" />
      </v-form>

      <div ref="board" class="board" :class="{ 'is-narrow': narrow }">
        <div v-if="shownItems.length" class="list" @keydown.down.prevent="walk($event, 1)" @keydown.up.prevent="walk($event, -1)">
          <section v-for="group in shownGroups" :key="group.title">
            <h3 v-if="shownGroups.length > 1 || !group.pending">
              {{ group.title }} <span>{{ formatNumber(group.items.length) }}</span>
            </h3>
            <ul v-if="group.items.length" :aria-label="group.title">
              <li v-for="(item, index) in group.items" :key="keyOf(item.program)" :style="{ '--index': Math.min(index, 12) }">
                <PromoTicket v-bind="item" :pending="group.pending" :selected="!narrow && item.program === chosen?.program"
                  @click="choose(keyOf(item.program))" />
              </li>
            </ul>
            <p v-else-if="catalog.state === 'current' && !(group.pending && catalog.discovery_limited)" class="none">
              {{ group.pending ? 'Chưa có chương trình mới cần duyệt.' : 'Chưa có chương trình phù hợp.' }}
            </p>
          </section>
        </div>
        <Transition v-if="detail && !narrow" name="detail" mode="out-in">
          <div :key="keyOf(detail.program)" class="pane">
            <PromoDetail v-bind="detail" @review="openConfig(detail.program)" @edit="openConfig(undefined, detail.program.program_code)" />
          </div>
        </Transition>
        <div v-if="!shownItems.length" class="cqa-empty" role="status">
          <v-icon size="34" aria-hidden="true">{{ scope === 'pending' ? 'mdi-check-all' : 'mdi-tag-off-outline' }}</v-icon>
          <span v-if="scope === 'pending' && catalog.discovery_limited">Bản đồng bộ này chưa có chương trình chờ duyệt.</span>
          <span v-else>{{ scope === 'pending' ? 'Chưa có chương trình mới cần duyệt.' : 'Chưa có chương trình phù hợp.' }}</span>
          <v-btn v-if="hasActiveFilters" size="small" variant="tonal" class="text-none" @click="clearFilters">Xóa bộ lọc</v-btn>
          <v-btn v-else-if="scope !== 'all'" size="small" variant="tonal" class="text-none" @click="scope = 'all'">Xem tất cả</v-btn>
        </div>
      </div>

      <footer v-if="shownItems.length" class="note">
        <span>{{ formatNumber(shownItems.length) }} chương trình · {{ formatNumber(ruleCount) }} thể lệ</span>
        <span>{{ isWebDealer
          ? 'AI tư vấn theo thể lệ Web Dealer, thời gian hiệu lực và đúng phạm vi đại lý từ nguồn.'
          : 'AI chỉ tư vấn các chương trình đã duyệt, còn hiệu lực và đúng phạm vi đại lý.' }}</span>
      </footer>
    </template>

    <div v-else-if="loading && !catalog" class="board">
      <div class="list"><v-skeleton-loader v-for="n in 4" :key="n" type="list-item-avatar-two-line" /></div>
      <v-skeleton-loader class="pane" type="heading, list-item-two-line, image" />
    </div>

    <v-dialog v-if="detail && narrow" v-model="detailOpen" fullscreen transition="dialog-bottom-transition">
      <v-card class="sheet">
        <div class="sheet-bar">
          <span>Chi tiết chương trình</span>
          <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng chi tiết chương trình" @click="detailOpen = false" />
        </div>
        <PromoDetail v-bind="detail" @review="openConfig(detail.program)" @edit="openConfig(undefined, detail.program.program_code)" />
      </v-card>
    </v-dialog>

    <!-- Config & Approval Dialog -->
    <v-dialog
      v-if="canManage"
      v-model="configOpen"
      max-width="760"
      scrollable
      :persistent="saving"
      aria-labelledby="promotion-config-title"
    >
      <v-card class="cqa-dialog" :loading="configLoading">
        <v-card-title id="promotion-config-title" tag="h3" class="ma-0">
          <v-icon>{{ reviewProgram ? 'mdi-check-decagram-outline' : 'mdi-cog-outline' }}</v-icon>
          <span>{{ reviewProgram ? 'Duyệt chương trình cho đại lý' : `Cấu hình nguồn ${sourceLabel}` }}</span>
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng hộp thoại" :disabled="saving" @click="configOpen = false" />
        </v-card-title>

        <v-card-text>
          <v-alert v-if="configError" type="error" variant="tonal" density="compact" class="mb-4">
            {{ configError }}
          </v-alert>

          <template v-if="configLoaded">
            <v-alert v-if="!configured" type="warning" variant="tonal" density="compact" class="mb-4">
              CQA chưa cấu hình kết nối chỉ đọc tới {{ sourceLabel }}.
            </v-alert>

            <v-sheet v-if="!reviewProgram" class="cqa-panel px-4 py-2 mb-4">
              <v-switch
                v-model="scheduleEnabled"
                label="Tự động đồng bộ mỗi 10 phút"
                color="primary"
                density="compact"
                hide-details
                :disabled="saving || (!configured && !scheduleEnabled)"
              />
            </v-sheet>

            <v-sheet v-if="reviewProgram" class="cqa-panel pa-4 mb-4">
              <div class="d-flex align-center flex-wrap ga-2">
                <span class="text-body-1 font-weight-bold">{{ reviewProgram.program_name }}</span>
                <code>{{ reviewProgram.program_code }}</code>
              </div>
              <p class="text-caption text-medium-emphasis mt-1 mb-0">
                {{ formatValidity(reviewProgram) }}
                · {{ formatNumber(reviewProgram.conditions?.length ?? 0) }} thể lệ áp dụng
              </p>
            </v-sheet>

            <p v-if="!isWebDealer && !reviewProgram && !drafts.length" class="text-body-2 text-medium-emphasis my-3">
              Chọn chương trình trong danh sách Chờ duyệt để thêm phạm vi áp dụng.
            </p>

            <div v-if="!isWebDealer" class="d-flex flex-column ga-3">
              <v-sheet
                v-for="draft in visibleDrafts"
                :key="draft.programCode"
                class="cqa-panel pa-4"
                :class="{ 'is-focused': focusedProgramCode === draft.programCode }"
              >
                <div v-if="!reviewProgram" class="d-flex align-center flex-wrap ga-2 mb-2">
                  <span class="text-body-2 font-weight-bold">{{ draft.programName || draft.programCode }}</span>
                  <code v-if="draft.programName">{{ draft.programCode }}</code>
                  <v-spacer />
                  <v-btn
                    icon="mdi-close"
                    :aria-label="`Bỏ duyệt ${draft.programCode}`"
                    title="Bỏ duyệt"
                    size="small"
                    variant="text"
                    color="error"
                    :disabled="saving"
                    @click="drafts = drafts.filter(item => item.programCode !== draft.programCode)"
                  />
                </div>
                <v-checkbox
                  v-model="draft.allCustomers"
                  label="Áp dụng cho tất cả đại lý đã xác minh"
                  density="compact"
                  hide-details
                  :disabled="saving"
                />
                <v-text-field
                  v-if="!draft.allCustomers"
                  v-model="draft.customerCodes"
                  label="Mã khách hàng áp dụng"
                  density="compact"
                  hint="Phân cách bằng dấu phẩy"
                  persistent-hint
                  class="mt-2 mb-1"
                  :disabled="saving"
                />
                <v-checkbox
                  v-model="draft.poolBuySKUs"
                  label="Cộng số lượng mua giữa các SKU đủ điều kiện"
                  density="compact"
                  hide-details
                  :disabled="saving"
                />
                <v-checkbox
                  v-model="draft.repeatGifts"
                  label="Nhân số quà theo bội số lượng mua"
                  density="compact"
                  hide-details
                  :disabled="saving"
                />
              </v-sheet>
            </div>
          </template>
        </v-card-text>

        <v-card-actions>
          <v-spacer />
          <v-btn :disabled="saving" @click="configOpen = false">Đóng</v-btn>
          <v-btn v-if="configConflict" color="primary" variant="flat" @click="reloadAfterConflict">
            Tải lại danh sách
          </v-btn>
          <v-btn
            v-else
            color="primary"
            variant="flat"
            :loading="saving"
            :disabled="!configLoaded || (isWebDealer && scheduleEnabled === savedScheduleEnabled)"
            @click="saveConfig"
          >
            {{ reviewProgram ? 'Lưu phê duyệt' : 'Lưu cấu hình' }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import api from '../../api'
import { useAfterTyping } from '../../composables/useAfterTyping'
import { useElementWidth } from '../../composables/useElementWidth'
import StatusTiles, { type StatusTile } from '../StatusTiles.vue'
import ViewModeToggle from '../ViewModeToggle.vue'
import PromoDetail from './PromoDetail.vue'
import PromoTicket from './PromoTicket.vue'
import {
  categoryOf, formatDate, formatNumber, formatValidity, timingOf,
  type Approval, type Catalog, type CatalogState, type Job, type Program, type PromotionSource,
} from './promotions'

type Scope = 'all' | 'pending' | 'running' | 'upcoming'
type Config = { configured: boolean; approvals: Approval[]; approval_revision?: number; job?: Job }
type Draft = {
  programCode: string
  programName?: string
  allCustomers: boolean
  customerCodes: string
  poolBuySKUs: boolean
  repeatGifts: boolean
}

const props = defineProps<{
  tenantId: string
  initialSource?: PromotionSource
  customerCodes: string[]
  canManage: boolean
  canViewJobs: boolean
}>()

const sources = [
  { value: 'mini_app', icon: 'mdi-cellphone', label: 'Mini App' },
  { value: 'web_dealer', icon: 'mdi-web', label: 'Web Dealer' },
] as const
const productViews = [
  { value: 'sku', icon: 'mdi-view-grid-outline', label: 'Theo SKU' },
  { value: 'parent', icon: 'mdi-layers-outline', label: 'Theo mã cha' },
] as const

const status = computed<Record<CatalogState, { label: string; look: string; icon: string; alert: 'info' | 'warning'; message: string }>>(() => ({
  not_ready: {
    label: 'Nguồn chưa sẵn sàng',
    look: 'is-warning',
    icon: 'mdi-database-alert-outline',
    alert: 'warning',
    message: 'Web Dealer chưa có cấu trúc dữ liệu khuyến mãi sẵn sàng để đồng bộ.',
  },
  unconfigured: {
    label: 'Chưa cấu hình',
    look: 'is-quiet',
    icon: 'mdi-cog-outline',
    alert: 'info',
    message: `Cần cấu hình kết nối chỉ đọc tới ${sourceLabel.value}.`,
  },
  pending: {
    label: 'Chờ đồng bộ',
    look: 'is-info',
    icon: 'mdi-clock-outline',
    alert: 'info',
    message: `Đang chờ lần đồng bộ đầu tiên từ ${sourceLabel.value}.`,
  },
  current: {
    label: 'Đã đồng bộ',
    look: 'is-success',
    icon: 'mdi-check-circle-outline',
    alert: 'info',
    message: '',
  },
  stale: {
    label: 'Dữ liệu cũ',
    look: 'is-warning',
    icon: 'mdi-alert-circle-outline',
    alert: 'warning',
    message: 'Danh sách dưới đây từ lần đồng bộ thành công gần nhất. Cần xác nhận với nhân viên trước khi áp dụng.',
  },
  unavailable: {
    label: 'Chưa có dữ liệu',
    look: 'is-warning',
    icon: 'mdi-alert-circle-outline',
    alert: 'warning',
    message: `Chưa lấy được dữ liệu khuyến mãi từ ${sourceLabel.value}.`,
  },
}))

const catalog = ref<Catalog | null>(null)
const selectedSource = ref<PromotionSource>(props.initialSource ?? 'mini_app')
const isWebDealer = computed(() => selectedSource.value === 'web_dealer')
const sourceLabel = computed(() => isWebDealer.value ? 'Web Dealer' : 'Mini App (CDP)')
/** Only the Mini App has programs that wait for someone to pick their dealers. */
const canReview = computed(() => props.canManage && !isWebDealer.value)
const scope = ref<Scope>('all')
const productView = ref<'sku' | 'parent'>('sku')
const search = ref<string | null>('')
// Null, not '': a combobox takes an empty text for a chosen value.
const customerCode = ref<string | null>(null)
const filters = ref({ search: '', customerCode: '' })
const hasActiveFilters = computed(() => Boolean(filters.value.search || filters.value.customerCode || search.value?.trim() || customerCode.value?.trim()))

const hasList = computed(() => catalog.value?.state === 'current' || catalog.value?.state === 'stale' ||
  (catalog.value?.state === 'not_ready' && Boolean(catalog.value.programs.length)))
// Moves with every reload, once a minute: time left never needs its own clock.
const now = ref(Date.now())
const read = (program: Program) => ({ program, category: categoryOf(program), timing: timingOf(program, now.value) })
const groups = computed(() => {
  const current = catalog.value
  if (!current || !hasList.value) return []
  const approved = {
    title: isWebDealer.value
      ? (current.state === 'current' ? 'Chương trình từ Web Dealer' : 'Web Dealer · lần đồng bộ gần nhất')
      : (current.state === 'stale' ? 'Đã duyệt · lần đồng bộ gần nhất' : 'Đã duyệt và đang áp dụng'),
    pending: false,
    items: current.programs.map(read),
  }
  if (!canReview.value) return [approved]
  return [{ title: 'Chờ duyệt', pending: true, items: (current.pending_programs ?? []).map(read) }, approved]
})
const pendingCount = computed(() => groups.value.find(group => group.pending)?.items.length ?? 0)
const approvedItems = computed(() => groups.value.find(group => !group.pending)?.items ?? [])
const scopes = computed<StatusTile<Scope>[]>(() => [
  { value: 'all', label: 'Tất cả chương trình', icon: 'mdi-ticket-percent-outline', count: approvedItems.value.length + pendingCount.value },
  ...(canReview.value ? [{ value: 'pending', label: 'Chờ duyệt đại lý', icon: 'mdi-check-decagram-outline', tone: 'warning', count: pendingCount.value } as const] : []),
  { value: 'running', label: 'Đang hiệu lực', icon: 'mdi-lightning-bolt-outline', tone: 'success', count: approvedItems.value.filter(item => item.timing.phase === 'running').length },
  { value: 'upcoming', label: 'Sắp áp dụng', icon: 'mdi-calendar-clock-outline', tone: 'info', count: approvedItems.value.filter(item => item.timing.phase === 'upcoming').length },
])
const shownGroups = computed(() => {
  if (scope.value === 'all') return groups.value
  if (scope.value === 'pending') return groups.value.filter(group => group.pending)
  return groups.value.filter(group => !group.pending)
    .map(group => ({ ...group, items: group.items.filter(item => item.timing.phase === scope.value) }))
})
const shownItems = computed(() => shownGroups.value.flatMap(group => group.items.map(item => ({ ...item, pending: group.pending }))))
const ruleCount = computed(() => shownItems.value.reduce((sum, item) => sum + (item.program.conditions?.length ?? 0), 0))

/** Two programs of the Web Dealer may carry one code; each has its own record there. */
const keyOf = (program: Program) => isWebDealer.value && program.source_id || program.program_code
// Kept by key, so a refresh or an approval does not lose the place.
const chosenKey = ref('')
const kept = computed(() => shownItems.value.find(item => keyOf(item.program) === chosenKey.value))
const chosen = computed(() => kept.value ?? shownItems.value[0])
const board = ref<HTMLElement | null>(null)
const boardWidth = useElementWidth(board)
/** Too narrow for two panes: the list alone, and a program opens over it. */
const narrow = computed(() => boardWidth.value > 0 && boardWidth.value < 820)
const detailOpen = ref(false)
// Another program never takes the place of the one being read over the list.
watch(kept, item => { if (!item) detailOpen.value = false })
const detail = computed(() => chosen.value && {
  ...chosen.value,
  webDealer: isWebDealer.value,
  products: catalog.value?.products,
  productView: productView.value,
  hideAudience: Boolean(filters.value.customerCode),
  canEdit: canReview.value,
  reviewDisabled: catalog.value?.state !== 'current' || syncing.value || configLoading.value,
  editDisabled: syncing.value || configLoading.value,
})

function choose(key: string) {
  chosenKey.value = key
  detailOpen.value = true
}
/** Up and down walk the tickets; the detail follows. */
function walk(event: KeyboardEvent, step: 1 | -1) {
  const tickets = [...(event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('.promo-ticket')]
  const next = tickets[tickets.indexOf(event.target as HTMLElement) + step]
  if (!next) return
  next.focus()
  if (!narrow.value) next.click()
}

const loading = ref(false)
const syncing = ref(false)
const loadError = ref(false)
const operation = ref<{ message: string; type: 'success' | 'error' } | null>(null)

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
const focusedProgramCode = ref<string>()
const visibleDrafts = computed(() => reviewProgram.value
  ? drafts.value.filter(draft => draft.programCode === reviewProgram.value?.program_code)
  : drafts.value)

let listRequest: AbortController | undefined
let listPolling: number | undefined
let disposed = false

const endpoint = () => `/tenants/${props.tenantId}/crm/promotions`
const sourceParams = () => isWebDealer.value ? { source: 'web_dealer' } : {}

watch(selectedSource, () => {
  catalog.value = null
  operation.value = null
  scope.value = 'all'
  void loadCatalog()
})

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
  if (!listRequest && !syncing.value && !saving.value && document.visibilityState === 'visible') void loadCatalog(true)
}

async function loadCatalog(background = false) {
  if (disposed) return
  listRequest?.abort()
  const request = new AbortController()
  listRequest = request
  const silent = background && Boolean(catalog.value)
  loading.value = !silent
  if (!silent) loadError.value = false
  try {
    const { data } = await api.get<Catalog>(endpoint(), {
      params: {
        search: filters.value.search || undefined,
        customer_code: filters.value.customerCode || undefined,
        ...sourceParams(),
      },
      signal: request.signal,
    })
    if (!request.signal.aborted) {
      now.value = Date.now()
      catalog.value = data
      loadError.value = false
    }
  } catch {
    if (!request.signal.aborted && !silent) loadError.value = true
  } finally {
    if (listRequest === request) {
      listRequest = undefined
      loading.value = false
    }
  }
}

const applyFilters = useAfterTyping([search, customerCode], () => {
  const next = { search: search.value?.trim() || '', customerCode: customerCode.value?.trim() || '' }
  if (next.search === filters.value.search && next.customerCode === filters.value.customerCode) return
  filters.value = next
  void loadCatalog()
})

function clearFilters() {
  search.value = ''
  customerCode.value = null
  applyFilters()
}

async function syncNow() {
  if (syncing.value) return
  syncing.value = true
  operation.value = null
  try {
    const { data } = isWebDealer.value
      ? await api.post<{ program_count: number }>(`${endpoint()}/sync`, undefined, { params: sourceParams() })
      : await api.post<{ program_count: number }>(`${endpoint()}/sync`)
    operation.value = { type: 'success', message: `Đã đồng bộ ${formatNumber(data.program_count)} chương trình.` }
  } catch (error) {
    const code = isAxiosError(error) ? error.response?.data?.error : undefined
    let message = 'Đồng bộ khuyến mãi chưa thành công.'
    if (code === 'running') message = 'Đang có lần đồng bộ chạy. Vui lòng thử lại sau.'
    if (code === 'source_not_ready') message = 'Web Dealer chưa có cấu trúc dữ liệu khuyến mãi sẵn sàng để đồng bộ.'
    operation.value = { type: 'error', message }
  } finally {
    await loadCatalog()
    syncing.value = false
  }
}

async function openConfig(program?: Program, focusCode?: string) {
  if (configLoading.value) return
  reviewProgram.value = program
  focusedProgramCode.value = focusCode
  configOpen.value = true
  configLoaded.value = false
  configError.value = ''
  configConflict.value = false
  configLoading.value = true
  try {
    const { data } = isWebDealer.value
      ? await api.get<Config>(`${endpoint()}/config`, { params: sourceParams() })
      : await api.get<Config>(`${endpoint()}/config`)
    configured.value = data.configured
    scheduleEnabled.value = savedScheduleEnabled.value = data.job?.is_active ?? false
    approvalRevision.value = data.approval_revision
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

function reloadAfterConflict() {
  configOpen.value = false
  void loadCatalog()
}

async function saveConfig() {
  if (saving.value || !configLoaded.value || (isWebDealer.value && scheduleEnabled.value === savedScheduleEnabled.value)) return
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
    const payload = {
      approvals,
      ...(!reviewProgram.value && scheduleEnabled.value !== savedScheduleEnabled.value
        ? { schedule_enabled: scheduleEnabled.value }
        : {}),
      ...(approvalRevision.value === undefined ? {} : { approval_revision: approvalRevision.value }),
    }
    if (isWebDealer.value) await api.put(`${endpoint()}/config`, payload, { params: sourceParams() })
    else await api.put(`${endpoint()}/config`, payload)
    configOpen.value = false
    detailOpen.value = false // Its message shows above the list.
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
/* Clip, not hidden: hidden makes a scroll box and nothing inside could stick. */
.promos { container: promos / inline-size; overflow: clip; }
.busy { position: absolute; inset: 0 0 auto; z-index: 3; }
.head { display: flex; align-items: center; flex-wrap: wrap; gap: 10px 16px; padding: 14px 20px; border-bottom: 1px solid var(--cqa-line); }
.source { display: flex; align-items: center; flex: 1 1 300px; flex-wrap: wrap; gap: 3px 10px; font-size: .8125rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.synced { flex-basis: 100%; }
.actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-inline-start: auto; }
.actions .v-btn { letter-spacing: normal; }
.actions .v-btn--variant-outlined { border-color: rgba(var(--v-theme-on-surface), .16); }
.notices { display: grid; gap: 8px; }
.notices:not(:empty) { padding: 12px 20px; border-bottom: 1px solid var(--cqa-line); }

.filters { flex-wrap: wrap; border-bottom: 1px solid var(--cqa-line); padding-bottom: 14px; }
.filters > .by-name { flex: 2 1 260px; }
.filters > .by-dealer { flex: 1 1 190px; min-width: 0; }

/* Two panes that scroll on their own, never taller than the window: a long
   program or a long list no longer pushes everything else down. */
.board { display: grid; grid-template-columns: 372px minmax(0, 1fr); grid-template-rows: minmax(0, 1fr); min-height: 460px; max-height: clamp(460px, calc(100dvh - 88px), 860px); }
.board > * { min-width: 0; min-height: 0; }
.list {
  --promo-pane: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 3.5%, rgb(var(--v-theme-surface)));
  overflow-y: auto; padding: 0 16px 16px; border-inline-end: 1px solid var(--cqa-line); background: var(--promo-pane); scrollbar-gutter: stable;
}
.list h3 { position: sticky; top: 0; z-index: 2; margin: 0 -4px; padding: 14px 4px 8px; background: var(--promo-pane); font-size: .8125rem; font-weight: 650; color: var(--cqa-muted); }
.list h3 span { margin-inline-start: 4px; padding: 1px 7px; border-radius: 10px; background: rgba(var(--v-theme-on-surface), .07); font-size: .75rem; font-variant-numeric: tabular-nums; }
.list section:first-child:not(:has(h3)) { padding-top: 14px; }
.list ul { display: grid; gap: 10px; margin: 0; padding: 0; list-style: none; }
.list li { animation: ticket-in .38s cubic-bezier(.2, .8, .2, 1) backwards; animation-delay: calc(var(--index) * 28ms); }
@keyframes ticket-in { from { opacity: 0; transform: translateX(-10px); } }
.none { margin: 0; padding: 4px 0 8px; font-size: .8125rem; color: var(--cqa-muted); }
.pane { overflow-y: auto; }
.board > .cqa-empty { grid-column: 1 / -1; justify-content: center; }
.detail-enter-active { transition: opacity .22s ease, transform .3s cubic-bezier(.2, .8, .2, 1); }
.detail-leave-active { transition: opacity .1s ease; }
.detail-enter-from { opacity: 0; transform: translateX(16px); }
.detail-leave-to { opacity: 0; }

.note { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 2px 20px; padding: 10px 20px; border-top: 1px solid var(--cqa-line); font-size: .8125rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }

/* One pane: the list takes the page and its natural height. */
.board.is-narrow { display: block; min-height: 0; max-height: none; }
.is-narrow .list { overflow: visible; border: 0; }
.is-narrow .list ul { grid-template-columns: repeat(auto-fill, minmax(min(100%, 300px), 1fr)); }
.is-narrow .list h3 { position: static; }
.sheet { overflow-y: auto; }
.sheet-bar { position: sticky; top: 0; z-index: 3; display: flex; align-items: center; justify-content: space-between; padding: 8px 8px 8px 16px; border-bottom: 1px solid var(--cqa-line); background: rgb(var(--v-theme-surface)); font-size: .875rem; font-weight: 650; }

.is-focused { border-color: rgb(var(--v-theme-primary)) !important; }

@container promos (max-width: 600px) {
  .head, .notices:not(:empty) { padding-inline: 14px; }
  .actions { width: 100%; }
  .actions .v-btn { flex: 1 1 auto; }
  .actions .v-btn--icon { flex: none; }
  .note { padding: 10px 14px; }
}
@media (prefers-reduced-motion: reduce) {
  .list li { animation: none; }
  .detail-enter-active, .detail-leave-active { transition: none; }
}
</style>
