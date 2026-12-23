<template>
  <v-card class="cqa-floating orders" tag="section" :aria-label="$t('crm_order_tracking')">
    <v-progress-linear v-if="loading" indeterminate color="primary" height="2" class="busy" />

    <StatusTiles v-model="filter" :items="tiles" :label="$t('crm_order_tracking_customer_status')" testid="order-status" />

    <form class="cqa-tools" role="search" data-guide="crm-orders" @submit.prevent="searchOrders">
      <v-text-field v-model="query" :placeholder="$t('crm_order_tracking_search')" :aria-label="$t('crm_order_tracking_search')"
        prepend-inner-icon="mdi-magnify" maxlength="120" density="compact" single-line hide-details clearable />
      <v-btn variant="outlined" class="cqa-tool-icon text-none" prepend-icon="mdi-refresh" @click="loadOrders()">
        {{ $t('crm_order_tracking_refresh') }}
      </v-btn>
    </form>

    <div v-if="listError" class="cqa-empty" role="alert">
      <v-icon size="34" color="error" aria-hidden="true">mdi-cloud-alert-outline</v-icon>
      <span>{{ $t('crm_order_tracking_list_error') }}</span>
      <v-btn size="small" variant="tonal" class="text-none" @click="loadOrders()">{{ $t('crm_order_tracking_retry') }}</v-btn>
    </div>
    <template v-else-if="orders.length">
      <div class="row captions" aria-hidden="true">
        <span>{{ $t('crm_order_tracking_customer') }}</span>
        <span>{{ $t('crm_order_tracking_order') }}</span>
        <span>{{ $t('crm_order_tracking_erp_status') }}</span>
        <span class="money">{{ $t('crm_order_tracking_total') }}</span>
        <span>{{ $t('crm_order_tracking_customer_status') }}</span>
      </div>
      <ul class="rows" :class="{ 'is-stale': loading }" :aria-busy="loading">
        <li v-for="(order, index) in orders" :key="order.id" class="order" :class="{ 'is-open': openId === order.id }" :style="{ '--index': index }">
          <button type="button" class="row" :aria-expanded="openId === order.id" @click="toggleOrder(order.id)">
            <span class="who">
              <IdentityAvatar customer :name="order.customer_name || order.customer_code" size="40" />
              <span class="lines">
                <strong>{{ order.customer_name || order.customer_code }}</strong>
                <span v-if="order.customer_name || order.group_name" class="small">
                  {{ [order.customer_name && order.customer_code, order.group_name].filter(Boolean).join(' · ') }}
                </span>
              </span>
            </span>
            <span class="lines code">
              <strong>{{ order.order_code }}</strong>
              <span class="small">{{ formatDate(order.order_date) }}</span>
            </span>
            <OrderProgress class="progress" :status="latest(order).status" :label="latest(order).status_name" />
            <span class="money">{{ latest(order).total === undefined ? '—' : moneyFormatter.format(latest(order).total!) }}</span>
            <span class="states">
              <span class="cqa-pill" :class="order.confirmation ? 'is-success' : 'is-warning'">
                <v-icon size="14" aria-hidden="true">{{ order.confirmation ? 'mdi-check' : 'mdi-clock-outline' }}</v-icon>
                {{ $t(order.confirmation ? 'crm_order_tracking_confirmed' : 'crm_order_tracking_pending') }}
              </span>
              <span v-if="order.debt_hold" class="cqa-pill is-error">{{ $t('crm_order_tracking_debt_hold') }}</span>
            </span>
            <v-icon size="20" class="chevron" aria-hidden="true">mdi-chevron-down</v-icon>
          </button>

          <Transition name="unfold">
            <div v-if="openId === order.id" class="unfold">
              <div class="fold"><div class="detail">
                <section class="cqa-panel products">
                  <header>
                    <h3>{{ $t('crm_order_tracking_live') }}</h3>
                    <v-btn variant="text" size="small" class="text-none" :loading="detailLoading" @click="loadDetail(order.id)">
                      {{ $t(detailError ? 'crm_order_tracking_retry' : 'crm_order_tracking_refresh') }}
                    </v-btn>
                  </header>
                  <v-skeleton-loader v-if="detailLoading" type="list-item-two-line@3" role="status" :aria-label="$t('crm_order_tracking_loading')" />
                  <v-alert v-else-if="detailError" type="error" variant="tonal" density="compact" class="ma-4">
                    {{ $t('crm_order_tracking_detail_error') }}
                  </v-alert>
                  <template v-else-if="detail">
                    <v-table v-if="detail.lines?.length" density="compact" :aria-label="$t('crm_order_tracking_live')">
                      <thead>
                        <tr>
                          <th scope="col">{{ $t('crm_order_tracking_product') }}</th>
                          <th scope="col" class="text-end">{{ $t('crm_order_tracking_quantity') }}</th>
                          <th scope="col" class="text-end">{{ $t('crm_order_tracking_unit_price') }}</th>
                          <th scope="col" class="text-end">{{ $t('crm_order_tracking_line_total') }}</th>
                        </tr>
                      </thead>
                      <tbody>
                        <tr v-for="(line, lineIndex) in detail.lines" :key="lineIndex">
                          <td>
                            <div class="product">
                              {{ line.name || line.sku }}
                              <span v-if="line.name && line.sku" class="small">{{ line.sku }}</span>
                            </div>
                          </td>
                          <td class="text-end text-no-wrap">{{ quantityFormatter.format(line.quantity) }} {{ line.unit }}</td>
                          <td class="text-end text-no-wrap">{{ moneyFormatter.format(line.unit_price) }}</td>
                          <td class="text-end text-no-wrap">{{ moneyFormatter.format(line.total) }}</td>
                        </tr>
                      </tbody>
                    </v-table>
                    <p v-else class="none">{{ $t('crm_order_tracking_no_lines') }}</p>
                    <p v-if="detail.note" class="note">
                      <v-icon size="16" aria-hidden="true">mdi-note-text-outline</v-icon>
                      <span>{{ $t('crm_order_tracking_note') }} {{ detail.note }}</span>
                    </p>
                    <p class="cqa-panel-foot sum">
                      <span>{{ $t('crm_order_tracking_total') }}</span><strong>{{ moneyFormatter.format(detail.total) }}</strong>
                    </p>
                  </template>
                </section>

                <ol class="journey" :aria-label="$t('crm_order_tracking_journey')">
                  <li v-if="order.delivered_at" class="is-past">
                    <span class="dot" aria-hidden="true"><v-icon size="14">mdi-send-outline</v-icon></span>
                    <strong>{{ $t('crm_order_tracking_sent') }}</strong>
                    <span class="small">{{ formatTimestamp(order.delivered_at) }}</span>
                  </li>
                  <li v-if="order.confirmation" class="is-past">
                    <span class="dot" aria-hidden="true"><v-icon size="14">mdi-check</v-icon></span>
                    <strong>{{ $t('crm_order_tracking_confirmed') }}</strong>
                    <span class="small">{{ formatTimestamp(order.confirmation.confirmed_at) }}</span>
                    <div class="said">
                      <IdentityAvatar customer :name="order.confirmation.sender_name" size="32" />
                      <div class="bubble">
                        <span class="small">{{ order.confirmation.sender_name || order.confirmation.sender_id }}</span>
                        <blockquote v-if="order.confirmation.text">{{ order.confirmation.text }}</blockquote>
                      </div>
                    </div>
                    <p v-if="order.confirmation.message_id" class="small id">
                      {{ $t('crm_order_tracking_message_id') }} {{ order.confirmation.message_id }}
                    </p>
                    <p v-if="order.confirmation.quote_message_id" class="small id">
                      {{ $t('crm_order_tracking_quote_id') }} {{ order.confirmation.quote_message_id }}
                    </p>
                    <v-btn v-if="order.confirmation.has_evidence && !evidenceUrl" class="mt-2 text-none" size="small" variant="tonal"
                      prepend-icon="mdi-image-outline" :loading="evidenceLoading" @click="loadEvidence(order.id)">
                      {{ $t('crm_order_tracking_evidence_show') }}
                    </v-btn>
                    <div v-if="order.confirmation.message_id && !order.confirmation.has_evidence" class="mt-2">
                      <p class="small">{{ $t('crm_order_tracking_evidence_missing') }}</p>
                      <div v-if="canAttachEvidence" class="mt-2">
                        <v-file-input :label="$t('crm_order_tracking_evidence_select')" accept="image/png,image/jpeg"
                          :hint="$t('crm_order_tracking_evidence_file_hint')" :disabled="evidenceUploading" density="compact" persistent-hint
                          @update:model-value="selectEvidence" />
                        <v-btn class="mt-2 text-none" size="small" variant="tonal" prepend-icon="mdi-upload" :loading="evidenceUploading"
                          :disabled="!evidenceFile" @click="attachEvidence(order)">
                          {{ $t('crm_order_tracking_evidence_attach') }}
                        </v-btn>
                      </div>
                    </div>
                    <p v-if="evidenceUploadError" class="text-error mt-2" role="alert">{{ $t(evidenceUploadError) }}</p>
                    <p v-if="evidenceError" class="text-error mt-2" role="alert">{{ $t('crm_order_tracking_evidence_error') }}</p>
                    <figure v-if="evidenceUrl">
                      <img :src="evidenceUrl" :alt="$t('crm_order_tracking_evidence_alt')" />
                      <v-btn :href="evidenceUrl" :download="`zalo-${order.order_code}.${evidenceExtension}`" size="small" variant="text"
                        class="text-none" prepend-icon="mdi-download">
                        {{ $t('crm_order_tracking_evidence_download') }}
                      </v-btn>
                    </figure>
                  </li>
                  <li v-else>
                    <span class="dot" aria-hidden="true"><v-icon size="14">mdi-clock-outline</v-icon></span>
                    <strong>{{ $t('crm_order_tracking_pending') }}</strong>
                  </li>
                </ol>
              </div></div>
            </div>
          </Transition>
        </li>
      </ul>

      <footer class="cqa-foot">
        <span role="status">{{ $t('crm_order_tracking_range', range) }}</span>
        <v-pagination v-if="pageCount > 1" :model-value="page" :length="pageCount" :total-visible="5" density="compact" size="small"
          active-color="primary" @update:model-value="loadOrders" />
      </footer>
    </template>
    <v-skeleton-loader v-else-if="loading" type="list-item-avatar-two-line@6" role="status" :aria-label="$t('crm_order_tracking_loading')" />
    <div v-else class="cqa-empty" role="status">
      <v-icon size="34" aria-hidden="true">mdi-package-variant</v-icon>
      <span>{{ $t('crm_order_tracking_empty') }}</span>
      <v-btn v-if="appliedQuery || filter !== 'all'" size="small" variant="tonal" class="text-none" @click="clearFilters">
        {{ $t('crm_cloudify_clear_filters') }}
      </v-btn>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAfterTyping } from '../composables/useAfterTyping'
import { useTenantEventRefresh } from '../composables/useTenantEvents'
import IdentityAvatar from './channels/IdentityAvatar.vue'
import OrderProgress from './crm/OrderProgress.vue'
import StatusTiles, { type StatusTile } from './StatusTiles.vue'

interface Confirmation {
  sender_id: string
  sender_name?: string
  text: string
  message_id: string
  quote_message_id?: string
  confirmed_at: string
  has_evidence: boolean
}

interface TrackedOrder {
  id: string
  order_code: string
  customer_code: string
  customer_name: string
  group_name: string
  order_date: string
  delivered_at?: string
  /** TRANG_THAI code. */
  status?: string
  status_name: string
  total?: number
  confirmation?: Confirmation
  debt_hold?: boolean
}

interface LiveOrder {
  status?: string
  status_name: string
  total: number
  note: string
  lines: { sku: string; name: string; unit: string; quantity: number; unit_price: number; total: number }[]
}

type Confirmed = 'all' | 'pending' | 'confirmed'
interface OrderPage {
  data: TrackedOrder[]
  total: number
  page: number
  page_size: number
  refresh_debt?: boolean
  /** What each choice of confirmation holds for the same search. */
  counts?: Record<Confirmed, number>
}

const props = defineProps<{ tenantId: string; canAttachEvidence?: boolean }>()
const { locale, t } = useI18n()
const path = computed(() => `/tenants/${encodeURIComponent(props.tenantId)}/crm/order-tracking`)
const query = ref<string | null>('')
const appliedQuery = ref('')
const filter = ref<Confirmed>('all')
const counts = ref<OrderPage['counts']>()
const tiles = computed<StatusTile<Confirmed>[]>(() => [
  { value: 'all', label: t('crm_order_tracking_all'), icon: 'mdi-package-variant-closed', count: counts.value?.all },
  { value: 'pending', label: t('crm_order_tracking_pending'), icon: 'mdi-message-text-clock-outline', tone: 'warning', count: counts.value?.pending },
  { value: 'confirmed', label: t('crm_order_tracking_confirmed'), icon: 'mdi-check-decagram-outline', tone: 'success', count: counts.value?.confirmed },
])
const page = ref(1)
const pageSize = ref(20)
const total = ref(0)
const pageCount = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))
const range = computed(() => ({
  from: (page.value - 1) * pageSize.value + 1, to: Math.min(page.value * pageSize.value, total.value), total: quantityFormatter.value.format(total.value),
}))
const orders = ref<TrackedOrder[]>([])
const loading = ref(false)
const listError = ref(false)
const refreshDebt = ref(false)
const openId = ref<string>()
const detail = ref<LiveOrder>()
const detailLoading = ref(false)
const detailError = ref(false)
const evidenceUrl = ref('')
const evidenceExtension = ref('')
const evidenceLoading = ref(false)
const evidenceError = ref(false)
const evidenceFile = ref<File>()
const evidenceUploading = ref(false)
const evidenceUploadError = ref('')

/** The live details win over the snapshot in the list while they are open. */
const latest = (order: TrackedOrder): Pick<TrackedOrder, 'status' | 'status_name' | 'total'> => openId.value === order.id && detail.value ? detail.value : order

let listRequest: AbortController | undefined
let detailRequest: AbortController | undefined
let evidenceRequest: AbortController | undefined
let uploadRequest: AbortController | undefined
let debtRefreshTimer: number | undefined

const moneyFormatter = computed(() => new Intl.NumberFormat(locale.value, { style: 'currency', currency: 'VND' }))
const quantityFormatter = computed(() => new Intl.NumberFormat(locale.value))
const dateFormatter = computed(() => new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh' }))
const dateTimeFormatter = computed(() => new Intl.DateTimeFormat(locale.value, {
  dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh',
}))

function formatDate(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : dateFormatter.value.format(date)
}

function formatTimestamp(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : dateTimeFormatter.value.format(date)
}

function clearOpenOrder() {
  detailRequest?.abort()
  evidenceRequest?.abort()
  uploadRequest?.abort()
  if (evidenceUrl.value) URL.revokeObjectURL(evidenceUrl.value)
  openId.value = undefined
  detail.value = undefined
  detailLoading.value = false
  detailError.value = false
  evidenceUrl.value = ''
  evidenceExtension.value = ''
  evidenceLoading.value = false
  evidenceError.value = false
  evidenceFile.value = undefined
  evidenceUploading.value = false
  evidenceUploadError.value = ''
}

const searchOrders = useAfterTyping([query], () => {
  const next = query.value?.trim() ?? ''
  if (next === appliedQuery.value) return
  appliedQuery.value = next
  void loadOrders(1)
})
watch(filter, () => void loadOrders(1))
function clearFilters() {
  query.value = ''
  // The filter reloads on its own when it changes; one of the two is enough.
  if (filter.value === 'all') return searchOrders()
  appliedQuery.value = ''
  filter.value = 'all'
}

async function loadOrders(requestedPage = page.value, background = false) {
  listRequest?.abort()
  const foreground = !background || loading.value || listError.value
  if (foreground) {
    clearOpenOrder()
    page.value = requestedPage
    loading.value = true
    listError.value = false
  }
  const request = new AbortController()
  listRequest = request
  try {
    const { data } = await api.get<OrderPage>(path.value, {
      params: { q: appliedQuery.value, confirmation: filter.value, page: requestedPage },
      signal: request.signal,
    })
    if (request.signal.aborted) return
    refreshDebt.value = data.refresh_debt === true
    const nextOrders = data.data ?? []
    if (refreshDebt.value) {
      const held = new Set(orders.value.filter(order => order.debt_hold).map(order => order.id))
      for (const order of nextOrders) {
        if (order.debt_hold === undefined && held.has(order.id)) order.debt_hold = true
      }
    }
    if (openId.value) {
      const previous = orders.value.find(order => order.id === openId.value)
      const next = nextOrders.find(order => order.id === openId.value)
      if (!next) clearOpenOrder()
      else if (detail.value && next.status_name !== previous?.status_name) {
        detail.value.status = next.status
        detail.value.status_name = next.status_name
      }
    }
    orders.value = nextOrders
    page.value = data.page
    pageSize.value = data.page_size
    total.value = data.total
    counts.value = data.counts
    if (page.value > pageCount.value) await loadOrders(pageCount.value)
  } catch {
    if (!request.signal.aborted && foreground) listError.value = true
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

function toggleOrder(id: string) {
  const opening = openId.value !== id
  clearOpenOrder()
  if (!opening) return
  openId.value = id
  void loadDetail(id)
}

async function loadDetail(id: string) {
  detailRequest?.abort()
  const request = new AbortController()
  detailRequest = request
  detailLoading.value = true
  detailError.value = false
  try {
    const { data } = await api.get<{ data: LiveOrder }>(`${path.value}/${encodeURIComponent(id)}`, { signal: request.signal })
    if (!request.signal.aborted) detail.value = data.data
  } catch {
    if (!request.signal.aborted) detailError.value = true
  } finally {
    if (!request.signal.aborted) detailLoading.value = false
  }
}

async function loadEvidence(id: string) {
  evidenceRequest?.abort()
  const request = new AbortController()
  evidenceRequest = request
  evidenceLoading.value = true
  evidenceError.value = false
  try {
    const { data } = await api.get<Blob>(`${path.value}/${encodeURIComponent(id)}/evidence`, {
      responseType: 'blob', signal: request.signal,
    })
    if (request.signal.aborted) return
    if (!['image/png', 'image/jpeg'].includes(data.type)) throw new Error('Invalid evidence image type')
    evidenceExtension.value = data.type === 'image/png' ? 'png' : 'jpg'
    evidenceUrl.value = URL.createObjectURL(data)
  } catch {
    if (!request.signal.aborted) evidenceError.value = true
  } finally {
    if (!request.signal.aborted) evidenceLoading.value = false
  }
}

function selectEvidence(selection: File | File[] | null) {
  const file = Array.isArray(selection) ? selection[0] : selection
  evidenceFile.value = undefined
  evidenceUploadError.value = ''
  if (!file) return
  if (file.size === 0 || file.size > 5 * 1024 * 1024 || (file.type && !['image/png', 'image/jpeg'].includes(file.type))) {
    evidenceUploadError.value = 'crm_order_tracking_evidence_file_invalid'
    return
  }
  evidenceFile.value = file
}

async function attachEvidence(order: TrackedOrder) {
  const file = evidenceFile.value
  if (!props.canAttachEvidence || !file || evidenceUploading.value) return
  const request = new AbortController()
  uploadRequest = request
  evidenceUploading.value = true
  evidenceUploadError.value = ''
  const form = new FormData()
  form.append('image', file)
  try {
    await api.post(`${path.value}/${encodeURIComponent(order.id)}/evidence`, form, {
      headers: { 'Content-Type': 'multipart/form-data' }, signal: request.signal,
    })
    if (request.signal.aborted) return
    const confirmation = orders.value.find(item => item.id === order.id)?.confirmation
    if (confirmation) confirmation.has_evidence = true
    evidenceFile.value = undefined
    await loadEvidence(order.id)
  } catch (error) {
    if (request.signal.aborted) return
    if (isAxiosError(error) && error.response?.status === 409) {
      evidenceUploadError.value = 'crm_order_tracking_evidence_exists'
      await loadOrders(page.value, true)
    } else {
      evidenceUploadError.value = 'crm_order_tracking_evidence_upload_error'
    }
  } finally {
    if (!request.signal.aborted) evidenceUploading.value = false
  }
}

onMounted(() => {
  void loadOrders(1)
  // Receivables can change independently of the Cloudify order events.
  debtRefreshTimer = window.setInterval(() => {
    if (refreshDebt.value && !document.hidden && !loading.value) void loadOrders(page.value, true)
  }, 60_000)
})
useTenantEventRefresh(() => props.tenantId, 'cloudify_orders_updated', () => loadOrders(page.value, true))

onBeforeUnmount(() => {
  window.clearInterval(debtRefreshTimer)
  listRequest?.abort()
  clearOpenOrder()
})
</script>

<style scoped>
/* Clip, not hidden: hidden makes a scroll box, and the pager could not stick to the window. */
.orders { container: orders / inline-size; overflow: clip; }
.busy { position: absolute; inset: 0 0 auto; z-index: 3; }
.cqa-tools { border-bottom: 1px solid var(--cqa-line); padding-bottom: 14px; }
.small { display: block; font-size: .75rem; font-weight: 400; line-height: 1.45; color: var(--cqa-muted); overflow-wrap: anywhere; }

.rows { margin: 0; padding: 0; list-style: none; transition: opacity .2s ease; }
.rows.is-stale { opacity: .55; }
.row {
  display: grid; grid-template-columns: minmax(0, 2.1fr) minmax(0, .9fr) minmax(0, 1.15fr) minmax(0, 1fr) minmax(0, 1.35fr) 20px; align-items: center; gap: 16px;
  width: 100%; padding: 12px 20px; border: 0; background: none; color: inherit; font: inherit; font-size: .875rem; line-height: 1.4; text-align: start;
}
.captions { padding-block: 9px; border-bottom: 1px solid var(--cqa-line); background: var(--cqa-tint); font-size: .75rem; font-weight: 600; color: var(--cqa-muted); }
button.row { cursor: pointer; transition: background-color .18s ease; }
button.row:hover { background: var(--cqa-tint); }
button.row:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.order { position: relative; animation: order-in .3s cubic-bezier(.2, .8, .2, 1) backwards; animation-delay: calc(var(--index) * 16ms); }
@keyframes order-in { from { opacity: 0; transform: translateY(8px); } }
.order + .order { border-top: 1px solid var(--cqa-line); }
/* The open order: a line down its side keeps the row and its details one thing. */
.order::before { content: ''; position: absolute; inset-block: 0; left: 0; width: 3px; background: rgb(var(--v-theme-primary)); transform: scaleY(0); transition: transform .3s cubic-bezier(.2, .8, .2, 1); }
.order.is-open::before { transform: none; }
.who { display: flex; align-items: center; gap: 12px; min-width: 0; }
.lines { min-width: 0; }
.lines strong { display: block; font-weight: 600; overflow-wrap: anywhere; }
.code strong, .money { font-variant-numeric: tabular-nums; }
.money { font-weight: 600; text-align: end; }
.captions .money { font-weight: inherit; }
.states { display: flex; flex-wrap: wrap; gap: 5px; min-width: 0; }
.chevron { color: var(--cqa-muted); transition: transform .3s cubic-bezier(.2, .8, .2, 1); }
.is-open .chevron { transform: rotate(180deg); }

/* The row grows from nothing, so what is below slides instead of jumping. */
.unfold { display: grid; grid-template-rows: 1fr; }
.fold { min-width: 0; min-height: 0; overflow: hidden; }
.detail { display: grid; grid-template-columns: minmax(0, 1.7fr) minmax(0, 1fr); align-items: start; gap: 24px; padding: 4px 20px 20px; }
.unfold-enter-active, .unfold-leave-active { transition: grid-template-rows .32s cubic-bezier(.2, .8, .2, 1), opacity .2s ease; }
.unfold-enter-from, .unfold-leave-to { grid-template-rows: 0fr; opacity: 0; }
.products header { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 44px; padding: 4px 6px 4px 16px; }
h3 { margin: 0; font-size: .875rem; font-weight: 650; }
.product { padding-block: 7px; line-height: 1.4; }
.none, .note { margin: 0; padding: 12px 16px; font-size: .8125rem; color: var(--cqa-muted); }
.note { display: flex; gap: 8px; border-top: 1px solid var(--cqa-line); white-space: pre-wrap; overflow-wrap: anywhere; }
.note .v-icon { flex: none; margin-top: 1px; }
.sum { justify-content: flex-end; margin: 0; padding-inline: 16px; font-size: .8125rem; font-variant-numeric: tabular-nums; }
.sum strong { font-size: 1rem; }

.journey { margin: 0; padding: 4px 0 0; list-style: none; font-size: .875rem; }
.journey > li { position: relative; padding: 0 0 18px 40px; }
.journey > li:last-child { padding-bottom: 0; }
.journey strong { display: block; font-weight: 600; line-height: 26px; }
.journey p { margin: 0; }
.dot { position: absolute; top: 0; left: 0; display: grid; place-items: center; width: 26px; height: 26px; border-radius: 50%; background: rgba(var(--v-theme-warning), .16); color: color-mix(in srgb, rgb(var(--v-theme-warning)) 62%, rgb(var(--v-theme-on-surface))); }
.is-past > .dot { background: rgba(var(--v-theme-success), .16); color: color-mix(in srgb, rgb(var(--v-theme-success)) 62%, rgb(var(--v-theme-on-surface))); }
.journey > li:not(:last-child)::before { content: ''; position: absolute; top: 30px; bottom: 4px; left: 12px; width: 2px; border-radius: 1px; background: var(--cqa-line); }
.said { display: flex; align-items: flex-end; gap: 8px; margin: 8px 0; }
.bubble { min-width: 0; padding: 8px 12px 9px; border-radius: 14px 14px 14px 4px; background: var(--cqa-tint); border: 1px solid var(--cqa-line); }
blockquote { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.45; }
figure { margin: 10px 0 0; }
figure img { display: block; max-width: 100%; height: auto; border: 1px solid var(--cqa-line); border-radius: 12px; }

@container orders (max-width: 900px) {
  .captions { display: none; }
  .row { gap: 8px 14px; grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr) auto 20px; grid-template-areas: 'who progress money chevron' 'code states states chevron'; }
  .who { grid-area: who; }
  .code { grid-area: code; display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 8px; padding-inline-start: 52px; }
  .progress { grid-area: progress; }
  .row > .money { grid-area: money; }
  .states { grid-area: states; }
  .chevron { grid-area: chevron; }
  .detail { grid-template-columns: minmax(0, 1fr); }
}
@container orders (max-width: 600px) {
  .row { align-items: start; padding: 14px; grid-template-columns: minmax(0, 1fr) auto 20px; grid-template-areas: 'who who chevron' 'code money money' 'progress states states'; }
  .chevron { justify-self: end; }
  .states { flex-direction: column; align-items: flex-end; max-width: 200px; text-align: end; }
  .detail { padding: 2px 14px 16px; }
}
@media (prefers-reduced-motion: reduce) {
  .order, .order::before, .chevron, .rows, .unfold-enter-active, .unfold-leave-active { animation: none; transition: none; }
}
</style>
