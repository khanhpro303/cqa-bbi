<!-- A message that did not go out, or may not have: why, and what to do about it. Only who wrote it sends it again: the server knows it by them. -->
<template>
  <div class="send-state" :class="`is-${item.status}`" role="alert">
    <v-icon size="16" aria-hidden="true">{{ item.status === 'unknown' ? 'mdi-help-circle-outline' : 'mdi-alert-circle-outline' }}</v-icon>
    <span>{{ words }}</span>
    <span v-if="mine" class="send-state__do">
      <button v-if="canSend" type="button" data-testid="send-again" @click="emit('again')">{{ t('msg_send_again') }}</button>
      <!-- Dropped only here, it could still go out. -->
      <button v-if="!(item.local && item.status === 'unknown')" type="button" data-testid="send-discard" @click="emit('discard')">{{ t('msg_send_discard') }}</button>
    </span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OutgoingMessage } from '../../stores/conversations'
import { sendError } from './sendWords'

const props = defineProps<{ item: OutgoingMessage; app: string; channelType: string; mine: boolean; canSend: boolean }>()
const emit = defineEmits<{ again: []; discard: [] }>()
const { t, te } = useI18n()
const words = computed(() => {
  const { status, local, error = '' } = props.item
  if (status !== 'unknown') return t('msg_send_failed', { why: sendError(error, props.channelType, { t, te }) })
  return t(local ? 'msg_send_unsure' : 'msg_send_unknown', { app: props.app })
})
</script>

<style scoped>
.send-state { --tone: var(--v-theme-error); display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: 2px 8px; margin: 4px 0 8px; color: color-mix(in srgb, rgb(var(--tone)) 70%, var(--thread-text)); font-size: 0.7813rem; line-height: 1.4; }
.send-state.is-unknown { --tone: var(--v-theme-warning); color: color-mix(in srgb, rgb(var(--tone)) 48%, var(--thread-text)); }
.send-state .v-icon { flex: none; }
.send-state > span { min-inline-size: 0; }
.send-state__do { display: inline-flex; flex: none; gap: 8px; }
button { min-block-size: 24px; padding: 0 4px; border: 0; border-radius: 6px; background: none; color: inherit; font: inherit; font-weight: 650; text-decoration: underline; text-underline-offset: 3px; cursor: pointer; }
button:focus-visible { outline: 2px solid currentcolor; outline-offset: 1px; }
@media (pointer: coarse) { button { min-block-size: 40px; padding-inline: 8px; } }
@media (prefers-reduced-motion: no-preference) { .send-state { animation: state-in 0.3s cubic-bezier(0.2, 0.8, 0.2, 1); } }
@keyframes state-in { from { opacity: 0; transform: translateY(-6px); } }
</style>
