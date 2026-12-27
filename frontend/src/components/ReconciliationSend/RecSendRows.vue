<template>
  <div class="send-rows">
    <v-table density="compact">
      <thead>
        <tr>
          <th>Mã KH</th>
          <th>Nơi nhận</th>
          <th>Kết quả</th>
          <th>{{ check ? 'File tìm thấy / lý do' : 'File / lý do' }}</th>
          <th v-if="!check" class="text-right">Lời nhắn</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="loading"><td :colspan="check ? 4 : 5" class="text-medium-emphasis">Đang tải…</td></tr>
        <tr v-else-if="!rows.length"><td :colspan="check ? 4 : 5" class="text-medium-emphasis">Không có khách nào.</td></tr>
        <tr v-for="r in rows" v-else :key="r.id" data-testid="rec-send-row">
          <td>
            <div class="font-weight-medium">{{ r.customer_code }}</div>
            <div v-if="r.customer_name" class="text-caption text-medium-emphasis">{{ r.customer_name }}</div>
          </td>
          <td class="text-body-2">{{ r.destination || viaLabel(r.via) }}</td>
          <td>
            <v-chip size="small" variant="tonal" :color="status(r).color" :prepend-icon="status(r).icon">{{ status(r).label }}</v-chip>
            <div v-if="r.sent_at" class="text-caption text-medium-emphasis mt-1">{{ formatTime(r.sent_at) }}</div>
          </td>
          <td class="text-body-2 reason-cell">
            <div v-if="r.filename" class="d-flex align-center ga-1"><v-icon size="16" color="red-darken-1">mdi-file-pdf-box</v-icon><span class="text-truncate">{{ r.filename }}</span></div>
            <div v-if="r.reason" :class="r.status === 'sent' || r.status === 'ready' ? 'text-medium-emphasis' : 'text-warning'">{{ r.reason }}</div>
          </td>
          <td v-if="!check" class="text-right">
            <v-btn v-if="r.message" size="small" variant="text" :prepend-icon="r.message_source === 'ai' ? 'mdi-robot-outline' : 'mdi-message-text-outline'" @click="shown = r">
              Xem
            </v-btn>
            <span v-else class="text-medium-emphasis">—</span>
          </td>
        </tr>
      </tbody>
    </v-table>

    <v-dialog :model-value="!!shown" max-width="560" @update:model-value="v => { if (!v) shown = null }">
      <v-card v-if="shown">
        <v-card-title class="text-subtitle-1">Lời nhắn gửi {{ shown.customer_code }}</v-card-title>
        <v-card-text>
          <v-chip size="x-small" variant="tonal" class="mb-2" :color="shown.message_source === 'ai' ? 'primary' : 'grey'">
            {{ shown.message_source === 'ai' ? 'AI soạn' : 'Lời nhắn mẫu' }}
          </v-chip>
          <div v-ascii-reveal="shown.message_source === 'ai' && shown.message" class="message-box">{{ shown.message }}</div>
        </v-card-text>
        <v-card-actions><v-spacer /><v-btn variant="text" @click="shown = null">Đóng</v-btn></v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { vAsciiReveal } from '../../utils/asciiReveal'
import { ref } from 'vue'
import { SEND_STATUS, viaLabel } from '../../utils/reconciliation-send'

defineProps<{ rows: any[]; loading?: boolean; check?: boolean }>()
const shown = ref<any | null>(null)

function status(r: any) {
  return SEND_STATUS[r.status] || { label: r.status, color: 'grey', icon: 'mdi-circle-small' }
}
function formatTime(v?: string) {
  if (!v) return ''
  const d = new Date(v)
  return Number.isNaN(d.getTime()) ? v : d.toLocaleString('vi-VN', { hour12: false })
}
</script>

<style scoped>
.reason-cell { max-width: 420px; }
.message-box { white-space: pre-wrap; background: rgba(var(--v-theme-primary), 0.06); border-radius: 12px; padding: 12px 14px; line-height: 1.5; }
</style>
