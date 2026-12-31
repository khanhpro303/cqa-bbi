<template>
  <div class="amem-list" data-testid="agent-memory-list">
    <div v-if="!compact" class="d-flex flex-wrap align-center ga-2 mb-3">
      <v-text-field
        v-model="filters.q" :label="$t('amem_search')" prepend-inner-icon="mdi-magnify" density="compact" variant="outlined"
        hide-details clearable class="amem-filter-search" data-testid="agent-memory-search" @update:model-value="reloadSoon"
      />
      <v-select v-model="filters.scope" :items="scopeItems" density="compact" variant="outlined" hide-details class="amem-filter" @update:model-value="load" />
      <v-select v-model="filters.origin" :items="originItems" density="compact" variant="outlined" hide-details class="amem-filter" @update:model-value="load" />
      <v-switch
        v-if="manager" v-model="filters.all" :label="$t('amem_all_staff')" color="primary" density="compact" hide-details inset
        data-testid="agent-memory-all" @update:model-value="load"
      />
      <v-spacer />
      <v-btn color="primary" prepend-icon="mdi-bookmark-plus-outline" data-testid="agent-memory-add" data-guide="memory-add" @click="openEditor()">{{ $t('amem_add') }}</v-btn>
    </div>
    <div v-else class="d-flex align-center mb-2">
      <v-icon size="18" color="warning" class="mr-2">mdi-bookmark-multiple-outline</v-icon>
      <div class="text-subtitle-2">{{ title }}</div>
      <v-spacer />
      <v-btn v-if="!readonly" size="small" variant="text" prepend-icon="mdi-bookmark-plus-outline" data-testid="agent-memory-add" @click="openEditor()">{{ $t('amem_add') }}</v-btn>
    </div>

    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-2">{{ error }}</v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />
    <div v-if="!loading && !items.length && !error" class="text-body-2 text-medium-emphasis py-1" data-testid="agent-memory-empty">{{ emptyText }}</div>

    <div
      v-for="m in items" :key="m.id" class="amem-item" :class="{ 'amem-item--ai': m.origin === 'ai' }"
      :data-testid="`agent-memory-${m.short_id}`"
    >
      <v-icon v-if="m.origin === 'ai'" class="amem-bookmark" color="warning" size="24" aria-hidden="true">mdi-bookmark</v-icon>
      <div class="d-flex flex-wrap align-center ga-1 mb-1 amem-chips">
        <v-chip v-if="m.origin === 'ai'" size="x-small" color="warning" variant="flat" prepend-icon="mdi-robot-outline" data-testid="agent-memory-ai">
          {{ $t('amem_origin_ai') }}
        </v-chip>
        <v-chip size="x-small" :color="m.scope === 'company' ? 'indigo' : 'teal'" variant="tonal">
          {{ m.scope === 'company' ? $t('amem_scope_company') : $t('amem_scope_personal') }}
        </v-chip>
        <v-chip v-if="m.scope === 'personal' && !m.mine && m.owner_name" size="x-small" variant="outlined" prepend-icon="mdi-account-tie-outline">
          {{ $t('amem_owner', { name: m.owner_name }) }}
        </v-chip>
        <v-chip v-for="code in m.customer_codes || []" :key="`c-${code}`" size="x-small" variant="outlined" prepend-icon="mdi-account-outline">{{ code }}</v-chip>
        <v-chip v-for="topic in m.topics || []" :key="`t-${topic}`" size="x-small" variant="outlined" prepend-icon="mdi-book-open-variant">{{ topic }}</v-chip>
        <v-chip v-if="m.guards_actions" size="x-small" color="deep-orange" variant="tonal" prepend-icon="mdi-shield-check-outline">{{ $t('amem_guards') }}</v-chip>
      </div>
      <div class="amem-content">{{ m.content }}</div>
      <div v-if="m.origin === 'ai' && m.source_text" class="amem-source text-caption text-medium-emphasis" :title="$t('amem_source')">
        <v-icon size="12" class="mr-1">mdi-format-quote-open</v-icon>{{ m.source_text }}
      </div>
      <div class="d-flex align-center flex-wrap ga-1 text-caption text-medium-emphasis mt-1">
        <code class="amem-id">{{ m.short_id }}</code>
        <span v-if="m.author_name">· {{ $t('amem_taught_by', { name: m.author_name }) }}</span>
        <span>· {{ formatDateOnly(m.updated_at) }}</span>
        <v-spacer />
        <template v-if="!readonly">
          <v-btn v-if="m.can_edit" icon="mdi-pencil-outline" size="x-small" variant="text" :aria-label="$t('amem_edit')" :data-testid="`agent-memory-edit-${m.short_id}`" @click="openEditor(m)" />
          <v-btn v-if="m.can_archive ?? m.can_edit" icon="mdi-bookmark-remove-outline" size="x-small" variant="text" color="error" :aria-label="$t('amem_archive')" :data-testid="`agent-memory-archive-${m.short_id}`" @click="archiveTarget = m" />
        </template>
      </div>
    </div>
    <div v-if="total > items.length" class="text-caption text-medium-emphasis mt-1">{{ $t('amem_more', { n: total - items.length }) }}</div>

    <v-dialog v-model="editor.open" max-width="640">
      <v-card>
        <v-card-title>{{ editor.id ? $t('amem_edit') : $t('amem_add') }}</v-card-title>
        <v-card-text>
          <v-textarea
            v-model="editor.form.content" :label="$t('amem_content')" :hint="$t('amem_content_hint')" persistent-hint
            :counter="MAX_CONTENT" rows="3" auto-grow variant="outlined" class="mb-3" data-testid="agent-memory-content"
          />
          <v-combobox
            v-model="editor.form.customer_codes" :label="$t('amem_codes')" :hint="$t('amem_codes_hint')" persistent-hint
            multiple chips closable-chips variant="outlined" class="mb-3" data-testid="agent-memory-codes"
            @update:model-value="v => editor.form.customer_codes = normalizeCodes(v)"
          />
          <v-autocomplete
            v-model="editor.form.topics" :items="topics" item-title="key" item-value="key" :label="$t('amem_topics')"
            :hint="$t('amem_topics_hint')" persistent-hint multiple chips closable-chips variant="outlined" class="mb-3"
          >
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :subtitle="item.description" />
            </template>
          </v-autocomplete>
          <v-select
            v-model="editor.form.scope" :items="editorScopes" :label="$t('amem_scope')" variant="outlined"
            :hint="manager ? '' : $t('amem_scope_hint_member')" persistent-hint :disabled="!manager" class="mb-3"
          />
          <v-switch v-model="editor.form.guards_actions" :label="$t('amem_guards')" color="deep-orange" inset hide-details />
          <div class="text-caption text-medium-emphasis">{{ $t('amem_guards_hint') }}</div>
          <v-alert v-if="editor.error" type="error" variant="tonal" density="compact" class="mt-3">{{ editor.error }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="editor.open = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="editor.saving" :disabled="!editor.form.content.trim()" data-testid="agent-memory-save" @click="save">
            {{ $t('save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog :model-value="!!archiveTarget" max-width="420" @update:model-value="v => { if (!v) archiveTarget = null }">
      <v-card>
        <v-card-title>{{ $t('amem_archive') }}</v-card-title>
        <v-card-text>
          <div class="mb-2">{{ $t('amem_archive_confirm') }}</div>
          <div class="amem-content text-medium-emphasis">{{ archiveTarget?.content }}</div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="archiveTarget = null">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="archiving" data-testid="agent-memory-archive-confirm" @click="archive">{{ $t('amem_archive') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack.show" :color="snack.color" :timeout="snack.color === 'warning' ? 9000 : 2500">{{ snack.text }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateOnly } from '../chat-memory/labels'
import {
  type AgentMemory, type GuideTopic, type MemoryInput, type MemoryOrigin, type MemoryScope,
  archiveMemory, listMemories, listTopics, memoryErrorKey, saveMemory,
} from './api'

// The AI's long-term memory as a list: the whole page (no filter props),
// or the memories about some customers or one playbook topic (compact).
// Memories the AI wrote itself are marked like a bookmark.
const props = withDefaults(defineProps<{
  tenantId: string
  customerCodes?: string[]
  topic?: string
  compact?: boolean
  readonly?: boolean
  limit?: number
}>(), { customerCodes: () => [], topic: '', compact: false, readonly: false, limit: 0 })

const { t } = useI18n()
const MAX_CONTENT = 600

const items = ref<AgentMemory[]>([])
const total = ref(0)
const manager = ref(false)
const loading = ref(false)
const error = ref('')
const filters = reactive({ q: '', scope: '' as MemoryScope | '', origin: '' as MemoryOrigin | '', all: false })
const topics = ref<GuideTopic[]>([])
const archiveTarget = ref<AgentMemory | null>(null)
const archiving = ref(false)
const snack = reactive({ show: false, text: '', color: 'success' })
const editor = reactive({
  open: false, id: '', saving: false, error: '',
  form: { content: '', customer_codes: [], topics: [], scope: 'personal', guards_actions: false } as MemoryInput,
})

const title = computed(() => props.topic ? t('amem_section_topic') : t('amem_section_customer'))
const emptyText = computed(() => props.topic ? t('amem_empty_topic') : props.customerCodes.length ? t('amem_empty_customer') : t('amem_empty'))
const scopeItems = computed(() => [
  { title: t('amem_scope_any'), value: '' },
  { title: t('amem_scope_personal'), value: 'personal' },
  { title: t('amem_scope_company'), value: 'company' },
])
const originItems = computed(() => [
  { title: t('amem_origin_any'), value: '' },
  { title: t('amem_origin_ai'), value: 'ai' },
  { title: t('amem_origin_manual'), value: 'manual' },
])
const editorScopes = computed(() => scopeItems.value.filter(i => i.value))

let seq = 0
async function load() {
  if (!props.tenantId) return
  const mine = ++seq
  loading.value = true
  error.value = ''
  try {
    const res = await listMemories(props.tenantId, {
      customerCodes: props.customerCodes, topic: props.topic, q: filters.q, scope: filters.scope,
      origin: filters.origin, all: filters.all, limit: props.limit || undefined,
    })
    if (mine !== seq) return
    items.value = res.items
    total.value = res.total
    manager.value = res.manager
  } catch {
    if (mine === seq) error.value = t('amem_load_failed')
  } finally {
    if (mine === seq) loading.value = false
  }
}

let timer: ReturnType<typeof setTimeout> | undefined
function reloadSoon() {
  clearTimeout(timer)
  timer = setTimeout(load, 300)
}
onUnmounted(() => clearTimeout(timer))

watch(() => [props.tenantId, props.topic, props.customerCodes.join(',')], load, { immediate: true })

function normalizeCodes(values: unknown): string[] {
  const list = Array.isArray(values) ? values : []
  // As the server keeps them: "S084 - Chợ Bảo Hộ" is customer S084.
  return [...new Set(list.map(v => String(v).split(' - ')[0]!.trim().toUpperCase()).filter(Boolean))]
}

async function openEditor(m?: AgentMemory) {
  editor.id = m?.id || ''
  editor.error = ''
  editor.form = m
    ? { content: m.content, customer_codes: [...(m.customer_codes || [])], topics: [...(m.topics || [])], scope: m.scope, guards_actions: m.guards_actions }
    : { content: '', customer_codes: [...props.customerCodes], topics: props.topic ? [props.topic] : [], scope: 'personal', guards_actions: false }
  editor.open = true
  if (!topics.value.length) {
    try { topics.value = await listTopics(props.tenantId) } catch { /* topics stay empty: the field still works without */ }
  }
}

function notify(text: string, color = 'success') {
  Object.assign(snack, { show: true, text, color })
}

async function save() {
  editor.saving = true
  editor.error = ''
  try {
    const res = await saveMemory(props.tenantId, { ...editor.form, content: editor.form.content.trim() }, editor.id || undefined)
    editor.open = false
    const problems = [
      res.ignored_topics?.length ? t('amem_ignored_topics', { topics: res.ignored_topics.join(', ') }) : '',
      res.ignored_codes?.length ? t('amem_ignored_codes', { codes: res.ignored_codes.join(', ') }) : '',
      res.guard_gap ? (res.guard_gap_codes?.length ? t('amem_guard_gap_codes', { codes: res.guard_gap_codes.join(', ') }) : t('amem_guard_gap')) : '',
    ].filter(Boolean)
    const saved = res.existing ? t('amem_already_known') : t('amem_saved')
    notify([saved, ...problems].join(' '), problems.length ? 'warning' : 'success')
    await load()
  } catch (err) {
    editor.error = t(memoryErrorKey(err))
  } finally {
    editor.saving = false
  }
}

async function archive() {
  const target = archiveTarget.value
  if (!target) return
  archiving.value = true
  try {
    await archiveMemory(props.tenantId, target.id)
    archiveTarget.value = null
    notify(t('amem_archived'))
    await load()
  } catch (err) {
    notify(t(memoryErrorKey(err)), 'error')
  } finally {
    archiving.value = false
  }
}

defineExpose({ load })
</script>

<style scoped>
.amem-filter-search { min-width: 220px; max-width: 320px; }
.amem-filter { max-width: 170px; }
.amem-item {
  position: relative;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
  padding: 10px 40px 8px 12px;
  margin-bottom: 8px;
}
/* What the AI wrote itself: a bookmark ribbon on a highlighted note. */
.amem-item--ai {
  border-left: 4px solid rgb(var(--v-theme-warning));
  background: rgba(var(--v-theme-warning), 0.08);
}
.amem-bookmark { position: absolute; top: -3px; right: 12px; }
.amem-content { white-space: pre-wrap; word-break: break-word; }
.amem-source { font-style: italic; margin-top: 2px; white-space: pre-wrap; word-break: break-word; }
.amem-id { font-size: 11px; }
</style>
