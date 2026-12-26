<template>
  <v-dialog :model-value="modelValue" max-width="640" persistent scrollable :fullscreen="xs" @update:model-value="emit('update:modelValue', $event)">
    <v-card class="cqa-dialog" data-testid="schedule-dialog">
      <v-card-title class="d-flex align-center">
        <v-icon class="mr-2" color="primary">mdi-calendar-clock</v-icon>
        <span class="text-truncate">{{ $t(schedule ? 'ma_schedule_edit' : 'ma_schedule_add') }}</span>
      </v-card-title>
      <v-divider />
      <v-card-text class="sd-body">
        <v-alert v-if="schedule?.note" type="warning" variant="tonal" density="compact" data-testid="schedule-note">{{ schedule.note }}</v-alert>
        <div v-if="schedule?.last_run_at" class="sd-last">
          {{ $t('ma_schedule_last', { at: scheduleTime(schedule.last_run_at, timeZone, locale) }) }}
          <template v-if="schedule.last_task_id">
            <span class="cqa-pill" :class="statusPill(schedule.last_status!)">{{ $t(`at_status_${schedule.last_status}`) }}</span>
            <v-btn variant="text" size="small" class="text-none" data-testid="schedule-open-last" @click="openLast">{{ $t('ma_schedule_open_last') }}</v-btn>
          </template>
        </div>

        <section>
          <v-select v-model="form.assistant_id" :items="takers" :label="$t('ma_schedule_assistant')" variant="outlined" density="comfortable"
            :error-messages="errors.assistant_id" data-testid="schedule-assistant" />
          <v-textarea v-model="form.goal" :label="$t('ma_schedule_goal')" :placeholder="$t('ma_schedule_goal_placeholder')" :hint="$t('ma_schedule_goal_hint')" persistent-hint
            rows="3" auto-grow max-rows="12" maxlength="4000" variant="outlined" :error-messages="errors.goal" data-testid="schedule-goal" />
          <v-text-field v-model="form.title" class="mt-4" :label="$t('ma_schedule_title')" maxlength="160" variant="outlined" density="comfortable" data-testid="schedule-title" />
          <v-textarea v-model="form.expected" :label="$t('ma_schedule_expected')" :placeholder="$t('ma_schedule_expected_placeholder')" rows="1" auto-grow max-rows="8" maxlength="4000"
            variant="outlined" hide-details data-testid="schedule-expected" />
        </section>

        <section>
          <div class="sd-row">
            <v-select v-model="form.when.repeat" :items="repeats" :label="$t('ma_schedule_repeat')" variant="outlined" density="comfortable" hide-details="auto"
              :error-messages="errors.repeat" data-testid="schedule-repeat" />
            <v-text-field v-if="form.when.repeat === 'once'" v-model="form.when.date" type="date" :label="$t('ma_schedule_date')" variant="outlined" density="comfortable"
              hide-details="auto" :error-messages="errors.date" data-testid="schedule-date" />
            <v-select v-if="form.when.repeat === 'monthly'" v-model="form.when.month_day" :items="monthDays" :label="$t('ma_schedule_month_day')" variant="outlined" density="comfortable"
              hide-details="auto" :error-messages="errors.month_day" data-testid="schedule-month-day" />
            <v-text-field v-model="form.when.time" type="time" :label="$t('ma_schedule_time')" variant="outlined" density="comfortable" hide-details="auto"
              :error-messages="errors.time" data-testid="schedule-time" />
          </div>
          <div v-if="form.when.repeat === 'weekly'" class="mt-3">
            <v-chip-group v-model="form.when.weekdays" multiple column selected-class="text-primary" :aria-label="$t('ma_schedule_weekdays')" data-testid="schedule-weekdays">
              <v-chip v-for="day in WEEK" :key="day" :value="day" variant="outlined" filter>{{ $t(`ma_day_${day}`) }}</v-chip>
            </v-chip-group>
            <div v-if="errors.weekdays" class="text-error text-caption">{{ errors.weekdays }}</div>
          </div>
          <p class="sd-hint">{{ $t('ma_schedule_late', { zone: timeZone }) }}</p>
        </section>

        <section>
          <v-select v-model="form.chat_id" :items="chatItems" :label="$t('ma_schedule_report')" :loading="chatsLoading" :hint="chatHint" persistent-hint variant="outlined" density="comfortable"
            :error-messages="errors.chat_id" data-testid="schedule-chat" />
          <v-text-field v-model.number="form.budget_usd" type="number" min="0" :max="limits.max_budget_usd" step="0.5" prefix="$" class="mt-4"
            :label="$t('ma_schedule_budget')" :hint="costHint" persistent-hint variant="outlined" density="comfortable" :error-messages="errors.budget_usd" data-testid="schedule-budget" />
        </section>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" data-testid="schedule-error">{{ error }}</v-alert>
      </v-card-text>
      <v-divider />
      <v-card-actions>
        <v-btn v-if="schedule && canEdit" color="error" variant="text" :disabled="saving" data-testid="schedule-delete" @click="deleting ? remove() : (deleting = true)">{{ $t(deleting ? 'ma_schedule_delete_sure' : 'ma_delete') }}</v-btn>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ $t(canEdit ? 'cancel' : 'at_close') }}</v-btn>
        <v-btn v-if="canEdit" color="primary" variant="flat" :loading="saving" :disabled="!ready" data-testid="schedule-save" @click="save">{{ $t(schedule ? 'save' : 'ma_schedule_add') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { formatUSD, statusPill } from '../agent-tasks/types'
import { WEEK, WORKDAYS, runsAMonth, scheduleTime, type Assistant, type AssistantOptions, type AssistantSchedule, type ReportChat } from './types'

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  // The one to change; none makes a new one, for assistantId when set.
  schedule: AssistantSchedule | null
  assistantId?: string
  assistants: Assistant[]
  limits: AssistantOptions['limits']
  timeZone: string
  canEdit: boolean
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  // stale: it was changed elsewhere meanwhile, the list is to be read again.
  (event: 'saved' | 'deleted' | 'stale'): void
  (event: 'open', taskId: string): void
}>()
const { t, locale } = useI18n()
const { xs } = useDisplay()

function blank(): AssistantSchedule {
  return {
    id: '', assistant_id: props.assistantId || (props.assistants.length === 1 ? props.assistants[0]!.id : ''), title: '', goal: '', expected: '', budget_usd: 0,
    when: { repeat: 'weekly', weekdays: [...WORKDAYS], month_day: 1, time: '08:00' }, chat_id: '', on: true,
  }
}
const form = reactive<AssistantSchedule>(blank())
const errors = ref<Record<string, string>>({})
const error = ref('')
const saving = ref(false)
const deleting = ref(false)
const chats = ref<ReportChat[]>([])
const chatsLoading = ref(false)

function base() { return `/tenants/${props.tenantId}/my-assistants` }

watch(() => props.modelValue, async open => {
  if (!open) return
  const source = props.schedule || blank()
  const every = source.when.repeat === 'weekly' && source.when.weekdays?.length === WEEK.length
  Object.assign(form, { ...source, when: { ...source.when, repeat: every ? 'daily' : source.when.repeat, weekdays: [...(source.when.weekdays || WORKDAYS)] } })
  errors.value = {}
  error.value = ''
  deleting.value = false
  chatsLoading.value = true
  try {
    chats.value = (await api.get<{ chats: ReportChat[] }>(`${base()}/chats`)).data.chats || []
    if (!chats.value.some(c => c.id === form.chat_id)) form.chat_id = '' // no longer theirs
    // An OA stops writing after a week without a message from the person.
    if (!props.schedule && !form.chat_id) form.chat_id = (chats.value.find(c => c.can_write && c.kind !== 'zalo_oa') || chats.value.find(c => c.can_write))?.id || ''
  } catch {
    chats.value = []
  } finally {
    chatsLoading.value = false
  }
}, { immediate: true })

const takers = computed(() => props.assistants.map(a => ({ title: a.is_active ? a.name : `${a.name} (${t('ma_paused')})`, value: a.id })))
const repeats = computed(() => (['once', 'daily', 'weekly', 'monthly'] as const).map(value => ({ value, title: t(`ma_repeat_${value}`) })))
const monthDays = computed(() => [...Array.from({ length: 28 }, (_, i) => ({ value: i + 1, title: String(i + 1) })), { value: 0, title: t('ma_schedule_month_end') }])
const chatItems = computed(() => [
  { value: '', title: t('ma_schedule_report_page') },
  ...chats.value.map(c => ({ value: c.id, title: `Zalo · ${c.channel}`, props: { disabled: !c.can_write, subtitle: c.can_write ? undefined : t('ma_schedule_report_mute') } })),
])
const chatHint = computed(() => {
  const chat = chats.value.find(c => c.id === form.chat_id)
  if (chat?.kind === 'zalo_oa') return t('ma_schedule_report_oa')
  return chats.value.length || chatsLoading.value ? t('ma_schedule_report_hint') : t('ma_schedule_report_none')
})
const costHint = computed(() => {
  const once = Number(form.budget_usd) || props.assistants.find(a => a.id === form.assistant_id)?.budget_usd || props.limits.budget_usd
  return t('ma_schedule_budget_hint', { usd: formatUSD(once), month: formatUSD(once * runsAMonth(form.when)) })
})
const ready = computed(() => !!form.assistant_id && !!form.goal.trim() && !!form.when.time && !saving.value
  && (form.when.repeat !== 'once' || !!form.when.date) && (form.when.repeat !== 'weekly' || !!form.when.weekdays?.length))

async function save() {
  if (!ready.value) return
  saving.value = true
  errors.value = {}
  error.value = ''
  // A single time that is over comes on again when it is moved.
  const old = props.schedule?.when
  const moved = props.schedule?.over && (form.when.repeat !== 'once' || old?.date !== form.when.date || old?.time !== form.when.time)
  const body = { ...form, budget_usd: Number(form.budget_usd) || 0, on: form.on || !!moved }
  try {
    if (form.id) await api.put(`${base()}/schedules/${encodeURIComponent(form.id)}`, body)
    else await api.post(`${base()}/schedules`, body)
    emit('saved')
    emit('update:modelValue', false)
  } catch (err) {
    const data = (err as { response?: { data?: { error?: string, field?: string, message?: string } } })?.response?.data
    if (data?.error === 'invalid_agent' && data.field) errors.value = { [data.field]: data.message || t('ma_schedule_failed') }
    error.value = data?.message || t('ma_schedule_failed')
    if (data?.error === 'schedule_changed') emit('stale')
  } finally {
    saving.value = false
  }
}

async function remove() {
  saving.value = true
  try {
    await api.delete(`${base()}/schedules/${encodeURIComponent(form.id)}`)
    emit('deleted')
    emit('update:modelValue', false)
  } catch {
    error.value = t('ma_schedule_delete_failed')
  } finally {
    saving.value = false
  }
}

function openLast() {
  emit('open', props.schedule!.last_task_id!)
  emit('update:modelValue', false)
}

defineExpose({ form, errors, error, ready, save, remove, chatItems, chatHint, costHint })
</script>

<style scoped>
.sd-body { display: flex; flex-direction: column; gap: 22px; padding-top: 20px !important; }
.sd-body > * { flex-shrink: 0; }
.sd-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px; }
.sd-hint { margin: 10px 0 0; font-size: .8rem; line-height: 1.5; color: var(--cqa-muted); }
.sd-last { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; font-size: .84rem; }
</style>
