<!--
  A thread with an agent about the open conversation: the chat of Hỏi CQA in a place of its
  own (stores/appChat.ts), with the message it began at on top. What the agent wrote goes
  into the reply box with one press; nothing goes to the customer from here.
-->
<template>
  <section class="thread" :aria-label="heading" @dragover="composer?.onDrag($event)" @dragleave="composer?.onDragLeave($event)" @drop="composer?.onDrop($event)">
    <header class="thread-head">
      <v-btn icon="mdi-arrow-left" variant="text" size="small" :aria-label="t('msg_threads_back')" :title="t('msg_threads_back')" data-testid="thread-back" @click="emit('back')" />
      <h3 ref="title" tabindex="-1" :title="heading"><Transition name="state" mode="out-in"><span :key="heading">{{ heading }}</span></Transition></h3>
      <Transition name="state" mode="out-in"><span v-if="state !== 'idle'" :key="state" class="cqa-pill" :class="WORK_TONE[state]" data-testid="thread-state">{{ t(`msg_work_${state}`) }}</span></Transition>
    </header>
    <component :is="anchor ? 'button' : 'div'" v-if="anchor || !chat.messages.length" :type="anchor ? 'button' : undefined" class="thread-anchor" data-thread-end :title="anchor ? t('msg_quote_open') : undefined" @click="anchor && emit('find', anchor.id)">
      <strong>{{ anchor ? t('msg_thread_from', { name: anchor.name }) : t('msg_thread_whole') }}</strong>
      <span v-if="anchor">{{ anchor.words }}</span>
    </component>

    <div ref="list" class="thread-list" @scroll.passive="onScroll">
      <div v-if="chat.loading" class="thread-wait"><BotWaiting /></div>
      <div v-else-if="chat.loadFailed" class="thread-wait" role="alert">
        <p>{{ t('apc_load_failed') }}</p>
        <v-btn variant="tonal" size="small" class="text-none" @click="chat.openChat(chat.chat!.id)">{{ t('apc_retry') }}</v-btn>
      </div>
      <div v-else-if="!chat.messages.length" class="thread-begin">
        <p>{{ t('msg_thread_begin', { name: customer }) }}</p>
        <div v-if="!chat.abilities || chat.abilities.ready" class="thread-begin__ideas" role="group" :aria-label="t('apc_try')">
          <button v-for="{ key, icon } in ideas" :key="key" type="button" class="cqa-glow" data-testid="thread-idea" @pointermove="glow" @click="ask(t(key))"><v-icon size="18" aria-hidden="true">{{ icon }}</v-icon>{{ t(key) }}</button>
        </div>
      </div>
      <template v-else>
        <ChatMessage
          v-for="(message, i) in chat.messages" :key="message.id" :message="message" :last="i === lastAnswer" :can-ask-again="!chat.busy"
          :actions="chat.actions.filter(action => action.message_id === message.id)" @edit="composer?.edit(message)" @again="again(i)" @go="emit('go', $event)"
        >
          <button v-if="canReply && message.role !== 'user' && message.status === 'done' && message.text && !asks.has(message.id) && (message.report?.kind ?? 'done') === 'done'" type="button" class="thread-use" data-testid="thread-use" @click="use(message.text, $event)">
            <v-icon size="17" aria-hidden="true">mdi-arrow-left-bottom</v-icon>{{ t('msg_thread_use') }}
          </button>
        </ChatMessage>
        <div v-if="chat.running" class="thread-live"><BotWaiting /><p>{{ doing }}</p></div>
      </template>
    </div>

    <ChatComposer ref="composer" :placeholder="t('msg_thread_hint')" :note="t('msg_thread_note')">
      <Transition name="to-end">
        <button v-if="!chat.atEnd && chat.messages.length" type="button" class="thread-to-end" :aria-label="t(below ? 'apc_to_report' : 'apc_to_end')" :title="t(below ? 'apc_to_report' : 'apc_to_end')" @click="toEnd(true); onScroll()"><v-icon size="20">mdi-arrow-down</v-icon><i v-if="below" /></button>
      </Transition>
    </ChatComposer>
    <span class="d-sr-only" role="status">{{ said }}</span>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useChatHere } from '../../stores/appChat'
import type { WorkState } from '../../stores/conversations'
import { glow } from '../../utils/glow'
import BotWaiting from '../BotWaiting.vue'
import ChatComposer from '../app-chat/ChatComposer.vue'
import ChatMessage from '../app-chat/ChatMessage.vue'
import { useChatView } from '../app-chat/useChatView'
import { plainAnswer } from './sendWords'
import { NEW_THREAD } from './useWorkThread'
import { WORK_TONE } from './workState'

const props = defineProps<{
  threadId: string
  /** What the list calls it: the name comes after the first answer. */
  name: string
  state: WorkState
  customer: string
  /** The message it began at; none for a thread about the whole conversation. */
  anchor: { id: string; name: string; words: string } | null
  /** The customer can be written to: an answer can go into the reply box. */
  canReply: boolean
}>()
const emit = defineEmits<{
  back: []
  find: [messageId: string]
  /** Words for the customer, and where they stood. */
  use: [words: string, from: DOMRect | undefined]
  go: [path: string]
}>()
const { t } = useI18n()
const chat = useChatHere()
const list = useTemplateRef('list')
const composer = useTemplateRef('composer')
const title = useTemplateRef('title')
const { below, onScroll, toEnd, toNewest, doing, said, lastAnswer, again } = useChatView(chat, list, () => true)

const heading = computed(() => props.name || chat.chat?.title || t(props.threadId === NEW_THREAD ? 'msg_work_new' : 'msg_work_one'))
const ideas = [
  { key: 'msg_idea_reply', icon: 'mdi-message-reply-text-outline' },
  { key: 'msg_idea_order', icon: 'mdi-package-variant-closed-check' },
  { key: 'msg_idea_sum', icon: 'mdi-text-box-outline' },
]
const touch = window.matchMedia?.('(pointer: coarse)').matches
function ask(words: string) {
  chat.atEnd = true
  void chat.send(words)
  if (!touch) composer.value?.focus()
}
function use(words: string, event: MouseEvent) {
  const stood = (event.currentTarget as HTMLElement).closest('.chat-message')?.querySelector('.chat-message__words')
  emit('use', plainAnswer(words), stood?.getBoundingClientRect())
}

/** Answers with a card speak to the person ("look at it and confirm"), not to the customer. */
const asks = computed(() => new Set(chat.actions.map(action => action.message_id)))

/** What had the focus is gone: it goes to the field, or where no keyboard may jump up to the heading. */
const arrive = () => { void nextTick(() => (touch ? title.value?.focus({ preventScroll: true }) : composer.value?.focus())) }
onMounted(() => { chat.atEnd = true; toNewest(); arrive() })
watch(() => props.threadId, (_, before) => { if (before !== NEW_THREAD) arrive() })
defineExpose({ focus: arrive })
</script>

<style scoped>
.thread { --chat-error: color-mix(in srgb, rgb(var(--v-theme-error)) 80%, rgb(var(--v-theme-on-surface))); --chat-link: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); position: relative; display: flex; flex: 1 1 0; flex-direction: column; min-block-size: 0; font-size: 0.9375rem; container: chat / inline-size; }
.thread-head { display: flex; flex: none; align-items: center; gap: 4px; min-block-size: 48px; padding: 4px 14px 4px 6px; }
.thread-head h3 { flex: 1; min-inline-size: 0; margin: 0; overflow: hidden; outline: none; font-size: 0.9375rem; font-weight: 650; line-height: 1.4; text-overflow: ellipsis; white-space: nowrap; }
.thread-head h3 span { display: block; overflow: hidden; text-overflow: ellipsis; }
.thread-anchor { display: grid; flex: none; gap: 1px; margin: 0 14px; padding: 8px 12px; border: 0; border-inline-start: 3px solid rgb(var(--v-theme-primary)); border-radius: 4px 12px 12px 4px; background: color-mix(in srgb, rgb(var(--v-theme-primary)) 7%, rgb(var(--v-theme-surface))); color: inherit; font: inherit; font-size: 0.8438rem; line-height: 1.45; text-align: start; }
button.thread-anchor { cursor: pointer; transition: background-color 0.2s ease; }
button.thread-anchor:hover { background: color-mix(in srgb, rgb(var(--v-theme-primary)) 12%, rgb(var(--v-theme-surface))); }
.thread-anchor strong { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 78%, rgb(var(--v-theme-on-surface))); font-size: 0.7813rem; font-weight: 650; }
.thread-anchor span { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow-wrap: anywhere; }

.thread-list { display: flex; flex: 1 1 0; flex-direction: column; gap: 10px; min-block-size: 0; padding: 16px 14px 10px; overflow-y: auto; overscroll-behavior: contain; }
.thread-wait { display: grid; flex: 1; place-content: center; justify-items: center; gap: 12px; color: var(--cqa-muted); }
.thread-wait p { margin: 0; }
.thread-begin { display: grid; gap: 14px; margin-block: auto; padding: 8px 2px; }
.thread-begin p { margin: 0; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.55; text-wrap: pretty; }
.thread-begin__ideas { display: grid; gap: 8px; }
.thread-begin__ideas button { display: flex; align-items: center; gap: 10px; min-block-size: 44px; padding: 9px 14px; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); color: inherit; font: inherit; font-size: 0.9063rem; line-height: 1.4; text-align: start; cursor: pointer; transition: border-color 0.2s ease, transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1); }
.thread-begin__ideas .v-icon { flex: none; color: rgb(var(--v-theme-primary)); }
@media (hover: hover) { .thread-begin__ideas button:hover { border-color: rgba(var(--v-theme-primary), 0.45); transform: translateY(-1px); } }

.thread-live { display: flex; align-items: center; gap: 10px; min-block-size: 40px; }
.thread-live p { margin: 0; color: var(--cqa-muted); font-size: 0.875rem; }
.thread-use { display: inline-flex; align-items: center; justify-self: start; gap: 6px; min-block-size: 32px; padding: 4px 13px 4px 9px; border: 1px solid rgba(var(--v-theme-primary), 0.35); border-radius: 16px; background: none; color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); font: inherit; font-size: 0.8125rem; font-weight: 600; cursor: pointer; transition: background-color 0.2s ease, border-color 0.2s ease; }
.thread-use:hover { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), 0.08); }
.thread-use .v-icon { transition: transform 0.3s cubic-bezier(0.2, 0.8, 0.2, 1); }
.thread-use:hover .v-icon { transform: translate(-2px, 1px); }
.thread button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }

.thread-to-end { position: absolute; inset: auto auto calc(100% + 8px) 50%; display: grid; place-items: center; inline-size: 36px; block-size: 36px; margin-inline-start: -18px; padding: 0; border: 1px solid var(--cqa-line); border-radius: 50%; background: rgb(var(--v-theme-surface)); color: inherit; box-shadow: var(--cqa-shadow-float); cursor: pointer; }
.thread-to-end i { position: absolute; inset: -1px -1px auto auto; inline-size: 11px; block-size: 11px; border: 2px solid rgb(var(--v-theme-surface)); border-radius: 50%; background: rgb(var(--v-theme-primary)); }
.to-end-enter-active, .to-end-leave-active, .state-enter-active, .state-leave-active { transition: opacity 0.18s ease, transform 0.22s cubic-bezier(0.2, 0.8, 0.2, 1); }
.to-end-enter-from, .to-end-leave-to { opacity: 0; transform: translateY(8px); }
.state-enter-from { opacity: 0; transform: translateY(6px); }
.state-leave-to { opacity: 0; transform: translateY(-6px); }
@media (pointer: coarse) { .thread-use { min-block-size: 42px; border-radius: 21px; } .thread-to-end { inline-size: 44px; block-size: 44px; } }
@media (prefers-reduced-motion: reduce) { .thread *, .to-end-enter-active, .to-end-leave-active, .state-enter-active, .state-leave-active { transition: none !important; } }
</style>
