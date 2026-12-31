<template>
  <div class="rec-file-message">
    <h3 class="text-subtitle-1 font-weight-bold mb-1">File gửi đi</h3>
    <p class="text-body-2 text-medium-emphasis mb-3">
      Hệ thống tự vào thư mục <b>"Đối soát &lt;mã KH&gt;"</b> trên Google Drive, lấy file đúng mã KH và đúng tháng (bản xuất mới nhất),
      chuyển sang PDF rồi gửi. Chọn tháng của file tính theo ngày gửi:
    </p>
    <v-select
      v-model="config.period.months_back"
      :items="monthItems"
      label="Tháng của file"
      variant="outlined"
      density="comfortable"
      style="max-width: 420px"
      data-testid="rec-months-back"
    />
    <div class="text-caption text-medium-emphasis mb-6" style="margin-top: -12px">
      Ví dụ: gửi ngày 01/12/2026 và chọn "Tháng trước ngày gửi" thì gửi file tháng 11/2026.
      Khách nào chưa có file tháng đó sẽ được bỏ qua và ghi lý do.
    </div>

    <h3 class="text-subtitle-1 font-weight-bold mb-1">Lời nhắn gửi kèm</h3>
    <v-radio-group v-model="config.message.mode" class="mt-0" hide-details>
      <v-radio value="template">
        <template #label>
          <div>
            <div class="font-weight-medium">Lời nhắn mẫu</div>
            <div class="text-caption text-medium-emphasis">Cùng một mẫu cho mọi khách, tự điền tên, mã KH, tháng. Sửa mẫu ở AI Engine.</div>
          </div>
        </template>
      </v-radio>
      <v-radio value="ai">
        <template #label>
          <div>
            <div class="font-weight-medium">AI soạn riêng cho từng khách</div>
            <div class="text-caption text-medium-emphasis">
              AI đọc hồ sơ khách ở trang Quản trị (cách xưng hô, các lần chat gần đây, khiếu nại đang mở) để viết lời nhắn hợp với khách.
              AI lỗi thì tự dùng lời nhắn mẫu.
            </div>
          </div>
        </template>
      </v-radio>
      <v-radio v-if="!isEmail" value="none">
        <template #label>
          <div>
            <div class="font-weight-medium">Chỉ gửi file</div>
            <div class="text-caption text-medium-emphasis">Không kèm lời nhắn.</div>
          </div>
        </template>
      </v-radio>
    </v-radio-group>

    <v-switch
      v-if="config.message.mode !== 'none'"
      v-model="config.message.include_summary"
      color="primary"
      class="mt-2"
      hide-details
      label="Kèm số liệu chính của file (ví dụ dư nợ cuối kỳ) vào lời nhắn"
    />

    <v-textarea
      v-if="config.message.mode === 'ai'"
      v-model="config.message.extra_instructions"
      label="Dặn thêm AI cho tác vụ này (không bắt buộc)"
      placeholder="Ví dụ: Nhắc khách thanh toán trước ngày 10. Không nhắc tới khuyến mãi."
      persistent-placeholder
      :counter="1000"
      :rules="[v => !v || v.length <= 1000 || 'Tối đa 1000 ký tự']"
      rows="3"
      auto-grow
      variant="outlined"
      class="mt-4"
      style="max-width: 720px"
    />

    <v-alert type="info" variant="tonal" density="compact" class="mt-2 mb-6" style="max-width: 720px">
      Prompt AI và lời nhắn mẫu sửa ở <b>AI Engine › Prompt cho các tác vụ AI › Gửi đối soát định kỳ cho khách</b>
      (Zalo và email có prompt riêng vì cách viết khác nhau). Model AI chọn ở <b>Agents AI › Model tác vụ</b>, nhóm "Đối soát".
    </v-alert>

    <h3 class="text-subtitle-1 font-weight-bold mb-1">Xem thử</h3>
    <p class="text-body-2 text-medium-emphasis mb-3">
      Xem khách sẽ nhận gì ở lượt gửi tới: file nào và lời nhắn ra sao. Không gửi gì cho khách.
      <template v-if="config.message.mode === 'ai'">Mỗi lần xem thử là một lần gọi AI.</template>
    </p>
    <div class="d-flex align-center flex-wrap ga-2 mb-3">
      <v-select
        v-model="previewIndex"
        :items="previewItems"
        label="Khách"
        variant="outlined"
        density="compact"
        hide-details
        :disabled="!config.recipients.length"
        style="max-width: 360px; min-width: 220px"
      />
      <v-btn color="primary" variant="tonal" prepend-icon="mdi-eye" :loading="previewing" :disabled="!config.recipients.length" @click="runPreview">
        Xem thử
      </v-btn>
      <BotWaiting v-if="previewing && config.message.mode === 'ai'" />
    </div>
    <v-alert v-if="previewError" type="error" variant="tonal" density="compact" style="max-width: 720px">{{ previewError }}</v-alert>
    <v-card v-if="preview" variant="outlined" class="pa-4" style="max-width: 720px" data-testid="rec-preview">
      <div class="text-caption text-medium-emphasis mb-2">
        Lượt gửi {{ preview.send_date }} · file tháng {{ preview.period }} · {{ preview.code }}<span v-if="preview.name"> · {{ preview.name }}</span>
      </div>
      <v-alert v-if="preview.blocked" type="warning" variant="tonal" density="compact" class="mb-2">Chưa gửi được: {{ preview.blocked }}</v-alert>
      <div class="d-flex align-center ga-2 mb-3">
        <v-icon :color="preview.filename ? 'red-darken-1' : 'grey'">mdi-file-pdf-box</v-icon>
        <span v-if="preview.filename" class="text-body-2">{{ preview.filename }}</span>
        <span v-else class="text-body-2 text-warning">{{ preview.file_problem }}</span>
      </div>
      <div v-if="preview.subject" class="text-body-2 mb-1"><b>Tiêu đề:</b> {{ preview.subject }}</div>
      <div v-if="preview.message" v-ascii-reveal="preview.source === 'ai' && preview.message" class="preview-message">{{ preview.message }}</div>
      <div v-else class="text-body-2 text-medium-emphasis">(Không kèm lời nhắn)</div>
      <div class="mt-2 d-flex align-center ga-2">
        <v-chip size="x-small" variant="tonal" :color="preview.source === 'ai' ? 'primary' : 'grey'">
          {{ preview.source === 'ai' ? 'AI soạn' : preview.source === 'none' ? 'Chỉ file' : 'Lời nhắn mẫu' }}
        </v-chip>
        <span v-if="preview.warning" class="text-caption text-warning">{{ preview.warning }}</span>
      </div>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BotWaiting from '../BotWaiting.vue'
import api from '../../api'
import { monthsBackLabel, type RecConfig } from '../../utils/reconciliation-send'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ tenantId: string }>()
const config = defineModel<RecConfig>('config', { required: true })

const isEmail = computed(() => config.value.sender.kind === 'email')
watch(isEmail, email => {
  if (email && config.value.message.mode === 'none') config.value.message.mode = 'template'
}, { immediate: true })

const monthItems = Array.from({ length: 13 }, (_, n) => ({ value: n, title: monthsBackLabel(n) }))

const previewIndex = ref(0)
const previewItems = computed(() => config.value.recipients.map((r, i) => ({
  value: i, title: `${r.code}${r.name ? ' · ' + r.name : ''}`,
})))
watch(() => config.value.recipients.length, n => { if (previewIndex.value >= n) previewIndex.value = 0 })

interface Preview {
  code: string; name: string; period: string; send_date: string; filename?: string; file_problem?: string
  subject?: string; message: string; source: string; warning?: string; blocked?: string
}
const preview = ref<Preview | null>(null)
const previewing = ref(false)
const previewError = ref('')

async function runPreview() {
  previewing.value = true
  previewError.value = ''
  preview.value = null
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/jobs/reconciliation-send/preview`, {
      config: config.value, index: previewIndex.value,
    })
    preview.value = data
  } catch (err: any) {
    previewError.value = err?.response?.data?.error || 'Không xem thử được.'
  } finally {
    previewing.value = false
  }
}
</script>

<style scoped>
.preview-message {
  white-space: pre-wrap;
  background: rgba(var(--v-theme-primary), 0.06);
  border-radius: 12px;
  padding: 12px 14px;
  font-size: 0.9rem;
  line-height: 1.5;
}
</style>
