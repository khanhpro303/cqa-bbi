<template>
  <div class="rec-review">
    <h3 class="text-subtitle-1 font-weight-bold mb-3">Xem lại trước khi lưu</h3>
    <div class="review-grid mb-4">
      <div class="review-label">Gửi từ</div>
      <div>{{ senderText }}</div>
      <div class="review-label">Khách nhận</div>
      <div>
        {{ config.recipients.length }} khách
        <span v-if="checked" class="text-medium-emphasis">
          · <span :class="readyCount === config.recipients.length ? 'text-success' : 'text-warning'">{{ readyCount }} gửi được ngay</span>
        </span>
      </div>
      <div class="review-label">File</div>
      <div>{{ monthsBackLabel(config.period.months_back) }}</div>
      <div class="review-label">Lời nhắn</div>
      <div>{{ messageModeLabel(config.message.mode) }}<span v-if="config.message.mode !== 'none' && config.message.include_summary">, kèm số liệu chính</span></div>
      <div class="review-label">Lịch gửi</div>
      <div>{{ describeRecSchedule(config.schedule) }}</div>
      <div class="review-label">Lượt tới</div>
      <div>
        <span v-if="nextRun">{{ formatRunAt(nextRun.at) }} (file tháng {{ nextRun.period }})</span>
        <span v-else class="text-medium-emphasis">—</span>
      </div>
    </div>

    <v-alert v-if="configError" type="error" variant="tonal" density="compact" class="mb-3">{{ configError }}</v-alert>
    <v-alert v-if="notReady.length" type="warning" variant="tonal" density="compact" class="mb-3">
      <div class="font-weight-medium mb-1">{{ notReady.length }} khách chưa gửi được lúc này (vẫn lưu, tới lượt sẽ kiểm tra lại):</div>
      <div v-for="c in notReady.slice(0, 8)" :key="c.key" class="text-body-2">- {{ c.code }}: {{ c.reason }}</div>
      <div v-if="notReady.length > 8" class="text-body-2">… và {{ notReady.length - 8 }} khách khác</div>
    </v-alert>
    <v-alert type="info" variant="tonal" density="compact" class="mb-6">
      Lưu xong chưa gửi gì cho khách. Ở trang tác vụ có nút <b>Kiểm tra (không gửi)</b> để xem trước khách nào có file,
      và <b>Gửi ngay</b> nếu muốn gửi lượt hôm nay. Mỗi khách chỉ nhận một lần trong một lượt gửi.
    </v-alert>

    <v-alert type="info" variant="tonal" density="compact" class="mb-4" icon="mdi-bell-outline">
      <b>Báo kết quả cho nhân viên (không bắt buộc):</b> thêm đầu ra bên dưới để nhận tóm tắt sau mỗi lượt gửi
      (đã gửi bao nhiêu khách, khách nào lỗi và vì sao). Bỏ trống nếu chỉ xem trên trang tác vụ.
    </v-alert>
    <StepOutput v-model:form="form" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import api from '../../api'
import StepOutput from '../JobWizard/StepOutput.vue'
import {
  describeRecSchedule, formatRunAt, messageModeLabel, monthsBackLabel, senderKindLabel,
  type RecConfig, type RecipientCheck, type RunPlan, type SenderOption,
} from '../../utils/reconciliation-send'

const props = defineProps<{ tenantId: string }>()
const config = defineModel<RecConfig>('config', { required: true })
const form = defineModel<Record<string, any>>('form', { required: true })

const checks = ref<RecipientCheck[]>([])
const checked = ref(false)
const configError = ref('')
const nextRun = ref<RunPlan | null>(null)
const senders = ref<SenderOption[]>([])

const senderText = computed(() => {
  const s = config.value.sender
  const match = senders.value.find(x => x.kind === s.kind && (x.channel_id || x.route_id) === (s.channel_id || s.route_id))
  return match ? `${senderKindLabel(s.kind)}: ${match.name}` : senderKindLabel(s.kind) || 'Chưa chọn'
})
const readyCount = computed(() => checks.value.filter(c => c.ok).length)
const notReady = computed(() => checks.value.filter(c => !c.ok))

async function check() {
  try {
    const base = `/tenants/${props.tenantId}/jobs/reconciliation-send`
    const [{ data }, setup] = await Promise.all([
      api.post(`${base}/check`, { config: config.value }),
      api.get(`${base}/setup`).catch(() => ({ data: { senders: [] } })),
    ])
    senders.value = setup.data.senders || []
    checks.value = data.recipients || []
    configError.value = data.config_error || data.sender_error || ''
    nextRun.value = (data.next_runs || [])[0] || null
    checked.value = true
  } catch {
    checked.value = false
  }
}

onMounted(check)
watch(() => config.value.recipients.length, check)
</script>

<style scoped>
.review-grid {
  display: grid;
  grid-template-columns: 140px 1fr;
  gap: 8px 16px;
  max-width: 720px;
  font-size: 0.925rem;
}
.review-label { color: rgba(var(--v-theme-on-surface), 0.6); }
</style>
