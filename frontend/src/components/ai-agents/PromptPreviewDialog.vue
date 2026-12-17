<template>
  <v-dialog :model-value="modelValue" max-width="920" scrollable @update:model-value="emit('update:modelValue', $event)">
    <v-card data-testid="prompt-preview">
      <v-card-title class="d-flex align-center">
        <v-icon start>mdi-eye-outline</v-icon>
        {{ $t('ag_prompt_preview_title') }}
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('ag_close')" @click="emit('update:modelValue', false)" />
      </v-card-title>
      <v-card-text>
        <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-3" />
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>
        <template v-if="preview">
          <v-alert type="info" variant="tonal" density="compact" class="mb-4" data-testid="prompt-preview-size">
            {{ $t('ag_prompt_preview_size', { chars: preview.chars.toLocaleString(), tokens: preview.tokens.toLocaleString() }) }}
          </v-alert>
          <div class="text-subtitle-2 mb-2">{{ $t('ag_prompt_preview_always') }}</div>
          <v-expansion-panels multiple variant="accordion" class="mb-5">
            <v-expansion-panel v-for="part in preview.parts" :key="part.key" :data-testid="`prompt-part-${part.key}`">
              <v-expansion-panel-title>
                <div class="d-flex align-center flex-wrap ga-2">
                  <span class="text-body-2 font-weight-medium">{{ partTitle(part) }}</span>
                  <v-chip size="x-small" :color="sourceColor(part.source)" variant="tonal">{{ sourceLabel(part) }}</v-chip>
                  <span class="text-caption text-medium-emphasis">{{ $t('ag_prompt_preview_chars', { n: [...part.text].length.toLocaleString() }) }}</span>
                </div>
              </v-expansion-panel-title>
              <v-expansion-panel-text>
                <pre class="part-text">{{ part.text || $t('ag_prompt_preview_agent_empty') }}</pre>
              </v-expansion-panel-text>
            </v-expansion-panel>
          </v-expansion-panels>
          <template v-if="preview.context.length">
            <div class="text-subtitle-2 mb-1">{{ $t('ag_prompt_preview_context') }}</div>
            <div class="text-caption text-medium-emphasis mb-2">{{ $t('ag_prompt_preview_context_hint') }}</div>
            <v-expansion-panels multiple variant="accordion">
              <v-expansion-panel v-for="part in preview.context" :key="part.key" :data-testid="`prompt-context-${part.key}`">
                <v-expansion-panel-title>
                  <div>
                    <div class="d-flex align-center flex-wrap ga-2">
                      <span class="text-body-2 font-weight-medium">{{ partTitle(part) }}</span>
                      <v-chip size="x-small" :color="sourceColor(part.source)" variant="tonal">{{ sourceLabel(part) }}</v-chip>
                    </div>
                    <div class="text-caption text-medium-emphasis mt-1">{{ part.when }}</div>
                  </div>
                </v-expansion-panel-title>
                <v-expansion-panel-text>
                  <pre class="part-text">{{ part.text }}</pre>
                </v-expansion-panel-text>
              </v-expansion-panel>
            </v-expansion-panels>
          </template>
          <div class="text-caption text-medium-emphasis mt-4">{{ $t('ag_prompt_preview_note') }}</div>
        </template>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { toolLabelKey } from './agentRules'
import type { Playbook } from './types'

export interface PromptPart {
  key: string
  title: string
  // agent | shared | tool | custom | context
  source: string
  tools?: string[]
  when?: string
  text: string
}

export interface PromptPreview {
  parts: PromptPart[]
  context: PromptPart[]
  chars: number
  tokens: number
}

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  // The agent as it is being edited (not yet saved).
  agentId?: string
  agent: { kind?: string, audience?: string, tools: string[], system_prompt?: string, playbooks?: Record<string, Playbook>, inline_guides?: boolean }
}>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()
const { t } = useI18n()

const preview = ref<PromptPreview | null>(null)
const loading = ref(false)
const error = ref('')
let request = 0

function toolLabel(name: string) {
  const key = toolLabelKey(name)
  const label = t(key)
  return label && label !== key ? label : name
}

function partTitle(part: PromptPart) {
  return part.source === 'agent' ? t('ag_prompt_preview_agent') : part.title
}

function sourceLabel(part: PromptPart) {
  switch (part.source) {
    case 'agent': return t('ag_prompt_source_agent')
    case 'tool': return part.tools?.length
      ? t('ag_prompt_source_tool', { tools: part.tools.map(toolLabel).slice(0, 3).join(', ') + (part.tools.length > 3 ? '…' : '') })
      : t('ag_prompt_source_tool_any')
    case 'custom': return part.tools?.length
      ? t('ag_prompt_source_custom_tools', { tools: part.tools.map(toolLabel).join(', ') })
      : t('ag_prompt_source_custom')
    case 'context': return t('ag_prompt_source_context')
    case 'guide': return t('ag_prompt_source_guide')
    default: return t('ag_prompt_source_shared')
  }
}

function sourceColor(source: string) {
  return ({ agent: 'primary', shared: 'indigo', tool: 'teal', custom: 'deep-orange', context: 'grey', guide: 'purple' } as Record<string, string>)[source] || 'grey'
}

async function load() {
  const current = ++request
  loading.value = true
  error.value = ''
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/ai-agents/prompt-preview`, {
      agent_id: props.agentId || '',
      kind: props.agent.kind || '', audience: props.agent.audience || '', tools: props.agent.tools, system_prompt: props.agent.system_prompt || '',
      ...(props.agent.playbooks ? { playbooks: props.agent.playbooks } : {}),
      ...(props.agent.inline_guides !== undefined ? { inline_guides: props.agent.inline_guides } : {}),
    })
    if (current !== request) return
    preview.value = { parts: data?.parts || [], context: data?.context || [], chars: data?.chars || 0, tokens: data?.tokens || 0 }
  } catch {
    if (current === request) error.value = t('ag_prompt_preview_failed')
  } finally {
    if (current === request) loading.value = false
  }
}

watch(() => props.modelValue, open => {
  if (open) void load()
  else request++
}, { immediate: true })

defineExpose({ preview, load, sourceLabel })
</script>

<style scoped>
.part-text {
  white-space: pre-wrap;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  background: rgba(128, 128, 128, 0.08);
  padding: 10px 12px;
  border-radius: 6px;
  max-height: 360px;
  overflow: auto;
}
</style>
