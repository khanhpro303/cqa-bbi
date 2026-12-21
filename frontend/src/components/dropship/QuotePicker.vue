<template>
  <div class="quote-picker" role="radiogroup" :aria-label="t('dropship_quotes_title')">
    <button
      v-for="(quote, index) in quotes"
      :key="quote.id"
      type="button"
      role="radio"
      class="quote"
      :class="{ 'quote--picked': quote.id === modelValue }"
      :aria-checked="quote.id === modelValue"
      :disabled="disabled"
      @click="emit('update:modelValue', quote.id)"
    >
      <CarrierLogo :provider="quote.carrier" :brand="brandOf(catalog, quote.carrier)" />
      <span class="quote__body">
        <span class="quote__name">
          {{ brandOf(catalog, quote.carrier)?.name || quote.carrier_name }}
          <span v-if="quote.service" class="text-medium-emphasis"> · {{ quote.service }}</span>
        </span>
        <span class="quote__meta">
          <span v-if="quote.expected">{{ quote.expected }}</span>
          <span v-if="quote.success_rate != null">{{ t('dropship_quote_success', { rate: quote.success_rate }) }}</span>
          <v-chip v-if="index === 0" size="x-small" color="success" variant="tonal">{{ t('dropship_quote_cheapest') }}</v-chip>
          <v-chip v-if="quote.own_account" size="x-small" variant="tonal">{{ t('dropship_quote_own_account') }}</v-chip>
        </span>
      </span>
      <span class="quote__fee">{{ money(quote.fee) }}</span>
      <v-icon class="quote__check" :color="quote.id === modelValue ? 'primary' : undefined">
        {{ quote.id === modelValue ? 'mdi-radiobox-marked' : 'mdi-radiobox-blank' }}
      </v-icon>
    </button>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import CarrierLogo from '../CarrierLogo.vue'
import { brandOf, type ShippingCatalog, type ShippingQuote } from './shipping'

// One row per carrier service on the route, cheapest first, like the
// carrier choice of a delivery app. Picking a row picks its quote.
defineProps<{ quotes: ShippingQuote[]; modelValue: string; catalog: ShippingCatalog; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t, locale } = useI18n()

function money(amount: number) {
  return new Intl.NumberFormat(locale.value.startsWith('en') ? 'en-US' : 'vi-VN', { style: 'currency', currency: 'VND', maximumFractionDigits: 0 }).format(amount)
}
</script>

<style scoped>
.quote-picker {
  display: grid;
  gap: 8px;
}

.quote {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  padding: 10px 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  text-align: left;
  cursor: pointer;
  transition: border-color 0.15s ease, box-shadow 0.15s ease, background-color 0.15s ease;
}

.quote:hover:not(:disabled) {
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 0 6px 18px rgba(15, 23, 42, 0.08);
}

.quote:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.quote--picked {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.05);
  box-shadow: 0 0 0 1px rgb(var(--v-theme-primary));
}

.quote:disabled {
  cursor: default;
  opacity: 0.7;
}

.quote__body {
  display: grid;
  flex: 1 1 auto;
  min-width: 0;
  gap: 2px;
}

.quote__name {
  font-weight: 600;
}

.quote__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.64);
}

.quote__fee {
  font-weight: 800;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.quote--picked .quote__fee {
  color: rgb(var(--v-theme-primary));
}

@media (prefers-reduced-motion: reduce) {
  .quote {
    transition: none;
  }
}

.quote__check {
  flex: 0 0 auto;
}
</style>
