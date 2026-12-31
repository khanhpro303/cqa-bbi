<!--
  The box to write in, for the in-app chat and for a thread beside a customer's
  conversation: words, typed or spoken, files, "@" for an agent, what waits for
  its turn. The slot stands above it, inside the same frame.
-->
<template>
  <footer class="chat-foot">
    <slot />
    <p v-if="problem" class="chat-foot__problem" role="alert">
      <v-icon size="16" aria-hidden="true">mdi-alert-circle-outline</v-icon>{{ chatError(problem, { t, te }, chat.problemFile) }}
    </p>
    <div v-if="unheard" class="chat-foot__problem" role="alert" data-testid="chat-voice-problem">
      <v-icon size="16" aria-hidden="true">mdi-microphone-off</v-icon>
      <span>{{ chatError(unheard, { t, te }) }}</span>
      <button v-if="voice.kept" type="button" data-testid="chat-voice-retry" @click="voice.retry()">{{ t('apc_retry') }}</button>
      <button type="button" data-testid="chat-voice-drop" @click="voice.drop()">{{ t('apc_voice_drop') }}</button>
    </div>
    <div v-if="chat.waiting" class="chat-foot__queued">
      <v-icon size="16" aria-hidden="true">mdi-clock-outline</v-icon>
      <span><strong>{{ t('apc_queued') }}</strong> {{ chat.waiting.text || chat.waiting.files.map(f => f.name).join(', ') }}</span>
      <button type="button" @click="chat.unqueue(); focusNext()">{{ t('apc_queued_edit') }}</button>
    </div>
    <ChatTagger ref="tagger" @pick="tag" />
    <form ref="form" class="chat-box" :class="{ 'is-editing': chat.editing, 'is-dropping': dropping }" @submit.prevent="submit" @keydown.esc="onEscape">
      <div v-if="chat.editing" class="chat-box__chip is-editing">
        <v-icon size="15" aria-hidden="true">mdi-pencil-outline</v-icon><span>{{ t('apc_editing') }}</span>
        <button type="button" @click="cancelEdit">{{ t('apc_cancel') }}</button>
      </div>
      <div v-else-if="page.text && withPage" class="chat-box__chip" data-guide="chat-page">
        <v-icon size="15" aria-hidden="true">mdi-file-eye-outline</v-icon><span>{{ t('apc_page', { page: page.title }) }}</span>
        <button type="button" :aria-label="t('apc_page_remove')" :title="t('apc_page_remove')" data-testid="chat-page-remove" @click="withPage = false"><v-icon size="15">mdi-close</v-icon></button>
      </div>
      <textarea
        ref="field"
        v-model="text"
        rows="1"
        :placeholder="dropping || chat.running || !placeholder ? t(dropping ? 'apc_attach_drop' : chat.running ? 'apc_placeholder_queue' : canTag ? 'apc_placeholder_tag' : 'apc_placeholder') : placeholder"
        :aria-label="placeholder || t('apc_placeholder')"
        :aria-autocomplete="canTag ? 'list' : undefined"
        :aria-controls="tagger?.isOpen ? tagger.listId : undefined"
        :aria-activedescendant="tagger?.option"
        enterkeyhint="send"
        data-guide="chat-input"
        data-testid="chat-input"
        @input="onInput"
        @click="look"
        @blur="tagger?.hide()"
        @paste="onPaste"
        @keydown="onKey"
        @keydown.enter="onEnter"
      />
      <ChatFiles class="chat-box__files" :files="shownFiles" removable @remove="detach" />
      <p v-if="noFiles" class="chat-box__hint" data-testid="chat-tag-files">{{ t('apc_tag_files', { name: noFiles }) }}</p>
      <!-- While someone speaks, the bar is about that alone. -->
      <div v-if="speaking" class="chat-box__bar" data-testid="chat-voice-bar">
        <button ref="giveUp" type="button" class="chat-box__tool" :aria-label="t('apc_voice_cancel')" :title="t('apc_voice_cancel')" data-testid="chat-voice-cancel" @click="stopSpeaking"><v-icon size="20">mdi-close</v-icon></button>
        <template v-if="voice.phase === 'recording'">
          <i class="chat-voice__dot" aria-hidden="true" />
          <span class="chat-voice__levels" aria-hidden="true"><i v-for="(level, i) in voice.levels" :key="i" :style="{ height: `${Math.round(12 + level * 88)}%` }" /></span>
          <span class="chat-voice__time" data-testid="chat-voice-time">{{ left <= 15 ? t('apc_voice_left', { n: left }) : clockOf(voice.seconds) }}</span>
        </template>
        <span v-else class="chat-voice__state"><v-progress-circular indeterminate size="16" width="2" aria-hidden="true" />{{ t(voice.phase === 'asking' ? 'apc_voice_asking' : 'apc_voice_writing') }}</span>
        <v-spacer />
        <button v-if="voice.phase === 'recording'" ref="spoken" type="button" class="chat-box__go" :aria-label="t('apc_voice_done')" :title="t('apc_voice_done')" data-testid="chat-voice-done" @click="voice.finish()"><v-icon size="20">mdi-check</v-icon></button>
      </div>
      <div v-else class="chat-box__bar">
        <input ref="picker" type="file" multiple hidden :accept="ATTACH_EXTENSIONS.join(',')" data-testid="chat-attach-input" @change="choose" />
        <button type="button" class="chat-box__tool" :aria-label="t('apc_attach')" :title="`${t('apc_attach')}. ${t('apc_attach_hint')}`" data-testid="chat-attach" @click="picker?.click()"><v-icon size="19">mdi-paperclip</v-icon></button>
        <button v-if="canTag" type="button" class="chat-box__tool" :aria-label="t('apc_tag')" :title="t('apc_tag')" data-testid="chat-tag" @mousedown.prevent @click="startTag"><v-icon size="19">mdi-at</v-icon></button>
        <button v-if="page.text && !withPage && !chat.editing" type="button" class="chat-box__add" data-guide="chat-page" :title="t('apc_page_add')" @click="withPage = true"><v-icon size="16" aria-hidden="true">mdi-file-plus-outline</v-icon>{{ page.title }}</button>
        <small v-if="tooLong" class="chat-box__long" role="alert">{{ t('apc_too_long', { max: limit.toLocaleString(locale) }) }}</small>
        <v-spacer />
        <button v-if="chat.abilities?.voice" ref="microphone" type="button" class="chat-box__tool" :disabled="voice.busy" :aria-label="t('apc_voice')" :title="t('apc_voice')" data-guide="chat-voice" data-testid="chat-voice" @mousedown.prevent @click="speak"><v-icon size="20">mdi-microphone-outline</v-icon></button>
        <button v-if="chat.running" type="button" class="chat-box__go is-stop" :aria-label="t('apc_stop')" :title="t('apc_stop')" data-testid="chat-stop" @click="chat.stop()"><v-icon size="18">mdi-stop</v-icon></button>
        <button v-if="!chat.running || written" type="submit" class="chat-box__go" :disabled="!canSend" :aria-label="t('apc_send')" :title="t('apc_send')" data-testid="chat-send"><v-icon size="20">mdi-arrow-up</v-icon></button>
      </div>
    </form>
    <p class="chat-foot__note" :class="{ 'is-heard': heard || elsewhere }" data-testid="chat-note">{{ heard ? t('apc_voice_note') : elsewhere ? t('apc_voice_elsewhere') : note || t('apc_note') }}</p>
    <span class="d-sr-only" role="status">{{ voiceSays }}</span>
  </footer>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatFiles from './ChatFiles.vue'
import ChatTagger from './ChatTagger.vue'
import { useChatHere } from '../../stores/appChat'
import { useVoiceStore } from '../../stores/voice'
import { ATTACH_EXTENSIONS, ATTACH_MAX_FILES, attachRefusal, sameFile } from '../agent-tasks/giveTask'
import { taggedIn, type Tag } from './tagging'
import type { ChatAgent, ChatFile, ChatMessage as Message } from './types'
import { chatError } from './words'

const props = withDefaults(defineProps<{
  /** The open page: its name, and the line that is sent along. */
  page?: { title: string; text: string }
  /** Said in the empty field instead of the usual words, and what the field is called. */
  placeholder?: string
  /** The line under the box, instead of the usual one. */
  note?: string
  /** Where nothing is dropped or picked now (another view of the panel is open). */
  closed?: boolean
}>(), { page: () => ({ title: '', text: '' }), placeholder: '', note: '' })
/** The open page goes along. The panel keeps it while another of its views is open. */
const withPage = defineModel<boolean>('withPage', { default: true })

const { t, te, locale } = useI18n()
const chat = useChatHere()
const field = useTemplateRef('field')
const tagger = useTemplateRef('tagger')
const picker = useTemplateRef('picker')

// ---------- Asking ----------
/** What the field holds: the question being written anew, else the draft. */
const text = computed({ get: () => chat.writing.text, set: value => { chat.write(value.trim() ? { text: value } : { text: value, heard: false }) } })
/** The files that go along: those the question had, and new ones. */
const shownFiles = computed<ChatFile[]>(() => [...(chat.writing.keep ?? []), ...chat.writing.files.map(f => ({ id: '', name: f.name, size: f.size }))])
const written = computed(() => !!text.value.trim() || shownFiles.value.length > 0)
const limit = computed(() => chat.abilities?.max_text || 4000)
const tooLong = computed(() => [...text.value].length > limit.value)
/** Why nothing can be asked at all. */
const blocked = computed(() => (chat.abilities && !chat.abilities.ready ? chat.abilities.problem : ''))
const canAsk = computed(() => !blocked.value)
/** What waited for its turn may come back to a draft that has files of its own. */
const tooMany = computed(() => shownFiles.value.length > ATTACH_MAX_FILES)
const problem = computed(() => chat.problem || blocked.value || (tooMany.value ? 'too_many_files' : ''))
const canSend = computed(() => canAsk.value && !tooLong.value && !chat.loading && !chat.loadFailed && written.value && !tooMany.value && !speaking.value)

async function submit() {
  if (!canSend.value) return
  if (unheard.value && !voice.kept) voice.drop() // typed instead
  const asked = chat.editing, { text: words, files, mentions } = chat.writing
  if (asked) chat.editing = null
  else chat.write({ text: '', files: [], mentions: [], heard: false })
  tagger.value?.hide()
  void fit()
  chat.atEnd = true
  await chat.send(words, asked ? asked.page : withPage.value ? props.page.text : '', asked?.id, '', { files, mentions, keep: asked?.keep })
  void fit()
}

// ---------- Files ----------
/** Adds the files chosen, up to the first that cannot go along. */
function attach(chosen: File[]) {
  chat.problem = chat.problemFile = ''
  const files = [...chat.writing.files], kept = chat.writing.keep ?? []
  for (const file of chosen) {
    if (files.some(f => sameFile(f, file))) continue
    const reason = attachRefusal(file, [...kept, ...files])
    if (reason) {
      chat.problem = reason === 'count' ? 'too_many_files' : `at_file_err_${reason}`
      chat.problemFile = file.name
      break
    }
    files.push(file)
  }
  chat.write({ files })
}
function detach(index: number) {
  const { keep = [], files } = chat.writing
  chat.problem = chat.problemFile = ''
  if (index < keep.length) chat.write({ keep: keep.filter((_, i) => i !== index) })
  else chat.write({ files: files.filter((_, i) => i !== index - keep.length) })
  if (!touch) focusNext()
}
function choose(event: Event) {
  const input = event.target as HTMLInputElement
  attach(Array.from(input.files ?? []))
  input.value = '' // the same file can be chosen again
  if (!touch) focusNext()
}
function onPaste(event: ClipboardEvent) {
  const files = Array.from(event.clipboardData?.files ?? [])
  // Copied cells come as text and as a picture of them: the text is meant.
  if (!files.length || event.clipboardData?.getData('text/plain')) return
  event.preventDefault()
  attach(files)
}
const dropping = ref(false)
const takesFiles = (event: DragEvent) => !props.closed && !!event.dataTransfer?.types.includes('Files')
function onDrag(event: DragEvent) {
  if (!takesFiles(event)) return
  event.preventDefault()
  dropping.value = true
}
function onDragLeave(event: DragEvent) {
  if (!(event.currentTarget as HTMLElement).contains(event.relatedTarget as Node | null)) dropping.value = false
}
function onDrop(event: DragEvent) {
  dropping.value = false
  if (!takesFiles(event)) return
  event.preventDefault()
  attach(Array.from(event.dataTransfer?.files ?? []))
  focusNext()
}

// ---------- Tagging an agent ----------
const canTag = computed(() => !!chat.abilities?.tools.some(({ name }) => name === 'my_assistant_work' || name === 'give_agent_work'))
/** An agent of the company that is tagged while files are there: it takes none. */
const noFiles = computed(() => (shownFiles.value.length ? taggedIn(text.value, chat.writing.mentions).find(m => !m.personal)?.name : undefined))
function look() { if (canTag.value && field.value) tagger.value?.look(field.value) }
function onInput() { void fit(); look() }
function onKey(event: KeyboardEvent) {
  if (tagger.value?.onKey(event)) return
  // The caret moves once the key is done.
  if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) setTimeout(look)
}
/** Puts words into the field at a place, with the caret after them; `stay` leaves the focus where it is. */
function put(from: number, to: number, words: string, stay = false) {
  const value = field.value?.value ?? text.value
  text.value = value.slice(0, from) + words + value.slice(to)
  // v-model leaves the field alone while a keyboard builds a word, and then reads the old text from it.
  if (field.value) field.value.value = text.value
  void fit()
  void nextTick(() => {
    if (stay) return // choosing a place in the field gives it the focus in some browsers
    field.value?.focus({ preventScroll: true })
    field.value?.setSelectionRange(from + words.length, from + words.length)
    look()
  })
}
function startTag() {
  const box = field.value
  if (!box) return
  const at = document.activeElement === box ? box.selectionStart : box.value.length
  put(at, at, at && !/\s/.test(box.value[at - 1]!) ? ' @' : '@')
}
function tag(agent: ChatAgent, { from, query }: Tag) {
  const { id, name, personal } = agent
  // Of two with one name, the one chosen now is meant.
  chat.write({ mentions: [...chat.writing.mentions.filter(m => m.id !== id && m.name !== name), { id, name, personal }] })
  put(from, from + 1 + query.length, `@${name} `)
}

// ---------- Speaking ----------
const voice = useVoiceStore()
const microphone = useTemplateRef('microphone')
const spoken = useTemplateRef('spoken')
const giveUp = useTemplateRef('giveUp')
const form = useTemplateRef('form')
/** What is said belongs to what is being written here now, not to another chat this box showed before. */
const mine = computed(() => voice.chat === chat && voice.here)
const speaking = computed(() => voice.busy && mine.value)
const unheard = computed(() => (mine.value ? voice.problem : ''))
const elsewhere = computed(() => voice.chat === chat && voice.elsewhere)
const left = computed(() => Math.max(0, Math.ceil(voice.longest - voice.seconds)))
const clockOf = (seconds: number) => `${Math.floor(seconds / 60)}:${String(Math.floor(seconds % 60)).padStart(2, '0')}`
const heard = computed(() => !!chat.writing.heard)
/** Nobody is typing somewhere else, to a customer for one: Enter there would come here and send what nobody read. */
const mayFocus = () => {
  const at = document.activeElement
  return !at || at === document.body || !!form.value?.contains(at)
}
let arrived = false
const voiceSays = ref('')
watch(() => (speaking.value ? (voice.phase === 'recording' && left.value <= 15 ? 'left' : voice.phase) : 'idle'), (now, before) => {
  const key = { asking: 'apc_voice_asking', recording: 'apc_voice_recording', writing: 'apc_voice_writing', left: 'apc_voice_left', idle: '' }[now]
  voiceSays.value = key ? t(key, { n: 15 }) : arrived ? t('apc_voice_ready') : ''
  arrived = false
  // The button that was pressed is gone; Escape is heard only from within.
  void nextTick(() => {
    if (!mayFocus()) return
    if (now === 'recording' && before !== 'left') spoken.value?.focus({ preventScroll: true })
    else if (document.activeElement === field.value || now === 'left') return // somebody writes there
    else if (now !== 'idle') giveUp.value?.focus({ preventScroll: true })
    else (touch ? microphone.value : field.value)?.focus({ preventScroll: true })
  })
})
watch(elsewhere, now => { if (now) voiceSays.value = t('apc_voice_elsewhere') })
watch(text, () => { if (elsewhere.value) voice.elsewhere = false })
function speak() {
  chat.problem = chat.problemFile = ''
  // The press leaves the focus where it was: on a phone its keyboard is in the way, and Enter in another box would send what is written there.
  if (touch || !mayFocus()) (document.activeElement as HTMLElement | null)?.blur()
  void voice.start(chat, chat.abilities?.voice ?? 0)
}
function stopSpeaking() { voice.drop() }
function onEscape(event: KeyboardEvent) {
  if (!speaking.value || event.isComposing) return
  event.preventDefault()
  event.stopPropagation() // it would close the panel
  stopSpeaking()
}
/** Puts spoken words where the caret is, apart from the words around them. */
function putSpoken(words: string) {
  const box = field.value, value = box?.value ?? text.value
  const from = box?.selectionStart ?? value.length, to = box?.selectionEnd ?? from
  const before = from && !/\s/.test(value[from - 1]!) ? ' ' : '', after = to < value.length && !/\s/.test(value[to]!) ? ' ' : ''
  arrived = true
  // On a phone the keyboard would cover what is to be read.
  put(from, to, before + words + after, !mayFocus() || (touch && document.activeElement !== box))
  chat.write({ heard: true })
}
let leave = () => {}
onMounted(() => { leave = voice.attach(chat, putSpoken) })
onBeforeUnmount(() => { leave() })

// ---------- Writing ----------
const touch = window.matchMedia?.('(pointer: coarse)').matches
function onEnter(event: KeyboardEvent) {
  if (event.defaultPrevented) return // it chose from the list
  // Enter ends a word in some keyboards (Telex and the like), and is a new line on a phone.
  if (event.shiftKey || event.isComposing || event.keyCode === 229 || touch) return
  event.preventDefault()
  void submit()
}
async function fit() {
  await nextTick()
  const box = field.value
  if (!box) return
  box.style.height = 'auto'
  box.style.height = `${Math.min(box.scrollHeight, 180)}px`
}
function focus() {
  void fit()
  const box = field.value
  box?.focus({ preventScroll: true })
  box?.setSelectionRange(box.value.length, box.value.length)
}
/** Once what was just written stands in the field. */
const focusNext = () => { void nextTick(focus) }

/** Writes an earlier question anew. */
function edit(message: Message) {
  chat.editing = { id: message.id, page: message.page ?? '', text: message.text, files: [], mentions: message.mentions ?? [], keep: message.files ?? [] }
  focusNext()
}
function cancelEdit() {
  chat.editing = null
  focusNext()
}
onMounted(() => { void fit() })
defineExpose({ focus, edit, cancelEdit, onDrag, onDragLeave, onDrop })
</script>

<style scoped>
:where(button:not(.v-btn)) { padding: 0; border: 0; background: none; color: inherit; font: inherit; }
.chat-foot { position: relative; flex: none; padding: 6px 12px 8px; }
.chat-foot__problem { display: flex; align-items: flex-start; gap: 6px; margin: 0 4px 8px; color: var(--chat-error); font-size: 0.8438rem; }
.chat-foot__problem .v-icon { margin-top: 2px; }
.chat-foot__problem span { flex: 1; min-width: 0; }
.chat-foot__problem button { flex: none; color: var(--chat-link); font-weight: 600; cursor: pointer; }
.chat-foot__queued { display: flex; align-items: center; gap: 8px; margin: 0 4px 8px; color: var(--cqa-muted); font-size: 0.8125rem; }
.chat-foot__queued span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.chat-foot__queued button, .chat-box__chip button:not(:has(.v-icon)) { flex: none; color: var(--chat-link); font-weight: 600; cursor: pointer; }
.chat-foot__note.is-heard { color: rgb(var(--v-theme-on-surface)); }
.chat-foot__note { margin: 6px 4px 0; color: var(--cqa-muted); font-size: 0.7188rem; text-align: center; }

.chat-box { padding: 8px; border: 1px solid rgba(var(--v-theme-on-surface), 0.18); border-radius: 20px; background: rgb(var(--v-theme-surface)); transition: border-color 0.2s, box-shadow 0.2s; }
.chat-box:focus-within { border-color: rgba(var(--v-theme-primary), 0.7); box-shadow: 0 0 0 3px rgba(var(--v-theme-primary), 0.12); }
.chat-box.is-dropping { border-color: rgb(var(--v-theme-primary)); border-style: dashed; background: rgba(var(--v-theme-primary), 0.05); }
.chat-box__files { margin: 2px 2px 8px; }
.chat-box__hint { margin: 0 6px 6px; color: var(--cqa-muted); font-size: 0.78125rem; }
.chat-box__tool { display: grid; flex: none; place-items: center; width: 32px; height: 32px; border-radius: 50%; color: var(--cqa-muted); cursor: pointer; }
.chat-box__tool:disabled { opacity: 0.4; cursor: default; }
.chat-box__tool:not(:disabled):hover { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
.chat-box__chip { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; margin: 0 0 4px; padding: 3px 8px; border-radius: 10px; background: var(--cqa-tint); color: var(--cqa-muted); font-size: 0.78125rem; }
.chat-box__chip.is-editing { display: flex; background: rgba(var(--v-theme-warning), 0.12); color: inherit; }
.chat-box__chip span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.chat-box__chip.is-editing span { white-space: normal; }
.chat-box__chip button { display: grid; place-items: center; min-width: 22px; height: 22px; border-radius: 6px; cursor: pointer; }
.chat-box textarea { display: block; width: 100%; max-height: 180px; padding: 6px 8px; border: 0; outline: 0; background: none; color: inherit; font: inherit; line-height: 1.5; resize: none; }
.chat-box textarea::placeholder { color: var(--cqa-muted); opacity: 1; }
.chat-box__bar { display: flex; align-items: center; gap: 6px; min-height: 34px; }
.chat-box__add { display: inline-flex; align-items: center; gap: 5px; min-width: 0; height: 28px; padding: 0 8px; overflow: hidden; border-radius: 8px; color: var(--cqa-muted); font-size: 0.78125rem; white-space: nowrap; cursor: pointer; }
.chat-box__add:hover { background: var(--cqa-tint); }
.chat-box__long { color: var(--chat-error); font-size: 0.78125rem; }
.chat-box__go { display: grid; flex: none; place-items: center; width: 34px; height: 34px; border-radius: 50%; background: rgb(var(--v-theme-primary)); color: rgb(var(--v-theme-on-primary)); cursor: pointer; transition: transform 0.15s, opacity 0.15s; }
.chat-box__go:hover { transform: scale(1.06); }
.chat-box__go:disabled { opacity: 0.35; transform: none; cursor: default; }
.chat-box__go.is-stop { background: rgba(var(--v-theme-on-surface), 0.86); color: rgb(var(--v-theme-surface)); }
.chat-voice__dot { flex: none; width: 9px; height: 9px; margin-left: 4px; border-radius: 50%; background: rgb(var(--v-theme-error)); animation: chat-voice-dot 1.6s ease-in-out infinite; }
.chat-voice__levels { display: flex; flex: 0 1 140px; align-items: center; gap: 2px; min-width: 0; height: 24px; overflow: hidden; }
.chat-voice__levels i { flex: 0 0 3px; border-radius: 2px; background: rgba(var(--v-theme-on-surface), 0.6); }
.chat-voice__time { flex: none; font-size: 0.875rem; font-variant-numeric: tabular-nums; white-space: nowrap; }
.chat-voice__state { display: inline-flex; align-items: center; gap: 8px; min-width: 0; color: var(--cqa-muted); font-size: 0.875rem; }
@keyframes chat-voice-dot { 50% { opacity: 0.35; } }
.chat-foot button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }

@media (pointer: coarse) {
  /* Smaller than 16px and a phone zooms into the field. */
  .chat-box textarea { font-size: 16px; }
  .chat-box__go, .chat-box__tool { width: 40px; height: 40px; }
  .chat-foot__problem { align-items: center; }
  .chat-box__add, .chat-foot__problem button, .chat-foot__queued button, .chat-box__chip button { min-width: 40px; height: 40px; }
  .chat-box__chip { padding-block: 0; }
}
@media (prefers-reduced-motion: reduce) {
  .chat-box__go { transition: none; }
  .chat-voice__dot { animation: none; }
  .chat-voice__levels { display: none; }
}
</style>
