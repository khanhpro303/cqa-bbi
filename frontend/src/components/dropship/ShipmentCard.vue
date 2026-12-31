<template>
  <v-card
    class="shipment-card"
    :class="[
      `shipment-card--${tone}`,
      { 'shipment-card--problem': phase?.problem, 'shipment-card--selected': selected, 'shipment-card--fresh': fresh },
    ]"
    variant="flat"
    :aria-label="`${shipmentCode(shipment)} · ${phaseText}`"
    @click="emit('open', shipment)"
    @mouseenter="emit('hover', shipment.id)"
    @mouseleave="emit('hover', '')"
    @focusin="emit('hover', shipment.id)"
    @focusout="emit('hover', '')"
  >
    <div class="shipment-card__head">
      <CarrierLogo :provider="shipment.carrier_key || shipment.provider" :brand="brand" />
      <div class="shipment-card__title">
        <div class="shipment-card__code">{{ shipmentCode(shipment) }}</div>
        <div class="text-caption text-medium-emphasis text-truncate">
          {{ carrierText }}<template v-if="viaText"> · {{ viaText }}</template>
        </div>
      </div>
      <v-chip size="small" :color="tone" variant="flat" class="shipment-card__phase">
        <v-icon start size="16">{{ phase?.icon || 'mdi-package-variant' }}</v-icon>
        {{ phaseText }}
      </v-chip>
    </div>

    <div v-if="routeFrom || routeTo" class="shipment-card__route" :title="routeTitle">
      <span class="shipment-card__end">
        <v-icon size="15" color="info">mdi-storefront-outline</v-icon>
        <span class="text-truncate">{{ routeFrom || '—' }}</span>
      </span>
      <span class="shipment-card__lane" aria-hidden="true"><v-icon size="14">mdi-chevron-right</v-icon></span>
      <span class="shipment-card__end shipment-card__end--to">
        <v-icon size="15" color="primary">mdi-map-marker</v-icon>
        <span class="text-truncate">{{ routeTo || '—' }}</span>
      </span>
    </div>

    <ShipmentTrack :catalog="catalog" :phase="shipment.phase" :locale="lang" class="my-3" />

    <div class="shipment-card__status">
      <span class="text-body-2 text-truncate">{{ statusText }}</span>
      <span v-if="fresh" class="shipment-card__fresh">{{ t('dropship_fresh') }}</span>
      <span v-else-if="when" class="text-caption text-medium-emphasis flex-shrink-0" :title="exactTime">{{ when }}</span>
    </div>

    <div v-if="recipient || expected || staffText" class="shipment-card__facts">
      <span v-if="recipient" class="text-truncate"><v-icon size="14">mdi-account-outline</v-icon> {{ recipient }}</span>
      <span v-if="expected" class="text-truncate"><v-icon size="14">mdi-calendar-clock-outline</v-icon> {{ t('dropship_expected_short', { value: expected }) }}</span>
      <span v-if="staffText" class="text-truncate" data-testid="shipment-staff"><v-icon size="14">mdi-account-tie-outline</v-icon> {{ staffText }}</span>
    </div>

    <div class="shipment-card__meta">
      <v-chip v-if="needsIdentity(shipment)" size="x-small" color="warning" variant="tonal" prepend-icon="mdi-tag-outline">
        {{ t('dropship_status_awaiting_identity') }}
      </v-chip>
      <v-chip v-else-if="shipment.customer_code" size="x-small" variant="tonal" prepend-icon="mdi-account-outline">
        {{ shipment.customer_code }}
      </v-chip>
      <v-chip v-if="shipment.group_name" size="x-small" variant="tonal" prepend-icon="mdi-account-group-outline" data-testid="shipment-group">
        {{ shipment.group_name }}
      </v-chip>
      <v-chip v-else-if="noNoticeGroup(shipment)" size="x-small" color="warning" variant="outlined" prepend-icon="mdi-bell-off-outline"
        data-testid="shipment-no-group">
        {{ t('dropship_no_notice_group') }}
      </v-chip>
      <v-chip v-if="viaLabel" size="x-small" variant="outlined" :prepend-icon="shipment.assigned_via === 'ai' ? 'mdi-robot-outline' : 'mdi-auto-fix'"
        data-testid="shipment-assigned-via">
        {{ viaLabel }}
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
  brandOf, formatTime, localized, needsIdentity, noNoticeGroup, phaseInfo, relativeTime, shipmentCode, shipmentTone,
  type Shipment, type ShippingCatalog,
} from './shipping'

const props = defineProps<{
  shipment: Shipment
  catalog: ShippingCatalog
  canWrite?: boolean
  canMarkPaid?: boolean
  selected?: boolean
  // A live update just changed it.
  fresh?: boolean
}>()
const emit = defineEmits<{ open: [Shipment]; identity: [Shipment]; paid: [Shipment]; hover: [string] }>()
const { t, locale } = useI18n()
const lang = computed(() => String(locale.value))

const phase = computed(() => phaseInfo(props.catalog, props.shipment.phase))
const tone = computed(() => shipmentTone(props.catalog, props.shipment))
const brand = computed(() => brandOf(props.catalog, props.shipment.carrier_key || props.shipment.provider))
const carrierText = computed(() => props.shipment.carrier_name || brand.value?.name || props.shipment.provider)
const viaText = computed(() => {
  const source = props.shipment.source_name
  return source && source !== carrierText.value ? t('dropship_via_source', { source }) : ''
})
const phaseText = computed(() => props.shipment.state === 'created' && phase.value
  ? localized(phase.value, locale.value)
  : statusLabel(props.shipment.state))
const statusText = computed(() => props.shipment.status_label || props.shipment.carrier_status || statusLabel(props.shipment.state))
const statusTime = computed(() => props.shipment.status_at || props.shipment.updated_at)
const when = computed(() => relativeTime(statusTime.value, locale.value))
const exactTime = computed(() => formatTime(statusTime.value, locale.value))
// Who is behind the parcel: who booked it in CQA, or who assigned an
// imported one.
const staffText = computed(() => props.shipment.origin === 'carrier'
  ? props.shipment.assigned_by_name || ''
  : props.shipment.created_by_name || '')
const viaLabel = computed(() => props.shipment.assigned_via ? t('dropship_assigned_via_' + props.shipment.assigned_via) : '')
// Carrier-origin shipments are tracking only: their debt state says nothing.
const showDebt = computed(() => !!props.shipment.debt_state && !['tracking_only', 'awaiting_identity'].includes(props.shipment.debt_state))

// The route the server placed, else the areas the source wrote.
const routeFrom = computed(() => props.shipment.route?.from?.name || areaTail(props.shipment.details?.sender_area))
const routeTo = computed(() => props.shipment.route?.to?.name || areaTail(props.shipment.details?.recipient_area))
const routeTitle = computed(() => [props.shipment.details?.sender_area, props.shipment.details?.recipient_area]
  .filter(value => typeof value === 'string' && value).join(' → '))
const recipient = computed(() => text(props.shipment.details?.recipient_name))
const expected = computed(() => phase.value?.terminal ? '' : text(props.shipment.details?.expected))

function text(value: unknown) {
  return typeof value === 'string' ? value.trim() : ''
}

function areaTail(value: unknown) {
  return text(value).split(',').map(part => part.trim()).filter(Boolean).pop() || ''
}

function statusLabel(state: string) {
  const key = 'dropship_status_' + state
  const value = t(key)
  return value === key ? state : value
}

function debtColor(state: string) {
  if (state === 'paid') return 'success'
  if (state === 'qr_sent' || state === 'qr_unconfirmed' || state === 'qr_debt_changed' || state === 'qr_held') return 'warning'
  if (state.endsWith('_review')) return 'error'
  if (state.endsWith('_check') || state.endsWith('_queued')) return 'info'
  return 'grey'
}
</script>

<style scoped>
.shipment-card {
  --tone: rgb(var(--v-theme-info));
  position: relative;
  overflow: hidden;
  padding: 14px 16px 14px 19px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 16px;
  background: rgb(var(--v-theme-surface));
  cursor: pointer;
  transition: border-color 0.2s ease, box-shadow 0.2s ease, transform 0.2s ease;
}

.shipment-card--primary { --tone: rgb(var(--v-theme-primary)); }
.shipment-card--success { --tone: rgb(var(--v-theme-success)); }
.shipment-card--warning { --tone: rgb(var(--v-theme-warning)); }
.shipment-card--error { --tone: rgb(var(--v-theme-error)); }
.shipment-card--grey { --tone: rgba(var(--v-theme-on-surface), 0.4); }

/* The phase colour runs down the left edge, as in a delivery app's list. */
.shipment-card::before {
  position: absolute;
  top: 0;
  bottom: 0;
  left: 0;
  width: 4px;
  background: var(--tone);
  content: '';
}

.shipment-card:hover,
.shipment-card--selected {
  border-color: rgba(var(--v-theme-primary), 0.6);
  box-shadow: 0 10px 28px rgba(15, 23, 42, 0.1);
  transform: translateY(-2px);
}

.shipment-card--selected {
  border-color: rgb(var(--v-theme-primary));
}

.shipment-card--problem {
  background:
    linear-gradient(90deg, rgba(var(--v-theme-warning), 0.07), transparent 40%),
    rgb(var(--v-theme-surface));
}

.shipment-card--fresh {
  animation: card-fresh 2.4s ease-out 2;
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

.shipment-card__route {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(32px, 0.6fr) minmax(0, 1fr);
  align-items: center;
  gap: 8px;
  margin-top: 12px;
  padding: 8px 10px;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.035);
  font-size: 0.82rem;
  font-weight: 600;
}

.shipment-card__end {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.shipment-card__end--to {
  justify-content: flex-end;
}

.shipment-card__lane {
  display: grid;
  place-items: center;
  height: 18px;
  background: repeating-linear-gradient(90deg, rgba(var(--v-theme-on-surface), 0.22) 0 5px, transparent 5px 9px) center / 100% 2px no-repeat;
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.shipment-card__lane .v-icon {
  border-radius: 50%;
  background: rgba(var(--v-theme-surface), 1);
}

.shipment-card__status {
  display: flex;
  align-items: baseline;
  gap: 8px;
  justify-content: space-between;
  min-width: 0;
}

.shipment-card__fresh {
  flex-shrink: 0;
  padding: 1px 8px;
  border-radius: 999px;
  background: rgba(var(--v-theme-success), 0.14);
  color: rgb(var(--v-theme-success));
  font-size: 0.72rem;
  font-weight: 700;
}

.shipment-card__facts {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin-top: 6px;
  color: rgba(var(--v-theme-on-surface), 0.7);
  font-size: 0.8rem;
}

.shipment-card__facts > span {
  min-width: 0;
  max-width: 100%;
}

.shipment-card__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 10px;
}

@keyframes card-fresh {
  0% { box-shadow: 0 0 0 0 rgba(var(--v-theme-success), 0.5); }
  70% { box-shadow: 0 0 0 10px rgba(var(--v-theme-success), 0); }
  100% { box-shadow: 0 0 0 0 rgba(var(--v-theme-success), 0); }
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

@media (prefers-reduced-motion: reduce) {
  .shipment-card {
    transition: none;
  }

  .shipment-card:hover,
  .shipment-card--selected {
    transform: none;
  }

  .shipment-card--fresh {
    animation: none;
  }
}
</style>
