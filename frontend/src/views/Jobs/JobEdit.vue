<template>
  <div>
    <div class="d-flex align-center mb-6">
      <v-btn icon="mdi-arrow-left" variant="text" :to="`/${tenantId}/jobs/${jobId}`" />
      <h1 class="text-h5 font-weight-bold ml-2">{{ $t('edit_job') }}</h1>
    </div>

    <div v-if="loading" class="text-center py-8">
      <v-progress-circular indeterminate />
    </div>

    <template v-else-if="form">
      <v-expansion-panels v-model="openPanels" multiple>
        <!-- Basic Info -->
        <v-expansion-panel value="info">
          <v-expansion-panel-title>
            <v-icon start size="small">mdi-information</v-icon>
            {{ $t('job_info') }}
          </v-expansion-panel-title>
          <v-expansion-panel-text>
            <StepType v-model:form="form" editing />
          </v-expansion-panel-text>
        </v-expansion-panel>

        <template v-if="isCustomerDebt">
          <v-expansion-panel value="debt_config">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-invoice-text-outline</v-icon>
              {{ $t('debt_config_title') }}
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <CustomerDebtConfigFields v-model="form.debt_config" />
            </v-expansion-panel-text>
          </v-expansion-panel>
          <v-expansion-panel value="schedule">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-clock</v-icon>
              {{ $t('debt_refresh_schedule') }}
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <CustomerDebtSchedule v-model:schedule-type="form.schedule_type" v-model:schedule-cron="form.schedule_cron" />
            </v-expansion-panel-text>
          </v-expansion-panel>
        </template>

        <template v-else-if="isSePay">
          <v-expansion-panel value="sepay_config">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-bank-transfer</v-icon>
              Báo giao dịch nào
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <SePayNotifyConfig v-model:config="form.sepay_config" :tenant-id="tenantId" />
            </v-expansion-panel-text>
          </v-expansion-panel>
          <v-expansion-panel value="output">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-send</v-icon>
              Gửi vào đâu
              <v-chip size="x-small" variant="tonal" class="ml-2">{{ outputCount }}</v-chip>
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <StepOutput v-model:form="form" event-mode />
            </v-expansion-panel-text>
          </v-expansion-panel>
        </template>

        <template v-else-if="isRecSend">
          <v-expansion-panel value="rec_recipients">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-account-multiple</v-icon>
              Gửi từ đâu, cho ai
              <v-chip size="x-small" variant="tonal" class="ml-2">{{ form.rec_config.recipients.length }} khách</v-chip>
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <RecSendRecipients v-model:config="form.rec_config" :tenant-id="tenantId" />
            </v-expansion-panel-text>
          </v-expansion-panel>
          <v-expansion-panel value="rec_message">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-file-pdf-box</v-icon>
              File và lời nhắn
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <RecSendFileMessage v-model:config="form.rec_config" :tenant-id="tenantId" />
            </v-expansion-panel-text>
          </v-expansion-panel>
          <v-expansion-panel value="rec_schedule">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-calendar-clock</v-icon>
              Lịch gửi
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <RecSendSchedule v-model:config="form.rec_config" :tenant-id="tenantId" />
            </v-expansion-panel-text>
          </v-expansion-panel>
          <v-expansion-panel value="output">
            <v-expansion-panel-title>
              <v-icon start size="small">mdi-send</v-icon>
              Báo kết quả cho nhân viên (không bắt buộc)
              <v-chip size="x-small" variant="tonal" class="ml-2">{{ outputCount }}</v-chip>
            </v-expansion-panel-title>
            <v-expansion-panel-text>
              <StepOutput v-model:form="form" />
            </v-expansion-panel-text>
          </v-expansion-panel>
        </template>

        <template v-else>
        <!-- Input Channels -->
        <v-expansion-panel value="input" v-if="form.job_type !== 'chatbot_toggle' && form.job_type !== 'erp_product_cache' && form.job_type !== 'erp_customer_cache'">
          <v-expansion-panel-title>
            <v-icon start size="small">mdi-chat</v-icon>
            {{ $t('job_wizard_step_input') }}
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ form.input_channel_ids?.length || 0 }}</v-chip>
          </v-expansion-panel-title>
          <v-expansion-panel-text>
            <StepInput v-model:form="form" />
          </v-expansion-panel-text>
        </v-expansion-panel>

        <!-- Chatbot target channels -->
        <v-expansion-panel value="channels" v-if="form.job_type === 'chatbot_toggle'">
          <v-expansion-panel-title>
            <v-icon start size="small">mdi-chat</v-icon>
            {{ $t('jobs_chatbot_toggle_select_channels') }}
          </v-expansion-panel-title>
          <v-expansion-panel-text>
            <StepChatbotChannels v-model:form="form" />
          </v-expansion-panel-text>
        </v-expansion-panel>

        <!-- Rules -->
        <v-expansion-panel value="rules" v-if="form.job_type !== 'erp_product_cache' && form.job_type !== 'erp_customer_cache'">
          <v-expansion-panel-title>
            <v-icon start size="small">mdi-robot</v-icon>
            {{ $t('job_wizard_step_rules') }}
          </v-expansion-panel-title>
          <v-expansion-panel-text>
            <StepOpsReport v-if="form.job_type === 'ops_daily_report'" v-model:form="form" />
            <StepRules v-else v-model:form="form" />
          </v-expansion-panel-text>
        </v-expansion-panel>

        <!-- Output -->
        <v-expansion-panel value="output" v-if="form.job_type !== 'chatbot_toggle' && form.job_type !== 'erp_product_cache' && form.job_type !== 'erp_customer_cache'">
          <v-expansion-panel-title>
            <v-icon start size="small">mdi-send</v-icon>
            {{ $t('job_wizard_step_output') }}
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ outputCount }}</v-chip>
          </v-expansion-panel-title>
          <v-expansion-panel-text>
            <StepOutput v-model:form="form" />
          </v-expansion-panel-text>
        </v-expansion-panel>

        <!-- Schedule -->
        <v-expansion-panel value="schedule">
          <v-expansion-panel-title>
            <v-icon start size="small">mdi-clock</v-icon>
            {{ $t('job_wizard_step_schedule') }}
          </v-expansion-panel-title>
          <v-expansion-panel-text>
            <StepOutputSchedule v-model:form="form" />
          </v-expansion-panel-text>
        </v-expansion-panel>
        </template>
      </v-expansion-panels>

      <v-alert v-if="sepayProblem" type="error" variant="tonal" density="compact" class="mt-4">{{ sepayProblem }}</v-alert>
      <v-alert v-if="debtProblem" type="error" variant="tonal" density="compact" class="mt-4">{{ $t(debtProblem) }}</v-alert>
      <v-alert v-if="saveError" type="error" variant="tonal" density="compact" class="mt-4">{{ saveError }}</v-alert>

      <div class="d-flex justify-end mt-6 cqa-sticky-actions">
        <v-btn variant="text" :to="`/${tenantId}/jobs/${jobId}`" class="mr-2">
          {{ $t('cancel') }}
        </v-btn>
        <v-btn color="primary" :loading="saving" :disabled="(form.job_type === 'chatbot_toggle' && !form.input_channel_ids?.length) || form.outputs_validated === false || !!debtProblem || (isRecSend && !!recProblem) || !!sepayProblem" @click="saveJob">
          <v-icon start>mdi-content-save</v-icon>
          {{ $t('save_job') }}
        </v-btn>
      </div>

      <v-snackbar v-model="showSuccess" color="success" :timeout="2000">
        {{ $t('job_updated') }}
      </v-snackbar>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useJobStore } from '../../stores/jobs'
import StepType from '../../components/JobWizard/StepType.vue'
import StepInput from '../../components/JobWizard/StepInput.vue'
import StepChatbotChannels from '../../components/JobWizard/StepChatbotChannels.vue'
import StepRules from '../../components/JobWizard/StepRules.vue'
import StepOpsReport from '../../components/JobWizard/StepOpsReport.vue'
import StepOutput from '../../components/JobWizard/StepOutput.vue'
import StepOutputSchedule from '../../components/JobWizard/StepOutputSchedule.vue'
import RecSendRecipients from '../../components/ReconciliationSend/RecSendRecipients.vue'
import RecSendFileMessage from '../../components/ReconciliationSend/RecSendFileMessage.vue'
import RecSendSchedule from '../../components/ReconciliationSend/RecSendSchedule.vue'
import SePayNotifyConfig from '../../components/SePayNotify/SePayNotifyConfig.vue'
import { SEPAY_TRANSFER_NOTIFY, parseSePayConfig, sepayConfigProblem } from '../../utils/sepay-notify'
import CustomerDebtConfigFields from '../../components/CustomerDebt/CustomerDebtConfigFields.vue'
import CustomerDebtSchedule from '../../components/CustomerDebt/CustomerDebtSchedule.vue'
import { CUSTOMER_DEBT_REPORT, customerDebtConfigProblem, parseCustomerDebtConfig } from '../../utils/customer-debt'
import { RECONCILIATION_SEND_JOB, parseRecConfig, recConfigProblem, recScheduleProblem } from '../../utils/reconciliation-send'

const route = useRoute()
const router = useRouter()
const jobStore = useJobStore()

const tenantId = computed(() => route.params.tenantId as string)
const jobId = computed(() => route.params.jobId as string)

const loading = ref(true)
const saving = ref(false)
const showSuccess = ref(false)
const saveError = ref('')
const openPanels = ref(['info'])

const isCustomerDebt = computed(() => form.value.job_type === CUSTOMER_DEBT_REPORT)
const debtProblem = computed(() => {
  if (!isCustomerDebt.value) return ''
  return customerDebtConfigProblem(form.value.debt_config)
    || (form.value.schedule_type === 'cron' && !form.value.schedule_cron.trim() ? 'debt_validation_schedule' : '')
})
const isRecSend = computed(() => form.value.job_type === RECONCILIATION_SEND_JOB)
const isSePay = computed(() => form.value.job_type === SEPAY_TRANSFER_NOTIFY)
const sepayProblem = computed(() => {
  if (!isSePay.value) return ''
  return sepayConfigProblem(form.value.sepay_config) || (outputCount.value === 0 ? 'Thêm ít nhất một nơi nhận tin' : '')
})
const recProblem = computed(() => (isRecSend.value ? (recConfigProblem(form.value.rec_config) || recScheduleProblem(form.value.rec_config.schedule)) : ''))

const form = ref<Record<string, any>>({
  name: '',
  description: '',
  job_type: 'qc_analysis',
  input_channel_ids: [] as string[],
  rules_content: '',
  rules_config: '[]',
  skip_conditions: '',
  ai_provider: 'claude',
  ai_model: '',
  outputs: '[]',
  output_schedule: 'instant',
  output_cron: '',
  output_at: '',
  schedule_type: 'cron',
  schedule_cron: '0 7 * * *',
})

const outputCount = computed(() => {
  try {
    return JSON.parse(form.value.outputs || '[]').length
  } catch { return 0 }
})

onMounted(async () => {
  try {
    const job = await jobStore.fetchJob(tenantId.value, jobId.value)
    if (job.job_type === 'messenger_product_groups') {
      await router.replace(`/${tenantId.value}/jobs/${jobId.value}`)
      return
    }
    // Map job data to form
    form.value = {
      name: job.name || '',
      description: job.description || '',
      job_type: job.job_type || 'qc_analysis',
      input_channel_ids: JSON.parse(job.input_channel_ids || '[]'),
      rules_content: job.rules_content || '',
      rules_config: job.rules_config || '[]',
      skip_conditions: job.skip_conditions || '',
      ai_provider: job.ai_provider || 'claude',
      ai_model: job.ai_model || '',
      outputs: job.outputs || '[]',
      notify_on_error: job.notify_on_error !== false,
      output_schedule: job.output_schedule || 'instant',
      output_cron: job.output_cron || '',
      output_at: job.output_at || '',
      schedule_type: job.schedule_type || 'cron',
      schedule_cron: job.schedule_cron || '0 7 * * *',
      rec_config: parseRecConfig(job.job_type === RECONCILIATION_SEND_JOB ? job.rules_config : '{}'),
      debt_config: parseCustomerDebtConfig(job.job_type === CUSTOMER_DEBT_REPORT ? job.rules_config : '{}'),
      sepay_config: parseSePayConfig(job.job_type === SEPAY_TRANSFER_NOTIFY ? job.rules_config : '{}'),
    }
    if (job.job_type === 'chatbot_toggle' && !form.value.input_channel_ids?.length) {
      form.value.input_channel_ids = ['global']
    }
    if (job.job_type === SEPAY_TRANSFER_NOTIFY) openPanels.value = ['info', 'sepay_config', 'output']
    if (job.job_type === RECONCILIATION_SEND_JOB) openPanels.value = ['info', 'rec_recipients']
    if (job.job_type === CUSTOMER_DEBT_REPORT) openPanels.value = ['debt_config']
  } finally {
    loading.value = false
  }
})

async function saveJob() {
  if (form.value.outputs_validated === false || debtProblem.value) return
  saving.value = true
  saveError.value = ''
  try {
    if (isCustomerDebt.value) {
      await jobStore.updateJob(tenantId.value, jobId.value, {
        name: form.value.name,
        description: form.value.description,
        rules_config: form.value.debt_config,
        schedule_type: form.value.schedule_type,
        schedule_cron: form.value.schedule_type === 'cron' ? form.value.schedule_cron : '',
      })
      await router.push(`/${tenantId.value}/jobs/${jobId.value}`)
      return
    }
    if (isSePay.value) {
      await jobStore.updateJob(tenantId.value, jobId.value, {
        name: form.value.name,
        description: form.value.description,
        rules_config: form.value.sepay_config,
        outputs: typeof form.value.outputs === 'string' ? JSON.parse(form.value.outputs || '[]') : form.value.outputs || [],
      })
      showSuccess.value = true
      setTimeout(() => router.push(`/${tenantId.value}/jobs/${jobId.value}`), 1200)
      return
    }
    if (isRecSend.value) {
      await jobStore.updateJob(tenantId.value, jobId.value, {
        name: form.value.name,
        description: form.value.description,
        rules_config: form.value.rec_config,
        outputs: typeof form.value.outputs === 'string' ? JSON.parse(form.value.outputs || '[]') : form.value.outputs || [],
        notify_on_error: form.value.notify_on_error !== false,
      })
      showSuccess.value = true
      setTimeout(() => router.push(`/${tenantId.value}/jobs/${jobId.value}`), 1200)
      return
    }
    const isErpCache = form.value.job_type === 'erp_product_cache' || form.value.job_type === 'erp_customer_cache'
    const isSpecialJob = form.value.job_type === 'chatbot_toggle' || isErpCache
    const selectedChannelIds = Array.isArray(form.value.input_channel_ids)
      ? form.value.input_channel_ids
      : JSON.parse(form.value.input_channel_ids || '[]')
    await jobStore.updateJob(tenantId.value, jobId.value, {
      name: form.value.name,
      description: form.value.description,
      rules_content: form.value.rules_content,
      rules_config: isSpecialJob ? '[]' : form.value.rules_config,
      skip_conditions: isSpecialJob ? '' : form.value.skip_conditions,
      // ERP cache is tenant-wide (['global']); chatbot_toggle uses its per-channel
      // selection (which may itself be ['global'] = all OA channels).
      input_channel_ids: isErpCache ? ['global'] : selectedChannelIds,
      outputs: isSpecialJob
        ? []
        : (typeof form.value.outputs === 'string'
          ? JSON.parse(form.value.outputs || '[]')
          : form.value.outputs || []),
      output_schedule: isSpecialJob ? 'none' : form.value.output_schedule,
      notify_on_error: form.value.notify_on_error !== false,
      output_cron: isSpecialJob ? '' : form.value.output_cron,
      output_at: isSpecialJob ? null : (form.value.output_at || null),
      schedule_type: form.value.schedule_type,
      schedule_cron: form.value.schedule_cron,
    })
    showSuccess.value = true
    setTimeout(() => router.push(`/${tenantId.value}/jobs/${jobId.value}`), 1500)
  } catch (err: any) {
    saveError.value = err?.response?.data?.details || err?.response?.data?.error || 'Không lưu được tác vụ.'
    console.error('Update job failed:', err)
  } finally {
    saving.value = false
  }
}
</script>
