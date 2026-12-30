<!-- Agent editor: how the agent takes the tasks given in the "Giao việc" tab,
     whom it may pass a part to, and what one task may cost. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-work" data-testid="agent-delegates-section">
    <header class="cqa-section-head">
      <h3 id="agent-section-work">{{ t('ag_section_work') }}</h3>
      <p>{{ t('ag_section_work_hint') }}</p>
    </header>
    <v-alert v-if="!runsTasks" type="info" variant="tonal" density="compact" data-testid="agent-work-off">{{ t('ag_delegates_not_eligible') }}</v-alert>
    <div v-else class="work">
      <v-autocomplete
        v-model="delegates"
        :items="delegateItems"
        :label="t('ag_field_delegates')"
        :hint="t('ag_field_delegates_hint')"
        :error-messages="errors['options.delegates']"
        :readonly="readonly"
        persistent-hint
        multiple
        chips
        closable-chips
        data-testid="agent-delegates"
      />
      <v-text-field
        v-model.number="draft.options.task_budget_usd"
        type="number"
        min="0"
        :max="MAX_TASK_BUDGET_USD"
        step="0.5"
        prefix="$"
        :label="t('ag_field_task_budget')"
        :hint="t('ag_field_task_budget_hint', { max: MAX_TASK_BUDGET_USD })"
        persistent-hint
        :error-messages="errors['options.task_budget_usd']"
        :readonly="readonly"
        class="budget"
        data-testid="agent-task-budget"
      />
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Agent } from './types'
import { MAX_TASK_BUDGET_USD } from './agentRules'
import { canRunTasks, takesTasks } from './agentDraft'

const props = defineProps<{
  // The company's agents: those that take tasks can be teammates.
  teammates?: Agent[]
  errors: Record<string, string>
  readonly?: boolean
}>()
const draft = defineModel<Agent>({ required: true })
const { t } = useI18n()

const runsTasks = computed(() => takesTasks(draft.value))
const delegates = computed<string[]>({
  get: () => draft.value.options.delegates ?? [],
  set: ids => { draft.value.options.delegates = ids },
})
// A teammate that stopped taking tasks stays listed while it is chosen, to be removed.
const delegateItems = computed(() => (props.teammates ?? [])
  .filter(agent => agent.id !== draft.value.id && (canRunTasks(agent) || delegates.value.includes(agent.id)))
  .map(agent => ({ title: canRunTasks(agent) ? agent.name : `${agent.name} (${t('ag_inactive').toLowerCase()})`, value: agent.id })))
</script>

<style scoped>
.work { display: grid; gap: 18px; }
.budget { max-width: 420px; }
</style>
