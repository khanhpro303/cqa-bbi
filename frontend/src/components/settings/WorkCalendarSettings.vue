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
    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-4" role="alert">
      <div class="d-flex align-center justify-space-between ga-3">
        <span>{{ loadError }}</span>
        <v-btn variant="text" size="small" :loading="loading" data-testid="work-calendar-retry" @click="load">
          {{ $t('retry') }}
        </v-btn>
      </div>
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

      <div class="text-subtitle-2 font-weight-medium mb-1">{{ $t('work_calendar_delivery_timing') }}</div>
      <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('work_calendar_delivery_timing_hint') }}</div>
      <div class="work-calendar-time-grid mb-5">
        <v-text-field
          v-model="deliveryDepartureTime"
          :label="$t('work_calendar_dt')"
          :hint="$t('work_calendar_time_vietnam_hint')"
          type="time"
          persistent-hint
          variant="outlined"
          :readonly="!canEdit"
          :disabled="saving"
          data-testid="work-calendar-dt"
        />
        <v-text-field
          v-model="workStartTime"
          :label="$t('work_calendar_ws')"
          :hint="$t('work_calendar_time_vietnam_hint')"
          type="time"
          persistent-hint
          variant="outlined"
          :readonly="!canEdit"
          :disabled="saving"
          data-testid="work-calendar-ws"
        />
        <v-text-field
          v-model="workEndTime"
          :label="$t('work_calendar_we')"
          :hint="$t('work_calendar_time_vietnam_hint')"
          type="time"
          persistent-hint
          variant="outlined"
          :readonly="!canEdit"
          :disabled="saving"
          data-testid="work-calendar-we"
        />
        <v-text-field
          v-model="deliveryLeadHours"
          :label="$t('work_calendar_lt_bbi')"
          :hint="$t('work_calendar_lt_bbi_hint')"
          type="number"
          min="0"
          step="any"
          persistent-hint
          variant="outlined"
          :readonly="!canEdit"
          :disabled="saving"
          data-testid="work-calendar-lt-bbi"
        />
      </div>

      <v-text-field
        v-model="holidaySheetURL"
        :label="$t('work_calendar_holiday_sheet_url')"
        :hint="$t('work_calendar_holiday_sheet_hint')"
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

      <v-textarea
        v-model="holidayDates"
        :label="$t('work_calendar_specific_holidays')"
        :hint="$t('work_calendar_holiday_hint')"
        placeholder="30/04/2027&#10;01/05/2027"
        rows="5"
        auto-grow
        persistent-hint
        variant="outlined"
        :readonly="!canEdit"
        :disabled="saving"
        class="mb-4"
        data-testid="work-calendar-holidays"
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
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface WorkCalendar {
  weekly_days_off: number[]
  holiday_dates: string[]
  holiday_sheet_url: string
  dt?: string
  ws?: string
  we?: string
  lt_bbi?: number | null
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
const holidayDates = ref('')
const holidaySheetURL = ref('')
const deliveryDepartureTime = ref('')
const workStartTime = ref('')
const workEndTime = ref('')
const deliveryLeadHours = ref<number | string>('')
const loading = ref(false)
const loaded = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')
const loadError = ref('')
let loadToken = 0

function apply(calendar: WorkCalendar) {
  const daysOff = new Set(calendar.weekly_days_off)
  workingDays.value = allDays.filter(day => !daysOff.has(day))
  holidayDates.value = calendar.holiday_dates.join('\n')
  holidaySheetURL.value = calendar.holiday_sheet_url ?? ''
  deliveryDepartureTime.value = calendar.dt ?? ''
  workStartTime.value = calendar.ws ?? ''
  workEndTime.value = calendar.we ?? ''
  deliveryLeadHours.value = calendar.lt_bbi ?? ''
}

async function load() {
  const tenant = props.tenantId
  const token = ++loadToken
  loading.value = true
  loaded.value = false
  loadError.value = ''
  error.value = ''
  saved.value = false
  try {
    const { data } = await api.get<WorkCalendar>(`/tenants/${tenant}/settings/work-calendar`)
    if (token === loadToken && tenant === props.tenantId) {
      apply(data)
      loaded.value = true
    }
  } catch {
    if (token === loadToken && tenant === props.tenantId) loadError.value = t('work_calendar_load_failed')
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
  const leadHoursText = String(deliveryLeadHours.value).trim()
  const leadHours = leadHoursText === '' ? null : Number(leadHoursText)
  if (leadHours !== null && !Number.isFinite(leadHours)) {
    error.value = t('work_calendar_invalid_lt_bbi')
    return
  }
  const calendar: WorkCalendar = {
    weekly_days_off: allDays.filter(day => !workingDays.value.includes(day)),
    holiday_sheet_url: holidaySheetURL.value.trim(),
    holiday_dates: holidayDates.value.split(/\r?\n/).map(date => date.trim()).filter(Boolean),
    dt: deliveryDepartureTime.value,
    ws: workStartTime.value,
    we: workEndTime.value,
    lt_bbi: leadHours,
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
  } catch (err: any) {
    if (tenant === props.tenantId) {
      const providerError = err?.response?.data?.error
      error.value = typeof providerError === 'string' && providerError ? providerError : t('work_calendar_save_failed')
    }
  } finally {
    saving.value = false
  }
}

watch(() => props.tenantId, load)
onMounted(load)

defineExpose({ workingDays, holidayDates, load, save })
</script>

<style scoped>
.work-calendar-day {
  min-width: 132px;
}

.work-calendar-time-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 220px), 1fr));
  gap: 12px;
}
</style>
