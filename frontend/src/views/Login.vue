<template>
  <v-card class="pa-6" elevation="2">
    <v-card-title class="text-h6 text-center pb-4">{{ $t('login_title') }}</v-card-title>
    <v-alert v-if="errorMsg" type="error" variant="tonal" density="compact" class="mb-4">{{ errorMsg }}</v-alert>
    <v-form @submit.prevent="handleLogin">
      <v-text-field
        v-model="email"
        :label="$t('email')"
        type="email"
        prepend-inner-icon="mdi-email"
        required
        class="mb-2"
      />
      <v-text-field
        v-model="password"
        :label="$t('password')"
        :type="showPass ? 'text' : 'password'"
        prepend-inner-icon="mdi-lock"
        :append-inner-icon="showPass ? 'mdi-eye-off' : 'mdi-eye'"
        @click:append-inner="showPass = !showPass"
        required
        class="mb-4"
      />
      <v-btn type="submit" color="primary" block size="large" :loading="loading" :disabled="!!providerLoading">
        {{ $t('login') }}
      </v-btn>
    </v-form>

    <template v-if="enabled.google || enabled.facebook">
      <div class="d-flex align-center my-5">
        <v-divider />
        <span class="text-caption text-medium-emphasis mx-3">{{ $t('or') }}</span>
        <v-divider />
      </div>
      <v-btn v-if="enabled.google" variant="outlined" block size="large" prepend-icon="mdi-google" data-testid="login-google"
        :loading="providerLoading === 'google'" :disabled="loading || !!providerLoading" @click="startProviderLogin('google')">
        {{ $t('continue_with_google') }}
      </v-btn>
      <v-btn v-if="enabled.facebook" color="#1877F2" block size="large" prepend-icon="mdi-facebook" data-testid="login-facebook"
        :class="{ 'mt-3': enabled.google }"
        :loading="providerLoading === 'facebook'" :disabled="loading || !!providerLoading" @click="startProviderLogin('facebook')">
        {{ $t('continue_with_facebook') }}
      </v-btn>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { takeInternalWorkReturnTarget } from '../utils/internal-work-return'

const router = useRouter()
const route = useRoute()
const { t } = useI18n()
const authStore = useAuthStore()

const email = ref('')
const password = ref('')
const showPass = ref(false)
const loading = ref(false)
const errorMsg = ref('')
// Accounts of other providers that sign in here, and where each one confirms.
type Provider = 'google' | 'facebook'
const providerHosts: Record<Provider, string> = { google: 'accounts.google.com', facebook: 'www.facebook.com' }
const providers = Object.keys(providerHosts) as Provider[]
const enabled = reactive<Record<Provider, boolean>>({ google: false, facebook: false })
const providerLoading = ref<Provider | null>(null)
const startController = new AbortController()

onMounted(async () => {
  const returned = providers.find((provider) => typeof route.query[`${provider}_login`] === 'string')
  if (returned) {
    const { [`${returned}_login`]: result, ...query } = route.query
    await router.replace({ path: '/login', query, hash: route.hash })
    if (result === 'success') {
      providerLoading.value = returned
      try {
        await authStore.completeProviderRedirect()
        await router.replace(takeInternalWorkReturnTarget() || '/')
        return
      } catch (error) {
        setProviderError(returned, error)
      } finally {
        providerLoading.value = null
      }
    } else {
      setProviderError(returned, { response: { data: { error: result } } })
    }
  }
  await Promise.all(providers.map(async (provider) => {
    try {
      const { data } = await api.get(`/auth/${provider}/config`, { timeout: 15000, signal: startController.signal })
      enabled[provider] = !!data.enabled
    } catch {
      // Email/password sign-in remains available if the provider configuration cannot load.
    }
  }))
})

onUnmounted(() => startController.abort())

async function startProviderLogin(provider: Provider) {
  if (!enabled[provider] || loading.value || providerLoading.value) return
  providerLoading.value = provider
  errorMsg.value = ''
  try {
    const { data } = await api.post(`/auth/${provider}/start`, {}, { timeout: 15000, signal: startController.signal })
    const url = new URL(data.redirect_url)
    if (url.protocol !== 'https:' || url.hostname !== providerHosts[provider] || url.port || url.username || url.password) {
      throw new Error('invalid_provider_redirect')
    }
    window.location.assign(url.href)
  } catch (error: any) {
    if (startController.signal.aborted) return
    setProviderError(provider, error)
    providerLoading.value = null
  }
}

function setProviderError(provider: Provider, error: any) {
  const code = error?.response?.data?.error
  if (code === `${provider}_account_not_linked`) {
    errorMsg.value = t(`${provider}_account_not_linked`)
  } else if (['invalid_state', 'session_expired', 'browser_mismatch'].includes(code)) {
    errorMsg.value = t(`${provider}_signin_session_expired`)
  } else if (code === 'oauth_denied') {
    errorMsg.value = t(`${provider}_signin_cancelled`)
  } else if (code === `${provider}_login_not_configured`) {
    errorMsg.value = t(`${provider}_login_not_configured`)
  } else if (code === `${provider}_service_unavailable`) {
    errorMsg.value = t(`${provider}_service_unavailable`)
  } else {
    errorMsg.value = t(`${provider}_login_failed`)
  }
}

async function handleLogin() {
  if (providerLoading.value) return
  loading.value = true
  errorMsg.value = ''
  try {
    await authStore.login(email.value, password.value)
    await router.push(takeInternalWorkReturnTarget() || '/')
  } catch {
    errorMsg.value = t('invalid_credentials')
  } finally {
    loading.value = false
  }
}
</script>
