<template>
  <v-dialog :model-value="modelValue" max-width="620" @update:model-value="emit('update:modelValue', $event)">
    <v-card class="cqa-dialog" data-testid="task-limits-dialog">
      <v-card-title class="d-flex align-center">
        <v-icon class="mr-2">mdi-shield-check-outline</v-icon>{{ $t('at_limits_title') }}
      </v-card-title>
      <v-card-text>
        <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('at_limits_intro') }}</div>
        <v-row dense>
          <v-col v-for="field in FIELDS" :key="field.key" cols="12" sm="6">
            <v-text-field
              v-model.number="form[field.key]"
              type="number"
              :min="0"
              :max="field.max"
              :step="field.step || 1"
              :prefix="field.key.endsWith('budget_usd') ? '$' : undefined"
              :label="$t(`at_limit_${field.key}`)"
              :hint="$t('at_limit_default', { value: view?.default[field.key] ?? '' })"
              persistent-hint
              variant="outlined"
              density="comfortable"
              :readonly="!canEdit"
              :data-testid="`task-limit-${field.key}`"
            />
          </v-col>
          <v-col cols="12">
            <v-select
              v-model="form.email_route_id"
              :items="emailItems"
              :label="$t('at_limit_email_route')"
              :hint="$t('at_limit_email_route_hint')"
              persistent-hint
              variant="outlined"
              density="comfortable"
              :readonly="!canEdit"
              :loading="routesLoading"
              data-testid="task-limit-email-route"
            />
          </v-col>
          <v-col cols="12">
            <v-switch
              v-model="noticesOn"
              :label="$t('at_limit_personal_notices')"
              :hint="$t('at_limit_personal_notices_hint')"
              persistent-hint
              color="primary"
              density="comfortable"
              :readonly="!canEdit"
              data-testid="task-limit-personal-notices"
            />
          </v-col>
          <v-col cols="12">
            <v-switch
              v-model="schedulesOn"
              :label="$t('at_limit_personal_schedules_on')"
              :hint="$t('at_limit_personal_schedules_hint')"
              persistent-hint
              color="primary"
              density="comfortable"
              :readonly="!canEdit"
              data-testid="task-limit-personal-schedules-on"
            />
          </v-col>
        </v-row>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3">{{ error }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-btn v-if="canEdit && view?.custom" variant="text" :disabled="saving" data-testid="task-limits-reset" @click="reset">{{ $t('at_limits_reset') }}</v-btn>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ $t(canEdit ? 'cancel' : 'at_close') }}</v-btn>
        <v-btn v-if="canEdit" color="primary" variant="flat" :loading="saving" data-testid="task-limits-save" @click="save">{{ $t('save') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { routeOptions, useNotificationRoutes } from '../../composables/useNotificationRoutes'
import type { TaskLimits, TaskLimitsView } from './types'

type NumberKey = Exclude<keyof TaskLimits, 'email_route_id' | 'personal_notices_off' | 'personal_schedules_off'>
const FIELDS: { key: NumberKey, max: number, step?: number }[] = [
  { key: 'max_depth', max: 5 },
  { key: 'max_children', max: 20 },
  { key: 'max_tree', max: 100 },
  { key: 'max_runs', max: 50 },
  { key: 'run_tool_calls', max: 60 },
  { key: 'human_wait_hours', max: 336 },
  { key: 'budget_usd', max: 100, step: 0.5 },
  { key: 'personal_agents', max: 20 },
  { key: 'personal_open', max: 20 },
  { key: 'personal_budget_usd', max: 100, step: 0.5 },
  { key: 'personal_schedules', max: 20 },
]
// All zero: the server's defaults.
const EMPTY: TaskLimits = {
  max_depth: 0, max_children: 0, max_tree: 0, max_runs: 0, run_tool_calls: 0, human_wait_hours: 0, budget_usd: 0,
  personal_agents: 0, personal_open: 0, personal_budget_usd: 0, personal_notices_off: false, personal_schedules: 0, personal_schedules_off: false, email_route_id: '',
}

const props = defineProps<{ modelValue: boolean, tenantId: string, view: TaskLimitsView | null, canEdit: boolean }>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'saved', view: TaskLimitsView): void
}>()
const { t } = useI18n()
const { routes, loading: routesLoading } = useNotificationRoutes(computed(() => props.tenantId))

const form = reactive<TaskLimits>({ ...EMPTY })
const saving = ref(false)
const error = ref('')

const noticesOn = computed({
  get: () => !form.personal_notices_off,
  set: (on: boolean) => { form.personal_notices_off = !on },
})
const schedulesOn = computed({
  get: () => !form.personal_schedules_off,
  set: (on: boolean) => { form.personal_schedules_off = !on },
})

const emailItems = computed(() => [
  { title: t('at_limit_email_route_auto'), value: '', props: { disabled: false } },
  ...routeOptions(routes.value.filter(route => route.provider !== 'telegram'), form.email_route_id),
])

watch(() => [props.modelValue, props.view] as const, ([open, view]) => {
  if (!open || !view) return
  Object.assign(form, { ...view.limits, email_route_id: view.limits.email_route_id || '', personal_notices_off: !!view.limits.personal_notices_off,
    personal_schedules_off: !!view.limits.personal_schedules_off })
  error.value = ''
}, { immediate: true })

async function put(body: TaskLimits) {
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<TaskLimitsView>(`/tenants/${props.tenantId}/agent-tasks/limits`, body)
    emit('saved', data)
    emit('update:modelValue', false)
  } catch {
    error.value = t('at_limits_failed')
  } finally {
    saving.value = false
  }
}

function save() {
  const body = { ...form } as TaskLimits
  for (const field of FIELDS) body[field.key] = Number(body[field.key]) || 0
  void put(body)
}

function reset() {
  void put({ ...EMPTY })
}
</script>
