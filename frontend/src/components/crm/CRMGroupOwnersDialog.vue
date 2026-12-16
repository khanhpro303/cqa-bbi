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
          Mỗi chủ nhóm nhận riêng một tin có giá, kèm QR nếu đã cấu hình thanh toán.
          Người chưa xác thực chỉ nhận tin riêng này và bot không trò chuyện với họ.
          Bot vẫn chăm sóc khách đã xác thực và sẽ bỏ qua các phản hồi về tin báo đơn tự động.
        </p>

        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" role="alert">{{ error }}</v-alert>
        <v-alert v-for="warning in warnings" :key="warning" type="warning" variant="tonal" density="compact" class="mb-2">
          {{ warning }}
        </v-alert>
        <p v-if="status.guest_roster_unavailable" class="text-body-2 text-medium-emphasis mb-3">
          Chưa tải được danh sách thành viên Zalo mới nhất để chọn người nhận riêng.
        </p>

        <v-autocomplete
          v-model="selected"
          :items="customerItems"
          item-title="title"
          item-value="id"
          label="Chủ nhóm"
          :hint="`Tối đa ${max} người. Bỏ hết để nhóm thấy giá như trước.`"
          persistent-hint
          multiple
          chips
          closable-chips
          clearable
          :loading="loading"
          :disabled="saving || loading"
          no-data-text="Không có người nhận phù hợp trong nhóm"
          density="compact"
          variant="outlined"
          class="mb-3"
          data-testid="owners-select"
        />

        <div v-if="owners.length" class="text-caption font-weight-bold text-medium-emphasis mb-1">Gửi tin riêng qua</div>
        <div v-for="owner in owners" :key="owner.customer_id" class="d-flex align-center flex-wrap ga-2 py-1" data-testid="owner-reach">
          <v-icon size="18" :color="owner.reach.length ? 'success' : 'warning'">
            {{ owner.reach.length ? 'mdi-check-circle-outline' : 'mdi-alert-outline' }}
          </v-icon>
          <span class="text-body-2 font-weight-medium">
            {{ owner.name }}
            <span v-if="owner.private_only" class="text-caption text-medium-emphasis">(chỉ nhận tin riêng)</span>
          </span>
          <span class="text-caption text-grey">
            {{ owner.reach.length ? owner.reach.join(', ') : 'Chưa nhắn riêng được: CQA sẽ báo nhân viên (nhóm/người nhận handoff) để gửi tay' }}
          </span>
        </div>

        <details v-if="ownerPreview" class="mt-3" data-testid="owner-preview">
          <summary class="text-body-2 font-weight-medium cursor-pointer">Xem mẫu tin riêng từ AI Engines</summary>
          <template v-if="ownerPreview.created">
            <div class="text-caption text-medium-emphasis mt-2">Đơn mới</div>
            <div class="text-body-2 preview-message">{{ ownerPreview.created }}</div>
          </template>
          <template v-if="ownerPreview.updated">
            <div class="text-caption text-medium-emphasis mt-3">Đơn được sửa</div>
            <div class="text-body-2 preview-message">{{ ownerPreview.updated }}</div>
          </template>
        </details>
        <p v-else-if="status.preview_unavailable" class="text-body-2 text-medium-emphasis mt-3">
          Chưa dựng được bản xem trước từ cấu hình AI Engines.
        </p>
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
  private_only: boolean
}
interface OwnerCandidate {
  id: string
  name: string
  customer_code?: string
  private_only: boolean
}
interface OwnersResponse {
  owners: OwnerView[]
  candidates: OwnerCandidate[]
  max: number
  preview: Partial<Record<'created' | 'updated', string>> | null
  status: Partial<{
    watch_enabled: boolean
    owner_notify_enabled: boolean
    payment_qr: boolean
    guest_roster_unavailable: boolean
    preview_unavailable: boolean
  }>
}

const props = defineProps<{ modelValue: boolean; tenantId: string; group: { id: string; name: string } | null }>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; saved: [string, number] }>()

const owners = ref<OwnerView[]>([])
const candidates = ref<OwnerCandidate[]>([])
const selected = ref<string[]>([])
const status = ref<OwnersResponse['status']>({})
const preview = ref<OwnersResponse['preview']>(null)
const max = ref(10)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
let request = 0

const customerItems = computed(() => candidates.value.map(candidate => ({
  id: candidate.id,
  title: [candidate.name, candidate.customer_code, candidate.private_only ? 'Chỉ nhận tin riêng' : 'Đã xác thực']
    .filter(Boolean).join(' · '),
})))
const ownerPreview = computed(() => {
  const created = preview.value?.created?.trim() ?? ''
  const updated = preview.value?.updated?.trim() ?? ''
  return created || updated ? { created, updated } : null
})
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
  candidates.value = data.candidates ?? []
  selected.value = owners.value.map(o => o.customer_id)
  status.value = data.status ?? {}
  preview.value = data.preview ?? null
  max.value = data.max ?? max.value
}

function clearLoadedGroup() {
  owners.value = []
  candidates.value = []
  selected.value = []
  status.value = {}
  preview.value = null
}

async function load() {
  const group = props.group
  if (!group || !props.tenantId) return
  const current = ++request
  clearLoadedGroup()
  loading.value = true
  error.value = ''
  try {
    const ownersRes = await api.get<OwnersResponse>(`/tenants/${props.tenantId}/crm/groups/${group.id}/owners`)
    if (current !== request) return
    apply(ownersRes.data)
  } catch (err) {
    if (current === request) error.value = message(err, 'Không tải được chủ nhóm.')
  } finally {
    if (current === request) loading.value = false
  }
}

async function save() {
  const group = props.group
  if (!group) return
  const current = request
  const tenantId = props.tenantId
  const kinds = new Map<string, boolean>([
    ...candidates.value.map(candidate => [candidate.id, candidate.private_only] as const),
    ...owners.value.map(owner => [owner.customer_id, owner.private_only] as const),
  ])
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<OwnersResponse>(`/tenants/${tenantId}/crm/groups/${group.id}/owners`, {
      customer_ids: selected.value.filter(id => kinds.get(id) === false),
      guest_ids: selected.value.filter(id => kinds.get(id) === true),
    })
    if (current !== request || props.group?.id !== group.id || props.tenantId !== tenantId) return
    apply(data)
    emit('saved', group.id, owners.value.length)
  } catch (err) {
    if (current === request && props.group?.id === group.id && props.tenantId === tenantId) {
      error.value = message(err, 'Không lưu được chủ nhóm.')
    }
  } finally {
    saving.value = false
  }
}

watch(() => [props.modelValue, props.tenantId, props.group?.id] as const, ([open]) => {
  if (open) {
    load()
    return
  }
  request++
  loading.value = false
  error.value = ''
  clearLoadedGroup()
}, { immediate: true })
</script>

<style scoped>
.preview-message {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
