<template>
  <v-card variant="outlined" elevation="0" class="steel-card pa-3 pa-sm-4 my-4" data-testid="browser-steel">
    <div class="d-flex align-center flex-wrap ga-2">
      <img src="/assets/brand/steel-logo.svg" width="26" height="26" alt="">
      <span class="font-weight-bold">Steel</span>
      <v-chip size="small" variant="tonal" :color="hasKey ? 'success' : required ? 'warning' : undefined" data-testid="steel-state">
        {{ t(hasKey ? 'bw_steel_on' : 'bw_steel_off') }}
      </v-chip>
    </div>
    <div class="text-body-2 text-medium-emphasis mt-1">{{ t('bw_steel_desc') }}</div>

    <form v-if="canSetKey" class="key-row mt-3" @submit.prevent="saveKey(false)">
      <v-text-field
        v-model="apiKey"
        :label="t('bw_steel_key')"
        :placeholder="hasKey ? '••••••••' : ''"
        :persistent-placeholder="hasKey"
        type="password"
        autocomplete="new-password"
        density="compact"
        hide-details
        :disabled="!!busy"
        data-testid="steel-key"
      />
      <v-btn type="submit" color="primary" variant="flat" :loading="busy === 'key'" :disabled="!apiKey.trim() || !!busy" data-testid="steel-save">{{ t('save') }}</v-btn>
      <v-btn v-if="hasKey" type="button" variant="text" color="error" :disabled="!!busy" data-testid="steel-clear" @click="removing = { kind: 'key' }">{{ t('bw_remove') }}</v-btn>
    </form>
    <div v-else-if="!hasKey" class="text-body-2 mt-2" data-testid="steel-owner-only">{{ t('bw_key_owner') }}</div>
    <a v-if="!hasKey && canSetKey" href="https://app.steel.dev" target="_blank" rel="noopener noreferrer" class="text-caption d-inline-block mt-2">{{ t('bw_steel_get_key') }}</a>
    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3" role="alert" data-testid="steel-error">{{ error }}</v-alert>

    <template v-if="hasKey || logins.length">
      <v-divider class="my-4" />
      <div class="d-flex align-center flex-wrap ga-2">
        <span class="font-weight-medium">{{ t('bw_logins') }}</span>
        <v-spacer />
        <v-btn v-if="!readonly && hasKey && !adding" size="small" variant="tonal" prepend-icon="mdi-plus" data-testid="login-add" @click="adding = true">{{ t('bw_login_add') }}</v-btn>
      </div>
      <div class="text-body-2 text-medium-emphasis mt-1 mb-3">{{ t('bw_logins_desc') }}</div>

      <form v-if="adding" class="login-form mb-3" data-testid="login-form" @submit.prevent="createLogin">
        <v-text-field v-model="draft.name" :label="t('bw_login_name')" maxlength="120" density="compact" hide-details />
        <v-text-field v-model.trim="draft.login_url" :label="t('bw_login_url')" placeholder="https://erp.example.com/login" density="compact" hide-details="auto"
          :error-messages="draft.login_url && !isExactHTTPSURL(draft.login_url) ? t('bw_url_invalid') : undefined" />
        <v-text-field v-model.trim="draft.site_url" :label="t('bw_login_site')" :hint="t('bw_login_site_hint')" persistent-hint density="compact"
          :error-messages="draft.site_url && !isExactHTTPSURL(draft.site_url) ? t('bw_url_invalid') : undefined" />
        <div class="d-flex justify-end ga-2">
          <v-btn type="button" variant="text" :disabled="!!busy" @click="adding = false">{{ t('cancel') }}</v-btn>
          <v-btn type="submit" color="primary" variant="flat" :loading="busy === 'create'" :disabled="!draftValid || !!busy" data-testid="login-create">{{ t('bw_login_add') }}</v-btn>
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
            <v-btn icon="mdi-delete-outline" size="small" variant="text" color="error" :disabled="!!busy" :aria-label="t('bw_login_delete', { name: login.name })" @click="removing = { kind: 'login', login }" />
          </template>
        </div>
      </div>
    </template>

    <v-dialog :model-value="!!removing" max-width="440" @update:model-value="removing = null">
      <v-card v-if="removing" data-testid="steel-confirm">
        <v-card-title class="text-wrap">{{ removing.kind === 'key' ? t('bw_key_delete') : t('bw_login_delete', { name: removing.login.name }) }}</v-card-title>
        <v-card-text>{{ t(removing.kind === 'key' ? 'bw_key_delete_body' : hasKey ? 'bw_login_delete_body' : 'bw_login_delete_body_no_key') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="removing = null">{{ t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" data-testid="steel-confirm-remove" @click="confirmRemove">{{ t('bw_remove') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { browserError, isExactHTTPSURL, siteHost, type BrowserLogin } from './browserTypes'

const props = defineProps<{ tenantId: string; hasKey: boolean; required?: boolean; readonly?: boolean }>()
const emit = defineEmits<{
  notify: [text: string, color: string]
  'key-changed': [hasKey: boolean]
  'logins-changed': []
}>()

const { t, locale } = useI18n()
const auth = useAuthStore()
// Like the other vendor keys, only an owner changes it.
const canSetKey = computed(() => !props.readonly && auth.tenantPerms.role === 'owner')
const STATE_COLORS: Record<BrowserLogin['state'], string | undefined> = { needed: 'warning', signing_in: 'info', saving: 'info', ready: 'success' }
const base = computed(() => `/tenants/${props.tenantId}/browser-tasks/settings`)
const apiKey = ref('')
const logins = ref<BrowserLogin[]>([])
const adding = ref(false)
const draft = reactive({ name: '', login_url: '', site_url: '' })
const busy = ref('')
const error = ref('')
const removing = ref<{ kind: 'key' } | { kind: 'login'; login: BrowserLogin } | null>(null)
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

function saveKey(clear: boolean) {
  return run('key', 'bw_key_failed', async () => {
    const { data } = await api.put(`${base.value}/steel`, clear ? { clear_key: true } : { api_key: apiKey.value.trim() })
    apiKey.value = ''
    emit('key-changed', !!data.has_key)
    emit('notify', t(data.has_key ? 'bw_key_saved' : 'bw_key_removed'), 'success')
  })
}

async function changed() {
  await loadLogins()
  emit('logins-changed')
}

function createLogin() {
  if (!draftValid.value) return
  return run('create', 'bw_login_failed', async () => {
    await api.post(`${base.value}/logins`, { name: draft.name.trim(), login_url: draft.login_url, site_url: draft.site_url })
    Object.assign(draft, { name: '', login_url: '', site_url: '' })
    adding.value = false
    await changed()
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
    await changed()
  })
}

function finish(login: BrowserLogin) {
  return run(`finish-${login.id}`, 'bw_finish_failed', async () => {
    try {
      await api.post(`${base.value}/logins/${login.id}/finish`)
    } finally {
      delete viewURLs[login.id]
      await changed()
    }
  })
}

function cancel(login: BrowserLogin) {
  return run(`cancel-${login.id}`, 'bw_finish_failed', async () => {
    await api.delete(`${base.value}/logins/${login.id}/session`)
    delete viewURLs[login.id]
    await changed()
  })
}

function confirmRemove() {
  const target = removing.value
  removing.value = null
  if (!target) return
  if (target.kind === 'key') return saveKey(true)
  return run('delete', 'bw_delete_failed', async () => {
    await api.delete(`${base.value}/logins/${target.login.id}`)
    await changed()
  })
}

watch(() => props.tenantId, () => { logins.value = []; void loadLogins() }, { immediate: true })
onUnmounted(() => { gone = true; clearTimeout(poll) })
defineExpose({ apiKey, logins, draft, adding, busy, error, saveKey, createLogin, signIn, finish, cancel, confirmRemove, removing, viewURLs, loadLogins })
</script>

<style scoped>
.steel-card { border-color: rgba(var(--v-border-color), .2); }
.key-row { display: flex; align-items: center; gap: 8px; }
.key-row > :first-child { flex: 1 1 auto; min-width: 0; }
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
@media (max-width: 700px) {
  .key-row, .login-row { flex-wrap: wrap; }
  .key-row > :first-child, .login-main { flex-basis: 100%; }
  .login-actions { flex: 1 1 100%; flex-wrap: wrap; }
}
</style>
