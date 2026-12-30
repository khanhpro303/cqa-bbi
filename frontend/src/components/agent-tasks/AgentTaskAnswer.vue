<template>
  <div class="ata" :data-testid="`task-answer-${task.id}`">
    <template v-if="replies.length">
      <div class="text-body-2 mb-2">{{ question.action?.summary }}</div>
      <TaskReplies v-model:texts="texts" v-model:off="off" :tenant-id="tenantId" :items="replies" :own="task.can_decide !== false" :editable="canEdit && task.can_decide !== false" :disabled="!!busy" />
    </template>
    <div v-else v-ascii-reveal="question.text" class="ata-text text-body-2">{{ question.text }}</div>
    <div v-if="question.until" class="text-caption text-medium-emphasis mt-1">
      {{ $t('at_answer_until', { time: formatTime(question.until) }) }}
    </div>

    <template v-if="canEdit && task.can_answer !== false">
      <!-- An action the agent wants to take: run only once a person approves -->
      <div v-if="question.kind === 'approval' && task.can_decide === false" class="text-caption text-medium-emphasis mt-2" data-testid="task-approve-owner-only">
        {{ $t(replies.length ? 'at_approve_giver_only' : 'at_approve_owner_only') }}
      </div>
      <div v-else-if="question.kind === 'approval'" class="mt-3">
        <v-text-field
          v-model="note"
          :label="$t('at_answer_note')"
          density="compact"
          variant="outlined"
          hide-details
          class="mb-2"
          data-testid="task-answer-note"
        />
        <div class="d-flex flex-wrap ga-2">
          <v-btn color="primary" variant="flat" prepend-icon="mdi-check" :loading="busy === 'approve'" :disabled="!!busy || !question.action?.id || !sendable"
            data-testid="task-approve" @click="send({ decision: 'approve', text: note, ...(replies.length && { items: chosen }) })">{{ $t(['send_email', 'email_customer', 'propose_reply'].includes(question.action?.tool ?? '') ? 'at_approve' : 'at_approve_do') }}</v-btn>
          <v-btn variant="outlined" color="error" prepend-icon="mdi-close" :loading="busy === 'reject'" :disabled="!!busy || !question.action?.id"
            data-testid="task-reject" @click="send({ decision: 'reject', text: note })">{{ $t('at_reject') }}</v-btn>
        </div>
      </div>

      <!-- The tree spent its budget -->
      <div v-else-if="question.kind === 'budget' && atCap" class="text-caption text-medium-emphasis mt-2" data-testid="task-budget-cap">
        {{ $t('at_budget_cap', { usd: maxBudget }) }}
      </div>
      <div v-else-if="question.kind === 'budget'" class="d-flex flex-wrap align-center ga-2 mt-3">
        <v-text-field
          v-model.number="budget"
          type="number"
          min="0"
          :max="maxBudget"
          step="0.5"
          prefix="$"
          :label="$t('at_answer_budget')"
          density="compact"
          variant="outlined"
          hide-details
          style="max-width: 180px"
          data-testid="task-answer-budget"
        />
        <v-btn color="primary" variant="flat" :loading="busy === 'budget'" :disabled="!!busy || !(budget > 0) || budget > maxBudget"
          data-testid="task-raise-budget" @click="send({ budget_usd: Number(budget) }, 'budget')">{{ $t('at_raise_budget') }}</v-btn>
      </div>

      <!-- A question -->
      <div v-else class="mt-3">
        <div v-if="question.options?.length" class="d-flex flex-wrap ga-2 mb-2">
          <v-btn
            v-for="(option, i) in question.options"
            :key="i"
            size="small"
            variant="tonal"
            color="primary"
            :disabled="!!busy"
            :data-testid="`task-option-${i}`"
            @click="send({ text: option }, `option-${i}`)"
          >{{ option }}</v-btn>
        </div>
        <div class="d-flex align-start ga-2">
          <v-textarea
            v-model="reply"
            :placeholder="$t('at_answer_placeholder')"
            :aria-label="$t('at_answer_placeholder')"
            rows="1"
            auto-grow
            density="compact"
            variant="outlined"
            hide-details
            data-testid="task-answer-text"
            @keydown.enter.exact="$event.isComposing || ($event.preventDefault(), reply.trim() && send({ text: reply }))"
          />
          <v-btn color="primary" variant="flat" icon="mdi-arrow-up" size="40" :loading="busy === 'text'" :disabled="!!busy || !reply.trim()"
            :aria-label="$t('at_answer_send')" data-testid="task-answer-send" @click="send({ text: reply })" />
        </div>
        <SaveToInstructions v-if="mine" :key="question.at" ref="instructions" :tenant-id="tenantId" :agent="task.agent" :answer="reply" :disabled="!!busy" />
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import SaveToInstructions from '../my-assistants/SaveToInstructions.vue'
import TaskReplies from './TaskReplies.vue'
import { replyFits, type AgentTask, type TaskQuestion } from './types'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = withDefaults(defineProps<{
  tenantId: string
  task: AgentTask
  canEdit: boolean
  // The most a person may set on a task tree here.
  maxBudget?: number
  // The viewer's own assistant asks: they may add a line to its prompt.
  mine?: boolean
}>(), { maxBudget: 100 })
const emit = defineEmits<{
  (event: 'answered', id: string): void
  // What the page shows of the question is out of date: whoever hears it loads the task again.
  (event: 'stale'): void
  (event: 'notify', text: string, color?: string): void
  // The assistant's prompt changed.
  (event: 'taught'): void
}>()
const { t, locale } = useI18n()

const question = computed<TaskQuestion>(() => props.task.question || { kind: 'question', text: '', at: '' })
const reply = ref('')
const note = ref('')
const budget = ref(0)
const busy = ref('')
// The messages one approval sends, as the person changed them.
const replies = computed(() => question.value.action?.items ?? [])
const texts = ref<Record<string, string>>({})
const off = ref<string[]>([])
const chosen = computed(() => replies.value.filter(item => !off.value.includes(item.key)).map(item => ({ key: item.key, text: (texts.value[item.key] ?? item.text).trim(), last_id: item.last_id ?? '' })))
const sendable = computed(() => !replies.value.length || chosen.value.length > 0 && chosen.value.every(({ key, text }) => replyFits(replies.value.find(item => item.key === key)!, text)))
const instructions = ref<InstanceType<typeof SaveToInstructions> | null>(null)
// What the tree has used up. A sub-task may be the one asking, and its own
// spending is only a part of it.
const used = computed(() => Math.max(question.value.budget_usd || props.task.budget_usd || 0, question.value.spent_usd || props.task.spent_usd))
const atCap = computed(() => used.value >= props.maxBudget)

// Another question starts clean. The same one, loaded again while the person
// writes, keeps what they wrote.
watch(() => question.value.at, () => {
  reply.value = ''
  note.value = ''
  texts.value = {}
  off.value = []
  budget.value = Math.min(Math.round((used.value * 2 + 1) * 100) / 100, props.maxBudget)
}, { immediate: true })
watch(() => props.maxBudget, most => { budget.value = Math.min(budget.value, most) })

function formatTime(iso: string): string {
  return new Date(iso).toLocaleString(locale.value === 'en' ? 'en-US' : 'vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}

async function send(body: { text?: string, decision?: string, budget_usd?: number, items?: typeof chosen.value }, key?: string) {
  if (busy.value) return
  const approvalId = body.decision ? question.value.action?.id : undefined
  if (body.decision && !approvalId) {
    emit('notify', t('at_answer_conflict'), 'error')
    emit('answered', props.task.id)
    return
  }
  const request = approvalId ? { ...body, approval_id: approvalId } : body
  busy.value = key || body.decision || 'text'
  // First, so that the run this answer starts reads it too.
  const kept = !!body.text && !!instructions.value?.on
  if (kept && !instructions.value!.flat) {
    emit('notify', t('at_teach_empty'), 'error')
    busy.value = ''
    return
  }
  if (kept) {
    try {
      await instructions.value!.save()
      emit('taught')
    } catch {
      emit('notify', t('at_teach_failed'), 'error')
      busy.value = ''
      return
    }
  }
  try {
    await api.post(`/tenants/${props.tenantId}/agent-tasks/${encodeURIComponent(props.task.id)}/answer`, request)
    reply.value = ''
    note.value = ''
    emit('notify', t(body.decision === 'approve' ? 'at_approved' : kept ? 'at_answered_taught' : 'at_answered'))
    emit('answered', props.task.id)
  } catch (err) {
    const { status, data } = (err as { response?: { status?: number, data?: { error?: string } } })?.response ?? {}
    if (data?.error === 'ai_agents_off') {
      emit('notify', t('ag_off_error'), 'error')
      return
    }
    // A customer wrote in the meantime: the draft waits, with what they wrote.
    if (data?.error === 'agent_task_conversation_moved') {
      emit('notify', t('at_reply_moved'), 'warning')
      emit('stale')
      return
    }
    const failed = t(status === 409 ? 'at_answer_conflict' : data?.error === 'agent_task_restricted' ? 'at_restricted' : status === 403 ? (replies.value.length ? 'at_approve_giver_only' : 'at_approve_owner_only') : 'at_answer_failed')
    emit('notify', kept ? `${failed} ${t('at_teach_kept')}` : failed, 'error')
    if (status === 409) emit('answered', props.task.id)
  } finally {
    busy.value = ''
  }
}
</script>

<style scoped>
.ata-text { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.6; max-height: 280px; overflow-y: auto; }
.ata :deep(.v-btn) { text-transform: none; letter-spacing: normal; }
.ata :deep(.v-checkbox .v-label) { font-size: .84rem; }
.ata :deep(.v-field) { border-radius: 11px; font-size: .9rem; background: rgb(var(--v-theme-surface)); }
</style>
