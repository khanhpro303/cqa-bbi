<!-- Website sign-ins kept at Steel, part of the shared browser settings. Each
     action takes effect at once: only the settings around it wait for Save. -->
<template>
  <div data-testid="browser-logins">
    <div class="d-flex align-center flex-wrap ga-2">
      <h4 class="text-body-1 font-weight-medium">{{ t('bw_logins') }}</h4>
      <v-spacer />
      <v-btn v-if="!readonly && hasKey && !adding" size="small" variant="tonal" prepend-icon="mdi-plus" data-testid="login-add" @click="adding = true">{{ t('bw_login_add') }}</v-btn>
    </div>
    <p class="text-body-2 text-medium-emphasis mt-1 mb-3"><img :src="BROWSER_VENDORS.steel.logo" alt="" width="16" height="16" class="steel-mark">{{ t(hasKey || logins.length ? 'bw_logins_desc' : 'bw_logins_need_key') }}</p>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3" role="alert" data-testid="logins-error">{{ error }}</v-alert>

    <template v-if="hasKey || logins.length">
      <form v-if="adding" class="login-form mb-3" data-testid="login-form" @submit.prevent="createLogin">
        <v-text-field v-model="draft.name" :label="t('bw_login_name')" maxlength="120" density="compact" hide-details />
        <v-text-field v-model.trim="draft.login_url" :label="t('bw_login_url')" placeholder="https://erp.example.com/login" density="compact" hide-details="auto"
          :error-messages="draft.login_url && !isExactHTTPSURL(draft.login_url) ? t('bw_url_invalid') : undefined" />
        <v-text-field v-model.trim="draft.site_url" :label="t('bw_login_site')" :hint="t('bw_login_site_hint')" persistent-hint density="compact"
          :error-messages="draft.site_url && !isExactHTTPSURL(draft.site_url) ? t('bw_url_invalid') : undefined" />
        <div class="d-flex justify-end ga-2">
          <v-btn type="button" variant="text" :disabled="!!busy" @click="adding = false">{{ t('cancel') }}</v-btn>
          <v-btn type="submit" color="primary" variant="flat" :loading="busy === 'create'" :disabled="!draftValid || !!busy" data-testid="login-create">{{ t('bw_login_save') }}</v-btn>
        </div>
      </form>

      <div v-if="!logins.length && !adding" class="text-body-2 text-medium-emphasis">{{ t('bw_logins_empty') }}</div>
      <div v-for="login in logins" :key="login.id" class="login-row" :data-testid="`login-${login.id}`">
        <div class="login-main">
          <div class="d-flex align-center flex-wrap ga-2">
            <span class="font-weight-medium text-break">{{ login.name }}</span>
            <v-chip size="x-small" variant="tonal" :color="STATE_COLORS[login.state]">{{ t(`bw_state_${login.state}`) }}</v-chip>
          </div>
          <div class="text-caption text-medium-emphasis text-break">
            {{ siteHost(login.site) }}<template v-if="login.state === 'ready' && login.signed_in_at"> · {{ t('bw_signed_in_at', { time: formatTime(login.signed_in_at) }) }}</template>
          </div>
          <div v-if="login.state === 'signing_in'" class="text-body-2 mt-1">{{ t(login.mine ? 'bw_signing_in_hint' : 'bw_signing_in_other') }}</div>
          <a v-if="viewURLs[login.id] && login.state === 'signing_in'" :href="viewURLs[login.id]" target="_blank" rel="noopener noreferrer" class="text-body-2" data-testid="login-view">{{ t('bw_window_link') }}</a>
        </div>
        <div v-if="!readonly" class="login-actions">
          <template v-if="login.state === 'signing_in'">
            <v-btn v-if="login.mine" size="small" color="primary" variant="flat" :loading="busy === `finish-${login.id}`" :disabled="!!busy" data-testid="login-finish" @click="finish(login)">{{ t('bw_login_done') }}</v-btn>
            <v-btn v-if="login.mine" size="small" variant="outlined" :loading="busy === `open-${login.id}`" :disabled="!!busy" @click="signIn(login)">{{ t('bw_login_reopen') }}</v-btn>
            <v-btn size="small" variant="text" :loading="busy === `cancel-${login.id}`" :disabled="!!busy" data-testid="login-cancel" @click="cancel(login)">{{ t('cancel') }}</v-btn>
          </template>
          <template v-else>
            <v-btn v-if="login.state !== 'saving'" size="small" :color="login.state === 'needed' ? 'primary' : undefined" :variant="login.state === 'needed' ? 'flat' : 'outlined'"
              :loading="busy === `open-${login.id}`" :disabled="!!busy || !hasKey" data-testid="login-open" @click="signIn(login)">
              {{ t(login.state === 'ready' ? 'bw_login_again' : 'bw_login_now') }}
            </v-btn>
            <v-btn icon="mdi-delete-outline" size="small" variant="text" color="error" :disabled="!!busy" :aria-label="t('bw_login_delete', { name: login.name })" @click="removing = login" />
          </template>
        </div>
      </div>
    </template>

    <v-dialog :model-value="!!removing" max-width="440" @update:model-value="removing = null" @after-leave="focusBack">
      <v-card v-if="removing" data-testid="login-confirm">
        <v-card-title class="text-wrap">{{ t('bw_login_delete', { name: removing.name }) }}</v-card-title>
        <v-card-text>{{ t(hasKey ? 'bw_login_delete_body' : 'bw_login_delete_body_no_key') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="removing = null">{{ t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" data-testid="login-confirm-remove" @click="confirmRemove">{{ t('bw_remove') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useFocusBack } from '../../utils/focusBack'
import { BROWSER_VENDORS, browserError, isExactHTTPSURL, siteHost, type BrowserLogin } from './browserTypes'

const props = defineProps<{ tenantId: string; hasKey: boolean; readonly?: boolean }>()

const { t, locale } = useI18n()
const STATE_COLORS: Record<BrowserLogin['state'], string | undefined> = { needed: 'warning', signing_in: 'info', saving: 'info', ready: 'success' }
const base = computed(() => `/tenants/${props.tenantId}/browser-tasks/settings`)
const logins = ref<BrowserLogin[]>([])
const adding = ref(false)
const draft = reactive({ name: '', login_url: '', site_url: '' })
const busy = ref('')
const error = ref('')
const removing = ref<BrowserLogin | null>(null)
const focusBack = useFocusBack(() => !!removing.value)
// The address controls the signed-in browser. It stays in this page's memory.
const viewURLs = reactive<Record<string, string>>({})
const draftValid = computed(() => !!draft.name.trim() && isExactHTTPSURL(draft.login_url) && (!draft.site_url || isExactHTTPSURL(draft.site_url)))
let poll: ReturnType<typeof setTimeout> | undefined
let gone = false

function formatTime(value: string) {
  return new Date(value).toLocaleString(locale.value === 'en' ? 'en-GB' : 'vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}

async function loadLogins() {
  const url = `${base.value}/logins`
  clearTimeout(poll)
  try {
    const { data } = await api.get(url)
    if (gone || url !== `${base.value}/logins`) return
    logins.value = data.logins || []
    // Steel needs up to a minute to store the cookies.
    if (logins.value.some(login => login.state === 'saving')) poll = setTimeout(loadLogins, 3000)
  } catch (cause) {
    error.value = browserError(cause, t('bw_logins_failed'))
  }
}

async function run(name: string, fallback: string, action: () => Promise<void>) {
  if (busy.value) return
  busy.value = name
  error.value = ''
  try {
    await action()
  } catch (cause) {
    error.value = browserError(cause, t(fallback))
  } finally {
    busy.value = ''
  }
}

function createLogin() {
  if (!draftValid.value) return
  return run('create', 'bw_login_failed', async () => {
    await api.post(`${base.value}/logins`, { name: draft.name.trim(), login_url: draft.login_url, site_url: draft.site_url })
    Object.assign(draft, { name: '', login_url: '', site_url: '' })
    adding.value = false
    await loadLogins()
  })
}

function signIn(login: BrowserLogin) {
  if (busy.value) return
  // Browsers block a window that opens after a request, so open it first.
  const view = window.open('about:blank', '_blank')
  return run(`open-${login.id}`, 'bw_open_failed', async () => {
    try {
      const { data } = await api.post(`${base.value}/logins/${login.id}/session`)
      viewURLs[login.id] = data.view_url
      if (view) {
        view.opener = null
        view.location.replace(data.view_url)
      }
    } catch (cause) {
      view?.close()
      await loadLogins()
      throw cause
    }
    await loadLogins()
  })
}

function finish(login: BrowserLogin) {
  return run(`finish-${login.id}`, 'bw_finish_failed', async () => {
    try {
      await api.post(`${base.value}/logins/${login.id}/finish`)
    } finally {
      delete viewURLs[login.id]
      await loadLogins()
    }
  })
}

function cancel(login: BrowserLogin) {
  return run(`cancel-${login.id}`, 'bw_finish_failed', async () => {
    await api.delete(`${base.value}/logins/${login.id}/session`)
    delete viewURLs[login.id]
    await loadLogins()
  })
}

function confirmRemove() {
  const target = removing.value
  removing.value = null
  if (!target) return
  return run('delete', 'bw_delete_failed', async () => {
    await api.delete(`${base.value}/logins/${target.id}`)
    await loadLogins()
  })
}

watch(() => props.tenantId, () => { logins.value = []; void loadLogins() }, { immediate: true })
onUnmounted(() => { gone = true; clearTimeout(poll) })
defineExpose({ logins, draft, adding, busy, error, createLogin, signIn, finish, cancel, confirmRemove, removing, viewURLs, loadLogins })
</script>

<style scoped>
.steel-mark { margin-right: 4px; vertical-align: -3px; }
.login-form { display: grid; gap: 12px; }
.login-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 0;
  border-top: 1px solid rgba(var(--v-border-color), .12);
}
.login-main { flex: 1 1 auto; min-width: 0; }
.login-actions { display: flex; flex: 0 0 auto; align-items: center; gap: 8px; }
@container browser-settings (max-width: 620px) {
  .login-row { flex-wrap: wrap; }
  .login-main { flex-basis: 100%; }
  .login-actions { flex: 1 1 100%; flex-wrap: wrap; }
}
</style>
