<script setup lang="ts">
/** A code people paste elsewhere: press it to copy, and the icon says it worked. */
import { onBeforeUnmount, ref } from 'vue'

const props = defineProps<{ text: string; label: string }>()

const copied = ref(false)
let back: ReturnType<typeof setTimeout> | undefined
async function copy() {
  try {
    await navigator.clipboard.writeText(props.text)
  } catch {
    // Not allowed here: the text can still be selected by hand.
    return
  }
  copied.value = true
  clearTimeout(back)
  back = setTimeout(() => { copied.value = false }, 1600)
}
onBeforeUnmount(() => clearTimeout(back))
</script>

<template>
  <button type="button" class="copy-text" :class="{ 'is-copied': copied }" :aria-label="label" :title="label" @click.stop="copy">
    <code>{{ text }}</code>
    <v-icon size="15" aria-hidden="true">{{ copied ? 'mdi-check' : 'mdi-content-copy' }}</v-icon>
  </button>
</template>

<style scoped>
.copy-text {
  display: inline-flex; align-items: center; gap: 8px; max-width: 100%; min-height: 28px; padding: 3px 9px; border: 1px dashed rgba(var(--v-theme-on-surface), .22); border-radius: 8px;
  background: none; color: inherit; font: inherit; user-select: text; cursor: pointer; transition: background-color .18s ease, border-color .18s ease;
}
.copy-text:hover { background: rgba(var(--v-theme-on-surface), .05); border-color: rgba(var(--v-theme-on-surface), .4); }
.copy-text:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
/* Two classes: a dialog gives its own look to bare code. */
.copy-text code { min-width: 0; padding: 0; background: none; font-size: .8125rem; font-weight: 600; overflow-wrap: anywhere; text-align: start; }
.v-icon { color: var(--cqa-muted); }
.is-copied { border-color: rgb(var(--v-theme-success)); }
.is-copied .v-icon { color: rgb(var(--v-theme-success)); }
</style>
