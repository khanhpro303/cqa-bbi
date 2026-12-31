<!--
  What is to go out to this customer by itself, above the box they are answered
  in: it is no message yet, so it does not stand among them. Only who scheduled
  one can cancel it.
-->
<template>
  <section v-if="items.length || said" ref="root" class="later" :aria-label="t('msg_scheduled')" data-testid="scheduled">
    <button v-if="items.length > 1" type="button" class="later-more" :aria-expanded="open" data-testid="scheduled-more" @click="open = !open">
      <v-icon size="16" aria-hidden="true">mdi-clock-outline</v-icon>
      <span>{{ t('msg_scheduled_many', { n: items.length, time: companyTime(items[0]!.send_at) }) }}</span>
      <v-icon size="18" aria-hidden="true">{{ open ? 'mdi-chevron-down' : 'mdi-chevron-up' }}</v-icon>
    </button>
    <ul v-if="items.length === 1 || (open && items.length)">
      <li v-for="item in items" :key="item.id" data-testid="scheduled-item">
        <div class="later-words">
          <strong><v-icon v-if="items.length === 1" size="16" aria-hidden="true">mdi-clock-outline</v-icon>{{ t('msg_scheduled_at', { time: companyTime(item.send_at) }) }}</strong>
          <small v-if="!mine(item) && item.sent_by?.name">{{ t('msg_scheduled_by', { name: item.sent_by.name }) }}</small>
          <button type="button" class="later-text" :class="{ 'is-whole': whole === item.id || asked === item.id }" :aria-expanded="whole === item.id || asked === item.id" data-testid="scheduled-text" @click="whole = whole === item.id ? '' : item.id">{{ item.text }}</button>
          <p v-if="asked === item.id" class="later-sure" role="status">{{ t('msg_scheduled_sure') }}</p>
        </div>
        <span v-if="mine(item)" class="later-do">
          <template v-if="asked === item.id">
            <button type="button" class="is-yes" :disabled="working" data-testid="scheduled-yes" @click="cancel(item)">{{ t('msg_scheduled_yes') }}</button>
            <button type="button" :disabled="working" data-testid="scheduled-keep" @click="keep(item)">{{ t('msg_scheduled_keep') }}</button>
          </template>
          <button v-else type="button" :data-id="item.id" :aria-label="t('msg_scheduled_cancel_at', { time: companyTime(item.send_at) })" data-testid="scheduled-cancel" @click="ask(item)">{{ t('msg_scheduled_cancel') }}</button>
        </span>
      </li>
    </ul>
    <p v-if="said" class="later-said" role="status" data-testid="scheduled-said">{{ said }}</p>
  </section>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../../stores/auth'
import { useConversationStore, type OutgoingMessage } from '../../stores/conversations'
import { companyTime } from './messageTime'

const props = defineProps<{ tenantId: string; conversationId: string; items: readonly OutgoingMessage[] }>()
/** The last one is gone, and with it the place the keyboard was at. */
const emit = defineEmits<{ gone: [] }>()
const { t } = useI18n()
const root = useTemplateRef('root')
const store = useConversationStore()
const auth = useAuthStore()
const mine = (item: OutgoingMessage) => !!auth.user?.id && item.sent_by?.id === auth.user.id

const open = ref(false)
/** The one that is read whole. */
const whole = ref('')
/** The one the person is asked about once more: a canceled message is gone for good. */
const asked = ref('')
const working = ref(false)
const said = ref('')
let quiet = 0
function say(words: string) {
  window.clearTimeout(quiet)
  said.value = words
  quiet = window.setTimeout(() => { said.value = '' }, 8000)
}
onBeforeUnmount(() => window.clearTimeout(quiet))
watch(() => props.conversationId, () => { open.value = false; whole.value = ''; asked.value = ''; said.value = '' })

function ask(item: OutgoingMessage) {
  said.value = ''
  asked.value = item.id
  // The button that was pressed makes way for two: the safe one is next.
  focus('[data-testid="scheduled-keep"]')
}
function keep(item: OutgoingMessage) {
  asked.value = ''
  focus(`[data-id="${item.id}"]`)
}
function focus(at: string) { void nextTick(() => root.value?.querySelector<HTMLElement>(at)?.focus({ preventScroll: true })) }
const reasons: Record<string, string> = { too_late: 'msg_scheduled_late', offline: 'msg_scheduled_offline', permission_denied: 'msg_send_err_forbidden' }
async function cancel(item: OutgoingMessage) {
  if (working.value) return
  working.value = true
  const id = props.conversationId
  try {
    const code = await store.unschedule(props.tenantId, id, item)
    if (props.conversationId !== id) return
    asked.value = ''
    say(code ? t(reasons[code] ?? 'msg_scheduled_failed') : t('msg_scheduled_gone', { time: companyTime(item.send_at) }))
    if (props.items.some(o => o.id === item.id)) focus(`[data-id="${item.id}"]`)
    else if (props.items.length) focus('.later-more, [data-testid="scheduled-cancel"]')
    else emit('gone')
  } finally { working.value = false }
}
</script>

<style scoped>
.later { display: grid; flex: none; gap: 2px; padding: 6px 16px; border-block-start: 1px solid var(--cqa-line); background: var(--thread-tint); color: var(--thread-text); font-size: 0.8125rem; line-height: 1.4; }
.later ul { display: grid; gap: 6px; max-block-size: min(32vh, 240px); margin: 0; padding: 0; overflow-y: auto; list-style: none; }
.later li { display: flex; align-items: center; gap: 12px; min-inline-size: 0; }
.later-words { flex: 1; min-inline-size: 0; }
.later-words strong { display: inline-flex; align-items: center; gap: 6px; font-weight: 650; font-variant-numeric: tabular-nums; }
.later-words small { margin-inline-start: 8px; color: var(--thread-muted); font-size: 0.75rem; }
.later p { margin: 0; }
.later-text { display: -webkit-box; inline-size: 100%; padding: 0; overflow: hidden; overflow-wrap: anywhere; text-align: start; white-space: pre-line; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.later-text.is-whole { display: block; }
.later-words .later-sure { color: var(--thread-muted); }
.later-more { display: flex; align-items: center; gap: 6px; inline-size: 100%; min-block-size: 32px; padding: 0; text-align: start; font-weight: 650; font-variant-numeric: tabular-nums; }
.later-more span { flex: 1; min-inline-size: 0; }
.later-more .v-icon, .later-words .v-icon { flex: none; }
.later-do { display: inline-flex; flex: none; gap: 4px; }
button { border: 0; border-radius: 8px; background: none; color: inherit; font: inherit; cursor: pointer; }
.later-do button { min-block-size: 32px; padding: 0 10px; border: 1px solid color-mix(in srgb, currentcolor 28%, transparent); font-weight: 600; }
.later-do button:hover { background: color-mix(in srgb, currentcolor 8%, transparent); }
.later-do .is-yes { border-color: transparent; background: rgb(var(--v-theme-error)); color: rgb(var(--v-theme-on-error)); }
.later-do .is-yes:hover { background: color-mix(in srgb, rgb(var(--v-theme-error)) 88%, #000); }
button:disabled { opacity: 0.6; cursor: default; }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
@media (pointer: coarse) { .later-more, .later-do button { min-block-size: 40px; } }
/* On a phone the two answers go under the words. */
@container conversation (max-width: 480px) { .later { padding-inline: 12px; } .later li:has(.is-yes) { flex-wrap: wrap; } .later li:has(.is-yes) .later-words { flex-basis: 100%; } .later li:has(.is-yes) .later-do { margin-inline-start: auto; } }
</style>
