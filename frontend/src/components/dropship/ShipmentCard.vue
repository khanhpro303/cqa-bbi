<template>
  <v-card
    class="shipment-card"
    :class="{ 'shipment-card--problem': phase?.problem, 'shipment-card--selected': selected }"
    variant="flat"
    :aria-label="`${shipmentCode(shipment)} · ${phaseText}`"
    @click="emit('open', shipment)"
  >
    <div class="shipment-card__head">
      <CarrierLogo :provider="shipment.carrier_key || shipment.provider" :brand="brand" />
      <div class="shipment-card__title">
        <div class="shipment-card__code">{{ shipmentCode(shipment) }}</div>
        <div class="text-caption text-medium-emphasis text-truncate">
          {{ carrierText }}<template v-if="viaText"> · {{ viaText }}</template>
        </div>
      </div>
      <v-chip size="small" :color="toneColor(phase?.tone || stateTone)" variant="flat" class="shipment-card__phase">
        <v-icon start size="16">{{ phase?.icon || 'mdi-package-variant' }}</v-icon>
        {{ phaseText }}
      </v-chip>
    </div>

    <ShipmentTrack :catalog="catalog" :phase="shipment.phase" :locale="lang" class="my-3" />

    <div class="shipment-card__status">
      <span class="text-body-2 text-truncate">{{ statusText }}</span>
      <span v-if="when" class="text-caption text-medium-emphasis flex-shrink-0">{{ when }}</span>
    </div>

    <div class="shipment-card__meta">
      <v-chip v-if="needsIdentity(shipment)" size="x-small" color="warning" variant="tonal" prepend-icon="mdi-tag-outline">
        {{ t('dropship_status_awaiting_identity') }}
      </v-chip>
      <v-chip v-else-if="shipment.customer_code" size="x-small" variant="tonal" prepend-icon="mdi-account-outline">
        {{ shipment.customer_code }}
      </v-chip>
      <v-chip v-if="shipment.sandbox" size="x-small" color="warning" variant="outlined">{{ t('dropship_sandbox') }}</v-chip>
      <v-chip v-if="showDebt" size="x-small" :color="debtColor(shipment.debt_state)" variant="tonal">
        {{ statusLabel(shipment.debt_state) }}
      </v-chip>
      <v-spacer />
      <v-btn
        v-if="canWrite && needsIdentity(shipment)"
        size="small"
        color="primary"
        variant="flat"
        prepend-icon="mdi-tag-plus-outline"
        @click.stop="emit('identity', shipment)"
      >
        {{ t('dropship_assign_identity') }}
      </v-btn>
      <v-btn
        v-if="canMarkPaid"
        size="small"
        color="success"
        variant="tonal"
        prepend-icon="mdi-cash-check"
        @click.stop="emit('paid', shipment)"
      >
        {{ t('dropship_mark_paid') }}
      </v-btn>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import CarrierLogo from '../CarrierLogo.vue'
import ShipmentTrack from './ShipmentTrack.vue'
import {
  brandOf, localized, needsIdentity, phaseInfo, relativeTime, shipmentCode, toneColor,
  type Shipment, type ShippingCatalog,
} from './shipping'

const props = defineProps<{
  shipment: Shipment
  catalog: ShippingCatalog
  canWrite?: boolean
  canMarkPaid?: boolean
  selected?: boolean
}>()
const emit = defineEmits<{ open: [Shipment]; identity: [Shipment]; paid: [Shipment] }>()
const { t, locale } = useI18n()
const lang = computed(() => String(locale.value))

const phase = computed(() => phaseInfo(props.catalog, props.shipment.phase))
const brand = computed(() => brandOf(props.catalog, props.shipment.carrier_key || props.shipment.provider))
const carrierText = computed(() => props.shipment.carrier_name || brand.value?.name || props.shipment.provider)
const viaText = computed(() => {
  const source = props.shipment.source_name
  return source && source !== carrierText.value ? t('dropship_via_source', { source }) : ''
})
// Before the carrier confirms, the booking state is the status.
const stateTone = computed(() => {
  if (props.shipment.state === 'rejected') return 'error'
  if (props.shipment.state === 'creating' || props.shipment.state === 'unconfirmed') return 'warning'
  return 'info'
})
const phaseText = computed(() => props.shipment.state === 'created' && phase.value
  ? localized(phase.value, locale.value)
  : statusLabel(props.shipment.state))
const statusText = computed(() => props.shipment.status_label || props.shipment.carrier_status || statusLabel(props.shipment.state))
const when = computed(() => relativeTime(props.shipment.status_at || props.shipment.updated_at, locale.value))
// Carrier-origin shipments are tracking only: their debt state says nothing.
const showDebt = computed(() => !!props.shipment.debt_state && !['tracking_only', 'awaiting_identity'].includes(props.shipment.debt_state))

function statusLabel(state: string) {
  const key = 'dropship_status_' + state
  const value = t(key)
  return value === key ? state : value
}

function debtColor(state: string) {
  if (state === 'paid') return 'success'
  if (state === 'qr_sent' || state === 'qr_unconfirmed' || state === 'qr_debt_changed') return 'warning'
  if (state.endsWith('_review')) return 'error'
  if (state.endsWith('_check') || state.endsWith('_queued')) return 'info'
  return 'grey'
}
</script>

<style scoped>
.shipment-card {
  padding: 14px 16px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.shipment-card:hover,
.shipment-card--selected {
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 0 4px 16px rgba(var(--v-theme-on-surface), 0.08);
}

.shipment-card--problem {
  border-left: 4px solid rgb(var(--v-theme-warning));
}

.shipment-card__head {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
}

.shipment-card__title {
  min-width: 0;
}

.shipment-card__code {
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.01em;
  overflow-wrap: anywhere;
}

.shipment-card__phase {
  flex-shrink: 0;
}

.shipment-card__status {
  display: flex;
  align-items: baseline;
  gap: 8px;
  justify-content: space-between;
  min-width: 0;
}

.shipment-card__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 10px;
}

@media (max-width: 600px) {
  .shipment-card__head {
    grid-template-columns: auto minmax(0, 1fr);
  }

  .shipment-card__phase {
    grid-column: 1 / -1;
    justify-self: start;
    margin-bottom: 4px;
  }
}
</style>
