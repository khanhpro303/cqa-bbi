<!-- An agent's AI vendor and model: the vendors the server knows, and the models
     of the chosen one. Any other model id can be typed. -->
<template>
  <div class="cqa-pair">
    <AIProviderSelect
      v-model="provider"
      :items="providerItems"
      :label="t('ag_field_provider')"
      :error-messages="errors?.provider"
      :readonly="readonly"
      :disabled="disabled"
      data-testid="agent-provider"
    />
    <v-combobox
      :model-value="model"
      :items="modelItems"
      item-title="title"
      item-value="value"
      :return-object="false"
      :loading="modelsLoading"
      :label="t('ag_field_model')"
      :hint="hint"
      persistent-hint
      :error-messages="errors?.model"
      :readonly="readonly"
      :disabled="disabled"
      class="agent-model"
      data-testid="agent-model"
      @update:model-value="model = $event ?? ''"
    >
      <template v-if="model?.trim()" #prepend-inner>
        <AIModelIcon :model="model" :provider="provider" :size="16" class="mr-1" />
      </template>
    </v-combobox>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AIProviderSelect from '../AIProviderSelect.vue'
import AIModelIcon from '../AIModelIcon.vue'
import { type AIProvider, ensureModelCatalog, isAIProvider, isModelCatalogLoading, modelOptionsFor } from '../../composables/aiModelCatalog'

const props = defineProps<{
  tenantId: string
  hint?: string
  errors?: Record<string, string>
  readonly?: boolean
  disabled?: boolean
}>()
const provider = defineModel<string>('provider', { required: true })
const model = defineModel<string>('model', { required: true })
const { t } = useI18n()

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
// built-in list.
const vendor = computed<AIProvider | ''>(() => isAIProvider(provider.value) ? provider.value : '')
const modelItems = computed(() => modelOptionsFor(vendor.value, false, t('nine_router_other_models')))
const modelsLoading = computed(() => isModelCatalogLoading(vendor.value))
watch(vendor, value => ensureModelCatalog(props.tenantId, value, { nineRouterSaved: true }), { immediate: true })
</script>

<style scoped>
.agent-model :deep(input) { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 0.84375rem; }
</style>
