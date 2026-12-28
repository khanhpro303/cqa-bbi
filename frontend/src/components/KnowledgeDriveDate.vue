<!-- When a note was edited, as a small calendar leaf with the time beside it: always one line. -->
<template>
  <time v-if="date" class="stamp" :datetime="value" :title="full">
    <span class="leaf" aria-hidden="true"><small>{{ $t('kd_month', { month: date.getMonth() + 1 }) }}</small><b>{{ date.getDate() }}</b></span>
    <span class="beside" aria-hidden="true">{{ beside }}</span>
    <span class="d-sr-only">{{ full }}</span>
  </time>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ value?: string; label: string }>()

const date = computed(() => {
  const parsed = props.value ? new Date(props.value) : null
  return parsed && !Number.isNaN(parsed.getTime()) ? parsed : null
})
const full = computed(() => `${props.label}: ${date.value?.toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })}`)
// The leaf has no room for a year, so another year takes the place of the time.
const beside = computed(() => {
  if (!date.value) return ''
  const year = date.value.getFullYear()
  return year === new Date().getFullYear() ? date.value.toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit' }) : String(year)
})
</script>

<style scoped>
.stamp { display: inline-flex; align-items: center; gap: 8px; white-space: nowrap; }
.leaf {
  display: grid; flex: none; width: 34px; overflow: hidden; border: 1px solid var(--cqa-line); border-radius: 9px;
  background: rgb(var(--v-theme-surface)); text-align: center; font-variant-numeric: tabular-nums;
}
.leaf small {
  padding: 2px 0 1px; background: rgba(var(--v-theme-primary), .12); font-size: .625rem; font-weight: 650; line-height: 1.2;
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 78%, rgb(var(--v-theme-on-surface)));
}
.leaf b { padding: 1px 0 2px; font-size: .875rem; font-weight: 700; line-height: 1.3; }
.beside { min-width: 5ch; color: var(--cqa-muted); font-size: .8125rem; font-variant-numeric: tabular-nums; }
</style>
