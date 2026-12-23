<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import ProvinceShape from '../geo/ProvinceShape.vue'
import { linkStatuses, type ProvinceTally } from './cloudifyCustomers'

// One province told in a glance: on the card over the map and in the panel beside it.
const props = defineProps<{
  code: string
  name: string
  /** Missing for a province without a customer. */
  tally?: ProvinceTally
  /** Customers in every province, to tell this one's share. */
  all: number
}>()
const { t } = useI18n()

const parts = computed(() => linkStatuses.map(look => ({ ...look, count: props.tally?.statuses[look.value] || 0 })))
// With a status filter on, the count is one status: nothing left to break down.
const whole = computed(() => parts.value.reduce((sum, part) => sum + part.count, 0) === props.tally?.count)
const share = computed(() => {
  const percent = 100 * (props.tally?.count || 0) / Math.max(1, props.all)
  return percent && percent < 1 ? '<1' : String(Math.round(percent))
})
</script>

<template>
  <div class="summary">
    <div class="head">
      <ProvinceShape :code="code" :name="name" />
      <div class="title">
        <strong>{{ name || t('crm_cloudify_province_unknown') }}</strong>
        <span v-if="tally?.region">{{ tally.region }}</span>
      </div>
    </div>
    <template v-if="tally?.count">
      <p class="total">
        <b>{{ tally.count.toLocaleString('vi') }}</b> {{ t('crm_cloudify_map_customers') }}
        <span>{{ t('crm_cloudify_map_share', { share, all: all.toLocaleString('vi') }) }}</span>
      </p>
      <div v-if="whole" class="bar" aria-hidden="true">
        <span v-for="part in parts.filter(item => item.count)" :key="part.value" :class="`is-${part.value}`" :style="{ flexGrow: part.count }" />
      </div>
      <ul v-if="whole" class="legend">
        <li v-for="part in parts" :key="part.value" :class="[`is-${part.value}`, { none: !part.count }]">
          <v-icon size="15" aria-hidden="true">{{ part.icon }}</v-icon>
          <span>{{ t(`crm_cloudify_status_${part.value}`) }}</span>
          <b>{{ part.count.toLocaleString('vi') }}</b>
        </li>
      </ul>
    </template>
    <p v-else class="none">{{ t(tally ? 'crm_cloudify_no_match' : 'crm_cloudify_map_none') }}</p>
  </div>
</template>

<style scoped>
.summary { font-size: .8125rem; line-height: 1.45; }
.head { display: flex; align-items: center; gap: 10px; }
.head .province-shape { --shape-size: 44px; }
.title { min-width: 0; }
.title strong { display: block; font-size: .9375rem; font-weight: 650; line-height: 1.35; overflow-wrap: break-word; }
.title span { color: var(--cqa-muted); }
p { margin: 0; }
.total { display: flex; align-items: baseline; gap: 5px; margin-top: 10px; }
.total b { font-size: 1.375rem; font-weight: 700; line-height: 1.2; font-variant-numeric: tabular-nums; }
.total span { margin-inline-start: auto; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.none { color: var(--cqa-muted); }
p.none { margin-top: 10px; }

.is-linked { --tone: var(--v-theme-success); }
.is-pending_qr { --tone: var(--v-theme-warning); }
.bar { display: flex; gap: 2px; height: 6px; margin: 8px 0; }
.bar span { min-width: 4px; flex-basis: 0; border-radius: 3px; background: rgb(var(--tone)); transition: flex-grow .35s cubic-bezier(.2, .8, .2, 1); }
.bar .is-unconfigured { background: rgba(var(--v-theme-on-surface), .22); }
.legend { margin: 0; padding: 0; list-style: none; }
.legend li { display: flex; align-items: center; gap: 7px; padding: 1.5px 0; }
.legend .v-icon { color: color-mix(in srgb, rgb(var(--tone, var(--v-theme-on-surface))) 72%, rgb(var(--v-theme-on-surface))); }
.legend .is-unconfigured .v-icon { color: var(--cqa-muted); }
.legend b { margin-inline-start: auto; font-weight: 600; font-variant-numeric: tabular-nums; }
@media (prefers-reduced-motion: reduce) { .bar span { transition: none; } }
</style>
