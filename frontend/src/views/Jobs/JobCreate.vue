<template>
  <div>
    <div class="d-flex align-center mb-6">
      <v-btn icon="mdi-arrow-left" variant="text" :to="`/${tenantId}/jobs`" />
      <h1 class="text-h5 font-weight-bold ml-2">{{ $t('create_job') }}</h1>
    </div>

    <v-card class="pa-3 pa-sm-6">
      <!-- A phone has no room for the step strip: say which step this is instead. -->
      <div v-if="xs" class="text-subtitle-2 font-weight-bold px-1 pb-2" data-testid="job-step-summary">
        {{ t('job_wizard_step_counter', { current: step, total: stepItems.length, title: currentStepTitle }) }}
      </div>
      <v-progress-linear v-if="xs" :model-value="(step / stepItems.length) * 100" color="primary" height="4" rounded class="mb-3" />
      <v-stepper v-model="step" :items="stepItems" :alt-labels="mdAndUp" :mobile="xs" hide-actions>
        <template #[`item.1`]>
          <StepType
            v-model:form="form"
            :name-placeholder="route.query.template === 'messenger-insights' ? 'Ví dụ: Phân tích Messenger' : undefined"
          />
        </template>
        <template #[`item.2`]>
          <CustomerDebtConfigFields v-if="isCustomerDebt" v-model="form.debt_config" />
          <SePayNotifyConfig v-else-if="isSePay" v-model:config="form.sepay_config" :tenant-id="tenantId" />
          <RecSendRecipients v-else-if="isRecSend" v-model:config="form.rec_config" :tenant-id="tenantId" />
          <StepRules v-else-if="form.job_type === 'chatbot_toggle'" v-model:form="form" />
          <StepOutputSchedule v-else-if="isErpCache" v-model:form="form" />
          <StepInput v-else v-model:form="form" />
        </template>
        <template #[`item.3`]>
          <CustomerDebtSchedule v-if="isCustomerDebt" v-model:schedule-type="form.schedule_type" v-model:schedule-cron="form.schedule_cron" />
          <div v-else-if="isSePay">
            <div class="text-body-2 text-medium-emphasis mb-4">
              Chọn nhóm nội bộ nhận thông báo qua Zalo OA hoặc Zalo cá nhân. Hãy kiểm tra kỹ nhóm trước khi gửi thông tin giao dịch.
            </div>
            <StepOutput v-model:form="form" event-mode />
          </div>
          <RecSendFileMessage v-else-if="isRecSend" v-model:config="form.rec_config" :tenant-id="tenantId" />
          <StepChatbotChannels v-else-if="form.job_type === 'chatbot_toggle'" v-model:form="form" />
          <StepConfirm v-else-if="isErpCache" v-model:form="form" />
          <StepOpsReport v-else-if="form.job_type === 'ops_daily_report'" v-model:form="form" />
          <StepRules v-else v-model:form="form" />
        </template>
        <template #[`item.4`]>
          <div v-if="isCustomerDebt" class="text-body-2">
            <h3 class="text-subtitle-1 font-weight-bold mb-2">{{ form.name }}</h3>
            <p>{{ $t('debt_start_date') }} · {{ form.debt_config.start_date }}</p>
            <p>{{ $t('debt_branch') }} · {{ form.debt_config.branch || $t('debt_branch_default') }}</p>
            <p>{{ $t('debt_currency') }} · {{ form.debt_config.currency || 'VND' }}</p>
            <p>{{ $t('debt_refresh_schedule') }} · {{ form.schedule_type === 'cron' ? form.schedule_cron : $t('schedule_manual') }}</p>
          </div>
          <RecSendSchedule v-else-if="isRecSend" v-model:config="form.rec_config" :tenant-id="tenantId" />
          <div v-else-if="isSePay" class="text-body-2">
            <h3 class="text-subtitle-1 font-weight-bold mb-2">{{ form.name }}</h3>
            <p>Chạy khi nào · Ngay khi SePay báo có giao dịch</p>
            <p>Loại giao dịch · {{ form.sepay_config.directions.map((d: string) => d === 'in' ? 'Tiền vào' : 'Tiền ra').join(', ') }}</p>
            <p>Tài khoản · {{ form.sepay_config.accounts.length ? form.sepay_config.accounts.length + ' tài khoản đã chọn' : 'Mọi tài khoản SePay gửi về' }}</p>
            <p>Từ số tiền · {{ form.sepay_config.min_amount > 0 ? formatVND(form.sepay_config.min_amount) : 'Mọi số tiền' }}</p>
            <p>Nơi nhận · {{ sepayOutputCount }} nơi nhận</p>
            <v-alert type="info" variant="tonal" density="compact" class="mt-2">
              Sau khi tạo, mở tác vụ và bấm "Gửi thử" để xem tin mẫu trong nhóm.
            </v-alert>
          </div>
          <StepOutputSchedule v-else-if="form.job_type === 'chatbot_toggle'" v-model:form="form" />
          <StepOutput v-else v-model:form="form" />
        </template>
        <template #[`item.5`]>
          <RecSendReview v-if="isRecSend" v-model:config="form.rec_config" v-model:form="form" :tenant-id="tenantId" />
          <StepConfirm v-else-if="form.job_type === 'chatbot_toggle'" v-model:form="form" />
          <StepOutputSchedule v-else v-model:form="form" />
        </template>
        <template #[`item.6`]>
          <StepConfirm v-model:form="form" />
        </template>
      </v-stepper>

      <v-alert v-if="submitError" type="error" variant="tonal" density="compact" class="mt-4">{{ submitError }}</v-alert>
      <div class="d-flex justify-space-between mt-6 cqa-sticky-actions">
        <v-btn v-if="step > 1" variant="text" @click="step--">
          <v-icon start>mdi-chevron-left</v-icon>
          {{ $t('back') }}
        </v-btn>
        <v-spacer />
        <template v-if="step < lastStep">
          <v-btn color="primary" :disabled="!canProceed" @click="step++">
            {{ $t('next') }}
            <v-icon end>mdi-chevron-right</v-icon>
          </v-btn>
          <div v-if="!canProceed && step > 1" class="text-caption text-error ml-2 align-self-center">
            {{ validationMessage }}
          </div>
        </template>
        <v-btn v-if="step === lastStep" color="success" :loading="creating" :disabled="(isRecSend && form.outputs_validated === false) || (isCustomerDebt && !!debtProblem)" @click="submitJob">
          <v-icon start>mdi-check-circle</v-icon>
          {{ $t('confirm') }}
        </v-btn>
      </div>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useDisplay } from 'vuetify'
import { useI18n } from 'vue-i18n'
import { useJobStore } from '../../stores/jobs'
import StepType from '../../components/JobWizard/StepType.vue'
import StepInput from '../../components/JobWizard/StepInput.vue'
import StepChatbotChannels from '../../components/JobWizard/StepChatbotChannels.vue'
import StepRules from '../../components/JobWizard/StepRules.vue'
import StepOpsReport from '../../components/JobWizard/StepOpsReport.vue'
import { isClassificationConfigValid, createMessengerInsightsConfig, serializeClassificationConfig } from '../../utils/classification-config'
import StepOutput from '../../components/JobWizard/StepOutput.vue'
import StepOutputSchedule from '../../components/JobWizard/StepOutputSchedule.vue'
import StepConfirm from '../../components/JobWizard/StepConfirm.vue'
import RecSendRecipients from '../../components/ReconciliationSend/RecSendRecipients.vue'
import RecSendFileMessage from '../../components/ReconciliationSend/RecSendFileMessage.vue'
import RecSendSchedule from '../../components/ReconciliationSend/RecSendSchedule.vue'
import RecSendReview from '../../components/ReconciliationSend/RecSendReview.vue'
import SePayNotifyConfig from '../../components/SePayNotify/SePayNotifyConfig.vue'
import { EVENT_SCHEDULE, SEPAY_TRANSFER_NOTIFY, defaultSePayConfig, formatVND, sepayConfigProblem } from '../../utils/sepay-notify'
import CustomerDebtConfigFields from '../../components/CustomerDebt/CustomerDebtConfigFields.vue'
import CustomerDebtSchedule from '../../components/CustomerDebt/CustomerDebtSchedule.vue'
import { CUSTOMER_DEBT_REPORT, customerDebtConfigProblem, defaultCustomerDebtConfig } from '../../utils/customer-debt'
import { RECONCILIATION_SEND_JOB, defaultRecConfig, recConfigProblem, recScheduleProblem } from '../../utils/reconciliation-send'

const route = useRoute()
const router = useRouter()
const { mdAndUp, xs } = useDisplay()
const { t } = useI18n()
const jobStore = useJobStore()

const tenantId = computed(() => route.params.tenantId as string)
const step = ref(1)
const creating = ref(false)
const submitError = ref('')

// erp_product_cache and erp_customer_cache share the same 3-step (type → schedule → confirm) flow.
const isErpCache = computed(() => form.value.job_type === 'erp_product_cache' || form.value.job_type === 'erp_customer_cache')

const isRecSend = computed(() => form.value.job_type === RECONCILIATION_SEND_JOB)
const isCustomerDebt = computed(() => form.value.job_type === CUSTOMER_DEBT_REPORT)
const isSePay = computed(() => form.value.job_type === SEPAY_TRANSFER_NOTIFY)
const sepayOutputCount = computed(() => {
  try { return JSON.parse(form.value.outputs || '[]').length } catch { return 0 }
})
const debtProblem = computed(() => isCustomerDebt.value ? customerDebtConfigProblem(form.value.debt_config) : '')
const lastStep = computed(() => {
  if (isErpCache.value) return 3
  if (isCustomerDebt.value || isSePay.value) return 4
  return form.value.job_type === 'chatbot_toggle' || isRecSend.value ? 5 : 6
})

const canProceed = computed(() => {
  if (isSePay.value) {
    switch (step.value) {
      case 1: return form.value.name.trim().length >= 2
      case 2: return !sepayConfigProblem(form.value.sepay_config)
      case 3: return sepayOutputCount.value > 0 && form.value.outputs_validated === true
      default: return true
    }
  }
  if (isCustomerDebt.value) {
    if (step.value === 1) return form.value.name.trim().length >= 2
    if (step.value === 2) return !debtProblem.value
    return form.value.schedule_type === 'manual' || !!form.value.schedule_cron.trim()
  }
  if (isRecSend.value) {
    switch (step.value) {
      case 1: return form.value.name.trim().length >= 2
      case 2: return !recConfigProblem(form.value.rec_config)
      case 3: return (form.value.rec_config.message.extra_instructions || '').length <= 1000
      case 4: return !recScheduleProblem(form.value.rec_config.schedule)
      default: return true
    }
  }
  if (isErpCache.value) {
    switch (step.value) {
      case 1: return form.value.name.trim().length >= 2
      case 2: {
        if (form.value.schedule_type === 'cron' && !form.value.schedule_cron.trim()) return false
        return true
      }
      default: return true
    }
  }

  if (form.value.job_type === 'chatbot_toggle') {
    switch (step.value) {
      case 1: return form.value.name.trim().length >= 2
      case 2: return !!form.value.rules_content
      case 3: return form.value.input_channel_ids.length > 0
      case 4: {
        if (form.value.schedule_type === 'cron' && !form.value.schedule_cron.trim()) return false
        return true
      }
      default: return true
    }
  }

  const isOps = form.value.job_type === 'ops_daily_report'
  switch (step.value) {
    case 1: return form.value.name.trim().length >= 2
    case 2: return isOps || form.value.input_channel_ids.length > 0
    case 3: {
      if (isOps) return true
      if (form.value.job_type === 'classification') {
        return isClassificationConfigValid(form.value.rules_config)
      }
      return form.value.rules_content.trim().length > 0
    }
    case 4: {
      try {
        const outputs = JSON.parse(form.value.outputs || '[]')
        if (outputs.length === 0) return form.value.job_type !== 'ops_daily_report' // the report needs a recipient
        // All outputs must have valid fields AND pass test
        return form.value.outputs_validated === true
      } catch { return false }
    }
    case 5: {
      if (form.value.schedule_type === 'cron' && !form.value.schedule_cron.trim()) return false
      if (form.value.output_schedule === 'cron' && !form.value.output_cron.trim()) return false
      return true
    }
    default: return true
  }
})

const validationMessage = computed(() => {
  if (isSePay.value) {
    switch (step.value) {
      case 1: return t('validation_min_chars', { min: 2 })
      case 2: return sepayConfigProblem(form.value.sepay_config)
      case 3: return sepayOutputCount.value === 0 ? 'Thêm ít nhất một nơi nhận tin' : 'Bấm Test ở từng nơi nhận trước khi tiếp tục'
      default: return ''
    }
  }
  if (isCustomerDebt.value) {
    if (step.value === 1) return t('validation_min_chars', { min: 2 })
    return t(debtProblem.value || 'debt_validation_schedule')
  }
  if (isRecSend.value) {
    switch (step.value) {
      case 1: return t('validation_min_chars', { min: 2 })
      case 2: return recConfigProblem(form.value.rec_config)
      case 3: return 'Phần dặn thêm AI tối đa 1000 ký tự'
      case 4: return recScheduleProblem(form.value.rec_config.schedule)
      default: return ''
    }
  }
  if (isErpCache.value) {
    switch (step.value) {
      case 1: return t('validation_min_chars', { min: 2 })
      default: return ''
    }
  }

  if (form.value.job_type === 'chatbot_toggle') {
    switch (step.value) {
      case 1: return t('validation_min_chars', { min: 2 })
      case 2: return t('jobs_validation_chatbot_status')
      case 3: return t('jobs_validation_chatbot_channels')
      default: return ''
    }
  }

  switch (step.value) {
    case 1: return t('validation_min_chars', { min: 2 })
    case 2: return t('validation_select_channel')
    case 3: return t('validation_enter_rules')
    case 4: return t('validation_output')
    default: return ''
  }
})

const form = ref({
  name: '',
  description: '',
  job_type: 'qc_analysis',
  input_channel_ids: [] as string[],
  rules_content: '',
  rules_config: '[]',
  skip_conditions: '',
  ai_provider: '',
  ai_model: '',
  outputs: '[]',
  outputs_validated: true,
  notify_on_error: true,
  output_schedule: 'instant',
  output_cron: '',
  output_at: '',
  schedule_type: 'cron',
  schedule_cron: '0 7 * * *',
  rec_config: defaultRecConfig(),
  debt_config: defaultCustomerDebtConfig(),
  sepay_config: defaultSePayConfig(),
})

watch(() => form.value.job_type, (type, previous) => {
  if (type === CUSTOMER_DEBT_REPORT && !form.value.description) {
    form.value.description = t('debt_job_caption')
  }
  if (type === 'ops_daily_report') {
    form.value.schedule_type = 'cron'
    form.value.schedule_cron = '0 8 * * *'
    if (!form.value.description) form.value.description = 'Báo cáo vận hành hằng ngày cho trưởng phòng Sale và CS.'
  } else if (previous === 'ops_daily_report') {
    form.value.rules_config = '[]'
  }
  if (type === SEPAY_TRANSFER_NOTIFY && !form.value.description) {
    form.value.description = 'Báo vào nhóm ngay khi có tiền chuyển vào tài khoản công ty.'
  }
  if (type === RECONCILIATION_SEND_JOB && !form.value.description) {
    form.value.description = 'Gửi file đối soát hằng tháng cho khách.'
  }
})

if (route.query.template === 'messenger-insights') {
  form.value.job_type = 'classification'
  form.value.rules_config = serializeClassificationConfig(createMessengerInsightsConfig())
  form.value.description = 'Nhu cầu, sản phẩm quan tâm, feedback và tiềm năng mua hàng từ hội thoại Messenger.'
  form.value.schedule_type = 'after_sync'
  form.value.output_schedule = 'none'
}

const currentStepTitle = computed(() => stepItems.value.find(item => item.value === step.value)?.title ?? '')

const stepItems = computed(() => {
  if (isSePay.value) {
    return [
      { title: t('job_wizard_step_type'), value: 1 },
      { title: 'Báo giao dịch nào', value: 2 },
      { title: 'Gửi vào đâu', value: 3 },
      { title: t('job_wizard_step_confirm'), value: 4 },
    ]
  }
  if (isCustomerDebt.value) {
    return [
      { title: t('job_wizard_step_type'), value: 1 },
      { title: t('debt_config_title'), value: 2 },
      { title: t('debt_refresh_schedule'), value: 3 },
      { title: t('job_wizard_step_confirm'), value: 4 },
    ]
  }
  if (isRecSend.value) {
    return [
      { title: t('job_wizard_step_type'), value: 1 },
      { title: 'Gửi từ đâu, cho ai', value: 2 },
      { title: 'File và lời nhắn', value: 3 },
      { title: 'Lịch gửi', value: 4 },
      { title: t('job_wizard_step_confirm'), value: 5 },
    ]
  }
  if (isErpCache.value) {
    return [
      { title: t('job_wizard_step_type'), value: 1 },
      { title: t('job_wizard_step_schedule'), value: 2 },
      { title: t('job_wizard_step_confirm'), value: 3 },
    ]
  }
  if (form.value.job_type === 'chatbot_toggle') {
    return [
      { title: t('job_wizard_step_type'), value: 1 },
      { title: t('jobs_wizard_step_status_config'), value: 2 },
      { title: t('job_wizard_step_input'), value: 3 },
      { title: t('job_wizard_step_schedule'), value: 4 },
      { title: t('job_wizard_step_confirm'), value: 5 },
    ]
  }
  return [
    { title: t('job_wizard_step_type'), value: 1 },
    { title: t('job_wizard_step_input'), value: 2 },
    { title: t('job_wizard_step_rules'), value: 3 },
    { title: t('job_wizard_step_output'), value: 4 },
    { title: t('job_wizard_step_schedule'), value: 5 },
    { title: t('job_wizard_step_confirm'), value: 6 },
  ]
})

async function submitJob() {
  if (isCustomerDebt.value && debtProblem.value) return
  creating.value = true
  submitError.value = ''
  try {
    if (isCustomerDebt.value) {
      const job = await jobStore.createJob(tenantId.value, {
        name: form.value.name,
        description: form.value.description,
        job_type: CUSTOMER_DEBT_REPORT,
        input_channel_ids: [],
        rules_config: form.value.debt_config,
        outputs: [],
        output_schedule: 'none',
        schedule_type: form.value.schedule_type,
        schedule_cron: form.value.schedule_type === 'cron' ? form.value.schedule_cron : '',
      })
      await router.push(`/${tenantId.value}/jobs/${job.id}`)
      return
    }
    if (isSePay.value) {
      const job = await jobStore.createJob(tenantId.value, {
        name: form.value.name,
        description: form.value.description,
        job_type: SEPAY_TRANSFER_NOTIFY,
        input_channel_ids: [],
        rules_config: form.value.sepay_config,
        outputs: JSON.parse(form.value.outputs || '[]'),
        notify_on_error: false,
        output_schedule: 'instant',
        schedule_type: EVENT_SCHEDULE,
        schedule_cron: '',
      })
      await router.push(`/${tenantId.value}/jobs/${job.id}`)
      return
    }
    if (isRecSend.value) {
      const { rec_config: recConfig, ...rest } = form.value
      await jobStore.createJob(tenantId.value, {
        name: rest.name,
        description: rest.description,
        job_type: RECONCILIATION_SEND_JOB,
        input_channel_ids: [],
        rules_config: recConfig,
        outputs: JSON.parse(rest.outputs || '[]'),
        notify_on_error: rest.notify_on_error,
        output_schedule: 'none',
        schedule_type: 'cron',
        schedule_cron: '',
      })
      router.push(`/${tenantId.value}/jobs`)
      return
    }
    const isSpecialJob = form.value.job_type === 'chatbot_toggle' || isErpCache.value
    const payload = {
      ...form.value,
      debt_config: undefined,
      // ERP cache jobs are tenant-wide (['global']); chatbot_toggle uses the user's
      // per-channel selection (which may itself be ['global'] = all OA channels).
      input_channel_ids: isErpCache.value ? ['global'] : form.value.input_channel_ids,
      outputs: isSpecialJob ? [] : JSON.parse(form.value.outputs || '[]'),
      rules_config: form.value.job_type === 'classification' || form.value.job_type === 'ops_daily_report' ? JSON.parse(form.value.rules_config) : (isSpecialJob ? [] : undefined),
      output_schedule: form.value.job_type === 'ops_daily_report' ? 'instant' : form.value.output_schedule,
      output_at: form.value.output_at || undefined,
    }
    await jobStore.createJob(tenantId.value, payload)
    router.push(`/${tenantId.value}/jobs`)
  } catch (err: any) {
    submitError.value = err?.response?.data?.details || err?.response?.data?.error || 'Không tạo được tác vụ.'
    console.error('Create job failed:', err)
  } finally {
    creating.value = false
  }
}
</script>
