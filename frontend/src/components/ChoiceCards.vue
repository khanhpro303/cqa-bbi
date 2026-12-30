<!-- One choice out of a few, each on a card that says what it means. -->
<template>
  <fieldset class="choices" :disabled="disabled">
    <legend>{{ label }}</legend>
    <label v-for="option in options" :key="option.value" class="option" :class="{ 'is-on': chosen === option.value, 'is-off': option.disabled }">
      <input
        type="radio"
        :name="name"
        :value="option.value"
        :checked="chosen === option.value"
        :disabled="option.disabled"
        :data-testid="option.testId"
        @change="chosen = option.value"
      >
      <v-icon :icon="option.icon" size="20" aria-hidden="true" />
      <span>
        <strong>{{ option.title }}</strong>
        <small>{{ option.hint }}</small>
      </span>
    </label>
  </fieldset>
</template>

<script setup lang="ts" generic="T extends string">
import { useId } from 'vue'

defineProps<{
  label: string
  options: readonly { value: T; icon: string; title: string; hint: string; disabled?: boolean; testId?: string }[]
  disabled?: boolean
}>()
const chosen = defineModel<T>({ required: true })
const name = useId()
</script>

<style scoped>
.choices { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 200px), 1fr)); gap: 10px; min-width: 0; padding: 0; border: 0; }
.choices legend { padding: 0; margin-bottom: 8px; font-size: .8125rem; font-weight: 600; }
.option {
  position: relative; display: flex; align-items: flex-start; gap: 10px; padding: 12px 14px; cursor: pointer;
  border: 1px solid rgba(var(--v-theme-on-surface), .16); border-radius: var(--cqa-radius-inner);
  transition: border-color .15s ease, background-color .15s ease;
}
.option:hover { background: var(--cqa-tint); }
.option.is-on { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .05); box-shadow: inset 0 0 0 1px rgb(var(--v-theme-primary)); }
.option .v-icon { color: var(--cqa-muted); }
.option.is-on .v-icon { color: rgb(var(--v-theme-primary)); }
.option:focus-within:has(:focus-visible) { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.option input { position: absolute; opacity: 0; pointer-events: none; }
.option strong { display: block; font-size: .875rem; font-weight: 600; line-height: 1.4; }
.option small { display: block; margin-top: 2px; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.45; }
.choices:disabled .option, .option.is-off { cursor: default; opacity: .6; }
.choices:disabled .option.is-on { opacity: 1; }
</style>
