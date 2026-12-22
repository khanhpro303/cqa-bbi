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
            max="100"
            step="0.5"
            prefix="$"
            :label="$t('at_field_budget')"
            :hint="$t('at_field_budget_hint', { usd: defaultBudget })"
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
import api from '../../api'
import type { AgentTask, TaskAgent } from './types'

const props = defineProps<{ modelValue: boolean, tenantId: string, agents: TaskAgent[], defaultBudget: number }>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'created', task: AgentTask): void
}>()
const { t } = useI18n()

const form = reactive({ agent_id: '', title: '', goal: '', expected: '', budget_usd: 0 as number | '' })
const saving = ref(false)
const error = ref('')

const agentItems = computed(() => props.agents.map(agent => ({
  title: agent.name,
  value: agent.id,
  props: {
    subtitle: agent.delegates.length ? `${agent.description || agent.key} · ${t('at_agent_delegates', { n: agent.delegates.length })}` : (agent.description || agent.key),
  },
})))
const ready = computed(() => !!form.agent_id && form.goal.trim().length > 0 && form.goal.length <= 8000 && !saving.value)

watch(() => props.modelValue, open => {
  if (!open) return
  Object.assign(form, { agent_id: form.agent_id && props.agents.some(a => a.id === form.agent_id) ? form.agent_id : props.agents[0]?.id || '', title: '', goal: '', expected: '', budget_usd: '' })
  error.value = ''
})

async function submit() {
  if (!ready.value) return
  saving.value = true
  error.value = ''
  try {
    const budget = Number(form.budget_usd) || 0
    const { data } = await api.post<{ task: AgentTask }>(`/tenants/${props.tenantId}/agent-tasks`, {
      agent_id: form.agent_id, title: form.title.trim(), goal: form.goal.trim(), expected: form.expected.trim(), budget_usd: budget,
    })
    emit('created', data.task)
    emit('update:modelValue', false)
  } catch (err) {
    const code = (err as { response?: { data?: { error?: string } } })?.response?.data?.error
    error.value = t(code === 'ai_agents_off' ? 'ag_off_error' : code === 'agent_cannot_run_tasks' ? 'at_err_agent' : 'at_err_create')
  } finally {
    saving.value = false
  }
}
</script>
