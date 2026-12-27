<!--
  One chat window of the test chat, in the look of Zalo or Messenger: the head, the
  messages (ChatThread.vue, as on the Messages page) and the box to write in. The
  signs in the head and beside the box only show where the app has them.
-->
<template>
  <section class="test-phone cqa-chat-skin" :data-platform="platform" :aria-label="title">
    <header class="phone-head">
      <button v-if="back" type="button" class="phone-back" :aria-label="t('back')" :title="t('back')" @click="emit('back')"><v-icon size="22">mdi-chevron-left</v-icon></button>
      <span v-if="group" class="phone-group" aria-hidden="true"><v-icon size="20">mdi-account-group</v-icon></span>
      <ChannelAvatar v-else-if="channel" :channel-id="channel.id" :channel-type="channel.channel_type" :name="channel.name" size="36" aria-hidden="true" />
      <IdentityAvatar v-else :name="title" :size="36" />
      <div class="phone-who">
        <strong :title="title">{{ title }}</strong>
        <small><ChannelAvatar v-if="provider" :channel-type="provider" size="14" aria-hidden="true" />{{ subtitle }}</small>
      </div>
      <span class="phone-signs" aria-hidden="true">
        <v-icon v-for="icon in signs.head" :key="icon" size="21">{{ icon }}</v-icon>
      </span>
      <slot name="head" />
    </header>

    <ChatThread ref="thread" :messages="messages" :platform="platform" :loading="false" :images="NO_IMAGES" :work-ids="NO_IDS" :direct="!group" :typing="typing ? botName || title : ''" :label="title" :reveal="fromBot">
      <template #empty><slot name="empty" /></template>
      <template #before="{ message }">
        <p v-if="labels.get(message.id)" class="phone-label"><span>{{ labels.get(message.id) }}</span></p>
      </template>
      <template #extra="{ message }"><slot name="extra" :line="byId.get(message.id)" /></template>
      <template #foot>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" role="alert" class="phone-error" data-testid="tc-error">{{ error }}</v-alert>
        <p v-if="hint" class="phone-hint" role="status">{{ hint }}</p>
        <form class="phone-write" @submit.prevent="submit">
          <span class="phone-signs" aria-hidden="true"><v-icon v-for="icon in signs.before" :key="icon" size="22">{{ icon }}</v-icon></span>
          <textarea
            ref="field"
            v-model="text"
            rows="1"
            :maxlength="MAX_TEXT"
            :placeholder="placeholder"
            :aria-label="placeholder"
            :disabled="closed"
            enterkeyhint="send"
            :data-testid="`${testid}-input`"
            @input="fit"
            @keydown.enter="onEnter"
          />
          <span v-if="!text.trim()" class="phone-signs" aria-hidden="true"><v-icon v-for="icon in signs.after" :key="icon" size="22">{{ icon }}</v-icon></span>
          <button type="submit" class="phone-send" :disabled="!text.trim() || busy || closed" :aria-label="t('sc_send')" :title="t('sc_send')" :data-testid="`${testid}-send`"><v-icon size="22">mdi-send</v-icon></button>
        </form>
      </template>
    </ChatThread>
    <slot />
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Message } from '../../stores/conversations'
import type { TestSkin } from '../../stores/testChat'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import ChatThread from '../messages/ChatThread.vue'
import type { TestLine } from './types'

const props = defineProps<{
  platform: TestSkin
  title: string
  subtitle: string
  /** The type of channel the subtitle names: its logo stands beside the name. */
  provider?: string
  lines: readonly TestLine[]
  placeholder: string
  testid: string
  /** The bot is writing. */
  typing?: boolean
  /** The bot's name, in a group where it is not the title. */
  botName?: string
  group?: boolean
  /** The channel whose picture stands in the head. */
  channel?: { id: string; name: string; channel_type?: string }
  /** The last message has not been answered: write on, send later. */
  busy?: boolean
  /** Nothing can be written now. */
  closed?: boolean
  error?: string
  hint?: string
  back?: boolean
}>()
const emit = defineEmits<{ send: []; back: [] }>()
const text = defineModel<string>({ required: true })

/** What every test route takes. */
const MAX_TEXT = 2000
const NO_IMAGES = {}
const NO_IDS: ReadonlySet<string> = new Set()
const SIGNS = {
  zalo: { head: ['mdi-phone-outline', 'mdi-video-outline', 'mdi-format-list-bulleted'], before: ['mdi-sticker-emoji'], after: ['mdi-dots-horizontal', 'mdi-microphone-outline', 'mdi-image-outline'] },
  messenger: { head: ['mdi-phone', 'mdi-video', 'mdi-information'], before: ['mdi-plus-circle', 'mdi-camera', 'mdi-image'], after: ['mdi-emoticon', 'mdi-thumb-up'] },
}

const { t } = useI18n()
const signs = computed(() => SIGNS[props.platform])
const thread = useTemplateRef('thread')
const field = useTemplateRef('field')

const byId = computed(() => new Map(props.lines.map(line => [line.id, line])))
const labels = computed(() => new Map(props.lines.map(line => [line.id, line.label])))
/** On this side of the chat the person who tries writes, so theirs are the outgoing messages. */
const messages = computed<Message[]>(() => props.lines.map(line => ({
  id: line.id,
  sender_type: line.from === 'me' ? 'agent' : line.from === 'bot' ? 'customer' : 'system',
  sender_name: line.from === 'bot' ? line.name || props.botName || props.title : '',
  content: line.text,
  content_type: 'text',
  attachments: '[]',
  sent_at: line.at,
})))
/** Their words decode into place, in the customer's chat and in the one of the person in charge. */
const fromBot = (message: Message) => message.sender_type === 'customer'

function submit() {
  if (!text.value.trim() || props.busy || props.closed) return
  emit('send')
  void fit()
}
function onEnter(event: KeyboardEvent) {
  // Enter ends a word in some keyboards (Telex and the like), and is a new line on a phone.
  if (event.shiftKey || event.isComposing || event.keyCode === 229 || window.matchMedia?.('(pointer: coarse)').matches) return
  event.preventDefault()
  submit()
}
async function fit() {
  await nextTick()
  const box = field.value
  if (!box) return
  box.style.height = 'auto'
  box.style.height = `${Math.min(box.scrollHeight, 120)}px`
}
watch(text, () => { void fit() })
// The person's own message is always in view, wherever they were reading.
watch(() => props.lines.at(-1), async line => {
  if (line?.from !== 'me') return
  await nextTick()
  thread.value?.toLatest?.()
}, { flush: 'post' })

defineExpose({ focus: () => field.value?.focus({ preventScroll: true }) })
</script>

<style scoped>
.test-phone { position: relative; display: flex; flex: 1 0 0; flex-direction: column; min-block-size: 200px; min-inline-size: 0; overflow: hidden; background: rgb(var(--v-theme-surface)); }
.phone-head { display: flex; flex: none; align-items: center; gap: 10px; min-block-size: 56px; padding: 8px 12px; border-block-end: 1px solid var(--cqa-line); background: var(--head-bg); color: var(--head-text); }
/* On a phone Zalo wears its blue. */
.test-phone[data-platform='zalo'] { --head-bg: linear-gradient(100deg, #0062e6, #0a56c9); --head-text: #fff; --head-muted: #fff; --head-accent: #fff; }
.test-phone[data-platform='zalo'] .phone-head { border-color: transparent; }
.phone-back { display: grid; place-items: center; inline-size: 32px; block-size: 40px; margin-inline: -8px -6px; border: 0; border-radius: 8px; background: none; color: var(--head-accent); cursor: pointer; }
.phone-group { display: grid; flex: none; place-items: center; inline-size: 36px; block-size: 36px; border-radius: 50%; background: color-mix(in srgb, var(--head-text) 16%, transparent); color: var(--head-accent); }
.phone-who { flex: 1; min-inline-size: 0; }
.phone-who strong, .phone-who small { display: block; overflow: hidden; line-height: 1.35; text-overflow: ellipsis; white-space: nowrap; }
.phone-who strong { font-size: 0.9375rem; font-weight: 650; }
.phone-who small { color: var(--head-muted); font-size: 0.75rem; }
.phone-who small .v-avatar { margin-inline-end: 5px; vertical-align: -2px; }
.phone-signs { display: flex; flex: none; align-items: center; gap: 14px; }
.phone-head .phone-signs { color: var(--head-accent); }

.phone-label { display: flex; justify-content: center; margin: 14px 0 0; color: var(--thread-muted); font-size: 0.75rem; }
.phone-label + :deep(.message-row--start) { margin-block-start: 6px; }
.phone-label span { padding: 2px 10px; border: 1px dashed color-mix(in srgb, var(--thread-muted) 50%, transparent); border-radius: 999px; }

.phone-error { flex: none; margin: 8px 12px 0; }
.phone-hint { flex: none; margin: 0; padding: 7px 14px 0; color: var(--thread-accent); font-size: 0.8125rem; line-height: 1.4; }
.phone-write { display: flex; flex: none; align-items: flex-end; gap: 10px; padding: 8px 12px; background: rgb(var(--v-theme-surface)); color: rgb(var(--v-theme-on-surface)); }
.test-phone[data-platform='zalo'] .phone-write { border-block-start: 1px solid var(--cqa-line); }
.phone-write .phone-signs { block-size: 40px; color: var(--thread-muted); }
.test-phone[data-platform='messenger'] .phone-write .phone-signs { gap: 10px; color: var(--thread-accent); }
.phone-write textarea { flex: 1; min-inline-size: 0; max-block-size: 120px; padding: 9px 2px; border: 0; outline: 0; background: none; color: inherit; font: inherit; font-size: 0.9375rem; line-height: 1.45; resize: none; }
.phone-write textarea::placeholder { overflow: hidden; color: var(--cqa-muted); opacity: 1; text-overflow: ellipsis; white-space: nowrap; }
.test-phone[data-platform='messenger'] .phone-write textarea { padding-inline: 14px; border-radius: 20px; background: var(--bubble-in); }
.phone-write:focus-within { box-shadow: inset 0 2px 0 var(--thread-accent); }
.phone-send { display: grid; flex: none; place-items: center; inline-size: 40px; block-size: 40px; border: 0; border-radius: 50%; background: none; color: var(--thread-accent); cursor: pointer; transition: transform 0.15s ease, opacity 0.15s ease; }
.phone-send:disabled { opacity: 0.35; cursor: default; }
.phone-send:not(:disabled):hover { transform: scale(1.08); }
.phone-send:focus-visible, .phone-back:focus-visible { outline: 2px solid currentColor; outline-offset: -3px; }
@media (pointer: coarse) {
  .phone-write textarea { font-size: 16px; }
  .phone-head :deep(.v-btn) { inline-size: 44px; block-size: 44px; }
}
@media (prefers-reduced-motion: reduce) { .phone-send { transition: none; } }
</style>
