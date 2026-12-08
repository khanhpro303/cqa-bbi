<template>
  <v-dialog :model-value="true" :persistent="busy === 'send'" max-width="920" :aria-label="$t('debt_open_customer')" @update:model-value="close">
    <v-card>
      <v-card-title class="text-wrap">{{ customer.name || customer.code }}</v-card-title>
      <v-card-subtitle>{{ customer.code }}</v-card-subtitle>
      <v-card-text>
        <dl class="d-flex flex-wrap ga-5 mb-4">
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
          <v-btn v-if="canSend" variant="tonal" color="primary" prepend-icon="mdi-eye-outline" :loading="busy === 'preview'" :disabled="!!busy" @click="loadPreview">
            {{ $t('debt_preview') }}
          </v-btn>
        </div>

        <v-alert v-if="error" type="error" variant="tonal" class="mb-4">{{ error }}</v-alert>
        <v-alert v-if="sentTo" type="success" variant="tonal" class="mb-4">{{ $t('debt_sent_to', { recipient: sentTo }) }}</v-alert>

        <template v-if="preview">
          <h2 class="text-subtitle-1 font-weight-bold mb-1">{{ $t('debt_live_details') }}</h2>
          <p class="text-caption text-medium-emphasis mb-3">
            {{ $t('debt_live_scope', { start: date(preview.from_date), end: date(preview.as_of) }) }}
          </p>
          <v-data-table
            v-if="preview.customer.documents?.length"
            :headers="documentHeaders"
            :items="preview.customer.documents"
            :items-per-page="5"
            density="compact"
            class="mb-4"
          >
            <template #[`item.document_number`]="{ item }">{{ item.document_number || item.invoice_number || '—' }}</template>
            <template #[`item.order_number`]="{ item }">{{ item.order_number || '—' }}</template>
            <template #[`item.due_date`]="{ item }">{{ item.due_date ? date(item.due_date) : '—' }}</template>
            <template #[`item.balance`]="{ item }">{{ amount(item.balance) }}</template>
            <template #[`item.status`]="{ item }">{{ $t(`debt_document_${item.status}`, item.status) }}</template>
          </v-data-table>

          <template v-if="preview.message">
            <v-divider class="mb-4" />
            <h2 class="text-subtitle-1 font-weight-bold mb-2">{{ $t('debt_preview') }}</h2>
            <p class="debt-reminder-message pa-3 mb-2">{{ preview.message }}</p>
            <p v-if="preview.filename" class="text-body-2 mb-4"><v-icon start size="small">mdi-paperclip</v-icon>{{ preview.filename }}</p>
            <v-alert v-if="!preview.recipients?.length" type="warning" variant="tonal" class="mb-4">{{ $t('debt_no_recipient') }}</v-alert>
            <v-select
              v-else-if="preview.preview_token"
              v-model="recipientId"
              :items="preview.recipients"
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
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="busy === 'send'" @click="close(false)">{{ $t('debt_close') }}</v-btn>
        <v-btn
          v-if="preview?.preview_token && preview.recipients?.length"
          color="primary"
          variant="flat"
          prepend-icon="mdi-send-outline"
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
import { computed, onUnmounted, ref } from 'vue'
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

interface Preview {
  message: string
  filename: string
  recipients: { id: string; label: string }[] | null
  customer: CustomerDebtCustomer & { documents?: DebtDocument[] }
  preview_token: string
  from_date: string
  as_of: string
  currency: string
}

const props = defineProps<{ customer: CustomerDebtCustomer; base: string; currency: string; canSend: boolean; soonDays?: number }>()
const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const request = new AbortController()
const preview = ref<Preview | null>(null)
const recipientId = ref<string | null>(null)
const busy = ref<'export' | 'preview' | 'send' | ''>('')
const error = ref('')
const sentTo = ref('')
const totals = computed(() => preview.value?.customer.totals || props.customer.totals)
const recipient = computed(() => preview.value?.recipients?.find(item => item.id === recipientId.value))
const amount = (value: number) => customerDebtAmount(value, preview.value?.currency || props.currency, locale.value)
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

async function loadPreview() {
  if (!props.canSend || busy.value) return
  busy.value = 'preview'
  preview.value = null
  recipientId.value = null
  sentTo.value = ''
  error.value = ''
  try {
    const { data } = await api.post<Preview>(`${props.base}/reminder/preview`, {
      customer_code: props.customer.code,
    }, { signal: request.signal })
    preview.value = data
  } catch (err: any) {
    if (!request.signal.aborted) error.value = err?.response?.data?.message || t('debt_preview_failed')
  } finally {
    busy.value = ''
  }
}

async function send() {
  const current = preview.value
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
      error.value = err?.response?.data?.message || (err?.response?.status === 409 ? t('debt_preview_stale') : t('debt_send_failed'))
    }
  } finally {
    current.preview_token = ''
    busy.value = ''
  }
}

onUnmounted(() => request.abort())
</script>

<style scoped>
.debt-reminder-message {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  background: rgba(var(--v-theme-on-surface), 0.05);
  border-radius: 4px;
}
</style>
