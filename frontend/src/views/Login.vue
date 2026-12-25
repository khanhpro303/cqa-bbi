<template>
  <div>
    <h1>{{ $t('login_title') }}</h1>
    <v-alert v-if="errorMsg" type="error" variant="tonal" density="compact" rounded="lg" class="login-error mb-5">{{ errorMsg }}</v-alert>
    <v-form class="login-form" @submit.prevent="handleLogin">
      <v-text-field
        v-model="email"
        :label="$t('email')"
        type="email"
        autocomplete="username"
        autocapitalize="none"
        prepend-inner-icon="mdi-email-outline"
        hide-details
        required
      />
      <v-text-field
        v-model="password"
        :label="$t('password')"
        :type="showPass ? 'text' : 'password'"
        autocomplete="current-password"
        autocapitalize="none"
        prepend-inner-icon="mdi-lock-outline"
        :append-inner-icon="showPass ? 'mdi-eye-off-outline' : 'mdi-eye-outline'"
        @click:append-inner="showPass = !showPass"
        hide-details
        required
      />
      <v-btn type="submit" color="primary" variant="flat" block size="large" class="mt-1" :loading="loading" :disabled="!!providerLoading">
        {{ $t('login') }}
      </v-btn>
    </v-form>

    <!-- Known only after the server answers: the card makes room for it smoothly. -->
    <Transition name="login-more">
      <div v-if="enabled.google || enabled.facebook" class="login-more">
        <div class="login-more__in">
          <div class="d-flex align-center">
            <v-divider />
            <span class="text-caption text-medium-emphasis mx-3">{{ $t('or') }}</span>
            <v-divider />
          </div>
          <v-btn v-if="enabled.google" variant="outlined" block size="large" class="login-provider" data-testid="login-google"
            :loading="providerLoading === 'google'" :disabled="loading || !!providerLoading" @click="startProviderLogin('google')">
            <template #prepend>
              <svg viewBox="0 0 48 48" width="20" height="20" aria-hidden="true">
                <path fill="#EA4335" d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z" />
                <path fill="#4285F4" d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z" />
                <path fill="#FBBC05" d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z" />
                <path fill="#34A853" d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z" />
              </svg>
            </template>
            {{ $t('continue_with_google') }}
          </v-btn>
          <v-btn v-if="enabled.facebook" variant="outlined" block size="large" class="login-provider" data-testid="login-facebook"
            :loading="providerLoading === 'facebook'" :disabled="loading || !!providerLoading" @click="startProviderLogin('facebook')">
            <template #prepend><v-icon color="#1877F2" size="24">mdi-facebook</v-icon></template>
            {{ $t('continue_with_facebook') }}
          </v-btn>
        </div>
      </div>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { takeReturnTarget } from '../utils/internal-work-return'
import { providerRedirect, type Provider } from '../utils/provider-redirect'

const router = useRouter()
const route = useRoute()
const { t } = useI18n()
const authStore = useAuthStore()

const email = ref('')
const password = ref('')
const showPass = ref(false)
const loading = ref(false)
const errorMsg = ref('')
const providers: Provider[] = ['google', 'facebook']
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
        await router.replace(takeReturnTarget() || '/')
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
    window.location.assign(providerRedirect(provider, data.redirect_url))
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
    await router.push(takeReturnTarget() || '/')
  } catch {
    errorMsg.value = t('invalid_credentials')
  } finally {
    loading.value = false
  }
}
</script>

<style scoped>
.login-error :deep(.v-alert__content) { color: rgb(var(--v-theme-on-surface)); }
.login-form { display: grid; gap: 16px; }
.login-more { display: grid; grid-template-rows: 1fr; }
.login-more__in { display: grid; gap: 12px; min-height: 0; padding-top: 16px; }
.login-provider { border-color: rgba(var(--v-theme-on-surface), 0.2); }
@media (prefers-reduced-motion: no-preference) {
  .login-more-enter-active { transition: grid-template-rows 0.35s cubic-bezier(0.2, 0.8, 0.2, 1), opacity 0.35s ease; }
  .login-more-enter-active .login-more__in { overflow: hidden; }
}
.login-more-enter-from { grid-template-rows: 0fr; opacity: 0; }
</style>
