<template>
  <v-dialog :model-value="modelValue" max-width="760" persistent scrollable :fullscreen="xs" @update:model-value="emit('update:modelValue', $event)">
    <v-card class="cqa-dialog" data-testid="assistant-dialog">
      <v-card-title class="d-flex align-center">
        <v-icon class="mr-2" color="primary">mdi-robot-happy-outline</v-icon>
        <span class="text-truncate">{{ assistant ? $t('ma_edit_title', { name: assistant.name }) : $t('ma_create_title') }}</span>
      </v-card-title>
      <v-divider />
      <v-card-text class="ad-body">
        <section>
          <v-text-field v-model="form.name" :label="$t('ma_field_name')" :placeholder="$t('ma_field_name_placeholder')" maxlength="120"
            variant="outlined" density="comfortable" :error-messages="errors.name" data-testid="assistant-name" />
          <v-text-field v-model="form.description" :label="$t('ma_field_description')" :hint="$t('ma_field_description_hint')" persistent-hint
            variant="outlined" density="comfortable" :error-messages="errors.description" data-testid="assistant-description" />
          <v-textarea v-model="form.system_prompt" class="mt-4" :label="$t('ma_field_prompt')" :placeholder="$t('ma_field_prompt_placeholder')"
            :hint="$t('ma_field_prompt_hint')" persistent-hint rows="5" auto-grow max-rows="16" variant="outlined"
            :error-messages="errors.system_prompt" data-testid="assistant-prompt" />
        </section>

        <!-- What it can do -->
        <section>
          <div class="ad-title">{{ $t('ma_tools') }}</div>
          <div class="ad-hint">{{ $t('ma_tools_hint') }}</div>
          <div v-for="group in toolGroups" :key="group.group" class="mt-3">
            <div class="text-caption font-weight-medium text-medium-emphasis">{{ groupLabel(group.group) }}</div>
            <div v-for="tool in group.tools" :key="tool.name" class="ad-tool">
              <v-checkbox :model-value="form.tools.includes(tool.name)" :disabled="tool.needs.length > 0 && !form.tools.includes(tool.name)"
                density="compact" hide-details color="primary" :label="toolLabel(tool.name)" :data-testid="`assistant-tool-${tool.name}`"
                @update:model-value="on => setTool(tool.name, !!on)" />
              <span v-if="tool.needs.length" class="ad-needs">{{ $t('ma_tool_needs', { perms: needs(tool) }) }}</span>
              <ToolHelp :name="tool.name" />
            </div>
          </div>
          <div v-if="errors.tools" class="text-error text-caption mt-1">{{ errors.tools }}</div>
          <KnowledgeTagsInput v-if="form.tools.includes('search_knowledge')" v-model="form.knowledge_tags" class="mt-3" variant="outlined" />
        </section>

        <!-- Which AI does it, for how much -->
        <section>
          <div class="ad-title">{{ $t('ma_model') }}</div>
          <v-alert v-if="!options.providers.length" type="warning" variant="tonal" density="compact" class="my-2" data-testid="assistant-no-provider">
            {{ $t('ma_no_provider') }}
          </v-alert>
          <div class="ad-row mt-2">
            <v-select v-model="form.provider" :items="providerItems" :label="$t('ag_field_provider')" variant="outlined" density="comfortable"
              :error-messages="errors.provider" data-testid="assistant-provider" @update:model-value="pickProvider" />
            <v-combobox :model-value="form.model" :items="modelItems" item-title="title" item-value="value" :return-object="false" :loading="modelsLoading"
              :label="$t('ag_field_model')" :hint="$t('ag_field_model_hint')" persistent-hint variant="outlined" density="comfortable"
              :error-messages="errors.model" data-testid="assistant-model" @update:model-value="form.model = $event ?? ''">
              <template v-if="form.model" #prepend-inner><AIModelIcon :model="form.model" :provider="form.provider" :size="16" class="mr-1" /></template>
            </v-combobox>
          </div>
          <v-text-field v-model.number="form.budget_usd" type="number" min="0" :max="options.limits.max_budget_usd" step="0.5" prefix="$" class="ad-budget mt-3"
            :label="$t('ma_field_budget')" :hint="$t('ma_field_budget_hint', { usd: options.limits.budget_usd, max: options.limits.max_budget_usd })"
            persistent-hint variant="outlined" density="comfortable" :error-messages="budgetError || errors.budget_usd || errors['options.task_budget_usd']"
            data-testid="assistant-budget" />
        </section>

        <!-- Who it works with -->
        <section v-if="mates.length">
          <div class="ad-title">{{ $t('ma_team') }}</div>
          <div class="ad-hint mb-2">{{ $t('ma_team_hint') }}</div>
          <v-select v-model="form.delegates" :items="mates" :label="$t('ma_field_delegates')" multiple chips closable-chips
            variant="outlined" density="comfortable" :error-messages="errors.delegates" data-testid="assistant-delegates" />
        </section>

        <v-switch v-model="form.is_active" color="primary" density="compact" hide-details :label="$t('ma_field_active')" data-testid="assistant-active" />
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3" data-testid="assistant-error">{{ error }}</v-alert>
      </v-card-text>
      <v-divider />
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="!ready" data-testid="assistant-save" @click="save">{{ $t(assistant ? 'save' : 'ma_create') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { ensureModelCatalog, isAIProvider, isModelCatalogLoading, modelOptionsFor, providerOptions, type AIProvider } from '../../composables/aiModelCatalog'
import { PERMISSION_GROUPS } from '../../utils/memberPermissions'
import { TOOL_GROUP_ORDER, toolLabelKey } from '../ai-agents/agentRules'
import AIModelIcon from '../AIModelIcon.vue'
import KnowledgeTagsInput from '../KnowledgeTagsInput.vue'
import ToolHelp from '../ai-agents/ToolHelp.vue'
import type { Assistant, AssistantOptions, AssistantTool } from './types'

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  // The one to edit; none makes a new one.
  assistant: Assistant | null
  // Every assistant of the person.
  all: Assistant[]
  options: AssistantOptions
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'saved', assistant: Assistant): void
}>()
const { t, te } = useI18n()
const { xs } = useDisplay()

function blank(): Assistant {
  const first = props.options.providers[0]
  return {
    id: '', name: '', description: '', system_prompt: '', tools: [], knowledge_tags: [], provider: first?.provider || '',
    model: first?.default_model || '', budget_usd: 0, delegates: [], is_active: true,
  }
}
const form = reactive<Assistant>(blank())
const errors = ref<Record<string, string>>({})
const error = ref('')
const saving = ref(false)

watch(() => props.modelValue, open => {
  if (!open) return
  const source = props.assistant || blank()
  Object.assign(form, { ...source, tools: [...source.tools], knowledge_tags: [...source.knowledge_tags], delegates: [...source.delegates] })
  errors.value = {}
  error.value = ''
}, { immediate: true })

const toolGroups = computed(() => {
  const groups = new Map<string, AssistantTool[]>()
  for (const tool of props.options.tools) groups.set(tool.group, [...(groups.get(tool.group) || []), tool])
  const rank = (group: string) => (TOOL_GROUP_ORDER.includes(group) ? TOOL_GROUP_ORDER.indexOf(group) : TOOL_GROUP_ORDER.length)
  return [...groups].map(([group, tools]) => ({ group, tools })).sort((a, b) => rank(a.group) - rank(b.group))
})
function groupLabel(group: string): string {
  const key = `ag_group_${group}`
  return te(key) ? t(key) : group
}
function toolLabel(name: string): string {
  const key = toolLabelKey(name)
  return te(key) ? t(key) : name
}
function needs(tool: AssistantTool): string {
  return tool.needs.map(perm => {
    const label = PERMISSION_GROUPS.find(g => g.key === perm)?.label || perm
    return perm === tool.edit ? t('ma_tool_needs_edit', { perm: label }) : label
  }).join(', ')
}
function setTool(name: string, on: boolean) {
  form.tools = on ? [...form.tools.filter(x => x !== name), name] : form.tools.filter(x => x !== name)
}

const provider = computed<AIProvider | ''>(() => (isAIProvider(form.provider) ? form.provider : ''))
// The saved provider stays in the list after the company drops its key.
const providerItems = computed(() => providerOptions
  .filter(option => option.value === form.provider || props.options.providers.some(p => p.provider === option.value)))
const modelItems = computed(() => modelOptionsFor(provider.value, false, t('nine_router_other_models')))
const modelsLoading = computed(() => isModelCatalogLoading(provider.value))
watch(() => [props.modelValue, provider.value] as const, ([open, chosen]) => {
  if (open) ensureModelCatalog(props.tenantId, chosen, { nineRouterSaved: true })
}, { immediate: true })
function pickProvider(value: string) {
  form.model = props.options.providers.find(p => p.provider === value)?.default_model || ''
}

const mates = computed(() => props.all.filter(a => a.id !== form.id).map(a => ({ title: a.name, value: a.id })))
const budgetError = computed(() => ((Number(form.budget_usd) || 0) > props.options.limits.max_budget_usd
  ? t('ma_budget_over', { max: props.options.limits.max_budget_usd }) : ''))
const ready = computed(() => !!form.name.trim() && !!form.system_prompt.trim() && !!form.provider && !!form.model.trim() && !budgetError.value && !saving.value)

async function save() {
  if (!ready.value) return
  saving.value = true
  errors.value = {}
  error.value = ''
  const body = { ...form, model: form.model.trim(), budget_usd: Number(form.budget_usd) || 0 }
  const base = `/tenants/${props.tenantId}/my-assistants`
  try {
    const { data } = form.id ? await api.put<Assistant>(`${base}/${encodeURIComponent(form.id)}`, body) : await api.post<Assistant>(base, body)
    emit('saved', data)
    emit('update:modelValue', false)
  } catch (err) {
    const data = (err as { response?: { data?: { error?: string, field?: string, message?: string } } })?.response?.data
    if (data?.error === 'invalid_agent' && data.field) errors.value = { [data.field]: data.message || t('ma_save_failed') }
    error.value = data?.error === 'too_many_assistants' ? t('ma_limit_reached', { n: props.options.limits.agents })
      : data?.error === 'invalid_agent' ? data.message || t('ma_save_failed') : t('ma_save_failed')
  } finally {
    saving.value = false
  }
}

defineExpose({ form, errors, error, ready, save, setTool, pickProvider, providerItems, mates })
</script>

<style scoped>
.ad-body { display: flex; flex-direction: column; gap: 24px; padding-top: 20px !important; }
.ad-title { font-weight: 600; }
.ad-hint { font-size: .8rem; color: rgba(var(--v-theme-on-surface), .6); }
.ad-tool { display: flex; align-items: center; gap: 8px; }
.ad-tool > :first-child { flex: 1 1 auto; min-width: 0; }
.ad-needs { font-size: .75rem; text-align: right; color: rgba(var(--v-theme-on-surface), .6); }
.ad-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; }
.ad-budget { max-width: 420px; }
</style>
