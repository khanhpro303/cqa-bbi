<template>
  <v-card class="pa-4 pa-sm-6" data-testid="work-calendar-settings">
    <div class="d-flex align-center ga-2 text-subtitle-1 font-weight-bold mb-1">
      <v-icon size="20" color="primary">mdi-calendar-week</v-icon>
      <span>{{ $t('work_calendar_title') }}</span>
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('work_calendar_intro') }}</div>

    <v-alert v-if="!canEdit" type="info" variant="tonal" density="compact" class="mb-4">
      {{ $t('work_calendar_read_only') }}
    </v-alert>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4" role="alert">
      {{ error }}
    </v-alert>
    <v-alert v-if="saved" type="success" variant="tonal" density="compact" class="mb-4">
      {{ $t('work_calendar_saved') }}
    </v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-4" />

    <template v-else-if="loaded">
      <div class="text-subtitle-2 font-weight-medium mb-2">{{ $t('work_calendar_working_days') }}</div>
      <div class="d-flex flex-wrap ga-2 mb-5" data-testid="work-calendar-weekdays">
        <v-checkbox
          v-for="day in weekdays"
          :key="day.value"
          v-model="workingDays"
          :value="day.value"
          :label="$t(day.label)"
          :disabled="!canEdit || saving"
          density="compact"
          hide-details
          class="work-calendar-day"
          :data-testid="`work-calendar-day-${day.value}`"
        />
      </div>

      <v-text-field
        v-model="holidaySheetURL"
        :label="$t('work_calendar_holiday_sheet_url')"
        :hint="$t('work_calendar_holiday_hint')"
        type="url"
        placeholder="https://docs.google.com/spreadsheets/d/e/…/pub"
        autocomplete="off"
        persistent-hint
        variant="outlined"
        :readonly="!canEdit"
        :disabled="saving"
        class="mb-4"
        data-testid="work-calendar-holiday-sheet"
      />

      <v-btn
        v-if="canEdit"
        color="primary"
        prepend-icon="mdi-content-save"
        :loading="saving"
        data-testid="work-calendar-save"
        @click="save"
      >{{ $t('save_settings') }}</v-btn>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface WorkCalendar {
  weekly_days_off: number[]
  holiday_sheet_url: string
}

const props = defineProps<{ tenantId: string, canEdit: boolean }>()
const { t } = useI18n()
const allDays = [0, 1, 2, 3, 4, 5, 6]
const weekdays = [
  { value: 1, label: 'weekday_monday' },
  { value: 2, label: 'weekday_tuesday' },
  { value: 3, label: 'weekday_wednesday' },
  { value: 4, label: 'weekday_thursday' },
  { value: 5, label: 'weekday_friday' },
  { value: 6, label: 'weekday_saturday' },
  { value: 0, label: 'weekday_sunday' },
]

const workingDays = ref<number[]>([1, 2, 3, 4, 5, 6])
const holidaySheetURL = ref('')
const loaded = ref(false)
const loading = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')
let loadToken = 0

function apply(calendar: WorkCalendar) {
  const daysOff = new Set(calendar.weekly_days_off)
  workingDays.value = allDays.filter(day => !daysOff.has(day))
  holidaySheetURL.value = calendar.holiday_sheet_url ?? ''
  loaded.value = true
}

async function load() {
  const tenant = props.tenantId
  const token = ++loadToken
  loading.value = true
  loaded.value = false
  error.value = ''
  saved.value = false
  try {
    const { data } = await api.get<WorkCalendar>(`/tenants/${tenant}/settings/work-calendar`)
    if (token === loadToken && tenant === props.tenantId) apply(data)
  } catch {
    if (token === loadToken && tenant === props.tenantId) error.value = t('work_calendar_load_failed')
  } finally {
    if (token === loadToken) loading.value = false
  }
}

async function save() {
  if (!props.canEdit || !loaded.value || saving.value) return
  if (workingDays.value.length === 0) {
    error.value = t('work_calendar_need_workday')
    return
  }
  const calendar: WorkCalendar = {
    weekly_days_off: allDays.filter(day => !workingDays.value.includes(day)),
    holiday_sheet_url: holidaySheetURL.value.trim(),
  }
  const tenant = props.tenantId
  saving.value = true
  error.value = ''
  saved.value = false
  try {
    const { data } = await api.put<WorkCalendar>(`/tenants/${tenant}/settings/work-calendar`, calendar)
    if (tenant !== props.tenantId) return
    apply(data)
    saved.value = true
  } catch (err) {
    if (tenant !== props.tenantId) return
    const detail = isAxiosError<{ error?: string }>(err) ? err.response?.data?.error : undefined
    error.value = detail || t('work_calendar_save_failed')
  } finally {
    saving.value = false
  }
}

watch(() => props.tenantId, load)
onMounted(load)

defineExpose({ workingDays, holidaySheetURL, load, save })
</script>

<style scoped>
.work-calendar-day {
  min-width: 132px;
}
</style>
