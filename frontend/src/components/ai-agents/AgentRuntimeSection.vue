<!-- Agent editor: what the agent runs on, and the model behind it. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-runtime">
    <header class="cqa-section-head">
      <h3 id="agent-section-runtime">{{ t('ag_section_runtime') }}</h3>
      <p>{{ t('ag_section_runtime_hint') }}</p>
    </header>
    <div class="runtime">
      <div>
        <ChoiceCards v-model="draft.runtime" :label="t('ag_field_runtime')" :options="runtimeOptions" :disabled="readonly" data-testid="agent-runtime" />
        <p v-if="errors.runtime" class="note text-error" role="alert">{{ errors.runtime }}</p>
      </div>
      <v-text-field
        v-if="draft.runtime === 'langflow'"
        v-model="draft.langflow_flow_id"
        :label="t('ag_field_flow')"
        :placeholder="t('ag_field_flow_placeholder')"
        :hint="t('ag_field_flow_hint')"
        persistent-hint
        :error-messages="errors.langflow_flow_id"
        :readonly="readonly"
        clearable
        class="agent-code"
        data-testid="agent-flow"
      />
      <template v-else>
        <div class="cqa-pair">
          <AIProviderSelect v-model="draft.provider" :items="providerItems" :label="t('ag_field_provider')" :error-messages="errors.provider" :readonly="readonly" data-testid="agent-provider" />
          <v-combobox
            :model-value="draft.model"
            :items="modelItems"
            item-title="title"
            item-value="value"
            :return-object="false"
            :loading="modelsLoading"
            :label="t('ag_field_model')"
            :hint="t('ag_field_model_hint')"
            persistent-hint
            :error-messages="errors.model"
            :readonly="readonly"
            class="agent-code"
            data-testid="agent-model"
            @update:model-value="draft.model = $event ?? ''"
          >
            <template v-if="draft.model?.trim()" #prepend-inner>
              <AIModelIcon :model="draft.model" :provider="draft.provider" :size="16" class="mr-1" />
            </template>
          </v-combobox>
        </div>
        <div class="cqa-pair">
          <v-text-field
            v-model.number="draft.options.max_tool_calls"
            type="number"
            min="0"
            max="20"
            :label="t('ag_field_max_tool_calls')"
            :hint="t('ag_field_max_tool_calls_hint')"
            persistent-hint
            :error-messages="errors['options.max_tool_calls']"
            :readonly="readonly"
            data-testid="agent-max-tool-calls"
          />
          <v-text-field
            v-model.number="draft.options.temperature"
            type="number"
            min="0"
            max="2"
            step="0.1"
            :label="t('ag_field_temperature')"
            :hint="t('ag_field_temperature_hint')"
            persistent-hint
            :error-messages="errors['options.temperature']"
            :readonly="readonly"
            data-testid="agent-temperature"
          />
        </div>
      </template>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AIProviderSelect from '../AIProviderSelect.vue'
import AIModelIcon from '../AIModelIcon.vue'
import ChoiceCards from '../ChoiceCards.vue'
import { type AIProvider, ensureModelCatalog, isAIProvider, isModelCatalogLoading, modelOptionsFor } from '../../composables/aiModelCatalog'
import type { Agent } from './types'

const props = defineProps<{
  tenantId: string
  // Runtimes installed on the server.
  runtimes: string[]
  errors: Record<string, string>
  readonly?: boolean
}>()
const draft = defineModel<Agent>({ required: true })
const { t } = useI18n()

const hasNative = computed(() => props.runtimes.includes('native'))
const runtimeOptions = computed(() => [
  {
    value: 'native' as const, icon: 'mdi-lightning-bolt-outline', title: t('ag_runtime_native'),
    hint: t(hasNative.value ? 'ag_runtime_native_hint' : 'ag_runtime_native_missing'), disabled: !hasNative.value, testId: 'agent-runtime-native',
  },
  { value: 'langflow' as const, icon: 'mdi-sitemap-outline', title: t('ag_runtime_langflow'), hint: t('ag_runtime_langflow_hint'), testId: 'agent-runtime-langflow' },
])
// Same vendors as the AI task model picker in Settings; the server checks the
// pair, so a vendor it does not know is refused there.
const providerItems = [
  { title: 'OpenAI', value: 'openai' },
  { title: 'Claude', value: 'claude' },
  { title: 'Gemini', value: 'gemini' },
  { title: 'OpenRouter', value: 'openrouter' },
  { title: '9router', value: '9router' },
]

// Models of the chosen vendor: from its API with the saved key, else the
// built-in list; any other id can be typed.
const provider = computed<AIProvider | ''>(() => isAIProvider(draft.value.provider) ? draft.value.provider : '')
const modelItems = computed(() => modelOptionsFor(provider.value, false, t('nine_router_other_models')))
const modelsLoading = computed(() => isModelCatalogLoading(provider.value))
watch(() => [draft.value.runtime, provider.value] as const, ([runtime, vendor]) => {
  if (runtime === 'native') ensureModelCatalog(props.tenantId, vendor, { nineRouterSaved: true })
}, { immediate: true })
</script>

<style scoped>
.runtime { display: grid; gap: 18px; }
.note { margin: 8px 0 0; font-size: 0.8125rem; line-height: 1.45; }
.agent-code :deep(input) { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 0.84375rem; }
</style>
