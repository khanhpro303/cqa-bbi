<!-- Agent editor: the system prompt, with room to write it. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-prompt">
    <header class="cqa-section-head">
      <h3 id="agent-section-prompt">{{ t('ag_field_prompt') }}</h3>
      <p>{{ t('ag_field_prompt_hint') }}</p>
    </header>
    <div class="prompt-bar">
      <v-btn v-if="canPreview" size="small" variant="tonal" color="primary" prepend-icon="mdi-eye-outline" data-testid="agent-prompt-preview" @click="emit('preview')">{{ t('ag_prompt_preview_open') }}</v-btn>
      <v-menu v-if="!readonly && promptTemplates.length">
        <template #activator="{ props: menu }">
          <v-btn v-bind="menu" size="small" variant="tonal" prepend-icon="mdi-text-box-outline" data-testid="agent-prompt-template">{{ t('ag_use_template') }}</v-btn>
        </template>
        <v-list density="compact">
          <v-list-item v-for="template in promptTemplates" :key="template.key" :title="template.title" @click="draft.system_prompt = template.text" />
        </v-list>
      </v-menu>
      <span class="prompt-count" :class="{ 'text-error': length > MAX_PROMPT_CHARS }">{{ count(length) }} / {{ count(MAX_PROMPT_CHARS) }}</span>
    </div>
    <v-textarea
      v-model="draft.system_prompt"
      :aria-label="t('ag_field_prompt')"
      :placeholder="t('ag_field_prompt_placeholder')"
      :hint="draft.runtime === 'native' ? t('ag_field_prompt_native_required') : undefined"
      persistent-hint
      :error-messages="errors.system_prompt"
      :readonly="readonly"
      rows="14"
      max-rows="24"
      auto-grow
      class="prompt-text"
      data-testid="agent-prompt"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { Agent } from './types'
import { MAX_PROMPT_CHARS } from './agentRules'

const props = defineProps<{
  tenantId: string
  // Length of the prompt in characters as people count them.
  length: number
  errors: Record<string, string>
  canPreview?: boolean
  readonly?: boolean
}>()
const draft = defineModel<Agent>({ required: true })
const emit = defineEmits<{ preview: [] }>()
const { t } = useI18n()
const count = (n: number) => n.toLocaleString('vi-VN')

// Ready-made prompts, for Sales agents only.
interface SalesTemplate { key: string, title: string, field: string, text: string }
const templates = ref<SalesTemplate[]>([])
const sales = computed(() => draft.value.kind === 'sales')
const promptTemplates = computed(() => sales.value ? templates.value.filter(template => template.field === 'agent_prompt') : [])
watch(sales, async on => {
  if (!on || templates.value.length) return
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/sales-templates`)
    templates.value = data.templates || []
  } catch {
    templates.value = []
  }
}, { immediate: true })
</script>

<style scoped>
.prompt-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-bottom: 10px; }
.prompt-count { margin-inline-start: auto; color: var(--cqa-muted); font-size: 0.8125rem; font-variant-numeric: tabular-nums; }
.prompt-text :deep(textarea) { font-size: 0.875rem; line-height: 1.6; }
</style>
