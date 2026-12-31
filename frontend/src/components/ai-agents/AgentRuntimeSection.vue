<!-- Agent editor: the AI vendor and model that answer for the agent. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-runtime">
    <header class="cqa-section-head">
      <h3 id="agent-section-runtime">{{ t('ag_section_runtime') }}</h3>
      <p>{{ t('ag_section_runtime_hint') }}</p>
    </header>
    <div class="runtime">
      <!-- An agent from before every agent called its model itself: it still
           answers through its Langflow flow until somebody moves it. -->
      <v-alert v-if="legacy" type="warning" variant="tonal" density="compact" data-testid="agent-runtime-legacy">
        <p class="mb-0">{{ t(hasNative ? 'ag_runtime_legacy' : 'ag_runtime_native_missing') }}</p>
        <v-btn v-if="hasNative && !readonly" class="mt-2" size="small" color="primary" variant="flat" data-testid="agent-runtime-move" @click="draft.runtime = 'native'">{{ t('ag_runtime_move') }}</v-btn>
      </v-alert>
      <p v-if="runtimeError" class="note text-error" role="alert">{{ runtimeError }}</p>
      <template v-if="!legacy">
        <AgentModelFields v-model:provider="draft.provider" v-model:model="draft.model" :tenant-id="tenantId" :hint="t('ag_field_model_hint')" :errors="errors" :readonly="readonly" />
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
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import AgentModelFields from './AgentModelFields.vue'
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
const legacy = computed(() => draft.value.runtime !== 'native')
const runtimeError = computed(() => props.errors.runtime || props.errors.langflow_flow_id)
</script>

<style scoped>
.runtime { display: grid; gap: 18px; }
.note { margin: 0; font-size: 0.8125rem; line-height: 1.45; }
</style>
