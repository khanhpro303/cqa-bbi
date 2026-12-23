<template>
  <div>
    <h3 class="text-h6 mb-2">{{ $t('job_wizard_step_output') }}</h3>
    <div v-if="eventMode" class="text-body-2 text-grey-darken-1 mb-4">Chọn nơi nhận tin báo. Bấm "Test gửi" ở từng nơi nhận để chắc chắn gửi được.</div>
    <div v-else class="text-body-2 text-grey-darken-1 mb-4">Cấu hình nơi nhận kết quả phân tích. Bỏ qua nếu chỉ muốn xem trên hệ thống.</div>

    <v-switch
      v-if="!eventMode"
      v-model="notifyOnError"
      label="Gửi thông báo khi tác vụ chạy lỗi"
      color="primary"
      density="compact"
      hide-details
      class="mb-2"
    />
    <div v-if="!eventMode" class="text-caption text-grey mb-4">Khi tác vụ chạy lỗi, gửi cảnh báo tới tất cả đầu ra đã cấu hình bên dưới (Telegram / Email / Zalo).</div>
    <NotificationRouteStatus :tenant-id="tenantId" :statuses="providerStatuses" :loading="routesLoading" :failed="routeLoadError" @retry="loadRoutes" />

    <v-card v-for="(output, idx) in outputs" :key="idx" variant="outlined" class="pa-4 mb-3">
      <div class="d-flex align-center mb-3">
        <v-chip :color="outputBrand(output).color" variant="tonal" size="small">
          <NotificationProviderIcon :provider="outputBrand(output).kind" :size="15" variant="mark" class="mr-2" />
          {{ outputBrandLabel(output) }}
        </v-chip>
        <v-chip v-if="testPassed[idx]" color="success" variant="tonal" size="x-small" class="ml-2">
          <v-icon start size="x-small">mdi-check</v-icon>
          Đã test
        </v-chip>
        <v-spacer />
        <v-btn icon="mdi-close" size="x-small" variant="text" @click="removeOutput(idx)" />
      </div>

      <v-select
        :model-value="deliverySelection(output)"
        :items="deliveryItems(output)"
        label="Đường gửi"
        density="compact"
        class="mb-2"
        :loading="routesLoading"
        @update:model-value="selectDelivery(output, idx, $event)"
      >
        <template #selection="{ item }">
          <div class="d-flex align-center ga-2 text-truncate">
            <NotificationProviderIcon
              v-if="item.provider"
              :provider="item.provider"
              :size="16"
              variant="mark"
            />
            <span class="text-truncate">{{ item.title }}</span>
          </div>
        </template>
        <template #item="{ props: itemProps, item }">
          <v-list-item v-bind="itemProps" :title="undefined">
            <template v-if="item.provider" #prepend>
              <NotificationProviderIcon :provider="item.provider" :size="18" variant="mark" class="mr-3" />
            </template>
            <v-list-item-title>{{ item.title }}</v-list-item-title>
          </v-list-item>
        </template>
      </v-select>

      <!-- Zalo -->
      <template v-if="output.type === 'zalo'">
        <v-select
          v-model="output.channel_id"
          :items="zaloChannelOptions"
          :loading="loadingZaloRefs"
          label="Kênh Zalo"
          density="compact"
          class="mb-2"
          :no-data-text="loadingZaloRefs ? 'Đang tải…' : 'Chưa có kênh Zalo đang hoạt động'"
          hint="Chọn tài khoản gửi tin vào nhóm"
          persistent-hint
          @update:model-value="onZaloChannelChange(output, idx)"
        />
        <v-select
          v-model="output.group_id"
          :items="groupOptionsFor(output.channel_id)"
          :loading="loadingZaloRefs"
          :disabled="!output.channel_id"
          label="Nhóm Zalo nhận tin"
          density="compact"
          :no-data-text="loadingZaloRefs ? 'Đang tải…' : zaloGroupError[output.channel_id || ''] || 'Chưa có nhóm khả dụng trên kênh này'"
          :hint="personalChannels.has(output.channel_id || '') ? 'Chỉ hiện nhóm nội bộ đã xác nhận. Quản lý tại Kênh chat → Sửa kênh → Nhóm.' : 'Chọn nhóm đã liên kết trong CRM.'"
          persistent-hint
          @update:model-value="resetTest(idx)"
        />
      </template>

      <!-- Tenant notification route -->
      <v-alert v-else-if="isLegacyOutput(output)" type="info" variant="tonal" density="compact" class="mb-3">
        Đầu ra này đang dùng cấu hình riêng đã lưu. Chọn đường gửi mới để chuyển sang cấu hình dùng chung.
      </v-alert>

      <!-- Template -->
      <v-divider class="my-3" />
      <v-select
        v-if="!eventMode"
        v-model="output.template"
        :items="[{ title: 'Mặc định — Gửi tóm tắt kết quả + danh sách vấn đề', value: 'default' }, { title: 'Tùy chỉnh — Tự soạn nội dung gửi', value: 'custom' }]"
        label="Template gửi"
        density="compact"
        class="mb-2"
        @update:model-value="(val: string) => { if (val === 'custom' && !output.custom_template) output.custom_template = getDefaultTemplate(output.type) }"
      />
      <template v-if="!eventMode && output.template === 'custom'">
        <v-textarea
          v-model="output.custom_template"
          label="Nội dung template tùy chỉnh"
          rows="6"
          density="compact"
          class="font-mono mb-2"
          style="font-size: 13px;"
        />
        <v-alert type="info" variant="tonal" density="compact" class="mb-2">
          <div class="text-caption" style="white-space: pre-line;">{{ templateHelpText }}</div>
        </v-alert>
        <v-btn variant="text" size="x-small" color="primary" @click="output.custom_template = getDefaultTemplate(output.type)">
          <v-icon start size="small">mdi-restore</v-icon>
          Khôi phục mặc định
        </v-btn>
      </template>

      <!-- Test + Status -->
      <div class="d-flex flex-wrap align-center ga-2 mt-3">
        <v-btn
          variant="outlined"
          size="small"
          color="primary"
          :loading="testingOutput === output"
          :disabled="!!testingOutput || !isOutputTestable(output) || !isOutputValid(output)"
          @click="testSend(idx)"
        >
          <v-icon start size="small">mdi-send-check</v-icon>
          Test gửi
        </v-btn>
        <div v-if="output.type === 'zalo' && !testPassed[idx] && isOutputValid(output)" class="text-caption text-warning">
          Cần test gửi thành công trước khi tiếp tục
        </div>
      </div>
    </v-card>

    <v-btn variant="outlined" color="primary" @click="addOutput">
      <v-icon start>mdi-plus</v-icon>
      {{ $t('add_output') }}
    </v-btn>

    <!-- A failure can name several accounts to link: it stays long enough to read. -->
    <v-snackbar v-model="snackbar" :color="snackColor" :timeout="snackColor === 'error' ? 12000 : 3000">
      {{ snackText }}
      <template #actions>
        <v-btn variant="text" @click="snackbar = false">Đóng</v-btn>
      </template>
    </v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import NotificationProviderIcon from '../settings/NotificationProviderIcon.vue'
import NotificationRouteStatus from '../settings/NotificationRouteStatus.vue'
import { routeOptions, useNotificationRoutes, type NotificationRouteOption } from '../../composables/useNotificationRoutes'
import { isInternalGroup, type PersonalZaloHandoverGroup } from '../channels/personalZaloGroupSettings'
import { channelTypeLabel } from '../../utils/channel'
import type { Channel } from '../../stores/channels'
import { resolveOutputBrand } from '../../utils/notificationProvider'

const route = useRoute()
const { t } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)
const form = defineModel<Record<string, any>>('form', { required: true })
// eventMode: outputs of an event job (e.g. SePay transfer notices), whose
// text comes from an AI Engine message template, not from per-output templates.
defineProps<{ eventMode?: boolean }>()
const { routes, availableRoutes, providerStatuses, loading: routesLoading, loadError: routeLoadError, loadRoutes } = useNotificationRoutes(tenantId)

// Notify-on-error toggle (defaults to true when the job has no explicit value).
const notifyOnError = computed({
  get: () => form.value.notify_on_error !== false,
  set: (v: boolean) => { form.value.notify_on_error = v },
})

interface OutputItem {
  type: string
  route_id?: string
  bot_token?: string
  chat_id?: string
  smtp_host?: string
  smtp_port?: number
  smtp_user?: string
  smtp_pass?: string
  from?: string
  to?: string
  channel_id?: string
  group_id?: string
  template?: string
  custom_template?: string
}

function outputBrand(output: OutputItem) {
  return resolveOutputBrand(output, routes.value)
}

function outputBrandLabel(output: OutputItem): string {
  const brand = outputBrand(output)
  if (brand.kind === 'telegram') return t('output_telegram')
  if (brand.kind === 'email') return t('output_email')
  return brand.label
}

const templateHelpText = `Biến có thể dùng:
{{job_name}} — Tên công việc | {{total}} — Tổng cuộc chat | {{passed}} — Số đạt | {{failed}} — Số không đạt | {{issues}} — Số vấn đề
{{content}} — Nội dung đánh giá chi tiết | {{link}} — Link xem trên hệ thống`

function getDefaultTemplate(outputType: string) {
  // Zalo group messages are plain text — no HTML tags.
  if (outputType === 'zalo') {
    return `Kết quả phân tích: {{job_name}}

Tổng: {{total}} cuộc | Đạt: {{passed}} | Không đạt: {{failed}} | Vấn đề: {{issues}}

{{content}}

Xem chi tiết: {{link}}`
  }
  const linkLine = outputType === 'email'
    ? `<a href="{{link}}">Xem chi tiết trên hệ thống</a>`
    : `Xem chi tiết: {{link}}`
  return `<b>Kết quả phân tích: {{job_name}}</b>

Tổng: {{total}} cuộc | Đạt: {{passed}} | Không đạt: {{failed}} | Vấn đề: {{issues}}

{{content}}

${linkLine}`
}

type ZaloOption = { title: string; value: string }
type CRMGroup = PersonalZaloHandoverGroup & { id: string; name: string; channel_id?: string; zalo_group_id?: string }
const zaloChannelOptions = ref<ZaloOption[]>([])
const personalChannels = ref(new Set<string>())
const zaloGroups = ref<Record<string, ZaloOption[]>>({})
const zaloGroupError = ref<Record<string, string>>({})
const loadingZaloRefs = ref(false)

async function loadZaloRefs() {
  loadingZaloRefs.value = true
  const base = `/tenants/${tenantId.value}`
  try {
    const { data } = await api.get(base + '/channels')
    const channels: Channel[] = (Array.isArray(data) ? data : data?.data ?? [])
    const active = channels.filter(c => c.is_active && (c.channel_type === 'zalo_oa' || c.channel_type === 'personal_zalo_import'))
    personalChannels.value = new Set(active.filter(c => c.channel_type === 'personal_zalo_import').map(c => c.id))
    zaloChannelOptions.value = active.map(c => ({ title: `${c.name} · ${channelTypeLabel(c.channel_type, t)}`, value: c.id }))
    const oaGroups = active.some(c => c.channel_type === 'zalo_oa') ? api.get(base + '/crm/groups') : null
    await Promise.all(active.map(async c => {
      try {
        if (personalChannels.value.has(c.id)) {
          const { data } = await api.get<{id: string; name: string}[]>(`${base}/jobs/personal-zalo/${c.id}/groups`)
          zaloGroups.value[c.id] = data.map(g => ({ title: g.name, value: g.id }))
        } else {
          const data = (await oaGroups)?.data
          const groups: CRMGroup[] = Array.isArray(data) ? data : data?.data ?? []
          zaloGroups.value[c.id] = groups.filter(g => isInternalGroup(g) && (!g.channel_id || g.channel_id === c.id))
            .map(g => ({ title: g.name, value: g.id }))
        }
      } catch {
        zaloGroupError.value[c.id] = 'Không tải được nhóm của kênh này'
      }
    }))
  } catch {
    zaloChannelOptions.value = []
  } finally {
    loadingZaloRefs.value = false
  }
}

function groupOptionsFor(channelId?: string): ZaloOption[] {
  return channelId ? zaloGroups.value[channelId] ?? [] : []
}

function onZaloChannelChange(output: OutputItem, idx: number) {
  // Even identical thread IDs must be explicitly reselected on another account.
  output.group_id = ''
  resetTest(idx)
}

function routeType(provider: NotificationRouteOption['provider']): string {
  return provider === 'telegram' ? 'telegram' : 'email'
}

function deliveryItems(output: OutputItem) {
  const items = routeOptions(routes.value, output.route_id)
  items.push({ title: 'Nhóm Zalo · OA hoặc cá nhân', value: '__zalo__', provider: 'zalo', props: { disabled: false } })
  if (isLegacyOutput(output)) {
    items.unshift({
      title: `Cấu hình riêng cũ · ${output.type === 'telegram' ? 'Telegram' : 'SMTP'}`,
      value: '__legacy__',
      provider: output.type === 'telegram' ? 'telegram' : 'smtp',
      props: { disabled: false },
    })
  }
  return items
}

function isLegacyOutput(output: OutputItem): boolean {
  if (output.type === 'zalo' || output.route_id) return false
  return !!(output.bot_token || output.chat_id || output.smtp_host || output.smtp_port || output.smtp_user || output.smtp_pass || output.from || output.to)
}

function clearInlineCredentials(output: OutputItem) {
  delete output.bot_token
  delete output.chat_id
  delete output.smtp_host
  delete output.smtp_port
  delete output.smtp_user
  delete output.smtp_pass
  delete output.from
  delete output.to
}

function deliverySelection(output: OutputItem) {
  if (isLegacyOutput(output)) return '__legacy__'
  if (output.type === 'zalo') return '__zalo__'
  return output.route_id || null
}

function selectDelivery(output: OutputItem, idx: number, selection?: string) {
  if (!selection || selection === '__legacy__') return
  if (selection === '__zalo__') {
    clearInlineCredentials(output)
    delete output.route_id
    output.type = 'zalo'
    resetTest(idx)
    return
  }
  const selected = availableRoutes.value.find(route => route.id === selection)
  if (!selected) return
  output.type = routeType(selected.provider)
  output.route_id = selection
  delete output.channel_id
  delete output.group_id
  clearInlineCredentials(output)
  resetTest(idx)
}

const outputs = ref<OutputItem[]>([])
const testingOutput = ref<OutputItem | null>(null)
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')
const testPassed = ref<boolean[]>([])
const savedRouteIDs = new WeakMap<OutputItem, string>()
const internalUpdate = ref(false)

function isOutputValid(output: OutputItem): boolean {
  if (output.type === 'zalo') {
    return !!(output.channel_id?.trim() && output.group_id?.trim())
  }
  if (output.route_id) {
    return availableRoutes.value.some(route => route.id === output.route_id && routeType(route.provider) === output.type)
  }
  return isLegacyOutput(output)
}

function isOutputTestable(output: OutputItem): boolean {
  return output.type === 'zalo' || !!output.route_id
}

function resetTest(idx: number) {
  testPassed.value[idx] = false
  snackbar.value = false
  syncValidation()
}

// Sync validation state to parent form
function syncValidation() {
  const allPassed = outputs.value.every((output, i) => {
    if (output.route_id) return savedRouteIDs.get(output) === output.route_id || isOutputValid(output)
    return output.type === 'zalo' ? testPassed.value[i] : isLegacyOutput(output)
  })
  form.value.outputs_validated = allPassed
}

watch([availableRoutes, routesLoading], syncValidation)

function tryParseOutputs() {
  if (outputs.value.length > 0) return
  if (form.value.outputs && form.value.outputs !== '[]') {
    try {
      const parsed = JSON.parse(form.value.outputs)
      if (Array.isArray(parsed) && parsed.length > 0) {
        internalUpdate.value = true
        outputs.value = parsed.map((o: any) => ({ ...o, template: o.template || 'default' }))
        for (const output of outputs.value) {
          if (output.route_id) savedRouteIDs.set(output, output.route_id)
        }
        testPassed.value = outputs.value.map(output => output.type === 'zalo')
        syncValidation()
      }
    } catch { /* ignore */ }
  }
}

onMounted(() => {
  tryParseOutputs()
  syncValidation()
  loadZaloRefs()
})

watch(() => form.value.outputs, () => {
  if (!internalUpdate.value) tryParseOutputs()
  internalUpdate.value = false
})

watch(outputs, (val) => {
  internalUpdate.value = true
  form.value.outputs = JSON.stringify(val)
  // Ensure testPassed array matches length
  while (testPassed.value.length < val.length) testPassed.value.push(false)
  syncValidation()
}, { deep: true })

function addOutput() {
  const route = availableRoutes.value[0]
  outputs.value.push(route
    ? { type: routeType(route.provider), route_id: route.id, template: 'default' }
    : { type: 'zalo', channel_id: '', group_id: '', template: 'default' })
  testPassed.value.push(false)
  syncValidation()
}

function removeOutput(idx: number) {
  outputs.value.splice(idx, 1)
  testPassed.value.splice(idx, 1)
  syncValidation()
}

function outputTestPayload(output: OutputItem) {
  if (output.type === 'zalo') return { type: output.type, channel_id: output.channel_id, group_id: output.group_id }
  return { type: output.type, route_id: output.route_id }
}

async function testSend(idx: number) {
  const output = outputs.value[idx]
  if (testingOutput.value || !output || !isOutputTestable(output) || !isOutputValid(output)) return
  const targetTenant = tenantId.value
  const payload = outputTestPayload(output)
  testingOutput.value = output
  snackbar.value = false
  let success = false
  let message: string
  try {
    await api.post(`/tenants/${targetTenant}/test-output`, payload)
    success = true
    message = 'Đường gửi đã tiếp nhận thông báo thử.'
  } catch (err: any) {
    message = err.response?.data?.error || 'Gửi thất bại'
  } finally {
    testingOutput.value = null
  }
  const currentIdx = outputs.value.indexOf(output)
  if (currentIdx < 0 || targetTenant !== tenantId.value || !isOutputTestable(output) ||
    JSON.stringify(payload) !== JSON.stringify(outputTestPayload(output))) return

  snackText.value = message
  snackColor.value = success ? 'success' : 'error'
  snackbar.value = true
  testPassed.value[currentIdx] = success
  syncValidation()
}
</script>
