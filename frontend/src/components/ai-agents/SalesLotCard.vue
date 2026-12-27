<template>
  <v-card variant="outlined" class="lot-card" data-testid="sm-lot-card">
    <!-- Header -->
    <div class="lot-head d-flex align-center ga-3">
      <v-avatar size="34" color="primary" variant="tonal" rounded="lg">
        <v-icon size="18" icon="mdi-package-variant-closed-check" />
      </v-avatar>
      <div class="flex-grow-1 min-w-0">
        <div class="title-row">
          <span class="text-subtitle-2 font-weight-bold">{{ $t('sm_lot_title') }}</span>
          <span v-if="check && !loading" class="text-caption text-medium-emphasis text-no-wrap" data-testid="sm-lot-checked-at">
            <v-icon size="12" icon="mdi-clock-outline" /> {{ $t('sm_lot_checked_at', { time: formatTime(check.checked_at) }) }}
          </span>
        </div>
        <div class="text-caption text-medium-emphasis">{{ $t(mode === 'line' ? 'sm_lot_intro_line' : 'sm_lot_intro_sku') }}</div>
      </div>
      <v-btn size="small" variant="tonal" prepend-icon="mdi-refresh" :loading="loading" data-testid="sm-lot-recheck" @click="run(true)">
        {{ $t('sm_lot_recheck') }}
      </v-btn>
    </div>
    <v-progress-linear :active="loading" indeterminate color="primary" height="2" />

    <div class="lot-body">
      <div v-if="!ready" class="empty-state" data-testid="sm-lot-pick-first">
        <v-icon icon="mdi-gesture-tap" size="28" class="mb-1" />
        <div>{{ $t(mode === 'line' ? 'sm_lot_pick_line' : 'sm_lot_pick_sku') }}</div>
      </div>
      <v-alert v-else-if="failed" type="error" variant="tonal" density="compact" data-testid="sm-lot-failed">{{ failed }}</v-alert>
      <template v-else-if="check">
        <!-- Totals -->
        <div v-ascii-reveal class="kpis">
          <div class="kpi kpi--primary" data-ascii="surface">
            <div class="kpi-label">{{ $t('sm_lot_quantity') }}</div>
            <div class="kpi-value tabular" data-ascii-value data-testid="sm-lot-quantity">{{ check.quantity }} <span class="kpi-unit">{{ unit }}</span></div>
            <div class="kpi-sub">{{ mode === 'line' ? $t('sm_lot_skus', { n: lotSkuCount }) : check.name }}</div>
          </div>
          <div class="kpi" data-ascii="surface">
            <div class="kpi-label">{{ $t('sm_lot_usable') }}</div>
            <div class="kpi-value tabular" data-ascii-value data-testid="sm-lot-usable">
              <template v-if="check.stock_known">{{ qty(check.usable) }} <span class="kpi-unit">{{ unit }}</span></template>
              <template v-else>{{ $t('sm_facts_stock_unknown') }}</template>
            </div>
            <div class="kpi-sub">{{ check.default_warehouses ? $t('sm_lot_usable_default') : $t('sm_lot_usable_chosen') }}</div>
          </div>
          <div class="kpi" data-ascii="surface">
            <div class="kpi-label">{{ $t('sm_lot_elsewhere') }}</div>
            <div class="kpi-value tabular" data-ascii-value data-testid="sm-lot-elsewhere">{{ qty(check.elsewhere) }} <span class="kpi-unit">{{ unit }}</span></div>
            <div class="kpi-sub">{{ $t('sm_lot_elsewhere_hint') }}</div>
          </div>
          <div v-if="mode === 'line'" class="kpi" data-ascii="surface">
            <div class="kpi-label">{{ $t('sm_facts_price') }}</div>
            <div class="kpi-value kpi-value--sm tabular" data-ascii-value data-testid="sm-lot-price">{{ priceRange }}</div>
            <div class="kpi-sub">{{ $t('sm_lot_price_hint') }}</div>
          </div>
          <div v-if="mode === 'line'" class="kpi" data-ascii="surface">
            <div class="kpi-label"><v-icon size="12" icon="mdi-eye-off-outline" /> {{ $t('sm_lot_purchase') }}</div>
            <div class="kpi-value kpi-value--sm tabular" data-ascii-value data-testid="sm-lot-purchase">{{ check.purchase_price ? vnd(check.purchase_price) : $t('sm_facts_no_price') }}</div>
            <div class="kpi-sub">{{ check.purchase_sku ? $t('sm_lot_purchase_hint', { sku: check.purchase_sku }) : $t('sm_lot_purchase_none') }}</div>
          </div>
        </div>

        <!-- Issues -->
        <div class="issues">
          <v-alert v-for="i in check.issues" :key="i.code" :type="alertType(i.level)" variant="tonal" density="compact" :data-testid="`sm-lot-issue-${i.code}`">
            {{ i.message }}
          </v-alert>
          <v-alert v-if="!check.issues.length" type="success" variant="tonal" density="compact" data-testid="sm-lot-ok">{{ $t('sm_lot_ok') }}</v-alert>
        </div>

        <!-- Line: colours, as a small catalog -->
        <section v-if="mode === 'line' && check.colors.length" class="lot-section">
          <div class="section-head">
            <v-icon size="18" icon="mdi-palette-outline" class="text-medium-emphasis" />
            <span class="section-title">{{ $t('sm_lot_colors') }}</span>
            <v-chip size="x-small" :color="colors.length ? 'primary' : undefined" variant="tonal" data-testid="sm-lot-colors-state">
              {{ colors.length ? $t('sm_lot_filter_some', { n: colors.length, total: check.colors.length }) : $t('sm_lot_filter_all', { n: check.colors.length }) }}
            </v-chip>
            <v-btn v-if="colors.length" size="x-small" variant="text" color="primary" data-testid="sm-lot-colors-clear" @click="pickColors([])">{{ $t('sm_lot_filter_clear') }}</v-btn>
            <v-spacer />
            <v-text-field
              v-if="check.colors.length > collapsedColors + 2"
              v-model="colorQuery"
              :placeholder="$t('sm_lot_search_color')"
              prepend-inner-icon="mdi-magnify"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              class="search-field"
              data-testid="sm-lot-color-search"
            />
          </div>
          <div ref="swatchBox" class="swatches" data-testid="sm-lot-colors">
            <button
              v-for="o in shownColors"
              :key="o.value"
              type="button"
              class="swatch"
              :class="{ 'swatch--on': colorPicked(o.value) }"
              :aria-pressed="colorPicked(o.value)"
              :title="o.value"
              :data-testid="`sm-lot-color-${o.value}`"
              @click="toggleColor(o.value)"
            >
              <div class="swatch-img">
                <img v-if="o.image && !broken[o.image]" :src="o.image" :alt="o.value" loading="lazy" @error="broken[o.image] = true">
                <v-icon v-else icon="mdi-image-off-outline" size="26" class="text-disabled" />
                <v-icon v-if="colorPicked(o.value)" class="swatch-check" icon="mdi-check-circle" color="primary" size="20" />
              </div>
              <div class="swatch-name">{{ o.value }}</div>
              <div class="swatch-meta tabular">{{ colorMeta(o) }}</div>
            </button>
          </div>
          <div v-if="!colorShown.length" class="text-caption text-medium-emphasis py-2">{{ $t('sm_lot_no_match') }}</div>
          <div v-if="hiddenColors > 0 || showAllColors" class="text-center mt-1">
            <v-btn size="small" variant="text" :append-icon="showAllColors ? 'mdi-chevron-up' : 'mdi-chevron-down'" data-testid="sm-lot-colors-more" @click="showAllColors = !showAllColors">
              {{ showAllColors ? $t('sm_lot_show_less') : $t('sm_lot_show_all_colors', { n: check.colors.length }) }}
            </v-btn>
          </div>
        </section>

        <!-- Line: sizes -->
        <section v-if="mode === 'line' && check.sizes.length" class="lot-section">
          <div class="section-head">
            <v-icon size="18" icon="mdi-ruler" class="text-medium-emphasis" />
            <span class="section-title">{{ $t('sm_lot_sizes') }}</span>
            <v-chip size="x-small" :color="sizes.length ? 'primary' : undefined" variant="tonal">
              {{ sizes.length ? $t('sm_lot_filter_some', { n: sizes.length, total: check.sizes.length }) : $t('sm_lot_filter_all', { n: check.sizes.length }) }}
            </v-chip>
            <v-btn v-if="sizes.length" size="x-small" variant="text" color="primary" @click="pickSizes([])">{{ $t('sm_lot_filter_clear') }}</v-btn>
          </div>
          <v-chip-group :model-value="sizes" multiple column selected-class="size-chip--on" data-testid="sm-lot-sizes" @update:model-value="pickSizes">
            <v-chip v-for="o in check.sizes" :key="o.value" :value="o.value" size="small" variant="outlined" class="size-chip">
              <span class="font-weight-medium">{{ o.value }}</span>
              <span v-if="checkedSizeStockScope !== sizeStockScope" class="size-count">…</span>
              <span v-else class="size-count">{{ o.available == null ? '?' : qty(o.available) }}</span>
            </v-chip>
          </v-chip-group>
          <div class="text-caption text-medium-emphasis mt-1">{{ $t('sm_lot_filters_hint') }}</div>
        </section>

        <!-- Warehouses -->
        <section class="lot-section">
          <div class="section-head">
            <v-icon size="18" icon="mdi-warehouse" class="text-medium-emphasis" />
            <span class="section-title">{{ $t('sm_lot_warehouses') }}</span>
            <v-spacer />
            <v-btn v-if="!check.default_warehouses" size="x-small" variant="text" color="primary" data-testid="sm-lot-warehouse-default" @click="setWarehouses([])">
              {{ $t('sm_lot_warehouse_default') }}
            </v-btn>
          </div>
          <div class="text-caption text-medium-emphasis mb-2">{{ $t('sm_lot_warehouses_hint') }}</div>
          <div v-if="check.warehouses.length" class="warehouses" data-testid="sm-lot-warehouses">
            <button
              v-for="w in check.warehouses"
              :key="w.name"
              type="button"
              class="wh"
              :class="{ 'wh--on': w.allowed }"
              :aria-pressed="w.allowed"
              :data-testid="`sm-lot-wh-${w.name}`"
              @click="toggleWarehouse(w.name, !w.allowed)"
            >
              <v-icon :icon="w.allowed ? 'mdi-checkbox-marked' : 'mdi-checkbox-blank-outline'" :color="w.allowed ? 'primary' : undefined" size="20" />
              <div class="wh-body">
                <div class="wh-name" :title="w.name">{{ w.name }}</div>
                <div class="wh-meta tabular">
                  <span v-if="w.main" class="wh-main">{{ $t('sm_lot_wh_main') }}</span>
                  {{ $t('sm_lot_wh_physical_short', { n: qty(w.physical) }) }}
                </div>
              </div>
              <div class="wh-qty">
                <div class="tabular font-weight-bold">{{ qty(w.available) }}</div>
                <div class="wh-meta">{{ $t('sm_lot_wh_available_short') }}</div>
              </div>
            </button>
          </div>
          <div v-else class="text-caption text-medium-emphasis">{{ $t('sm_lot_wh_none') }}</div>
          <div v-if="warehouseHint" class="text-caption text-error mt-1" data-testid="sm-lot-wh-hint">{{ warehouseHint }}</div>
        </section>

        <!-- Line: SKUs and quantities -->
        <section v-if="mode === 'line' && check.variants.length" class="lot-section">
          <div class="section-head flex-wrap">
            <v-icon size="18" icon="mdi-format-list-bulleted" class="text-medium-emphasis" />
            <span class="section-title">{{ $t('sm_lot_variants') }}</span>
            <v-chip size="x-small" variant="tonal">{{ $t('sm_lot_selling_count', { n: lotSkuCount, total: check.variants.length }) }}</v-chip>
            <v-spacer />
            <v-text-field
              v-model="skuQuery"
              :placeholder="$t('sm_lot_search_sku')"
              prepend-inner-icon="mdi-magnify"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              class="search-field"
              data-testid="sm-lot-sku-search"
            />
            <v-switch v-model="onlySelling" color="primary" density="compact" hide-details inset class="flex-grow-0 small-switch" :label="$t('sm_lot_only_selling')" data-testid="sm-lot-only-selling" />
            <v-btn size="small" variant="text" color="primary" prepend-icon="mdi-arrow-collapse-down" data-testid="sm-lot-take-all" @click="takeAll">{{ $t('sm_lot_take_all') }}</v-btn>
          </div>
          <div class="text-caption text-medium-emphasis mb-2">{{ $t('sm_lot_variants_hint') }}</div>
          <div class="table-wrap">
            <table class="vt" data-testid="sm-lot-variants">
              <thead>
                <tr>
                  <th>{{ $t('sm_lot_v_sku') }}</th>
                  <th>{{ $t('sm_lot_v_color_size') }}</th>
                  <th class="num">{{ $t('sm_lot_v_price_vnd') }}</th>
                  <th class="num">{{ $t('sm_lot_v_usable') }}</th>
                  <th class="num">{{ $t('sm_lot_v_elsewhere') }}</th>
                  <th class="num">{{ $t('sm_lot_v_quantity') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="v in pageRows" :key="v.sku" :class="{ 'row--off': !quantities[v.sku] }" :data-testid="`sm-lot-row-${v.sku}`">
                  <td>
                    <div class="sku-cell">
                      <div class="thumb">
                        <img v-if="v.image && !broken[v.image]" :src="v.image" alt="" loading="lazy" @error="broken[v.image] = true">
                        <v-icon v-else icon="mdi-image-off-outline" size="14" class="text-disabled" />
                      </div>
                      <code>{{ v.sku }}</code>
                      <v-tooltip v-if="v.copy_usable" location="top" :text="$t('sm_lot_v_copy', { n: qty(v.copy_usable), copy: v.copy_sku })">
                        <template #activator="{ props: tip }">
                          <v-chip v-bind="tip" size="x-small" variant="tonal" color="info" class="flex-shrink-0">+{{ qty(v.copy_usable) }} _DK</v-chip>
                        </template>
                      </v-tooltip>
                    </div>
                  </td>
                  <td class="ellipsis" :title="variantLabel(v)">{{ variantLabel(v) }}</td>
                  <td class="num tabular">{{ v.price ? qty(v.price) : '—' }}</td>
                  <td class="num tabular">{{ v.stock_known ? qty(v.usable) : '?' }}</td>
                  <td class="num tabular text-medium-emphasis">{{ v.stock_known ? qty(v.elsewhere) : '?' }}</td>
                  <td class="num">
                    <input
                      class="qty-input tabular"
                      type="number"
                      min="0"
                      :value="quantities[v.sku] || 0"
                      :class="{ over: v.stock_known && (quantities[v.sku] || 0) > v.usable }"
                      :aria-label="`${$t('sm_lot_v_quantity')} ${v.sku}`"
                      :data-testid="`sm-lot-qty-${v.sku}`"
                      @change="setQuantity(v.sku, ($event.target as HTMLInputElement).value)"
                    >
                  </td>
                </tr>
                <tr v-if="!pageRows.length">
                  <td colspan="6" class="text-center text-medium-emphasis py-4">{{ $t('sm_lot_no_match') }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="table-foot">
            <span class="text-caption text-medium-emphasis tabular" data-testid="sm-lot-page-info">
              {{ filteredRows.length ? $t('sm_lot_page_info', { from: pageFrom, to: pageTo, total: filteredRows.length }) : '' }}
            </span>
            <v-spacer />
            <v-select
              v-model="pageSize"
              :items="[10, 25, 50]"
              density="compact"
              variant="outlined"
              hide-details
              class="page-size"
              :aria-label="$t('sm_lot_page_size')"
            />
            <v-pagination v-if="pageCount > 1" v-model="page" :length="pageCount" :total-visible="5" density="compact" size="small" data-testid="sm-lot-pagination" />
          </div>
        </section>
      </template>
      <div v-else-if="loading" class="empty-state">
        <v-progress-circular indeterminate size="22" width="2" color="primary" class="mb-2" />
        <div>{{ $t('sm_lot_loading') }}</div>
      </div>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { vAsciiReveal } from '../../utils/asciiReveal'

export interface LotItem { sku: string, quantity: number }

export interface LotOption { value: string, variants: number, picked: boolean, image?: string, available?: number }

export interface LotVariant {
  sku: string, name: string, color: string, size: string, price: number, image?: string, copy_sku?: string, stock_known: boolean,
  usable: number, copy_usable: number, elsewhere: number, quantity: number
}

// LotCheck is POST /sales-missions/lot-check: the SKUs of the lot, where
// their available stock (tồn khả dụng) is and what does not add up.
// purchase_price is internal; the bot never sees it.
export interface LotCheck {
  lot_mode: 'sku' | 'line'
  name: string
  unit: string
  colors: LotOption[]
  sizes: LotOption[]
  warehouses: { name: string, main: boolean, allowed: boolean, available: number, physical: number }[]
  default_warehouses: boolean
  variants: LotVariant[]
  stock_known: boolean
  usable: number
  elsewhere: number
  quantity: number
  list_price: number
  list_price_max: number
  purchase_price: number
  purchase_sku?: string
  customer_last?: { price: number, quantity: number, date: string, order_ref: string } | null
  issues: { level: 'error' | 'warning' | 'info', code: string, message: string }[]
  ok: boolean
  checked_at: string
}

const props = defineProps<{
  tenantId: string
  mode: 'sku' | 'line'
  sku: string
  lineCode: string
  quantity: number
  customer: string
  missionId: string
  colors: string[]
  sizes: string[]
  warehouses: string[]
  items: LotItem[] | null
}>()
const emit = defineEmits<{
  'update:colors': [v: string[]]
  'update:sizes': [v: string[]]
  'update:warehouses': [v: string[]]
  'update:items': [v: LotItem[] | null]
  check: [v: LotCheck | null]
}>()
const { t } = useI18n()

const check = ref<LotCheck | null>(null)
const loading = ref(false)
const failed = ref('')
const warehouseHint = ref('')
const quantities = ref<Record<string, number>>({})
// Photos that failed to load show the placeholder instead.
const broken = reactive<Record<string, boolean>>({})
let seq = 0
let timer: ReturnType<typeof setTimeout> | undefined

// Counts remain valid across size toggles, but must match the color and warehouse filters.
const checkedSizeStockScope = ref('')
const sizeStockScope = computed(() => JSON.stringify([props.lineCode, props.colors, props.warehouses]))
const ready = computed(() => props.mode === 'line' ? !!props.lineCode : !!props.sku)
const unit = computed(() => (check.value?.unit || 'cái').toLowerCase())
const lotSkuCount = computed(() => check.value?.variants.filter(v => (quantities.value[v.sku] || 0) > 0).length || 0)

const vndFormat = new Intl.NumberFormat('vi-VN')
function vnd(v: number): string {
  return `${vndFormat.format(v)} đ`
}
function qty(v: number): string {
  return vndFormat.format(Math.round(v * 100) / 100)
}
function formatTime(s: string): string {
  return new Date(s).toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}
const priceRange = computed(() => {
  const c = check.value
  if (!c?.list_price) return t('sm_facts_no_price')
  return c.list_price_max > c.list_price ? `${vnd(c.list_price)} – ${vnd(c.list_price_max)}` : vnd(c.list_price)
})
function alertType(level: string): 'error' | 'warning' | 'info' {
  return level === 'error' ? 'error' : level === 'warning' ? 'warning' : 'info'
}
function variantLabel(v: LotVariant): string {
  return [v.color, v.size].filter(Boolean).join(' · ') || '—'
}

// ---- colours: a catalog of photos, folded after two rows ----
const swatchBox = ref<HTMLElement | null>(null)
const swatchColumns = ref(6)
const collapsedColors = computed(() => swatchColumns.value * 2)
let resize: ResizeObserver | undefined
watch(swatchBox, el => {
  resize?.disconnect()
  if (!el || typeof ResizeObserver === 'undefined') return
  const measure = () => {
    // Same numbers as .swatches: columns of at least 104px, 10px apart.
    swatchColumns.value = Math.max(2, Math.floor((el.clientWidth + 10) / (104 + 10)))
  }
  measure()
  resize = new ResizeObserver(measure)
  resize.observe(el)
})
onBeforeUnmount(() => resize?.disconnect())
const colorQuery = ref('')
const showAllColors = ref(false)
const pickedColors = computed(() => new Set(props.colors.map(c => c.toLowerCase())))
function colorPicked(value: string): boolean {
  return pickedColors.value.has(value.toLowerCase())
}
const colorShown = computed(() => {
  const q = (colorQuery.value || '').trim().toLowerCase()
  const all = check.value?.colors || []
  return q ? all.filter(o => o.value.toLowerCase().includes(q)) : all
})
const shownColors = computed(() => {
  const list = colorShown.value
  const fold = collapsedColors.value
  if (showAllColors.value || (colorQuery.value || '').trim() || list.length <= fold + 2) return list
  // Folded: the first two rows, then any picked colour further down.
  const extra = list.filter((o, i) => i >= fold && colorPicked(o.value)).length
  const head = Math.max(0, fold - extra)
  return list.filter((o, i) => i < head || (i >= head && colorPicked(o.value)))
})
const hiddenColors = computed(() => colorShown.value.length - shownColors.value.length)
// colorStock: usable stock per colour, for the colours the check read.
const colorStock = computed(() => {
  const out = new Map<string, number>()
  for (const v of check.value?.variants || []) {
    if (!v.stock_known || !v.color) continue
    const k = v.color.toLowerCase()
    out.set(k, (out.get(k) || 0) + v.usable)
  }
  return out
})
function colorMeta(o: LotOption): string {
  const stock = colorStock.value.get(o.value.toLowerCase())
  const skus = t('sm_lot_skus', { n: o.variants })
  return stock === undefined ? skus : `${skus} · ${qty(stock)} ${unit.value}`
}
function toggleColor(value: string) {
  const k = value.toLowerCase()
  const next = colorPicked(value) ? props.colors.filter(c => c.toLowerCase() !== k) : [...props.colors, value]
  pickColors(next)
}

// ---- SKUs: search, "selling only", pages ----
const skuQuery = ref('')
const onlySelling = ref(false)
const page = ref(1)
const pageSize = ref(10)
const filteredRows = computed(() => {
  const q = (skuQuery.value || '').trim().toLowerCase()
  return (check.value?.variants || []).filter(v => {
    if (onlySelling.value && !(quantities.value[v.sku] > 0)) return false
    if (!q) return true
    return [v.sku, v.color, v.size, v.name].some(s => (s || '').toLowerCase().includes(q))
  })
})
const pageCount = computed(() => Math.max(1, Math.ceil(filteredRows.value.length / pageSize.value)))
const pageRows = computed(() => filteredRows.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const pageFrom = computed(() => (page.value - 1) * pageSize.value + 1)
const pageTo = computed(() => Math.min(page.value * pageSize.value, filteredRows.value.length))
watch([skuQuery, onlySelling, pageSize], () => { page.value = 1 })
watch(pageCount, n => { if (page.value > n) page.value = n })

async function run(force = false) {
  clearTimeout(timer)
  const mine = ++seq
  failed.value = ''
  if (!ready.value) {
    check.value = null
    emit('check', null)
    return
  }
  const requestSizeStockScope = sizeStockScope.value
  loading.value = true
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/sales-missions/lot-check`, {
      lot_mode: props.mode,
      sku: props.mode === 'sku' ? props.sku : '',
      line_code: props.mode === 'line' ? props.lineCode : '',
      lot_colors: props.mode === 'line' ? props.colors : [],
      lot_sizes: props.mode === 'line' ? props.sizes : [],
      lot_warehouses: props.warehouses,
      lot_items: props.mode === 'line' ? props.items : null,
      quantity: props.mode === 'sku' ? Number(props.quantity) || 0 : 0,
      customer_code: props.customer,
      mission_id: props.missionId,
      refresh: force,
    })
    if (mine !== seq) return
    check.value = data.lot
    checkedSizeStockScope.value = requestSizeStockScope
    const q: Record<string, number> = {}
    for (const v of data.lot.variants || []) q[v.sku] = v.quantity
    quantities.value = q
    emit('check', data.lot)
  } catch (e: any) {
    if (mine !== seq) return
    check.value = null
    failed.value = e?.response?.data?.message || t('sm_lot_failed')
    emit('check', null)
  } finally {
    if (mine === seq) loading.value = false
  }
}

watch(
  () => [props.mode, props.sku, props.lineCode, props.quantity, props.customer, props.colors, props.sizes, props.warehouses, props.items],
  () => {
    clearTimeout(timer)
    timer = setTimeout(() => run(), 400)
  },
  { deep: true, immediate: true },
)
// Another line starts from the top of its lists.
watch(() => [props.mode, props.lineCode], () => {
  colorQuery.value = ''
  skuQuery.value = ''
  showAllColors.value = false
  page.value = 1
})
onBeforeUnmount(() => clearTimeout(timer))

// Changing what the lot holds takes all the usable stock again.
function pickColors(v: unknown) {
  emit('update:colors', (v as string[]) || [])
  emit('update:items', null)
}
function pickSizes(v: unknown) {
  emit('update:sizes', (v as string[]) || [])
  emit('update:items', null)
}
function setWarehouses(list: string[]) {
  warehouseHint.value = ''
  emit('update:warehouses', list)
  if (props.mode === 'line') emit('update:items', null)
}
function toggleWarehouse(name: string, on: boolean) {
  const allowed = (check.value?.warehouses || []).filter(w => w.allowed).map(w => w.name)
  const next = on ? [...new Set([...allowed, name])] : allowed.filter(n => n !== name)
  if (!next.length) {
    warehouseHint.value = t('sm_lot_wh_keep_one')
    return
  }
  setWarehouses(next)
}
function takeAll() {
  emit('update:items', null)
}
function setQuantity(sku: string, raw: string) {
  const n = Math.max(0, Math.floor(Number(raw) || 0))
  quantities.value = { ...quantities.value, [sku]: n }
  const items = (check.value?.variants || []).map(v => ({ sku: v.sku, quantity: quantities.value[v.sku] || 0 }))
  emit('update:items', items)
}

defineExpose({ run, check, quantities, toggleWarehouse, toggleColor, setQuantity, pickColors, pickSizes, page, pageRows, filteredRows, skuQuery, onlySelling })
</script>

<style scoped>
.lot-card {
  border-radius: 14px;
  border-color: rgba(var(--v-theme-on-surface), 0.12);
  overflow: hidden;
}
.lot-head {
  padding: 12px 16px;
  background: rgba(var(--v-theme-on-surface), 0.025);
}
.lot-body {
  padding: 14px 16px 16px;
}
.min-w-0 {
  min-width: 0;
}
.title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  column-gap: 10px;
}
.tabular {
  font-variant-numeric: tabular-nums;
}
.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 20px 8px;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
  text-align: center;
}

/* Totals */
.kpis {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 10px;
  margin-bottom: 12px;
}
.kpi {
  padding: 10px 12px;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.035);
  min-width: 0;
}
.kpi--primary {
  background: rgba(var(--v-theme-primary), 0.08);
}
.kpi-label {
  font-size: 0.72rem;
  line-height: 1.3;
  color: rgba(var(--v-theme-on-surface), 0.62);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.kpi-value {
  font-size: 1.15rem;
  font-weight: 700;
  line-height: 1.35;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.kpi-value--sm {
  font-size: 0.95rem;
}
.kpi--primary .kpi-value {
  color: rgb(var(--v-theme-primary));
}
.kpi-unit {
  font-size: 0.8rem;
  font-weight: 500;
  color: rgba(var(--v-theme-on-surface), 0.62);
}
.kpi-sub {
  font-size: 0.72rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
  line-height: 1.3;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.issues {
  display: grid;
  gap: 6px;
}

/* Sections */
.lot-section {
  margin-top: 18px;
  padding-top: 14px;
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}
.section-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
  min-height: 32px;
}
.section-title {
  font-size: 0.875rem;
  font-weight: 600;
}
.search-field {
  max-width: 220px;
  min-width: 160px;
}

/* Colour catalog */
.swatches {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(104px, 1fr));
  gap: 10px;
}
.swatch {
  display: flex;
  flex-direction: column;
  text-align: left;
  padding: 6px 6px 8px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  cursor: pointer;
  transition: border-color 0.15s, box-shadow 0.15s, transform 0.15s;
  min-width: 0;
}
.swatch:hover:not(.swatch--on) {
  border-color: rgba(var(--v-theme-primary), 0.45);
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.06);
}
.swatch:hover {
  transform: translateY(-1px);
}
.swatch:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
.swatch--on {
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 0 0 0 1px rgb(var(--v-theme-primary)) inset;
  background: rgba(var(--v-theme-primary), 0.04);
}
.swatch-img {
  position: relative;
  aspect-ratio: 1 / 1;
  border-radius: 8px;
  background: #fff;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  margin-bottom: 6px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.05);
}
.swatch-img img {
  width: 100%;
  height: 100%;
  object-fit: contain;
}
.swatch-check {
  position: absolute;
  top: 4px;
  right: 4px;
  background: #fff;
  border-radius: 50%;
}
.swatch-name {
  font-size: 0.75rem;
  font-weight: 600;
  line-height: 1.25;
  min-height: 2.5em;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  color: rgb(var(--v-theme-on-surface));
}
.swatch-meta {
  font-size: 0.68rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
  margin-top: 2px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* Sizes */
.size-chip {
  min-width: 52px;
  justify-content: center;
}
.size-count {
  margin-left: 6px;
  font-size: 0.7rem;
  opacity: 0.6;
}
.size-chip--on {
  background: rgba(var(--v-theme-primary), 0.1);
  border-color: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-primary));
}

/* Warehouses */
.warehouses {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(230px, 1fr));
  gap: 8px;
}
.wh {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  text-align: left;
  cursor: pointer;
  transition: border-color 0.15s, background 0.15s;
  min-width: 0;
}
.wh:hover:not(.wh--on) {
  border-color: rgba(var(--v-theme-primary), 0.45);
}
.wh:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
.wh--on {
  border-color: rgba(var(--v-theme-primary), 0.6);
  background: rgba(var(--v-theme-primary), 0.04);
}
.wh:not(.wh--on) .wh-body,
.wh:not(.wh--on) .wh-qty {
  opacity: 0.7;
}
.wh-body {
  flex: 1;
  min-width: 0;
}
.wh-name {
  font-size: 0.8125rem;
  font-weight: 600;
  line-height: 1.3;
  overflow-wrap: anywhere;
}
.wh-main {
  display: inline-block;
  padding: 0 6px;
  margin-right: 4px;
  border-radius: 6px;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.1);
}
.wh-meta {
  font-size: 0.7rem;
  color: rgba(var(--v-theme-on-surface), 0.6);
}
.wh-qty {
  text-align: right;
  font-size: 0.875rem;
}

/* SKU table */
.table-wrap {
  overflow-x: auto;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 12px;
}
.vt {
  width: 100%;
  border-collapse: collapse;
  font-size: 0.8125rem;
}
.vt th {
  font-size: 0.72rem;
  font-weight: 600;
  text-align: left;
  color: rgba(var(--v-theme-on-surface), 0.65);
  background: rgba(var(--v-theme-on-surface), 0.03);
  padding: 8px 10px;
  white-space: nowrap;
}
.vt td {
  padding: 5px 10px;
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.07);
  white-space: nowrap;
  height: 42px;
}
.vt tbody tr:hover td {
  background: rgba(var(--v-theme-on-surface), 0.025);
}
.vt .num {
  text-align: right;
}
.vt .ellipsis {
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.row--off td {
  color: rgba(var(--v-theme-on-surface), 0.55);
}
.sku-cell {
  display: flex;
  align-items: center;
  gap: 8px;
}
.sku-cell code {
  font-size: 0.78rem;
  background: none;
  padding: 0;
}
.thumb {
  width: 30px;
  height: 30px;
  flex-shrink: 0;
  border-radius: 6px;
  background: #fff;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
}
.thumb img {
  width: 100%;
  height: 100%;
  object-fit: contain;
}
.qty-input {
  width: 76px;
  height: 30px;
  text-align: right;
  font-size: 0.8125rem;
  color: rgb(var(--v-theme-on-surface));
  background: rgb(var(--v-theme-surface));
  color-scheme: light;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.22);
  border-radius: 8px;
  padding: 0 8px;
  transition: border-color 0.15s, box-shadow 0.15s;
}
.qty-input:focus {
  outline: none;
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 0 0 0 3px rgba(var(--v-theme-primary), 0.15);
}
.qty-input.over {
  border-color: rgb(var(--v-theme-error));
  color: rgb(var(--v-theme-error));
  background: rgba(var(--v-theme-error), 0.05);
}
.table-foot {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}
.page-size {
  max-width: 88px;
}
.small-switch :deep(.v-label) {
  font-size: 0.8125rem;
}
</style>
