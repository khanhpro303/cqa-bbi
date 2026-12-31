<!-- Agents that still answer through a Langflow flow, and moving them off it.
     The page shows this only while there are any. -->
<template>
  <v-card class="cqa-floating mb-4" variant="flat" elevation="0" data-testid="native-move">
    <div class="cqa-floating-head">
      <div class="flex-grow-1 intro">
        <h2>{{ t('nm_title', { n: rows.length || count }) }}</h2>
        <p>{{ t('nm_intro') }}</p>
      </div>
      <v-btn
        v-if="rows.length > 1"
        color="primary"
        variant="flat"
        class="text-none"
        prepend-icon="mdi-swap-horizontal"
        :loading="moving.size > 1"
        :disabled="!ready.length || moving.size > 0"
        data-testid="native-move-all"
        @click="move(ready)"
      >{{ t('nm_move_all', { n: ready.length }) }}</v-btn>
    </div>

    <v-progress-linear v-if="loading" indeterminate color="primary" :aria-label="t('loading')" />
    <v-alert v-if="loadFailed" type="error" variant="tonal" density="compact" class="mx-4 mb-4" data-testid="native-move-error">
      {{ t('nm_load_failed') }}
      <v-btn variant="text" size="small" @click="load">{{ t('retry') }}</v-btn>
    </v-alert>
    <v-alert v-else-if="!available" type="warning" variant="tonal" density="compact" class="mx-4 mb-4">{{ t('ag_runtime_native_missing') }}</v-alert>

    <ul v-if="rows.length" class="moves">
      <li v-for="row in rows" :key="row.id" class="move" :data-testid="`native-move-${row.key}`">
        <div class="who">
          <strong>{{ row.name }}</strong>
          <span>{{ t(`ag_audience_${row.audience}`) }}<template v-if="!row.is_active"> · {{ t('ag_inactive') }}</template></span>
        </div>
        <AgentModelFields
          v-model:provider="row.provider"
          v-model:model="row.model"
          :tenant-id="tenantId"
          :hint="modelHint(row)"
          :disabled="moving.has(row.id)"
        />
        <v-btn
          v-if="hardBlocker(row) === 'browser_tasks'"
          variant="outlined"
          class="text-none act"
          :loading="loading"
          :data-testid="`native-move-again-${row.key}`"
          @click="load"
        >{{ t('nm_again') }}</v-btn>
        <v-btn
          v-else-if="hardBlocker(row)"
          variant="outlined"
          class="text-none act"
          :data-testid="`native-move-open-${row.key}`"
          @click="emit('open', row.id)"
        >{{ t('nm_open') }}</v-btn>
        <v-btn
          v-else
          color="primary"
          variant="tonal"
          class="text-none act"
          :loading="moving.has(row.id)"
          :disabled="!isReady(row) || moving.size > 0"
          :data-testid="`native-move-one-${row.key}`"
          @click="move([row])"
        >{{ t('nm_move') }}</v-btn>
        <p v-if="problem(row)" class="problem" :role="failures[row.id] ? 'alert' : undefined" :data-testid="`native-move-problem-${row.key}`">{{ problem(row) }}</p>
      </li>
    </ul>
    <p v-if="rows.length" class="notes">
      {{ t('nm_undo') }}
      <template v-if="rows.some(takesTasksOnceMoved)">{{ t('nm_tasks') }}</template>
    </p>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AgentModelFields from './AgentModelFields.vue'
import { canRunTasks } from './agentDraft'
import type { AgentKind, Audience } from './types'

interface MoveRow {
  id: string
  key: string
  name: string
  audience: Audience
  kind: AgentKind
  is_active: boolean
  flow_model: string
  provider: string
  model: string
  same_model: boolean
  blockers: string[]
}
interface MoveResult { id: string, name: string, ok: boolean, error?: string, message?: string, warning?: string }

const props = defineProps<{
  tenantId: string
  // Agents the page knows are still on Langflow, shown until the list is here.
  count: number
  // Goes up when an agent changed elsewhere on the page.
  version: number
}>()
const emit = defineEmits<{
  open: [id: string]
  moved: []
  notify: [text: string, color: string]
}>()
const { t } = useI18n()

const rows = ref<MoveRow[]>([])
const suggested = ref<Record<string, string>>({})
const available = ref(true)
const loading = ref(false)
const loadFailed = ref(false)
const moving = ref(new Set<string>())
const failures = ref<Record<string, string>>({})

const pick = (row: MoveRow) => `${row.provider}/${(row.model || '').trim()}`
// What only changing the agent itself, or waiting, can solve.
const hardBlocker = (row: MoveRow) => row.blockers.find(code => code === 'prompt' || code === 'browser_tasks')
// The server judged the model it suggested; another one is judged on the move.
const modelBlocker = (row: MoveRow) => pick(row) === suggested.value[row.id] ? row.blockers.find(code => code === 'key' || code === 'model') : undefined
const isReady = (row: MoveRow) => available.value && !hardBlocker(row) && !modelBlocker(row) && !!row.provider && !!row.model?.trim()
const ready = computed(() => rows.value.filter(isReady))
const takesTasksOnceMoved = (row: MoveRow) => canRunTasks({ ...row, runtime: 'native' })

function modelHint(row: MoveRow): string {
  if (!row.flow_model) return t('nm_model_unknown')
  return row.same_model && pick(row) === suggested.value[row.id] ? t('nm_model_same') : t('nm_model_flow', { model: row.flow_model })
}

const ERROR_CODES = ['prompt', 'key', 'model', 'browser_tasks', 'key_rejected', 'model_missing', 'quota', 'model_failed', 'permission_denied', 'not_found', 'save_failed']
function errorText(code: string | undefined, message?: string): string {
  return message || t(`nm_err_${code && ERROR_CODES.includes(code) ? code : 'save_failed'}`)
}
function problem(row: MoveRow): string {
  const blocker = hardBlocker(row) || modelBlocker(row)
  return failures.value[row.id] || (blocker ? errorText(blocker) : '')
}

let request = 0
async function load() {
  const current = ++request
  loading.value = true
  loadFailed.value = false
  try {
    const { data } = await api.get<{ agents: MoveRow[], native_available: boolean }>(`/tenants/${props.tenantId}/ai-agents/native-move`)
    if (current !== request) return
    // A model somebody chose here stays when the list is read again.
    const chosen = new Map(rows.value.filter(row => pick(row) !== suggested.value[row.id]).map(row => [row.id, row]))
    const list = data.agents || []
    suggested.value = Object.fromEntries(list.map(row => [row.id, pick(row)]))
    rows.value = list.map(row => {
      const mine = chosen.get(row.id)
      return mine ? { ...row, provider: mine.provider, model: mine.model } : row
    })
    available.value = data.native_available
  } catch {
    if (current === request) loadFailed.value = true
  } finally {
    if (current === request) loading.value = false
  }
}

async function move(list: MoveRow[]) {
  if (!list.length || moving.value.size) return
  moving.value = new Set(list.map(row => row.id))
  failures.value = Object.fromEntries(Object.entries(failures.value).filter(([id]) => !moving.value.has(id)))
  try {
    const { data } = await api.post<{ results: MoveResult[] }>(`/tenants/${props.tenantId}/ai-agents/native-move`, {
      agents: list.map(row => ({ id: row.id, provider: row.provider, model: row.model.trim() })),
    })
    report(data.results || [])
  } catch (err: any) {
    emit('notify', t(err.response?.data?.error === 'native_unavailable' ? 'ag_runtime_native_missing' : 'nm_failed'), 'error')
  } finally {
    moving.value = new Set()
  }
}

function report(results: MoveResult[]) {
  const moved = results.filter(result => result.ok)
  const refused = results.filter(result => !result.ok)
  failures.value = { ...failures.value, ...Object.fromEntries(refused.map(result => [result.id, errorText(result.error, result.message)])) }
  if (refused.length) emit('notify', t('nm_some_failed', { ok: moved.length, n: results.length }), 'warning')
  else emit('notify', t('nm_moved', { n: moved.length }), 'success')
  const noBrowser = moved.filter(result => result.warning === 'browser_grant').map(result => result.name)
  if (noBrowser.length) emit('notify', t('nm_browser_grant', { names: noBrowser.join(', ') }), 'warning')
  if (!moved.length) return
  rows.value = rows.value.filter(row => !moved.some(result => result.id === row.id))
  emit('moved')
}

// Read again when an agent was edited, moved or restored elsewhere on the page.
watch(() => props.version, load, { immediate: true })
</script>

<style scoped>
.cqa-floating { container: native-move / inline-size; }
.intro { flex-basis: 240px; }
.intro h2 { font-size: 1rem; font-weight: 650; line-height: 1.4; }
.moves { list-style: none; margin: 0; padding: 0; }
.move {
  display: grid;
  grid-template-columns: minmax(140px, 1fr) minmax(0, 2.6fr) 124px;
  align-items: start;
  gap: 8px 16px;
  padding: 14px 20px;
  border-top: 1px solid var(--cqa-line);
}
.who { display: grid; gap: 2px; padding-top: 6px; min-width: 0; }
.who strong { font-weight: 600; overflow-wrap: anywhere; }
.who span { font-size: 0.8125rem; color: var(--cqa-muted); }
.act { margin-top: 4px; }
.problem { grid-column: 2 / -1; margin: 0; font-size: 0.8125rem; line-height: 1.45; color: rgb(var(--v-theme-error)); }
.notes { margin: 0; padding: 12px 20px 16px; border-top: 1px solid var(--cqa-line); font-size: 0.8125rem; line-height: 1.5; color: var(--cqa-muted); }
@container native-move (max-width: 760px) {
  .move { grid-template-columns: minmax(0, 1fr) auto; }
  .move > .cqa-pair, .problem { grid-column: 1 / -1; }
  .move > .cqa-pair { grid-row: 2; }
  .act { grid-row: 1; grid-column: 2; margin: 0; }
}
</style>
