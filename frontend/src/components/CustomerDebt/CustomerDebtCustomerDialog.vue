<template>
  <v-dialog :model-value="true" :persistent="busy === 'send'" max-width="920" :aria-label="$t('debt_open_customer')" @update:model-value="close">
    <v-card>
      <v-card-title class="text-wrap">{{ customer.name || customer.code }}</v-card-title>
      <v-card-subtitle>{{ customer.code }}</v-card-subtitle>
      <v-card-text class="debt-dialog-content">
        <dl class="debt-dialog-summary mb-4">
          <div>
            <dt class="text-body-2 text-medium-emphasis">{{ $t('debt_total') }}</dt>
            <dd class="font-weight-bold">{{ amount(totals.total_outstanding) }}</dd>
          </div>
          <div>
            <dt class="text-body-2 text-medium-emphasis">{{ $t('debt_due') }}</dt>
            <dd class="font-weight-bold">{{ amount(totals.due_amount) }}</dd>
          </div>
          <div>
            <dt class="text-body-2 text-medium-emphasis">{{ $t('debt_overdue') }}</dt>
            <dd class="font-weight-bold" :class="{ 'text-error': totals.overdue_amount > 0 }">{{ amount(totals.overdue_amount) }}</dd>
          </div>
          <div>
            <dt class="text-body-2 text-medium-emphasis">{{ $t('debt_soon', { days: soonDays || 7 }) }}</dt>
            <dd class="font-weight-bold">{{ amount(totals.due_soon_amount) }}</dd>
          </div>
        </dl>

        <div class="d-flex flex-wrap ga-2 mb-4">
          <v-btn variant="outlined" prepend-icon="mdi-file-excel-outline" :loading="busy === 'export'" :disabled="!!busy" @click="download">
            {{ $t('debt_download_excel') }}
          </v-btn>
          <v-btn
            v-if="detailsError || reminderError || (canSend && details?.recipients?.length && !details.preview_token && !sentTo)"
            variant="text"
            prepend-icon="mdi-refresh"
            :disabled="!!busy"
            @click="loadDetails"
          >
            {{ $t('debt_reload_details') }}
          </v-btn>
        </div>

        <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ error }}</v-alert>
        <v-alert v-if="sentTo" type="success" variant="tonal" class="mb-4">{{ $t('debt_sent_to', { recipient: sentTo }) }}</v-alert>

        <h2 class="text-subtitle-1 font-weight-bold mb-1">{{ $t('debt_live_details') }}</h2>
        <template v-if="busy === 'load'">
          <v-progress-linear indeterminate class="mt-2 mb-2" :aria-label="$t('debt_loading_details')" />
          <p role="status" class="text-body-2 text-medium-emphasis">{{ $t('debt_loading_details') }}</p>
        </template>
        <v-alert v-else-if="detailsError" type="error" variant="tonal">{{ detailsError }}</v-alert>
        <template v-else-if="details">
          <p class="text-caption text-medium-emphasis mb-3">
            {{ $t('debt_live_scope', { start: date(details.from_date), end: date(details.as_of) }) }}
          </p>
          <v-data-table
            :headers="documentHeaders"
            :items="details.customer.documents ?? []"
            :items-per-page="5"
            :no-data-text="$t('debt_no_documents')"
            density="compact"
            class="mb-4"
          >
            <template #[`item.document_number`]="{ item }">{{ item.document_number || item.invoice_number || '—' }}</template>
            <template #[`item.order_number`]="{ item }">{{ item.order_number || '—' }}</template>
            <template #[`item.due_date`]="{ item }">{{ item.due_date ? date(item.due_date) : '—' }}</template>
            <template #[`item.balance`]="{ item }"><span class="debt-document-amount">{{ amount(item.balance) }}</span></template>
            <template #[`item.status`]="{ item }">{{ $t(`debt_document_${item.status}`, item.status) }}</template>
          </v-data-table>

          <template v-if="canSend">
            <v-divider class="mb-4" />
            <h2 class="text-subtitle-1 font-weight-bold mb-2">{{ $t('debt_preview') }}</h2>
            <v-alert v-if="reminderError" type="warning" variant="tonal">{{ reminderError }}</v-alert>
            <template v-else-if="details.message">
              <p class="debt-reminder-message pa-3 mb-2">{{ details.message }}</p>
              <p v-if="details.filename" class="text-body-2 mb-4"><v-icon start size="small">mdi-paperclip</v-icon>{{ details.filename }}</p>
              <v-alert v-if="!details.recipients?.length" type="warning" variant="tonal" class="mb-4">{{ $t('debt_no_recipient') }}</v-alert>
              <v-select
                v-else-if="details.preview_token"
                v-model="recipientId"
                :items="details.recipients"
                item-title="label"
                item-value="id"
                :label="$t('debt_recipient')"
                :disabled="!!busy"
                :hint="$t('debt_select_recipient_hint')"
                persistent-hint
              />
            </template>
            <v-alert v-else type="info" variant="tonal">{{ $t('debt_no_reminder', { days: soonDays || 7 }) }}</v-alert>
          </template>
        </template>
      </v-card-text>
      <v-card-actions class="flex-wrap ga-2">
        <v-spacer />
        <v-btn variant="text" :disabled="busy === 'send'" @click="close(false)">{{ $t('debt_close') }}</v-btn>
        <v-btn
          v-if="canSend && details?.preview_token && details.recipients?.length"
          color="primary"
          variant="flat"
          prepend-icon="mdi-send-outline"
          class="debt-send-button"
          :loading="busy === 'send'"
          :disabled="!recipientId || !!busy"
          @click="send"
        >
          {{ $t('debt_confirm_send') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { customerDebtAmount, customerDebtDate, type CustomerDebtCustomer } from '../../utils/customer-debt'

interface DebtDocument {
  document_number: string
  invoice_number?: string
  order_number?: string
  due_date?: string
  balance: number
  status: string
}

interface Details {
  message?: string
  filename?: string
  recipients?: { id: string; label: string }[] | null
  customer: CustomerDebtCustomer & { documents?: DebtDocument[] }
  preview_token?: string
  from_date: string
  as_of: string
  currency: string
}

const props = defineProps<{ customer: CustomerDebtCustomer; base: string; currency: string; canSend: boolean; soonDays?: number }>()
const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const request = new AbortController()
const details = ref<Details | null>(null)
const recipientId = ref<string | null>(null)
const busy = ref<'export' | 'load' | 'send' | ''>('')
const error = ref('')
const detailsError = ref('')
const reminderError = ref('')
const sentTo = ref('')
const totals = computed(() => details.value?.customer.totals || props.customer.totals)
const recipient = computed(() => details.value?.recipients?.find(item => item.id === recipientId.value))
const amount = (value: number) => customerDebtAmount(value, details.value?.currency || props.currency, locale.value)
const date = (value: string) => value ? customerDebtDate(value, locale.value) : '—'
const documentHeaders = computed(() => [
  { title: t('debt_document_number'), key: 'document_number' },
  { title: t('debt_order_number'), key: 'order_number' },
  { title: t('debt_due_date'), key: 'due_date' },
  { title: t('debt_total'), key: 'balance', align: 'end' },
  { title: t('status'), key: 'status' },
] as const)

function close(open: boolean) {
  if (!open && busy.value !== 'send') emit('close')
}

async function download() {
  if (busy.value) return
  busy.value = 'export'
  error.value = ''
  try {
    const { data, headers } = await api.get<Blob>(`${props.base}/excel`, {
      params: { customer_code: props.customer.code },
      responseType: 'blob',
      signal: request.signal,
    })
    const disposition = String(headers['content-disposition'] ?? '')
    const name = /filename=(?:"([^"]+)"|([^;]+))/i.exec(disposition)
    const filename = (name?.[1] || name?.[2])?.trim() || 'customer-debt.xlsx'
    const url = URL.createObjectURL(data)
    const link = document.createElement('a')
    link.href = url
    link.download = filename
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch {
    if (!request.signal.aborted) error.value = t('debt_download_failed')
  } finally {
    busy.value = ''
  }
}

async function loadDetails() {
  if (busy.value) return
  busy.value = 'load'
  details.value = null
  recipientId.value = null
  detailsError.value = ''
  reminderError.value = ''
  error.value = ''
  const params = { customer_code: props.customer.code }
  const signal = request.signal
  try {
    if (props.canSend) {
      try {
        const { data } = await api.post<Details>(`${props.base}/reminder/preview`, params, { signal })
        details.value = data
        return
      } catch (err: any) {
        if (signal.aborted) return
        const failure = err?.response?.data
        // Errors reading the statement would also fail the read-only details request.
        if (['debt_unavailable', 'debt_report_not_configured', 'no_debt_records', 'invalid_customer_code'].includes(failure?.error)) throw err
        reminderError.value = failure?.message || t('debt_preview_failed')
      }
    }
    const { data } = await api.get<Details>(`${props.base}/details`, { params, signal })
    details.value = data
  } catch (err: any) {
    if (!signal.aborted) detailsError.value = err?.response?.data?.message || t('debt_details_failed')
  } finally {
    busy.value = ''
  }
}

async function send() {
  const current = details.value
  const target = recipient.value
  if (!props.canSend || !current?.preview_token || !target || busy.value) return
  busy.value = 'send'
  error.value = ''
  try {
    await api.post(`${props.base}/reminder/send`, {
      preview_token: current.preview_token,
      recipient_id: target.id,
    }, { signal: request.signal })
    sentTo.value = target.label
  } catch (err: any) {
    if (!request.signal.aborted) {
      const response = err?.response?.data
      const stale = ['preview_expired', 'preview_changed', 'recipient_changed'].includes(response?.error)
      error.value = stale ? t('debt_preview_stale') : response?.message || t('debt_send_failed')
    }
  } finally {
    current.preview_token = ''
    busy.value = ''
  }
}

onMounted(loadDetails)
onUnmounted(() => request.abort())
</script>

<style scoped>
.debt-dialog-content {
  container-type: inline-size;
}

.debt-dialog-summary {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.75rem;
}

@container (min-width: 17rem) {
  .debt-dialog-summary {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@container (min-width: 41rem) {
  .debt-dialog-summary {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

.debt-dialog-summary > div {
  display: grid;
  grid-row: span 2;
  grid-template-rows: subgrid;
  row-gap: 0.25rem;
  padding: 0.75rem;
  border-radius: 0.625rem;
  background: rgba(var(--v-theme-on-surface), 0.05);
}

.debt-dialog-summary dd {
  margin: 0;
}

.debt-dialog-summary dd,
.debt-document-amount {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.debt-dialog-summary dd {
  min-block-size: 1.5em;
  overflow-x: auto;
}

.debt-send-button {
  max-inline-size: 100%;
  block-size: auto;
  min-block-size: 2.25rem;
  padding-block: 0.375rem;
}

.debt-send-button :deep(.v-btn__content) {
  min-inline-size: 0;
  white-space: normal;
}

.debt-reminder-message {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: rgba(var(--v-theme-on-surface), 0.05);
  border-radius: 4px;
}
</style>
