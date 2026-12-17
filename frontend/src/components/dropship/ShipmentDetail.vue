<template>
  <div class="shipment-detail">
    <header class="shipment-detail__hero" :class="`bg-${heroColor}`">
      <div class="d-flex align-start ga-3">
        <div class="shipment-detail__icon">
          <v-icon size="28">{{ phase?.icon || 'mdi-package-variant' }}</v-icon>
        </div>
        <div class="flex-grow-1 min-w-0">
          <div class="text-h6 font-weight-bold">{{ phaseText }}</div>
          <div class="text-body-2">{{ shipment.status_label || shipment.carrier_status || '' }}</div>
          <div v-if="updated" class="text-caption shipment-detail__muted">{{ t('dropship_updated_at', { time: updated }) }}</div>
        </div>
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="t('dropship_close_detail')" @click="emit('close')" />
      </div>
    </header>

    <section class="shipment-detail__section">
      <div class="shipment-detail__carrier">
        <CarrierLogo :provider="shipment.carrier_key || shipment.provider" :brand="brand" />
        <div class="shipment-detail__carrier-name">
          <div class="d-flex align-center ga-1">
            <span class="font-weight-bold shipment-detail__code">{{ shipmentCode(shipment) }}</span>
            <v-btn icon="mdi-content-copy" size="x-small" variant="text" :aria-label="t('dropship_copy')" @click="copy(shipmentCode(shipment))" />
          </div>
          <div class="text-caption text-medium-emphasis">
            {{ shipment.carrier_name || brand?.name || shipment.provider }}
            <template v-if="shipment.source_name && shipment.source_name !== shipment.carrier_name"> · {{ t('dropship_via_source', { source: shipment.source_name }) }}</template>
          </div>
        </div>
        <v-btn
          v-if="trackingURL"
          :href="trackingURL"
          target="_blank"
          rel="noopener noreferrer"
          size="small"
          variant="tonal"
          append-icon="mdi-open-in-new"
        >
          {{ t('dropship_track_on_carrier') }}
        </v-btn>
      </div>
      <ShipmentTrack :catalog="catalog" :phase="shipment.phase" :events="events" :locale="lang" labels class="mt-5" />
    </section>

    <section v-if="$slots.actions" class="shipment-detail__section shipment-detail__actions">
      <slot name="actions" />
    </section>

    <section class="shipment-detail__section">
      <h3 class="shipment-detail__heading">{{ t('dropship_journey') }}</h3>
      <v-skeleton-loader v-if="loadingEvents && !events.length" type="list-item-two-line@3" />
      <v-alert v-else-if="eventsFailed" type="warning" variant="tonal" density="compact">
        {{ t('dropship_journey_failed') }}
        <v-btn size="small" variant="text" @click="loadEvents">{{ t('dropship_retry_short') }}</v-btn>
      </v-alert>
      <p v-else-if="!events.length" class="text-body-2 text-medium-emphasis mb-0">{{ t('dropship_journey_empty') }}</p>
      <ol v-else class="shipment-journey">
        <li v-for="(event, index) in events" :key="event.id || index" class="shipment-journey__item" :class="{ 'is-latest': index === 0 }">
          <span class="shipment-journey__dot" :class="`bg-${toneColor(phaseInfo(catalog, event.phase)?.tone)}`">
            <v-icon size="14">{{ phaseInfo(catalog, event.phase)?.icon || 'mdi-circle-small' }}</v-icon>
          </span>
          <div class="min-w-0">
            <div class="font-weight-medium">{{ event.label || event.code }}</div>
            <div v-if="event.description && event.description !== event.label" class="text-body-2 text-medium-emphasis">{{ event.description }}</div>
            <div class="text-caption text-medium-emphasis">{{ formatTime(event.at, lang) }}<template v-if="sourceLabel(event.source)"> · {{ sourceLabel(event.source) }}</template></div>
          </div>
        </li>
      </ol>
    </section>

    <section v-for="group in detailGroups" :key="group.key" class="shipment-detail__section">
      <h3 class="shipment-detail__heading">{{ groupTitle(group.key) }}</h3>
      <dl class="shipment-detail__grid">
        <template v-for="line in group.lines" :key="line.key">
          <dt>{{ line.label }}</dt>
          <dd>
            <a v-if="line.href" :href="line.href" target="_blank" rel="noopener noreferrer">{{ line.value }}</a>
            <template v-else>{{ line.value }}</template>
          </dd>
        </template>
      </dl>
    </section>

    <section class="shipment-detail__section">
      <h3 class="shipment-detail__heading">{{ t('dropship_accounting_section') }}</h3>
      <dl class="shipment-detail__grid">
        <template v-for="line in accountingLines" :key="line.label">
          <dt>{{ line.label }}</dt>
          <dd :class="{ 'font-monospace': line.mono }">{{ line.value }}</dd>
        </template>
      </dl>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import CarrierLogo from '../CarrierLogo.vue'
import ShipmentTrack from './ShipmentTrack.vue'
import {
  brandOf, formatMoney, formatTime, groupDetails, localized, phaseInfo, shipmentCode, toneColor,
  type Shipment, type ShipmentEvent, type ShippingCatalog,
} from './shipping'

const props = defineProps<{ shipment: Shipment; catalog: ShippingCatalog; baseUrl: string }>()
const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const lang = computed(() => String(locale.value))

const phase = computed(() => phaseInfo(props.catalog, props.shipment.phase))
const brand = computed(() => brandOf(props.catalog, props.shipment.carrier_key || props.shipment.provider))
const heroColor = computed(() => props.shipment.state === 'rejected' ? 'error' : toneColor(phase.value?.tone))
const phaseText = computed(() => props.shipment.state === 'created' && phase.value
  ? localized(phase.value, locale.value)
  : statusLabel(props.shipment.state))
const updated = computed(() => formatTime(props.shipment.status_at || props.shipment.updated_at, locale.value))
const trackingURL = computed(() => /^https:\/\//.test(props.shipment.tracking_url || '') ? props.shipment.tracking_url : '')
const detailGroups = computed(() => groupDetails(props.catalog, props.shipment.details, locale.value))

const accountingLines = computed(() => {
  const s = props.shipment
  const lines: { label: string; value: string; mono?: boolean }[] = [
    { label: t('dropship_client_ref'), value: s.client_ref, mono: true },
    { label: t('dropship_customer_code'), value: s.customer_code || t('dropship_status_awaiting_identity') },
    { label: s.origin === 'carrier' ? t('dropship_carrier_reference') : t('dropship_order_ref'), value: (s.origin === 'carrier' ? s.carrier_reference : s.order_reference) || '' },
    { label: t('dropship_fee'), value: formatMoney(s.carrier_fee, locale.value) },
    { label: t('dropship_debt'), value: s.debt_state ? statusLabel(s.debt_state) : '' },
    { label: t('dropship_debt_amount'), value: s.debt_amount ? formatMoney(s.debt_amount, locale.value) : '' },
    { label: t('dropship_notice'), value: s.tracking_notice ? statusLabel(s.tracking_notice) : '' },
    { label: t('dropship_expense_ref'), value: s.expense_ref || '', mono: true },
    { label: t('dropship_receipt_ref'), value: s.receipt_ref || '', mono: true },
    { label: t('dropship_payment_ref'), value: s.payment_ref || '', mono: true },
  ]
  return lines.filter(line => line.value && line.value !== '—' || line.label === t('dropship_fee'))
})

const events = ref<ShipmentEvent[]>([])
const loadingEvents = ref(false)
const eventsFailed = ref(false)
let request = 0

async function loadEvents() {
  const id = props.shipment.id
  const current = ++request
  loadingEvents.value = true
  eventsFailed.value = false
  try {
    const { data } = await api.get(`${props.baseUrl}/shipments/${id}/events`)
    if (current === request) events.value = Array.isArray(data?.events) ? data.events : []
  } catch {
    if (current === request) eventsFailed.value = true
  } finally {
    if (current === request) loadingEvents.value = false
  }
}

// Reload when another shipment opens or a webhook moved this one.
watch(() => [props.shipment.id, props.shipment.status_at, props.shipment.carrier_status], ([id], previous) => {
  if (!previous || previous[0] !== id) events.value = []
  void loadEvents()
}, { immediate: true })

function statusLabel(state: string) {
  const key = 'dropship_status_' + state
  const value = t(key)
  return value === key ? state : value
}

function groupTitle(key: string) {
  const name = 'dropship_detail_group_' + key
  const value = t(name)
  return value === name ? t('dropship_detail_group_other') : value
}

function sourceLabel(source: string) {
  const key = 'dropship_event_source_' + source
  const value = t(key)
  return value === key ? '' : value
}

async function copy(value: string) {
  await navigator.clipboard?.writeText(value)
}
</script>

<style scoped>
.shipment-detail {
  display: flex;
  flex-direction: column;
  min-height: 100%;
}

.shipment-detail__hero {
  padding: 20px 20px 18px;
}

.shipment-detail__icon {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.22);
  flex-shrink: 0;
}

.shipment-detail__muted {
  opacity: 0.85;
}

.shipment-detail__section {
  padding: 16px 20px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}

.shipment-detail__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.shipment-detail__heading {
  margin-bottom: 10px;
  font-size: 0.8rem;
  font-weight: 700;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.shipment-detail__code {
  overflow-wrap: anywhere;
}

.shipment-detail__carrier {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.shipment-detail__carrier-name {
  flex: 1 1 180px;
  min-width: 0;
}

.shipment-detail__grid {
  display: grid;
  grid-template-columns: minmax(120px, 40%) minmax(0, 1fr);
  gap: 6px 12px;
  margin: 0;
}

.shipment-detail__grid dt {
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.85rem;
}

.shipment-detail__grid dd {
  margin: 0;
  font-size: 0.9rem;
  overflow-wrap: anywhere;
}

.shipment-journey {
  margin: 0;
  padding: 0;
  list-style: none;
}

.shipment-journey__item {
  position: relative;
  display: grid;
  grid-template-columns: 24px minmax(0, 1fr);
  gap: 12px;
  padding-bottom: 16px;
}

.shipment-journey__item:not(:last-child)::before {
  position: absolute;
  top: 24px;
  bottom: 0;
  left: 11px;
  width: 2px;
  background: rgba(var(--v-theme-on-surface), 0.12);
  content: '';
}

.shipment-journey__dot {
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: 50%;
  opacity: 0.55;
}

.is-latest .shipment-journey__dot {
  opacity: 1;
  box-shadow: 0 0 0 4px rgba(var(--v-theme-primary), 0.15);
}

.min-w-0 {
  min-width: 0;
}
</style>
