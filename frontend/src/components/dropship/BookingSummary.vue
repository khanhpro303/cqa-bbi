<template>
  <aside class="booking-summary" :aria-labelledby="headingId" data-testid="booking-summary">
    <header class="booking-summary__head">
      <div class="booking-summary__title">
        <h2 :id="headingId" class="booking-summary__eyebrow">{{ t('dropship_summary_title') }}</h2>
        <div class="booking-summary__provider">
          <CarrierLogo v-if="provider" :provider="provider" :brand="brandOf(catalog, provider)" />
          <span class="text-truncate">{{ providerName || '—' }}</span>
          <v-chip v-if="sandbox" size="x-small" color="warning" variant="tonal" prepend-icon="mdi-flask-outline">
            {{ t('dropship_environment_sandbox') }}
          </v-chip>
        </div>
      </div>
      <ParcelCube ref="cube" icon="mdi-package-variant-closed" :tone="ready ? 'success' : 'grey'" :size="44" :still="!ready" />
    </header>

    <div class="booking-summary__progress">
      <div class="booking-summary__progress-text">
        <span>{{ t('dropship_summary_progress', { done: doneCount, total: steps.length }) }}</span>
        <span class="booking-summary__percent">{{ percent }}%</span>
      </div>
      <div
        class="booking-summary__bar"
        role="progressbar"
        :aria-valuenow="doneCount"
        aria-valuemin="0"
        :aria-valuemax="steps.length"
        :aria-label="t('dropship_summary_title')"
      >
        <span :style="{ width: `${percent}%` }" />
      </div>
      <div v-if="missing.length" class="booking-summary__missing">
        <span class="booking-summary__missing-label">{{ t('dropship_summary_missing') }}</span>
        <button v-for="step in missing" :key="step.id" type="button" class="booking-summary__jump" @click="jump(step.id)">
          <span class="booking-summary__jump-number">{{ step.number }}</span>{{ step.title }}
        </button>
      </div>
      <div v-else-if="steps.length" class="booking-summary__ready">
        <v-icon size="16">mdi-check-circle</v-icon>{{ t('dropship_summary_ready') }}
      </div>
    </div>

    <div class="booking-summary__route" :title="`${from || '—'} → ${to || '—'}`">
      <span class="booking-summary__end">
        <v-icon size="15" color="info">mdi-storefront-outline</v-icon>
        <span class="text-truncate">{{ from || '—' }}</span>
      </span>
      <span class="booking-summary__lane" aria-hidden="true"><v-icon size="14">mdi-chevron-right</v-icon></span>
      <span class="booking-summary__end booking-summary__end--to">
        <v-icon size="15" color="primary">mdi-map-marker</v-icon>
        <span class="text-truncate">{{ to || '—' }}</span>
      </span>
    </div>

    <dl class="booking-summary__facts">
      <div v-for="fact in facts" :key="fact.label" class="booking-summary__fact">
        <dt><v-icon size="16">{{ fact.icon }}</v-icon>{{ fact.label }}</dt>
        <dd :class="{ 'is-empty': !fact.value }">{{ fact.value || '—' }}</dd>
      </div>
    </dl>

    <div v-if="quote" class="booking-summary__quote">
      <CarrierLogo :provider="quote.carrier" :brand="brandOf(catalog, quote.carrier)" />
      <div class="booking-summary__quote-body">
        <div class="font-weight-bold text-truncate">
          {{ brandOf(catalog, quote.carrier)?.name || quote.carrier_name }}<span v-if="quote.service" class="text-medium-emphasis"> · {{ quote.service }}</span>
        </div>
        <div v-if="quote.expected" class="text-caption text-medium-emphasis">{{ quote.expected }}</div>
      </div>
      <div class="booking-summary__fee">
        <span class="text-caption text-medium-emphasis">{{ t('dropship_summary_fee') }}</span>
        <strong>{{ formatMoney(quote.fee, lang) }}</strong>
      </div>
    </div>
    <div v-else-if="quotePending" class="booking-summary__quote booking-summary__quote--pending">
      <v-icon size="18">mdi-cash-multiple</v-icon>
      <span>{{ t('dropship_summary_quote_pending') }}</span>
    </div>

    <div v-if="$slots.footer" class="booking-summary__footer"><slot name="footer" /></div>
  </aside>
</template>

<script setup lang="ts">
import { computed, useId, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import CarrierLogo from '../CarrierLogo.vue'
import ParcelCube from './ParcelCube.vue'
import { brandOf, formatMoney, type ShippingCatalog, type ShippingQuote } from './shipping'

export interface SummaryFact {
  icon: string
  label: string
  value: string
}

// The order as it stands, beside the form: where it goes, what it carries,
// the price picked and which steps still miss something. It only shows what
// the page passes; the form keeps every rule and the submit.
const props = defineProps<{
  catalog: ShippingCatalog
  provider: string
  providerName: string
  sandbox?: boolean
  from: string
  to: string
  facts: SummaryFact[]
  // Each step's section id, so a missing one is one click away.
  steps: { id: string; title: string; done: boolean }[]
  quote?: ShippingQuote
  quotePending?: boolean
}>()
const { t, locale } = useI18n()
const lang = computed(() => String(locale.value))
const cube = useTemplateRef<InstanceType<typeof ParcelCube>>('cube')
defineExpose({ parcel: () => cube.value?.$el as HTMLElement | undefined })
const headingId = `booking-summary-${useId()}`

const doneCount = computed(() => props.steps.filter(step => step.done).length)
const percent = computed(() => props.steps.length ? Math.round(doneCount.value / props.steps.length * 100) : 0)
const ready = computed(() => props.steps.length > 0 && doneCount.value === props.steps.length)
const missing = computed(() => props.steps.map((step, index) => ({ ...step, number: index + 1 })).filter(step => !step.done))

function jump(id: string) {
  const section = document.getElementById(id)
  if (!section) return
  const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
  section.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'start' })
  // The first field that takes input, else the section itself (it has
  // tabindex -1), so focus never stays behind on this panel.
  const target = section.querySelector<HTMLElement>('input:not([disabled]), textarea:not([disabled]), button:not([disabled])') || section
  target.focus({ preventScroll: true })
}
</script>

<style scoped>
.booking-summary {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 14px;
  padding: 16px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 16px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 10px 28px rgba(15, 23, 42, 0.06);
}

.booking-summary__head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.booking-summary__title {
  flex: 1 1 auto;
  min-width: 0;
}

.booking-summary__eyebrow {
  margin: 0 0 4px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.72rem;
  font-weight: 700;
  letter-spacing: 0.06em;
  text-transform: uppercase;
}

.booking-summary__provider {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  font-size: 1.05rem;
  font-weight: 800;
}

.booking-summary__progress {
  display: grid;
  gap: 8px;
}

.booking-summary__progress-text {
  display: flex;
  justify-content: space-between;
  color: rgba(var(--v-theme-on-surface), 0.7);
  font-size: 0.8rem;
  font-weight: 600;
}

.booking-summary__percent {
  font-variant-numeric: tabular-nums;
}

.booking-summary__bar {
  overflow: hidden;
  height: 6px;
  border-radius: 999px;
  background: rgba(var(--v-theme-on-surface), 0.08);
}

.booking-summary__bar > span {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: rgb(var(--v-theme-success));
  transition: width 0.3s ease;
}

.booking-summary__missing {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.booking-summary__missing-label {
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.78rem;
  font-weight: 600;
}

.booking-summary__jump {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 10px 3px 4px;
  border: 1px solid rgba(var(--v-theme-warning), 0.45);
  border-radius: 999px;
  background: rgba(var(--v-theme-warning), 0.08);
  color: rgb(var(--v-theme-on-surface));
  font-size: 0.78rem;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.booking-summary__jump:hover {
  background: rgba(var(--v-theme-warning), 0.16);
}

.booking-summary__jump:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.booking-summary__jump-number {
  display: grid;
  place-items: center;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: rgba(var(--v-theme-warning), 0.22);
  font-size: 0.7rem;
  font-weight: 800;
}

.booking-summary__ready {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 0.82rem;
  font-weight: 600;
}

.booking-summary__ready .v-icon {
  color: rgb(var(--v-theme-success));
}

/* The same route strip as a shipment card: pickup, a dashed lane, drop-off. */
.booking-summary__route {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(32px, 0.5fr) minmax(0, 1fr);
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.035);
  font-size: 0.82rem;
  font-weight: 600;
}

.booking-summary__end {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.booking-summary__end--to {
  justify-content: flex-end;
}

.booking-summary__lane {
  display: grid;
  place-items: center;
  height: 18px;
  background: repeating-linear-gradient(90deg, rgba(var(--v-theme-on-surface), 0.22) 0 5px, transparent 5px 9px) center / 100% 2px no-repeat;
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.booking-summary__lane .v-icon {
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
}

.booking-summary__facts {
  display: grid;
  gap: 8px;
  margin: 0;
}

.booking-summary__fact {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: baseline;
  gap: 8px;
  font-size: 0.84rem;
}

.booking-summary__fact dt {
  display: flex;
  align-items: center;
  gap: 6px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  white-space: nowrap;
}

.booking-summary__fact dd {
  overflow-wrap: anywhere;
  font-weight: 600;
  text-align: right;
}

.booking-summary__fact dd.is-empty {
  color: rgba(var(--v-theme-on-surface), 0.38);
  font-weight: 400;
}

.booking-summary__quote {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid rgba(var(--v-theme-primary), 0.35);
  border-radius: 12px;
  background: rgba(var(--v-theme-primary), 0.05);
}

.booking-summary__quote--pending {
  border-style: dashed;
  border-color: rgba(var(--v-theme-on-surface), 0.2);
  background: transparent;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.84rem;
}

.booking-summary__quote-body {
  flex: 1 1 auto;
  min-width: 0;
}

.booking-summary__fee {
  display: grid;
  justify-items: end;
  line-height: 1.2;
}

.booking-summary__fee strong {
  font-size: 1.15rem;
  font-weight: 800;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.booking-summary__footer {
  display: grid;
  gap: 10px;
  padding-top: 14px;
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}

@media (prefers-reduced-motion: reduce) {
  .booking-summary__bar > span,
  .booking-summary__jump {
    transition: none;
  }
}
</style>
