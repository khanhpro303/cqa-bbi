<template>
  <div v-if="parts.length" class="debt-bar" :class="{ 'is-tall': tall }" role="img" :aria-label="summary">
    <span
      v-for="part in parts"
      :key="part.key"
      class="debt-part debt-part-fill"
      :class="[`is-${part.key}`, { 'is-faded': active && active !== part.key }]"
      :style="{ flexGrow: part.amount }"
      :title="part.text"
    >
      <span v-if="tall" class="debt-bar-share">{{ percent.format(part.share) }}</span>
    </span>
  </div>
  <span v-else class="text-medium-emphasis">–</span>
</template>

<script setup lang="ts">
/** One debt split by payment date: a tall bar for the report, a thin one for a customer. */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { customerDebtAmount, customerDebtOf, customerDebtParts, type CustomerDebtPart, type CustomerDebtTotals } from '../../utils/customer-debt'
import './debt.css'

const props = defineProps<{
  totals: CustomerDebtTotals
  currency: string
  soonDays: number
  tall?: boolean
  /** The part that stays bright while the others fade. */
  active?: CustomerDebtPart | ''
}>()

const { t, locale } = useI18n()
const percent = computed(() => new Intl.NumberFormat(locale.value, { style: 'percent', maximumFractionDigits: 0 }))
const parts = computed(() => {
  const total = props.totals.total_outstanding
  if (!(total > 0)) return []
  return customerDebtParts.flatMap(({ key, label }) => {
    const amount = customerDebtOf(props.totals, key)
    if (!(amount > 0)) return []
    return [{ key, amount, share: amount / total, text: `${t(label, { days: props.soonDays })}: ${customerDebtAmount(amount, props.currency, locale.value)}` }]
  })
})
const summary = computed(() => parts.value.map(part => part.text).join('; '))
</script>

<style scoped>
.debt-bar { display: flex; gap: 2px; min-width: 0; height: 8px; overflow: hidden; border-radius: 4px; }
.debt-bar > .debt-part { flex: 0 1 0; min-width: 3px; transition: opacity 0.18s ease; }
.debt-bar > .is-faded { opacity: 0.28; }
.debt-bar.is-tall { height: 28px; overflow: visible; }
.debt-bar.is-tall > .debt-part {
  display: flex;
  align-items: center;
  overflow: hidden;
  border-radius: 4px;
  container-type: inline-size;
}
.debt-bar-share { padding-inline-start: 8px; color: var(--part-ink); font-size: 0.75rem; font-weight: 600; white-space: nowrap; }
/* A share that does not fit is not cut off: the groups under the bar name it. */
@container (max-width: 40px) { .debt-bar-share { display: none; } }
@media (prefers-reduced-motion: reduce) { .debt-bar > .debt-part { transition: none; } }
</style>
