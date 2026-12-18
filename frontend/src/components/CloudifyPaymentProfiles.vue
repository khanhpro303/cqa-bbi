<template>
  <section aria-labelledby="cloudify-order-payment-heading">
    <div class="d-flex align-center justify-space-between ga-2 mb-2">
      <div class="d-flex align-center ga-1">
        <h3 id="cloudify-order-payment-heading" class="text-subtitle-2 font-weight-bold">VietQR thanh toán</h3>
        <CloudifySettingsHelp title="VietQR thanh toán">
          <p class="mb-2">Khi bật báo đơn mới qua Zalo, phiếu dùng mã đã chọn, số tiền của đơn và mã khách hàng. Chọn “Gửi tin nhắn văn bản” để dùng mẫu tin.</p>
          <p class="mb-2">Mô tả lúc dùng từng mã để AI phân biệt tiền hàng và phí vận chuyển.</p>
          <p class="mb-2">Mã “phí giao hàng chi hộ” in trên VietQR gửi khách khi shop trả phí vận chuyển hộ (trang Vận chuyển), và là tài khoản ghi trên phiếu thu. Để trống thì dùng mã của phiếu xác nhận.</p>
          <p class="mb-2">VietQR nhận thông tin tài khoản và dữ liệu mẫu khi tạo ảnh xem trước.</p>
          <a href="https://www.vietqr.io/api-bank/demo" target="_blank" rel="noopener noreferrer" class="text-primary" aria-label="Tra cứu mã BIN ngân hàng (mở thẻ mới)">Tra cứu mã BIN ngân hàng</a>
        </CloudifySettingsHelp>
      </div>
      <v-btn
        size="small"
        variant="tonal"
        color="primary"
        prepend-icon="mdi-plus"
        :disabled="disabled || profiles.length >= 20"
        @click="addProfile"
        data-testid="add-vietqr-profile"
      >
        Thêm mã
      </v-btn>
    </div>

    <div v-if="profiles.length" class="purpose-grid mb-3">
      <v-select
        v-model="receiptProfileId"
        :items="receiptOptions"
        label="Dùng cho phiếu xác nhận"
        density="compact"
        variant="outlined"
        hide-details
        :disabled="disabled"
      />
      <v-select
        v-model="dropshipProfileId"
        :items="dropshipOptions"
        label="Dùng cho phí giao hàng chi hộ (dropship)"
        density="compact"
        variant="outlined"
        hide-details
        :disabled="disabled"
        data-testid="dropship-profile-select"
      />
    </div>

    <div v-if="profiles.length" class="d-flex flex-column ga-2">
      <v-sheet
        v-for="profile in profiles"
        :key="profile.id"
        border
        rounded="lg"
        class="profile-card"
        :class="{ 'profile-card--active': activeId === profile.id }"
        data-testid="vietqr-profile"
      >
        <div class="profile-header">
          <button
            type="button"
            class="d-flex align-center ga-2 text-left flex-grow-1 profile-toggle"
            :aria-expanded="activeId === profile.id"
            :aria-controls="'cloudify-vietqr-' + profile.id"
            @click="activeId = activeId === profile.id ? '' : profile.id"
          >
            <span class="profile-chevron-wrap" aria-hidden="true">
              <v-icon size="18" class="profile-chevron" :class="{ 'profile-chevron--open': activeId === profile.id }">
                mdi-chevron-right
              </v-icon>
            </span>
            <span class="profile-summary">
              <span class="d-block text-body-2 font-weight-medium text-truncate" :title="profile.name">{{ profile.name.trim() || 'Mã VietQR mới' }}</span>
              <span v-if="profile.description && activeId !== profile.id" class="d-block text-caption text-medium-emphasis text-truncate" :title="profile.description">
                {{ profile.description }}
              </span>
            </span>
          </button>
          <v-chip v-if="profile.id === receiptProfileId" size="x-small" color="primary" variant="tonal" class="flex-shrink-0">
            Phiếu xác nhận
          </v-chip>
          <v-chip v-if="profile.id === dropshipProfileId" size="x-small" color="teal" variant="tonal" class="flex-shrink-0" data-testid="dropship-profile-chip">
            Phí dropship
          </v-chip>
          <v-btn
            variant="text"
            size="small"
            color="primary"
            class="qr-preview-button flex-shrink-0"
            :disabled="disabled"
            :aria-label="'Xem trước ' + (profile.name.trim() || 'mã VietQR mới')"
            title="Xem trước VietQR"
            data-testid="preview-vietqr-profile"
            @click="openPreview(profile, $event)"
          >
            <v-icon size="18">mdi-qrcode-scan</v-icon>
            <span class="qr-preview-label ml-1">Xem trước</span>
          </v-btn>
        </div>

        <div v-show="activeId === profile.id" :id="'cloudify-vietqr-' + profile.id" class="pa-3 border-t profile-body">
          <fieldset :disabled="disabled" class="profile-fields">
            <legend class="d-sr-only">Thông tin mã VietQR</legend>
            <v-text-field
              v-model="profile.name"
              :id="'cloudify-vietqr-name-' + profile.id"
              label="Tên mã"
              placeholder="Ví dụ: Thu thêm phí vận chuyển"
              maxlength="80"
              density="compact"
              variant="outlined"
              hide-details
              required
            />
            <v-textarea
              v-model="profile.description"
              label="Mô tả ngữ cảnh sử dụng"
              placeholder="Ví dụ: Dùng khi đã xác nhận khách cần trả thêm phí vận chuyển."
              maxlength="240"
              rows="2"
              auto-grow
              density="compact"
              variant="outlined"
              hide-details
              required
            />
            <div class="profile-bank-fields">
              <v-text-field
                v-model="profile.bankBin"
                label="Mã BIN ngân hàng"
                placeholder="Ví dụ: 970436"
                inputmode="numeric"
                maxlength="6"
                density="compact"
                variant="outlined"
                hide-details
                required
              />
              <v-text-field
                v-model="profile.accountNo"
                label="Số tài khoản hoặc bí danh"
                autocomplete="off"
                maxlength="25"
                spellcheck="false"
                density="compact"
                variant="outlined"
                hide-details
                required
              />
            </div>
            <v-text-field
              v-model="profile.accountName"
              label="Tên chủ tài khoản"
              autocomplete="off"
              maxlength="50"
              density="compact"
              variant="outlined"
              hide-details
              required
            />
          </fieldset>
          <div class="d-flex justify-end mt-2">
            <v-btn variant="text" color="error" size="small" prepend-icon="mdi-trash-can-outline" :disabled="disabled" @click="removeProfile(profile.id)" data-testid="remove-vietqr-profile">
              Xóa mã
            </v-btn>
          </div>
        </div>
      </v-sheet>
    </div>
    <p v-else class="text-caption text-medium-emphasis">Chưa có mã VietQR.</p>
  </section>

  <v-dialog v-model="previewOpen" max-width="440" scrollable aria-labelledby="cloudify-vietqr-preview-title" @after-leave="previewActivator?.focus({ preventScroll: true })">
    <v-card data-testid="vietqr-preview">
      <v-card-title class="d-flex align-center justify-space-between">
        <h3 id="cloudify-vietqr-preview-title" class="text-subtitle-1 font-weight-bold">Xem trước VietQR</h3>
        <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng xem trước VietQR" @click="previewOpen = false" />
      </v-card-title>
      <v-card-text v-if="previewAccount" class="pt-0">
        <p class="text-body-2 font-weight-medium text-break">{{ previewAccount.accountName }}</p>
        <p class="text-caption text-medium-emphasis mb-3">BIN {{ previewAccount.bankBin }} · {{ previewAccount.accountNo }}</p>
        <form @submit.prevent="renderPreview">
          <div class="d-flex flex-column ga-2">
            <v-text-field v-model="sampleAmount" label="Số tiền mẫu (₫)" inputmode="numeric" maxlength="13" density="compact" variant="outlined" hide-details />
            <v-text-field v-model="sampleMemo" label="Nội dung mẫu" placeholder="Ví dụ: KH001" maxlength="25" density="compact" variant="outlined" hide-details />
          </div>
          <div class="d-flex justify-end mt-2">
            <v-btn type="submit" variant="tonal" color="primary" size="small" :disabled="previewLoading">Tạo lại mã</v-btn>
          </div>
        </form>
        <v-alert v-if="previewError" type="error" variant="tonal" density="compact" class="mt-3" role="alert">{{ previewError }}</v-alert>
        <div v-else-if="previewLoading" class="qr-preview-stage mt-3" role="status">
          <v-progress-circular indeterminate color="primary" size="26" class="mr-2" />
          Đang tạo mã VietQR…
        </div>
        <div v-else-if="previewUrl" class="qr-preview-stage mt-3">
          <img :src="previewUrl" class="qr-preview-image" alt="Mã VietQR xem trước" />
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
export interface CloudifyPaymentProfile {
  id: string
  name: string
  description: string
  bankBin: string
  accountNo: string
  accountName: string
}
</script>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import api from '../api'
import CloudifySettingsHelp from './CloudifySettingsHelp.vue'

const props = defineProps<{ tenantId: string; disabled: boolean }>()
const profiles = defineModel<CloudifyPaymentProfile[]>('profiles', { required: true })
const receiptProfileId = defineModel<string>('receiptProfileId', { required: true })
const dropshipProfileId = defineModel<string>('dropshipProfileId', { default: '' })
const activeId = ref('')
const receiptOptions = computed(() => [
  { title: 'Gửi tin nhắn văn bản', value: '' },
  ...profiles.value.map(profile => ({ title: profile.name.trim() || 'Mã VietQR mới', value: profile.id })),
])
const dropshipOptions = computed(() => [
  { title: 'Giống mã của phiếu xác nhận', value: '' },
  ...profiles.value.map(profile => ({ title: profile.name.trim() || 'Mã VietQR mới', value: profile.id })),
])

async function addProfile() {
  const id = crypto.randomUUID()
  profiles.value = [...profiles.value, { id, name: '', description: '', bankBin: '', accountNo: '', accountName: '' }]
  activeId.value = id
  await nextTick()
  document.getElementById('cloudify-vietqr-name-' + id)?.focus()
}

function removeProfile(id: string) {
  profiles.value = profiles.value.filter(profile => profile.id !== id)
  if (receiptProfileId.value === id) receiptProfileId.value = ''
  if (dropshipProfileId.value === id) dropshipProfileId.value = ''
}

type PreviewAccount = Pick<CloudifyPaymentProfile, 'bankBin' | 'accountNo' | 'accountName'>

const previewOpen = ref(false)
const previewActivator = shallowRef<HTMLElement>()
const previewAccount = ref<PreviewAccount>()
const previewError = ref('')
const previewLoading = ref(false)
const previewUrl = ref('')
const sampleAmount = ref('')
const sampleMemo = ref('')
let previewRequest: AbortController | undefined

function resetPreviewResult() {
  previewRequest?.abort()
  previewRequest = undefined
  if (previewUrl.value) URL.revokeObjectURL(previewUrl.value)
  previewUrl.value = ''
  previewError.value = ''
  previewLoading.value = false
}

function openPreview(profile: CloudifyPaymentProfile, event: MouseEvent) {
  previewActivator.value = event.currentTarget as HTMLElement
  previewAccount.value = {
    bankBin: profile.bankBin.trim(),
    accountNo: profile.accountNo.trim(),
    accountName: profile.accountName.trim(),
  }
  sampleAmount.value = ''
  sampleMemo.value = ''
  previewOpen.value = true
  void renderPreview()
}

async function renderPreview() {
  resetPreviewResult()
  if (!previewAccount.value) return
  const amount = sampleAmount.value.trim()
  if (amount && (!/^\d{1,13}$/.test(amount) || Number(amount) <= 0)) {
    previewError.value = 'Số tiền mẫu phải là số nguyên dương, tối đa 13 chữ số.'
    return
  }
  const request = new AbortController()
  previewRequest = request
  previewLoading.value = true
  try {
    const { data } = await api.post<Blob>(`/tenants/${props.tenantId}/cloudify-orders/vietqr-preview`, {
      ...previewAccount.value,
      ...(amount ? { amount: Number(amount) } : {}),
      memo: sampleMemo.value.trim(),
    }, { responseType: 'blob', signal: request.signal })
    if (request.signal.aborted) return
    if (!['image/svg+xml', 'image/png'].includes(data.type)) throw new Error('Unexpected VietQR response')
    previewUrl.value = URL.createObjectURL(data)
  } catch (error) {
    let detail = ''
    if (isAxiosError(error) && error.response?.data instanceof Blob) {
      detail = await error.response.data.text()
        .then(text => JSON.parse(text).error)
        .catch(() => '')
    }
    if (!request.signal.aborted) previewError.value = detail || 'Không tạo được mã VietQR. Vui lòng thử lại.'
  } finally {
    if (previewRequest === request) previewLoading.value = false
  }
}

watch([sampleAmount, sampleMemo], resetPreviewResult, { flush: 'sync' })
watch(previewOpen, isOpen => { if (!isOpen) resetPreviewResult() }, { flush: 'sync' })
onBeforeUnmount(resetPreviewResult)
</script>

<style scoped>
.purpose-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 12px;
}

.profile-card {
  overflow: hidden;
  background-color: rgb(var(--v-theme-surface));
  border-color: rgba(var(--v-border-color), var(--v-border-opacity));
  transition: border-color 0.2s ease, box-shadow 0.2s ease;
}

.profile-card--active {
  border-color: rgba(var(--v-theme-primary), 0.35);
}

.profile-header {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 8px;
  transition: background-color 0.2s ease;
}

.profile-card--active .profile-header {
  background-color: rgba(var(--v-theme-primary), 0.04);
}

.profile-toggle {
  appearance: none;
  -webkit-appearance: none;
  background: transparent;
  border: 0;
  margin: 0;
  padding: 6px 8px;
  border-radius: 8px;
  color: rgb(var(--v-theme-on-surface));
  font: inherit;
  cursor: pointer;
  min-width: 0;
  transition: background-color 0.18s ease;
}

.profile-toggle:hover {
  background-color: rgba(var(--v-theme-on-surface), 0.04);
}

.profile-toggle:focus-visible {
  outline: 2px solid rgba(var(--v-theme-primary), 0.55);
  outline-offset: 1px;
}

.profile-chevron-wrap {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border-radius: 999px;
  flex-shrink: 0;
  color: rgba(var(--v-theme-on-surface), 0.65);
  transition: background-color 0.18s ease, color 0.18s ease;
}

.profile-toggle:hover .profile-chevron-wrap {
  background-color: rgba(var(--v-theme-on-surface), 0.06);
  color: rgb(var(--v-theme-on-surface));
}

.profile-card--active .profile-chevron-wrap {
  background-color: rgba(var(--v-theme-primary), 0.12);
  color: rgb(var(--v-theme-primary));
}

.profile-chevron {
  transition: transform 0.2s ease;
}

.profile-chevron--open {
  transform: rotate(90deg);
}

.profile-summary {
  min-width: 0;
}

.profile-body {
  background-color: rgba(var(--v-theme-on-surface), 0.015);
}

.profile-fields {
  display: grid;
  gap: 10px;
  min-width: 0;
  border: 0;
}

.profile-bank-fields {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

@media (max-width: 420px) {
  .profile-bank-fields {
    grid-template-columns: minmax(0, 1fr);
  }

  .qr-preview-button {
    min-width: 36px;
    padding-inline: 0;
  }

  .qr-preview-label {
    display: none;
  }
}

.qr-preview-stage {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 150px;
}

.qr-preview-image {
  display: block;
  width: min(100%, 270px);
  max-height: 320px;
  object-fit: contain;
  background: white;
  border-radius: 4px;
}
</style>
