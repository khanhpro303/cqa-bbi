<!-- What an agent tells of work it was given in this chat. The slot holds its words. -->
<template>
  <section class="chat-report" :class="{ 'cqa-ask': waits }" :aria-label="t('apc_report_from', { agent: report.agent || t('apc_f_agent') })" data-testid="chat-report">
    <header>
      <v-icon size="18" aria-hidden="true">mdi-robot-outline</v-icon>
      <strong>{{ report.agent || t('apc_f_agent') }}</strong>
      <span class="cqa-pill" :class="tone">{{ t(asks && !waits ? 'apc_report_answered' : `apc_report_${report.kind}`) }}</span>
    </header>
    <p v-if="report.title" class="chat-report__title">{{ report.title }}</p>
    <p v-if="report.hidden" class="chat-report__note">{{ t('apc_report_hidden') }}</p>
    <slot />
    <ul v-if="waits && report.options?.length" v-ascii-reveal class="chat-report__options">
      <li v-for="option in report.options" :key="option">{{ option }}</li>
    </ul>
    <ChatFiles v-if="report.files?.length" :files="report.files" @open="openFile" />
    <p v-if="report.cut" class="chat-report__note">{{ t('apc_report_cut') }}</p>
    <footer v-if="!report.hidden">
      <v-btn :color="waits ? 'primary' : undefined" :variant="waits ? 'flat' : 'tonal'" size="small" data-testid="chat-report-open" @click="emit('go', place)">{{ t(waits ? `apc_report_reply_${report.kind}` : 'apc_report_open') }}</v-btn>
    </footer>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppChatStore } from '../../stores/appChat'
import { useArtifactPanelStore } from '../../stores/artifactPanel'
import ChatFiles from './ChatFiles.vue'
import type { ChatFile, ChatReport, ReportKind } from './types'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ report: ChatReport }>()
const emit = defineEmits<{ go: [path: string] }>()
const { t } = useI18n()
const chat = useAppChatStore()
const panel = useArtifactPanelStore()

const asks = computed(() => ['question', 'approval', 'budget'].includes(props.report.kind))
const waits = computed(() => asks.value && !!props.report.open)
const tones: Partial<Record<ReportKind, string>> = { done: 'is-success', failed: 'is-error' }
const tone = computed(() => (waits.value ? 'is-warning' : tones[props.report.kind] ?? 'is-quiet'))
/** The page of the work: the person's own assistants have theirs. */
const place = computed(() => {
  const task = encodeURIComponent(props.report.root_id)
  return props.report.personal ? `/${chat.tenantId}/my-assistants?task=${task}` : `/${chat.tenantId}/ai-agents?tab=tasks&task=${task}`
})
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
.chat-report__options { margin: 0; padding-inline-start: 20px; }
footer { display: flex; justify-content: flex-end; }
footer .v-btn { letter-spacing: normal; }
@media (pointer: coarse) { footer .v-btn { height: 40px; } }
</style>
