<template>
  <v-card class="pa-6 mb-6" data-testid="cloudify-order-watch">
    <!-- Header with status icon, title, Quét ngay button, and config button -->
    <div class="d-flex align-center mb-2">
      <v-icon :color="statusColor" class="mr-2">mdi-package-variant-closed</v-icon>
      <div class="text-subtitle-1 font-weight-bold flex-grow-1">Báo đơn hàng Cloudify cho khách qua Zalo</div>
      <v-btn
        size="small"
        variant="tonal"
        color="primary"
        class="mr-2"
        :loading="polling"
        :disabled="!form.watch_enabled"
        prepend-icon="mdi-refresh"
        @click="pollNow"
      >
        Quét ngay
      </v-btn>
      <v-btn
        icon="mdi-cog-outline"
        size="small"
        variant="text"
        color="primary"
        title="Cấu hình chi tiết"
        aria-haspopup="dialog"
        @click="openPanel"
      />
    </div>

    <div class="text-body-2 text-grey-darken-1 mb-3">
      Tự động quét đơn hàng Cloudify và gửi thông báo qua Zalo cho khách hàng.
    </div>

    <v-alert v-if="error || loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ error || loadError }}</v-alert>
    <v-alert v-if="data?.status.last_error" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="watch-error">
      {{ data.status.last_error }}
    </v-alert>

    <div v-if="data" class="text-caption text-grey mb-3" data-testid="watch-status">
      <template v-if="data.status.last_ok_at">
        Quét thành công lúc {{ fmt(data.status.last_ok_at) }} · {{ data.status.last_count }} đơn trong cửa sổ
      </template>
      <template v-else-if="form.watch_enabled">Đang chờ lần quét đầu tiên…</template>
      <template v-else>Chưa bật.</template>
    </div>

    <!-- Compact Toggles List -->
    <div class="d-flex flex-column ga-2 mt-2">
      <!-- Master watch toggle -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.watch_enabled ? 'primary' : 'grey'">mdi-radar</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Theo dõi đơn hàng Cloudify</div>
            <div class="text-caption text-grey">Quét đơn định kỳ để phát hiện đơn mới hoặc đổi trạng thái</div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.watch_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.watch_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.watch_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="saving"
            @update:model-value="save()"
          />
        </div>
      </div>

      <!-- Notify toggle -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.notify_enabled ? 'primary' : 'grey'">mdi-bell-ring-outline</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Nhắn Zalo cho khách khi có thay đổi</div>
            <div class="text-caption text-grey">Gửi tin nhắn vào nhóm Zalo gắn mã khách hàng của đơn</div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.notify_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.notify_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.notify_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="saving"
            data-testid="notify-switch"
            @update:model-value="save()"
          />
        </div>
      </div>

      <!-- Notify kinds toggles -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" color="primary">mdi-format-list-checks</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Loại sự kiện gửi thông báo</div>
            <div class="text-caption text-grey">{{ selectedKindsText }}</div>
          </div>
        </div>
        <div class="d-flex align-center ga-1 flex-wrap justify-end">
          <v-chip
            v-for="k in kindItems"
            :key="k.value"
            size="small"
            :color="form.notify_kinds.includes(k.value) ? 'primary' : undefined"
            :variant="form.notify_kinds.includes(k.value) ? 'flat' : 'outlined'"
            :disabled="saving"
            style="cursor: pointer;"
            @click="toggleKind(k.value)"
          >
            {{ k.title }}
          </v-chip>
        </div>
      </div>
    </div>

    <!-- Bottom link to detail config panel -->
    <div class="d-flex align-center justify-space-between mt-3 pt-1">
      <span class="text-caption text-grey">
        Nhấn biểu tượng <v-icon size="14">mdi-cog-outline</v-icon> để chỉnh mẫu tin, VietQR, chu kỳ và webhook
      </span>
      <v-btn
        size="small"
        variant="text"
        color="primary"
        append-icon="mdi-arrow-right"
        aria-haspopup="dialog"
        @click="openPanel"
      >
        Cấu hình chi tiết
      </v-btn>
    </div>
  </v-card>

  <v-dialog
    v-model="panelOpen"
    :width="540"
    max-width="100%"
    height="100%"
    max-height="100%"
    :opacity="0.12"
    transition="slide-x-reverse-transition"
    class="cloudify-settings-dialog justify-end"
    content-class="cloudify-settings-panel bg-surface border-s elevation-6"
    aria-labelledby="cloudify-settings-title"
    @after-leave="panelActivator?.focus({ preventScroll: true })"
  >
    <div class="d-flex align-center flex-shrink-0 pa-4 pb-2 border-b">
      <v-icon start color="primary" class="mr-2">mdi-package-variant-closed</v-icon>
      <h2 id="cloudify-settings-title" class="text-subtitle-1 font-weight-bold flex-grow-1">Cấu hình báo đơn hàng Cloudify</h2>
      <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng cấu hình Cloudify" @click="panelOpen = false" />
    </div>

    <div class="cloudify-settings-body pa-4 flex-grow-1 overflow-y-auto">
      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">1. Chu kỳ &amp; Phạm vi quét</h3>
        <CloudifySettingsHelp title="Chu kỳ và phạm vi quét">
          CQA quét đơn trong khoảng ngày đã chọn để phát hiện đơn mới hoặc đơn đổi trạng thái. Lần quét đầu tiên chỉ ghi nhận thay đổi.
        </CloudifySettingsHelp>
      </div>
      <v-row dense class="mb-3">
        <v-col cols="12" sm="6">
          <v-text-field
            v-model.number="form.poll_seconds"
            type="number"
            min="15"
            max="3600"
            label="Chu kỳ quét (giây)"
            density="compact"
            variant="outlined"
          />
        </v-col>
        <v-col cols="12" sm="6">
          <v-text-field
            v-model.number="form.window_days"
            type="number"
            min="1"
            max="60"
            label="Quét đơn trong (ngày)"
            density="compact"
            variant="outlined"
          />
        </v-col>
        <v-col cols="12">
          <v-select
            v-model="form.notify_kinds"
            :items="kindItems"
            multiple
            chips
            closable-chips
            label="Sự kiện thông báo"
            density="compact"
            variant="outlined"
          />
        </v-col>
      </v-row>

      <v-divider class="my-4" />

      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">2. Mẫu tin nhắn Zalo</h3>
        <CloudifySettingsHelp title="Mẫu tin nhắn Zalo">
          Các biến dùng được gồm <code v-pre>{ma_don}</code>, <code v-pre>{khach_hang}</code>,
          <code v-pre>{trang_thai}</code>, <code v-pre>{trang_thai_cu}</code>, <code v-pre>{tong_tien}</code>
          và <code v-pre>{ngay}</code>. Để trống để dùng mẫu mặc định.
        </CloudifySettingsHelp>
      </div>

      <v-textarea
        v-model="form.template_created"
        rows="2"
        auto-grow
        label="Mẫu tin: đơn mới"
        density="compact"
        variant="outlined"
        class="mb-3"
      />
      <v-textarea
        v-model="form.template_status_changed"
        rows="2"
        auto-grow
        label="Mẫu tin: đổi trạng thái"
        density="compact"
        variant="outlined"
        class="mb-3"
      />
      <v-textarea
        v-model="form.template_updated"
        rows="2"
        auto-grow
        label="Mẫu tin: đơn được sửa"
        density="compact"
        variant="outlined"
        class="mb-3"
      />

      <v-divider class="my-4" />

      <CloudifyPaymentProfiles
        v-model:profiles="paymentProfiles"
        v-model:receipt-profile-id="receiptProfileId"
        :tenant-id="tenantId"
        :disabled="!data || saving"
      />

      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3" role="alert">
        {{ error }}
        <v-btn v-if="paymentConflict" variant="text" size="small" class="mt-1" @click="load()">
          Tải lại và bỏ bản nháp
        </v-btn>
      </v-alert>
      <div class="d-flex justify-end mt-3 mb-4">
        <v-btn color="primary" :loading="saving" :disabled="!data || saving" @click="save(true)" data-testid="save-watch">
          Lưu cấu hình
        </v-btn>
      </div>

      <v-divider class="my-4" />

      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">3. Webhook</h3>
        <CloudifySettingsHelp title="Webhook Cloudify">
          Nếu Cloudify hỗ trợ “Automated Action → Send Webhook Notification” cho đơn bán hàng, dán URL này vào đó.
          CQA đọc lại đơn ngay khi nhận tín hiệu.
        </CloudifySettingsHelp>
      </div>
      <div class="d-flex align-center ga-2 mb-4">
        <v-text-field
          :model-value="webhookUrl || (data?.webhook.has_secret ? 'Đã tạo. Tạo lại để xem URL mới.' : 'Chưa tạo')"
          readonly
          density="compact"
          variant="outlined"
          hide-details
          :append-inner-icon="webhookUrl ? 'mdi-content-copy' : undefined"
          @click:append-inner="copy"
        />
        <v-btn variant="tonal" :loading="rotating" @click="rotate">
          {{ data?.webhook.has_secret ? 'Tạo lại' : 'Tạo URL' }}
        </v-btn>
      </div>

      <v-divider class="my-4" />

      <h3 class="text-subtitle-2 font-weight-bold mb-2">4. Thay đổi gần đây</h3>
      <CloudifyOrderWatchEvents :events="data?.events ?? []" />

      <!-- Footer actions inside panel -->
      <div class="d-flex justify-end ga-2 mt-6 pt-3 border-t">
        <v-btn variant="tonal" color="grey" @click="panelOpen = false">
          Đóng
        </v-btn>
        <v-btn color="primary" :loading="saving" :disabled="!data || saving" @click="save(true)">
          Lưu cấu hình
        </v-btn>
      </div>
    </div>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, shallowRef, reactive, computed, onMounted } from 'vue'
import { isAxiosError } from 'axios'
import api from '../api'
import CloudifyOrderWatchEvents, { type CloudifyWatchEvent } from './CloudifyOrderWatchEvents.vue'
import CloudifyPaymentProfiles, { type CloudifyPaymentProfile } from './CloudifyPaymentProfiles.vue'
import CloudifySettingsHelp from './CloudifySettingsHelp.vue'
import { useTenantEventRefresh } from '../composables/useTenantEvents'

const props = defineProps<{ tenantId: string }>()

interface WatchData {
  settings: Record<string, any> & Partial<{
    payment_profiles: CloudifyPaymentProfile[]
    receipt_payment_profile_id: string
    payment_profiles_revision: string
  }>
  status: { seeded_at: string | null; last_poll_at: string | null; last_ok_at: string | null; last_error: string; last_count: number }
  webhook: { has_secret: boolean; path: string }
  events: CloudifyWatchEvent[]
}

const kindItems = [
  { title: 'Đơn mới', value: 'created' },
  { title: 'Đổi trạng thái', value: 'status_changed' },
  { title: 'Đơn được sửa', value: 'updated' },
]
const data = ref<WatchData | null>(null)
const form = reactive<Record<string, any>>({
  watch_enabled: false, notify_enabled: false, notify_kinds: ['created', 'status_changed'], window_days: 7, poll_seconds: 30,
  template_created: '', template_status_changed: '', template_updated: '',
})
const paymentProfiles = ref<CloudifyPaymentProfile[]>([])
const receiptProfileId = ref('')
let savedPayment = ''
let paymentRevision = ''
const paymentConflict = ref(false)
const error = ref('')
const loadError = ref('')
const saving = ref(false)
const polling = ref(false)
const rotating = ref(false)
const webhookUrl = ref('')
const panelOpen = ref(false)
const panelActivator = shallowRef<HTMLElement>()

function openPanel(event: MouseEvent) {
  panelActivator.value = event.currentTarget as HTMLElement
  panelOpen.value = true
}

const statusColor = computed(() => {
  if (!data.value?.settings.watch_enabled) return 'grey'
  return data.value.status.last_error ? 'warning' : 'success'
})

const selectedKindsText = computed(() => {
  if (!form.notify_kinds || form.notify_kinds.length === 0) return 'Chưa chọn loại nào'
  if (form.notify_kinds.length === kindItems.length) return 'Tất cả loại sự kiện'
  return form.notify_kinds.map((k: string) => kindItems.find(item => item.value === k)?.title || k).join(', ')
})

function toggleKind(kind: string) {
  const idx = form.notify_kinds.indexOf(kind)
  if (idx >= 0) {
    form.notify_kinds.splice(idx, 1)
  } else {
    form.notify_kinds.push(kind)
  }
  save()
}

function normalizePayment(profiles: CloudifyPaymentProfile[], receiptId: string) {
  return {
    payment_profiles: profiles.map(profile => ({
      id: profile.id,
      name: profile.name.trim(),
      description: profile.description.trim(),
      bankBin: profile.bankBin.trim(),
      accountNo: profile.accountNo.trim(),
      accountName: profile.accountName.trim(),
    })),
    receipt_payment_profile_id: receiptId,
  }
}

function apply(d: WatchData, syncPayment = true) {
  data.value = d
  const {
    payment_profiles, receipt_payment_profile_id, payment_profiles_revision,
    payment_bank_bin: _bank, payment_account_no: _account, payment_account_name: _name, ...watchSettings
  } = d.settings
  Object.assign(form, watchSettings)
  if (syncPayment) {
    const payment = normalizePayment(payment_profiles ?? [], receipt_payment_profile_id ?? '')
    savedPayment = JSON.stringify(payment)
    paymentProfiles.value = payment.payment_profiles
    receiptProfileId.value = payment.receipt_payment_profile_id
    paymentRevision = payment_profiles_revision ?? ''
    if (paymentConflict.value) error.value = ''
    paymentConflict.value = false
  }
}

function fmt(s: string | null) {
  return s ? new Date(s).toLocaleString() : ''
}

function message(err: any, fallback: string) {
  return err?.response?.data?.error || fallback
}

let watchRequest = 0
let appliedWatchRequest = 0
let settingsRevision = 0

async function load(syncForm = true) {
  if (!props.tenantId) return
  const tenantID = props.tenantId
  const request = ++watchRequest
  const revision = settingsRevision
  try {
    const { data: d } = await api.get<WatchData>(`/tenants/${tenantID}/cloudify-orders`)
    if (tenantID !== props.tenantId || request < appliedWatchRequest) return
    appliedWatchRequest = request
    if (data.value && revision !== settingsRevision) {
      data.value = { ...data.value, status: d.status, events: d.events }
    } else if (syncForm || !data.value) apply(d)
    else data.value = d
    loadError.value = ''
  } catch (err) {
    if (tenantID === props.tenantId && request >= appliedWatchRequest && (syncForm || !data.value)) {
      loadError.value = message(err, 'Không tải được cấu hình báo đơn hàng.')
    }
  }
}

useTenantEventRefresh(() => props.tenantId, 'cloudify_orders_updated', () => load(false))

async function save(fromDialog = false) {
  if (saving.value) return
  const payment = normalizePayment(paymentProfiles.value, receiptProfileId.value)
  const includePayment = fromDialog && JSON.stringify(payment) !== savedPayment
  saving.value = true
  error.value = ''
  const request = ++watchRequest
  try {
    const { data: d } = await api.put<WatchData>(`/tenants/${props.tenantId}/cloudify-orders`, {
      ...form,
      window_days: Number(form.window_days),
      poll_seconds: Number(form.poll_seconds),
      ...(includePayment ? { ...payment, payment_profiles_revision: paymentRevision } : {}),
    })
    settingsRevision++
    if (data.value && appliedWatchRequest > request) {
      apply({ ...d, status: data.value.status, events: data.value.events }, fromDialog)
    } else {
      appliedWatchRequest = request
      apply(d, fromDialog)
    }
  } catch (err) {
    paymentConflict.value = includePayment && isAxiosError(err) && err.response?.status === 409
    error.value = message(err, 'Không lưu được cấu hình.')
  } finally {
    saving.value = false
  }
}

async function pollNow() {
  polling.value = true
  try {
    await api.post(`/tenants/${props.tenantId}/cloudify-orders/poll`)
  } catch (err) {
    error.value = message(err, 'Không gửi được yêu cầu quét.')
  } finally {
    polling.value = false
  }
}

async function rotate() {
  rotating.value = true
  try {
    const { data: d } = await api.post(`/tenants/${props.tenantId}/cloudify-orders/webhook-secret`)
    webhookUrl.value = window.location.origin + d.path
    settingsRevision++
    if (data.value) data.value.webhook.has_secret = true
  } catch (err) {
    error.value = message(err, 'Không tạo được URL webhook.')
  } finally {
    rotating.value = false
  }
}

function copy() {
  if (webhookUrl.value) navigator.clipboard?.writeText(webhookUrl.value)
}

onMounted(load)

defineExpose({ load })
</script>

<style scoped>
.cloudify-settings-dialog :deep(.cloudify-settings-panel) {
  margin: 0;
}

.cloudify-settings-body {
  overscroll-behavior: contain;
}

.toggle-row {
  background-color: rgba(128, 128, 128, 0.05);
  transition: background-color 0.2s ease;
}
.toggle-row:hover {
  background-color: rgba(128, 128, 128, 0.09);
}
</style>
