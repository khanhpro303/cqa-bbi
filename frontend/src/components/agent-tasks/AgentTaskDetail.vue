<template>
  <div class="atd" data-testid="task-detail">
    <div v-if="loading && !tree" class="pa-6 text-center"><v-progress-circular indeterminate color="primary" /></div>
    <v-alert v-else-if="loadError" type="error" variant="tonal" density="compact" class="ma-3">{{ loadError }}</v-alert>
    <template v-else-if="tree && root">
      <!-- Header: the task a person gave -->
      <div class="pa-4 pb-2">
        <div class="d-flex align-start ga-2">
          <div class="flex-grow-1 min-w-0">
            <div class="text-subtitle-1 font-weight-bold atd-title" data-testid="task-detail-title">{{ root.title }}</div>
            <div class="text-caption text-medium-emphasis mt-1">
              {{ $t('at_given_by', { who: refName(root.assigner), agent: refName(root.agent) }) }} · {{ formatTime(root.created_at) }}
            </div>
          </div>
          <v-btn icon="mdi-refresh" size="small" variant="text" :loading="loading" :aria-label="$t('as_refresh')" @click="load" />
        </div>
        <div class="d-flex flex-wrap align-center ga-2 mt-2">
          <v-chip size="small" :color="STATUS_COLOR[root.status]" variant="tonal" :prepend-icon="STATUS_ICON[root.status]" data-testid="task-detail-status">
            {{ $t(`at_status_${root.status}`) }}
          </v-chip>
          <v-chip size="small" variant="tonal" prepend-icon="mdi-cash">
            {{ formatUSD(root.spent_usd) }}<template v-if="root.budget_usd"> / {{ formatUSD(root.budget_usd) }}</template>
          </v-chip>
          <v-chip v-if="!root.restricted" size="small" variant="tonal" prepend-icon="mdi-file-tree-outline">{{ $t('at_n_tasks', { n: tree.tasks.length }) }}</v-chip>
          <v-spacer />
          <v-btn v-if="canEdit && isOpen(root.status)" size="small" variant="outlined" color="error" prepend-icon="mdi-stop-circle-outline"
            :loading="acting === 'cancel'" data-testid="task-cancel" @click="confirm = 'cancel'">{{ $t('at_cancel') }}</v-btn>
          <v-btn v-if="canEdit && !isOpen(root.status) && !openInTree" size="small" variant="text" color="error" prepend-icon="mdi-delete-outline"
            :loading="acting === 'delete'" data-testid="task-delete" @click="confirm = 'delete'">{{ $t('at_delete') }}</v-btn>
        </div>
      </div>
      <v-divider />
      <v-alert v-if="root.restricted" type="info" variant="tonal" density="compact" class="ma-3 mb-0" data-testid="task-restricted">
        {{ $t('at_restricted') }}
      </v-alert>

      <!-- The tree: the task and the work its agents gave each other -->
      <div class="pa-3">
        <div class="text-overline text-medium-emphasis px-1">{{ $t('at_tree') }}</div>
        <div v-for="task in ordered" :key="task.id" class="atd-node" :style="{ marginLeft: `${task.depth * 18}px` }" :data-testid="`task-node-${task.id}`">
          <div class="d-flex align-center ga-2 cursor-pointer" @click="toggle(task.id)">
            <v-icon size="18" :color="STATUS_COLOR[task.status]">{{ STATUS_ICON[task.status] }}</v-icon>
            <div class="flex-grow-1 min-w-0">
              <div class="text-body-2 font-weight-medium text-truncate">{{ task.title }}</div>
              <div class="text-caption text-medium-emphasis text-truncate">
                {{ refName(task.agent) }} · {{ $t(`at_status_${task.status}`) }}<template v-if="task.runs"> · {{ $t('at_runs', { n: task.runs }) }}</template>
                · {{ formatUSD(task.spent_usd) }}
              </div>
            </div>
            <v-btn v-if="canWatchLive && task.status === 'running'" size="x-small" variant="tonal" color="primary" prepend-icon="mdi-eye-outline"
              :data-testid="`task-live-${task.id}`" @click.stop="emit('open-session', '', task.id)">{{ $t('at_watch_live') }}</v-btn>
            <v-icon size="18">{{ expanded.has(task.id) ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
          </div>
          <div v-if="expanded.has(task.id)" class="atd-body mt-2">
            <div class="atd-label">{{ $t('at_field_goal') }}</div>
            <div class="atd-text">{{ task.goal }}</div>
            <template v-if="task.expected">
              <div class="atd-label">{{ $t('at_field_expected') }}</div>
              <div class="atd-text">{{ task.expected }}</div>
            </template>
            <template v-if="task.result">
              <div class="atd-label">{{ $t('at_result') }}</div>
              <div class="atd-text atd-result" :data-testid="`task-result-${task.id}`">{{ task.result }}</div>
            </template>
            <v-alert v-if="task.error" type="error" variant="tonal" density="compact" class="mt-2">{{ task.error }}</v-alert>
          </div>
          <v-sheet v-if="task.status === 'waiting_human' && task.question" border rounded="lg" class="atd-ask pa-3 mt-2">
            <div class="text-caption font-weight-bold text-warning mb-1">{{ $t(`at_ask_${task.question.kind}`) }}</div>
            <AgentTaskAnswer :tenant-id="tenantId" :task="task" :can-edit="canEdit" :max-budget="maxBudget" :mine="mine" @answered="load"
              @notify="(text, color) => emit('notify', text, color)" @taught="emit('taught')" />
          </v-sheet>
        </div>
      </div>

      <!-- Files sent with the task, then those the agents made -->
      <template v-for="group in fileGroups" :key="group.title">
        <v-divider />
        <div class="pa-3" :data-testid="group.title">
          <div class="text-overline text-medium-emphasis px-1">{{ $t(group.title) }}</div>
          <v-list density="compact" class="py-0">
            <v-list-item v-for="file in group.files" :key="file.id" :title="file.name" :subtitle="file.uploaded ? formatSize(file.size) : `${formatSize(file.size)} · ${taskTitle(file.task_id)}`"
              :prepend-icon="artifactIcon({ name: file.name, contentType: file.content_type })" :active="openFileId === file.id" color="primary"
              :data-testid="`task-file-${file.id}`" @click="openFile(file)">
              <template #append>
                <v-btn icon="mdi-arrow-expand-right" size="small" variant="text" :aria-label="$t('art_open_named', { name: file.name })" :title="$t('art_open')"
                  :data-testid="`task-file-open-${file.id}`" @click.stop="openFile(file)" />
                <v-btn icon="mdi-download" size="small" variant="text" :loading="downloading === file.id" :aria-label="$t('at_download')"
                  @click.stop="download(file.id, file.task_id, file.name)" />
              </template>
            </v-list-item>
          </v-list>
        </div>
      </template>

      <!-- What happened, newest last -->
      <v-divider v-if="!root.restricted" />
      <div v-if="!root.restricted" class="pa-3">
        <div class="text-overline text-medium-emphasis px-1">{{ $t('at_history') }}</div>
        <div v-for="event in tree.events" :key="event.id || event.task_id + event.at" class="atd-event" :data-testid="`task-event-${event.kind}`">
          <v-icon size="16" class="mt-1" :color="eventColor(event.kind)">{{ eventIcon(event.kind) }}</v-icon>
          <div class="flex-grow-1 min-w-0">
            <div class="text-caption text-medium-emphasis">
              {{ formatTime(event.at) }} · {{ refName(event.actor) }} · {{ $t(`at_event_${event.kind}`) }}
              <template v-if="tree.tasks.length > 1"> · {{ taskTitle(event.task_id) }}</template>
            </div>
            <div v-if="event.text" class="text-body-2 atd-text">{{ clip(event.text, 600) }}</div>
            <div v-if="eventDecision(event)" class="text-body-2">{{ eventDecision(event) }}</div>
            <a v-if="canOpenSessions && sessionOf(event)" href="#" class="text-caption" :data-testid="`task-session-${event.id}`"
              @click.prevent="emit('open-session', sessionOf(event), event.task_id)">{{ $t('at_open_session') }}</a>
          </div>
        </div>
      </div>
    </template>

    <v-dialog :model-value="!!confirm" max-width="440" @update:model-value="!$event && (confirm = '')">
      <v-card>
        <v-card-title>{{ $t(confirm === 'cancel' ? 'at_cancel_title' : 'at_delete_title') }}</v-card-title>
        <v-card-text>{{ $t(confirm === 'cancel' ? 'at_cancel_body' : 'at_delete_body') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirm = ''">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" data-testid="task-confirm" @click="act">{{ $t(confirm === 'cancel' ? 'at_cancel' : 'at_delete') }}</v-btn>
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
import { artifactIcon } from '../artifacts/artifactKinds'
import AgentTaskAnswer from './AgentTaskAnswer.vue'
import { STATUS_COLOR, STATUS_ICON, formatSize, formatUSD, isOpen, treeOrder } from './types'
import type { TaskEvent, TaskFile, TaskRef, TaskTree } from './types'

const props = defineProps<{
  tenantId: string
  taskId: string
  canEdit: boolean
  canOpenSessions?: boolean
  // Whoever hears open-session can show a task's run at work, too (no id).
  canWatchLive?: boolean
  maxBudget?: number
  // The viewer's own task, with their assistants.
  mine?: boolean
}>()
const emit = defineEmits<{
  (event: 'notify', text: string, color?: string): void
  (event: 'changed'): void
  (event: 'deleted', id: string): void
  (event: 'open-session', id: string, taskId: string): void
  (event: 'taught'): void
}>()
const { t, locale } = useI18n()

const tree = ref<TaskTree | null>(null)
const loading = ref(false)
const loadError = ref('')
const expanded = ref(new Set<string>())
const confirm = ref<'' | 'cancel' | 'delete'>('')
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
const fileGroups = computed(() => {
  const files = tree.value?.files || []
  return [
    { title: 'at_files_given', files: files.filter(file => file.uploaded) },
    { title: 'at_files', files: files.filter(file => !file.uploaded) },
  ].filter(group => group.files.length)
})
const ordered = computed(() => treeOrder(tree.value?.tasks || []))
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
function clip(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max)}…` : text
}
function formatTime(iso: string): string {
  return new Date(iso).toLocaleString(locale.value === 'en' ? 'en-US' : 'vi-VN', { dateStyle: 'short', timeStyle: 'short' })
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
    // Open the task a person gave, and any task that ended with a result.
    if (first) expanded.value = new Set([data.root_id])
  } catch (err) {
    if (id !== version) return
    const status = (err as { response?: { status?: number } })?.response?.status
    loadError.value = t(status === 404 ? 'at_not_found' : 'at_load_failed')
    if (status === 404) tree.value = null
  } finally {
    if (id === version) loading.value = false
  }
}

async function act() {
  const action = confirm.value
  confirm.value = ''
  if (!action || !root.value) return
  acting.value = action
  const base = `/tenants/${props.tenantId}/agent-tasks/${encodeURIComponent(root.value.id)}`
  try {
    if (action === 'cancel') {
      await api.post(`${base}/cancel`)
      emit('notify', t('at_cancelled'))
      emit('changed')
      await load()
    } else {
      await api.delete(base)
      emit('notify', t('at_deleted'))
      emit('deleted', root.value.id)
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
  void load()
}, { immediate: true })

defineExpose({ load, tree })
</script>

<style scoped>
.atd-title { word-break: break-word; }
.atd-node { padding: 8px 6px; border-radius: 8px; }
.atd-node + .atd-node { border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); }
.atd-body { padding-left: 26px; }
.atd-label { font-size: .72rem; text-transform: uppercase; letter-spacing: .04em; color: rgba(var(--v-theme-on-surface), .55); margin-top: 6px; }
.atd-text { white-space: pre-wrap; word-break: break-word; }
.atd-result { max-height: 360px; overflow-y: auto; }
.atd-event { display: flex; gap: 8px; padding: 6px 4px; }
.atd-ask { border-left: 3px solid rgb(var(--v-theme-warning)) !important; margin-left: 26px; }
.cursor-pointer { cursor: pointer; }
.min-w-0 { min-width: 0; }
</style>
