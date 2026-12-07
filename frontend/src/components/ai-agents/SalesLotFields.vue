<template>
  <div class="lot-fields" data-testid="sm-lot-fields">
    <div class="mode-row">
      <div class="text-caption text-medium-emphasis mb-1">{{ $t('sm_lot_mode') }}</div>
      <v-btn-toggle v-model="lot.lot_mode" mandatory density="compact" variant="outlined" divided color="primary" :data-testid="`${idPrefix}-lot-mode`">
        <v-btn value="sku" size="small" prepend-icon="mdi-barcode">{{ $t('sm_lot_mode_sku') }}</v-btn>
        <v-btn value="line" size="small" prepend-icon="mdi-view-grid-outline">{{ $t('sm_lot_mode_line') }}</v-btn>
      </v-btn-toggle>
      <div class="text-caption text-medium-emphasis mt-1">{{ $t(lot.lot_mode === 'line' ? 'sm_lot_mode_line_hint' : 'sm_lot_mode_sku_hint') }}</div>
    </div>

    <v-row dense class="mt-3">
      <v-col v-if="lot.lot_mode === 'line'" cols="12">
        <MissionPicker
          v-model="lot.line_code"
          kind="line"
          :tenant-id="tenantId"
          :seed="lineSeed"
          :label="$t('sm_field_line')"
          :hint="$t('sm_field_line_hint')"
          :error-messages="fieldError('line_code')"
          icon="mdi-view-grid-outline"
          :testid="`${idPrefix}-field-line`"
          @pick="pickLine"
        />
      </v-col>
      <template v-else>
        <v-col cols="12" md="8">
          <MissionPicker
            v-model="lot.sku"
            kind="product"
            :tenant-id="tenantId"
            :seed="productSeed"
            :label="$t('sm_field_product')"
            :hint="$t('sm_field_product_hint')"
            :error-messages="fieldError('sku')"
            icon="mdi-barcode"
            :testid="`${idPrefix}-field-product`"
            @pick="emit('pick-product', $event)"
          />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field
            v-model.number="lot.quantity"
            type="number"
            min="1"
            :label="$t('sm_field_quantity')"
            :error-messages="fieldError('quantity')"
            variant="outlined"
            density="compact"
            :data-testid="`${idPrefix}-field-quantity`"
          />
        </v-col>
        <v-col v-if="lot.sku && $slots['sku-facts']" cols="12">
          <slot name="sku-facts" />
        </v-col>
      </template>
      <v-col cols="12">
        <v-switch
          v-model="lot.whole_lot"
          color="primary"
          inset
          density="compact"
          :label="$t('sm_field_whole_lot')"
          :hint="$t('sm_field_whole_lot_hint')"
          persistent-hint
          :data-testid="`${idPrefix}-field-whole-lot`"
        />
      </v-col>
      <v-col cols="12">
        <SalesLotCard
          v-model:colors="lot.lot_colors"
          v-model:sizes="lot.lot_sizes"
          v-model:warehouses="lot.lot_warehouses"
          v-model:items="lot.lot_items"
          :tenant-id="tenantId"
          :mode="lot.lot_mode"
          :sku="lot.sku"
          :line-code="lot.line_code"
          :quantity="lot.quantity"
          :customer="customer"
          :mission-id="missionId"
          @check="emit('check', $event)"
        />
        <div v-if="lotError" class="text-caption text-error mt-1" :data-testid="`${idPrefix}-lot-error`">{{ lotError }}</div>
      </v-col>
    </v-row>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import MissionPicker from './MissionPicker.vue'
import SalesLotCard from './SalesLotCard.vue'
import type { LotCheck, LotItem } from './SalesLotCard.vue'
import type { PickItem } from './useMissionPicker'

// LotDraft is what a sales mission sells: one SKU and a quantity, or a whole
// product line narrowed by colour and size, from the warehouses allowed.
export interface LotDraft {
  lot_mode: 'sku' | 'line'
  sku: string
  quantity: number
  line_code: string
  whole_lot: boolean
  lot_colors: string[]
  lot_sizes: string[]
  lot_warehouses: string[]
  lot_items: LotItem[] | null
}

// SalesLotFields is the lot part of both mission forms: the missions page
// and the sales test console show the same fields and the same lot check.
const props = withDefaults(defineProps<{
  tenantId: string
  customer: string
  missionId?: string
  errors?: Record<string, string>
  lineSeed?: PickItem | null
  productSeed?: PickItem | null
  // idPrefix keeps each screen's test ids (sm- on the missions page, sc- in the console).
  idPrefix?: string
}>(), { missionId: '', errors: () => ({}), lineSeed: null, productSeed: null, idPrefix: 'sm' })
const lot = defineModel<LotDraft>('lot', { required: true })
const emit = defineEmits<{
  check: [v: LotCheck | null]
  'pick-product': [item: PickItem | null]
}>()

function fieldError(field: string): string[] {
  return props.errors[field] ? [props.errors[field]] : []
}
const lotError = computed(() => [props.errors.lot, props.errors.lot_items].filter(Boolean).join(' '))

// A new line starts with every colour, size and all the usable stock.
function pickLine() {
  lot.value.lot_colors = []
  lot.value.lot_sizes = []
  lot.value.lot_items = null
}
watch(() => lot.value.lot_mode, () => emit('check', null))
</script>
