<template>
  <div class="rec-schedule">
    <h3 class="text-subtitle-1 font-weight-bold mb-1">Khi nào gửi</h3>
    <p class="text-body-2 text-medium-emphasis mb-3">Giờ tính theo múi giờ của hệ thống<span v-if="timezone"> ({{ timezone }})</span>.</p>

    <v-btn-toggle v-model="config.schedule.repeat" mandatory color="primary" variant="outlined" divided density="comfortable" class="mb-4">
      <v-btn value="monthly" prepend-icon="mdi-calendar-month">Hằng tháng</v-btn>
      <v-btn value="weekly" prepend-icon="mdi-calendar-week">Hằng tuần</v-btn>
    </v-btn-toggle>

    <div class="d-flex flex-wrap ga-4 align-start">
      <v-select
        v-if="config.schedule.repeat === 'monthly'"
        v-model="config.schedule.month_day"
        :items="dayItems"
        label="Ngày gửi trong tháng"
        variant="outlined"
        density="comfortable"
        style="max-width: 240px; min-width: 200px"
        data-testid="rec-month-day"
      />
      <template v-else>
        <div>
          <div class="text-caption text-medium-emphasis mb-1">Gửi vào thứ</div>
          <v-chip-group v-model="config.schedule.weekdays" multiple column selected-class="text-primary" data-testid="rec-weekdays">
            <v-chip v-for="d in WEEKDAYS" :key="d.value" :value="d.value" variant="outlined" filter>{{ d.short }}</v-chip>
          </v-chip-group>
        </div>
        <v-select
          v-model="config.schedule.every_weeks"
          :items="everyItems"
          label="Lặp lại"
          variant="outlined"
          density="comfortable"
          style="max-width: 220px; min-width: 180px"
        />
      </template>
      <v-text-field
        v-model="config.schedule.time"
        type="time"
        label="Giờ gửi"
        variant="outlined"
        density="comfortable"
        style="max-width: 160px"
      />
      <v-text-field
        v-model="config.schedule.start_date"
        type="date"
        :label="needsStart ? 'Bắt đầu từ ngày (bắt buộc)' : 'Bắt đầu từ ngày (không bắt buộc)'"
        :hint="needsStart ? 'Tuần chứa ngày này là tuần gửi đầu tiên, rồi cứ cách tuần.' : 'Để trống là bắt đầu ngay.'"
        persistent-hint
        clearable
        variant="outlined"
        density="comfortable"
        style="max-width: 260px"
      />
    </div>

    <div class="text-caption text-medium-emphasis mt-1 mb-4">
      <template v-if="config.schedule.repeat === 'monthly'">Tháng nào ít ngày hơn thì chọn "Ngày cuối tháng" để không bị lỡ (chỉ có ngày 1–28 và ngày cuối tháng).</template>
      <template v-else>Ví dụ "mỗi cuối tuần": chọn T7, lặp lại mỗi tuần.</template>
    </div>

    <div class="text-subtitle-2 mb-2">Các lượt gửi sắp tới</div>
    <v-alert v-if="planError" type="warning" variant="tonal" density="compact" style="max-width: 560px">{{ planError }}</v-alert>
    <v-list v-else density="compact" class="next-runs" data-testid="rec-next-runs">
      <v-list-item v-for="run in plan" :key="run.at" prepend-icon="mdi-send-clock">
        <v-list-item-title>{{ formatRunAt(run.at) }}</v-list-item-title>
        <v-list-item-subtitle>gửi file tháng {{ run.period }}</v-list-item-subtitle>
      </v-list-item>
      <v-list-item v-if="!plan.length && !planning" class="text-medium-emphasis">Chưa có lượt nào.</v-list-item>
    </v-list>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'
import { WEEKDAYS, formatRunAt, type RecConfig, type RunPlan } from '../../utils/reconciliation-send'

const props = defineProps<{ tenantId: string; timezone?: string }>()
const config = defineModel<RecConfig>('config', { required: true })

const dayItems = [
  ...Array.from({ length: 28 }, (_, i) => ({ value: i + 1, title: `Ngày ${i + 1}` })),
  { value: 0, title: 'Ngày cuối tháng' },
]
const everyItems = [
  { value: 1, title: 'Mỗi tuần' },
  { value: 2, title: 'Cách 1 tuần (2 tuần/lần)' },
  { value: 3, title: '3 tuần một lần' },
  { value: 4, title: '4 tuần một lần' },
]
const needsStart = computed(() => config.value.schedule.repeat === 'weekly' && (config.value.schedule.every_weeks || 1) > 1)

const plan = ref<RunPlan[]>([])
const planError = ref('')
const planning = ref(false)

let timer: ReturnType<typeof setTimeout> | undefined
let seq = 0
async function loadPlan() {
  const mine = ++seq
  planning.value = true
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/reconciliation-send/schedule`, {
      schedule: { ...config.value.schedule, start_date: config.value.schedule.start_date || '' },
      period: config.value.period,
    })
    if (mine !== seq) return
    planError.value = data.error || ''
    plan.value = data.next_runs || []
  } catch {
    if (mine === seq) planError.value = 'Không tính được lịch gửi.'
  } finally {
    if (mine === seq) planning.value = false
  }
}

watch(() => [config.value.schedule, config.value.period.months_back], () => {
  clearTimeout(timer)
  timer = setTimeout(loadPlan, 300)
}, { deep: true, immediate: true })
</script>

<style scoped>
.next-runs { max-width: 560px; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); border-radius: 8px; }
</style>
