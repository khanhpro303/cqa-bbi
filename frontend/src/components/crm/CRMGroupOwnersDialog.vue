<template>
  <v-dialog
    :model-value="modelValue"
    max-width="560"
    :persistent="saving"
    aria-labelledby="crm-group-owners-title"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <v-card data-testid="crm-group-owners">
      <v-card-title id="crm-group-owners-title" class="d-flex align-center ga-2 text-wrap">
        <v-icon color="primary">mdi-account-tie-outline</v-icon>
        Chủ nhóm <span class="text-primary">{{ group?.name }}</span>
      </v-card-title>
      <v-card-text>
        <p class="text-body-2 mb-3">
          Nhóm có chủ nhóm sẽ chỉ nhận đơn hàng <b>không có giá</b> (giỏ hàng, bản nháp đơn, tin báo đơn Cloudify).
          Mỗi chủ nhóm nhận riêng một tin có giá và QR thanh toán, mở đầu bằng <code>{{ prefix }}</code>.
          Bot không trả lời trong luồng riêng này. Chỉ chọn được khách đã xác thực.
        </p>

        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" role="alert">{{ error }}</v-alert>
        <v-alert v-for="warning in warnings" :key="warning" type="warning" variant="tonal" density="compact" class="mb-2">
          {{ warning }}
        </v-alert>

        <v-autocomplete
          v-model="selected"
          :items="customerItems"
          item-title="title"
          item-value="id"
          label="Chủ nhóm (khách đã xác thực)"
          :hint="`Tối đa ${max} người. Bỏ hết để nhóm thấy giá như trước.`"
          persistent-hint
          multiple
          chips
          closable-chips
          clearable
          :loading="loading"
          :disabled="saving || loading"
          no-data-text="Không có khách đã xác thực nào"
          density="compact"
          variant="outlined"
          class="mb-3"
          data-testid="owners-select"
        />

        <div v-if="owners.length" class="text-caption font-weight-bold text-medium-emphasis mb-1">Gửi tin riêng qua</div>
        <div v-for="owner in owners" :key="owner.customer_id" class="d-flex align-center ga-2 py-1" data-testid="owner-reach">
          <v-icon size="18" :color="owner.reach.length ? 'success' : 'warning'">
            {{ owner.reach.length ? 'mdi-check-circle-outline' : 'mdi-alert-outline' }}
          </v-icon>
          <span class="text-body-2 font-weight-medium">{{ owner.name }}</span>
          <span class="text-caption text-grey">
            {{ owner.reach.length ? owner.reach.join(', ') : 'Chưa nhắn riêng được: CQA sẽ báo nhân viên (nhóm/người nhận handoff) để gửi tay' }}
          </span>
        </div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">Đóng</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="loading || !dirty" data-testid="owners-save" @click="save">
          Lưu
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'

interface OwnerView {
  customer_id: string
  name: string
  customer_code: string
  zalo_user_id: string
  reach: string[]
}
interface OwnersResponse {
  owners: OwnerView[]
  max: number
  prefix: string
  status: Partial<{ watch_enabled: boolean; owner_notify_enabled: boolean; payment_qr: boolean }>
}

const props = defineProps<{ modelValue: boolean; tenantId: string; group: { id: string; name: string } | null }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; saved: [string, number] }>()

const owners = ref<OwnerView[]>([])
const customers = ref<any[]>([])
const selected = ref<string[]>([])
const status = ref<OwnersResponse['status']>({})
const prefix = ref('[THÔNG BÁO TỰ ĐỘNG]')
const max = ref(10)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
let request = 0

const customerItems = computed(() => customers.value.map(customer => ({
  id: customer.id,
  title: [customer.name, customer.customer_code].filter(Boolean).join(' · '),
})))
const dirty = computed(() => [...selected.value].sort().join(',') !== owners.value.map(o => o.customer_id).sort().join(','))
const warnings = computed(() => {
  if (!owners.value.length) return []
  const out: string[] = []
  if (status.value.watch_enabled === false) out.push('Chưa bật "Theo dõi đơn hàng Cloudify" (trang AI Engine): chủ nhóm chưa nhận được tin riêng.')
  if (status.value.owner_notify_enabled === false) out.push('Đang tắt "Gửi đơn có giá riêng cho chủ nhóm" (trang AI Engine, mục báo đơn Cloudify).')
  if (status.value.payment_qr === false) out.push('Chưa chọn tài khoản nhận tiền VietQR: tin riêng sẽ không kèm QR thanh toán.')
  return out
})

function message(err: any, fallback: string) {
  return err?.response?.data?.error || fallback
}

function apply(data: OwnersResponse) {
  owners.value = data.owners ?? []
  selected.value = owners.value.map(o => o.customer_id)
  status.value = data.status ?? {}
  prefix.value = data.prefix || prefix.value
  max.value = data.max || max.value
}

async function load() {
  const group = props.group
  if (!group || !props.tenantId) return
  const current = ++request
  loading.value = true
  error.value = ''
  try {
    const [ownersRes, customersRes] = await Promise.all([
      api.get<OwnersResponse>(`/tenants/${props.tenantId}/crm/groups/${group.id}/owners`),
      api.get<any[]>(`/tenants/${props.tenantId}/crm/customers`, { params: { status: 'approved' } }),
    ])
    if (current !== request) return
    apply(ownersRes.data)
    customers.value = customersRes.data ?? []
  } catch (err) {
    if (current === request) error.value = message(err, 'Không tải được chủ nhóm.')
  } finally {
    if (current === request) loading.value = false
  }
}

async function save() {
  const group = props.group
  if (!group) return
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<OwnersResponse>(`/tenants/${props.tenantId}/crm/groups/${group.id}/owners`, {
      customer_ids: selected.value,
    })
    apply(data)
    emit('saved', group.id, owners.value.length)
  } catch (err) {
    error.value = message(err, 'Không lưu được chủ nhóm.')
  } finally {
    saving.value = false
  }
}

watch(() => [props.modelValue, props.group?.id] as const, ([open]) => {
  if (open) load()
}, { immediate: true })
</script>
