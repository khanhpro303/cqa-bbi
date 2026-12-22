<template>
  <article
    class="share-card"
    :class="`share-card--${tone}`"
    data-capture="shipment-share-card"
    :data-shipment="trackingNumber(shipment)"
    :data-ready="ready ? 'true' : 'false'"
    :aria-label="t('dropship_share_title')"
  >
    <header class="share-card__hero">
      <ParcelCube :icon="phase?.icon || 'mdi-package-variant'" :tone="tone" :size="46" still />
      <div class="share-card__headline">
        <div class="share-card__phase">{{ phaseText }}</div>
        <div v-if="statusText && statusText !== phaseText" class="share-card__status">{{ statusText }}</div>
        <div v-if="updated" class="share-card__updated">{{ t('dropship_updated_at', { time: updated }) }}</div>
      </div>
    </header>

    <div v-if="shipment.sandbox" class="share-card__sandbox">{{ t('dropship_share_sandbox') }}</div>

    <section class="share-card__carrier">
      <CarrierLogo :provider="shipment.carrier_key || shipment.provider" :brand="brand" />
      <div class="min-w-0">
        <div class="share-card__code">{{ trackingNumber(shipment) }}</div>
        <div class="share-card__muted">{{ carrierText }}</div>
      </div>
      <div v-if="expected" class="share-card__eta">
        <span>{{ t('dropship_share_expected') }}</span>
        <strong>{{ expected }}</strong>
      </div>
    </section>

    <ShipmentMap
      v-if="hasRoute"
      class="share-card__map"
      :catalog="catalog"
      :shipments="[shipment]"
      :events="events"
      :interactive="false"
      :animated="false"
      :legend="false"
      single
      @ready="mapReady = true"
    />

    <ShipmentTrack :catalog="catalog" :phase="shipment.phase" :events="events" :locale="lang" labels class="share-card__track" />

    <dl v-if="facts.length" class="share-card__facts">
      <template v-for="line in facts" :key="line.key">
        <dt>{{ line.label }}</dt>
        <dd>{{ line.value }}</dd>
      </template>
    </dl>

    <section v-if="latest.length" class="share-card__journey">
      <h3>{{ t('dropship_share_latest') }}</h3>
      <ol>
        <li v-for="(event, index) in latest" :key="event.id || index" :class="{ 'is-latest': index === 0 }">
          <span class="share-card__journey-dot" />
          <span class="share-card__journey-text">{{ event.label || event.code }}</span>
          <time>{{ formatTime(event.at, lang) }}</time>
        </li>
      </ol>
    </section>

    <footer class="share-card__footer">
      <span v-if="trackingURL" class="share-card__link">{{ t('dropship_share_track_at', { url: trackingHost }) }}</span>
      <span class="share-card__estimated">{{ hasRoute ? t('dropship_map_estimated') : '' }}</span>
    </footer>
  </article>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CarrierLogo from '../CarrierLogo.vue'
import ParcelCube from './ParcelCube.vue'
import ShipmentMap from './ShipmentMap.vue'
import ShipmentTrack from './ShipmentTrack.vue'
import {
  brandOf, customerDetails, formatTime, groupDetails, localized, phaseInfo, shipmentTone, trackingNumber,
  type Shipment, type ShipmentEvent, type ShippingCatalog,
} from './shipping'

// What a customer may see of a shipment, laid out as one still picture: the
// status, the route, the journey and the catalog fields not kept for staff.
// No fee, debt, customer code or CQA reference is on it. The root's
// data-capture names it for a person or an AI that screenshots it, and
// data-ready turns "true" once the timeline and the map are done (drawn,
// or failed and said so).
const props = defineProps<{
  shipment: Shipment
  catalog: ShippingCatalog
  events: ShipmentEvent[]
  // The timeline request finished (it may have failed: the card still works).
  eventsLoaded: boolean
}>()
// ready: the card is complete (see data-ready), so a picture of it may be taken.
const emit = defineEmits<{ ready: [boolean] }>()
const { t, locale } = useI18n()
const lang = computed(() => String(locale.value))

const phase = computed(() => phaseInfo(props.catalog, props.shipment.phase))
const tone = computed(() => shipmentTone(props.catalog, props.shipment))
const brand = computed(() => brandOf(props.catalog, props.shipment.carrier_key || props.shipment.provider))
const carrierText = computed(() => props.shipment.carrier_name || brand.value?.name || props.shipment.provider)
const phaseText = computed(() => props.shipment.state === 'created' && phase.value
  ? localized(phase.value, locale.value)
  : statusLabel(props.shipment.state))
const statusText = computed(() => props.shipment.status_label || '')
const updated = computed(() => formatTime(props.shipment.status_at || props.shipment.updated_at, locale.value))
const hasRoute = computed(() => !!(props.shipment.route?.from || props.shipment.route?.to))
const open = computed(() => customerDetails(props.catalog, props.shipment.details))
const expected = computed(() => phase.value?.terminal ? '' : String(open.value.expected ?? '').trim())
const trackingURL = computed(() => /^https:\/\//.test(props.shipment.tracking_url || '') ? props.shipment.tracking_url || '' : '')
const trackingHost = computed(() => {
  try {
    const url = new URL(trackingURL.value)
    return url.host + url.pathname.replace(/\/$/, '') + url.search
  } catch {
    return ''
  }
})
// The card shows the route and parcel fields; codes and the carrier's
// message are on the card already or belong to staff.
const shown = new Set(['route', 'parcel'])
const facts = computed(() => groupDetails(props.catalog, open.value, locale.value)
  .filter(group => shown.has(group.key))
  .flatMap(group => group.lines)
  .filter(line => line.key !== 'expected')
  .slice(0, 8))
const latest = computed(() => props.events.slice(0, 4))

const mapReady = ref(false)
watch(() => props.shipment.id, () => { mapReady.value = false })
const ready = computed(() => props.eventsLoaded && (mapReady.value || !hasRoute.value))
watch(ready, value => emit('ready', value), { immediate: true })

function statusLabel(state: string) {
  const key = 'dropship_status_' + state
  const value = t(key)
  return value === key ? state : value
}
</script>

<style scoped>
.share-card {
  --tone: rgb(var(--v-theme-info));
  width: min(600px, 100%);
  overflow: hidden;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 22px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 18px 40px rgba(15, 23, 42, 0.12);
  color: rgb(var(--v-theme-on-surface));
}

.share-card--primary { --tone: rgb(var(--v-theme-primary)); }
.share-card--success { --tone: rgb(var(--v-theme-success)); }
.share-card--warning { --tone: rgb(var(--v-theme-warning)); }
.share-card--error { --tone: rgb(var(--v-theme-error)); }
.share-card--grey { --tone: #667085; }

/* Icons are drawn by the icon font on ::before; naming the font on the icon
   itself lets the picture export find and embed it. */
.share-card :deep(.mdi) {
  font-family: 'Material Design Icons';
}

/* A captured picture is still: nothing on the card animates. */
.share-card :deep(*),
.share-card :deep(*::before),
.share-card :deep(*::after) {
  animation: none !important;
  transition: none !important;
}

.share-card__hero {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 14px 22px 14px 12px;
  background:
    radial-gradient(120% 140% at 0% 0%, rgba(255, 255, 255, 0.28), transparent 55%),
    repeating-linear-gradient(-55deg, rgba(255, 255, 255, 0.07) 0 14px, transparent 14px 28px),
    var(--tone);
  color: #fff;
}

.share-card__headline {
  min-width: 0;
}

.share-card__phase {
  font-size: 1.35rem;
  font-weight: 800;
  line-height: 1.2;
  letter-spacing: -0.01em;
}

.share-card__status {
  margin-top: 2px;
  font-size: 0.95rem;
  opacity: 0.95;
}

.share-card__updated {
  margin-top: 2px;
  font-size: 0.78rem;
  opacity: 0.85;
}

.share-card__sandbox {
  padding: 6px 22px;
  background: rgba(var(--v-theme-warning), 0.16);
  color: rgb(var(--v-theme-warning));
  font-size: 0.8rem;
  font-weight: 700;
  text-align: center;
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.share-card__carrier {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px 22px 12px;
}

.share-card__code {
  font-size: 1.15rem;
  font-weight: 800;
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.02em;
  overflow-wrap: anywhere;
}

.share-card__muted {
  color: rgba(var(--v-theme-on-surface), 0.62);
  font-size: 0.85rem;
}

.share-card__eta {
  display: grid;
  margin-left: auto;
  padding: 6px 12px;
  border-radius: 12px;
  background: rgba(var(--v-theme-primary), 0.08);
  text-align: right;
}

.share-card__eta span {
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.72rem;
}

.share-card__eta strong {
  font-size: 0.9rem;
}

.share-card__map {
  height: 210px;
  margin: 0 22px;
  border-radius: 16px;
}

.share-card__track {
  margin: 18px 18px 6px;
}

.share-card__facts {
  display: grid;
  grid-template-columns: minmax(110px, 34%) minmax(0, 1fr);
  gap: 6px 14px;
  margin: 14px 22px 0;
  padding: 12px 14px;
  border-radius: 14px;
  background: rgba(var(--v-theme-on-surface), 0.035);
  font-size: 0.88rem;
}

.share-card__facts dt {
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.share-card__facts dd {
  margin: 0;
  font-weight: 600;
  overflow-wrap: anywhere;
}

.share-card__journey {
  margin: 14px 22px 0;
}

.share-card__journey h3 {
  margin: 0 0 8px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.75rem;
  font-weight: 800;
  letter-spacing: 0.05em;
  text-transform: uppercase;
}

.share-card__journey ol {
  margin: 0;
  padding: 0;
  list-style: none;
}

.share-card__journey li {
  position: relative;
  display: grid;
  grid-template-columns: 14px minmax(0, 1fr) auto;
  align-items: baseline;
  gap: 10px;
  padding: 4px 0;
  font-size: 0.86rem;
}

.share-card__journey li:not(:last-child)::before {
  position: absolute;
  top: 16px;
  bottom: -8px;
  left: 5px;
  width: 2px;
  background: rgba(var(--v-theme-on-surface), 0.12);
  content: '';
}

.share-card__journey-dot {
  width: 12px;
  height: 12px;
  border: 2px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgba(var(--v-theme-on-surface), 0.25);
  box-shadow: 0 0 0 1px rgba(var(--v-theme-on-surface), 0.15);
}

.share-card__journey li.is-latest .share-card__journey-dot {
  background: var(--tone);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--tone) 25%, transparent);
}

.share-card__journey li.is-latest .share-card__journey-text {
  font-weight: 700;
}

.share-card__journey time {
  color: rgba(var(--v-theme-on-surface), 0.55);
  font-size: 0.78rem;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.share-card__footer {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px 12px;
  margin-top: 16px;
  padding: 10px 22px 14px;
  border-top: 1px dashed rgba(var(--v-theme-on-surface), 0.14);
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.76rem;
}

.share-card__link {
  font-weight: 600;
  overflow-wrap: anywhere;
}

.min-w-0 {
  min-width: 0;
}

@media (max-width: 480px) {
  .share-card__carrier {
    flex-wrap: wrap;
  }

  .share-card__eta {
    margin-left: 0;
    text-align: left;
  }
}
</style>
