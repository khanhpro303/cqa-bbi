<template>
  <div class="chat-panel" data-testid="chat-panel" @keydown.esc="onEscape" @dragover="composer?.onDrag($event)" @dragleave="composer?.onDragLeave($event)" @drop="composer?.onDrop($event)">
    <header class="chat-head">
      <v-btn v-if="view !== 'chat'" ref="back" icon variant="text" size="small" :aria-label="t('apc_back')" :title="t('apc_back')" data-testid="chat-back" @click="chat.view = 'chat'"><v-icon size="20">mdi-arrow-left</v-icon></v-btn>
      <IdentityAvatar v-else :src="`mascot:${mascot}`" :size="34" />
      <div class="chat-head__title">
        <h2 ref="title" tabindex="-1">{{ heading }}</h2>
        <small>{{ view === 'chat' && chat.chat?.title ? t('apc_name') : t('apc_with_your_access') }}</small>
      </div>
      <v-btn icon variant="text" size="small" :aria-label="t('apc_new')" :title="t('apc_new')" data-testid="chat-new" @click="startNew"><v-icon size="20">mdi-square-edit-outline</v-icon></v-btn>
      <v-btn icon variant="text" size="small" :active="view === 'history'" :aria-label="t(chat.news.length ? 'apc_history_new' : 'apc_history')" :title="t('apc_history')" data-guide="chat-history" data-testid="chat-history-open" @click="chat.view = chat.view === 'history' ? 'chat' : 'history'"><v-icon size="20">mdi-history</v-icon><i v-if="chat.news.length" class="chat-head__new" data-testid="chat-history-dot" /></v-btn>
      <v-menu location="bottom end">
        <template #activator="{ props: menu }">
          <v-btn v-bind="menu" icon variant="text" size="small" :aria-label="t('apc_menu')" :title="t('apc_menu')" data-testid="chat-menu"><v-icon size="20">mdi-dots-vertical</v-icon></v-btn>
        </template>
        <v-list density="compact" min-width="240">
          <v-list-item prepend-icon="mdi-star-four-points-outline" :title="t('apc_abilities')" data-testid="chat-abilities-open" @click="chat.view = 'abilities'" />
          <v-list-item v-if="chat.abilities?.telegram" :title="t('apc_tg')" data-testid="chat-telegram-open" @click="chat.view = 'telegram'">
            <template #prepend><v-icon class="opacity-100"><img :src="TELEGRAM_LOGO_URL" alt="" width="22" height="22" /></v-icon></template>
          </v-list-item>
          <v-list-item :prepend-icon="chat.plain ? 'mdi-emoticon-happy-outline' : 'mdi-emoticon-neutral-outline'" :title="t(chat.plain ? 'apc_mascot_show' : 'apc_mascot_hide')" data-testid="chat-plain" @click="chat.setPlain(!chat.plain)" />
          <v-list-item v-if="chat.chat?.title" prepend-icon="mdi-delete-outline" :title="t('apc_delete')" @click="removing = chat.chat" />
          <v-divider class="my-1" />
          <v-list-item class="text-medium-emphasis" density="compact" :subtitle="t('apc_shortcut', { keys: shortcut })" />
        </v-list>
      </v-menu>
      <v-btn icon variant="text" size="small" :aria-label="t('apc_close')" :title="t('apc_close')" data-testid="chat-close" @click="emit('close')"><v-icon size="20">{{ full ? 'mdi-close' : 'mdi-chevron-double-right' }}</v-icon></v-btn>
    </header>

    <ChatNews v-if="chat.tidings[0] && !tourView && view !== 'history'" class="chat-told" :news="chat.tidings[0]" :others="chat.tidings.length - 1" @open="openNews" @close="chat.hush()" />
    <ChatHistory v-if="view === 'history'" ref="history" @remove="removing = $event" />
    <ChatAbilities v-else-if="view === 'abilities'" />
    <ChatTelegram v-else-if="view === 'telegram'" />

    <template v-else>
      <div ref="list" class="chat-list" tabindex="-1" @scroll.passive="onScroll">
        <div v-if="chat.loading" class="chat-list__wait"><v-progress-circular indeterminate size="24" width="3" color="primary" :aria-label="t('apc_loading')" /></div>
        <div v-else-if="chat.loadFailed" class="chat-list__wait" role="alert">
          <p>{{ t('apc_load_failed') }}</p>
          <v-btn variant="tonal" size="small" @click="chat.openChat(chat.chat!.id)">{{ t('apc_retry') }}</v-btn>
        </div>

        <div v-else-if="!chat.messages.length" class="chat-welcome">
          <MascotStage :key="`welcome-${chat.plain}`" ref="stage" class="chat-welcome__stage" :name="mascot" :plain="chat.plain" :first="fresh ? ['enter', 'greet'] : []" @click="pet" />
          <h3>{{ person ? t('apc_welcome', { name: person }) : t('apc_welcome_plain') }}</h3>
          <p v-if="!tourView">{{ t('apc_welcome_text') }}</p>
          <div v-if="canAsk && ideas.length" class="chat-welcome__ideas" role="group" :aria-label="t('apc_try')">
            <button v-for="key in ideas" :key="key" type="button" class="cqa-glow" data-testid="chat-idea" @pointermove="glow" @click="suggest(key)">{{ t(key) }}</button>
          </div>
        </div>

        <template v-else>
          <ChatMessage
            v-for="(message, i) in chat.messages"
            :key="message.id"
            :message="message"
            :actions="chat.actions.filter(action => action.message_id === message.id)"
            :last="i === lastAnswer"
            :can-ask-again="!chat.busy"
            @edit="composer?.edit(message)"
            @again="again(i)"
            @go="emit('go', $event)"
          />
          <!-- The mascot stands under the last message: at work, glad, sorry, or just there. -->
          <div class="chat-live">
            <MascotStage :key="`live-${chat.plain}`" ref="stage" class="chat-live__stage" :name="mascot" :plain="chat.plain" :working="chat.running" @click="pet" />
            <BotWaiting v-if="chat.running" class="chat-live__dots" />
            <p v-if="chat.running" class="chat-live__now" data-testid="chat-now">{{ doing }}</p>
          </div>
        </template>
      </div>

      <ChatComposer ref="composer" :page="page" :closed="!!tourView">
        <Transition name="to-end">
          <button v-if="!chat.atEnd && chat.messages.length" type="button" class="chat-to-end" :aria-label="t(below ? 'apc_to_report' : 'apc_to_end')" :title="t(below ? 'apc_to_report' : 'apc_to_end')" data-testid="chat-to-end" @click="toEnd(true); onScroll()"><v-icon size="20">mdi-arrow-down</v-icon><i v-if="below" class="chat-to-end__new" /></button>
        </Transition>
      </ChatComposer>
    </template>
    <span class="chat-hidden" role="status">{{ said }}</span>

    <v-dialog :model-value="!!removing" max-width="420" @update:model-value="removing = null">
      <v-card class="cqa-dialog" :title="t('apc_delete_ask')">
        <v-card-text>
          <strong>{{ removing?.title || t('apc_untitled') }}</strong>
          <p class="mt-2 mb-0">{{ t('apc_delete_text') }}</p>
          <v-alert v-if="removeFailed" type="error" variant="tonal" density="compact" class="mt-3">{{ removeFailed }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="removing = null">{{ t('apc_cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="chat-delete-confirm" @click="remove">{{ t('apc_delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useTemplateRef, watch, type ComponentPublicInstance } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import ChatAbilities from './ChatAbilities.vue'
import ChatComposer from './ChatComposer.vue'
import ChatHistory from './ChatHistory.vue'
import ChatMessage from './ChatMessage.vue'
import ChatNews from './ChatNews.vue'
import ChatTelegram from './ChatTelegram.vue'
import MascotStage from './MascotStage.vue'
import BotWaiting from '../BotWaiting.vue'
import { chatErrorCode, useAppChatStore } from '../../stores/appChat'
import { glow } from '../../utils/glow'
import { TELEGRAM_LOGO_URL } from '../../utils/notificationProvider'
import { suggestionsFor } from './suggestions'
import type { Chat } from './types'
import { chatError } from './words'

const props = defineProps<{
  mascot: string
  person: string
  /** The open page: its name, its part of the address, and the line that is sent along. */
  page: { title: string; section: string; text: string }
  /** Opened by the person just now, not left open from before. */
  fresh: boolean
  /** Write at once: not on a phone, where the keyboard would cover the greeting. */
  focusFirst: boolean
  /** It fills a phone. */
  full: boolean
  tourView?: 'chat' | 'abilities' | null
}>()
const emit = defineEmits<{ close: []; go: [path: string] }>()

const { t, te } = useI18n()
const chat = useAppChatStore()
const list = useTemplateRef('list')
const composer = useTemplateRef('composer')
const stage = useTemplateRef('stage')
const history = useTemplateRef('history')
const title = useTemplateRef('title')
const back = useTemplateRef<ComponentPublicInstance>('back')

const view = computed(() => props.tourView ?? chat.view)
const heading = computed(() => {
  if (view.value === 'history') return t('apc_history')
  if (view.value === 'abilities') return t('apc_abilities')
  if (view.value === 'telegram') return 'Telegram'
  return chat.chat?.title || t('apc_name')
})
const shortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘ J' : 'Ctrl J'

const canAsk = computed(() => !chat.abilities || chat.abilities.ready)
const ideas = computed(() => suggestionsFor(chat.abilities, props.page.section))
/** The number of the newest answer: it alone can be asked for again. */
const lastAnswer = computed(() => chat.messages.reduce((last, m, i) => (m.role === 'assistant' ? i : last), -1))
const touch = window.matchMedia?.('(pointer: coarse)').matches
/** The box may be on its way: another view of the panel was open. */
const focus = () => { void nextTick(() => composer.value?.focus()) }

/** Asks a suggested question; one that lacks its order, product or person is begun, for the person to finish. */
function suggest(key: string) {
  const begun = key.replace('apc_ask_', 'apc_begin_')
  if (te(begun)) { chat.draft = [chat.draft.trim(), t(begun)].filter(Boolean).join('\n'); focus(); return }
  chat.atEnd = true
  void chat.send(t(key), composer.value?.withPage ? props.page.text : '')
  if (!touch) focus()
}
/** Asks the question of this answer once more. */
function again(index: number) {
  const question = chat.messages.slice(0, index).reverse().find(m => m.role === 'user')
  if (!question) return
  chat.editing = null
  chat.atEnd = true
  void chat.send(question.text, question.page, question.id, '', { mentions: question.mentions })
}

function onEscape(event: KeyboardEvent) {
  if (event.isComposing || document.querySelector('.v-overlay--active')) return
  event.stopPropagation()
  if (chat.editing) composer.value?.cancelEdit()
  else if (chat.view !== 'chat') chat.view = 'chat'
  else emit('close')
}
/** What had the focus is gone: it goes to the field, or where no keyboard may jump up to the heading. */
function refocus() {
  if (chat.view === 'chat' && !touch) focus()
  else void nextTick(() => ((back.value?.$el as HTMLElement | undefined) ?? title.value)?.focus({ preventScroll: true }))
}
/** Where the reader was, for coming back from the history. */
let place = 0
watch(() => chat.view, (view, before) => {
  if (before === 'chat') place = list.value?.scrollTop ?? 0
  refocus()
  if (view === 'chat') void nextTick(() => { if (!chat.atEnd) list.value?.scrollTo?.({ top: place }) })
})
function startNew() {
  chat.newChat()
  focus()
}
function openNews(id: string) {
  void chat.openChat(id)
  refocus() // the notice that was pressed is gone
}

// ---------- Reading ----------
/** A report came below what is being read. */
const below = computed(() => !chat.atEnd && chat.news.some(n => n.id === chat.chat?.id))
function onScroll() {
  const box = list.value
  // A report that waits below is read once all of it shows: the mascot under it need not.
  if (box) chat.atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < (below.value ? 130 : 72)
}
function toEnd(smooth = false) {
  const box = list.value
  box?.scrollTo?.({ top: box.scrollHeight, behavior: smooth && !window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'auto' })
}
/** To the newest message. An answer longer than the view is read from its question on. */
function toNewest() {
  const box = list.value, shown = box?.querySelectorAll<HTMLElement>('.chat-message')
  // A report is asked by nobody just before it: it is read from its own top.
  const answer = shown?.[shown.length - 1], question = newest()?.role === 'report' ? answer : shown?.[shown.length - 2]
  if (box && question && answer && chat.messages.at(-1)?.status !== 'running' && answer.offsetHeight > box.clientHeight - 60) {
    box.scrollTo?.({ top: box.scrollTop + question.getBoundingClientRect().top - box.getBoundingClientRect().top - 12 })
  } else toEnd()
}
// Only what is new moves the view: a card that is confirmed stays where it was pressed.
const newest = () => chat.messages.at(-1)
watch([() => newest()?.id, () => newest()?.status, () => newest()?.steps?.length, () => newest()?.charts?.length, () => chat.actions.length, () => chat.view, () => chat.called], async () => {
  if (!chat.atEnd || chat.view !== 'chat') return
  await nextTick()
  toNewest()
})
watch(() => chat.chat?.id, () => { chat.atEnd = true })

const doing = computed(() => {
  const step = chat.messages.at(-1)?.steps?.at(-1)
  if (!step) return t('apc_thinking')
  return t(step.status === 'running' ? 'apc_looking' : 'apc_writing')
})
/** Read out once, when the whole answer is there. */
const said = ref('')
watch(() => chat.running, running => {
  if (running) said.value = ''
  else if (chat.messages.at(-1)?.status === 'done') said.value = t('apc_answered')
})

watch(() => newest()?.id, (_, before) => {
  const report = newest()?.report
  // Not in a chat that is just being opened.
  if (report && before) said.value = t('apc_report_said', { agent: report.agent || t('apc_f_agent') })
})

// ---------- The mascot ----------
watch(() => chat.pulse, pulse => {
  if (pulse && ['happy', 'sad'].includes(pulse.mood)) stage.value?.play(pulse.mood as 'happy' | 'sad')
})
const pet = () => stage.value?.play('petted')

// ---------- Deleting ----------
const removing = ref<Chat | null>(null)
const deleting = ref(false)
const removeFailed = ref('')
let asker: Element | null = null
watch(removing, now => {
  removeFailed.value = ''
  if (now) { asker = document.activeElement; return }
  // Back to the button that asked, if it is still there.
  setTimeout(() => {
    if (asker instanceof HTMLElement && asker.isConnected && asker !== document.body && asker.checkVisibility?.() !== false) asker.focus()
    else refocus()
  })
})
async function remove() {
  if (!removing.value) return
  deleting.value = true
  removeFailed.value = ''
  try {
    await chat.remove(removing.value.id)
    asker = null // its button goes with the chat
    removing.value = null
    history.value?.reload()
  } catch (error) {
    const code = chatErrorCode(error)
    removeFailed.value = chatError(code === 'turn_running' ? 'delete_busy' : code, { t, te })
  } finally {
    deleting.value = false
  }
}

onMounted(() => {
  chat.atEnd = true
  if (props.focusFirst) focus()
  if (props.full && props.fresh) title.value?.focus({ preventScroll: true })
  toNewest()
})
</script>

<style scoped>
:where(button:not(.v-btn)) { padding: 0; border: 0; background: none; color: inherit; font: inherit; }
/* Small text in red or in the accent needs more contrast than an icon. */
.chat-panel { --chat-error: color-mix(in srgb, rgb(var(--v-theme-error)) 80%, rgb(var(--v-theme-on-surface))); --chat-link: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); position: relative; display: flex; flex: 1; flex-direction: column; min-height: 0; font-family: var(--cqa-font); font-size: 0.9375rem; container: chat / inline-size; }
.chat-head { display: flex; flex: none; align-items: center; gap: 2px; min-height: 60px; padding: 8px 8px 8px 14px; border-bottom: 1px solid var(--cqa-line); }
.chat-head__title { flex: 1; min-width: 0; margin-inline: 10px 4px; }
.chat-head h2 { margin: 0; outline: none; overflow: hidden; font-size: 0.9688rem; font-weight: 650; line-height: 1.35; text-overflow: ellipsis; white-space: nowrap; }
.chat-head small { display: block; overflow: hidden; color: var(--cqa-muted); font-size: 0.75rem; text-overflow: ellipsis; white-space: nowrap; }

.chat-head__new { position: absolute; top: 5px; right: 5px; width: 9px; height: 9px; border: 1.5px solid rgb(var(--v-theme-surface)); border-radius: 50%; background: rgb(var(--v-theme-primary)); }
.chat-told { flex: none; padding: 2px 8px 2px 16px; border-bottom: 1px solid var(--cqa-line); background: rgba(var(--v-theme-primary), 0.07); }

.chat-list { display: flex; flex: 1; flex-direction: column; gap: 10px; min-height: 0; padding: 18px 16px 8px; overflow-y: auto; overscroll-behavior: contain; outline: none; }
.chat-list__wait { display: grid; flex: 1; place-content: center; justify-items: center; gap: 12px; color: var(--cqa-muted); }
.chat-list__wait p { margin: 0; }

.chat-welcome { display: grid; justify-items: center; margin-block: auto; padding: 4px 4px 12px; text-align: center; }
.chat-welcome__stage { width: 220px; height: 220px; cursor: pointer; }
.chat-welcome h3 { margin: 4px 0 0; font-size: 1.1875rem; font-weight: 650; line-height: 1.35; }
.chat-welcome p { max-width: 44ch; margin: 8px 0 0; color: var(--cqa-muted); font-size: 0.875rem; }
.chat-welcome__ideas { display: grid; gap: 8px; width: 100%; max-width: 460px; margin-top: 20px; }
.chat-welcome__ideas button { min-height: 44px; padding: 10px 14px; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); font-size: 0.9063rem; text-align: start; cursor: pointer; transition: border-color 0.2s, transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1); }
.chat-welcome__ideas button:hover { border-color: rgba(var(--v-theme-primary), 0.45); transform: translateY(-1px); }
@container chat (min-width: 520px) { .chat-welcome__ideas { grid-template-columns: 1fr 1fr; } }

.chat-live { display: flex; flex: none; align-items: center; gap: 4px; margin: 0 0 0 -12px; }
.chat-live__stage { flex: none; width: 100px; height: 100px; cursor: pointer; }
.chat-live__dots { margin-inline-end: 6px; }
.chat-live__now {
  margin: 0;
  background: linear-gradient(90deg, var(--cqa-muted) 35%, rgb(var(--v-theme-on-surface)) 50%, var(--cqa-muted) 65%) 0 0 / 220% 100%;
  background-clip: text;
  color: transparent;
  font-size: 0.875rem;
  animation: chat-shine 1.9s linear infinite;
}
@keyframes chat-shine { from { background-position: 110% 0; } to { background-position: -110% 0; } }

.chat-to-end { position: absolute; bottom: calc(100% + 8px); left: 50%; display: grid; place-items: center; width: 36px; height: 36px; margin-left: -18px; border: 1px solid var(--cqa-line); border-radius: 50%; background: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float); cursor: pointer; }
.to-end-enter-active, .to-end-leave-active { transition: opacity 0.18s, transform 0.18s; }
.chat-to-end__new { position: absolute; top: -1px; right: -1px; width: 11px; height: 11px; border: 2px solid rgb(var(--v-theme-surface)); border-radius: 50%; background: rgb(var(--v-theme-primary)); }
.to-end-enter-from, .to-end-leave-to { opacity: 0; transform: translateY(8px); }


.chat-panel button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }

@media (pointer: coarse) {
  .chat-head .v-btn { width: 40px; height: 40px; }
  .chat-to-end { width: 44px; height: 44px; margin-left: -22px; }
}

.chat-hidden { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
@media (prefers-reduced-motion: reduce) {
  .chat-live__now { background: none; color: var(--cqa-muted); animation: none; }
  .chat-welcome__ideas button, .to-end-enter-active, .to-end-leave-active { transition: none; }
}
</style>
