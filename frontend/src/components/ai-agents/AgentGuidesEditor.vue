<template>
  <div class="form-section" data-testid="agent-guides">
    <div class="d-flex align-center flex-wrap ga-2 mb-1">
      <div class="section-title mb-0">
        <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-book-open-variant</v-icon>
        {{ $t('ag_guides_title') }}
        <v-chip size="x-small" class="ml-2 tabular" variant="tonal" color="primary" data-testid="agent-guides-count">{{ rows.length }}/{{ MAX_PLAYBOOKS }}</v-chip>
      </div>
      <v-spacer />
      <v-btn v-if="!readonly" size="small" variant="tonal" prepend-icon="mdi-plus" :disabled="rows.length >= MAX_PLAYBOOKS"
        data-testid="agent-guide-add" @click="addTopic">{{ $t('ag_guides_add') }}</v-btn>
    </div>
    <div class="field-hint mb-3">{{ $t('ag_guides_hint') }}</div>
    <v-alert v-if="inlineGuides" type="info" variant="tonal" density="compact" class="mb-3" data-testid="agent-guides-inline">
      {{ $t('ag_guides_inline') }}
    </v-alert>
    <v-alert v-if="roleTooLong" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="agent-guides-role-warning">
      {{ $t('ag_guides_role_long', { n: roleLength.toLocaleString('vi-VN'), max: MAX_ROLE_WITH_PLAYBOOKS.toLocaleString('vi-VN') }) }}
    </v-alert>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" data-testid="agent-guides-error">{{ error }}</v-alert>
    <div v-if="rows.length === 0" class="field-hint py-2" data-testid="agent-guides-empty">{{ $t('ag_guides_empty') }}</div>

    <v-expansion-panels v-else v-model="open" multiple variant="accordion" class="guide-panels">
      <v-expansion-panel v-for="row in rows" :key="row.id" :value="row.id" elevation="0" class="guide-panel" :data-testid="`agent-guide-${row.key || row.id}`">
        <v-expansion-panel-title class="guide-panel-title">
          <div class="d-flex align-center flex-wrap ga-2 min-w-0 flex-grow-1 mr-2">
            <code class="tool-code">{{ row.key || '—' }}</code>
            <span class="text-body-2 text-truncate">{{ row.description || $t('ag_guides_no_description') }}</span>
            <v-chip v-if="builtinTitle(row.key)" size="x-small" color="indigo" variant="tonal">{{ $t('ag_guides_extends_short') }}</v-chip>
            <v-spacer />
            <v-chip size="x-small" variant="tonal" :color="row.tools_source === 'manual' ? 'deep-orange' : 'purple'" :data-testid="`agent-guide-source-${row.id}`">
              <v-icon start size="12">{{ row.tools_source === 'manual' ? 'mdi-hand-back-right-outline' : 'mdi-auto-fix' }}</v-icon>
              {{ toolSummary(row) }}
            </v-chip>
          </div>
        </v-expansion-panel-title>
        <v-expansion-panel-text>
          <v-row dense>
            <v-col cols="12" md="4">
              <v-text-field
                :model-value="row.key"
                :label="$t('ag_guides_key')"
                :hint="$t('ag_guides_key_hint')"
                persistent-hint
                :error-messages="keyError(row)"
                :readonly="readonly"
                density="comfortable"
                variant="outlined"
                class="font-mono-field"
                :data-testid="`agent-guide-key-${row.id}`"
                @update:model-value="v => update(row, { key: (v || '').trim().toLowerCase() })"
              />
            </v-col>
            <v-col cols="12" md="8">
              <v-text-field
                :model-value="row.description"
                :label="$t('ag_guides_description')"
                :hint="$t('ag_guides_description_hint')"
                persistent-hint
                :counter="MAX_PLAYBOOK_DESCRIPTION"
                :error-messages="descriptionError(row)"
                :readonly="readonly"
                density="comfortable"
                variant="outlined"
                :data-testid="`agent-guide-description-${row.id}`"
                @update:model-value="v => update(row, { description: v || '' })"
              />
            </v-col>
          </v-row>
          <v-alert v-if="builtinTitle(row.key)" type="info" variant="tonal" density="compact" class="my-2" :data-testid="`agent-guide-extends-${row.id}`">
            {{ t('ag_guides_extends', { title: builtinTitle(row.key) }) }}
          </v-alert>
          <v-textarea
            :model-value="row.content"
            :label="$t('ag_guides_content')"
            :counter="MAX_PLAYBOOK_CONTENT"
            :error-messages="contentError(row)"
            :readonly="readonly"
            rows="5"
            max-rows="16"
            auto-grow
            variant="outlined"
            class="mt-2 prompt-field"
            :data-testid="`agent-guide-content-${row.id}`"
            @update:model-value="v => update(row, { content: v || '' })"
          />
          <div class="d-flex align-start flex-wrap ga-2 mt-1">
            <v-autocomplete
              :model-value="row.tools"
              :items="toolItems"
              item-title="title"
              item-value="value"
              :label="$t('ag_guides_tools')"
              :hint="row.tools_source === 'manual' ? $t('ag_guides_tools_manual_hint') : $t('ag_guides_tools_ai_hint')"
              persistent-hint
              :no-data-text="$t('ag_guides_tools_none_available')"
              :readonly="readonly"
              :disabled="mapping === row.id"
              multiple
              chips
              closable-chips
              density="comfortable"
              variant="outlined"
              class="flex-grow-1 guide-tools"
              :data-testid="`agent-guide-tools-${row.id}`"
              @update:model-value="v => update(row, { tools: v || [], tools_source: 'manual', tools_fingerprint: '' })"
            />
            <v-btn v-if="!readonly" variant="tonal" color="purple" prepend-icon="mdi-auto-fix" class="mt-2"
              :loading="mapping === row.id" :disabled="!!mapping || !row.key || !row.content.trim() || !row.description.trim()"
              :data-testid="`agent-guide-ai-${row.id}`" @click="aiMap(row)">{{ $t('ag_guides_ai_map') }}</v-btn>
            <v-btn v-if="!readonly" variant="text" color="error" prepend-icon="mdi-delete-outline" class="mt-2"
              :data-testid="`agent-guide-remove-${row.id}`" @click="remove(row)">{{ $t('delete') }}</v-btn>
          </div>
          <!-- What staff taught the AI for this topic: it rides with the guide. -->
          <AgentMemoryList
            v-if="row.savedKey && row.key === row.savedKey"
            :tenant-id="tenantId"
            :topic="row.key"
            :readonly="readonly"
            compact
            :limit="20"
            class="mt-4"
            :data-testid="`agent-guide-memories-${row.id}`"
          />
        </v-expansion-panel-text>
      </v-expansion-panel>
    </v-expansion-panels>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { BuiltinGuide, GuideToolsSource, Playbook } from './types'
import {
  MAX_PLAYBOOKS, MAX_PLAYBOOK_CONTENT, MAX_PLAYBOOK_DESCRIPTION, MAX_ROLE_WITH_PLAYBOOKS, SECTION_GUIDE_PREFIX,
} from './types'
import { AGENT_KEY_PATTERN } from './agentRules'
import AgentMemoryList from '../agent-memory/AgentMemoryList.vue'

const props = defineProps<{
  modelValue?: Record<string, Playbook>
  tenantId: string
  // The draft agent the topics belong to, for "AI gắn lại".
  agent: { kind?: string, audience?: string, tools: string[] }
  // The agent's tools a topic can be attached to.
  toolItems: { title: string, value: string }[]
  builtinGuides?: BuiltinGuide[]
  roleLength: number
  inlineGuides?: boolean
  readonly?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: Record<string, Playbook> | undefined]
  notify: [text: string, color: string]
}>()

const { t } = useI18n()

interface Row {
  id: string
  key: string
  description: string
  content: string
  tools: string[]
  tools_source?: GuideToolsSource
  tools_fingerprint?: string
  // savedKey is the key the topic was loaded with: memories are listed
  // only for a saved topic, not while a new key is typed.
  savedKey?: string
}

let nextId = 0
const rows = ref<Row[]>([])
const open = ref<string[]>([])
const mapping = ref('')
// The value last emitted, so the parent echoing it back does not reset
// the rows (and a key being typed).
let emitted = ''

function toRows(books?: Record<string, Playbook>): Row[] {
  return Object.entries(books || {}).map(([key, b]) => ({
    id: `g${++nextId}`, key, savedKey: key, description: b.description || '', content: b.content || '',
    tools: [...(b.tools || [])], tools_source: b.tools_source, tools_fingerprint: b.tools_fingerprint,
  }))
}

function toRecord(list: Row[]): Record<string, Playbook> | undefined {
  if (list.length === 0) return undefined
  const out: Record<string, Playbook> = {}
  for (const r of list) {
    const book: Playbook = { description: r.description, content: r.content }
    if (r.tools.length) book.tools = [...r.tools]
    if (r.tools_source) book.tools_source = r.tools_source
    if (r.tools_fingerprint) book.tools_fingerprint = r.tools_fingerprint
    out[r.key] = book
  }
  return out
}

watch(() => props.modelValue, value => {
  if (JSON.stringify(value ?? null) === emitted) return
  rows.value = toRows(value)
  open.value = []
  emitted = JSON.stringify(value ?? null)
}, { immediate: true })

function commit() {
  const value = toRecord(rows.value)
  emitted = JSON.stringify(value ?? null)
  emit('update:modelValue', value)
}

function update(row: Row, patch: Partial<Row>) {
  Object.assign(row, patch)
  commit()
}

function addTopic() {
  const row: Row = { id: `g${++nextId}`, key: '', description: '', content: '', tools: [] }
  rows.value.push(row)
  open.value = [...open.value, row.id]
  commit()
}

function remove(row: Row) {
  rows.value = rows.value.filter(r => r.id !== row.id)
  commit()
}

function builtinTitle(key: string): string {
  return props.builtinGuides?.find(g => g.key === key)?.title || ''
}

const toolNames = computed(() => new Map(props.toolItems.map(i => [i.value, i.title])))
function toolSummary(row: Row): string {
  const names = row.tools.map(n => toolNames.value.get(n) || n)
  if (names.length === 0) return row.tools_source === 'manual' ? t('ag_guides_tools_manual_none') : t('ag_guides_tools_ai_pending')
  return names.join(' · ')
}

const roleTooLong = computed(() => rows.value.length > 0 && props.roleLength > MAX_ROLE_WITH_PLAYBOOKS)

function keyError(row: Row): string {
  if (!row.key) return t('ag_guides_err_key_required')
  if (!AGENT_KEY_PATTERN.test(row.key) || row.key.startsWith(SECTION_GUIDE_PREFIX)) return t('ag_guides_err_key', { prefix: SECTION_GUIDE_PREFIX })
  if (rows.value.filter(r => r.key === row.key).length > 1) return t('ag_guides_err_key_duplicate')
  return ''
}
function descriptionError(row: Row): string {
  const n = [...row.description.trim()].length
  return n === 0 || [...row.description].length > MAX_PLAYBOOK_DESCRIPTION ? t('ag_guides_err_description', { max: MAX_PLAYBOOK_DESCRIPTION }) : ''
}
function contentError(row: Row): string {
  const n = [...row.content.trim()].length
  return n === 0 || [...row.content].length > MAX_PLAYBOOK_CONTENT ? t('ag_guides_err_content', { max: MAX_PLAYBOOK_CONTENT.toLocaleString('vi-VN') }) : ''
}

const error = ref('')
// validate reports the first problem (and opens its topic), '' when the
// topics can be saved.
function validate(): string {
  error.value = ''
  if (roleTooLong.value) error.value = t('ag_guides_role_long', { n: props.roleLength.toLocaleString('vi-VN'), max: MAX_ROLE_WITH_PLAYBOOKS.toLocaleString('vi-VN') })
  const bad = rows.value.find(r => keyError(r) || descriptionError(r) || contentError(r))
  if (bad) {
    error.value = t('ag_guides_err_topic', { key: bad.key || '—' })
    if (!open.value.includes(bad.id)) open.value = [...open.value, bad.id]
  }
  return error.value
}

// aiMap asks the tenant's AI for the topic's tools now; saving keeps them.
// An answer for a topic edited (or removed) meanwhile is dropped.
async function aiMap(row: Row) {
  mapping.value = row.id
  const asked = mappingBasis(row)
  try {
    const playbooks = toRecord(rows.value.filter(r => r.key === row.key))
    const { data } = await api.post(`/tenants/${props.tenantId}/ai-agents/guide-tools`, {
      kind: props.agent.kind || '', audience: props.agent.audience || '', tools: props.agent.tools, playbooks, topics: [row.key],
    })
    const got: Playbook | undefined = data?.topics?.[row.key]
    if (!got) throw new Error('no mapping')
    if (!rows.value.includes(row) || mappingBasis(row) !== asked) return
    update(row, { tools: [...(got.tools || [])], tools_source: 'ai', tools_fingerprint: got.tools_fingerprint || '' })
    emit('notify', t('ag_guides_ai_done', { key: row.key }), 'success')
  } catch {
    emit('notify', t('ag_guides_ai_failed'), 'error')
  } finally {
    mapping.value = ''
  }
}

function mappingBasis(row: Row): string {
  return JSON.stringify([row.key, row.description, row.content, row.tools, row.tools_source ?? ''])
}

defineExpose({ rows, validate, aiMap, addTopic, remove, update })
</script>

<style scoped>
.form-section {
  margin-top: 22px;
  padding-top: 20px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.section-title {
  display: flex;
  align-items: center;
  font-weight: 600;
  font-size: 0.9375rem;
  line-height: 1.4;
}
.field-hint {
  font-size: 0.75rem;
  line-height: 1.45;
  color: rgba(var(--v-theme-on-surface), 0.62);
}
.guide-panels {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  overflow: hidden;
}
.guide-panel + .guide-panel {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.guide-panel :deep(.v-expansion-panel__shadow) {
  display: none;
}
.guide-panel-title {
  min-height: 52px !important;
  padding: 8px 16px;
}
.tool-code {
  font-size: 0.75rem;
  padding: 1px 6px;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.75);
}
.guide-tools {
  min-width: 260px;
}
.font-mono-field :deep(input) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.84375rem;
}
.prompt-field :deep(textarea) {
  font-size: 0.875rem;
  line-height: 1.6;
}
.tabular {
  font-variant-numeric: tabular-nums;
}
</style>
