<!-- Creates or edits an agent: a menu of sections beside the open one, one Save
     for all of them. Each section is a component of its own; the rules between
     the fields are in agentDraft.ts. -->
<template>
  <v-dialog
    :model-value="modelValue"
    max-width="1040"
    width="calc(100% - 32px)"
    content-class="cqa-sectioned-content"
    persistent
    aria-labelledby="agent-editor-title"
    @update:model-value="open => !open && requestClose()"
    @after-leave="focusBack"
  >
    <v-card class="cqa-dialog is-sectioned" data-testid="agent-editor">
      <v-card-title>
        <AgentTile :name="isNew ? draft.name : title" :size="38" :status="draft.is_active ? '' : 'off'" />
        <div class="flex-grow-1 min-w-0">
          <h2 id="agent-editor-title" class="text-truncate">{{ title }}</h2>
          <p v-if="draftReady" class="facts">
            <code v-if="draft.key">{{ draft.key }}</code>
            <span v-if="isSales" class="cqa-pill is-warning" data-testid="agent-sales-badge">{{ t('ag_badge_sales') }}</span>
            <span class="cqa-pill is-quiet">{{ t(`ag_audience_${draft.audience}`) }}</span>
            <span v-if="!draft.is_active" class="cqa-pill is-quiet">{{ t('ag_inactive') }}</span>
          </p>
        </div>
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="t('ag_close')" @click="requestClose" />
      </v-card-title>

      <div v-if="loading" class="wait"><v-progress-circular indeterminate color="primary" /></div>
      <div v-else-if="loadError" class="wait">
        <v-alert type="error" variant="tonal" max-width="480">
          {{ loadError }}
          <template #append><v-btn size="small" variant="text" data-testid="agent-reload" @click="load">{{ t('retry') }}</v-btn></template>
        </v-alert>
      </div>
      <SectionDialogBody v-else-if="draftReady" v-model="section" :groups="menu" :label="t('ag_editor_menu')" test-id="agent">
        <div :inert="saving || deleting">
          <v-alert v-if="readonly" type="info" variant="tonal" density="compact" class="mb-4">{{ t('ag_readonly_hint') }}</v-alert>
          <AgentGeneralSection v-show="section === 'general'" v-model="draft" :tenant-id="tenantId" :is-new="isNew" :kinds="kindItems"
            :errors="errors" :team-names="teamNames" :readonly="readonly" :busy="saving || browserSaving" @delete="confirmDelete = true" />
          <AgentPromptSection v-show="section === 'prompt'" v-model="draft" :tenant-id="tenantId" :length="promptChars"
            :errors="errors" :can-preview="canPreview" :readonly="readonly" @preview="promptPreviewOpen = true" />
          <AgentGuidesSection v-show="section === 'guides'" ref="guidesSection" v-model="draft" :tenant-id="tenantId" :prompt-length="promptChars"
            :builtin-guides="builtinGuides" :knowledge-tags="knowledgeTags" :errors="errors" :readonly="readonly"
            @notify="(text, color) => emit('notify', text, color)" />
          <AgentToolsSection v-show="section === 'tools'" ref="toolsSection" v-model="draft" :tenant-id="tenantId" :agent-id="agentId" :catalog="catalog"
            :shared-rule-count="sharedRules?.length ?? 0" :errors="errors" :show-browser="canViewBrowserSettings" :readonly="readonly"
            @grant-saved="emit('grant-saved')" />
          <AgentWorkSection v-if="!isSales" v-show="section === 'work'" v-model="draft" :teammates="teammates" :errors="errors" :readonly="readonly" />
          <AgentRuntimeSection v-show="section === 'runtime'" v-model="draft" :tenant-id="tenantId" :runtimes="runtimes" :errors="errors" :readonly="readonly" />
          <AgentRevisionsSection v-if="!isNew" v-show="section === 'revisions'" :tenant-id="tenantId" :agent-id="agentId" :draft="draft"
            :active="section === 'revisions'" :tool-names="toolNames" :user-names="userNames" :readonly="readonly" @restore="restoreRevision" />
        </div>
      </SectionDialogBody>

      <v-card-actions>
        <span class="cqa-state" :class="wrongTitles ? 'is-error' : 'is-warning'" role="status" data-testid="agent-unsaved">
          {{ wrongTitles ? t('ag_wrong_sections', { sections: wrongTitles }) : unsavedTitles ? t('ag_unsaved_sections', { sections: unsavedTitles }) : '' }}
        </span>
        <v-btn variant="text" data-testid="agent-cancel" @click="requestClose">{{ readonly ? t('ag_close') : t('cancel') }}</v-btn>
        <v-btn v-if="isNew && nextSection" variant="tonal" data-testid="agent-next" @click="section = nextSection.key">
          <span class="next-full">{{ t('ag_next', { section: nextSection.title }) }}</span>
          <span class="next-short">{{ t('next') }}</span>
        </v-btn>
        <v-btn v-if="!readonly" color="primary" variant="flat" :loading="saving" :disabled="!draftReady || browserSaving || browserTesting" data-testid="agent-save" @click="save()">{{ isNew ? t('ag_create') : t('save') }}</v-btn>
      </v-card-actions>
    </v-card>

    <PromptPreviewDialog
      v-if="promptPreviewOpen && draftReady"
      v-model="promptPreviewOpen"
      :tenant-id="tenantId"
      :agent-id="agentId"
      :agent="{ kind: draft.kind, audience: draft.audience, tools: draft.tools, system_prompt: draft.system_prompt,
                playbooks: draft.options.playbooks || {}, inline_guides: draft.options.inline_guides === true }"
    />

    <v-dialog v-model="confirmDelete" max-width="460">
      <v-card class="cqa-dialog">
        <v-card-title>{{ t('ag_delete_title') }}</v-card-title>
        <v-card-text>{{ t('ag_delete_body', { name: draft.name }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmDelete = false">{{ t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="agent-delete-confirm" @click="remove">{{ t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="confirmDiscard" max-width="460">
      <v-card class="cqa-dialog">
        <v-card-title>{{ t('ag_discard_title') }}</v-card-title>
        <v-card-text>{{ t(saveAfterDiscard ? 'ag_browser_discard_body' : 'ag_discard_body') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmDiscard = false">{{ t('ag_keep_editing') }}</v-btn>
          <v-btn color="error" variant="flat" data-testid="agent-discard" @click="discard">{{ t(saveAfterDiscard ? 'ag_browser_save_only' : 'ag_discard') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AgentTile from '../agent-tasks/AgentTile.vue'
import SectionDialogBody, { type DialogSectionGroup } from '../SectionDialogBody.vue'
import AgentGeneralSection from './AgentGeneralSection.vue'
import AgentGuidesSection from './AgentGuidesSection.vue'
import AgentPromptSection from './AgentPromptSection.vue'
import AgentRevisionsSection from './AgentRevisionsSection.vue'
import AgentRuntimeSection from './AgentRuntimeSection.vue'
import AgentToolsSection from './AgentToolsSection.vue'
import AgentWorkSection from './AgentWorkSection.vue'
import PromptPreviewDialog from './PromptPreviewDialog.vue'
import { useAuthStore } from '../../stores/auth'
import { useFocusBack } from '../../utils/focusBack'
import {
  type AgentSection, agentPayload, changedSections, copyAgent, draftErrors, fieldsOf, isEditorField, promptLength,
  sameValue, sectionOfField, selectedTools, withAgentRules,
} from './agentDraft'
import { draftFromRevision, revisionTime } from './revisions'
import type { Agent, AgentKind, AgentRevision, BuiltinGuide, KnowledgeTag, NewAgentRuntime, ToolInfo, ToolRuleRef } from './types'
import { emptyAgent, errorCodeOf, fieldErrorOf } from './types'

const props = defineProps<{
  canPreview?: boolean
  modelValue: boolean
  tenantId: string
  // Empty for a new agent.
  agentId: string
  catalog: ToolInfo[]
  // AI Engine rules every agent reads.
  sharedRules?: ToolRuleRef[]
  // Built-in guides a topic with the same key extends.
  builtinGuides?: BuiltinGuide[]
  runtimes: string[]
  // The model a new agent starts on, when the server says it can answer.
  newAgent?: NewAgentRuntime
  readonly?: boolean
  // Names of the teams the agent is in (it cannot be deleted while > 0).
  teamNames: string[]
  userNames?: Record<string, string>
  // Document tags in use; null when the server has no tag list yet.
  knowledgeTags?: KnowledgeTag[] | null
  // Kinds the user may create: '' (ordinary, ai_agents:w) and/or 'sales'
  // (sales_agents:w). Defaults to ordinary only.
  kinds?: AgentKind[]
  // The tenant's agents: the ones this agent may give sub-tasks to.
  teammates?: Agent[]
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [agent: Agent]
  deleted: [id: string]
  notify: [text: string, color: string]
  'grant-saved': []
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const focusBack = useFocusBack(() => props.modelValue)
const canViewBrowserSettings = computed(() =>
  ['owner', 'admin'].includes(authStore.tenantPerms.role) && authStore.canView('ai_agent_management'))

const draft = ref<Agent>(emptyAgent())
// The agent as the server has it (or as a new one starts); null until loaded.
const stored = ref<Agent | null>(null)
const section = ref<string>('general')
const loading = ref(false)
const loadError = ref('')
const saving = ref(false)
const deleting = ref(false)
const confirmDelete = ref(false)
const confirmDiscard = ref(false)
const saveAfterDiscard = ref(false)
const promptPreviewOpen = ref(false)
const guidesSection = ref<InstanceType<typeof AgentGuidesSection> | null>(null)
const toolsSection = ref<InstanceType<typeof AgentToolsSection> | null>(null)

const isNew = computed(() => !props.agentId)
// Until an agent is read, the list it was opened from knows its name.
const title = computed(() => draft.value.name
  || (isNew.value ? t('ag_new_agent') : props.teammates?.find(agent => agent.id === props.agentId)?.name || draft.value.key))
const isSales = computed(() => draft.value.kind === 'sales')
const kindItems = computed<AgentKind[]>(() => props.kinds?.length ? props.kinds : [''])
const promptChars = computed(() => promptLength(draft.value))
const toolNames = computed(() => props.catalog.map(tool => tool.name))

// Website access is saved apart from the agent, by the same button.
const browser = computed(() => toolsSection.value?.browser ?? null)
const browserDirty = computed(() => !!browser.value?.grantDirty)
const browserSaving = computed(() => !!browser.value?.saving)
// A connection test can take a minute and a half. Closing is fine meanwhile.
const browserTesting = computed(() => !!browser.value?.testing)

// Another agent may be opened before the first one answers.
let loadRequest = 0
const loadedIdentity = ref('')
const editorIdentity = computed(() => `${props.tenantId}\u0000${props.agentId}`)
const draftReady = computed(() =>
  props.modelValue && !loading.value && !loadError.value && loadedIdentity.value === editorIdentity.value)

// Changing the kind, the audience or the tools can put another field out of line.
watch(() => [draft.value.kind, draft.value.audience, draft.value.tools.length] as const, () => {
  draft.value = withAgentRules(draft.value, props.catalog)
})

const changed = computed(() => stored.value ? changedSections(stored.value, draft.value) : new Set<AgentSection>())
const dirty = computed(() => changed.value.size > 0)

// An error stands until the value it was raised for changes.
const raised = ref<Record<string, { message: string, value: unknown }>>({})
const errors = computed<Record<string, string>>(() => {
  const values = fieldsOf(draft.value)
  return Object.fromEntries(Object.entries(raised.value)
    .filter(([field, error]) => sameValue(values[field], error.value))
    .map(([field, error]) => [field, error.message]))
})
function raise(found: Record<string, string>) {
  const values = fieldsOf(copyAgent(draft.value))
  raised.value = Object.fromEntries(Object.entries(found).map(([field, message]) => [field, { message, value: values[field] }]))
}
const wrong = computed(() => new Set(Object.keys(errors.value).map(sectionOfField)))

const unsaved = computed(() => new Set([...changed.value, ...(browserDirty.value ? ['tools' as const] : [])]))

const menu = computed<DialogSectionGroup[]>(() => {
  const item = (key: AgentSection, title: string, icon: string, note = {}) => ({
    key, title, icon, ...note,
    mark: wrong.value.has(key) ? { tone: 'error' as const, label: t('ag_section_wrong') }
      : !isNew.value && unsaved.value.has(key) ? { tone: 'warning' as const, label: t('ag_section_unsaved') } : undefined,
  })
  const count = selectedTools(draft.value).length
  const topics = Object.keys(draft.value.options.playbooks ?? {}).length
  return [
    { title: t('ag_menu_agent'), items: [
      item('general', t('ag_section_general'), 'mdi-card-account-details-outline'),
      item('prompt', t('ag_field_prompt'), 'mdi-text-box-edit-outline'),
    ] },
    { title: t('ag_menu_abilities'), items: [
      item('tools', t('ag_field_tools'), 'mdi-tools', { note: String(count), noteLabel: t('ag_tools_count', { n: count }) }),
      item('guides', t('ag_section_guides'), 'mdi-book-open-variant', topics ? { note: String(topics), noteLabel: t('ag_guides_count', { n: topics }) } : {}),
      ...(isSales.value ? [] : [item('work', t('ag_section_work'), 'mdi-clipboard-account-outline')]),
    ] },
    { title: t('ag_menu_running'), items: [
      item('runtime', t('ag_section_runtime'), 'mdi-server-outline'),
      ...(isNew.value ? [] : [item('revisions', t('ag_tab_revisions'), 'mdi-history')]),
    ] },
  ]
})
const sections = computed(() => menu.value.flatMap(group => group.items))
const nextSection = computed(() => sections.value[sections.value.findIndex(item => item.key === section.value) + 1])
const titlesOf = (keys: Set<AgentSection>) => sections.value.filter(item => keys.has(item.key as AgentSection)).map(item => item.title).join(', ')
const wrongTitles = computed(() => titlesOf(wrong.value))
const unsavedTitles = computed(() => isNew.value || props.readonly ? '' : titlesOf(unsaved.value))
// The kind decides which sections there are.
watch(sections, items => { if (!items.some(item => item.key === section.value)) section.value = 'general' })

async function load() {
  const request = ++loadRequest
  const identity = editorIdentity.value
  const isCurrent = () => request === loadRequest && identity === editorIdentity.value && props.modelValue
  confirmDiscard.value = false
  saveAfterDiscard.value = false
  promptPreviewOpen.value = false
  raised.value = {}
  loadError.value = ''
  loadedIdentity.value = ''
  stored.value = null
  section.value = 'general'
  draft.value = emptyAgent()
  loading.value = !isNew.value
  if (isNew.value) {
    const start = props.newAgent?.runtime === 'native' ? props.newAgent : {}
    draft.value = withAgentRules({ ...emptyAgent(), ...start, kind: kindItems.value[0] }, props.catalog)
    stored.value = copyAgent(draft.value)
    loadedIdentity.value = identity
    return
  }
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/ai-agents/${props.agentId}`)
    if (!isCurrent()) return
    draft.value = { ...emptyAgent(), ...data, tools: data.tools || [], knowledge_tags: data.knowledge_tags || [], options: data.options || {}, system_prompt: data.system_prompt || '' }
    stored.value = copyAgent(draft.value)
    loadedIdentity.value = identity
  } catch {
    if (isCurrent()) loadError.value = t('ag_load_failed')
  } finally {
    if (request === loadRequest) loading.value = false
  }
}

function restoreRevision(revision: AgentRevision) {
  draft.value = draftFromRevision(draft.value, revision, toolNames.value)
  section.value = 'general'
  emit('notify', t('ag_revision_restored', { time: revisionTime(revision.created_at) }), 'info')
}

function showFirstError() {
  const first = sections.value.find(item => wrong.value.has(item.key as AgentSection))
  if (first) section.value = first.key
}

function validate(): boolean {
  const guides = guidesSection.value?.validate?.()
  raise({ ...draftErrors(draft.value, props.catalog, isNew.value, t), ...(guides ? { 'options.playbooks': guides } : {}) })
  return Object.keys(raised.value).length === 0
}

function showBrowserPanel() {
  section.value = 'tools'
  toolsSection.value?.openBrowser()
}

async function save(discardBrowser = false) {
  if (!draftReady.value || props.readonly || saving.value || browserSaving.value || browserTesting.value) return
  if (!validate()) {
    showFirstError()
    return
  }
  const grant = browserDirty.value && !discardBrowser ? browser.value : null
  // Website access given for the old runtime cannot be saved with the new one.
  if (grant?.runtimeChanged) {
    saveAfterDiscard.value = true
    confirmDiscard.value = true
    return
  }
  if (grant && !grant.validate()) {
    showBrowserPanel()
    return
  }
  saving.value = true
  try {
    // Changing only the website access makes no new version of the agent.
    if (isNew.value || dirty.value || !grant) await saveAgent()
    if (grant && !await grant.save()) {
      showBrowserPanel()
      emit('notify', t('bw_grant_not_saved'), 'error')
      return
    }
    emit('notify', t('ag_saved', { name: draft.value.name }), 'success')
    close()
  } catch (err) {
    showSaveError(err)
  } finally {
    saving.value = false
  }
}

async function saveAgent() {
  const body = agentPayload(draft.value)
  const { data } = isNew.value
    ? await api.post(`/tenants/${props.tenantId}/ai-agents`, body)
    : await api.put(`/tenants/${props.tenantId}/ai-agents/${props.agentId}`, body)
  stored.value = copyAgent(draft.value)
  emit('saved', data)
}

function showSaveError(err: unknown) {
  const refused = fieldErrorOf(err)
  if (!refused || !isEditorField(refused.field)) {
    emit('notify', refused?.message || t('ag_save_failed'), 'error')
    return
  }
  raise({ [refused.field]: refused.message })
  showFirstError()
}

async function remove() {
  deleting.value = true
  try {
    await api.delete(`/tenants/${props.tenantId}/ai-agents/${props.agentId}`)
    emit('deleted', props.agentId)
    emit('notify', t('ag_deleted'), 'success')
    close()
  } catch (err) {
    emit('notify', errorCodeOf(err) === 'in_use' ? t('ag_delete_in_use') : t('ag_save_failed'), 'error')
  } finally {
    confirmDelete.value = false
    deleting.value = false
  }
}

function requestClose() {
  if (browserSaving.value || saving.value || deleting.value) return
  saveAfterDiscard.value = false
  if ((!props.readonly && dirty.value) || browserDirty.value) {
    confirmDiscard.value = true
    return
  }
  close()
}

function discard() {
  confirmDiscard.value = false
  if (saveAfterDiscard.value) save(true)
  else close()
}

function close() {
  confirmDiscard.value = false
  emit('update:modelValue', false)
}

watch(() => [props.modelValue, props.tenantId, props.agentId] as const, ([open]) => {
  if (open) {
    load()
    return
  }
  loadRequest++
  loading.value = false
  loadedIdentity.value = ''
  promptPreviewOpen.value = false
}, { immediate: true })

defineExpose({ draft, errors, save, validate, restoreRevision, dirty, requestClose, confirmDiscard, section })
</script>

<style scoped>
.facts { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 6px; margin-top: 2px !important; }
.facts code { font-size: 0.8125rem; overflow-wrap: anywhere; }
.wait { display: grid; flex: 1; place-items: center; min-height: 0; padding: 24px; border-top: 1px solid var(--cqa-line); }
/* Room for three buttons in one row: a phone names the next section in the menu only. */
.next-short { display: none; }
@container cqa-dialog (max-width: 459.98px) {
  .next-full { display: none; }
  .next-short { display: inline; }
}
@media (max-width: 599.98px) {
  /* What is not saved yet goes above the buttons. */
  .v-card-actions { flex-wrap: wrap; justify-content: flex-end; }
  .v-card-actions > .cqa-state:not(:empty) { flex-basis: 100% !important; }
  .v-card-actions > .cqa-state:empty { display: none; }
}
</style>
