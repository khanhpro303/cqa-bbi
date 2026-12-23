<template>
  <div class="view-mode-toggle d-inline-flex pa-1 ga-1" role="group" :aria-label="label">
    <v-btn
      v-for="option in options"
      :key="option.value"
      class="text-none"
      size="small"
      :prepend-icon="option.icon"
      :variant="mode === option.value ? 'tonal' : 'text'"
      :color="mode === option.value ? 'primary' : undefined"
      :aria-pressed="mode === option.value"
      :disabled="disabled"
      @click="mode = option.value"
    >{{ option.label }}</v-btn>
  </div>
</template>

<script setup lang="ts" generic="T extends string">
defineProps<{ label: string; options: readonly { value: T; icon?: string; label: string }[]; disabled?: boolean }>()
const mode = defineModel<T>({ required: true })
</script>

<style scoped>
.view-mode-toggle {
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
  max-width: 100%;
  overflow-x: auto;
  scrollbar-width: none;
}
/* Too many choices for a phone slide sideways instead of shrinking. */
.view-mode-toggle > * { flex: none; }
</style>
