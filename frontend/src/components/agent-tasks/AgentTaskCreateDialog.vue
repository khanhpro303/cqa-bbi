<template>
  <v-dialog :model-value="modelValue" max-width="640" persistent @update:model-value="emit('update:modelValue', $event)">
    <v-card data-testid="task-create-dialog">
      <v-card-title class="d-flex align-center">
        <v-icon class="mr-2" color="primary">mdi-clipboard-arrow-right-outline</v-icon>{{ $t('at_create_title') }}
      </v-card-title>
      <v-card-text>
        <v-alert v-if="!agents.length" type="info" variant="tonal" density="compact" class="mb-3">{{ $t('at_no_agents') }}</v-alert>
        <v-select
          v-model="form.agent_id"
          :items="agentItems"
          item-title="title"
          item-value="value"
          item-props="props"
          :label="$t('at_field_agent')"
          variant="outlined"
          density="comfortable"
          class="mb-2"
          data-testid="task-create-agent"
        />
        <v-textarea
          v-model="form.goal"
          :label="$t('at_field_goal')"
          :hint="$t('at_field_goal_hint')"
          persistent-hint
          rows="3"
          auto-grow
          counter="8000"
          variant="outlined"
          class="mb-3"
          data-testid="task-create-goal"
        />
        <TaskAttachments v-if="allowFiles" v-model="files" :disabled="saving" class="mb-4" />
        <v-textarea
          v-model="form.expected"
          :label="$t('at_field_expected')"
          :hint="$t('at_field_expected_hint')"
          persistent-hint
          rows="2"
          auto-grow
          variant="outlined"
          class="mb-3"
          data-testid="task-create-expected"
        />
        <div class="d-flex flex-wrap ga-3">
          <v-text-field
            v-model="form.title"
            :label="$t('at_field_title')"
            variant="outlined"
            density="comfortable"
            class="flex-grow-1"
            data-testid="task-create-title"
          />
          <v-text-field
            v-model.number="form.budget_usd"
            type="number"
            min="0"
            :max="maxBudget"
            step="0.5"
            prefix="$"
            :label="$t('at_field_budget')"
            :hint="$t('at_field_budget_hint', { usd: agentBudget })"
            persistent-hint
            variant="outlined"
            density="comfortable"
            style="max-width: 200px"
            data-testid="task-create-budget"
          />
        </div>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3">{{ error }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="!ready" data-testid="task-create-submit" @click="submit">{{ $t('at_create_submit') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import TaskAttachments from './TaskAttachments.vue'
import { giveTask, giveTaskError } from './giveTask'
import type { AgentTask, TaskAgent } from './types'

const props = withDefaults(defineProps<{
  modelValue: boolean
  tenantId: string
  agents: TaskAgent[]
  // The most a person may set on a task.
  maxBudget?: number
  // The agent to offer first.
  agentId?: string
  // Files may go along: the agents are the person's own assistants.
  allowFiles?: boolean
}>(), { maxBudget: 100, agentId: '' })
const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'created', task: AgentTask): void
}>()
const { t } = useI18n()

const form = reactive({ agent_id: '', title: '', goal: '', expected: '', budget_usd: 0 as number | '' })
const files = ref<File[]>([])
const saving = ref(false)
const error = ref('')

const agentItems = computed(() => props.agents.map(agent => ({
  title: agent.name,
  value: agent.id,
  props: {
    subtitle: agent.delegates.length ? `${agent.description || agent.key} · ${t('at_agent_delegates', { n: agent.delegates.length })}` : (agent.description || agent.key),
  },
})))
const agentBudget = computed(() => props.agents.find(a => a.id === form.agent_id)?.budget_usd ?? 0)
const ready = computed(() => !!form.agent_id && form.goal.trim().length > 0 && form.goal.length <= 8000 && (Number(form.budget_usd) || 0) <= props.maxBudget && !saving.value)

watch(() => props.modelValue, open => {
  if (!open) return
  const known = [props.agentId, form.agent_id].find(id => props.agents.some(a => a.id === id))
  Object.assign(form, { agent_id: known || props.agents[0]?.id || '', title: '', goal: '', expected: '', budget_usd: '' })
  files.value = []
  error.value = ''
})

async function submit() {
  if (!ready.value) return
  saving.value = true
  error.value = ''
  try {
    const budget = Number(form.budget_usd) || 0
    const task = await giveTask(props.tenantId, {
      agent_id: form.agent_id, title: form.title.trim(), goal: form.goal.trim(), expected: form.expected.trim(), budget_usd: budget,
    }, props.allowFiles ? files.value : [])
    emit('created', task)
    emit('update:modelValue', false)
  } catch (err) {
    const [key, values] = giveTaskError(err)
    error.value = t(key, values)
  } finally {
    saving.value = false
  }
}
</script>
