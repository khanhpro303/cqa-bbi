<template>
  <div>
    <div class="text-body-2 text-grey-darken-1 mb-4">
      {{ $t('jobs_step_type_intro') }}
    </div>
    <v-text-field
      v-model="form.name"
      :label="$t('job_name')"
      :placeholder="namePlaceholder"
      persistent-placeholder
      :rules="[v => !!v || $t('validation_required'), v => (v && v.length >= 2) || $t('validation_min_chars', { min: 2 })]"
      class="mb-3"
    />
    <v-textarea v-model="form.description" :label="$t('job_description')" rows="2" class="mb-4" />

    <div class="text-subtitle-2 mb-2">{{ $t('jobs_job_type_label') }}</div>
    <p v-if="editing && form.job_type === CUSTOMER_DEBT_REPORT" class="text-body-2">{{ $t('debt_job_title') }}</p>
    <p v-else-if="editing && form.job_type === SEPAY_TRANSFER_NOTIFY" class="text-body-2">Báo tiền chuyển khoản (SePay)</p>
    <v-radio-group v-else v-model="form.job_type" class="mt-0">
      <v-radio value="qc_analysis">
        <template #label>
          <div>
            <div class="font-weight-medium">{{ $t('jobs_type_qc_title') }}</div>
            <div class="text-caption text-grey">{{ $t('jobs_type_qc_caption') }}</div>
          </div>
        </template>
      </v-radio>
      <v-radio value="classification">
        <template #label>
          <div>
            <div class="font-weight-medium">{{ $t('jobs_type_classification_title') }}</div>
            <div class="text-caption text-grey">{{ $t('jobs_type_classification_caption') }}</div>
          </div>
        </template>
      </v-radio>
      <v-radio value="chatbot_toggle">
        <template #label>
          <div>
            <div class="font-weight-medium">{{ $t('jobs_type_chatbot_toggle_title') }}</div>
            <div class="text-caption text-grey">{{ $t('jobs_type_chatbot_toggle_caption') }}</div>
          </div>
        </template>
      </v-radio>
      <v-radio value="erp_product_cache">
        <template #label>
          <div>
            <div class="font-weight-medium">{{ $t('jobs_type_erp_product_cache_title') }}</div>
            <div class="text-caption text-grey">{{ $t('jobs_type_erp_product_cache_caption') }}</div>
          </div>
        </template>
      </v-radio>
      <v-radio v-if="authStore.canView('messages')" value="ops_daily_report">
        <template #label>
          <div>
            <div class="font-weight-medium">Báo cáo vận hành hằng ngày</div>
            <div class="text-caption text-grey">Gửi trưởng phòng Sale/CS: tóm tắt từng nhóm khách Zalo (vấn đề, khiếu nại, đơn đã xác nhận) và chart Messenger theo tiềm năng, chất lượng CSKH.</div>
          </div>
        </template>
      </v-radio>
      <v-radio v-if="authStore.canEdit('crm')" value="reconciliation_send">
        <template #label>
          <div>
            <div class="font-weight-medium">Gửi đối soát định kỳ cho khách</div>
            <div class="text-caption text-grey">Theo lịch (ví dụ ngày 1 hằng tháng), tự lấy file đối soát đúng mã KH và đúng tháng trên Drive rồi gửi cho khách qua Zalo cá nhân, Zalo OA hoặc email, kèm lời nhắn mẫu hoặc AI soạn riêng.</div>
          </div>
        </template>
      </v-radio>
      <v-radio v-if="!editing" :value="SEPAY_TRANSFER_NOTIFY">
        <template #label>
          <div>
            <div class="font-weight-medium">Báo tiền chuyển khoản (SePay)</div>
            <div class="text-caption text-grey">Ngay khi khách chuyển tiền vào tài khoản ngân hàng của công ty, bot tự gửi tin vào nhóm Zalo (hoặc Telegram, email): số tiền, tài khoản, nội dung chuyển khoản. Thay cho việc kế toán tổng hợp tay.</div>
          </div>
        </template>
      </v-radio>
      <v-radio v-if="!editing && authStore.canView('crm')" :value="CUSTOMER_DEBT_REPORT">
        <template #label>
          <div>
            <div class="font-weight-medium">{{ $t('debt_job_title') }}</div>
            <div class="text-caption text-grey">{{ $t('debt_job_caption') }}</div>
          </div>
        </template>
      </v-radio>
      <v-radio value="erp_customer_cache">
        <template #label>
          <div>
            <div class="font-weight-medium">{{ $t('jobs_type_erp_customer_cache_title') }}</div>
            <div class="text-caption text-grey">{{ $t('jobs_type_erp_customer_cache_caption') }}</div>
          </div>
        </template>
      </v-radio>
    </v-radio-group>
  </div>
</template>

<script setup lang="ts">
import { useAuthStore } from '../../stores/auth'
import { CUSTOMER_DEBT_REPORT } from '../../utils/customer-debt'
import { SEPAY_TRANSFER_NOTIFY } from '../../utils/sepay-notify'

const authStore = useAuthStore()
defineProps<{ namePlaceholder?: string; editing?: boolean }>()
const form = defineModel<Record<string, any>>('form', { required: true })
</script>

<style scoped>
/* Each job type is its own block: room around it and a rule between, so a
   description never reads as the start of the next option. */
:deep(.v-radio) { padding-block: 10px; }
:deep(.v-radio + .v-radio) { border-top: 1px solid var(--cqa-line, rgba(0, 0, 0, 0.08)); }
:deep(.v-radio .v-label) { opacity: 1; align-items: flex-start; }
</style>
