<template>
  <!-- Content that opens to its own height and closes again. -->
  <Transition name="fold">
    <div v-if="open || keep" v-show="open" class="fold"><div class="fold-in"><slot /></div></div>
  </Transition>
</template>

<script setup lang="ts">
defineProps<{
  open: boolean
  /** Stays in the page while closed. Without it, what is closed is not drawn. */
  keep?: boolean
}>()
</script>

<style scoped>
.fold { display: grid; grid-template-rows: minmax(0, 1fr); }
.fold-in { min-inline-size: 0; min-block-size: 0; }
.fold-enter-active, .fold-leave-active { transition: grid-template-rows 0.28s cubic-bezier(0.2, 0.8, 0.2, 1), opacity 0.2s ease; }
.fold-enter-active > .fold-in, .fold-leave-active > .fold-in { overflow: hidden; }
.fold-enter-from, .fold-leave-to { grid-template-rows: minmax(0, 0fr); opacity: 0; }
@media (prefers-reduced-motion: reduce) { .fold-enter-active, .fold-leave-active { transition: none; } }
</style>
