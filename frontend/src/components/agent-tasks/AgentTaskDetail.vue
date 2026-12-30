<template>
  <div class="atd" data-testid="task-detail">
    <!-- Above what was read before, if anything: an answer may be half written there -->
    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="ma-3" data-testid="task-load-error">{{ loadError }}
      <template #append><v-btn size="small" variant="text" @click="load">{{ $t('as_refresh') }}</v-btn></template>
    </v-alert>
    <v-skeleton-loader v-if="loading && !tree" type="heading, list-item-two-line, paragraph" color="transparent" aria-hidden="true" />
    <Transition v-else name="atd-in" appear>
      <div v-if="tree && root" :key="root.id">
        <!-- Header: the task a person gave, how it goes and what it costs -->
        <header class="atd-head">
          <AgentTile :name="refName(root.agent)" :size="42" :status="stateNow" />
          <div class="flex-grow-1 min-w-0">
            <h2 class="atd-title" data-testid="task-detail-title">{{ root.title || $t(unnamedTask(root)) }}</h2>
            <div class="atd-sub">{{ $t('at_given_by', { who: refName(root.assigner), agent: refName(root.agent) }) }} · {{ formatTime(root.created_at) }}<template v-if="root.runs > 1"> · {{ $t('at_runs', { n: root.runs }) }}</template></div>
            <a v-if="root.conversation" class="atd-about" :href="conversationPath(tenantId, root.conversation.id)" target="_blank" rel="noopener" data-testid="task-conversation">
              <ChannelAvatar :channel-type="root.conversation.channel_type" size="18" :name="root.conversation.channel_name" />
              <span>{{ $t('at_about', { name: root.conversation.name || $t('at_about_nameless') }) }} · {{ root.conversation.channel_name }}</span>
            </a>
            <div class="atd-facts">
              <span class="cqa-pill" :class="statusPill(stateNow)" data-testid="task-detail-status">{{ $t(stateNow === 'waiting_human' && !asksViewer ? 'at_waiting_owner' : `at_status_${stateNow}`) }}</span>
              <span v-ascii-reveal class="atd-cost" :title="$t('at_field_budget')">
                <span v-if="root.budget_usd" class="atd-meter" aria-hidden="true"><i :class="{ 'is-high': spent > .8 }" :style="{ transform: `scaleX(${spent})` }" /></span>
                <span data-ascii-value>{{ formatUSD(root.spent_usd) }}</span><template v-if="root.budget_usd"> / {{ formatUSD(root.budget_usd) }}</template>
              </span>
              <div class="atd-actions">
                <v-btn v-if="canWatchLive && root.status === 'running'" size="small" variant="tonal" prepend-icon="mdi-eye-outline" class="text-none"
                  :data-testid="`task-live-${root.id}`" @click="emit('open-session', '', root.id)">{{ $t('at_watch_live') }}</v-btn>
                <v-btn v-if="canEdit && isOpen(root.status)" size="small" variant="outlined" color="error" prepend-icon="mdi-stop-circle-outline" class="text-none"
                  :loading="acting === 'cancel'" data-testid="task-cancel" @click="ask('cancel')">{{ $t('at_cancel') }}</v-btn>
                <v-btn v-if="takers?.includes(root.agent.id) && !root.restricted && !isOpen(root.status)" size="small" variant="tonal" prepend-icon="mdi-replay" class="text-none"
                  data-testid="task-again" @click="unsent ? ask('again') : again()">{{ $t('at_again') }}</v-btn>
                <v-btn v-if="canEdit && root.goal && !isOpen(root.status) && !openInTree" size="small" variant="text" color="error" prepend-icon="mdi-delete-outline" class="text-none"
                  :loading="acting === 'delete'" data-testid="task-delete" @click="ask('delete')">{{ $t('at_delete') }}</v-btn>
              </div>
            </div>
          </div>
        </header>
        <v-alert v-if="root.restricted" type="info" variant="tonal" density="compact" class="mx-5 mb-4" data-testid="task-restricted">
          {{ $t(root.goal || root.about_conversation ? 'at_restricted' : 'at_restricted_personal') }}
        </v-alert>

        <!-- What was asked for -->
        <section v-if="root.goal" class="atd-section">
          <div class="atd-request">
            <div class="atd-text" :class="{ 'atd-clamp': longGoal && !wholeGoal }">{{ root.goal }}</div>
            <div v-if="root.expected && (wholeGoal || !longGoal)" class="atd-expected"><b>{{ $t('at_field_expected') }}:</b> {{ root.expected }}</div>
            <button v-if="longGoal" type="button" class="atd-more" @click="wholeGoal = !wholeGoal">{{ $t(wholeGoal ? 'as_show_less' : 'as_show_more') }}</button>
          </div>
        </section>

        <!-- What the agents wait for from the person -->
        <section v-if="asks.length" class="atd-section">
          <article v-for="task in asks" :key="task.id" class="cqa-ask" :data-testid="`task-ask-${task.id}`">
            <header class="atd-ask-head">
              <AgentTile :name="refName(task.agent)" :size="26" />
              <b class="flex-grow-1 min-w-0">{{ task.can_answer === false ? refName(task.agent) : $t('at_asks', { who: refName(task.agent) }) }}</b>
              <span class="cqa-pill is-warning">{{ $t(`at_ask_${task.question!.kind}`) }}</span>
            </header>
            <AgentTaskAnswer :tenant-id="tenantId" :task="task" :can-edit="canEdit" :max-budget="maxBudget" :mine="mine" @answered="emit('answered', $event)" @stale="emit('stale')"
              @notify="(text, color) => emit('notify', text, color)" @taught="emit('taught')" />
          </article>
        </section>

        <!-- What came out of it -->
        <section v-if="root.result || root.error" class="atd-section">
          <h3 class="atd-h">{{ $t(root.result ? 'at_result' : 'at_why_failed') }}</h3>
          <div v-if="root.result" v-ascii-reveal="root.result" class="atd-text atd-result" :data-testid="`task-result-${root.id}`">{{ root.result }}</div>
          <v-alert v-if="root.error" type="error" variant="tonal" density="compact" class="mt-2">{{ root.error }}</v-alert>
        </section>

        <!-- Files sent with the task, then those the agents made -->
        <section v-for="group in fileGroups" :key="group.title" class="atd-section" :data-testid="group.title">
          <h3 class="atd-h">{{ $t(group.title) }}</h3>
          <div class="atd-files">
            <div v-for="file in group.files" :key="file.id" class="atd-file cqa-glow" :class="{ 'is-open': openFileId === file.id }" @pointermove="glow">
              <button type="button" class="atd-file-open" :aria-label="$t('art_open_named', { name: file.name })" :data-testid="`task-file-${file.id}`" @click="openFile(file)">
                <span class="atd-file-icon"><v-icon size="20">{{ artifactIcon({ name: file.name, contentType: file.content_type }) }}</v-icon></span>
                <span class="min-w-0"><span class="atd-file-name">{{ file.name }}</span><span class="atd-sub">{{ formatSize(file.size) }}<template v-if="file.task_id !== root.id && taskTitle(file.task_id)"> · {{ taskTitle(file.task_id) }}</template></span></span>
              </button>
              <v-btn icon="mdi-download" size="small" variant="text" :loading="downloading === file.id" :aria-label="`${$t('at_download')}: ${file.name}`" :title="$t('at_download')"
                @click="download(file.id, file.task_id, file.name)" />
            </div>
          </div>
        </section>

        <!-- The work the agents gave each other -->
        <section v-if="steps.length" class="atd-section" data-testid="task-steps">
          <h3 class="atd-h">{{ $t('at_steps') }}<span>{{ $t('at_steps_done', { done: stepsDone, n: steps.length }) }}</span></h3>
          <div class="atd-progress" aria-hidden="true"><i :style="{ transform: `scaleX(${stepsDone / steps.length})` }" /></div>
          <div v-for="task in steps" :key="task.id" class="atd-step" :style="{ marginInlineStart: `${Math.max(task.depth - 1, 0) * 20}px` }" :data-testid="`task-node-${task.id}`">
            <div class="atd-step-line">
              <button type="button" class="atd-step-head" :aria-expanded="expanded.has(task.id)" @click="toggle(task.id)">
                <AgentTile :name="refName(task.agent)" :size="26" :status="task.status" />
                <span class="flex-grow-1 min-w-0">
                  <span class="atd-step-title">{{ task.title }}</span>
                  <span class="atd-sub">
                    <span class="cqa-state" :class="`is-${STATUS_COLOR[task.status]}`"><b>{{ $t(task.status === 'waiting_human' && task.can_answer === false ? 'at_waiting_owner' : `at_status_${task.status}`) }}</b></span>
                    · {{ refName(task.agent) }}<template v-if="task.runs > 1"> · {{ $t('at_runs', { n: task.runs }) }}</template><template v-if="task.spent_usd"> · {{ formatUSD(task.spent_usd) }}</template>
                  </span>
                </span>
                <v-icon size="18" class="atd-chevron" :class="{ 'is-open': expanded.has(task.id) }">mdi-chevron-down</v-icon>
              </button>
              <v-btn v-if="canWatchLive && task.status === 'running'" size="x-small" variant="tonal" class="text-none"
                :data-testid="`task-live-${task.id}`" @click="emit('open-session', '', task.id)">{{ $t('at_watch_live') }}</v-btn>
            </div>
            <v-expand-transition>
              <div v-if="expanded.has(task.id)" class="atd-step-body">
                <div class="atd-label">{{ $t('at_field_goal') }}</div>
                <div class="atd-text">{{ task.goal }}</div>
                <template v-if="task.expected">
                  <div class="atd-label">{{ $t('at_field_expected') }}</div>
                  <div class="atd-text">{{ task.expected }}</div>
                </template>
                <template v-if="task.result">
                  <div class="atd-label">{{ $t('at_result') }}</div>
                  <div v-ascii-reveal="task.result" class="atd-text atd-result" :data-testid="`task-result-${task.id}`">{{ task.result }}</div>
                </template>
                <v-alert v-if="task.error" type="error" variant="tonal" density="compact" class="mt-2">{{ task.error }}</v-alert>
              </div>
            </v-expand-transition>
          </div>
        </section>

        <!-- What happened, newest last; folded for work that had ended -->
        <section v-if="!root.restricted" class="atd-section">
          <button type="button" class="atd-h atd-fold" :aria-expanded="history" data-testid="task-history" @click="history = !history">
            {{ $t('at_history') }}<span>{{ tree.events.length }}</span>
            <v-icon size="18" class="atd-chevron" :class="{ 'is-open': history }">mdi-chevron-down</v-icon>
          </button>
          <v-expand-transition>
            <div v-if="history">
              <div v-for="event in tree.events" :key="event.id || event.task_id + event.at" class="atd-event" :class="`is-${eventColor(event.kind) || 'plain'}`" :data-testid="`task-event-${event.kind}`">
                <span class="atd-event-dot"><v-icon size="13">{{ eventIcon(event.kind) }}</v-icon></span>
                <div class="min-w-0">
                  <div class="atd-event-line"><b>{{ refName(event.actor) }}</b> {{ $t(`at_event_${event.kind}`) }}<template v-if="steps.length && event.task_id !== root.id">: {{ taskTitle(event.task_id) }}</template></div>
                  <div v-if="eventText(event)" class="atd-text atd-event-text">{{ clip(eventText(event), 600) }}</div>
                  <div v-if="eventDecision(event)" class="atd-event-text">{{ eventDecision(event) }}</div>
                  <a v-if="canOpenSessions && sessionOf(event)" href="#" class="atd-link" :data-testid="`task-session-${event.id}`"
                    @click.prevent="emit('open-session', sessionOf(event), event.task_id)">{{ $t('at_open_session') }}</a>
                </div>
                <time class="atd-time" :datetime="event.at" :title="formatTime(event.at)">{{ eventTime(event.at) }}</time>
              </div>
              <div v-for="task in atWork" :key="`work-${task.id}`" class="atd-working" role="status"><BotWaiting /><span class="atd-shimmer">{{ $t('at_working', { who: refName(task.agent) }) }}</span></div>
            </div>
          </v-expand-transition>
        </section>
      </div>
    </Transition>

    <v-dialog v-model="confirming" max-width="440">
      <v-card class="cqa-dialog">
        <v-card-title>{{ $t(`at_${action}_title`) }}</v-card-title>
        <v-card-text>{{ $t(`at_${action}_body`) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirming = false">{{ $t('cancel') }}</v-btn>
          <v-btn :color="action === 'again' ? 'primary' : 'error'" variant="flat" data-testid="task-confirm" @click="act">{{ $t(`at_${action}`) }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getActivePinia } from 'pinia'
import api from '../../api'
import { useArtifactPanelStore, type ArtifactRef } from '../../stores/artifactPanel'
import { glow } from '../../utils/glow'
import { artifactIcon } from '../artifacts/artifactKinds'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import AgentTaskAnswer from './AgentTaskAnswer.vue'
import AgentTile from './AgentTile.vue'
import BotWaiting from '../BotWaiting.vue'
import { STATUS_COLOR, conversationPath, formatSize, formatUSD, isOpen, statusPill, treeOrder, unnamedTask } from './types'
import type { AgentTask, TaskEvent, TaskFile, TaskRef, TaskTree } from './types'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  tenantId: string
  taskId: string
  canEdit: boolean
  canOpenSessions?: boolean
  // Whoever hears open-session can show a task's run at work, too (no id).
  canWatchLive?: boolean
  // The agents the viewer can give work to now: theirs can be given once more.
  takers?: string[]
  // The viewer is writing a task: giving this one again takes its place.
  unsent?: boolean
  maxBudget?: number
  // The viewer's own task, with their assistants.
  mine?: boolean
}>()
const emit = defineEmits<{
  (event: 'notify', text: string, color?: string): void
  (event: 'changed'): void
  // Whoever hears it calls load.
  (event: 'answered', id: string): void
  // What an agent asks has changed: whoever hears it calls load.
  (event: 'stale'): void
  (event: 'deleted', id: string): void
  (event: 'open-session', id: string, taskId: string): void
  (event: 'again', task: AgentTask): void
  (event: 'taught'): void
}>()
const { t, locale } = useI18n()

const tree = ref<TaskTree | null>(null)
const loading = ref(false)
const loadError = ref('')
const expanded = ref(new Set<string>())
// What the person is asked to confirm.
const action = ref<'cancel' | 'delete' | 'again'>('cancel')
const confirming = ref(false)
const acting = ref('')
const downloading = ref('')
let version = 0

// The tree's files are its artifacts: each opens in the side panel.
const panel = getActivePinia() ? useArtifactPanelStore() : null
const openFileId = computed(() => panel?.activeId || '')

function fileArtifact(file: TaskFile): ArtifactRef {
  return {
    id: file.id, name: file.name, contentType: file.content_type, size: file.size, at: file.created_at, tenantId: props.tenantId,
    href: `/agent-tasks/${encodeURIComponent(file.task_id)}/files/${encodeURIComponent(file.id)}`,
  }
}

function openFile(file: TaskFile) {
  panel?.open(fileArtifact(file), (tree.value?.files || []).map(fileArtifact))
}

const root = computed(() => tree.value?.tasks.find(task => task.id === tree.value?.root_id) || null)
// The sub-tasks: the task itself is the page.
const steps = computed(() => treeOrder(tree.value?.tasks || []).filter(task => task.id !== tree.value?.root_id))
const stepsDone = computed(() => steps.value.filter(task => task.status === 'succeeded').length)
const asks = computed(() => (tree.value?.tasks || []).filter(task => task.status === 'waiting_human' && task.question))
// A personal assistant asks its owner, not the manager who looks on.
const asksViewer = computed(() => (tree.value?.tasks || []).some(task => task.status === 'waiting_human' && task.can_answer !== false))
const atWork = computed(() => (tree.value?.tasks || []).filter(task => task.status === 'running' || task.status === 'sending_action'))
// A sub-task that asks something holds the whole tree up.
const stateNow = computed(() => (asks.value.length ? 'waiting_human' : root.value?.status || ''))
const spent = computed(() => Math.min(1, (root.value?.spent_usd || 0) / (root.value?.budget_usd || 1)))
const wholeGoal = ref(false)
const longGoal = computed(() => (root.value?.goal.length || 0) > 320 || (root.value?.goal.split('\n').length || 0) > 4)
const history = ref(false)
const fileGroups = computed(() => {
  const files = tree.value?.files || []
  return [
    { title: 'at_files_given', files: files.filter(file => file.uploaded) },
    { title: 'at_files', files: files.filter(file => !file.uploaded) },
  ].filter(group => group.files.length)
})
const openInTree = computed(() => (tree.value?.tasks || []).some(task => isOpen(task.status)))

const EVENT_ICON: Record<string, string> = {
  assigned: 'mdi-clipboard-arrow-right-outline', run: 'mdi-robot-outline', delegated: 'mdi-source-branch', child_done: 'mdi-check-all',
  waiting: 'mdi-timer-sand', asked: 'mdi-account-question-outline', answered: 'mdi-reply-outline', file: 'mdi-file-outline',
  finished: 'mdi-check-circle-outline', failed: 'mdi-alert-circle-outline', cancelled: 'mdi-cancel', action_result: 'mdi-email-check-outline',
  notified: 'mdi-message-arrow-right-outline',
}
function eventIcon(kind: string) { return EVENT_ICON[kind] || 'mdi-circle-small' }
function eventColor(kind: string) { return kind === 'failed' ? 'error' : kind === 'finished' ? 'success' : kind === 'asked' ? 'warning' : undefined }

function refName(ref: TaskRef): string {
  if (ref.kind === 'system') return t('at_system')
  return ref.name || ref.id || '—'
}
function taskTitle(id: string): string {
  return tree.value?.tasks.find(task => task.id === id)?.title || ''
}
function sessionOf(event: TaskEvent): string {
  const id = event.data?.session_id
  return typeof id === 'string' ? id : ''
}
function eventDecision(event: TaskEvent): string {
  const data = event.data || {}
  return [data.decision, data.outcome].filter(x => typeof x === 'string' && x).join(' · ')
}
// What the page shows already, the request and the results, is not said twice.
function eventText(event: TaskEvent): string {
  const said = event.kind === 'finished' ? tree.value?.tasks.find(task => task.id === event.task_id)?.result
    : event.kind === 'assigned' && event.task_id === tree.value?.root_id ? root.value?.goal : ''
  return said ? '' : event.text || ''
}
function clip(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max)}…` : text
}
function formatTime(iso: string): string {
  return new Date(iso).toLocaleString(locale.value === 'en' ? 'en-US' : 'vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}
// The hour, with the day when it was not today: an answer may take days.
function eventTime(iso: string): string {
  const at = new Date(iso)
  const day = at.toDateString() === new Date().toDateString() ? {} : { day: '2-digit', month: '2-digit' } as const
  return at.toLocaleString(locale.value === 'en' ? 'en-US' : 'vi-VN', { hour: '2-digit', minute: '2-digit', ...day })
}
function toggle(id: string) {
  const next = new Set(expanded.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expanded.value = next
}

async function load() {
  if (!props.taskId) return
  const id = ++version
  loading.value = true
  try {
    const { data } = await api.get<TaskTree>(`/tenants/${props.tenantId}/agent-tasks/${encodeURIComponent(props.taskId)}`)
    if (id !== version) return
    const first = !tree.value || tree.value.root_id !== data.root_id
    tree.value = { root_id: data.root_id, tasks: data.tasks || [], events: data.events || [], files: data.files || [] }
    loadError.value = ''
    if (first) {
      // Why a sub-task failed is in sight at once.
      expanded.value = new Set(steps.value.filter(task => task.error).map(task => task.id))
      history.value = openInTree.value
      wholeGoal.value = false
    }
  } catch (err) {
    if (id !== version) return
    const status = (err as { response?: { status?: number } })?.response?.status
    loadError.value = t(status === 404 ? 'at_not_found' : 'at_load_failed')
    if (status === 404) tree.value = null
  } finally {
    if (id === version) loading.value = false
  }
}

function ask(what: typeof action.value) {
  action.value = what
  confirming.value = true
}

// The box takes the words of the task, not its files.
function again() {
  if (!root.value) return
  if (tree.value?.files.some(file => file.uploaded)) emit('notify', t('at_again_files'))
  emit('again', root.value)
}

async function act() {
  if (!confirming.value || !root.value) return // pressed twice
  confirming.value = false
  if (action.value === 'again') return again()
  // Another task may be open by the time the server answers.
  const id = root.value.id
  const base = `/tenants/${props.tenantId}/agent-tasks/${encodeURIComponent(id)}`
  acting.value = action.value
  try {
    if (action.value === 'cancel') {
      await api.post(`${base}/cancel`)
      emit('notify', t('at_cancelled'))
      emit('changed')
      await load()
    } else {
      await api.delete(base)
      emit('notify', t('at_deleted'))
      emit('deleted', id)
    }
  } catch {
    emit('notify', t('at_action_failed'), 'error')
    await load()
  } finally {
    acting.value = ''
  }
}

async function download(id: string, taskId: string, name: string) {
  downloading.value = id
  try {
    const { data } = await api.get<Blob>(`/tenants/${props.tenantId}/agent-tasks/${encodeURIComponent(taskId)}/files/${encodeURIComponent(id)}`, { responseType: 'blob' })
    const url = URL.createObjectURL(data)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    URL.revokeObjectURL(url)
  } catch {
    emit('notify', t('at_download_failed'), 'error')
  } finally {
    downloading.value = ''
  }
}

watch(() => [props.tenantId, props.taskId], () => {
  tree.value = null
  loadError.value = ''
  confirming.value = false
  void load()
}, { immediate: true })

defineExpose({ load })
</script>

<style scoped>
.atd { font-size: .9rem; }
.atd-head { display: flex; align-items: flex-start; gap: 14px; padding: 20px 20px 16px; }
.atd-title { margin: 0; font-size: 1.125rem; font-weight: 650; line-height: 1.4; overflow-wrap: anywhere; }
.atd-sub { display: block; font-size: .78rem; line-height: 1.5; color: var(--cqa-muted); }
.atd-about { display: inline-flex; align-items: center; gap: 7px; max-width: 100%; margin-top: 8px; color: inherit; font-size: .8125rem; font-weight: 550; text-decoration: none; }
.atd-about span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.atd-about:hover span { color: rgb(var(--v-theme-primary)); text-decoration: underline; }
.atd-facts { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 14px; margin-top: 10px; }
.atd-cost { display: inline-flex; align-items: center; gap: 8px; font-size: .78rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.atd-meter { width: 72px; }
.atd-meter, .atd-progress { display: block; height: 5px; border-radius: 3px; background: rgba(var(--v-theme-on-surface), .09); overflow: hidden; }
.atd-meter i, .atd-progress i { display: block; height: 100%; border-radius: inherit; background: rgb(var(--v-theme-success)); transform-origin: left; transition: transform .6s cubic-bezier(.2, .8, .2, 1); }
.atd-meter i { background: rgba(var(--v-theme-on-surface), .45); }
.atd-meter i.is-high { background: rgb(var(--v-theme-warning)); }
.atd-actions { display: flex; align-items: center; gap: 8px; margin-inline-start: auto; }

.atd-section { padding: 0 20px 20px; }
.atd-h { display: flex; align-items: center; gap: 8px; margin: 0 0 10px; font-size: .84rem; font-weight: 650; }
.atd-h > span { font-weight: 500; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.atd-fold { width: 100%; padding: 0; border: 0; background: none; color: inherit; font-family: inherit; text-align: start; cursor: pointer; }
.atd-chevron { transition: transform .25s cubic-bezier(.2, .8, .2, 1); color: var(--cqa-muted); }
.atd-chevron.is-open { transform: rotate(180deg); }
.atd-text { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.6; }
.atd-label { margin-top: 8px; font-size: .75rem; font-weight: 600; color: var(--cqa-muted); }

.atd-request { padding: 12px 16px; border-radius: 6px 16px 16px; background: var(--cqa-tint); }
.atd-clamp { display: -webkit-box; -webkit-line-clamp: 4; -webkit-box-orient: vertical; overflow: hidden; }
.atd-expected { margin-top: 6px; font-size: .84rem; color: var(--cqa-muted); overflow-wrap: anywhere; }
.atd-more { margin-top: 6px; padding: 0; border: 0; background: none; color: rgb(var(--v-theme-primary)); font: inherit; font-size: .8rem; font-weight: 600; cursor: pointer; }
.atd-ask-head { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; }
.cqa-ask + .cqa-ask { margin-top: 12px; }
.atd-result { max-height: 480px; overflow-y: auto; }

.atd-files { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 250px), 1fr)); gap: 10px; }
.atd-file { display: flex; align-items: center; padding-right: 6px; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); transition: border-color .2s, transform .25s cubic-bezier(.2, .8, .2, 1), box-shadow .25s; }
.atd-file:hover { transform: translateY(-2px); border-color: rgba(var(--v-theme-primary), .4); box-shadow: 0 12px 24px -18px rgba(15, 23, 42, .5); }
.atd-file.is-open { border-color: rgb(var(--v-theme-primary)); }
.atd-file-open { flex: 1; display: flex; align-items: center; gap: 12px; min-width: 0; padding: 10px 6px 10px 10px; border: 0; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer; }
.atd-file-icon { display: grid; place-items: center; flex: none; width: 38px; height: 38px; border-radius: 11px; background: rgba(var(--v-theme-primary), .09); color: rgb(var(--v-theme-primary)); }
.atd-file-name { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: .86rem; font-weight: 600; }

.atd-progress { margin-bottom: 6px; }
.atd-step + .atd-step { border-top: 1px solid var(--cqa-line); }
.atd-step-line { display: flex; align-items: center; gap: 8px; }
.atd-step-head { flex: 1; display: flex; align-items: center; gap: 12px; min-width: 0; padding: 11px 2px; border: 0; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer; }
.atd-step-title { display: block; font-weight: 550; line-height: 1.4; overflow-wrap: anywhere; }
.atd-step-head:hover .atd-step-title { color: rgb(var(--v-theme-primary)); }
.atd-step-body { padding: 0 4px 14px 40px; }

/* One line runs through what happened. */
.atd-event { position: relative; display: grid; grid-template-columns: 24px minmax(0, 1fr) auto; gap: 10px; padding-bottom: 14px; }
.atd-event:not(:last-child)::before { content: ''; position: absolute; left: 11.5px; top: 24px; bottom: 0; width: 1px; background: rgba(var(--v-theme-on-surface), .13); }
.atd-event-dot { --tone: var(--v-theme-on-surface); display: grid; place-items: center; width: 24px; height: 24px; border-radius: 50%; background: rgba(var(--tone), .08); color: rgba(var(--tone), .75); }
.is-success > .atd-event-dot { --tone: var(--v-theme-success); }
.is-error > .atd-event-dot { --tone: var(--v-theme-error); }
.is-warning > .atd-event-dot { --tone: var(--v-theme-warning); }
.atd-event-line { padding-top: 2px; font-size: .84rem; line-height: 1.5; color: var(--cqa-muted); overflow-wrap: anywhere; }
.atd-event-line b { font-weight: 600; color: rgb(var(--v-theme-on-surface)); }
.atd-event-text { margin-top: 2px; font-size: .84rem; }
.atd-time { padding-top: 4px; font-size: .74rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
.atd-link { font-size: .8rem; font-weight: 600; color: rgb(var(--v-theme-primary)); text-decoration: none; }
.atd-link:hover { text-decoration: underline; }
.atd-working { display: flex; align-items: center; gap: 13px; padding: 2px 5px 6px; font-size: .86rem; font-weight: 600; }
.atd button:focus-visible, .atd-link:focus-visible, .atd-about:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 6px; }

/* Who is at work now: light runs over the words, beside the dots of BotWaiting. */
.atd-shimmer {
  --shade: color-mix(in srgb, rgb(var(--v-theme-info)) 62%, rgb(var(--v-theme-on-surface)));
  color: transparent;
  background: linear-gradient(100deg, var(--shade) 38%, color-mix(in srgb, var(--shade) 55%, rgb(var(--v-theme-surface))) 50%, var(--shade) 62%) 0 0 / 250% 100%;
  -webkit-background-clip: text;
  background-clip: text;
  animation: atd-shimmer 2.4s linear infinite;
}
@keyframes atd-shimmer {
  from { background-position: 125% 0; }
  to { background-position: -25% 0; }
}
.atd-in-enter-active { transition: opacity .22s, transform .3s cubic-bezier(.2, .8, .2, 1); }
.atd-in-enter-from { opacity: 0; transform: translateY(8px); }

@media (max-width: 599.98px) {
  .atd-head { padding: 14px 14px 12px; }
  .atd-meter { display: none; }
  .atd-section { padding: 0 14px 16px; }
  .atd-step-body { padding-left: 4px; }
}
@media (prefers-reduced-motion: reduce) {
  .atd-in-enter-active, .atd-file, .atd-chevron, .atd-meter i, .atd-progress i { transition: none; }
  .atd-shimmer { color: var(--shade); background: none; animation: none; }
}
@media (forced-colors: active) { .atd-shimmer { color: CanvasText; background: none; } }
</style>
