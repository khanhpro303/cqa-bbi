<template>
  <v-card variant="outlined" class="pa-3" data-testid="sm-lot-card">
    <div class="d-flex align-center flex-wrap ga-2 mb-2">
      <div class="text-subtitle-2 font-weight-bold flex-grow-1">{{ $t('sm_lot_title') }}</div>
      <span v-if="check && !loading" class="text-caption text-medium-emphasis">{{ $t('sm_lot_checked_at', { time: formatTime(check.checked_at) }) }}</span>
      <v-btn size="small" variant="text" prepend-icon="mdi-refresh" :loading="loading" data-testid="sm-lot-recheck" @click="run(true)">{{ $t('sm_lot_recheck') }}</v-btn>
    </div>
    <div class="text-caption text-medium-emphasis mb-3">{{ $t(mode === 'line' ? 'sm_lot_intro_line' : 'sm_lot_intro_sku') }}</div>

    <div v-if="!ready" class="text-caption text-medium-emphasis" data-testid="sm-lot-pick-first">{{ $t(mode === 'line' ? 'sm_lot_pick_line' : 'sm_lot_pick_sku') }}</div>
    <div v-else-if="failed" class="text-caption text-error" data-testid="sm-lot-failed">{{ failed }}</div>
    <template v-else-if="check">
      <!-- Line: colour and size filters -->
      <template v-if="mode === 'line'">
        <div class="text-caption font-weight-medium mt-1">{{ $t('sm_lot_colors') }}</div>
        <v-chip-group :model-value="colors" multiple column filter selected-class="text-primary" data-testid="sm-lot-colors" @update:model-value="pickColors">
          <v-chip v-for="o in check.colors" :key="o.value" :value="o.value" size="small" variant="outlined">{{ o.value }} · {{ o.variants }}</v-chip>
        </v-chip-group>
        <div class="text-caption font-weight-medium mt-1">{{ $t('sm_lot_sizes') }}</div>
        <v-chip-group :model-value="sizes" multiple column filter selected-class="text-primary" data-testid="sm-lot-sizes" @update:model-value="pickSizes">
          <v-chip v-for="o in check.sizes" :key="o.value" :value="o.value" size="small" variant="outlined">{{ o.value }} · {{ o.variants }}</v-chip>
        </v-chip-group>
        <div class="text-caption text-medium-emphasis mb-2">{{ $t('sm_lot_filters_hint') }}</div>
      </template>

      <!-- Totals -->
      <div class="totals mb-3">
        <div>
          <div class="text-caption text-medium-emphasis">{{ $t('sm_lot_quantity') }}</div>
          <div class="text-h6 tabular" data-testid="sm-lot-quantity">{{ check.quantity }} {{ unit }}</div>
          <div v-if="mode === 'line'" class="text-caption text-medium-emphasis">{{ $t('sm_lot_skus', { n: lotSkuCount }) }}</div>
        </div>
        <div>
          <div class="text-caption text-medium-emphasis">{{ $t('sm_lot_usable') }}</div>
          <div class="text-h6 tabular" data-testid="sm-lot-usable">{{ check.stock_known ? `${qty(check.usable)} ${unit}` : $t('sm_facts_stock_unknown') }}</div>
          <div class="text-caption text-medium-emphasis">{{ check.default_warehouses ? $t('sm_lot_usable_default') : $t('sm_lot_usable_chosen') }}</div>
        </div>
        <div>
          <div class="text-caption text-medium-emphasis">{{ $t('sm_lot_elsewhere') }}</div>
          <div class="text-h6 tabular" data-testid="sm-lot-elsewhere">{{ qty(check.elsewhere) }} {{ unit }}</div>
          <div class="text-caption text-medium-emphasis">{{ $t('sm_lot_elsewhere_hint') }}</div>
        </div>
        <div v-if="mode === 'line'">
          <div class="text-caption text-medium-emphasis">{{ $t('sm_facts_price') }}</div>
          <div class="text-h6 tabular" data-testid="sm-lot-price">{{ priceRange }}</div>
          <div class="text-caption text-medium-emphasis">{{ $t('sm_lot_price_hint') }}</div>
        </div>
        <div v-if="mode === 'line'">
          <div class="text-caption text-medium-emphasis"><v-icon size="x-small" icon="mdi-eye-off-outline" /> {{ $t('sm_lot_purchase') }}</div>
          <div class="text-h6 tabular" data-testid="sm-lot-purchase">{{ check.purchase_price ? vnd(check.purchase_price) : $t('sm_facts_no_price') }}</div>
          <div class="text-caption text-medium-emphasis">{{ check.purchase_sku ? $t('sm_lot_purchase_hint', { sku: check.purchase_sku }) : $t('sm_facts_purchase_hint') }}</div>
        </div>
      </div>

      <!-- Issues -->
      <v-alert v-for="i in check.issues" :key="i.code" :type="alertType(i.level)" variant="tonal" density="compact" class="mb-2" :data-testid="`sm-lot-issue-${i.code}`">
        {{ i.message }}
      </v-alert>
      <v-alert v-if="!check.issues.length" type="success" variant="tonal" density="compact" class="mb-2" data-testid="sm-lot-ok">{{ $t('sm_lot_ok') }}</v-alert>

      <!-- Warehouses -->
      <div class="d-flex align-center mt-3 mb-1">
        <div class="text-caption font-weight-medium flex-grow-1">{{ $t('sm_lot_warehouses') }}</div>
        <v-btn v-if="!check.default_warehouses" size="x-small" variant="text" data-testid="sm-lot-warehouse-default" @click="setWarehouses([])">{{ $t('sm_lot_warehouse_default') }}</v-btn>
      </div>
      <div class="text-caption text-medium-emphasis mb-1">{{ $t('sm_lot_warehouses_hint') }}</div>
      <v-table v-if="check.warehouses.length" density="compact" class="mb-2" data-testid="sm-lot-warehouses">
        <thead>
          <tr>
            <th style="width: 48px">{{ $t('sm_lot_wh_use') }}</th>
            <th>{{ $t('sm_lot_wh_name') }}</th>
            <th class="text-right">{{ $t('sm_lot_wh_available') }}</th>
            <th class="text-right">{{ $t('sm_lot_wh_physical') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="w in check.warehouses" :key="w.name" :data-testid="`sm-lot-wh-${w.name}`">
            <td><v-checkbox-btn :model-value="w.allowed" density="compact" @update:model-value="toggleWarehouse(w.name, !!$event)" /></td>
            <td>{{ w.name }} <v-chip v-if="w.main" size="x-small" variant="tonal" class="ml-1">{{ $t('sm_lot_wh_main') }}</v-chip></td>
            <td class="text-right tabular">{{ qty(w.available) }}</td>
            <td class="text-right tabular text-medium-emphasis">{{ qty(w.physical) }}</td>
          </tr>
        </tbody>
      </v-table>
      <div v-else class="text-caption text-medium-emphasis mb-2">{{ $t('sm_lot_wh_none') }}</div>
      <div v-if="warehouseHint" class="text-caption text-error mb-2" data-testid="sm-lot-wh-hint">{{ warehouseHint }}</div>

      <!-- Line: SKUs and quantities -->
      <template v-if="mode === 'line' && check.variants.length">
        <div class="d-flex align-center mt-3 mb-1">
          <div class="text-caption font-weight-medium flex-grow-1">{{ $t('sm_lot_variants') }}</div>
          <v-btn size="x-small" variant="text" prepend-icon="mdi-arrow-collapse-down" data-testid="sm-lot-take-all" @click="takeAll">{{ $t('sm_lot_take_all') }}</v-btn>
        </div>
        <div class="text-caption text-medium-emphasis mb-1">{{ $t('sm_lot_variants_hint') }}</div>
        <div class="overflow-x-auto">
          <v-table density="compact" style="min-width: 620px" data-testid="sm-lot-variants">
            <thead>
              <tr>
                <th>{{ $t('sm_lot_v_sku') }}</th>
                <th>{{ $t('sm_lot_v_color') }}</th>
                <th>{{ $t('sm_lot_v_size') }}</th>
                <th class="text-right">{{ $t('sm_lot_v_price') }}</th>
                <th class="text-right">{{ $t('sm_lot_v_usable') }}</th>
                <th class="text-right">{{ $t('sm_lot_v_elsewhere') }}</th>
                <th class="text-right" style="width: 120px">{{ $t('sm_lot_v_quantity') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="v in check.variants" :key="v.sku" :class="{ 'text-medium-emphasis': !quantities[v.sku] }">
                <td><code>{{ v.sku }}</code><div v-if="v.copy_usable" class="text-caption">{{ $t('sm_lot_v_copy', { n: qty(v.copy_usable), copy: v.copy_sku }) }}</div></td>
                <td>{{ v.color || '—' }}</td>
                <td>{{ v.size || '—' }}</td>
                <td class="text-right tabular">{{ v.price ? vnd(v.price) : '—' }}</td>
                <td class="text-right tabular">{{ v.stock_known ? qty(v.usable) : '?' }}</td>
                <td class="text-right tabular">{{ v.stock_known ? qty(v.elsewhere) : '?' }}</td>
                <td class="text-right">
                  <input
                    class="qty-input tabular"
                    type="number"
                    min="0"
                    :value="quantities[v.sku] || 0"
                    :class="{ over: v.stock_known && (quantities[v.sku] || 0) > v.usable }"
                    :data-testid="`sm-lot-qty-${v.sku}`"
                    @change="setQuantity(v.sku, ($event.target as HTMLInputElement).value)"
                  >
                </td>
              </tr>
            </tbody>
          </v-table>
        </div>
      </template>
    </template>
    <div v-else-if="loading" class="text-caption text-medium-emphasis">{{ $t('sm_lot_loading') }}</div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

export interface LotItem { sku: string, quantity: number }

// LotCheck is POST /sales-missions/lot-check: the SKUs of the lot, where
// their available stock (tồn khả dụng) is and what does not add up.
// purchase_price is internal; the bot never sees it.
export interface LotCheck {
  lot_mode: 'sku' | 'line'
  name: string
  unit: string
  colors: { value: string, variants: number, picked: boolean }[]
  sizes: { value: string, variants: number, picked: boolean }[]
  warehouses: { name: string, main: boolean, allowed: boolean, available: number, physical: number }[]
  default_warehouses: boolean
  variants: {
    sku: string, name: string, color: string, size: string, price: number, copy_sku?: string, stock_known: boolean,
    usable: number, copy_usable: number, elsewhere: number, quantity: number
  }[]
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
let seq = 0
let timer: ReturnType<typeof setTimeout> | undefined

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

async function run(force = false) {
  clearTimeout(timer)
  const mine = ++seq
  failed.value = ''
  if (!ready.value) {
    check.value = null
    emit('check', null)
    return
  }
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

defineExpose({ run, check, quantities, toggleWarehouse, setQuantity, pickColors })
</script>

<style scoped>
.tabular {
  font-variant-numeric: tabular-nums;
}
.totals {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 12px;
}
.qty-input {
  width: 90px;
  text-align: right;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.25);
  border-radius: 6px;
  padding: 2px 6px;
}
.qty-input.over {
  border-color: rgb(var(--v-theme-error));
  color: rgb(var(--v-theme-error));
}
</style>
