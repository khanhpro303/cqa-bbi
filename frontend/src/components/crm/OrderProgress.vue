<script setup lang="ts">
/** Where an order stands in Cloudify, as steps that fill up. A status without a place in the line only shows its name. */
import { computed } from 'vue'

const props = defineProps<{ status?: string; label: string }>()

/** TRANG_THAI codes in the order they happen; see statusNames in backend/cloudifyorders/order.go. */
const line = ['0', '1', '4', '5', '2']
const cancelled = '3'

const reached = computed(() => line.indexOf(props.status ?? ''))
const look = computed(() => props.status === cancelled ? 'is-cancelled' : reached.value === line.length - 1 ? 'is-done' : '')
</script>

<template>
  <span class="order-progress" :class="look">
    <span class="label">{{ label }}</span>
    <span v-if="reached >= 0" class="steps" aria-hidden="true">
      <span v-for="(step, index) in line" :key="step" :class="{ 'is-past': index < reached, 'is-now': index === reached }" :style="{ '--step': index }" />
    </span>
    <span v-else-if="status === cancelled" class="steps" aria-hidden="true"><span class="is-past" /></span>
  </span>
</template>

<style scoped>
.order-progress { --tone: var(--v-theme-info); display: grid; gap: 6px; min-width: 0; }
.is-done { --tone: var(--v-theme-success); }
.is-cancelled { --tone: var(--v-theme-error); }
.label { font-size: .8125rem; font-weight: 600; line-height: 1.35; overflow-wrap: anywhere; color: color-mix(in srgb, rgb(var(--tone)) 58%, rgb(var(--v-theme-on-surface))); }
.steps { display: flex; gap: 3px; max-width: 150px; }
.steps > span { position: relative; flex: 1; height: 5px; overflow: hidden; border-radius: 3px; background: rgba(var(--v-theme-on-surface), .1); }
.steps > .is-past::after, .steps > .is-now::after {
  content: ''; position: absolute; inset: 0; border-radius: inherit; background: rgb(var(--tone));
  transform-origin: 0 50%; animation: step-in .3s cubic-bezier(.2, .8, .2, 1) backwards; animation-delay: calc(var(--step, 0) * 70ms);
}
@keyframes step-in { from { transform: scaleX(0); } }
@media (prefers-reduced-motion: reduce) { .steps > span::after { animation: none !important; } }
</style>
