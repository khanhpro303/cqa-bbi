<!-- The company's browser for agents, in the order it is set up: vendor keys,
     websites, the switch, then access per agent. One button saves it all. -->
<template>
  <v-card ref="card" class="browser-settings" data-testid="browser-settings">
    <header class="browser-head">
      <span class="cqa-fold-icon"><v-icon size="20">mdi-web</v-icon></span>
      <div class="flex-grow-1 min-w-0">
        <h2>{{ t('engine_browser') }}</h2>
        <p>{{ t('bw_desc') }}</p>
      </div>
      <span v-if="overall" class="cqa-pill" :class="overall.tone" data-testid="browser-state">{{ overall.text }}</span>
    </header>

    <div v-if="loading || loadFailed" class="px-4 px-sm-6 py-5">
      <v-progress-linear v-if="loading" indeterminate color="primary" :aria-label="t('loading')" />
      <v-alert v-else :type="unavailable ? 'info' : 'error'" variant="tonal" density="compact" data-testid="browser-settings-error">
        {{ error }}
        <v-btn v-if="!unavailable" variant="text" size="small" @click="load">{{ t('retry') }}</v-btn>
      </v-alert>
    </div>

    <template v-else>
      <p v-if="readonly" class="read-only" data-testid="browser-read-only">{{ t('bw_read_only') }}</p>
      <ol class="steps" :inert="saving">
        <li v-for="(step, index) in steps" :key="step.key" class="step" :data-testid="`browser-step-${step.key}`">
          <span class="step-mark" :class="{ 'is-done': step.done }" aria-hidden="true">
            <v-icon v-if="step.done" size="16">mdi-check</v-icon><template v-else>{{ index + 1 }}</template>
          </span>
          <div class="step-main">
            <div class="step-head">
              <h3><span class="d-sr-only">{{ t('bw_step_number', { n: index + 1 }) }}</span> {{ t(`bw_step_${step.key}`) }}</h3>
              <span class="cqa-pill" :class="step.tone" :data-testid="`browser-step-${step.key}-state`">{{ step.state }}</span>
            </div>

            <!-- Browser vendors and their keys -->
            <BrowserVendors
              v-if="step.key === 'key'"
              v-model:steel-key="apiKey"
              v-model:account-id="accountId"
              v-model:api-token="apiToken"
              v-model:preferred="settings.vendor"
              :steel="settings.steel"
              :kitesurf="settings.kitesurf"
              :optional="!!settings.health && !settings.steel?.required"
              :choice="choice"
              :can-set-key="canSetKey"
              :readonly="readonly"
              :errors="fieldErrors"
              @fixed="fixed"
              @remove="removing = $event"
              @submit="save"
            />

            <!-- Websites and their sign-ins -->
            <template v-else-if="step.key === 'sites'">
              <v-radio-group v-model="settings.open_sites" :disabled="readonly" color="primary" hide-details density="compact" :aria-label="t('bw_step_sites')" data-testid="browser-open-sites" @update:model-value="fixed('sites')">
                <v-radio :value="false" :label="t('bw_sites_listed')" />
                <v-radio :value="true" :label="t('bw_sites_open')" />
              </v-radio-group>
              <p class="step-text mt-1">{{ t(settings.open_sites ? 'bw_sites_open_hint' : 'bw_sites_listed_hint') }}</p>
              <v-alert v-if="settings.open_sites && settings.health && !settings.health.task_origins" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="browser-open-sites-runner">
                {{ t('bw_sites_open_outdated') }}
              </v-alert>
              <v-alert v-if="fieldErrors.sites" type="error" variant="tonal" density="compact" class="mb-3" role="alert" tabindex="-1" data-field-error>{{ fieldErrors.sites }}</v-alert>

              <div v-for="(site, siteIndex) in settings.sites" :key="site.key" class="cqa-panel site" :data-testid="`browser-site-${siteIndex}`">
                <div class="d-flex align-start ga-2">
                  <v-text-field
                    v-model.trim="site.entry_url"
                    :label="t('bw_site_url')"
                    placeholder="https://portal.example.com/reports"
                    density="compact"
                    hide-details="auto"
                    :readonly="readonly"
                    :error-messages="fieldErrors[`site_${site.key}`]"
                    data-field
                    class="flex-grow-1"
                    @update:model-value="fixed(`site_${site.key}`)"
                  />
                  <v-btn v-if="!readonly" icon="mdi-delete-outline" variant="text" color="error" size="small" :aria-label="t('bw_site_remove', { url: site.entry_url })" @click="settings.sites.splice(siteIndex, 1)" />
                </div>
                <!-- With open websites the agent's own list of actions applies. -->
                <details v-if="!settings.open_sites || corrected.has(site.key)" class="site-actions" :open="unfolded.has(site.key)" @toggle="fold(site.key, $event)">
                  <summary>
                    <v-icon size="16">mdi-chevron-right</v-icon>
                    {{ site.pages.length ? t('bw_pages_count', { n: site.pages.length }) : t('bw_pages_none') }}
                  </summary>
                  <p class="step-text mt-2">{{ t('bw_pages_hint') }}</p>
                  <div v-for="(page, pageIndex) in site.pages" :key="page.key" class="action-row">
                    <v-text-field v-model.trim="page.url" data-field :label="t('bw_page_url')" density="compact" hide-details="auto" :readonly="readonly" :error-messages="fieldErrors[`page_${page.key}`]" @update:model-value="fixed(`page_${page.key}`)" />
                    <v-select v-model="page.tools" data-field :items="actionItems" multiple chips closable-chips density="compact" hide-details="auto" :label="t('bw_page_tools')" :readonly="readonly" :error-messages="fieldErrors[`tools_${page.key}`]" @update:model-value="fixed(`tools_${page.key}`)" />
                    <v-btn v-if="!readonly" icon="mdi-close" variant="text" size="small" :aria-label="t('bw_page_remove', { url: page.url })" @click="site.pages.splice(pageIndex, 1)" />
                  </div>
                  <v-btn v-if="!readonly" size="small" variant="text" prepend-icon="mdi-plus" @click="addPage(site)">{{ t('bw_page_add') }}</v-btn>
                </details>
              </div>
              <v-btn v-if="!readonly" size="small" variant="tonal" prepend-icon="mdi-plus" data-testid="browser-site-add" @click="addSite">{{ t(settings.open_sites ? 'bw_site_add_shortcut' : 'bw_site_add') }}</v-btn>
              <p v-if="!settings.steel?.required && !anyKey" class="step-text mt-2">{{ t('bw_sites_own_browser') }}</p>

              <template v-if="settings.steel">
                <v-divider class="my-4" />
                <BrowserLogins :ref="setLoginList" :tenant-id="tenantId" :has-key="hasKey" :readonly="readonly" />
              </template>
            </template>

            <!-- The switch and its limits -->
            <template v-else-if="step.key === 'service'">
              <v-switch v-model="settings.enabled" color="primary" density="compact" hide-details :label="t('bw_enable')" :disabled="readonly" data-testid="browser-enabled" @update:model-value="fixed('enabled'); fixed('sites'); fixed('key')" />
              <p class="step-text">{{ t('bw_enable_hint') }}</p>
              <v-alert v-if="fieldErrors.enabled" type="error" variant="tonal" density="compact" class="mb-3" role="alert" tabindex="-1" data-field-error>{{ fieldErrors.enabled }}</v-alert>
              <v-alert v-if="!settings.health" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="browser-runner-offline">
                {{ t(settings.enabled ? 'bw_offline_on' : 'bw_offline') }}
                <v-btn variant="text" size="small" :loading="checking" @click="refresh">{{ t('bw_check_again') }}</v-btn>
              </v-alert>
              <details class="cqa-panel cqa-fold" :open="unfolded.has('limits')" @toggle="fold('limits', $event)">
                <summary>
                  <span class="cqa-fold-name">
                    <strong>{{ t('bw_limits') }}</strong>
                    <small>{{ t('bw_limits_now', { tokens: Number(settings.max_tokens).toLocaleString(locale), seconds: settings.max_seconds }) }}</small>
                  </span>
                  <v-icon size="20">mdi-chevron-down</v-icon>
                </summary>
                <div class="cqa-fold-body limits">
                  <v-text-field v-model.number="settings.max_tokens" data-field type="number" min="1000" max="40000" step="1000" density="compact" hide-details="auto" :label="t('bw_max_tokens')" :readonly="readonly" :error-messages="fieldErrors.max_tokens" @update:model-value="fixed('max_tokens')" />
                  <v-text-field v-model.number="settings.max_seconds" data-field type="number" min="30" max="600" step="30" density="compact" hide-details="auto" :label="t('bw_max_seconds')" :readonly="readonly" :error-messages="fieldErrors.max_seconds" @update:model-value="fixed('max_seconds')" />
                </div>
              </details>
              <p v-if="settings.health" class="step-text mt-2 mb-0" data-testid="browser-health">
                {{ t('bw_health', { active: settings.health.active, capacity: settings.health.capacity, parked: settings.health.parked, parkedCapacity: settings.health.parked_capacity }) }}
              </p>
            </template>

            <!-- Access is kept on each agent -->
            <template v-else>
              <p class="step-text">{{ t(canEditAgents ? 'bw_agents_hint' : 'bw_agents_other') }}</p>
              <!-- A new tab: edits here stay, and the count follows on return. -->
              <v-btn v-if="canOpenAgents" size="small" variant="tonal" append-icon="mdi-open-in-new" :to="`/${tenantId}/ai-agents`" target="_blank" data-testid="browser-open-agents">{{ t('bw_agents_open') }}</v-btn>
            </template>
          </div>
        </li>
      </ol>

      <footer v-if="!readonly" class="cqa-foot browser-foot">
        <!-- Beside the button: the field in question can be screens away. -->
        <v-alert v-if="error || conflict" type="error" variant="tonal" density="compact" class="foot-error" role="alert" data-testid="browser-settings-error">
          {{ [error, conflict ? t('bw_conflict') : ''].filter(Boolean).join(' ') }}
          <v-btn v-if="conflict" variant="text" size="small" data-testid="browser-reload" @click="load">{{ t('bw_reload') }}</v-btn>
        </v-alert>
        <span role="status" data-testid="browser-unsaved">{{ unsaved.length ? t('bw_unsaved', { names: unsaved.join(', ') }) : t('bw_all_saved') }}</span>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="!dirty" data-testid="browser-save" @click="save">{{ t('save') }}</v-btn>
      </footer>
    </template>

    <v-dialog :model-value="!!removing" max-width="440" @update:model-value="removing = null" @after-leave="keyFocusBack">
      <v-card v-if="removing" data-testid="key-confirm">
        <v-card-title class="d-flex align-center ga-2 text-wrap"><img :src="BROWSER_VENDORS[removing].logo" alt="" width="20" height="20" class="flex-shrink-0">{{ t('bw_key_delete', { vendor: BROWSER_VENDORS[removing].name }) }}</v-card-title>
        <v-card-text>{{ t(`bw_${removing}_delete_body`) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="removing = null">{{ t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" data-testid="key-confirm-remove" @click="clearKey(removing)">{{ t('bw_remove') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch, type ComponentPublicInstance } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { useFocusBack } from '../../utils/focusBack'
import BrowserLogins from './BrowserLogins.vue'
import BrowserVendors from './BrowserVendors.vue'
import {
  BROWSER_ACTIONS, BROWSER_VENDORS, browserError, browserMissing, isExactHTTPSURL,
  type BrowserHealth, type BrowserTenantSettings, type BrowserVendor,
} from './browserTypes'

interface ActionPageDraft { key: number; url: string; tools: string[] }
interface SiteDraft { key: number; entry_url: string; pages: ActionPageDraft[] }
interface TenantDraft {
  version: string
  enabled: boolean
  max_tokens: number
  max_seconds: number
  open_sites: boolean
  sites: SiteDraft[]
  health: BrowserHealth | null
  steel: BrowserTenantSettings['steel']
  kitesurf: BrowserTenantSettings['kitesurf']
  vendor: BrowserVendor | ''
}
interface Step { key: 'key' | 'sites' | 'service' | 'agents'; done: boolean; state: string; tone: string }

const props = defineProps<{ tenantId: string; readonly?: boolean }>()
const emit = defineEmits<{ notify: [text: string, color: string] }>()
const { t, locale } = useI18n()
const auth = useAuthStore()
// Like the other vendor keys, only an owner changes it.
const canSetKey = computed(() => !props.readonly && auth.tenantPerms.role === 'owner')
const canOpenAgents = computed(() => auth.canView('ai_agent_management'))
const canEditAgents = computed(() => auth.canEdit('ai_agent_management'))
const actionItems = computed(() => BROWSER_ACTIONS.map(value => ({ value, title: t(`bw_act_${value}`) })))
const loading = ref(false)
const saving = ref(false)
const checking = ref(false)
const unavailable = ref(false)
const loadFailed = ref(false)
const error = ref('')
const fieldErrors = ref<Record<string, string>>({})
// Somebody else changed the settings on screen: only a reload gets further.
const conflict = ref(false)
const removing = ref<BrowserVendor | null>(null)
const keyFocusBack = useFocusBack(() => !!removing.value)
const apiKey = ref('')
const accountId = ref('')
const apiToken = ref('')
const card = ref<ComponentPublicInstance | null>(null)
// Inside v-for a plain ref would hold a list.
let loginList: InstanceType<typeof BrowserLogins> | null = null
const setLoginList = (el: unknown) => { loginList = el as typeof loginList }
// Agents that can take a browser task now: undefined while asking, null when
// this person cannot see all of them.
const grantedAgents = ref<number | null | undefined>(undefined)
const unfolded = reactive(new Set<number | 'limits'>())
// Websites whose actions stay on screen to be corrected, though they are not in
// use while any website may open.
const corrected = reactive(new Set<number>())
let nextKey = 1

const settings = ref<TenantDraft>({
  version: '', enabled: false, max_tokens: 40000, max_seconds: 600, open_sites: false, sites: [], health: null, steel: null, kitesurf: null, vendor: '',
})
// Sign-ins need the Steel key. For everything else either vendor will do.
const hasKey = computed(() => !!settings.value.steel?.has_key)
const anyKey = computed(() => hasKey.value || !!settings.value.kitesurf?.has_key)

// What is saved, by step. Version and health change without any edit.
interface Fingerprint { sites: string; service: string }
const fingerprint = (from: BrowserTenantSettings): Fingerprint => ({
  sites: JSON.stringify([!!from.open_sites, (from.sites || []).map(site => [site.entry_url,
    Object.entries(site.actions || {}).map(([url, tools]) => [url, [...new Set(tools)]])])]),
  service: JSON.stringify([!!from.enabled, from.max_tokens, from.max_seconds]),
})
const saved = ref<Fingerprint & { enabled: boolean; hasSites: boolean; vendor: BrowserVendor | '' } | null>(null)
const current = computed(() => fingerprint(toAPI()))
// The API form drops a page listed twice, but on screen it is an edit to correct.
const pageTwice = computed(() => settings.value.sites.some(site => new Set(site.pages.map(page => page.url.trim())).size < site.pages.length))
const sitesDirty = computed(() => !!saved.value && (saved.value.sites !== current.value.sites || pageTwice.value))
const serviceDirty = computed(() => !!saved.value && saved.value.service !== current.value.service)
const steelDirty = computed(() => canSetKey.value && !!settings.value.steel && !!apiKey.value.trim())
const kitesurfDirty = computed(() => canSetKey.value && !!settings.value.kitesurf && !!(accountId.value.trim() || apiToken.value.trim()))
// With one vendor there is nothing to choose.
const choice = computed(() => (hasKey.value || steelDirty.value) && (!!settings.value.kitesurf?.has_key || kitesurfDirty.value))
const vendorDirty = computed(() => !!saved.value && choice.value && settings.value.vendor !== saved.value.vendor)
const keyDirty = computed(() => steelDirty.value || kitesurfDirty.value || vendorDirty.value)
const policyDirty = computed(() => vendorDirty.value || sitesDirty.value || serviceDirty.value)
const dirty = computed(() => keyDirty.value || policyDirty.value)
const unsaved = computed(() => [
  ...(keyDirty.value ? [t('bw_step_key')] : []),
  ...(sitesDirty.value ? [t('bw_step_sites')] : []),
  ...(serviceDirty.value ? [t('bw_step_service')] : []),
])
const ready = computed(() => !loading.value && !loadFailed.value)

// An offline service cannot say whether it needs the key, so assume it does.
const keyNeeded = computed(() => {
  const { steel, health } = settings.value
  return !!steel && !anyKey.value && (steel.required || !health)
})
const steps = computed<Step[]>(() => {
  const { steel, open_sites, sites, enabled } = settings.value
  const needsKey = keyNeeded.value
  const list: Step[] = []
  if (steel) {
    list.push({
      key: 'key', done: anyKey.value && !keyDirty.value,
      state: t(keyDirty.value ? 'bw_unsaved_short' : anyKey.value ? 'bw_key_ready' : needsKey ? 'bw_key_none' : 'bw_optional'),
      tone: keyDirty.value ? 'is-info' : anyKey.value ? 'is-success' : needsKey ? 'is-warning' : 'is-quiet',
    })
  }
  const hasSites = open_sites || sites.length > 0
  list.push({
    key: 'sites', done: hasSites && !sitesDirty.value,
    state: sitesDirty.value ? t('bw_unsaved_short') : open_sites ? t('bw_sites_any') : sites.length ? t('bw_sites_count', { n: sites.length }) : t('bw_sites_none'),
    tone: sitesDirty.value ? 'is-info' : hasSites ? 'is-success' : 'is-warning',
  })
  list.push({
    key: 'service', done: enabled && !serviceDirty.value,
    state: t(serviceDirty.value ? 'bw_unsaved_short' : enabled ? 'bw_on' : 'bw_off'),
    tone: serviceDirty.value ? 'is-info' : enabled ? 'is-success' : 'is-warning',
  })
  // Without the service no agent has access, whatever its own switch says.
  const agents = saved.value?.enabled ? grantedAgents.value : null
  list.push({
    key: 'agents', done: !!agents,
    state: agents === undefined ? '…' : agents === null ? t(saved.value?.enabled ? 'bw_agents_elsewhere' : 'bw_agents_wait') : agents ? t('bw_agents_count', { n: agents }) : t('bw_agents_none'),
    tone: agents == null ? 'is-quiet' : agents ? 'is-success' : 'is-warning',
  })
  return list
})
// Steps that still keep a task from running, by what is saved.
const missing = computed(() => [
  ...(keyNeeded.value ? ['key'] : []),
  ...(!saved.value?.hasSites ? ['sites'] : []),
  ...(!saved.value?.enabled ? ['service'] : []),
  ...(!saved.value?.enabled || grantedAgents.value === 0 ? ['agents'] : []),
])
// One line for the whole page. It never claims more than the page knows.
const overall = computed<{ text: string; tone: string } | null>(() => {
  if (!ready.value) return null
  if (saved.value?.enabled && !settings.value.health) return { text: t('bw_not_answering'), tone: 'is-warning' }
  if (missing.value.length) return { text: t('bw_missing_count', { n: missing.value.length }), tone: 'is-warning' }
  if (grantedAgents.value === undefined) return null
  if (grantedAgents.value === null) return { text: t('bw_on_unknown'), tone: 'is-quiet' }
  return { text: t('bw_running'), tone: 'is-success' }
})

function apply(data: BrowserTenantSettings) {
  // The same website keeps its row, so an open fold stays open.
  const rows = new Map(settings.value.sites.map(site => [site.entry_url, site.key]))
  settings.value = {
    version: data.version,
    enabled: !!data.enabled,
    max_tokens: data.max_tokens || 40000,
    max_seconds: data.max_seconds || 600,
    open_sites: !!data.open_sites,
    health: data.health || null,
    steel: data.steel ? { ...data.steel } : null,
    kitesurf: data.kitesurf ? { ...data.kitesurf } : null,
    vendor: data.vendor || '',
    sites: (data.sites || []).map(site => ({
      key: rows.get(site.entry_url) ?? nextKey++,
      entry_url: site.entry_url,
      pages: Object.entries(site.actions || {}).map(([url, tools]) => ({ key: nextKey++, url, tools: [...tools] })),
    })),
  }
  const { enabled, open_sites, sites, vendor } = settings.value
  corrected.clear()
  if (enabled !== saved.value?.enabled) grantedAgents.value = undefined
  saved.value = { ...fingerprint(data), enabled, hasSites: open_sites || sites.length > 0, vendor }
}

function toAPI(): BrowserTenantSettings {
  return {
    version: settings.value.version,
    enabled: settings.value.enabled,
    max_tokens: Number(settings.value.max_tokens),
    max_seconds: Number(settings.value.max_seconds),
    open_sites: settings.value.open_sites,
    // Left out, the server keeps the stored choice. The one on screen is only
    // the vendor in use, which changes with the keys.
    vendor: (vendorDirty.value && settings.value.vendor) || undefined,
    sites: settings.value.sites.map(site => ({
      entry_url: site.entry_url.trim(),
      actions: Object.fromEntries(site.pages.map(page => [page.url.trim(), [...new Set(page.tools)]])),
    })),
  }
}

function addSite() {
  fixed('sites')
  settings.value.sites.push({ key: nextKey++, entry_url: '', pages: [] })
}

function addPage(site: SiteDraft) {
  site.pages.push({ key: nextKey++, url: site.entry_url, tools: [] })
}

const pageError = (site: SiteDraft) => site.pages.some(page => fieldErrors.value[`page_${page.key}`] || fieldErrors.value[`tools_${page.key}`])

// A corrected field is no longer red.
function fixed(name: string) {
  delete fieldErrors.value[name]
  // A key for either vendor will do.
  if (name.startsWith('kitesurf_') && !steelDirty.value) delete fieldErrors.value.key
}

function fold(key: number | 'limits', event: Event) {
  if ((event.target as HTMLDetailsElement).open) unfolded.add(key)
  else unfolded.delete(key)
}

// Opens what hides the first field in red and goes there.
async function showErrors() {
  for (const site of settings.value.sites) if (pageError(site)) {
    unfolded.add(site.key)
    corrected.add(site.key)
  }
  if (fieldErrors.value.max_tokens || fieldErrors.value.max_seconds) unfolded.add('limits')
  await nextTick()
  const field = card.value?.$el?.querySelector?.('[data-field].v-input--error input, [data-field-error]') as HTMLElement | null
  field?.scrollIntoView?.({ block: 'center' })
  field?.focus?.({ preventScroll: true })
}

function validate(): boolean {
  const errors: Record<string, string> = {}
  const { enabled, open_sites, sites, steel } = settings.value
  const maxTokens = Number(settings.value.max_tokens)
  const maxSeconds = Number(settings.value.max_seconds)
  if (!Number.isInteger(maxTokens) || maxTokens < 1000 || maxTokens > 40000) errors.max_tokens = t('bw_max_tokens_range')
  if (!Number.isInteger(maxSeconds) || maxSeconds < 30 || maxSeconds > 600) errors.max_seconds = t('bw_max_seconds_range')
  const entries = new Set<string>()
  sites.forEach(site => {
    if (!isExactHTTPSURL(site.entry_url)) errors[`site_${site.key}`] = t('bw_url_invalid')
    else if (entries.has(site.entry_url)) errors[`site_${site.key}`] = t('bw_url_duplicate')
    entries.add(site.entry_url)
    const pages = new Set<string>()
    site.pages.forEach(page => {
      if (!isExactHTTPSURL(page.url)) errors[`page_${page.key}`] = t('bw_url_invalid')
      else if (pages.has(page.url)) errors[`page_${page.key}`] = t('bw_url_duplicate')
      pages.add(page.url)
      if (!page.tools.length) errors[`tools_${page.key}`] = t('bw_tools_required')
      else if (page.tools.some(tool => !(BROWSER_ACTIONS as readonly string[]).includes(tool))) errors[`tools_${page.key}`] = t('bw_tools_unknown')
    })
  })
  if (enabled && !sites.length && !open_sites) errors.sites = t('bw_need_site')
  if (kitesurfDirty.value) {
    if (!/^[0-9a-f]{32}$/i.test(accountId.value.trim())) errors.kitesurf_account = t('bw_kitesurf_account_invalid')
    if (!apiToken.value.trim()) errors.kitesurf_token = t('bw_kitesurf_token_missing')
  }
  if (enabled && steel?.required && !anyKey.value && !keyDirty.value) errors[canSetKey.value ? 'key' : 'enabled'] = t(canSetKey.value ? 'bw_need_key' : 'bw_need_key_owner')
  fieldErrors.value = errors
  return Object.keys(errors).length === 0
}

let grantedRequest = 0
async function loadGranted() {
  if (!canOpenAgents.value) {
    grantedAgents.value = null
    return
  }
  const request = ++grantedRequest
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/browser-tasks`)
    if (request !== grantedRequest) return
    const count = (data?.agents || []).length
    // The list leaves out Sales agents this person may not see.
    grantedAgents.value = count || auth.canView('sales_agent_management') ? count : null
  } catch {
    if (request === grantedRequest) grantedAgents.value = null
  }
}

async function load() {
  const tenant = props.tenantId
  changes++
  loading.value = true
  unavailable.value = false
  loadFailed.value = false
  conflict.value = false
  error.value = ''
  fieldErrors.value = {}
  apiKey.value = accountId.value = apiToken.value = ''
  grantedAgents.value = undefined
  try {
    const { data } = await api.get(`/tenants/${tenant}/browser-tasks/settings`)
    if (tenant !== props.tenantId) return
    apply(data)
    void loadGranted()
  } catch (cause: any) {
    if (tenant !== props.tenantId) return
    unavailable.value = browserMissing(cause)
    loadFailed.value = true
    error.value = unavailable.value ? t('bw_unavailable') : browserError(cause, t('bw_load_failed'))
  } finally {
    if (tenant === props.tenantId) loading.value = false
  }
}

// Counts loads and writes: an answer asked for before one of them is stale.
let changes = 0

// Takes what changed on the server and keeps the edits here. Access given to an
// agent moves the version of these settings, so that alone is no conflict.
// Resolves to whether the version on screen is now the current one.
async function catchUp(): Promise<boolean> {
  const at = changes
  const { data } = await api.get<BrowserTenantSettings>(`/tenants/${props.tenantId}/browser-tasks/settings`)
  if (at !== changes) return false
  const server = fingerprint(data)
  const before = saved.value
  const same = !!before && server.service === before.service && server.sites === before.sites
  const mine = current.value
  const vendor = data.vendor || ''
  const chosen = vendorDirty.value ? settings.value.vendor : vendor
  if (same) {
    settings.value.version = data.version
    settings.value.health = data.health || null
    settings.value.steel = data.steel ? { ...data.steel } : null
    settings.value.kitesurf = data.kitesurf ? { ...data.kitesurf } : null
    before.vendor = vendor
  } else if ((sitesDirty.value || serviceDirty.value) && (server.sites !== mine.sites || server.service !== mine.service)) {
    conflict.value = true
    return false
  } else apply(data)
  settings.value.vendor = chosen
  void loadGranted()
  return true
}

// On return to this tab, or on request while the service is offline.
async function refresh() {
  if (!ready.value || saving.value || checking.value || conflict.value) return
  checking.value = true
  try {
    await catchUp()
  } catch {
    // The page keeps what it has. Save reports what goes wrong.
  } finally {
    checking.value = false
  }
}

async function putKey(vendor: BrowserVendor, body: object) {
  changes++
  const { data } = await api.put(`/tenants/${props.tenantId}/browser-tasks/settings/${vendor}`, body)
  const shown = choice.value ? settings.value.vendor : ''
  if (vendor === 'steel') apiKey.value = ''
  else accountId.value = apiToken.value = ''
  const state = settings.value[vendor]
  if (state) state.has_key = !!data.has_key
  // A key added or removed can move the websites without a sign-in. The default
  // on screen stays, and is saved with the settings if the server has another.
  if (saved.value && data.vendor !== undefined) {
    saved.value.vendor = data.vendor
    settings.value.vendor = (choice.value && shown) || data.vendor
  }
  // Sign-in windows opened with the old key are closed now.
  if (vendor === 'steel') void loginList?.loadLogins?.()
}

async function putPolicy() {
  const put = () => api.put(`/tenants/${props.tenantId}/browser-tasks/settings`, toAPI())
  changes++
  try {
    return (await put()).data
  } catch (cause: any) {
    // An agent got access since the page was read. Its version is enough.
    if (cause?.response?.status !== 409 || !await catchUp()) throw cause
    // Somebody may have saved exactly these edits, or an earlier try did.
    return policyDirty.value ? (await put()).data : null
  }
}

// Keys go first: turning the service on can depend on them. Only what changed
// is sent, so a key alone never touches the policy of the agents.
async function save() {
  if (props.readonly || saving.value || !ready.value || !dirty.value || conflict.value) return
  error.value = ''
  if (!validate()) {
    error.value = t('bw_fix_errors')
    void showErrors()
    return
  }
  saving.value = true
  const keysSaved: string[] = []
  const report = (reason: string | false) => {
    error.value = [...keysSaved.map(vendor => t('bw_key_saved', { vendor })), reason].filter(Boolean).join(' ')
  }
  const pasted: Array<[BrowserVendor, object]> = [
    ...(steelDirty.value ? [['steel', { api_key: apiKey.value.trim() }] as [BrowserVendor, object]] : []),
    ...(kitesurfDirty.value ? [['kitesurf', { account_id: accountId.value.trim(), api_token: apiToken.value.trim() }] as [BrowserVendor, object]] : []),
  ]
  try {
    for (const [vendor, body] of pasted) {
      const { name } = BROWSER_VENDORS[vendor]
      try {
        await putKey(vendor, body)
        keysSaved.push(name)
      } catch (cause: any) {
        // Only a 400 is about the key itself. Otherwise the vendor did not answer.
        const refused = cause?.response?.status === 400
        const reason = browserError(cause, t('bw_key_failed', { vendor: name }))
        if (refused) {
          fieldErrors.value = { [vendor === 'steel' ? 'key' : 'kitesurf_token']: reason }
          void showErrors()
        }
        report(refused ? t('bw_fix_errors') : reason)
        return
      }
    }
    if (policyDirty.value) {
      const data = await putPolicy()
      if (data) apply(data)
      void loadGranted()
    }
    emit('notify', t('bw_saved'), 'success')
  } catch (cause) {
    report(!conflict.value && browserError(cause, t('bw_save_failed')))
  } finally {
    changes++
    saving.value = false
  }
}

async function clearKey(vendor: BrowserVendor) {
  removing.value = null
  if (saving.value || !canSetKey.value) return
  saving.value = true
  error.value = ''
  try {
    await putKey(vendor, { clear_key: true })
    emit('notify', t('bw_key_removed', { vendor: BROWSER_VENDORS[vendor].name }), 'success')
  } catch (cause) {
    error.value = browserError(cause, t('bw_key_failed', { vendor: BROWSER_VENDORS[vendor].name }))
  } finally {
    changes++
    saving.value = false
    // The button that opened the question may be gone.
    await nextTick()
    card.value?.$el?.querySelector?.(`[data-testid="vendor-${vendor}"] input`)?.focus?.()
  }
}

watch(() => props.tenantId, load, { immediate: true })
// Two new keys: show what the server would do without a choice.
watch(choice, on => { if (on && !settings.value.vendor) settings.value.vendor = 'steel' })
onMounted(() => window.addEventListener('focus', refresh))
onUnmounted(() => window.removeEventListener('focus', refresh))
defineExpose({ dirty, unsaved, steps, missing, overall, loading, saving, settings, apiKey, accountId, apiToken, choice, load, refresh, save, clearKey, validate, addSite, addPage, fieldErrors, error, conflict, unavailable, loadFailed })
</script>

<style scoped>
/* The footer sticks to the window, so the card clips without a scroll box. */
.browser-settings { overflow: clip; container: browser-settings / inline-size; }
.browser-head { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; padding: 20px 24px; border-bottom: 1px solid var(--cqa-line); }
.browser-head > div { flex-basis: 220px; }
.browser-head h2, .browser-head p { margin: 0; }
.browser-head h2 { font-size: 1.125rem; font-weight: 650; }
.browser-head p, .step-text { color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; }
.steps { margin: 0; padding: 8px 24px; list-style: none; }
.step { display: flex; gap: 16px; padding: 16px 0; }
.step + .step { border-top: 1px solid var(--cqa-line); }
.step-mark {
  display: grid;
  flex: none;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: rgba(var(--v-theme-on-surface), 0.07);
  font-size: 0.8125rem;
  font-weight: 650;
}
.step-mark.is-done { background: rgba(var(--v-theme-success), 0.14); color: rgb(var(--v-theme-success)); }
.step-main { flex: 1; min-width: 0; }
.step-head { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 4px 12px; min-height: 28px; margin-bottom: 6px; }
.step-head h3 { margin: 0; font-size: 1rem; font-weight: 600; }
.step-text { margin: 0 0 12px; }
.site { padding: 12px; margin-bottom: 12px; }
.site-actions { margin-top: 8px; }
.site-actions > summary { display: inline-flex; align-items: center; gap: 4px; min-height: 32px; cursor: pointer; font-size: 0.875rem; list-style: none; border-radius: 6px; }
.site-actions > summary::-webkit-details-marker { display: none; }
.site-actions > summary:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.site-actions[open] > summary > .v-icon { rotate: 90deg; }
.action-row { display: grid; grid-template-columns: minmax(0, 1.3fr) minmax(0, 1fr) auto; align-items: start; gap: 8px; margin-bottom: 8px; }
.limits { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.browser-foot { flex-wrap: wrap; padding: 10px 24px; }
.foot-error { flex: 1 0 100%; }
.read-only { margin: 0; padding: 12px 24px; border-bottom: 1px solid var(--cqa-line); background: var(--cqa-tint); font-size: 0.875rem; }
.browser-foot > span { flex: 1; min-width: 0; white-space: normal; }
@container browser-settings (max-width: 560px) {
  .browser-head { padding: 16px; }
  .steps { padding: 4px 16px; }
  /* The number sits beside the title only, so the fields get the full width. */
  .step { position: relative; display: block; }
  .step-mark { position: absolute; top: 16px; left: 0; }
  .step-head { padding-left: 40px; }
  .read-only { padding: 12px 16px; }
  .action-row, .limits { grid-template-columns: minmax(0, 1fr); }
  .browser-foot { padding: 8px 16px; }
}
</style>
