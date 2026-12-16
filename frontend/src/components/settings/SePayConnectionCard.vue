<template>
  <v-card class="pa-4 pa-sm-5">
    <div class="d-flex align-center flex-wrap ga-2">
      <h2 class="text-h6">{{ t('title') }}</h2>
      <v-chip v-if="connection" size="small" variant="tonal" :color="statusColor" role="status">
        {{ t(status) }}
      </v-chip>
    </div>
    <p class="text-body-2 text-medium-emphasis mt-2">{{ t('description') }}</p>
    <p v-if="connection?.connected && connection.company" class="text-body-2 mt-2">
      {{ t('company', { company: connection.company }) }}
    </p>

    <v-progress-linear v-if="pending === 'load'" indeterminate class="mt-3" :aria-label="$t('loading')" />
    <v-alert v-if="loadFailed" type="error" variant="tonal" density="compact" class="mt-3" role="alert">
      {{ t('loadFailed') }}
      <template #append>
        <v-btn variant="text" @click="loadConnection">{{ $t('retry') }}</v-btn>
      </template>
    </v-alert>
    <v-alert v-if="actionError" type="error" variant="tonal" density="compact" class="mt-3" role="alert">
      {{ t(actionError) }}
    </v-alert>

    <template v-if="connection && !loadFailed">
      <div class="mt-4">
        <p class="text-body-2 mb-2">{{ t('registerCallback') }}</p>
        <div class="d-flex align-start flex-wrap ga-2">
          <v-text-field
            :model-value="redirectURI"
            :label="t('callbackURL')"
            readonly
            hide-details
            density="compact"
            variant="outlined"
            class="flex-grow-1"
          />
          <v-btn variant="tonal" prepend-icon="mdi-content-copy" :disabled="!canAuthorize" @click="copyCallback">
            {{ t('copy') }}
          </v-btn>
        </div>
        <p v-if="copyStatus" class="text-caption mt-1" role="status">{{ t(copyStatus) }}</p>
        <p v-if="!canAuthorize" class="text-caption mt-1">{{ t('httpsRequired') }}</p>
      </div>

      <div v-if="!readonly" class="d-flex flex-wrap ga-2 mt-4">
        <v-btn
          color="primary"
          :loading="pending === 'authorize'"
          :disabled="!canAuthorize || pending !== null"
          @click="authorize"
        >{{ t(connection.connected || connection.reconnect_required ? 'reconnect' : 'connect') }}</v-btn>
        <v-btn
          v-if="connection.connected || connection.reconnect_required"
          color="error"
          variant="text"
          :loading="pending === 'disconnect'"
          :disabled="pending !== null"
          @click="disconnect"
        >{{ t('disconnect') }}</v-btn>
      </div>
    </template>
    <p v-if="pending === 'callback'" class="text-body-2 mt-3" role="status">{{ t('finishing') }}</p>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import api from '../../api'
import { sepayOAuthCallbackKeys } from '../../utils/sepay-oauth'

interface ConnectionStatus {
  connected: boolean
  company?: string
  reconnect_required?: boolean
}

const props = defineProps<{ tenantId: string; readonly?: boolean }>()
const route = useRoute()
const router = useRouter()
const { t } = useI18n({
  useScope: 'local',
  messages: {
    vi: {
      title: 'Kết nối SePay cho agent',
      description: 'Kết nối dùng chung trong workspace. Sau khi kết nối, bật Tra cứu SePay trong cấu hình của từng agent nội bộ dùng Native AI hoặc Langflow.',
      company: 'Công ty SePay {company}',
      connected: 'Đã kết nối',
      disconnected: 'Chưa kết nối',
      reconnectNeeded: 'Cần kết nối lại',
      connect: 'Kết nối SePay',
      reconnect: 'Kết nối lại SePay',
      disconnect: 'Ngắt kết nối',
      confirmDisconnect: 'Ngắt kết nối SePay của không gian làm việc này?',
      registerCallback: 'Trong SePay, vào AI Agent → Tạo kết nối → Khác → Giao diện (GUI). Lưu URL bên dưới cho client sepay-mcp, rồi quay lại đây để kết nối.',
      callbackURL: 'URL callback của CQA',
      copy: 'Sao chép URL',
      copied: 'Đã sao chép URL.',
      copyFailed: 'Hãy chọn và sao chép URL trong ô trên.',
      httpsRequired: 'Mở CQA qua HTTPS để kết nối SePay.',
      loadFailed: 'Chưa tải được trạng thái kết nối SePay.',
      authorizeFailed: 'Chưa mở được trang cấp quyền SePay. Hãy thử lại.',
      callbackFailed: 'Chưa hoàn tất kết nối. Kiểm tra URL callback đã lưu trong SePay rồi kết nối lại.',
      consentCancelled: 'Lượt cấp quyền SePay đã dừng.',
      disconnectFailed: 'Chưa ngắt được kết nối SePay. Hãy thử lại.',
      finishing: 'Đang xác nhận kết nối SePay…',
    },
    en: {
      title: 'SePay connection for agents',
      description: 'The workspace shares this connection. Enable SePay lookup in each staff agent’s settings for either Native AI or Langflow.',
      company: 'SePay company {company}',
      connected: 'Connected',
      disconnected: 'Disconnected',
      reconnectNeeded: 'Reconnection required',
      connect: 'Connect SePay',
      reconnect: 'Reconnect SePay',
      disconnect: 'Disconnect',
      confirmDisconnect: 'Disconnect SePay from this workspace?',
      registerCallback: 'In SePay, open AI Agent → Create connection → Other → GUI. Save the URL below for the sepay-mcp client, then return here to connect.',
      callbackURL: 'CQA callback URL',
      copy: 'Copy URL',
      copied: 'URL copied.',
      copyFailed: 'Select and copy the URL in the field above.',
      httpsRequired: 'Open CQA over HTTPS to connect to SePay.',
      loadFailed: 'Could not load the SePay connection status.',
      authorizeFailed: 'Could not open SePay authorization. Try again.',
      callbackFailed: 'Could not complete the connection. Check the callback URL saved in SePay and reconnect.',
      consentCancelled: 'SePay authorization was cancelled.',
      disconnectFailed: 'Could not disconnect SePay. Try again.',
      finishing: 'Confirming the SePay connection…',
    },
  },
})

const endpoint = `/tenants/${encodeURIComponent(props.tenantId)}/ai-agents/sepay`
// Keep the callback URL already registered in SePay.
const redirectURI = `${window.location.origin}/${encodeURIComponent(props.tenantId)}/ai-agents`
const canAuthorize = window.location.protocol === 'https:'
const connection = ref<ConnectionStatus>()
const pending = ref<'load' | 'authorize' | 'callback' | 'disconnect' | null>('load')
const loadFailed = ref(false)
const actionError = ref<'authorizeFailed' | 'callbackFailed' | 'consentCancelled' | 'disconnectFailed'>()
const copyStatus = ref<'copied' | 'copyFailed'>()
const status = computed(() => {
  if (connection.value?.reconnect_required) return 'reconnectNeeded'
  return connection.value?.connected ? 'connected' : 'disconnected'
})
const statusColor = computed(() => {
  if (status.value === 'reconnectNeeded') return 'warning'
  return status.value === 'connected' ? 'success' : undefined
})

onMounted(async () => {
  if (!await completeCallback()) await loadConnection()
})

async function loadConnection() {
  pending.value = 'load'
  loadFailed.value = false
  try {
    const { data } = await api.get<ConnectionStatus>(endpoint)
    connection.value = data
  } catch {
    loadFailed.value = true
  } finally {
    pending.value = null
  }
}

async function completeCallback() {
  const query = { ...route.query }
  if (!sepayOAuthCallbackKeys.some(key => key in query)) return false

  const { code, state, iss, error } = query
  for (const key of sepayOAuthCallbackKeys) delete query[key]

  pending.value = 'callback'
  try {
    const callbackPath = route.path
    if (await router.replace({ path: callbackPath, query, hash: route.hash }) || route.path !== callbackPath) {
      actionError.value = 'callbackFailed'
      return false
    }

    if (props.readonly) return false

    if (error !== undefined || typeof code !== 'string' || !code ||
        typeof state !== 'string' || !state || iss !== 'https://my.sepay.vn/oauth') {
      actionError.value = error === 'access_denied' ? 'consentCancelled' : 'callbackFailed'
      return false
    }

    const { data } = await api.post<ConnectionStatus>(`${endpoint}/callback`, { code, state, iss })
    connection.value = data
    return true
  } catch {
    actionError.value = 'callbackFailed'
    return false
  } finally {
    pending.value = null
  }
}

async function authorize() {
  if (props.readonly) return
  if (!canAuthorize || pending.value !== null) return
  pending.value = 'authorize'
  actionError.value = undefined
  try {
    const { data } = await api.post<{ authorization_url: string }>(`${endpoint}/authorize`, { redirect_uri: redirectURI })
    const url = new URL(data.authorization_url)
    if (url.origin !== 'https://my.sepay.vn' || url.pathname !== '/oauth/authorize') throw new Error('unexpected authorization URL')
    window.location.assign(url.href)
  } catch {
    actionError.value = 'authorizeFailed'
    pending.value = null
  }
}

async function disconnect() {
  if (props.readonly) return
  if (pending.value !== null || !window.confirm(t('confirmDisconnect'))) return
  pending.value = 'disconnect'
  actionError.value = undefined
  try {
    await api.delete(endpoint)
    connection.value = { connected: false }
  } catch {
    actionError.value = 'disconnectFailed'
  } finally {
    pending.value = null
  }
}

async function copyCallback() {
  try {
    await navigator.clipboard.writeText(redirectURI)
    copyStatus.value = 'copied'
  } catch {
    copyStatus.value = 'copyFailed'
  }
}
</script>
