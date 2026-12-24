<template>
  <v-alert v-if="linkFeedback" type="success" variant="tonal" class="mb-4" role="status">
    {{ linkFeedback }}
  </v-alert>
  <v-alert v-if="statusError" type="error" variant="tonal" class="mb-4">
    {{ statusError }}
    <template #append>
      <v-btn variant="text" :loading="statusLoading" @click="loadStatus">
        {{ t('retry') }}
      </v-btn>
    </template>
  </v-alert>

  <template v-if="status.enabled || status.linked">
    <div class="d-flex align-center mb-2">
      <div class="text-subtitle-2 font-weight-bold">
        <v-icon start size="small" :color="brand.color">{{ brand.icon }}</v-icon>
        {{ text('account') }}
      </div>
      <v-spacer />
      <v-chip size="small" variant="tonal" :color="status.linked ? 'success' : 'default'">
        {{ status.linked ? text('linked') : text('not_linked') }}
      </v-chip>
    </div>

    <div v-if="status.linked && status.name" class="text-body-2 mb-3">
      {{ status.name }}
    </div>
    <div v-else class="text-body-2 text-medium-emphasis mb-3">
      {{ text('link_description') }}
    </div>

    <v-text-field
      v-model="currentPassword"
      :label="t('current_password')"
      type="password"
      autocomplete="current-password"
      prepend-inner-icon="mdi-lock"
      density="comfortable"
      class="mb-2"
    />

    <template v-if="status.enabled && !status.linked">
      <div class="d-flex align-center ga-2 flex-wrap">
        <v-btn
          :color="brand.color"
          variant="outlined"
          :prepend-icon="brand.icon"
          :loading="linking"
          :disabled="statusLoading || !currentPassword"
          @click="linkAccount"
        >
          {{ text('link_action') }}
        </v-btn>
        <v-btn v-if="linking" variant="text" @click="cancelLinkAccount">
          {{ t('cancel') }}
        </v-btn>
      </div>
      <div v-if="linking" class="text-caption text-medium-emphasis mt-2" aria-live="polite">
        {{ text('link_redirecting') }}
      </div>
    </template>
    <v-btn
      v-else
      color="error"
      variant="text"
      prepend-icon="mdi-link-off"
      :loading="unlinking"
      :disabled="!currentPassword"
      @click="unlinkAccount"
    >
      {{ text('unlink_action') }}
    </v-btn>
  </template>

  <v-divider v-if="showDivider && (status.enabled || status.linked)" class="my-4" />

  <v-alert v-if="showUnavailable && !statusLoading && !statusError && !status.enabled && !status.linked" type="info" variant="tonal" class="mt-4">
    {{ text('login_not_configured') }}
  </v-alert>

  <v-snackbar v-model="snackbar" :color="snackbarColor" timeout="3000">{{ snackbarText }}</v-snackbar>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import api from '../api'

// Where a user links the account of another provider to sign in with it.
const brands = {
  facebook: { icon: 'mdi-facebook', color: '#1877F2', host: 'www.facebook.com' },
  google: { icon: 'mdi-google', color: '#4285F4', host: 'accounts.google.com' },
}

const props = withDefaults(defineProps<{ provider: 'facebook' | 'google'; active: boolean; showUnavailable?: boolean; showDivider?: boolean; callbackTab?: string }>(), {
  showUnavailable: false,
  showDivider: false,
})

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const brand = computed(() => brands[props.provider])
function text(key: string) { return t(`${props.provider}_${key}`) }
const status = ref({ enabled: false, linked: false, name: '' })
const currentPassword = ref('')
const linking = ref(false)
const unlinking = ref(false)
const statusLoading = ref(false)
const statusError = ref('')
const linkFeedback = ref('')
const snackbar = ref(false)
const snackbarText = ref('')
const snackbarColor = ref('success')
const linkAbort = ref<AbortController | null>(null)

function showSnack(text: string, color: string) {
  snackbarText.value = text
  snackbarColor.value = color
  snackbar.value = true
}

watch(() => props.active, (active) => {
  if (active) void loadStatus()
  else cancelLinkAccount()
}, { immediate: true })

onUnmounted(cancelLinkAccount)

function linkErrorMessage(code: string | undefined) {
  if (code === `${props.provider}_account_already_linked`) return text('account_already_linked')
  if (code === 'wrong_current_password') return t('wrong_password')
  if (code === 'account_locked') return t('linked_account_locked')
  if (code === `${props.provider}_service_unavailable` || code === 'facebook_unavailable') return text('service_unavailable')
  if (code === 'oauth_denied') return text('link_cancelled')
  if (['invalid_state', 'browser_mismatch', 'session_expired', 'session_used'].includes(code || '')) return text('link_session_expired')
  return text('link_failed')
}

async function loadStatus() {
  statusLoading.value = true
  statusError.value = ''
  try {
    const { data } = await api.get(`/profile/${props.provider}`, { timeout: 15000 })
    status.value = {
      enabled: data.enabled === true,
      linked: data.linked === true,
      name: data[`${props.provider}_name`] || '',
    }
    const param = `${props.provider}_link`
    const result = route.query[param]
    if (typeof result === 'string') {
      if (result === 'success' && status.value.linked) linkFeedback.value = text('link_success')
      else statusError.value = linkErrorMessage(result)
      const { [param]: _result, ...query } = route.query
      if (props.callbackTab) query.tab = props.callbackTab
      await router.replace({ path: route.path, query, hash: route.hash })
    }
  } catch (error: any) {
    statusError.value = text('link_status_failed')
  } finally {
    statusLoading.value = false
  }
}

async function linkAccount() {
  if (!status.value.enabled || !currentPassword.value || linking.value) return
  linking.value = true
  statusError.value = ''
  linkFeedback.value = ''
  const abortController = new AbortController()
  linkAbort.value = abortController
  try {
    const { data } = await api.post(`/profile/${props.provider}/link/start`, {
      current_password: currentPassword.value,
      return_path: route.name === 'settings' ? route.path : '/',
    }, { timeout: 15000, signal: abortController.signal })
    if (abortController.signal.aborted) return
    const redirect = new URL(data.redirect_url)
    if (redirect.protocol !== 'https:' || redirect.hostname !== brand.value.host || redirect.port || redirect.username || redirect.password) {
      throw new Error('invalid_provider_redirect')
    }
    currentPassword.value = ''
    window.location.assign(redirect.href)
  } catch (error: any) {
    if (abortController.signal.aborted) return
    statusError.value = error?.code === 'ECONNABORTED'
      ? text('link_start_timeout')
      : linkErrorMessage(error?.response?.data?.error)
    showSnack(statusError.value, 'error')
  } finally {
    if (linkAbort.value === abortController) linkAbort.value = null
    linking.value = false
  }
}

function cancelLinkAccount() {
  linkAbort.value?.abort()
}

async function unlinkAccount() {
  if (unlinking.value || !window.confirm(text('unlink_confirm'))) return
  unlinking.value = true
  statusError.value = ''
  linkFeedback.value = ''
  try {
    await api.delete(`/profile/${props.provider}/link`, { data: { current_password: currentPassword.value } })
    status.value = { ...status.value, linked: false, name: '' }
    currentPassword.value = ''
    showSnack(text('unlink_success'), 'success')
  } catch (error: any) {
    const code = error?.response?.data?.error
    statusError.value = ['wrong_current_password', 'account_locked'].includes(code) ? linkErrorMessage(code) : text('unlink_failed')
    showSnack(statusError.value, 'error')
  } finally {
    unlinking.value = false
  }
}
</script>
