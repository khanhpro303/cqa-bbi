<!-- What one agent may do in a browser. The service itself (vendor keys, websites,
     sign-ins, limits) is set up once in AI Engines. The agent's own Save button
     saves this too. -->
<template>
  <div :inert="saving" class="browser-agent" data-testid="browser-agent-settings">
    <v-alert v-if="isNew" type="info" variant="tonal" density="compact">{{ t('bw_grant_new') }}</v-alert>
    <v-progress-linear v-else-if="loading" indeterminate color="primary" :aria-label="t('loading')" />
    <v-alert v-else-if="unavailable" :type="missing ? 'info' : 'error'" variant="tonal" density="compact" data-testid="browser-agent-message">
      {{ message }}
      <v-btn v-if="!missing" variant="text" size="small" @click="load">{{ t('retry') }}</v-btn>
    </v-alert>
    <template v-else>
      <div class="service" data-testid="browser-service">
        <span class="cqa-pill" :class="tenantEnabled ? 'is-success' : 'is-warning'">{{ t(tenantEnabled ? 'bw_service_on' : 'bw_service_off') }}</span>
        <span class="text-body-2 text-medium-emphasis flex-grow-1 min-w-0">{{ t(`bw_service_${canViewSetup ? 'where' : 'ask'}${tenantEnabled ? '' : '_off'}`) }}</span>
        <!-- A new tab: the edits of this agent stay open here. -->
        <v-btn v-if="canViewSetup" size="small" variant="tonal" append-icon="mdi-open-in-new" :to="`/${tenantId}/ai-engines?section=browser`" target="_blank" data-testid="browser-open-setup">{{ t('bw_service_open') }}</v-btn>
      </div>

      <v-alert v-if="message" type="error" role="alert" variant="tonal" density="compact" class="mt-3" data-testid="browser-agent-message">{{ message }}</v-alert>
      <v-alert v-if="runtimeChanged" type="warning" variant="tonal" density="compact" class="mt-3" data-testid="browser-runtime-changed">{{ t('bw_grant_runtime') }}</v-alert>
      <v-alert v-else-if="onLangflow" type="info" variant="tonal" density="compact" class="mt-3" data-testid="browser-needs-native">{{ t('bw_grant_langflow') }}</v-alert>

      <fieldset class="grant" :disabled="!canChange">
        <v-switch
          v-model="grant.enabled"
          color="primary"
          density="compact"
          hide-details
          :label="t('bw_grant_enable')"
          :disabled="!canChange || (!tenantEnabled && !grant.enabled)"
          data-testid="browser-grant"
        />
        <v-select
          v-if="siteItems.length || !openSites"
          v-model="grant.entries"
          :items="siteItems"
          multiple
          chips
          closable-chips
          :label="t(openSites ? 'bw_grant_sites_open' : 'bw_grant_sites')"
          :hint="openSites ? t('bw_grant_sites_open_hint') : siteItems.length ? undefined : t('bw_grant_sites_none')"
          persistent-hint
          :readonly="!canChange"
          :error-messages="errors.entries"
        />
        <v-select
          v-model="grant.tools"
          :items="actionItems"
          multiple
          chips
          closable-chips
          :label="t('bw_grant_tools')"
          :hint="t(openSites ? 'bw_grant_tools_hint' : 'bw_grant_tools_hint_listed')"
          persistent-hint
          :readonly="!canChange"
          :error-messages="errors.tools"
        />
        <v-select
          v-if="loginOptions.length"
          v-model="grant.logins"
          :items="loginItems"
          multiple
          chips
          closable-chips
          :label="t('bw_agent_logins')"
          :hint="t('bw_agent_logins_hint')"
          persistent-hint
          :readonly="!canChange"
          :error-messages="errors.logins"
          data-testid="browser-agent-logins"
        />
      </fieldset>

      <div v-if="managerCanEdit && (grantDirty || (grant.enabled && grant.entries.length))" class="test-row">
        <span class="text-body-2 text-medium-emphasis flex-grow-1 min-w-0" role="status">{{ grantDirty ? t('bw_grant_unsaved') : grant.entries.length ? t('bw_test_hint') : '' }}</span>
        <v-select v-if="grant.enabled && grant.entries.length > 1" v-model="testEntry" :items="grant.entries" :label="t('bw_test_page')" density="compact" hide-details class="test-entry" />
        <v-btn
          v-if="grant.enabled && grant.entries.length"
          variant="outlined"
          size="small"
          :loading="testing || (saving && testAfterSave)"
          :disabled="saving || testing || runtimeChanged || !testEntryAvailable"
          data-testid="browser-test"
          @click="grantDirty ? saveAndTest() : testConnection()"
        >{{ t(grantDirty ? 'bw_save_test' : 'test_connection') }}</v-btn>
      </div>
      <v-alert v-if="testResult" :type="testResult.type" variant="tonal" density="compact" class="mt-3" :role="testResult.type === 'error' ? 'alert' : 'status'" data-testid="browser-test-result">{{ testResult.text }}</v-alert>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { BROWSER_ACTIONS, browserError, browserMissing, siteHost, type BrowserAgentGrant, type BrowserLogin, type BrowserSite } from './browserTypes'

const props = defineProps<{
  tenantId: string
  agentId: string
  runtime: string
  readonly?: boolean
}>()
const emit = defineEmits<{ 'grant-saved': [] }>()
const authStore = useAuthStore()
const { t } = useI18n()
const isManager = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const managerCanEdit = computed(() => isManager.value && authStore.canEdit('ai_agent_management') && !props.readonly)
const canViewSetup = computed(() => isManager.value && authStore.canView('ai_engines'))
const isNew = computed(() => !props.agentId)
const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const testAfterSave = ref(false)
const unavailable = ref(false)
const missing = ref(false)
const tenantEnabled = ref(false)
// With open websites, an agent may work without any saved start page.
const openSites = ref(false)
const sites = ref<BrowserSite[]>([])
const loginOptions = ref<BrowserLogin[]>([])
const message = ref('')
const testResult = ref<{ type: 'error' | 'success'; text: string } | null>(null)
const errors = ref<Record<string, string>>({})
const testEntry = ref('')
const savedGrant = ref('')
const grant = ref<BrowserAgentGrant>({
  version: '', enabled: false, runtime: props.runtime, entries: [], tools: [], flow_id: '', logins: [],
})
// Access belongs to the runtime it was given for. When the agent is saved with
// another one the server moves it along, which also changes its version.
const runtimeChanged = computed(() => !!grant.value.runtime && grant.value.runtime !== props.runtime)
// An agent still on Langflow needs a flow of its own for the browser. One that
// has it keeps it and can be edited or turned off; no new one is set up here.
const onLangflow = computed(() => grant.value.runtime === 'langflow' && !grant.value.flow_id?.trim())
const canChange = computed(() => managerCanEdit.value && !runtimeChanged.value && !onLangflow.value)
type GrantFields = Required<Pick<BrowserAgentGrant, 'enabled' | 'runtime' | 'entries' | 'tools' | 'flow_id' | 'logins'>>
const fields = (from: BrowserAgentGrant): GrantFields => ({
  enabled: !!from.enabled,
  runtime: from.runtime,
  entries: [...(from.entries || [])],
  tools: [...(from.tools || [])],
  flow_id: from.runtime === 'langflow' ? (from.flow_id || '').trim() : '',
  logins: [...(from.logins || [])],
})
const grantDirty = computed(() => !!savedGrant.value && JSON.stringify(fields(grant.value)) !== savedGrant.value)
const siteItems = computed(() => sites.value.map(site => ({ title: site.entry_url, value: site.entry_url })))
const actionItems = computed(() => BROWSER_ACTIONS.map(value => ({ value, title: t(`bw_act_${value}`) })))
const loginItems = computed(() => loginOptions.value.map(login => ({
  title: `${login.name} · ${siteHost(login.site)}${login.state === 'needed' ? ` (${t('bw_state_needed')})` : ''}`, value: login.id,
})))
const testEntryAvailable = computed(() => tenantEnabled.value && grant.value.enabled && sites.value.some(site => site.entry_url === testEntry.value))

function validate(): boolean {
  const next: Record<string, string> = {}
  const allowedEntries = new Set(sites.value.map(site => site.entry_url))
  if (grant.value.enabled && !grant.value.entries.length && !openSites.value) next.entries = t('bw_grant_need_site')
  else if (grant.value.entries.some(entry => !allowedEntries.has(entry))) next.entries = t('bw_grant_site_gone')
  if (grant.value.tools.some(tool => !(BROWSER_ACTIONS as readonly string[]).includes(tool))) next.tools = t('bw_tools_unknown')
  const chosen = loginOptions.value.filter(login => grant.value.logins?.includes(login.id)).map(login => login.site)
  if (new Set(chosen).size !== chosen.length) next.logins = t('bw_agent_logins_duplicate')
  errors.value = next
  return Object.keys(next).length === 0
}

const endpoint = computed(() => `/tenants/${props.tenantId}/browser-tasks/agents/${props.agentId}`)

function setChoices(data: BrowserAgentGrant) {
  loginOptions.value = data.login_options || []
  sites.value = data.sites || []
  tenantEnabled.value = !!data.tenant_enabled
  openSites.value = !!data.open_sites
}

function setGrant(data: BrowserAgentGrant) {
  grant.value = { version: data.version, ...fields(data), flow_id: data.flow_id || '' }
  savedGrant.value = JSON.stringify(fields(grant.value))
}

async function load() {
  if (isNew.value) return
  const url = endpoint.value
  changes++
  loading.value = true
  unavailable.value = false
  message.value = ''
  testResult.value = null
  errors.value = {}
  try {
    const { data } = await api.get(url)
    if (url !== endpoint.value) return
    setChoices(data)
    setGrant(data)
    testEntry.value = grant.value.entries[0] || ''
  } catch (cause) {
    if (url !== endpoint.value) return
    unavailable.value = true
    missing.value = browserMissing(cause)
    message.value = missing.value ? t('bw_unavailable') : browserError(cause, t('bw_grant_load_failed'))
  } finally {
    if (url === endpoint.value) loading.value = false
  }
}

// A removed website or sign-in is gone from every agent. Apply that to a copy
// of the access, the way the server does.
function prune(from: GrantFields): GrantFields {
  const entries = from.entries.filter(entry => sites.value.some(site => site.entry_url === entry))
  const logins = from.logins.filter(id => loginOptions.value.some(login => login.id === id))
  const lostAll = !entries.length && from.entries.length > 0 && !openSites.value
  return { ...from, entries, logins, enabled: from.enabled && !lostAll }
}

// Counts loads and writes: an answer asked for before one of them is stale.
let changes = 0

// Takes what changed on the server and keeps the edits here, unless somebody
// else changed this agent's access. Resolves to whether a save can follow.
async function catchUp(): Promise<boolean> {
  const at = changes
  const { data } = await api.get<BrowserAgentGrant>(endpoint.value)
  if (at !== changes) return false
  const edited = grantDirty.value
  setChoices(data)
  message.value = ''
  if (!edited) {
    setGrant(data)
    return true
  }
  const now = fields(data)
  const expected = prune(JSON.parse(savedGrant.value) as GrantFields)
  if (!expected.entries.length && !openSites.value) expected.enabled = false
  if (JSON.stringify(expected) !== JSON.stringify(now)) {
    message.value = t('bw_grant_conflict')
    return false
  }
  grant.value = { version: data.version, ...prune(fields(grant.value)), flow_id: grant.value.flow_id }
  savedGrant.value = JSON.stringify(now)
  errors.value = {}
  return true
}

// Back from the shared settings in another tab.
async function refresh() {
  if (isNew.value || loading.value || saving.value || testing.value || unavailable.value || !savedGrant.value) return
  try {
    await catchUp()
  } catch {
    // The next visit to this tab asks again.
  }
}

// Resolves to whether the access on screen is now the saved one.
async function save(): Promise<boolean> {
  if (testing.value || !managerCanEdit.value || loading.value || unavailable.value || saving.value || runtimeChanged.value || !validate()) return false
  saving.value = true
  changes++
  message.value = ''
  const put = async () => {
    const body = { version: grant.value.version, ...fields(grant.value) }
    const { data } = await api.put(endpoint.value, body)
    // The server answers with the access as it keeps it.
    setGrant({ ...body, ...data })
    if (data.sites) setChoices(data)
  }
  try {
    try {
      await put()
    } catch (cause: any) {
      // The version also moves with the shared settings and other agents.
      if (cause?.response?.status !== 409 || !await catchUp() || !validate()) throw cause
      await put()
    }
    emit('grant-saved')
    return true
  } catch (cause) {
    // A conflict already says what to do.
    message.value ||= browserError(cause, t('bw_grant_save_failed'))
    return false
  } finally {
    changes++
    saving.value = false
  }
}

async function saveAndTest() {
  testAfterSave.value = true
  try {
    if (await save()) await testConnection()
  } finally {
    testAfterSave.value = false
  }
}

async function testConnection() {
  if (testing.value || saving.value || !managerCanEdit.value || !testEntryAvailable.value || unavailable.value || runtimeChanged.value || grantDirty.value) return
  testing.value = true
  message.value = ''
  testResult.value = null
  try {
    const { data } = await api.post(`${endpoint.value}/test`, { entry_url: testEntry.value })
    testResult.value = { type: 'success', text: t(data.interaction_allowed ? 'bw_test_ok' : 'bw_test_ok_read', { page: data.page }) }
  } catch (cause) {
    testResult.value = { type: 'error', text: browserError(cause, t('bw_test_failed')) }
  } finally {
    testing.value = false
  }
}

watch(() => [props.agentId, props.tenantId] as const, load, { immediate: true })
watch(() => grant.value.entries, (entries) => {
  if (!entries.includes(testEntry.value)) testEntry.value = entries[0] || ''
}, { deep: true })
// A result speaks of the access that was tested.
watch(grantDirty, dirty => { if (dirty) testResult.value = null })
onMounted(() => window.addEventListener('focus', refresh))
onUnmounted(() => window.removeEventListener('focus', refresh))
defineExpose({ grant, sites, tenantEnabled, load, refresh, save, saveAndTest, saving, testing, testConnection, validate, loginOptions, runtimeChanged, grantDirty, testEntry, unavailable, errors })
</script>

<style scoped>
.browser-agent { container: browser-agent / inline-size; }
.service, .test-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.service > .text-body-2, .test-row > .text-body-2 { flex-basis: 220px; }
.service { padding: 10px 12px; border-radius: 10px; background: var(--cqa-tint); }
.grant { display: grid; gap: 14px; min-width: 0; margin: 12px 0 0; padding: 0; border: 0; }
.test-row { margin-top: 14px; }
.test-entry { min-width: min(240px, 100%); max-width: 420px; }
</style>
