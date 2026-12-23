<template>
  <v-card v-if="canManage" class="pa-4 pa-sm-6 mb-6" data-testid="kiotviet-settings">
    <div class="d-flex align-start justify-space-between ga-4 mb-4">
      <div>
        <div class="text-subtitle-1 font-weight-bold">
          <v-icon start size="small" color="primary">mdi-store-cog-outline</v-icon>
          {{ t('kiotviet_title') }}
        </div>
        <div class="text-body-2 text-medium-emphasis mt-1">{{ t('kiotviet_desc') }}</div>
      </div>
      <v-chip
        :color="connected ? 'success' : 'grey'"
        :prepend-icon="connected ? 'mdi-check-circle' : 'mdi-link-off'"
        class="flex-shrink-0"
        size="small"
        variant="tonal"
      >
        {{ connected ? t('kiotviet_connected') : t('kiotviet_not_connected') }}
      </v-chip>
    </div>

    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
      {{ error }}
    </v-alert>
    <v-alert
      v-else-if="notice"
      :type="notice === 'active' || notice === 'saved' ? 'success' : 'info'"
      variant="tonal"
      density="compact"
      class="mb-4"
      data-testid="kiotviet-notice"
    >
      {{ t(`kiotviet_notice_${notice}`, { action: t('kiotviet_save_verify') }) }}
    </v-alert>

    <v-skeleton-loader v-if="loading" type="list-item-two-line, list-item-two-line" />
    <template v-else>
      <v-row>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="readonly" v-model="retailer"
            :disabled="busy"
            :label="t('kiotviet_retailer')"
            :hint="t('kiotviet_retailer_hint')"
            persistent-hint
            autocomplete="off"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="readonly" v-model="clientId"
            :disabled="busy"
            :label="t('kiotviet_client_id')"
            autocomplete="off"
          />
        </v-col>
      </v-row>
      <v-text-field
        :readonly="readonly" v-model="clientSecret"
        :disabled="busy"
        :label="t('kiotviet_client_secret')"
        :hint="connected && sameSavedIdentity ? t('kiotviet_secret_saved_hint') : t('kiotviet_secret_required_hint')"
        persistent-hint
        :type="showSecret ? 'text' : 'password'"
        :append-inner-icon="showSecret ? 'mdi-eye-off' : 'mdi-eye'"
        autocomplete="new-password"
        @click:append-inner="showSecret = !showSecret"
      />

      <div v-if="verifiedAt" class="text-caption text-medium-emphasis mt-2">
        {{ t('kiotviet_verified_at', { time: formatDate(verifiedAt) }) }}
      </div>
      <div class="d-flex flex-wrap ga-2 mt-4">
        <v-btn
          color="primary"
          :loading="saving"
          :disabled="!formReady || testing || disconnecting"
          v-if="!readonly" @click="save"
        >
          {{ t('kiotviet_save_verify') }}
        </v-btn>
        <v-btn
          variant="outlined"
          :loading="testing"
          :disabled="!formReady || saving || disconnecting"
          v-if="!readonly" @click="test"
        >
          {{ t('test_connection') }}
        </v-btn>
        <v-btn
          v-if="connected"
          color="error"
          variant="text"
          :disabled="saving || testing || disconnecting"
          v-show="!readonly" @click="disconnectDialog = true"
        >
          {{ t('kiotviet_disconnect') }}
        </v-btn>
      </div>
    </template>

    <v-dialog v-model="disconnectDialog" max-width="480">
      <v-card>
        <v-card-title>{{ t('kiotviet_disconnect_title') }}</v-card-title>
        <v-card-text>{{ t('kiotviet_disconnect_confirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="disconnectDialog = false">{{ t('cancel') }}</v-btn>
          <v-btn color="error" :loading="disconnecting" @click="disconnect">{{ t('kiotviet_disconnect') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'

interface KiotVietConfig {
  connected?: boolean
  retailer?: string
  client_id?: string
  verified_at?: string
}

// active: the saved connection was tested; unsaved: tested, nothing saved yet;
// replace: tested, but another saved connection is still in use; saved: just saved.
type Notice = 'active' | 'unsaved' | 'replace' | 'saved'

const props = defineProps<{ tenantId: string; readonly?: boolean }>()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const canManage = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms?.role || ''))

const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const disconnecting = ref(false)
const disconnectDialog = ref(false)
const connected = ref(false)
const retailer = ref('')
const clientId = ref('')
const clientSecret = ref('')
const savedRetailer = ref('')
const savedClientId = ref('')
const verifiedAt = ref('')
const showSecret = ref(false)
const error = ref('')
const notice = ref<Notice | null>(null)
const busy = computed(() => loading.value || saving.value || testing.value || disconnecting.value)
let requestVersion = 0

const sameSavedIdentity = computed(() =>
  // The server stores the retailer in lowercase.
  retailer.value.trim().toLowerCase() === savedRetailer.value.toLowerCase() && clientId.value.trim() === savedClientId.value,
)
const hasUnsavedChanges = computed(() => !sameSavedIdentity.value || !!clientSecret.value.trim())
const formReady = computed(() => {
  if (!retailer.value.trim() || !clientId.value.trim()) return false
  return !!clientSecret.value.trim() || (connected.value && sameSavedIdentity.value)
})

function applyConfig(config: KiotVietConfig) {
  connected.value = !!config.connected
  retailer.value = config.retailer || ''
  clientId.value = config.client_id || ''
  savedRetailer.value = retailer.value.trim()
  savedClientId.value = clientId.value.trim()
  verifiedAt.value = config.verified_at || ''
  clientSecret.value = ''
  showSecret.value = false
}

function errorMessage(cause: any) {
  const code = String(cause?.response?.data?.error || '')
  const known = new Set([
    'kiotviet_not_connected', 'kiotviet_customer_not_found', 'kiotviet_unavailable',
    'kiotviet_invalid_credentials', 'invalid_request', 'kiotviet_configuration_changed',
  ])
  return known.has(code) ? t(`kiotviet_error_${code}`) : t('kiotviet_error_unknown')
}

async function load() {
  const version = ++requestVersion
  clientSecret.value = ''
  error.value = ''
  notice.value = null
  if (!props.tenantId || !canManage.value) return
  loading.value = true
  try {
    const { data } = await api.get<KiotVietConfig>(`/tenants/${props.tenantId}/settings/kiotviet`)
    if (version === requestVersion) applyConfig(data || {})
  } catch (cause) {
    if (version === requestVersion) error.value = errorMessage(cause)
  } finally {
    if (version === requestVersion) loading.value = false
  }
}

function payload() {
  return {
    retailer: retailer.value.trim(),
    client_id: clientId.value.trim(),
    client_secret: clientSecret.value.trim(),
  }
}

async function test() {
  if (props.readonly) return
  if (!formReady.value || busy.value) return
  const version = ++requestVersion
  const tenant = props.tenantId
  testing.value = true
  error.value = ''
  notice.value = null
  try {
    await api.post(`/tenants/${tenant}/settings/kiotviet/test`, payload())
    if (version === requestVersion) {
      notice.value = !connected.value ? 'unsaved' : hasUnsavedChanges.value ? 'replace' : 'active'
    }
  } catch (cause) {
    if (version === requestVersion) error.value = errorMessage(cause)
  } finally {
    if (version === requestVersion) testing.value = false
  }
}

async function save() {
  if (props.readonly) return
  if (!formReady.value || busy.value) return
  const version = ++requestVersion
  const tenant = props.tenantId
  saving.value = true
  error.value = ''
  notice.value = null
  try {
    const { data } = await api.put<KiotVietConfig>(`/tenants/${tenant}/settings/kiotviet`, payload())
    if (version !== requestVersion) return
    applyConfig(data || {})
    // Let the field watcher react to the applied config before showing the result.
    await nextTick()
    if (version === requestVersion) notice.value = 'saved'
  } catch (cause) {
    if (version === requestVersion) error.value = errorMessage(cause)
  } finally {
    if (version === requestVersion) saving.value = false
  }
}

async function disconnect() {
  if (props.readonly) return
  if (busy.value) return
  const version = ++requestVersion
  const tenant = props.tenantId
  disconnecting.value = true
  error.value = ''
  notice.value = null
  try {
    await api.delete(`/tenants/${tenant}/settings/kiotviet`)
    if (version === requestVersion) {
      applyConfig({})
      disconnectDialog.value = false
    }
  } catch (cause) {
    if (version === requestVersion) error.value = errorMessage(cause)
  } finally {
    if (version === requestVersion) disconnecting.value = false
  }
}

function formatDate(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString(locale.value)
}

watch([retailer, clientId, clientSecret], () => { notice.value = null })

watch([() => props.tenantId, canManage], () => {
  requestVersion++
  loading.value = false
  saving.value = false
  testing.value = false
  disconnecting.value = false
  disconnectDialog.value = false
  applyConfig({})
  void load()
}, { immediate: true })
</script>
