<!--
  The body of a settings dialog split into sections: a grouped menu beside the
  open section, or one select above it when the dialog is narrow. It goes inside
  a `.cqa-dialog.is-sectioned` card, which gives it its height and its container
  (styles/surfaces.css); each section in the slot is a `.cqa-section`. The page
  version of the same idea is SectionPage.vue.
-->
<template>
  <div class="section-dialog-body">
    <v-select
      v-model="section"
      class="section-dialog-select"
      :items="items"
      :prepend-inner-icon="icon"
      :menu-props="{ maxHeight: 420 }"
      :label="label"
      density="compact"
      hide-details
      :data-testid="`${testId}-section-select`"
    />
    <nav class="section-dialog-nav" :aria-label="label">
      <template v-for="group in groups" :key="group.title">
        <p>{{ group.title }}</p>
        <button
          v-for="item in group.items"
          :key="item.key"
          type="button"
          :aria-current="section === item.key ? 'true' : undefined"
          :data-testid="`${testId}-section-${item.key}`"
          @click="section = item.key"
        >
          <v-icon size="20" aria-hidden="true">{{ item.icon }}</v-icon>
          <span class="flex-grow-1 min-w-0">{{ item.title }}</span>
          <span v-if="item.mark" class="section-dialog-mark" :class="`is-${item.mark.tone}`" role="img" :aria-label="item.mark.label" :title="item.mark.label" />
          <small v-if="item.note" role="img" :aria-label="item.noteLabel" :title="item.noteLabel">{{ item.note }}</small>
        </button>
      </template>
    </nav>
    <div ref="pane" class="section-dialog-pane"><slot /></div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'

export interface DialogSectionGroup {
  title: string
  items: {
    key: string
    title: string
    icon: string
    // A short count, and the same in words.
    note?: string
    noteLabel?: string
    // A dot: this section holds a draft, or something to fix.
    mark?: { tone: 'warning' | 'error'; label: string }
  }[]
}

const props = defineProps<{
  groups: DialogSectionGroup[]
  /** What the menu is, in words. */
  label: string
  /** Start of the test ids: `<testId>-section-<key>`. */
  testId: string
}>()
/** Key of the open section. */
const section = defineModel<string>({ required: true })

const pane = ref<HTMLElement>()
const items = computed(() => props.groups.flatMap(group => group.items)
  .map(item => ({ title: item.title, value: item.key, props: { prependIcon: item.icon } })))
const icon = computed(() => items.value.find(item => item.value === section.value)?.props.prependIcon)
watch(section, () => { if (pane.value) pane.value.scrollTop = 0 })
</script>

<style scoped>
.section-dialog-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
  border-top: 1px solid var(--cqa-line);
}
.section-dialog-select { flex: none; padding: 14px 16px 2px; }
.section-dialog-nav { display: none; }
.section-dialog-pane {
  flex: 1;
  min-width: 0;
  min-height: 0;
  padding: 16px;
  overflow: hidden auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}
.section-dialog-nav p { margin: 12px 12px 4px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 600; }
.section-dialog-nav button {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 40px;
  padding: 8px 12px;
  border: 0;
  border-radius: 10px;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.875rem;
  line-height: 1.3;
  text-align: start;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.section-dialog-nav button:hover { background: rgba(var(--v-theme-on-surface), 0.05); }
.section-dialog-nav button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.section-dialog-nav button[aria-current] { background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-primary)); font-weight: 600; }
.section-dialog-nav button > .v-icon { flex: none; opacity: 0.85; }
.section-dialog-nav small { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.section-dialog-mark { flex: none; width: 8px; height: 8px; border-radius: 50%; background: rgb(var(--v-theme-warning)); }
.section-dialog-mark.is-error { background: rgb(var(--v-theme-error)); }
/* Measured on the dialog: a menu beside the section, or one select above it. */
@container cqa-dialog (min-width: 700px) {
  .section-dialog-select { display: none; }
  .section-dialog-body { flex-direction: row; }
  .section-dialog-nav {
    display: block;
    flex: none;
    width: 256px;
    padding: 4px 12px 12px;
    border-inline-end: 1px solid var(--cqa-line);
    background: var(--cqa-tint);
    overflow-y: auto;
  }
  .section-dialog-pane { padding: 18px 24px 24px; }
}
@media (max-width: 599.98px) {
  .section-dialog-select { padding: 14px 12px 2px; }
  .section-dialog-pane { padding: 12px; scrollbar-gutter: auto; }
}
@media (prefers-reduced-motion: reduce) {
  .section-dialog-nav button { transition: none; }
}
</style>
