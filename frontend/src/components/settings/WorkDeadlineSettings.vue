<template>
  <v-card class="pa-4 pa-sm-6 mt-4" data-testid="work-deadline-settings">
    <div class="d-flex align-center ga-2 text-subtitle-1 font-weight-bold mb-1">
      <v-icon size="20" color="primary">mdi-clock-check-outline</v-icon>
      <span>{{ $t('work_deadline_title') }}</span>
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('work_deadline_intro') }}</div>

    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-4" role="alert">
      <div class="d-flex align-center justify-space-between ga-3">
        <span>{{ $t('work_deadline_load_failed') }}</span>
        <v-btn variant="text" size="small" :loading="loading" data-testid="work-deadline-retry" @click="load">{{ $t('retry') }}</v-btn>
      </div>
    </v-alert>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4" role="alert">{{ error }}</v-alert>
    <v-alert v-if="saved" type="success" variant="tonal" density="compact" class="mb-4">{{ $t('work_deadline_saved') }}</v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-4" />

    <template v-else-if="loaded">
      <div v-for="level in levels" :key="level.key" class="work-deadline-level" :data-testid="`work-deadline-${level.key}`">
        <div>
          <div class="text-body-2 font-weight-medium">{{ $t(`work_deadline_${level.key}`) }}</div>
          <div class="text-caption text-medium-emphasis">{{ $t(`work_deadline_${level.key}_hint`) }}</div>
        </div>
        <div class="work-deadline-fields">
          <v-text-field
            v-for="field in level.fields"
            :key="field.key"
            v-model="form[field.key]"
            :type="field.max ? 'number' : 'time'"
            :min="field.max ? 1 : undefined"
            :max="field.max || undefined"
            :label="$t(`work_deadline_f_${field.key}`)"
            :readonly="!canEdit"
            :disabled="saving"
            density="compact"
            variant="outlined"
            hide-details
            :data-testid="`work-deadline-f-${field.key}`"
          />
          <div v-if="!level.fields.length" class="text-body-2 text-medium-emphasis">{{ $t('work_deadline_no_due') }}</div>
        </div>
      </div>
      <v-btn v-if="canEdit" color="primary" prepend-icon="mdi-content-save" class="mt-4" :loading="saving" data-testid="work-deadline-save" @click="save">
        {{ $t('save_settings') }}
      </v-btn>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import api from '../../api'

// How long each level of backend workdeadline.Settings gives.
type Field = 'urgent_hours' | 'same_day_cutoff' | 'next_day_time' | 'normal_days' | 'long_days'
type Settings = { urgent_hours: number; same_day_cutoff: string; next_day_time: string; normal_days: number; long_days: number }

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const { t } = useI18n()
/** max marks a number; the others are times of day. */
const levels: { key: string; fields: { key: Field; max?: number }[] }[] = [
  { key: 'urgent', fields: [{ key: 'urgent_hours', max: 40 }] },
  { key: 'same_day', fields: [{ key: 'same_day_cutoff' }, { key: 'next_day_time' }] },
  { key: 'normal', fields: [{ key: 'normal_days', max: 30 }] },
  { key: 'long', fields: [{ key: 'long_days', max: 90 }] },
  { key: 'none', fields: [] },
]
const form = reactive<Record<Field, string | number>>({ urgent_hours: '', same_day_cutoff: '', next_day_time: '', normal_days: '', long_days: '' })
const loading = ref(false), loaded = ref(false), loadError = ref(false)
const saving = ref(false), saved = ref(false), error = ref('')
let loadToken = 0

async function load() {
  const token = ++loadToken
  loading.value = true
  loaded.value = loadError.value = saved.value = false
  error.value = ''
  try {
    const { data } = await api.get<Settings>(`/tenants/${props.tenantId}/settings/work-deadlines`)
    if (token !== loadToken) return
    Object.assign(form, data)
    loaded.value = true
  } catch {
    if (token === loadToken) loadError.value = true
  } finally {
    if (token === loadToken) loading.value = false
  }
}

async function save() {
  if (!props.canEdit || !loaded.value || saving.value) return
  error.value = ''
  saved.value = false
  for (const { key, max } of levels.flatMap(level => level.fields)) {
    const n = Number(form[key])
    if (max ? !Number.isInteger(n) || n < 1 || n > max : !form[key]) {
      error.value = t(max ? 'work_deadline_invalid_number' : 'work_deadline_invalid_time', { field: t(`work_deadline_f_${key}`), max: max ?? 0 })
      return
    }
  }
  const token = loadToken
  saving.value = true
  try {
    const { data } = await api.put<Settings>(`/tenants/${props.tenantId}/settings/work-deadlines`, {
      urgent_hours: Number(form.urgent_hours), same_day_cutoff: form.same_day_cutoff, next_day_time: form.next_day_time,
      normal_days: Number(form.normal_days), long_days: Number(form.long_days),
    })
    if (token !== loadToken) return
    Object.assign(form, data)
    saved.value = true
  } catch (failure) {
    if (token !== loadToken) return
    const message = isAxiosError(failure) ? failure.response?.data?.error : undefined
    error.value = typeof message === 'string' && message ? message : t('work_deadline_save_failed')
  } finally {
    saving.value = false
  }
}

watch(() => props.tenantId, load)
onMounted(load)
</script>

<style scoped>
.work-deadline-level {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 320px);
  align-items: center;
  gap: 8px 24px;
  padding-block: 12px;
  border-block-end: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.work-deadline-fields { display: flex; gap: 8px; }
.work-deadline-fields > * { flex: 1 1 0; min-inline-size: 0; }
@media (max-width: 700px) { .work-deadline-level { grid-template-columns: minmax(0, 1fr); } }
</style>
