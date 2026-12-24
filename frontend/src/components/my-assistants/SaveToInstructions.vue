<template>
  <div>
    <v-checkbox v-model="on" :label="$t('at_teach', { name: agent.name || agent.id })" :disabled="disabled" density="compact" hide-details data-testid="task-answer-keep" />
    <div v-if="on" class="sti-line text-caption text-medium-emphasis" data-testid="task-answer-line">{{ $t('at_teach_line', { line: lineOf(answer) }) }}</div>
  </div>
</template>

<script setup lang="ts">
// Under the answer to one's own assistant: ticked, the answer also joins the
// assistant's prompt, where its owner reads and edits it.
import { ref } from 'vue'
import api from '../../api'
import type { TaskRef } from '../agent-tasks/types'
import type { Assistant } from './types'

const props = defineProps<{
  tenantId: string
  agent: TaskRef
  question: string
  // What is typed so far, for the preview.
  answer: string
  disabled?: boolean
}>()
const on = ref(false)

const flat = (text: string) => text.replace(/\s+/g, ' ').trim()

// The question with its answer, as one line of the prompt.
function lineOf(answer: string): string {
  const asked = flat(props.question)
  return `- ${asked.length > 200 ? `${asked.slice(0, 200)}…` : asked} ${flat(answer) || '…'}`
}

// Adds the answer to the prompt; throws when it could not.
async function save(answer: string) {
  const base = `/tenants/${props.tenantId}/my-assistants`
  const { data } = await api.get<{ assistants: Assistant[] }>(base)
  const assistant = data.assistants.find(a => a.id === props.agent.id)
  if (!assistant) throw new Error('assistant not found')
  const line = lineOf(answer)
  if (assistant.system_prompt.split('\n').includes(line)) return
  await api.put(`${base}/${encodeURIComponent(assistant.id)}`, { ...assistant, system_prompt: `${assistant.system_prompt.trimEnd()}\n${line}` })
}

defineExpose({ on, save })
</script>

<style scoped>
.sti-line { overflow-wrap: anywhere; }
</style>
