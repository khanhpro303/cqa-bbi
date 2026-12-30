<!-- Agent editor: what the agent reads when it needs to, its own topics and the
     chatbot documents it may search. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-guides">
    <header class="cqa-section-head">
      <h3 id="agent-section-guides">{{ t('ag_section_guides') }}</h3>
      <p>{{ t('ag_section_guides_hint') }}</p>
    </header>
    <AgentGuidesEditor
      ref="editor"
      v-model="draft.options.playbooks"
      :tenant-id="tenantId"
      :agent="{ kind: draft.kind, audience: draft.audience, tools: draft.tools }"
      :tool-items="toolItems"
      :builtin-guides="builtinGuides"
      :role-length="promptLength"
      :inline-guides="draft.options.inline_guides === true"
      :readonly="readonly"
      @notify="(text, color) => emit('notify', text, color)"
    />
    <v-alert v-if="errors['options.playbooks']" type="error" variant="tonal" density="compact" class="mt-3" data-testid="agent-guides-server-error">{{ errors['options.playbooks'] }}</v-alert>

    <h4>{{ t('ag_field_tags') }}</h4>
    <v-combobox
      v-model="draft.knowledge_tags"
      :items="tagItems"
      item-title="title"
      item-value="value"
      :return-object="false"
      multiple
      chips
      closable-chips
      :aria-label="t('ag_field_tags')"
      :hint="knowledgeTags ? t('ag_field_tags_hint_live') : t('ag_field_tags_hint')"
      persistent-hint
      :error-messages="errors.knowledge_tags"
      :readonly="readonly"
      :placeholder="t('ag_field_tags_placeholder')"
      data-testid="agent-tags"
    />
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AgentGuidesEditor from './AgentGuidesEditor.vue'
import type { Agent, BuiltinGuide, KnowledgeTag } from './types'
import { useToolText } from './toolText'

const props = defineProps<{
  tenantId: string
  promptLength: number
  builtinGuides?: BuiltinGuide[]
  // Document tags in use; null when the server has no tag list yet.
  knowledgeTags?: KnowledgeTag[] | null
  errors: Record<string, string>
  readonly?: boolean
}>()
const draft = defineModel<Agent>({ required: true })
const emit = defineEmits<{ notify: [text: string, color: string] }>()
const { t } = useI18n()
const { toolLabel } = useToolText()

const editor = ref<InstanceType<typeof AgentGuidesEditor> | null>(null)
// The agent's tools a topic can be attached to.
const toolItems = computed(() => draft.value.tools
  .filter(name => name !== 'read_agent_playbook')
  .map(name => ({ title: `${toolLabel(name)} (${name})`, value: name })))
const tagItems = computed(() => (props.knowledgeTags || []).map(item => ({
  title: t('ag_tag_item', { tag: item.tag, n: item.documents }),
  value: item.tag,
})))

// validate reports the first problem of the topics, '' when they can be saved.
defineExpose({ validate: () => editor.value?.validate?.() || '' })
</script>

<style scoped>
h4 { margin: 24px 0 10px; font-size: 0.875rem; font-weight: 600; line-height: 1.4; }
</style>
