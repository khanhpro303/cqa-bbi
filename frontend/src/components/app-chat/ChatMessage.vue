<template>
  <article class="chat-message" :class="`is-${message.role}`" data-testid="chat-message">
    <h3 class="chat-hidden">{{ appNotice(message.report?.kind) ? t(appNotice(message.report?.kind)!.from) : message.report ? t('apc_report_from', { agent: message.report.agent || t('apc_f_agent') }) : t(message.role === 'user' ? 'apc_you' : 'apc_name') }}</h3>
    <template v-if="message.role === 'user'">
      <p v-if="message.text" class="chat-message__bubble"><template v-for="(piece, i) in tagPieces(message.text, message.mentions)" :key="i"><strong v-if="piece.tag" class="chat-message__tag">{{ piece.text }}</strong><template v-else>{{ piece.text }}</template></template></p>
      <ChatFiles class="chat-message__files" :files="message.files ?? []" @open="openFile" />
    </template>
    <ChatReport v-else-if="message.report" :report="message.report" @go="emit('go', $event)">
      <!-- eslint-disable-next-line vue/no-v-html -- cleaned in answer.ts -->
      <div v-if="message.text" v-ascii-reveal.chat class="chat-message__words"><div class="chat-answer" @click="follow" v-html="html" /></div>
    </ChatReport>
    <template v-else>
      <ChatSteps :steps="message.steps ?? []" :live="message.status === 'running'" />
      <!-- eslint-disable-next-line vue/no-v-html -- cleaned in answer.ts -->
      <div v-if="message.text" v-ascii-reveal.chat class="chat-message__words"><div ref="body" class="chat-answer" @click="follow" v-html="html" /></div>
      <ChatChart v-for="(chart, i) in message.charts" :key="i" :chart="chart" />
      <p v-if="message.status === 'failed'" class="chat-message__problem">
        <v-icon size="16" aria-hidden="true">mdi-alert-circle-outline</v-icon>{{ chatError(message.error || 'ai_failed', { t, te }) }}
      </p>
      <p v-if="message.status === 'stopped'" class="chat-message__stopped">{{ t('apc_stopped') }}</p>
      <ChatAction v-for="action in actions" :key="action.id" :action="action" />
    </template>
    <!-- What can be done with it where the chat stands. -->
    <slot v-if="message.status !== 'running'" />
    <div v-if="message.status !== 'running'" class="chat-message__tools" :class="{ 'is-last': last || message.report }">
      <time :datetime="message.created_at">{{ dayAndTime(message.created_at, locale) }}</time>
      <button v-if="message.text" type="button" :aria-label="t('apc_copy')" :title="t(copied ? 'apc_copied' : 'apc_copy')" @click="copy(message.text)">
        <v-icon size="16">{{ copied ? 'mdi-check' : 'mdi-content-copy' }}</v-icon>
      </button>
      <button v-if="canAskAgain && message.role === 'user'" type="button" :aria-label="t('apc_edit')" :title="t('apc_edit')" data-testid="chat-edit" @click="emit('edit')">
        <v-icon size="16">mdi-pencil-outline</v-icon>
      </button>
      <button v-if="canAskAgain && message.role === 'assistant' && last" type="button" :aria-label="t('apc_again')" :title="t('apc_again')" data-testid="chat-again" @click="emit('again')">
        <v-icon size="16">mdi-refresh</v-icon>
      </button>
      <small v-if="message.page" class="chat-message__page" :title="t('apc_from_page', { page: pageName })">
        <v-icon size="13" aria-hidden="true">mdi-file-eye-outline</v-icon><span>{{ pageName }}</span>
      </small>
    </div>
    <span v-if="copied" class="chat-hidden" role="status">{{ t('apc_copied') }}</span>
  </article>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ChatAction from './ChatAction.vue'
import ChatChart from './ChatChart.vue'
import ChatFiles from './ChatFiles.vue'
import ChatReport from './ChatReport.vue'
import ChatSteps from './ChatSteps.vue'
import { useArtifactPanelStore } from '../../stores/artifactPanel'
import { useChatHere } from '../../stores/appChat'
import { renderAnswer, tableText } from './answer'
import { tagPieces } from './tagging'
import { appNotice, type ChatAction as Action, type ChatFile, type ChatMessage } from './types'
import { chatError, dayAndTime } from './words'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ message: ChatMessage; actions: Action[]; last: boolean; canAskAgain: boolean }>()
const emit = defineEmits<{ edit: []; again: []; go: [path: string] }>()
const { t, te, locale } = useI18n()
const chat = useChatHere()
const panel = useArtifactPanelStore()

const html = computed(() => renderAnswer(props.message.text, { copyTable: t('apc_copy_table') }))
/** The page is sent as "name (address)". */
const pageName = computed(() => props.message.page?.replace(/ \(\/[^)]*\)?$/, '') ?? '')

function openFile(file: ChatFile) {
  const files = (props.message.files ?? []).filter(f => f.id).map(({ id, name, content_type, size }) =>
    ({ id, name, contentType: content_type, size, tenantId: chat.tenantId, href: `/app-chat/files/${encodeURIComponent(id)}`, at: props.message.created_at }))
  panel.open(files.find(f => f.id === file.id)!, files)
}

const copied = ref(false)
let timer = 0
async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    clearTimeout(timer)
    timer = window.setTimeout(() => { copied.value = false }, 1600)
  } catch { /* The browser does not allow it: nothing was copied, and nothing says so. */ }
}
onBeforeUnmount(() => clearTimeout(timer))

/** Links to pages of the app open in the app; tables can be copied. */
function follow(event: MouseEvent) {
  const element = event.target as HTMLElement
  const table = element.closest('[data-copy-table]')?.parentElement?.querySelector('table')
  if (table) { void copy(tableText(table)); return }
  const link = element.closest<HTMLAnchorElement>('a[data-in-app]')
  if (!link || event.ctrlKey || event.metaKey || event.shiftKey || event.button !== 0) return
  event.preventDefault()
  emit('go', link.getAttribute('href')!)
}
</script>

<style scoped>
button { padding: 0; border: 0; background: none; color: inherit; font: inherit; }
.chat-message { display: grid; gap: 6px; min-width: 0; animation: chat-in 0.3s cubic-bezier(0.2, 0.8, 0.2, 1); }
@keyframes chat-in { from { opacity: 0; transform: translateY(8px); } }
.is-user { justify-items: end; }
.chat-message__bubble { max-width: 88%; margin: 0; padding: 10px 14px; border-radius: 18px 18px 5px 18px; background: rgba(var(--v-theme-primary), 0.1); overflow-wrap: anywhere; white-space: pre-wrap; }
.chat-message__words { min-width: 0; }
.chat-message__tag { color: var(--chat-link); font-weight: 650; }
.chat-message__files { justify-content: flex-end; }
.chat-message__page { display: inline-flex; align-items: center; gap: 4px; min-width: 0; margin-inline-start: 4px; font-size: 0.75rem; }
.chat-message__page span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.chat-message__problem, .chat-message__stopped { display: flex; align-items: center; gap: 6px; margin: 0; font-size: 0.875rem; }
.chat-message__problem { color: var(--chat-error); }
.chat-message__stopped { color: var(--cqa-muted); }
.chat-message__tools { display: flex; align-items: center; gap: 2px; min-height: 26px; color: var(--cqa-muted); }
.chat-message__tools time { margin-inline-end: 4px; font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.chat-message__tools button { display: grid; place-items: center; width: 26px; height: 26px; border-radius: 8px; color: inherit; cursor: pointer; }
.chat-message__tools button:hover { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
.chat-message__tools button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); }
@media (pointer: coarse) {
  .chat-message__tools button { width: 40px; height: 40px; }
  .chat-answer :deep([data-copy-table]) { min-height: 40px; }
}
@media (hover: hover) {
  .chat-message__tools:not(.is-last) > :not(small) { opacity: 0; transition: opacity 0.15s; }
  .chat-message:hover .chat-message__tools > *, .chat-message__tools:focus-within > * { opacity: 1; }
}

.chat-answer { min-width: 0; line-height: 1.6; overflow-wrap: anywhere; }
.chat-answer :deep(> :first-child) { margin-top: 0; }
.chat-answer :deep(> :last-child) { margin-bottom: 0; }
.chat-answer :deep(p), .chat-answer :deep(ul), .chat-answer :deep(ol), .chat-answer :deep(blockquote), .chat-answer :deep(pre) { margin: 0 0 10px; }
.chat-answer :deep(ul), .chat-answer :deep(ol) { padding-inline-start: 20px; }
.chat-answer :deep(li) { margin: 3px 0; }
.chat-answer :deep(h1), .chat-answer :deep(h2), .chat-answer :deep(h3), .chat-answer :deep(h4) { margin: 16px 0 6px; font-size: 1rem; font-weight: 650; line-height: 1.4; }
.chat-answer :deep(a) { color: var(--chat-link); text-decoration: underline; text-underline-offset: 2px; }
.chat-answer :deep(a small) { opacity: 0.75; }
.chat-answer :deep(img) { max-width: 100%; border-radius: 10px; }
.chat-answer :deep(blockquote) { padding-inline-start: 12px; border-inline-start: 3px solid var(--cqa-line); color: var(--cqa-muted); }
.chat-answer :deep(code) { padding: 1px 5px; border-radius: 5px; background: var(--cqa-tint); font-size: 0.86em; }
.chat-answer :deep(pre) { padding: 10px 12px; overflow-x: auto; border-radius: 10px; background: var(--cqa-tint); }
.chat-answer :deep(pre code) { padding: 0; background: none; }
.chat-answer :deep(hr) { margin: 14px 0; border: 0; border-top: 1px solid var(--cqa-line); }
.chat-answer :deep(.answer-table) { margin: 0 0 12px; border: 1px solid var(--cqa-line); border-radius: 12px; overflow: hidden; }
.chat-answer :deep(.answer-table__scroll) { max-height: 420px; overflow: auto; }
.chat-answer :deep(table) { width: 100%; border-collapse: collapse; font-size: 0.8125rem; font-variant-numeric: tabular-nums; }
.chat-answer :deep(th), .chat-answer :deep(td) { min-width: 72px; padding: 7px 10px; border-bottom: 1px solid var(--cqa-line); text-align: start; vertical-align: top; overflow-wrap: normal; }
.chat-answer :deep(:is(th, td)[align=right]) { text-align: end; }
.chat-answer :deep(:is(th, td)[align=center]) { text-align: center; }
/* A code is the first thing in a row: it stays in one piece, unless it is very long. */
.chat-answer :deep(td:first-child) { max-width: 180px; overflow-wrap: break-word; }
.chat-answer :deep(th) { position: sticky; top: 0; background: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 5%, rgb(var(--v-theme-surface))); font-weight: 600; }
.chat-answer :deep([data-copy-table]) { display: block; width: 100%; padding: 6px 10px; border: 0; background: none; color: var(--cqa-muted); font-family: inherit; font-size: 0.75rem; text-align: start; cursor: pointer; }
.chat-answer :deep([data-copy-table]:hover) { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }

.chat-hidden { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
@media (prefers-reduced-motion: reduce) { .chat-message { animation: none; } }
</style>
