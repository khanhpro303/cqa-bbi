<template>
  <v-card variant="outlined" class="pa-4">
    <div class="d-flex align-center flex-wrap ga-2">
      <v-icon color="primary">mdi-file-chart-outline</v-icon>
      <div class="text-subtitle-1 font-weight-bold">Báo cáo vận hành hằng ngày</div>
      <v-spacer />
      <v-btn variant="tonal" size="small" prepend-icon="mdi-eye" :to="`/${tenantId}/ops-reports?job=${jobId}`">Xem các báo cáo</v-btn>
    </div>
    <div class="text-body-2 text-grey-darken-1 mt-2">
      Chạy theo lịch ở mục Lịch chạy. Muốn xem trước nội dung thì tạo bản xem trước (không gửi). "Tạo và gửi" gửi ngay tới các nơi nhận của công việc này.
    </div>
    <div v-if="canEdit" class="d-flex align-center flex-wrap ga-2 mt-3">
      <v-text-field v-model="date" type="date" label="Ngày báo cáo" density="compact" hide-details style="max-width: 200px" :max="today" />
      <v-btn color="primary" variant="outlined" size="small" :loading="busy === 'preview'" :disabled="!!busy" @click="run(false)">Tạo bản xem trước</v-btn>
      <v-btn color="primary" size="small" prepend-icon="mdi-send" :loading="busy === 'send'" :disabled="!!busy" @click="run(true)">Tạo và gửi</v-btn>
    </div>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3">{{ error }}</v-alert>
    <v-alert v-if="warning" type="warning" variant="tonal" density="compact" class="mt-3">{{ warning }}</v-alert>
  </v-card>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import api from '../../api'

const props = defineProps<{ jobId: string; tenantId: string; canEdit: boolean }>()
const emit = defineEmits<{ ran: [] }>()
const router = useRouter()

function localDate(offsetDays: number) {
  const d = new Date()
  d.setDate(d.getDate() + offsetDays)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
const today = localDate(0)
const date = ref(localDate(-1))
const busy = ref<'' | 'preview' | 'send'>('')
const error = ref('')
const warning = ref('')

async function run(send: boolean) {
  busy.value = send ? 'send' : 'preview'
  error.value = ''
  warning.value = ''
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/${props.jobId}/ops-report`, { date: date.value, send }, { timeout: 25 * 60 * 1000 })
    emit('ran')
    if (data.warning) {
      warning.value = data.warning
      return
    }
    router.push(`/${props.tenantId}/ops-reports?id=${data.report_id}`)
  } catch (e: any) {
    error.value = e?.response?.data?.error || 'Không tạo được báo cáo'
  } finally {
    busy.value = ''
  }
}
</script>
