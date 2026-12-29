<!--
  One notice to customers on one line: its milestone, the words it sends and
  the switch that turns it on. Press the line to edit the words.
-->
<template>
  <div class="cqa-panel notice" :class="{ 'is-open': open, 'is-on': enabled !== false }" data-testid="notice-row">
    <div class="notice-head">
      <button type="button" class="notice-toggle" :aria-expanded="open" :aria-controls="bodyId" @click="open = !open">
        <span class="notice-mark" aria-hidden="true">
          <template v-if="step">{{ step }}</template>
          <v-icon v-else size="18">{{ icon }}</v-icon>
        </span>
        <span class="notice-name">
          <strong>{{ title }}</strong>
          <small>{{ template.trim() || 'Dùng mẫu mặc định' }}</small>
        </span>
        <v-icon size="20" class="notice-chevron" aria-hidden="true">mdi-chevron-down</v-icon>
      </button>
      <v-switch
        v-if="enabled !== undefined"
        v-model="enabled"
        class="notice-switch"
        density="compact"
        hide-details
        :disabled="readonly"
        :aria-label="`Gửi tin: ${title}`"
        :data-testid="switchTestid"
      />
    </div>
    <v-expand-transition>
      <div v-show="open" :id="bodyId">
        <div class="notice-body">
          <v-textarea
            v-model="template"
            :readonly="readonly"
            rows="3"
            max-rows="10"
            auto-grow
            :aria-label="label"
            :placeholder="placeholder"
            :hint="hint"
            :persistent-hint="!!hint"
            :hide-details="hint ? false : 'auto'"
            density="compact"
            :data-testid="testid"
          />
        </div>
      </div>
    </v-expand-transition>
  </div>
</template>

<script setup lang="ts">
import { useId } from 'vue'

defineProps<{
  title: string
  /** Full name of the template, read out with the field. */
  label: string
  /** Number of the notice, such as TB3.2. A notice without one shows its icon. */
  step?: string
  icon?: string
  placeholder?: string
  hint?: string
  readonly?: boolean
  testid?: string
  switchTestid?: string
}>()
const template = defineModel<string>('template', { default: '' })
/** Left out for a notice that has no switch of its own. */
const enabled = defineModel<boolean | undefined>('enabled', { default: undefined })
const open = defineModel<boolean>('open', { default: false })
const bodyId = useId()
</script>

<style scoped>
.notice { container: notice / inline-size; transition: border-color 0.18s ease; }
.notice.is-open { border-color: rgba(var(--v-theme-primary), 0.35) !important; }
.notice-head { display: flex; align-items: center; }
.notice-toggle {
  appearance: none;
  display: flex;
  flex: 1;
  align-items: center;
  gap: 12px;
  min-width: 0;
  min-height: 60px;
  padding: 8px 12px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  transition: background-color 0.15s ease;
}
.notice-toggle:hover { background: var(--cqa-tint); }
.notice-toggle:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; border-radius: var(--cqa-radius-inner); }
.notice-mark {
  display: grid;
  flex: none;
  place-items: center;
  width: 48px;
  height: 30px;
  border-radius: 9px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: var(--cqa-muted);
  font-size: 0.75rem;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  transition: background-color 0.18s ease, color 0.18s ease;
}
.notice.is-on .notice-mark {
  background: rgba(var(--v-theme-primary), 0.12);
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 74%, rgb(var(--v-theme-on-surface)));
}
.notice-name { flex: 1; min-width: 0; }
.notice-name strong { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.35; }
.notice-name small {
  display: block;
  overflow: hidden;
  margin-top: 1px;
  color: var(--cqa-muted);
  font-size: 0.8125rem;
  line-height: 1.4;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.notice-chevron { flex: none; color: var(--cqa-muted); transition: rotate 0.2s ease; }
.is-open .notice-chevron { rotate: 180deg; }
.notice-switch { flex: none; margin-inline: 4px 14px; }
.notice-body { padding: 4px 12px 14px; }
/* Too narrow for one line: the number stands above the name. */
@container notice (max-width: 460px) {
  .notice-toggle { flex-wrap: wrap; gap: 5px 8px; padding: 10px 8px 10px 12px; }
  .notice-mark { width: auto; height: 22px; padding-inline: 8px; border-radius: 7px; }
  .notice-name { flex-basis: 100%; order: 1; }
  .notice-chevron { margin-inline-start: auto; }
  .notice-switch { margin-inline: 0 10px; }
  .notice-body { padding-inline: 10px; }
}
@media (prefers-reduced-motion: reduce) {
  .notice, .notice-toggle, .notice-mark, .notice-chevron { transition: none; }
}
</style>
