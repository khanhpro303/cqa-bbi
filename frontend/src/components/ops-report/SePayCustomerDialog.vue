<template>
  <v-dialog :model-value="true" :persistent="saving" max-width="480" @update:model-value="emit('close')">
    <v-card class="pa-5">
      <h2 class="text-h6 mb-1">Tiền này của khách nào?</h2>
      <p class="text-body-2 text-medium-emphasis mb-4">{{ summary }}</p>
      <v-text-field v-if="notCustomer" v-model="reason" class="reason" label="Đây là tiền gì?" placeholder="Ví dụ: hoàn lại tiền công ty"
        prepend-inner-icon="mdi-text-short" variant="outlined" density="comfortable" maxlength="255" autofocus
        hint="Nhóm Zalo nội bộ có thể thấy nội dung này khi bot báo lại." persistent-hint
        @keydown.enter="!$event.isComposing && choice && save(choice)" />
      <v-autocomplete v-else v-model="selected" v-model:search="search" :items="items" item-title="title" item-value="code"
        label="Mã KH hoặc tên khách" prepend-inner-icon="mdi-magnify" variant="outlined" density="comfortable"
        no-filter autofocus :loading="searching" :no-data-text="noData" hide-details />
      <v-checkbox v-model="notCustomer" class="not-customer mt-1" label="Không phải tiền khách" color="primary" density="compact" :disabled="saving" hide-details />
      <v-alert v-if="error" type="error" variant="tonal" class="mt-3">{{ error }}</v-alert>
      <div class="d-flex flex-wrap align-center ga-2 mt-5">
        <v-btn v-if="tx.customer_code || tx.not_customer_reason" class="clear" variant="text" color="error" :disabled="saving" @click="save({ customer_code: '' })">
          {{ tx.customer_code ? 'Bỏ khách' : 'Bỏ ghi nhận' }}
        </v-btn>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('close')">Huỷ</v-btn>
        <v-btn class="save" color="primary" :loading="saving" :disabled="!choice" @click="choice && save(choice)">Xác nhận</v-btn>
      </div>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import api from '../../api'
import { customerLabel, type SePayCustomerFields } from '../../utils/sepay-customer'

interface Customer { code: string; name: string }

const props = defineProps<{ tenantId: string; tx: SePayCustomerFields & { id: string }; summary: string }>()
const emit = defineEmits<{ close: []; saved: [customer: Partial<SePayCustomerFields>] }>()

const known: Customer = props.tx.customer_code
  ? { code: props.tx.customer_code, name: props.tx.customer_name || '' }
  : { code: props.tx.suggested_customer_code || '', name: props.tx.suggested_customer_name || '' }
const option = (c: Customer) => ({ code: c.code, title: customerLabel(c.code, c.name) })
const chosen = (code: string): Customer => found.get(code) || { code, name: '' }
const found = new Map([[known.code, known]])
const items = ref(known.code ? [option(known)] : [])
// Unticking "Không phải tiền khách" must not leave a mere suggestion ready to confirm.
const selected = ref<string | null>(props.tx.not_customer_reason ? null : known.code || null)
const notCustomer = ref(!!props.tx.not_customer_reason)
const reason = ref(props.tx.not_customer_reason || '')
type Choice = { customer_code: string; not_customer_reason?: string }
const choice = computed<Choice | null>(() => {
  const why = reason.value?.trim()
  if (notCustomer.value) return why ? { customer_code: '', not_customer_reason: why } : null
  return selected.value ? { customer_code: selected.value } : null
})
const search = ref('')
const searching = ref(false)
const saving = ref(false)
const error = ref('')
const noData = computed(() => search.value?.trim() ? 'Không có khách phù hợp.' : 'Gõ mã KH hoặc tên để tìm.')

let requestId = 0
let timer: ReturnType<typeof setTimeout> | undefined
watch(search, value => {
  clearTimeout(timer)
  const id = ++requestId
  const q = value?.trim()
  // Typing over a chosen customer drops it: "Xác nhận" must save what is shown.
  if (q && selected.value && option(chosen(selected.value)).title !== q) selected.value = null
  // Choosing an item writes its title into the search box.
  if (!q || items.value.some(item => item.title === q)) {
    searching.value = false
    return
  }
  searching.value = true
  timer = setTimeout(async () => {
    try {
      const { data } = await api.get<{ customers: Customer[] }>(`/tenants/${props.tenantId}/ops-reports/sepay/customers`, { params: { q } })
      if (id === requestId) {
        data.customers.forEach(c => found.set(c.code, c))
        items.value = data.customers.map(option)
      }
    } catch {
      if (id === requestId) error.value = 'Không tìm được khách. Vui lòng thử lại.'
    } finally {
      if (id === requestId) searching.value = false
    }
  }, 300)
})

async function save(body: Choice) {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<Partial<SePayCustomerFields>>(
      `/tenants/${props.tenantId}/ops-reports/sepay/transactions/${encodeURIComponent(props.tx.id)}/customer`, body)
    emit('saved', data)
  } catch {
    error.value = 'Không lưu được khách của giao dịch. Vui lòng thử lại.'
  } finally {
    saving.value = false
  }
}

onBeforeUnmount(() => {
  clearTimeout(timer)
  requestId++
})
</script>
