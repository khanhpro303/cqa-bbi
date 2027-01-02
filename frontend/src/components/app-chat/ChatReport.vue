<!-- What an agent tells of work it was given in this chat, or the app of a scheduled message that did not go out or of new suggestions. The slot holds its words. -->
<template>
  <section class="chat-report" :class="{ 'cqa-ask': waits }" :aria-label="notice ? from : t('apc_report_from', { agent: from })" data-testid="chat-report">
    <header>
      <v-icon size="18" aria-hidden="true">{{ notice?.icon ?? 'mdi-robot-outline' }}</v-icon>
      <strong>{{ from }}</strong>
      <span class="cqa-pill" :class="tone">{{ t(asks && !waits ? 'apc_report_answered' : `apc_report_${report.kind}`) }}</span>
    </header>
    <p v-if="report.title" class="chat-report__title">{{ report.title }}</p>
    <p v-if="report.hidden" class="chat-report__note">{{ t('apc_report_hidden') }}</p>
    <!-- What it asks is answered here as on the page of the work, once that is read. -->
    <AgentTaskAnswer v-if="live" :tenant-id="chat.tenantId" :task="live" can-edit :max-budget="maxBudget" :mine="report.personal" data-testid="chat-report-answer"
      @answered="answered" @stale="load" @notify="(text, color) => { said = { text, bad: color === 'error' || color === 'warning' } }" />
    <slot v-else />
    <p v-if="said.text" class="chat-report__note" :class="{ 'is-bad': said.bad }" role="status">{{ said.text }}</p>
    <ul v-if="waits && !live && report.options?.length" v-ascii-reveal class="chat-report__options">
      <li v-for="option in report.options" :key="option">{{ option }}</li>
    </ul>
    <ChatFiles v-if="report.files?.length" :files="report.files" @open="openFile" />
    <p v-if="report.cut && !live" class="chat-report__note">{{ t('apc_report_cut') }}</p>
    <footer v-if="scheduled ? report.conversation_id : !report.hidden">
      <v-btn :color="alone ? 'primary' : undefined" :variant="alone ? 'flat' : 'tonal'" size="small" data-testid="chat-report-open" @click="notice && !scheduled ? chat.view = 'suggestions' : emit('go', place)">{{ t(scheduled ? 'apc_report_conversation' : notice ? 'apc_report_suggestions_open' : alone ? `apc_report_reply_${report.kind}` : 'apc_report_open') }}</v-btn>
    </footer>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useChatHere } from '../../stores/appChat'
import { useAuthStore } from '../../stores/auth'
import { useArtifactPanelStore } from '../../stores/artifactPanel'
import AgentTaskAnswer from '../agent-tasks/AgentTaskAnswer.vue'
import type { AgentTask, TaskTree } from '../agent-tasks/types'
import ChatFiles from './ChatFiles.vue'
import { appNotice, ofScheduled, type ChatFile, type ChatReport, type ReportKind } from './types'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ report: ChatReport }>()
const emit = defineEmits<{ go: [path: string] }>()
const { t } = useI18n()
const chat = useChatHere()
const panel = useArtifactPanelStore()

const scheduled = computed(() => ofScheduled(props.report.kind))
/** Set when the app reports, not an agent. */
const notice = computed(() => appNotice(props.report.kind))
const from = computed(() => (notice.value ? t(notice.value.from) : props.report.agent || t('apc_f_agent')))
const asks = computed(() => ['question', 'approval', 'budget'].includes(props.report.kind))
/** Answered here: the chat, read again, will say so. */
const done = ref(false)
const waits = computed(() => asks.value && !!props.report.open && !done.value)
const tones: Partial<Record<ReportKind, string>> = { done: 'is-success', failed: 'is-error', unsent: 'is-error', unsure: 'is-warning' }
const tone = computed(() => (waits.value ? 'is-warning' : tones[props.report.kind] ?? 'is-quiet'))
/** The page of the work: the person's own assistants have theirs. */
const place = computed(() => {
  if (scheduled.value) return `/${chat.tenantId}/messages?conv=${encodeURIComponent(props.report.conversation_id ?? '')}`
  const task = encodeURIComponent(props.report.root_id)
  return props.report.personal ? `/${chat.tenantId}/my-assistants?task=${task}` : `/${chat.tenantId}/ai-agents?tab=tasks&task=${task}`
})

/** The task as it waits now. While it cannot be read, the page of the work is where to answer. */
const live = ref<AgentTask | null>(null)
const maxBudget = ref<number>()
const said = ref({ text: '', bad: false })
const alone = computed(() => waits.value && !live.value)
const auth = useAuthStore()
async function load() {
  const base = `/tenants/${chat.tenantId}/agent-tasks`, { root_id, task_id, personal, kind } = props.report
  try {
    const [{ data }, agents] = await Promise.all([api.get<TaskTree>(`${base}/${encodeURIComponent(root_id)}`),
      kind === 'budget' ? api.get<{ max_budget_usd?: number }>(`${base}/agents`, { params: personal ? { scope: 'mine' } : {} }) : null])
    const task = data.tasks?.find(item => item.id === task_id)
    maxBudget.value = agents?.data.max_budget_usd || undefined
    live.value = waits.value && task?.status === 'waiting_human' && task.question?.kind === kind && !task.restricted ? task : null
  } catch { /* What was read before stays: an answer may be half written. */ }
}
watch(waits, now => {
  if (!now) live.value = null
  else if (!props.report.hidden && auth.canEdit(props.report.personal ? 'personal_assistants' : 'ai_agent_management')) void load()
}, { immediate: true })
watch(() => props.report.task_id, () => { done.value = false })
function answered() {
  done.value = true
  void chat.checkNews()
}

function openFile(file: ChatFile) {
  const files = (props.report.files ?? []).map(({ id, name, content_type, size }) => ({
    id, name, contentType: content_type, size, tenantId: chat.tenantId, href: `/agent-tasks/${encodeURIComponent(props.report.root_id)}/files/${encodeURIComponent(id)}`,
  }))
  panel.open(files.find(f => f.id === file.id)!, files)
}
</script>

<style scoped>
.chat-report { display: grid; gap: 8px; min-width: 0; padding: 12px 14px; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); font-size: 0.9063rem; }
header { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 8px; }
header strong { flex: 1; min-width: 110px; font-weight: 650; overflow-wrap: anywhere; }
header .v-icon { color: rgb(var(--v-theme-primary)); }
.chat-report__title { margin: 0; color: var(--cqa-muted); font-size: 0.8438rem; overflow-wrap: anywhere; }
.chat-report__note { margin: 0; color: var(--cqa-muted); font-size: 0.8438rem; }
.chat-report__note.is-bad { color: var(--chat-error, rgb(var(--v-theme-error))); }
.chat-report__options { margin: 0; padding-inline-start: 20px; }
footer { display: flex; justify-content: flex-end; }
footer .v-btn { letter-spacing: normal; }
@media (pointer: coarse) { footer .v-btn { height: 40px; } }
</style>
