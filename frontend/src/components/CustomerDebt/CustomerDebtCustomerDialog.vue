<template>
  <v-dialog :model-value="true" :persistent="busy === 'send'" max-width="860" scrollable :aria-label="$t('debt_open_customer')" @update:model-value="close">
    <v-card class="cqa-dialog">
      <v-card-title>
        <v-icon>mdi-account-cash-outline</v-icon>
        <div class="debt-dialog-name">
          <div>{{ customer.name || customer.code }}</div>
          <div v-if="customer.name" class="text-body-2 text-medium-emphasis">{{ customer.code }}</div>
        </div>
        <v-btn variant="outlined" size="small" prepend-icon="mdi-file-excel-outline" :loading="busy === 'export'" :disabled="!!busy" @click="download">
          {{ $t('debt_download_excel') }}
        </v-btn>
      </v-card-title>
      <v-card-text class="debt-dialog-content">
        <dl v-ascii-reveal class="debt-dialog-summary">
          <div v-for="figure in figures" :key="figure.label">
            <dt>{{ figure.label }}</dt>
            <dd data-ascii-value :class="{ 'debt-late': figure.late }">{{ amount(figure.value) }}</dd>
          </div>
        </dl>
        <CustomerDebtBar v-if="totals.total_outstanding > 0" :totals="totals" :currency="details?.currency || currency" :soon-days="soonDays || 7" class="mt-3" />

        <v-alert v-if="error" type="error" variant="tonal" class="mt-4">{{ error }}</v-alert>
        <v-alert v-if="sentTo" type="success" variant="tonal" class="mt-4">{{ $t('debt_sent_to', { recipient: sentTo }) }}</v-alert>

        <div class="debt-dialog-head mt-5 mb-2">
          <div>
            <h2 class="text-subtitle-1 font-weight-bold">{{ $t('debt_live_details') }}</h2>
            <p v-if="details" class="text-caption text-medium-emphasis mb-0">
              {{ $t('debt_live_scope', { start: date(details.from_date), end: date(details.as_of) }) }}
            </p>
          </div>
          <v-btn
            v-if="detailsError || reminderError || (canSend && details?.recipients?.length && !details.preview_token && !sentTo)"
            variant="text"
            size="small"
            prepend-icon="mdi-refresh"
            :disabled="!!busy"
            @click="loadDetails"
          >
            {{ $t('debt_reload_details') }}
          </v-btn>
        </div>
        <template v-if="busy === 'load'">
          <v-progress-linear indeterminate color="primary" class="mt-2 mb-2" :aria-label="$t('debt_loading_details')" />
          <p role="status" class="text-body-2 text-medium-emphasis">{{ $t('debt_loading_details') }}</p>
        </template>
        <v-alert v-else-if="detailsError" type="error" variant="tonal">{{ detailsError }}</v-alert>
        <template v-else-if="details">
          <v-data-table
            :headers="documentHeaders"
            :items="details.customer.documents ?? []"
            :items-per-page="documentsPerPage"
            :hide-default-footer="(details.customer.documents?.length ?? 0) <= documentsPerPage"
            :no-data-text="$t('debt_no_documents')"
            density="comfortable"
            class="cqa-panel cqa-keep-table debt-documents"
          >
            <template #[`item.document_number`]="{ item }">
              <div class="font-weight-medium">{{ item.document_number || item.invoice_number || '—' }}</div>
              <div v-if="item.order_number" class="debt-document-inline text-caption text-medium-emphasis">{{ $t('debt_document_order', { number: item.order_number }) }}</div>
            </template>
            <template #[`item.order_number`]="{ item }">{{ item.order_number || '—' }}</template>
            <template #[`item.due_date`]="{ item }">
              <div>{{ item.due_date ? date(item.due_date) : '—' }}</div>
              <div class="debt-document-inline text-caption" :class="item.status === 'overdue' ? 'debt-late' : 'text-medium-emphasis'">{{ statusText(item) }}</div>
            </template>
            <template #[`item.status`]="{ item }">
              <span class="cqa-pill" :class="statusTone[item.status] ?? 'is-quiet'">{{ statusText(item) }}</span>
            </template>
            <template #[`item.balance`]="{ item }"><span class="debt-document-amount">{{ amount(item.balance) }}</span></template>
          </v-data-table>

          <template v-if="canSend">
            <h2 class="text-subtitle-1 font-weight-bold debt-preview-title">{{ $t('debt_preview') }}</h2>
            <v-alert v-if="reminderError" type="warning" variant="tonal">{{ reminderError }}</v-alert>
            <template v-else-if="details.message">
              <p class="debt-reminder-message mb-2">{{ details.message }}</p>
              <p v-if="details.filename" class="text-body-2 mb-4"><v-icon start size="small">mdi-paperclip</v-icon>{{ details.filename }}</p>
              <v-alert v-if="!details.recipients?.length" type="warning" variant="tonal">{{ $t('debt_no_recipient') }}</v-alert>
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
      <v-card-actions>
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
import { customerDebtAmount, customerDebtDate, customerDebtDaysBetween, type CustomerDebtCustomer } from '../../utils/customer-debt'
import CustomerDebtBar from './CustomerDebtBar.vue'
import './debt.css'
import { vAsciiReveal } from '../../utils/asciiReveal'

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
const figures = computed(() => [
  { label: t('debt_total'), value: totals.value.total_outstanding },
  { label: t('debt_due'), value: totals.value.due_amount },
  { label: t('debt_overdue'), value: totals.value.overdue_amount, late: totals.value.overdue_amount > 0 },
  { label: t('debt_soon', { days: props.soonDays || 7 }), value: totals.value.due_soon_amount },
])
const documentsPerPage = 10
// In a narrow dialog these two columns give way to the same facts inside the document and due date cells.
const wideOnly = { cellProps: { class: 'debt-document-wide' }, headerProps: { class: 'debt-document-wide' } }
const documentHeaders = computed(() => [
  { title: t('debt_document'), key: 'document_number' },
  { title: t('debt_order_number'), key: 'order_number', ...wideOnly },
  { title: t('debt_due_date'), key: 'due_date' },
  { title: t('status'), key: 'status', ...wideOnly },
  { title: t('debt_document_balance'), key: 'balance', align: 'end' },
] as const)
const statusTone: Record<string, string> = { overdue: 'is-error', due_today: 'is-warning' }

function statusText(document: DebtDocument) {
  const asOf = details.value?.as_of
  if (document.status === 'overdue' && document.due_date && asOf) {
    return t('debt_document_overdue_days', { days: customerDebtDaysBetween(document.due_date, asOf) })
  }
  return t(`debt_document_${document.status}`, document.status)
}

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
.debt-dialog-name { flex: 1 1 200px; min-width: 0; overflow-wrap: anywhere; }
.debt-dialog-content { container-type: inline-size; }
.debt-dialog-summary { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; margin: 0; }
.debt-dialog-summary dt { color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.35; }
.debt-dialog-summary dd { margin: 2px 0 0; font-size: 1.0625rem; font-weight: 700; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.debt-dialog-head :is(h2, p), .debt-reminder-message { margin-block-start: 0; }
.debt-preview-title { margin-block: 20px 8px; }
.debt-dialog-head h2 { margin-block-end: 0; }
.debt-dialog-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.debt-documents { font-variant-numeric: tabular-nums; }
.debt-documents :deep(td) { padding-block: 8px !important; }
.debt-documents .cqa-pill { white-space: nowrap; }
.debt-document-inline { display: none; }
.debt-document-amount { font-weight: 600; white-space: nowrap; }
.debt-reminder-message { padding: 12px 14px; border-radius: 12px; background: var(--cqa-tint); white-space: pre-wrap; overflow-wrap: anywhere; }
.debt-send-button { max-width: 100%; height: auto; min-height: 36px; padding-block: 6px; }
.debt-send-button :deep(.v-btn__content) { min-width: 0; white-space: normal; }
@container (max-width: 640px) {
  .debt-dialog-summary { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .debt-documents :deep(:is(th, td)) { padding-inline: 6px !important; letter-spacing: normal; }
  .debt-documents :deep(.debt-document-wide) { display: none; }
  .debt-document-inline { display: block; }
}
</style>
