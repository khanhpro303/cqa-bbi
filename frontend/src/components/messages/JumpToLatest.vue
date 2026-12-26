<template>
  <!-- Back to the newest message, once the reader is a screen away from it. It keeps
       its own state, so scrolling never redraws the messages. -->
  <Transition name="jump">
    <v-btn v-if="away" class="jump-to-latest" icon="mdi-chevron-down" size="40" elevation="3"
      :aria-label="t('msg_jump_latest')" :title="t('msg_jump_latest')" @click="toLatest" />
  </Transition>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{ scroller: HTMLElement | null }>()
const { t } = useI18n()
const away = ref(false)

watch(() => props.scroller, (element, _, onCleanup) => {
  if (!element) return
  const look = () => {
    away.value = element.scrollHeight - element.clientHeight - element.scrollTop > element.clientHeight
  }
  element.addEventListener('scroll', look, { passive: true })
  onCleanup(() => element.removeEventListener('scroll', look))
}, { immediate: true })

function toLatest() {
  const { scroller } = props
  if (!scroller) return
  const still = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  scroller.scrollTo({ top: scroller.scrollHeight, behavior: still ? 'instant' : 'smooth' })
  // The button leaves with the click: the reader goes on in the messages.
  scroller.focus({ preventScroll: true })
}
</script>

<style scoped>
.jump-to-latest {
  position: absolute;
  inset-block-end: 14px;
  inset-inline-start: calc(50% - 20px);
  z-index: 1;
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  color: var(--thread-accent, rgb(var(--v-theme-primary)));
}
.jump-enter-active, .jump-leave-active { transition: opacity 0.2s ease, transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1); }
.jump-enter-from, .jump-leave-to { opacity: 0; transform: translateY(10px) scale(0.9); }
@media (prefers-reduced-motion: reduce) {
  .jump-enter-active, .jump-leave-active { transition: none; }
}
</style>
