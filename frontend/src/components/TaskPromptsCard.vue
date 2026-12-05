<template>
  <v-card class="pa-6 mb-6" data-testid="task-prompts">
    <div class="text-subtitle-1 font-weight-bold mb-1">
      <v-icon start size="small">mdi-script-text-outline</v-icon>
      {{ $t('task_prompts_title') }}
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('task_prompts_desc') }}</div>

    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ loadError }}</v-alert>

    <div class="d-flex align-center ga-2 mb-3">
      <v-text-field
        v-model="search"
        :label="$t('task_prompt_search')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        variant="outlined"
        hide-details
        clearable
        data-testid="task-prompt-search"
      />
      <v-btn color="primary" variant="tonal" prepend-icon="mdi-plus" :disabled="!ruleGroupOptions.length || ruleBusy" data-testid="task-prompt-rule-add" @click="openRuleCreator">
        {{ $t('task_prompt_rule_add') }}
      </v-btn>
    </div>

    <v-expansion-panels v-model="openGroups" multiple variant="accordion">
      <v-expansion-panel v-for="group in groups" :key="group.key" :value="group.key" :data-testid="`task-prompt-group-${group.key}`">
        <v-expansion-panel-title>
          <span class="text-body-2 font-weight-medium">{{ $t(group.label) }}</span>
          <v-chip size="x-small" variant="tonal" class="ml-2">{{ group.items.length }}</v-chip>
          <v-chip v-if="group.customized" size="x-small" color="primary" variant="tonal" class="ml-1">
            {{ group.customized }} {{ $t('task_prompt_customized') }}
          </v-chip>
        </v-expansion-panel-title>
        <v-expansion-panel-text>
          <v-list density="compact" class="py-0 task-prompt-list">
            <v-list-item
              v-for="p in group.items"
              :key="p.key"
              :data-testid="p.type === 'rule' ? `task-prompt-rule-${p.id}` : `task-prompt-${p.key}`"
              @click="p.type === 'rule' ? openRuleEditor(p) : openEditor(p)"
            >
              <v-list-item-title class="d-flex align-center ga-2">
                {{ p.title }}
                <v-chip size="x-small" :color="p.customized ? 'primary' : 'grey'" variant="tonal">
                  {{ p.type === 'rule' ? $t('task_prompt_rule_custom') : (p.customized ? $t('task_prompt_customized') : $t('task_prompt_default')) }}
                </v-chip>
              </v-list-item-title>
              <v-list-item-subtitle class="task-prompt-desc">{{ p.description }}</v-list-item-subtitle>
              <template #append>
                <v-icon size="small">mdi-pencil-outline</v-icon>
              </template>
            </v-list-item>
          </v-list>
        </v-expansion-panel-text>
      </v-expansion-panel>
    </v-expansion-panels>
    <div v-if="search && !groups.length" class="text-body-2 text-medium-emphasis mt-2">{{ $t('task_prompt_search_empty') }}</div>

    <v-dialog v-model="editorOpen" max-width="900px" persistent>
      <v-card v-if="editing">
        <v-card-title class="d-flex align-center">
          <v-icon start>mdi-script-text-outline</v-icon>
          {{ editing.title }}
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cancel')" :disabled="saving" @click="editorOpen = false" />
        </v-card-title>
        <v-card-text>
          <div class="text-body-2 text-medium-emphasis mb-3">{{ editing.description }}</div>
          <div v-if="editing.required?.length" class="mb-3" data-testid="task-prompt-required">
            <span class="text-caption font-weight-medium mr-1">{{ $t('task_prompt_required') }}</span>
            <v-chip
              v-for="r in editing.required"
              :key="r"
              size="small"
              :color="draft.includes(r) ? 'success' : 'error'"
              variant="tonal"
              class="mr-1 required-marker"
            >
              <code>{{ r }}</code>
            </v-chip>
            <div class="text-caption text-medium-emphasis mt-1">{{ isMessage ? $t('task_prompt_message_required_hint') : $t('task_prompt_required_hint') }}</div>
          </div>
          <div v-if="isMessage && editing.placeholders?.length" class="mb-3" data-testid="task-prompt-placeholders">
            <div class="text-caption font-weight-medium mb-1">{{ $t('task_prompt_placeholders') }}</div>
            <div v-for="ph in editing.placeholders" :key="ph.name" class="d-flex align-center ga-2 mb-1">
              <v-chip size="small" variant="tonal" color="primary" class="placeholder-chip" @click="insertPlaceholder(ph.name)">
                <code>{{ '{' + ph.name + '}' }}</code>
              </v-chip>
              <span class="text-caption">{{ ph.description }}</span>
            </div>
            <div class="text-caption text-medium-emphasis">{{ $t('task_prompt_placeholders_hint') }}</div>
          </div>
          <v-textarea
            ref="textareaRef"
            v-model="draft"
            :label="isMessage ? $t('task_prompt_message_text') : $t('task_prompt_instructions')"
            :rows="isMessage ? 8 : 16"
            auto-grow
            variant="outlined"
            :class="isMessage ? 'message-textarea' : 'prompt-textarea'"
            data-testid="task-prompt-textarea"
          />
          <template v-if="isMessage">
            <div v-if="unknownPlaceholders.length" class="text-caption text-warning mb-2" data-testid="task-prompt-unknown">
              {{ $t('task_prompt_unknown_placeholders', { names: unknownPlaceholders.join(', ') }) }}
            </div>
            <div class="d-flex align-center mb-1">
              <span class="text-caption font-weight-medium">{{ $t('task_prompt_preview') }}</span>
              <v-spacer />
              <v-switch
                v-if="lineConditions.length"
                v-model="previewConditions"
                :label="$t('task_prompt_preview_condition')"
                density="compact"
                hide-details
                color="primary"
                data-testid="task-prompt-preview-switch"
              />
            </div>
            <pre class="message-preview pa-3 rounded" data-testid="task-prompt-preview">{{ preview }}</pre>
          </template>
          <template v-if="editing.format">
            <div class="text-caption font-weight-medium mb-1">{{ $t('task_prompt_fixed_format') }}</div>
            <pre class="fixed-format pa-3 rounded">{{ editing.format }}</pre>
            <div class="text-caption text-medium-emphasis mt-1">{{ $t('task_prompt_fixed_format_hint') }}</div>
          </template>
        </v-card-text>
        <v-card-actions>
          <v-btn variant="text" :disabled="draft === editing.default" @click="draft = editing.default">
            {{ $t('task_prompt_reset') }}
          </v-btn>
          <v-spacer />
          <v-btn variant="outlined" :disabled="saving" @click="editorOpen = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="saving" :disabled="!draft.trim() || missingRequired.length > 0" @click="saveDraft">
            {{ $t('save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="ruleEditorOpen" max-width="760px" persistent>
      <v-card>
        <v-card-title class="d-flex align-center">
          <v-icon start>mdi-text-box-plus-outline</v-icon>
          {{ editingRule ? $t('task_prompt_rule_edit') : $t('task_prompt_rule_add') }}
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cancel')" :disabled="ruleBusy" @click="ruleEditorOpen = false" />
        </v-card-title>
        <v-card-text>
          <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('task_prompt_rule_desc') }}</div>
          <v-select
            v-model="ruleGroup"
            :items="ruleGroupOptions"
            item-title="title"
            item-value="value"
            :label="$t('task_prompt_rule_group')"
            variant="outlined"
            density="comfortable"
            data-testid="task-prompt-rule-group"
          />
          <v-select
            v-model="ruleTaskKey"
            :items="ruleTaskOptions"
            item-title="title"
            item-value="value"
            :label="$t('task_prompt_rule_task')"
            :disabled="!ruleGroup"
            variant="outlined"
            density="comfortable"
            data-testid="task-prompt-rule-task"
          />
          <div v-if="ruleTarget" class="text-caption text-medium-emphasis mb-4">{{ ruleTarget.description }}</div>
          <v-text-field
            v-model="ruleTitle"
            :label="$t('task_prompt_rule_title')"
            :error-messages="ruleTitleLength > 120 ? [$t('task_prompt_rule_title_too_long')] : []"
            variant="outlined"
            data-testid="task-prompt-rule-title"
          />
          <v-textarea
            v-model="ruleValue"
            :label="$t('task_prompt_rule_text')"
            :rows="10"
            auto-grow
            :max-rows="18"
            :error-messages="ruleValueBytes > 20000 ? [$t('task_prompt_rule_too_long')] : []"
            variant="outlined"
            class="prompt-textarea"
            data-testid="task-prompt-rule-text"
          />
        </v-card-text>
        <v-card-actions>
          <v-btn v-if="editingRule" color="error" variant="text" :disabled="ruleBusy" data-testid="task-prompt-rule-delete" @click="deleteConfirmOpen = true">
            {{ $t('delete') }}
          </v-btn>
          <v-spacer />
          <v-btn variant="outlined" :disabled="ruleBusy" @click="ruleEditorOpen = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="savingRule" :disabled="!canSaveRule" data-testid="task-prompt-rule-save" @click="saveRule">
            {{ $t('save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="deleteConfirmOpen" max-width="480px" :persistent="deletingRule">
      <v-card>
        <v-card-title>{{ $t('task_prompt_rule_delete_title') }}</v-card-title>
        <v-card-text>{{ $t('task_prompt_rule_delete_confirm', { title: editingRule?.title || '' }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="outlined" :disabled="deletingRule" @click="deleteConfirmOpen = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deletingRule" data-testid="task-prompt-rule-delete-confirm" @click="deleteRule">
            {{ $t('delete') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack" :color="snackColor" timeout="2500">{{ snackText }}</v-snackbar>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'

export interface TaskPlaceholder {
  name: string
  description: string
  example?: string
  // The placeholder prints nothing; its line shows only when the condition holds.
  line?: boolean
}

export interface TaskPrompt {
  key: string
  group: string
  title: string
  description: string
  default: string
  format: string
  // Markers the code reads in the bot's answer; an edit must keep them.
  required?: string[]
  // 'message': text sent to people as is, with {name} placeholders.
  kind?: string
  placeholders?: TaskPlaceholder[]
  value: string
  customized: boolean
}

export interface CustomPromptRule {
  id: string
  group: string
  task_key: string
  title: string
  value: string
}

type PromptListItem = (TaskPrompt & { type: 'prompt' }) | (CustomPromptRule & {
  type: 'rule'
  key: string
  description: string
  customized: true
})

const props = defineProps<{ tenantId: string }>()
const { t } = useI18n()

const prompts = ref<TaskPrompt[]>([])
const rules = ref<CustomPromptRule[]>([])
const loadError = ref('')
const editorOpen = ref(false)
const editing = ref<TaskPrompt | null>(null)
const draft = ref('')
const saving = ref(false)
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
const ruleEditorOpen = ref(false)
const editingRule = ref<CustomPromptRule | null>(null)
const ruleGroup = ref('')
const ruleTaskKey = ref('')
const ruleTitle = ref('')
const ruleValue = ref('')
const savingRule = ref(false)
const deleteConfirmOpen = ref(false)
const deletingRule = ref(false)
let tenantRevision = 0

const groupLabels: Record<string, string> = {
  chat_memory: 'task_prompt_group_chat_memory',
  chatbot: 'task_prompt_group_chatbot',
  erp: 'task_prompt_group_erp',
  complaints: 'task_prompt_group_complaints',
  personal_zalo: 'task_prompt_group_personal_zalo',
  knowledge: 'task_prompt_group_knowledge',
  alerts: 'task_prompt_group_alerts',
  reports: 'task_prompt_group_reports',
  crm: 'task_prompt_group_crm',
  reconciliation: 'task_prompt_group_reconciliation',
}

const search = ref<string | null>('')
const openGroups = ref<string[]>([])

function matches(p: PromptListItem, q: string) {
  return [p.title, p.description, p.key, p.value].some(text => text?.toLowerCase().includes(q))
}

const groups = computed(() => {
  const q = (search.value || '').trim().toLowerCase()
  const order: string[] = []
  const byGroup: Record<string, PromptListItem[]> = {}
  const items: PromptListItem[] = [
    ...prompts.value.map(p => ({ ...p, type: 'prompt' as const })),
    ...rules.value.map(rule => ({
      ...rule,
      type: 'rule' as const,
      key: `rule-${rule.id}`,
      description: t('task_prompt_rule_attached_to', { task: promptTitle(rule.task_key) }),
      customized: true as const,
    })),
  ]
  for (const p of items) {
    if (q && !matches(p, q)) continue
    if (!byGroup[p.group]) {
      byGroup[p.group] = []
      order.push(p.group)
    }
    byGroup[p.group].push(p)
  }
  return order.map(key => ({
    key, label: groupLabels[key] || key, items: byGroup[key],
    customized: byGroup[key].filter(p => p.customized).length,
  }))
})

const ruleGroupOptions = computed(() => {
  const eligibleGroups = new Set(prompts.value.filter(p => p.kind !== 'message').map(p => p.group))
  return [...eligibleGroups].map(value => ({ value, title: t(groupLabels[value] || value) }))
})

const ruleTaskOptions = computed(() => prompts.value
  .filter(p => p.group === ruleGroup.value && p.kind !== 'message')
  .map(p => ({ value: p.key, title: p.title })))

const ruleTarget = computed(() => prompts.value.find(p =>
  p.key === ruleTaskKey.value && p.group === ruleGroup.value && p.kind !== 'message',
))
const ruleBusy = computed(() => savingRule.value || deletingRule.value)
const ruleTitleLength = computed(() => [...ruleTitle.value.trim()].length)
const ruleValueBytes = computed(() => new TextEncoder().encode(ruleValue.value.trim()).length)
const canSaveRule = computed(() => Boolean(ruleTarget.value) && !ruleBusy.value
  && ruleTitleLength.value > 0 && ruleTitleLength.value <= 120
  && ruleValueBytes.value > 0 && ruleValueBytes.value <= 20000)

function promptTitle(key: string) {
  return prompts.value.find(p => p.key === key)?.title || key
}

watch(ruleGroup, () => {
  if (!ruleTaskOptions.value.some(p => p.value === ruleTaskKey.value)) ruleTaskKey.value = ''
})

// Searching opens every group that has a match.
watch(search, (q) => {
  if ((q || '').trim()) openGroups.value = groups.value.map(g => g.key)
})

const isMessage = computed(() => editing.value?.kind === 'message')
const textareaRef = ref<any>(null)
const previewConditions = ref(false)
const lineConditions = computed(() => (editing.value?.placeholders || []).filter(p => p.line).map(p => p.name))

// Mirrors engine.FillMessageTemplate: lines are picked first, then values go
// in one pass so a value is never read as template.
function fillMessageTemplate(template: string, vars: Record<string, string>, show: Record<string, boolean>) {
  const kept: string[] = []
  for (let line of template.split('\n')) {
    let keep = true
    for (const [name, on] of Object.entries(show)) {
      const token = `{${name}}`
      if (line.includes(token)) {
        keep = keep && on
        line = line.split(token).join('')
      }
    }
    if (keep) kept.push(line)
  }
  return kept.join('\n').replace(/\{([a-z0-9_]+)\}/g, (m, name: string) => (name in vars ? vars[name] : m))
}

const preview = computed(() => {
  const vars: Record<string, string> = {}
  const show: Record<string, boolean> = {}
  for (const p of editing.value?.placeholders || []) {
    if (p.line) show[p.name] = previewConditions.value
    else vars[p.name] = p.example || ''
  }
  return fillMessageTemplate(draft.value, vars, show)
})

const unknownPlaceholders = computed(() => {
  const known = new Set((editing.value?.placeholders || []).map(p => p.name))
  const found = [...draft.value.matchAll(/\{([a-z0-9_]+)\}/g)].map(m => m[1]).filter(n => !known.has(n))
  return [...new Set(found)].map(n => `{${n}}`)
})

function insertPlaceholder(name: string) {
  const token = `{${name}}`
  const el: HTMLTextAreaElement | undefined = textareaRef.value?.$el?.querySelector?.('textarea')
  const at = el && typeof el.selectionStart === 'number' ? el.selectionStart : draft.value.length
  draft.value = draft.value.slice(0, at) + token + draft.value.slice(el?.selectionEnd ?? at)
}

const missingRequired = computed(() => (editing.value?.required || []).filter(r => !draft.value.includes(r)))

async function load() {
  const revision = ++tenantRevision
  const tenant = props.tenantId
  prompts.value = []
  rules.value = []
  editing.value = null
  editingRule.value = null
  editorOpen.value = false
  ruleEditorOpen.value = false
  deleteConfirmOpen.value = false
  saving.value = false
  savingRule.value = false
  deletingRule.value = false
  snack.value = false
  loadError.value = ''
  if (!tenant) return
  try {
    const { data } = await api.get(`/tenants/${tenant}/settings/ai-prompts`)
    if (revision !== tenantRevision) return
    prompts.value = Array.isArray(data?.data) ? data.data : []
    rules.value = Array.isArray(data?.rules) ? data.rules : []
  } catch {
    if (revision === tenantRevision) loadError.value = t('task_prompts_load_failed')
  }
}

function openRuleCreator() {
  if (!ruleGroupOptions.value.length || ruleBusy.value) return
  editingRule.value = null
  ruleGroup.value = ruleGroupOptions.value[0]?.value || ''
  ruleTaskKey.value = ''
  ruleTitle.value = ''
  ruleValue.value = ''
  ruleEditorOpen.value = true
}

function openRuleEditor(item: Extract<PromptListItem, { type: 'rule' }>) {
  if (ruleBusy.value) return
  const rule = rules.value.find(r => r.id === item.id)
  if (!rule) return
  editingRule.value = rule
  ruleGroup.value = rule.group
  ruleTaskKey.value = rule.task_key
  ruleTitle.value = rule.title
  ruleValue.value = rule.value
  ruleEditorOpen.value = true
}

function ruleErrorMessage(error: any, fallback: string) {
  const code = error?.response?.data?.error
  if (code === 'invalid_prompt_rule') return t('task_prompt_rule_invalid')
  if (code === 'prompt_too_long') return t('task_prompt_rule_too_long')
  return t(fallback)
}

async function saveRule() {
  if (!ruleEditorOpen.value || !canSaveRule.value) return
  const revision = tenantRevision
  const id = editingRule.value?.id
  const path = `/tenants/${props.tenantId}/settings/ai-prompt-rules`
  savingRule.value = true
  const payload = { task_key: ruleTaskKey.value, title: ruleTitle.value.trim(), value: ruleValue.value.trim() }
  try {
    const response = id ? await api.put(`${path}/${id}`, payload) : await api.post(path, payload)
    if (revision !== tenantRevision) return
    const saved = response.data as CustomPromptRule
    const index = rules.value.findIndex(r => r.id === saved.id)
    if (index >= 0) rules.value[index] = saved
    else rules.value.push(saved)
    ruleEditorOpen.value = false
    snackText.value = t('task_prompt_rule_saved')
    snackColor.value = 'success'
  } catch (error: any) {
    if (revision !== tenantRevision) return
    snackText.value = ruleErrorMessage(error, 'task_prompt_rule_save_failed')
    snackColor.value = 'error'
  } finally {
    if (revision === tenantRevision) {
      savingRule.value = false
      snack.value = true
    }
  }
}

async function deleteRule() {
  const id = editingRule.value?.id
  if (!id || ruleBusy.value) return
  const revision = tenantRevision
  deletingRule.value = true
  try {
    await api.delete(`/tenants/${props.tenantId}/settings/ai-prompt-rules/${id}`)
    if (revision !== tenantRevision) return
    rules.value = rules.value.filter(r => r.id !== id)
    deleteConfirmOpen.value = false
    ruleEditorOpen.value = false
    snackText.value = t('task_prompt_rule_deleted')
    snackColor.value = 'success'
  } catch (error: any) {
    if (revision !== tenantRevision) return
    snackText.value = ruleErrorMessage(error, 'task_prompt_rule_delete_failed')
    snackColor.value = 'error'
  } finally {
    if (revision === tenantRevision) {
      deletingRule.value = false
      snack.value = true
    }
  }
}

function openEditor(p: TaskPrompt) {
  if (saving.value) return
  editing.value = p
  draft.value = p.value
  previewConditions.value = false
  editorOpen.value = true
}

async function saveDraft() {
  if (!editing.value || saving.value) return
  const revision = tenantRevision
  saving.value = true
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/settings/ai-prompts/${editing.value.key}`, { value: draft.value })
    if (revision !== tenantRevision) return
    const i = prompts.value.findIndex(p => p.key === data.key)
    if (i >= 0) prompts.value[i] = data
    editorOpen.value = false
    snackText.value = t('task_prompt_saved')
    snackColor.value = 'success'
  } catch (e: any) {
    if (revision !== tenantRevision) return
    snackText.value = e?.response?.data?.error === 'prompt_missing_required'
      ? t('task_prompt_missing_required', { markers: (e.response.data.missing || []).join(', ') })
      : t('task_prompt_save_failed')
    snackColor.value = 'error'
  } finally {
    if (revision === tenantRevision) {
      saving.value = false
      snack.value = true
    }
  }
}

watch(() => props.tenantId, load, { immediate: true })

defineExpose({ prompts, openEditor, saveDraft, draft, editing, editorOpen, search, groups, missingRequired, openGroups,
  isMessage, preview, previewConditions, unknownPlaceholders, insertPlaceholder, rules, ruleGroupOptions, ruleTaskOptions,
  ruleEditorOpen, editingRule, ruleGroup, ruleTaskKey, ruleTitle, ruleValue, canSaveRule, openRuleCreator, openRuleEditor,
  saveRule, deleteRule, deleteConfirmOpen })
</script>

<style scoped>
.task-prompt-desc {
  white-space: normal;
  -webkit-line-clamp: unset;
}
.required-marker code {
  font-size: 12px;
}
.fixed-format {
  white-space: pre-wrap;
  font-size: 12px;
  background: rgba(128, 128, 128, 0.08);
  max-height: 260px;
  overflow: auto;
}
.placeholder-chip code {
  font-size: 12px;
}
.message-preview {
  white-space: pre-wrap;
  font-family: inherit;
  font-size: 13px;
  background: rgba(128, 128, 128, 0.08);
}
.message-textarea :deep(textarea) {
  font-size: 14px;
}
.prompt-textarea :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
}
</style>
