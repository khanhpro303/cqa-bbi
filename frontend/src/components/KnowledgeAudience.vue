<!-- Who may be answered from a document: two choices, each with what it means. -->
<template>
  <fieldset class="audience" :disabled="disabled">
    <legend>{{ $t('kb_col_audience') }}</legend>
    <label v-for="option in options" :key="option.value" class="option" :class="{ 'is-on': modelValue === option.value }">
      <input type="radio" :name="name" :value="option.value" :checked="modelValue === option.value" @change="emit('update:modelValue', option.value)">
      <v-icon :icon="option.icon" size="20" aria-hidden="true" />
      <span>
        <strong>{{ $t(`kb_audience_${option.value}`) }}</strong>
        <small>{{ $t(`kb_audience_${option.value}_hint`) }}</small>
      </span>
    </label>
  </fieldset>
</template>

<script setup lang="ts">
import { useId } from 'vue'

type Audience = 'public' | 'internal'
defineProps<{ modelValue: Audience; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: Audience] }>()

const name = useId()
const options = [
  { value: 'public', icon: 'mdi-account-group-outline' },
  { value: 'internal', icon: 'mdi-shield-account-outline' },
] as const
</script>

<style scoped>
.audience { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 220px), 1fr)); gap: 10px; min-width: 0; padding: 0; border: 0; }
.audience legend { padding: 0; margin-bottom: 8px; font-size: .8125rem; font-weight: 600; }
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
.audience:disabled .option { cursor: default; opacity: .6; }
</style>
