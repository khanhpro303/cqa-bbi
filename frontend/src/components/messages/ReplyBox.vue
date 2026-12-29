<!--
  Where the customer is answered. It wears the colors of the app the customer sees;
  tag an agent with "@" and it changes to the colors of CQA: from then on what is
  written is work for the agent, and the customer sees none of it. It only changes
  back when the person says so, or the box is empty: words meant for a colleague must
  not reach a customer because a tag was deleted.
-->
<template>
  <footer ref="foot" class="reply" :class="{ 'is-internal': draft.internal, 'is-shut': shut }">
    <Transition name="flip" mode="out-in">
      <div v-if="draft.internal" key="in" class="reply-line" role="status" data-testid="reply-internal">
        <v-icon size="15" aria-hidden="true">mdi-eye-off-outline</v-icon>
        <strong>{{ t('msg_reply_internal') }}</strong>
        <button type="button" data-testid="reply-to-customer" @click="toCustomer">{{ t(shut ? 'cancel' : 'msg_reply_back') }}</button>
      </div>
      <div v-else-if="shut" key="shut" class="reply-line is-why" data-testid="reply-shut">
        <img v-if="rules?.account" :src="ZALO_LOGO_URL" alt="" width="16" height="16">
        <v-icon v-else size="16" aria-hidden="true">mdi-lock-outline</v-icon>
        <span>{{ why }}</span>
        <AccountSwitch v-if="store.otherAccounts.length" shut :accounts="store.otherAccounts" @pick="emit('account', $event)" />
        <button v-else type="button" @click="emit('ask')"><v-icon size="15" aria-hidden="true">mdi-source-branch</v-icon>{{ t('msg_ask_agent') }}</button>
      </div>
      <div v-else key="out" class="reply-line">
        <v-icon size="15" aria-hidden="true">mdi-eye-outline</v-icon>
        <span>{{ rules?.sender_name ? t('msg_reply_as', { name: rules.sender_name }) : t('msg_reply_seen') }}</span>
        <AccountSwitch v-if="rules?.account" :label="zaloAccountLabel(rules.account, rules.account_owner, t)" :accounts="store.otherAccounts" @pick="emit('account', $event)" />
        <button v-if="fromThread" type="button" class="reply-from" :title="t('msg_reply_from_remove')" @click="write({ thread: '' })">
          <v-icon size="13" aria-hidden="true">mdi-source-branch</v-icon><span>{{ fromThread }}</span><v-icon size="13" aria-hidden="true">mdi-close</v-icon>
        </button>
      </div>
    </Transition>

    <template v-if="!shut || draft.internal">
      <p v-if="problem" class="reply-problem" role="alert"><v-icon size="16" aria-hidden="true">mdi-alert-circle-outline</v-icon>{{ problem }}</p>
      <ChatTagger ref="tagger" :mentions="draft.mentions" @pick="tag" />
      <form ref="box" class="reply-box" @submit.prevent="submit" @click="onBox">
        <textarea
          ref="field"
          :value="draft.text"
          rows="1"
          :placeholder="placeholder"
          :aria-label="draft.internal ? t('msg_reply_internal') : t('msg_reply_label', { name: customer })"
          :aria-autocomplete="canTag ? 'list' : undefined"
          :aria-controls="tagger?.isOpen ? tagger.listId : undefined"
          :aria-activedescendant="tagger?.option"
          enterkeyhint="send"
          data-guide="messages-reply"
          data-testid="reply-input"
          @input="onInput"
          @click="look"
          @blur="tagger?.hide()"
          @paste="onPaste"
          @keydown="onKey"
        />
        <ChatFiles class="reply-files" :files="draft.files.map(f => ({ id: '', name: f.name, size: f.size }))" removable @remove="detach" />
        <div class="reply-bar">
          <input ref="picker" type="file" multiple hidden :accept="accept.join(',')" data-testid="reply-files-input" @change="choose" />
          <button v-if="maxFiles" type="button" :aria-label="t('msg_reply_attach')" :title="t('msg_reply_attach')" data-testid="reply-attach" @click="picker?.click()"><v-icon size="20">mdi-paperclip</v-icon></button>
          <button v-if="canTag" type="button" :aria-label="t('msg_reply_tag')" :title="t('msg_reply_tag')" data-testid="reply-tag" @mousedown.prevent @click="startTag"><v-icon size="20">mdi-at</v-icon></button>
          <small v-if="tooLong" role="alert">{{ t('msg_reply_long', { count: length.toLocaleString(locale), max: max.toLocaleString(locale) }) }}</small>
          <v-spacer />
          <button type="submit" class="reply-send" :disabled="!canSend" :title="t(draft.internal ? 'msg_reply_open_thread' : 'msg_reply_send')" data-testid="reply-send">
            <span>{{ t(draft.internal ? 'msg_reply_open_thread' : 'msg_reply_send') }}</span>
            <v-icon size="19" aria-hidden="true">{{ draft.internal ? 'mdi-source-branch' : 'mdi-send' }}</v-icon>
          </button>
        </div>
      </form>
    </template>
  </footer>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NO_REPLY, useConversationStore, type ReplyDraft } from '../../stores/conversations'
import { useChatHere } from '../../stores/appChat'
import { ATTACH_EXTENSIONS, ATTACH_MAX_BYTES, ATTACH_MAX_FILES, sameFile } from '../agent-tasks/giveTask'
import { ZALO_LOGO_URL, zaloAccountLabel } from '../../utils/channel'
import ChatFiles from '../app-chat/ChatFiles.vue'
import ChatTagger from '../app-chat/ChatTagger.vue'
import { agentsLike, type Tag } from '../app-chat/tagging'
import type { ChatAgent } from '../app-chat/types'
import AccountSwitch from './AccountSwitch.vue'

const props = defineProps<{ conversationId: string; customer: string; /** The app the customer writes in. */ app: string }>()
const emit = defineEmits<{
  /** To the customer. */
  send: [draft: ReplyDraft]
  /** To an agent, in a thread of its own. */
  work: [draft: ReplyDraft]
  /** Begin a thread without words. */
  ask: []
  /** Write with another account, in the conversation that one has with the group. */
  account: [conversationId: string]
}>()
const { t, te, locale } = useI18n()
const store = useConversationStore()
const chat = useChatHere()
const field = useTemplateRef('field')
const tagger = useTemplateRef('tagger')
const picker = useTemplateRef('picker')
const box = useTemplateRef('box')

const rules = computed(() => store.send)
/** Nothing can go to the customer, by the word of the server. Until it has spoken the box is there. */
const shut = computed(() => rules.value?.allowed === false)
const why = computed(() => {
  const { reason, account_owner: name = '' } = rules.value ?? {}
  const key = `msg_shut_${reason === 'staff_account' && !name ? 'nobodys_account' : reason}`
  return t(te(key) ? key : 'msg_shut_unsupported', { app: props.app, name })
})
const draft = computed(() => store.drafts[props.conversationId] ?? NO_REPLY)
const write = (change: Partial<ReplyDraft>) => { store.writeDraft(props.conversationId, change) }
const fromThread = computed(() => (draft.value.thread ? store.threads.find(thread => thread.id === draft.value.thread)?.title || t('msg_work_one') : ''))

const max = computed(() => (draft.value.internal ? chat.abilities?.max_text : rules.value?.max_text) || 2000)
const length = computed(() => [...draft.value.text].length)
const tooLong = computed(() => length.value > max.value)
const canSend = computed(() => (!!draft.value.text.trim() || (!draft.value.internal && draft.value.files.length > 0)) && !tooLong.value && (draft.value.internal || !!rules.value?.allowed))
const touch = window.matchMedia?.('(pointer: coarse)').matches
const placeholder = computed(() => (draft.value.internal ? t('msg_reply_hint_internal')
  : t(canTag.value && !touch ? 'msg_reply_hint_tag' : 'msg_reply_hint', { name: props.customer })))

/** What was typed on behind an "@"; an address (ke@bbi.vn) has none. */
const named = () => [...draft.value.text.matchAll(/(?<![\p{L}\p{M}\p{N}._-])@([\p{L}\p{N}][\p{L}\p{M}\p{N}_-]*)/gu)].map(([, word]) => word!)
/** The person said that these are for the customer. */
let forCustomer = new Set<string>()
/** An "@" that was typed on without choosing an agent, with the beginning of a name of one, or while nobody knows their names: this is hardly for the customer. */
function looksInternal(): boolean {
  const words = named().filter(word => !forCustomer.has(word))
  if (!words.length) return false
  if (!chat.abilities || (canTag.value && !chat.agents)) { askWho(); return true }
  return canTag.value && words.some(word => agentsLike(chat.agents!, word).length > 0)
}
/** Whom the person can tag was not told yet, or the asking failed. */
function askWho() {
  if (!chat.abilities) void chat.loadAbilities()
  if (!chat.agents) void chat.loadAgents()
}

function submit() {
  if (!canSend.value) return
  if (!draft.value.internal && looksInternal()) { write({ internal: true, thread: '' }); sift(); return }
  forCustomer = new Set()
  const said = { ...draft.value }
  tagger.value?.hide()
  problem.value = ''
  store.writeDraft(props.conversationId, NO_REPLY)
  if (said.internal) emit('work', said)
  else emit('send', said)
  void fit()
}
function toCustomer() {
  if (shut.value) { write(NO_REPLY); return }
  forCustomer = new Set(named())
  write({ internal: false, anchor: '' })
  sift()
  focus()
}

// ---------- Files ----------
const problem = ref('')
const maxFiles = computed(() => (draft.value.internal ? ATTACH_MAX_FILES : rules.value?.max_files ?? 0))
/** By extension: ".jpg". */
const accept = computed<readonly string[]>(() => (draft.value.internal ? ATTACH_EXTENSIONS : rules.value?.accept ?? []))
const MB = 1024 * 1024
const maxBytes = computed(() => (draft.value.internal ? ATTACH_MAX_BYTES : (rules.value?.max_file_mb ?? 0) * MB))
/** Why a file cannot go along with the others; '' when it can. */
function refusal(file: File, others: File[]): string {
  if (others.length >= maxFiles.value) return t('msg_file_many', { max: maxFiles.value })
  if (!accept.value.some(kind => file.name.toLowerCase().endsWith(kind))) return t('msg_file_kind', { name: file.name })
  if (!file.size) return t('msg_file_empty', { name: file.name })
  if (file.size > maxBytes.value) return t('msg_file_large', { name: file.name, max: Math.round(maxBytes.value / MB) })
  const most = draft.value.internal ? 0 : rules.value?.max_total_mb ?? 0
  return most && others.reduce((sum, other) => sum + other.size, file.size) > most * MB ? t('msg_file_total', { max: most }) : ''
}
function attach(chosen: File[], there: readonly File[] = draft.value.files) {
  problem.value = ''
  const files = [...there]
  for (const file of chosen) {
    if (files.some(old => sameFile(old, file))) continue
    const why = refusal(file, files)
    if (why) problem.value ||= why
    else files.push(file)
  }
  write({ files })
}
/** The words are for the other one now, who may take other files. */
const sift = () => { if (draft.value.files.length) attach(draft.value.files, []) }
function detach(index: number) {
  problem.value = ''
  write({ files: draft.value.files.filter((_, i) => i !== index) })
  if (!touch) focus()
}
function choose(event: Event) {
  const input = event.target as HTMLInputElement
  attach(Array.from(input.files ?? []))
  input.value = '' // the same file can be chosen again
  if (!touch) focus()
}
function onPaste(event: ClipboardEvent) {
  const files = Array.from(event.clipboardData?.files ?? [])
  // Copied cells come as text and as a picture of them: the text is meant.
  if (!files.length || event.clipboardData?.getData('text/plain')) return
  event.preventDefault()
  attach(files)
}

// ---------- Tagging an agent ----------
const canTag = computed(() => !!chat.abilities?.ready && chat.abilities.tools.some(({ name }) => name === 'my_assistant_work' || name === 'give_agent_work'))
function look() { if (canTag.value && field.value) tagger.value?.look(field.value) }
function onInput(event: Event) {
  const text = (event.target as HTMLTextAreaElement).value
  // An empty box is meant for nobody: it is the customer's again.
  write({ text, ...(text || draft.value.files.length ? {} : { internal: false, mentions: [], anchor: '', thread: '' }) })
  void fit()
  if (!chat.abilities && text.includes('@')) askWho()
  look()
}
/** Puts words into the field at a place, with the caret after them. */
function put(from: number, to: number, words: string, change: Partial<ReplyDraft> = {}) {
  const value = field.value?.value ?? draft.value.text
  const text = value.slice(0, from) + words + value.slice(to)
  write({ ...change, text })
  if (field.value) field.value.value = text // a keyboard that builds words keeps the old text otherwise
  void fit()
  void nextTick(() => {
    field.value?.focus({ preventScroll: true })
    field.value?.setSelectionRange(from + words.length, from + words.length)
    look()
  })
}
function startTag() {
  const input = field.value
  if (!input) return
  const at = document.activeElement === input ? input.selectionStart : input.value.length
  put(at, at, at && !/\s/.test(input.value[at - 1]!) ? ' @' : '@')
}
function tag(agent: ChatAgent, { from, query }: Tag) {
  const { id, name, personal } = agent
  put(from, from + 1 + query.length, `@${name} `, {
    internal: true, thread: '',
    mentions: [...draft.value.mentions.filter(m => m.id !== id && m.name !== name), { id, name, personal }],
  })
  sift()
}

// ---------- Writing ----------
/** The whole box is the field: a press beside the words, between the buttons, writes too. */
function onBox(event: MouseEvent) {
  if (!(event.target as HTMLElement).closest('textarea, button, a, input')) field.value?.focus({ preventScroll: true })
}
function onKey(event: KeyboardEvent) {
  if (tagger.value?.onKey(event)) return
  // The caret moves once the key is done.
  if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) setTimeout(look)
  // Enter ends a word in some keyboards (Telex and the like), and is a new line on a phone.
  if (event.key !== 'Enter' || event.shiftKey || event.isComposing || event.keyCode === 229 || touch) return
  event.preventDefault()
  submit()
}
/** As high as its words, and it grows there rather than jumps. */
async function fit() {
  await nextTick()
  const input = field.value
  if (!input) return
  const was = input.style.height
  input.style.transition = 'none'
  input.style.height = 'auto'
  const height = `${Math.min(input.scrollHeight, 200)}px`
  input.style.height = was || height
  void input.offsetHeight
  input.style.transition = ''
  input.style.height = height
}
function focus() {
  const input = field.value
  // Nothing can be written: what can be done instead.
  if (!input) { foot.value?.querySelector('button')?.focus({ preventScroll: true }); return }
  input.focus({ preventScroll: true })
  input.setSelectionRange(input.value.length, input.value.length)
}
/** Words from elsewhere (an agent's answer) stand in it now, for the person to read over. */
function taken() {
  problem.value = ''
  forCustomer = new Set()
  void fit()
  void nextTick(() => { if (!touch) focus() })
}
watch(() => props.conversationId, () => { problem.value = ''; forCustomer = new Set(); void fit() })
/** What was written came along from another conversation, and its files may be too many for this one. */
function moved() { if (rules.value && !shut.value) sift() }
onMounted(() => { void fit() })

/** The round buttons in the corner stand above the box, not on its send button (ChatLauncher.vue, TestLauncher.vue). */
const lift = (value: string) => { document.documentElement.style.setProperty('--cqa-lift', value) }
const foot = useTemplateRef('foot')
const height = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => {
  if (foot.value) lift(`${Math.round(foot.value.offsetHeight) + 36}px`)
})
onMounted(() => { if (foot.value) height?.observe(foot.value) })
onBeforeUnmount(() => { height?.disconnect(); lift('0px') })
defineExpose({ focus, attach, taken, moved, box, shut })
</script>

<style scoped>
.reply {
  /* The tone of the box: the app's own, or the one of CQA. */
  --reply-tone: var(--thread-accent);
  position: relative;
  flex: none;
  padding: 0 12px 12px;
  border-block-start: 1px solid var(--cqa-line);
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  transition: background-color 0.35s ease;
}
.reply.is-internal { --reply-tone: rgb(var(--v-theme-primary)); background: color-mix(in srgb, rgb(var(--v-theme-primary)) 6%, rgb(var(--v-theme-surface))); }
.reply.is-shut:not(.is-internal) { padding-block-end: 0; }
.reply::before {
  content: '';
  position: absolute;
  inset: -1px 0 auto;
  block-size: 2px;
  background: rgb(var(--v-theme-primary));
  transform: scaleX(0);
  transform-origin: 0 50%;
  transition: transform 0.45s cubic-bezier(0.2, 0.8, 0.2, 1);
}
.reply.is-internal::before { transform: none; }

.reply-line { display: flex; align-items: center; gap: 6px; min-block-size: 34px; padding-inline: 6px; color: var(--cqa-muted); font-size: 0.7813rem; line-height: 1.4; }
.reply-line > span { min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.reply-line > .v-icon { flex: none; }
.reply-line button { display: inline-flex; flex: none; align-items: center; gap: 5px; min-block-size: 26px; margin-inline-start: auto; padding: 2px 8px; border: 0; border-radius: 8px; background: none; color: var(--reply-tone); font: inherit; font-weight: 600; cursor: pointer; }
.reply-line button:hover { background: var(--cqa-tint); }
.is-internal .reply-line { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 78%, rgb(var(--v-theme-on-surface))); }
.reply-line.is-why { min-block-size: 52px; gap: 8px; }
.reply-line.is-why > span { padding-block: 8px; white-space: normal; }
.reply-line.is-why > img { flex: none; border-radius: 4px; }
.reply-line.is-why button { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); }
.reply-line .reply-from { max-inline-size: 45%; background: rgba(var(--v-theme-primary), 0.08); color: color-mix(in srgb, rgb(var(--v-theme-primary)) 78%, rgb(var(--v-theme-on-surface))); }
.reply-from span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.reply-problem { display: flex; align-items: center; gap: 6px; margin: 0 6px 8px; color: color-mix(in srgb, rgb(var(--v-theme-error)) 80%, rgb(var(--v-theme-on-surface))); font-size: 0.8125rem; }

.reply-box { padding: 6px; cursor: text; border: 1px solid rgba(var(--v-theme-on-surface), 0.16); border-radius: 18px; background: rgb(var(--v-theme-surface)); transition: border-color 0.25s ease, box-shadow 0.25s ease; }
.reply-box:focus-within { border-color: color-mix(in srgb, var(--reply-tone) 70%, transparent); box-shadow: 0 0 0 3px color-mix(in srgb, var(--reply-tone) 13%, transparent); }
textarea { display: block; inline-size: 100%; max-block-size: 200px; padding: 6px 8px 4px; border: 0; outline: 0; background: none; color: inherit; font: inherit; font-size: 0.9375rem; line-height: 1.5; resize: none; transition: height 0.18s cubic-bezier(0.2, 0.8, 0.2, 1); }
textarea::placeholder { overflow: hidden; color: var(--cqa-muted); opacity: 1; text-overflow: ellipsis; white-space: nowrap; }
.reply :deep(.chat-tagger) { inset-inline-end: auto; inline-size: min(420px, 100% - 24px); }
.reply-files { margin: 4px 2px 8px; --chat-link: var(--reply-tone); }
.reply-bar { display: flex; align-items: center; gap: 2px; min-block-size: 36px; }
.reply-bar small { padding-inline: 6px; color: color-mix(in srgb, rgb(var(--v-theme-error)) 80%, rgb(var(--v-theme-on-surface))); font-size: 0.7813rem; }
.reply-bar button { display: grid; flex: none; place-items: center; inline-size: 34px; block-size: 34px; padding: 0; border: 0; border-radius: 50%; background: none; color: var(--cqa-muted); font: inherit; cursor: pointer; transition: background-color 0.2s ease, color 0.2s ease; }
.reply-bar button:hover { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
.reply button:focus-visible { outline: 2px solid var(--reply-tone); outline-offset: 2px; }
.reply-bar .reply-send { display: flex; align-items: center; gap: 8px; inline-size: auto; padding: 0 14px 0 16px; border-radius: 17px; background: var(--reply-tone); color: rgb(var(--v-theme-surface)); font-size: 0.8438rem; font-weight: 650; transition: background-color 0.3s ease, opacity 0.2s ease, transform 0.15s ease; }
.reply-bar .reply-send:hover { background: var(--reply-tone); color: rgb(var(--v-theme-surface)); }
.is-internal .reply-bar .reply-send { color: rgb(var(--v-theme-on-primary)); }
.reply-bar .reply-send:active { transform: scale(0.96); }
.reply-bar .reply-send:disabled { opacity: 0.4; transform: none; cursor: default; }
.reply-send .v-icon { transition: transform 0.35s cubic-bezier(0.2, 0.8, 0.2, 1); }
.reply-send:not(:disabled):hover .v-icon { transform: translateX(2px); }

.flip-enter-active, .flip-leave-active { transition: opacity 0.16s ease, transform 0.22s cubic-bezier(0.2, 0.8, 0.2, 1); }
.flip-enter-from { opacity: 0; transform: translateY(8px); }
.flip-leave-to { opacity: 0; transform: translateY(-8px); }
/* The way out stands under the reason, which needs the width. */
@container conversation (max-width: 480px) {
  .reply-line.is-why { flex-wrap: wrap; row-gap: 0; padding-block-end: 8px; }
  .reply-line.is-why > span { flex: 1 1 calc(100% - 24px); padding-block-end: 2px; }
}
/* On a phone all of it is one row, as in the chat apps: the room goes to the messages. */
@container conversation (max-width: 600px) {
  .reply { padding: 0 8px 8px; }
  .reply-box { display: grid; grid-template-columns: auto auto minmax(0, 1fr) auto; align-items: end; padding: 4px; border-radius: 26px; }
  .reply-bar { display: contents; }
  .reply-bar > .v-spacer { display: none; }
  .reply-files { grid-area: 1 / 1 / auto / -1; margin: 4px 6px 6px; }
  [data-testid='reply-attach'] { grid-area: 2 / 1; }
  [data-testid='reply-tag'] { grid-area: 2 / 2; }
  /* Over the keyboard a longer text scrolls in itself, or it would push the send button out. */
  textarea { grid-area: 2 / 3; align-self: center; max-block-size: 112px; }
  .reply-bar .reply-send { grid-area: 2 / 4; justify-content: center; inline-size: 42px; block-size: 42px; padding: 0; border-radius: 50%; }
  .reply-send span { position: absolute; inline-size: 1px; block-size: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
  .reply-bar small { grid-area: 3 / 1 / auto / -1; padding-block-end: 4px; }
}
@media (pointer: coarse) {
  /* Smaller than 16px and a phone zooms into the field. */
  textarea { font-size: 16px; }
  .reply-bar button { inline-size: 42px; block-size: 42px; }
  .reply-bar .reply-send { border-radius: 21px; }
  .reply-line button { min-block-size: 40px; }
}
@media (prefers-reduced-motion: reduce) {
  .reply, .reply::before, .reply-box, textarea, .reply-send, .reply-send .v-icon, .flip-enter-active, .flip-leave-active { transition: none !important; }
}
</style>
