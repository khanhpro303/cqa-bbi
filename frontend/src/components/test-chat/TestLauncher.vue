<!--
  The small robot above the mascot of the in-app chat: the one way into the test chat
  from any page. Rest the pointer on it and it calls out; a click opens the panel.
  It is the same robot for everybody, the mascot below is the one the person picked.
-->
<template>
  <div class="test-launcher" :class="{ 'is-low': low }" @pointerenter="arrive" @pointerleave="depart">
    <Transition name="invite">
      <div v-if="inviting" v-ascii-reveal class="test-launcher__say" aria-hidden="true" data-testid="test-chat-invite">{{ t('tc_invite') }}</div>
    </Transition>
    <button type="button" class="test-launcher__button" :aria-label="t('tc_open')" data-guide="test-chat" data-testid="test-chat-open" @click="open">
      <IdentityAvatar src="mascot:robot" :size="34" />
      <span class="test-launcher__badge" aria-hidden="true"><v-icon size="11">mdi-message-flash</v-icon></span>
    </button>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { vAsciiReveal } from '../../utils/asciiReveal'
import IdentityAvatar from '../channels/IdentityAvatar.vue'

defineProps<{
  /** The mascot is not there: the robot takes its place in the corner. */
  low: boolean
}>()
const emit = defineEmits<{ open: [] }>()

/** Passing by on the way to the mascot calls nothing out. */
const ARRIVE = 140
const { t } = useI18n()
const inviting = ref(false)
let waiting = 0

function arrive(event: PointerEvent) {
  clearTimeout(waiting)
  if (event.pointerType === 'mouse') waiting = window.setTimeout(() => { inviting.value = true }, ARRIVE)
}
function depart() {
  clearTimeout(waiting)
  inviting.value = false
}
function open() {
  depart()
  emit('open')
}
onBeforeUnmount(() => clearTimeout(waiting))
</script>

<style scoped>
.test-launcher {
  position: fixed;
  /* In the middle above the round button of ChatLauncher.vue: 56px wide, as far from the bottom and from the side. */
  right: calc(var(--cqa-side, 0px) + var(--cqa-lane, 0px) + 28px);
  bottom: calc(max(88px, var(--cqa-lift, 0px)) + 68px + env(safe-area-inset-bottom));
  z-index: 1101; /* The mascot that steps out walks behind it. */
  font-family: var(--cqa-font);
  transition: right 0.2s cubic-bezier(0.4, 0, 0.2, 1), bottom 0.28s cubic-bezier(0.4, 0, 0.2, 1);
}
.test-launcher.is-low { bottom: calc(max(88px, var(--cqa-lift, 0px)) + env(safe-area-inset-bottom)); }
.test-launcher__button {
  position: relative;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 0 0 1px var(--cqa-line), 0 2px 6px rgba(15, 23, 42, 0.14), 0 10px 22px -10px rgba(15, 23, 42, 0.45);
  cursor: pointer;
  transition: transform 0.28s cubic-bezier(0.2, 0.9, 0.3, 1.3);
}
/* A larger area for the finger than the picture; it stops short of the mascot. */
.test-launcher__button::before { content: ''; position: absolute; inset: -6px -8px; border-radius: 26px; }
.test-launcher__button:hover { transform: scale(1.1) rotate(-6deg); }
.test-launcher__button:active { transform: scale(0.95); }
.test-launcher__button:focus-visible { outline: 3px solid rgb(var(--v-theme-primary)); outline-offset: 3px; }
.test-launcher__badge {
  position: absolute;
  right: -3px;
  bottom: -2px;
  display: grid;
  place-items: center;
  width: 18px;
  height: 18px;
  border: 2px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
}
.test-launcher__say {
  position: absolute;
  right: calc(100% + 14px);
  bottom: 0;
  width: max-content;
  max-width: 236px;
  padding: 10px 14px;
  border: 1px solid var(--cqa-line);
  border-radius: 16px 16px 4px 16px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.08), 0 14px 28px -14px rgba(15, 23, 42, 0.4);
  font-size: 0.875rem;
  line-height: 1.45;
  pointer-events: none;
}
/* No change of size: the letters are measured as the box appears. */
.invite-enter-active, .invite-leave-active { transition: opacity 0.16s ease, translate 0.2s ease; }
.invite-enter-from, .invite-leave-to { opacity: 0; translate: 8px 0; }
@media (prefers-reduced-motion: reduce) {
  .test-launcher, .test-launcher__button, .invite-enter-active, .invite-leave-active { transition: none; }
}
@media print { .test-launcher { display: none; } }
</style>
