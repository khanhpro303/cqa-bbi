<!--
  The sections of a settings dialog: a menu beside the open one, or a row of the
  same buttons above it when the dialog is narrow. The page keeps every section in
  the slot with v-show, so one Save button serves them all. Put it straight inside
  a .cqa-dialog card that has a height of its own.
-->
<template>
  <div class="dialog-sections">
    <div class="ds-body">
      <nav class="ds-nav" :aria-label="label" :style="{ '--at': Math.max(0, sections.findIndex(item => item.key === active)) }">
        <button
          v-for="item in sections"
          :key="item.key"
          type="button"
          :aria-current="active === item.key ? 'true' : undefined"
          :data-testid="`section-${item.key}`"
          @click="active = item.key"
        >
          <v-icon size="20" aria-hidden="true">{{ item.icon }}</v-icon>
          <span class="ds-name">{{ item.title }}</span>
          <small v-if="item.note">{{ item.note }}</small>
          <span v-for="mark in item.marks" :key="mark.label" class="ds-mark" :class="`is-${mark.tone}`" role="img" :aria-label="mark.label" :title="mark.label" />
        </button>
      </nav>
      <div ref="pane" class="ds-pane"><slot /></div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useTemplateRef, watch } from 'vue'

export interface DialogSection {
  key: string
  title: string
  icon: string
  note?: string
  /** What should be seen from outside the section: an error, something to look at, a draft. */
  marks?: { tone: 'error' | 'warning' | 'draft'; label: string }[]
}

defineProps<{ label: string; sections: DialogSection[] }>()
const active = defineModel<string>({ required: true })
const pane = useTemplateRef('pane')

// Each section starts at its top.
function toTop() { if (pane.value) pane.value.scrollTop = 0 }
watch(active, toTop, { flush: 'post' })

/** Puts the cursor in the first field that has an error. */
function focusError() {
  pane.value?.querySelector<HTMLElement>('section:not([style*="display: none"]) .v-input--error :is(input, textarea)')?.focus()
}
defineExpose({ toTop, focusError })
</script>

<style scoped>
.dialog-sections { display: flex; flex: 1; min-height: 0; border-top: 1px solid var(--cqa-line); container: dialog-sections / inline-size; }
.ds-body { display: flex; flex: 1; flex-direction: column; min-width: 0; min-height: 0; }
.ds-nav { display: flex; flex: none; flex-wrap: wrap; gap: 4px; padding: 10px 12px; border-bottom: 1px solid var(--cqa-line); background: var(--cqa-tint); }
.ds-nav button {
  appearance: none;
  position: relative;
  display: flex;
  flex: 1 1 auto;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-height: 40px;
  padding: 8px 10px;
  border: 0;
  border-radius: 10px;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.875rem;
  line-height: 1.3;
  text-align: start;
  cursor: pointer;
  transition: background-color 0.2s ease, color 0.2s ease;
}
.ds-nav button:hover { background: rgba(var(--v-theme-on-surface), 0.05); }
.ds-nav button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.ds-nav button[aria-current] { background: rgba(var(--v-theme-primary), 0.1); color: color-mix(in srgb, rgb(var(--v-theme-primary)) 80%, rgb(var(--v-theme-on-surface))); font-weight: 600; }
.ds-nav button > .v-icon { flex: none; opacity: 0.85; }
.ds-nav small { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 500; font-variant-numeric: tabular-nums; }
.ds-mark { flex: none; width: 8px; height: 8px; border-radius: 50%; }
.ds-mark.is-error { background: rgb(var(--v-theme-error)); }
.ds-mark.is-warning { background: rgb(var(--v-theme-warning)); }
/* A draft is a ring, so it is not taken for a warning. */
.ds-mark.is-draft { border: 2px solid rgb(var(--v-theme-primary)); }
.ds-pane { position: relative; flex: 1; min-width: 0; min-height: 0; padding: 16px 14px 20px; overflow: hidden auto; overscroll-behavior: contain; }
.ds-pane > :deep(section) { max-width: 780px; animation: ds-in 0.24s cubic-bezier(0.2, 0.8, 0.2, 1); }
@keyframes ds-in { from { opacity: 0; translate: 0 8px; } }

/* A phone has no room for the icons as well. */
@container dialog-sections (max-width: 459.98px) {
  .ds-nav button > .v-icon { display: none; }
  /* Four do not fit one line: two by two, not one alone. */
  .ds-nav:has(button:nth-of-type(4)) { display: grid; grid-template-columns: 1fr 1fr; }
}
@container dialog-sections (min-width: 700px) {
  .ds-body { flex-direction: row; }
  .ds-nav { position: relative; flex-flow: column nowrap; gap: 4px; width: 232px; padding: 12px; border-bottom: 0; border-inline-end: 1px solid var(--cqa-line); overflow-y: auto; }
  .ds-nav button { flex: none; justify-content: flex-start; height: 44px; padding: 8px 12px; }
  .ds-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  /* The light behind the open section glides to the next one. */
  .ds-nav::before {
    content: '';
    position: absolute;
    inset: 12px 12px auto;
    height: 44px;
    border-radius: 10px;
    background: rgba(var(--v-theme-primary), 0.1);
    transform: translateY(calc(var(--at) * 48px));
    transition: transform 0.32s cubic-bezier(0.2, 0.8, 0.2, 1);
  }
  .ds-nav button[aria-current] { background: none; }
  .ds-pane { padding: 20px 24px 24px; scrollbar-gutter: stable; }
}
@media (prefers-reduced-motion: reduce) {
  .ds-nav button, .ds-nav::before { transition: none; }
  .ds-pane > :deep(section) { animation: none; }
}
</style>
