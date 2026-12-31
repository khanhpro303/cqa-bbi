<template>
  <!-- A stretch of tool calls in one line; open while they come in -->
  <div class="sw" data-testid="ev-work">
    <button type="button" class="sw-head" :aria-expanded="open" @click="chosen = !open">
      <v-icon size="16" class="sw-icon" :color="summary.errors ? 'error' : undefined">mdi-wrench-outline</v-icon>
      <span class="sw-count">{{ $t(live ? 'as_tools_using' : 'as_tools_used', { n: summary.tools }) }}</span>
      <span class="sw-names">{{ summary.names }}</span>
      <span v-if="summary.errors" class="sw-errors cqa-state is-error">{{ $t('as_tool_error_count', { n: summary.errors }) }}</span>
      <span v-if="summary.duration" class="sw-time">{{ summary.duration }}</span>
      <v-icon size="16" class="sw-chevron" :class="{ 'is-open': open }">mdi-chevron-down</v-icon>
    </button>
    <SmoothFold :open="open"><div class="sw-calls"><slot /></div></SmoothFold>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import SmoothFold from './SmoothFold.vue'
import type { SessionEvent } from './types'
import { workSummary, type Translator } from './sessionFormat'

const props = defineProps<{
  events: SessionEvent[]
  tr: Translator
  /** The run is at these calls now. */
  live?: boolean
}>()

const summary = computed(() => workSummary(props.events, props.tr))
/** What the reader chose; until then it is open only while the calls come in. */
const chosen = ref<boolean>()
const open = computed(() => chosen.value ?? !!props.live)
</script>

<style scoped>
.sw { margin-block: 4px; }
.sw-head {
  display: flex;
  align-items: center;
  gap: 8px;
  inline-size: 100%;
  min-block-size: 36px;
  padding: 4px 10px;
  border: 1px solid var(--cqa-line);
  border-radius: 10px;
  background: var(--cqa-tint);
  color: inherit;
  font: inherit;
  font-size: 0.8438rem;
  text-align: start;
  cursor: pointer;
  transition: border-color 0.15s ease;
}
.sw-head:hover { border-color: rgba(var(--v-theme-primary), 0.45); }
.sw-head:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.sw-icon, .sw-chevron { flex: none; color: var(--cqa-muted); }
.sw-count { flex: none; font-weight: 600; }
.sw-names { flex: 1; min-inline-size: 0; overflow: hidden; color: var(--cqa-muted); text-overflow: ellipsis; white-space: nowrap; }
.sw-errors, .sw-time { flex: none; font-size: 0.75rem; }
.sw-errors { font-weight: 600; }
.sw-time { color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.sw-chevron { transition: rotate 0.2s ease; }
.sw-chevron.is-open { rotate: 180deg; }
.sw-calls { margin-inline-start: 7px; padding: 6px 0 4px 12px; border-inline-start: 1px solid var(--cqa-line); }
@media (prefers-reduced-motion: reduce) { .sw-chevron { transition: none; } }
</style>
