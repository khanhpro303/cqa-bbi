<template>
  <!-- Back to the newest message, once the reader is a screen away from it, or something
       came below. It keeps its own state, so scrolling never redraws the messages. -->
  <Transition name="jump">
    <v-btn v-if="away || beyond || fresh" class="jump-to-latest" :class="{ 'is-told': fresh }" icon size="40" elevation="3"
      :aria-label="fresh ? t('msg_jump_fresh', { count: fresh }) : label || t('msg_jump_latest')" :title="label || t('msg_jump_latest')" @click="toLatest">
      <v-icon icon="mdi-chevron-down" />
      <span v-if="fresh" :key="fresh" class="jump-to-latest__count" aria-hidden="true">{{ fresh > 99 ? '99+' : fresh }}</span>
    </v-btn>
  </Transition>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  scroller: HTMLElement | null
  /** How many messages came below unseen. */
  fresh?: number
  /** The newest messages are not even loaded. */
  beyond?: boolean
  /** What the button says where the list is not of messages. */
  label?: string
}>()
const emit = defineEmits<{ latest: [] }>()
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
  if (props.beyond) { emit('latest'); return }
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
.jump-to-latest__count {
  position: absolute;
  inset-block-start: -7px;
  inset-inline-end: -7px;
  min-inline-size: 20px;
  padding-inline: 5px;
  border-radius: 10px;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
  font-size: 0.6875rem;
  font-weight: 700;
  line-height: 20px;
  animation: jump-count 0.3s cubic-bezier(0.2, 0.9, 0.3, 1.4);
}
@keyframes jump-count { from { transform: scale(0.5); } }
.jump-enter-active, .jump-leave-active { transition: opacity 0.2s ease, transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1); }
.jump-enter-from, .jump-leave-to { opacity: 0; transform: translateY(10px) scale(0.9); }
@media (prefers-reduced-motion: reduce) {
  .jump-enter-active, .jump-leave-active { transition: none; }
  .jump-to-latest__count { animation: none; }
}
</style>
