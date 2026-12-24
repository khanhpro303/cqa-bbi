<template>
  <div>
    <v-checkbox v-model="on" :label="$t('at_teach', { name: agent.name || agent.id })" :disabled="disabled" density="compact" hide-details data-testid="task-answer-keep" />
    <v-textarea v-if="on" v-model="line" :label="$t('at_teach_line')" :hint="$t('at_teach_hint')" persistent-hint rows="1" auto-grow density="compact" variant="outlined"
      :disabled="disabled" data-testid="task-answer-line" />
  </div>
</template>

<script setup lang="ts">
// Under the answer to one's own assistant: ticked, a line joins the
// assistant's prompt, where its owner reads and edits it. The line is the
// owner's words, never the question: an assistant wrote that one, maybe after
// customer data it read, and the prompt goes into every later task.
import { computed, ref } from 'vue'
import api from '../../api'
import type { TaskRef } from '../agent-tasks/types'
import type { Assistant } from './types'

const props = defineProps<{
  tenantId: string
  agent: TaskRef
  // What is typed as the answer: the line, until it is edited.
  answer: string
  disabled?: boolean
}>()
const on = ref(false)
const edited = ref<string | null>(null)
const line = computed({
  get: () => edited.value ?? props.answer,
  set: (text: string) => { edited.value = text },
})
const flat = computed(() => line.value.replace(/\s+/g, ' ').trim())

// Adds the line to the prompt; throws when it could not.
async function save() {
  const added = `- ${flat.value}` // as sent: the answer can be typed on
  const base = `/tenants/${props.tenantId}/my-assistants`
  const { data } = await api.get<{ assistants: Assistant[] }>(base)
  const assistant = data.assistants.find(a => a.id === props.agent.id)
  if (!assistant || added === '- ') throw new Error('nothing to save, or nowhere')
  if (assistant.system_prompt.split('\n').includes(added)) return
  await api.put(`${base}/${encodeURIComponent(assistant.id)}`, { ...assistant, system_prompt: `${assistant.system_prompt.trimEnd()}\n${added}` })
}

defineExpose({ on, flat, save })
</script>
