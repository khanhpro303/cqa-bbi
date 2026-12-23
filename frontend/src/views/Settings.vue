<template>
  <div>
    <h1 class="text-h5 font-weight-bold mb-6">{{ $t('settings') }}</h1>

    <v-row>
      <v-col cols="12" md="3">
        <!-- Phone: one select instead of a list that pushes the content below the fold -->
        <v-select
          :model-value="activeTab"
          :items="tabOptions"
          item-title="title"
          item-value="value"
          :label="$t('settings')"
          hide-details
          class="d-md-none"
          data-testid="settings-section-select"
          @update:model-value="selectTab"
        />
        <v-card class="pa-2 d-none d-md-block">
          <v-list density="compact" nav>
            <v-list-item
              v-for="tab in tabs"
              :key="tab.value"
              :active="activeTab === tab.value"
              :prepend-icon="tab.icon"
              :title="tab.value === 'notifications' ? notificationRoutesTabLabel : $t(tab.label)"
              rounded="lg"
              color="primary"
              @click="selectTab(tab.value)"
            />
          </v-list>
        </v-card>
      </v-col>

      <v-col cols="12" md="9">
        <v-card v-if="activeTab === 'ai'" class="pa-4 pa-sm-6" data-testid="ai-provider-settings">
          <div class="text-subtitle-1 font-weight-bold mb-1">
            <v-icon start size="small">mdi-robot</v-icon>
            {{ $t('ai_config') }}
          </div>
          <div class="text-body-2 text-medium-emphasis mb-4">
            {{ $t('ai_keys_intro') }}
            <a href="#ai-task-provider-priorities" @click.prevent="focusProviderPriorities">{{ $t('tm_priority_title') }}</a>
          </div>

          <v-expansion-panels v-model="openProviders" multiple variant="accordion" class="mb-6">
            <v-expansion-panel
              v-for="option in providerOptions"
              :key="option.value"
              :value="option.value"
              :data-testid="`ai-provider-${option.value}`"
            >
              <v-expansion-panel-title>
                <div class="d-flex align-center flex-wrap ga-2">
                  <AIProviderIcon :provider="option.value" :size="20" variant="mark" />
                  <span class="font-weight-medium">{{ option.title }}</span>
                  <v-chip size="x-small" :color="creds.apiKeys[option.value] ? 'success' : 'grey'" variant="tonal">
                    {{ creds.apiKeys[option.value] ? $t(option.value === '9router' ? 'ai_token_saved' : 'ai_key_saved') : $t('ai_key_missing') }}
                  </v-chip>
                  <v-chip v-if="creds.defaultProvider === option.value" size="x-small" color="primary" variant="tonal">{{ $t('ai_default_provider') }}</v-chip>
                </div>
              </v-expansion-panel-title>
              <v-expansion-panel-text>
                <v-text-field
                  :readonly="!canEditProviderCredentials"
                  v-model="drafts[option.value].apiKey"
                  :label="$t(option.value === '9router' ? 'nine_router_api_key' : 'api_key')"
                  :type="drafts[option.value].showKey ? 'text' : 'password'"
                  :append-inner-icon="drafts[option.value].showKey ? 'mdi-eye-off' : 'mdi-eye'"
                  autocomplete="off"
                  class="mb-2"
                  :data-testid="`ai-key-${option.value}`"
                  @click:append-inner="drafts[option.value].showKey = !drafts[option.value].showKey"
                />

                <template v-if="option.value !== '9router'">
                  <v-switch
                    :disabled="!canEditProviderCredentials"
                    v-model="drafts[option.value].customUrl"
                    :label="$t('custom_api_url')"
                    color="primary"
                    density="compact"
                    hide-details
                    class="mb-2"
                  />
                  <div v-if="!drafts[option.value].customUrl" class="text-caption text-grey mb-2">{{ $t('custom_api_url_hint') }}</div>
                </template>
                <v-text-field
                  :readonly="!canEditProviderCredentials"
                  v-if="option.value === '9router' || drafts[option.value].customUrl"
                  v-model="drafts[option.value].baseUrl"
                  label="Base URL"
                  :placeholder="baseURLPlaceholders[option.value]"
                  :hint="option.value === '9router' ? $t('nine_router_url_hint') : ''"
                  persistent-hint
                  clearable
                  :rules="baseURLRules(option.value)"
                  class="mb-3"
                  :data-testid="`ai-base-url-${option.value}`"
                />

                <v-combobox
                  v-if="option.value === 'openrouter'"
                  :readonly="!canEditProviderCredentials"
                  :model-value="drafts.openrouter.model"
                  :items="openRouterModelItems"
                  item-title="value"
                  :filter-keys="['title', 'raw.title']"
                  :label="$t('openrouter_model_label')"
                  :placeholder="defaultModelByProvider.openrouter"
                  :hint="$t('openrouter_model_hint')"
                  :loading="catalog.openRouterStatus === 'loading'"
                  :return-object="false"
                  persistent-hint
                  clearable
                  class="mb-3"
                  data-testid="ai-model-openrouter"
                  @update:model-value="drafts.openrouter.model = $event ?? ''"
                >
                  <template #item="{ props: itemProps, item }">
                    <v-list-item v-bind="itemProps" role="option" :subtitle="item.title === item.value ? undefined : item.title" />
                  </template>
                </v-combobox>

                <ConnectionNotice
                  :notice="providerNotices[option.value].notice"
                  :name="providerNames[option.value]"
                  :save-label="$t(saveProviderLabel(option.value))"
                  class="mb-3"
                />
                <div class="d-flex flex-wrap align-center ga-2 mt-1">
                  <v-btn
                    color="primary"
                    variant="tonal"
                    :loading="drafts[option.value].saving"
                    :disabled="!canEditProviderCredentials || drafts[option.value].testing"
                    v-if="canEditProviderCredentials"
                    :data-testid="`ai-save-${option.value}`"
                    @click="saveProvider(option.value)"
                  >{{ $t(saveProviderLabel(option.value)) }}</v-btn>
                  <v-btn
                    variant="outlined"
                    :loading="drafts[option.value].testing"
                    v-if="canEditProviderCredentials"
                    :disabled="!canEditProviderCredentials || drafts[option.value].saving || (option.value === '9router' && !nineRouterDraftMatchesSaved)"
                    :data-testid="`ai-test-${option.value}`"
                    @click="testProvider(option.value)"
                  >{{ $t(option.value === '9router' ? 'ai_test_token' : option.value === 'openrouter' ? 'openrouter_test_model' : 'test_api_key') }}</v-btn>
                  <span
                    v-if="option.value === '9router' && canEditProviderCredentials && providerNotices['9router'].dirty"
                    class="text-caption text-medium-emphasis" role="status"
                  >{{ $t('conn_save_before_test') }}</span>
                </div>
              </v-expansion-panel-text>
            </v-expansion-panel>
          </v-expansion-panels>

          <div data-testid="ai-model-catalogs">
            <div class="text-subtitle-1 font-weight-bold mb-1">{{ $t('ai_catalogs_title') }}</div>
            <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('ai_catalogs_desc') }}</div>
            <v-table density="compact" class="mb-3 catalog-table">
              <tbody>
                <tr data-testid="ai-catalog-9router">
                  <td class="font-weight-medium">
                    <span class="d-inline-flex align-center ga-2">
                      <AIProviderIcon provider="9router" :size="18" variant="mark" />
                      <span>9router</span>
                    </span>
                  </td>
                  <td class="text-medium-emphasis">{{ nineRouterCatalogMessage }}</td>
                </tr>
                <tr data-testid="ai-catalog-openrouter">
                  <td class="font-weight-medium">
                    <span class="d-inline-flex align-center ga-2">
                      <AIProviderIcon provider="openrouter" :size="18" variant="mark" />
                      <span>OpenRouter (free)</span>
                    </span>
                  </td>
                  <td class="text-medium-emphasis">{{ openRouterCatalogMessage }}</td>
                </tr>
                <tr v-for="provider in keyedProviders" :key="provider" :data-testid="`ai-catalog-${provider}`">
                  <td class="font-weight-medium">
                    <span class="d-inline-flex align-center ga-2">
                      <AIProviderIcon :provider="provider" :size="18" variant="mark" />
                      <span>{{ keyedProviderLabel[provider] }}</span>
                    </span>
                  </td>
                  <td :class="keyedCatalogProblem(provider) ? 'text-warning' : 'text-medium-emphasis'">{{ keyedCatalogMessage(provider) }}</td>
                </tr>
              </tbody>
            </v-table>
            <v-btn
              variant="tonal"
              prepend-icon="mdi-refresh"
              :loading="refreshingCatalogs"
              data-testid="refresh-model-catalogs"
              @click="refreshCatalogs"
            >{{ $t('ai_catalogs_refresh') }}</v-btn>
          </div>
        </v-card>

        <section
          v-if="activeTab === 'ai'"
          id="ai-task-provider-priorities"
          ref="providerPriorities"
          aria-labelledby="ai-task-provider-priorities-title"
          tabindex="-1"
          class="mt-6 ai-task-provider-priorities"
        >
          <TaskModelsPanel
            :key="tenantId"
            :tenant-id="tenantId"
            :can-edit="canEditAI"
            :credentials="creds"
            @notify="(text, color) => showSnack(text, color ?? 'success')"
          />
        </section>

        <!-- General -->
        <!-- Analysis Settings -->
        <v-card v-if="activeTab === 'analysis'" class="pa-4 pa-sm-6">
          <div class="text-subtitle-1 font-weight-bold mb-4">
            <v-icon start size="small">mdi-chart-bar</v-icon>
            Cài đặt phân tích
          </div>

          <div class="text-subtitle-2 mb-2">Chế độ Batch (tối ưu chi phí)</div>
          <v-switch
            v-model="analysisSettings.batchMode"
            :disabled="!canEditAI"
            label="Bật chế độ Batch"
            hint="Gom nhiều cuộc chat vào 1 lần gọi AI. Tiết kiệm token nhưng có thể giảm độ chính xác."
            persistent-hint
            density="compact"
            color="primary"
            class="mb-3"
          />
          <v-select
            v-if="analysisSettings.batchMode"
            v-model="analysisSettings.batchSize"
            :readonly="!canEditAI"
            label="Số cuộc chat / batch"
            :items="[3, 5, 10, 15, 20, 30]"
            density="compact"
            class="mb-4"
            style="max-width: 200px"
          />

          <v-btn v-if="canEditAI" color="primary" :loading="savingAnalysis" @click="saveAnalysis">Lưu cài đặt</v-btn>
        </v-card>

        <!-- General -->
        <v-card v-if="activeTab === 'general'" class="pa-4 pa-sm-6">
          <div class="text-subtitle-1 font-weight-bold mb-4">
            <v-icon start size="small">mdi-cog</v-icon>
            {{ $t('general') }}
          </div>

          <v-text-field v-model="generalSettings.companyName" :label="$t('company_name')" class="mb-3" />
          <v-select
            v-model="generalSettings.timezone"
            :label="$t('timezone')"
            :items="['Asia/Ho_Chi_Minh', 'Asia/Bangkok', 'UTC', 'America/New_York']"
            class="mb-3"
          />
          <v-select
            v-model="generalSettings.language"
            :label="$t('language')"
            :items="[{ title: 'Tiếng Việt', value: 'vi' }, { title: 'English', value: 'en' }]"
            class="mb-3"
          />

          <v-text-field
            v-model.number="generalSettings.exchangeRate"
            :label="$t('exchange_rate_vnd')"
            type="number"
            suffix="VND = 1 USD"
            class="mb-3"
          />

          <v-text-field
            v-model="generalSettings.appUrl"
            label="URL ứng dụng"
            placeholder="https://cqa.yourdomain.com"
            hint="Cấu hình URL để hệ thống gửi link chính xác qua Telegram và Email"
            persistent-hint
            :rules="appUrlRules"
            class="mb-3"
          />

          <v-btn color="primary" :loading="savingGeneral" @click="saveGeneral">{{ $t('save_settings') }}</v-btn>
        </v-card>

        <v-card v-if="activeTab === 'facebook'" class="pa-4 pa-sm-6">
          <FacebookAccountManager :active="activeTab === 'facebook'" show-unavailable callback-tab="facebook" />
        </v-card>

        <NotificationRoutesSettings v-if="activeTab === 'notifications'" :tenant-id="tenantId" />
        <SePaySettings v-if="activeTab === 'sepay'" :tenant-id="tenantId" />
        <DeliveryGeographySettings
          v-if="activeTab === 'delivery-geography'"
          :tenant-id="tenantId"
          :can-edit="authStore.canEdit('settings')"
        />
        <WorkCalendarSettings
          v-if="activeTab === 'work-calendar'"
          :tenant-id="tenantId"
          :can-edit="authStore.canEdit('settings')"
        />
      </v-col>
    </v-row>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, defineAsyncComponent, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import AIProviderIcon from '../components/AIProviderIcon.vue'
import FacebookAccountManager from '../components/FacebookAccountManager.vue'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import NotificationRoutesSettings from '../components/settings/NotificationRoutesSettings.vue'
import WorkCalendarSettings from '../components/settings/WorkCalendarSettings.vue'
import { notificationRoutesText } from '../components/settings/notificationRoutesLocale'
import { useAuthStore } from '../stores/auth'
import {
  type AIProvider,
  clearNineRouterModels,
  type KeyedProvider,
  defaultModelByProvider,
  isKeyedProvider,
  keyedProviders,
  loadNineRouterModels,
  loadOpenRouterModels,
  loadProviderModels,
  openRouterOptions,
  parseProviderCredentials,
  providerOptions,
  useAIModelCatalog,
} from '../composables/aiModelCatalog'
import { useConnectionNotice } from '../composables/connectionNotice'
import ConnectionNotice from '../components/ConnectionNotice.vue'

const SePaySettings = defineAsyncComponent(() => import('../components/settings/SePaySettings.vue'))
const DeliveryGeographySettings = defineAsyncComponent(() => import('../components/settings/DeliveryGeographySettings.vue'))

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const i18n = useI18n()
const t = i18n.t
const locale = i18n.locale ?? ref('vi')
const tenantId = computed(() => route.params.tenantId as string)

const canViewAI = computed(() => authStore.canView('ai_configuration'))
const canEditAI = computed(() => authStore.canEdit('ai_configuration'))
const canEditProviderCredentials = computed(() => authStore.tenantPerms.role === 'owner' && canEditAI.value)
const providerPriorities = ref<HTMLElement | null>(null)
const notificationRoutesTabLabel = computed(() => notificationRoutesText(locale.value, 'tab'))
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')

const savingGeneral = ref(false)

const allTabs = [
  { label: 'ai_config', value: 'ai', icon: 'mdi-robot' },
  { label: 'analysis_settings', value: 'analysis', icon: 'mdi-chart-bar' },
  { label: '', value: 'notifications', icon: 'mdi-bell-cog-outline' },
  { label: 'sepay_tab', value: 'sepay', icon: 'mdi-bank-transfer' },
  { label: 'work_calendar_tab', value: 'work-calendar', icon: 'mdi-calendar-week' },
  { label: 'delivery_geography_tab', value: 'delivery-geography', icon: 'mdi-map-marker-radius-outline' },
  { label: 'general', value: 'general', icon: 'mdi-cog' },
  { label: 'facebook_account', value: 'facebook', icon: 'mdi-facebook' },
]
const tabs = computed(() => allTabs.filter(tab =>
  tab.value === 'ai' || tab.value === 'analysis' ? canViewAI.value : authStore.canView('settings'),
))
const tabOptions = computed(() => tabs.value.map(tab => ({
  value: tab.value,
  title: tab.value === 'notifications' ? notificationRoutesTabLabel.value : t(tab.label),
})))
const activeTab = computed(() => {
  const requested = typeof route.query.facebook_link === 'string' ? 'facebook' : route.query.tab
  return tabs.value.find(tab => tab.value === requested)?.value || tabs.value[0]?.value
})

function selectTab(tab: string) {
  void router.replace({ query: { ...route.query, tab }, hash: route.hash })
}

function focusProviderPriorities() {
  providerPriorities.value?.focus({ preventScroll: true })
  providerPriorities.value?.scrollIntoView({ block: 'start' })
}

// ---- provider settings ----
type ProviderDraft = { apiKey: string; baseUrl: string; model: string; customUrl: boolean; showKey: boolean; saving: boolean; testing: boolean }

const catalog = useAIModelCatalog()
const creds = reactive(parseProviderCredentials({}))
const drafts = reactive(Object.fromEntries(providerOptions.map(({ value }) => [value, {
  apiKey: '', baseUrl: '', model: value === 'openrouter' ? creds.openRouterModel : '', customUrl: false, showKey: false, saving: false, testing: false,
}])) as Record<AIProvider, ProviderDraft>)
// reactive() unwraps each provider's notice and dirty refs for the template.
const providerNotices = reactive(Object.fromEntries(providerOptions.map(({ value }) => [value,
  useConnectionNotice(() => [drafts[value].apiKey, draftBaseURL(value), value === 'openrouter' ? drafts[value].model : '']),
])) as Record<AIProvider, ReturnType<typeof useConnectionNotice>>)
const providerNames: Record<AIProvider, string> = { claude: 'Claude', gemini: 'Gemini', openai: 'OpenAI', openrouter: 'OpenRouter', '9router': '9router' }

function saveProviderLabel(provider: AIProvider) {
  if (provider === '9router') return 'nine_router_save_connection'
  return provider === 'openrouter' ? 'openrouter_save_connection' : 'save_ai_provider_credentials'
}

const openProviders = ref<AIProvider[]>([])
const openRouterModelItems = computed(() => {
  const items = openRouterOptions(catalog.openRouter)
  const freeRouter = defaultModelByProvider.openrouter
  if (!items.some(item => item.value === freeRouter)) items.unshift({ title: freeRouter, value: freeRouter })
  return items
})

const baseURLPlaceholders: Record<AIProvider, string> = {
  claude: 'https://api.anthropic.com',
  gemini: 'https://generativelanguage.googleapis.com',
  openai: 'https://api.openai.com/v1',
  openrouter: 'https://openrouter.ai/api/v1',
  '9router': 'https://router.example.com/v1',
}

function baseURLRules(provider: AIProvider) {
  const nineRouter = provider === '9router'
  return [
    (v: string) => !!v || (nineRouter ? 'Vui lòng nhập URL 9router' : 'Vui lòng nhập URL hoặc tắt tùy chỉnh'),
    (v: string) => !v || v.startsWith('http://') || v.startsWith('https://') || 'URL phải bắt đầu bằng http:// hoặc https://',
    (v: string) => !nineRouter || !v || /\/v1\/*$/.test(v.trim()) || 'URL 9router phải kết thúc bằng /v1',
  ]
}

function draftBaseURL(provider: AIProvider) {
  const draft = drafts[provider]
  return provider === '9router' || draft.customUrl ? (draft.baseUrl || '').trim() : ''
}

function resetDraft(provider: AIProvider) {
  const draft = drafts[provider]
  draft.apiKey = creds.apiKeys[provider] || ''
  draft.baseUrl = creds.baseURLs[provider] || ''
  draft.customUrl = !!draft.baseUrl
  if (provider === 'openrouter') draft.model = creds.openRouterModel
  providerNotices[provider].markSaved(!!draft.apiKey)
}

const sameURL = (a: string, b: string) => a.trim().replace(/\/+$/, '') === b.trim().replace(/\/+$/, '')
const hasSavedNineRouter = computed(() => !!creds.apiKeys['9router'] && !!creds.baseURLs['9router'])
const nineRouterDraftMatchesSaved = computed(() => hasSavedNineRouter.value &&
  drafts['9router'].apiKey === creds.apiKeys['9router'] &&
  sameURL(drafts['9router'].baseUrl || '', creds.baseURLs['9router'] || ''))

function failureDetail(err: any): string | undefined {
  const failure = err.response?.data
  return ['invalid_base_url', '9router_endpoint_changed', 'invalid_ai_configuration', 'api_test_failed'].includes(failure?.error)
    ? failure.details
    : undefined
}

// What is still missing before a provider can be saved or tested.
function missingProviderInput(provider: AIProvider) {
  const draft = drafts[provider]
  if (!draft.apiKey) return t('conn_need_api_key')
  if ((provider === '9router' || draft.customUrl) && !draftBaseURL(provider)) return t('conn_need_base_url')
  if (provider === 'openrouter' && !draft.model.trim()) return t('openrouter_model_required')
  return ''
}

async function saveProvider(provider: AIProvider) {
  if (!canEditProviderCredentials.value) return
  const draft = drafts[provider]
  const saveTenant = tenantId.value
  const request = providerNotices[provider].start()
  const missing = missingProviderInput(provider)
  if (missing) {
    request.saveFailed(missing)
    return
  }
  const baseURL = draftBaseURL(provider)
  const openRouterModel = provider === 'openrouter' ? draft.model.trim() : undefined
  const submitted = { apiKey: draft.apiKey, baseUrl: draft.baseUrl, customUrl: draft.customUrl, model: draft.model }
  draft.saving = true
  try {
    // The first key saved when the default provider has none becomes the
    // default, so a new tenant works without a trip to Model tác vụ.
    const becomeDefault = provider !== creds.defaultProvider && !creds.apiKeys[creds.defaultProvider] && provider !== '9router'
    const model = openRouterModel ?? (becomeDefault ? defaultModelByProvider[provider] : undefined)
    await api.put(`/tenants/${saveTenant}/settings/ai`, {
      provider,
      api_key: draft.apiKey,
      base_url: baseURL,
      ...(!becomeDefault && { credentials_only: true }),
      ...(model !== undefined && { model }),
    })
    request.saved()
    if (tenantId.value !== saveTenant || !await loadSettings([]) || tenantId.value !== saveTenant) return
    // A new key may see other models: read the list again.
    if (isKeyedProvider(provider) && creds.apiKeys[provider]) loadProviderModels(tenantId.value, provider, true)
    if (draft.apiKey === submitted.apiKey && draft.baseUrl === submitted.baseUrl && draft.customUrl === submitted.customUrl && draft.model === submitted.model) {
      resetDraft(provider)
      providerNotices[provider].start().saved(becomeDefault ? t('ai_became_default') : undefined)
    } else {
      // Edited while saving: those edits are still to be saved.
      providerNotices[provider].markSaved(true, request.submitted)
    }
    if (provider === '9router') {
      clearNineRouterModels()
      loadNineRouterModels(tenantId.value, true)
    }
  } catch (err: any) {
    request.saveFailed(failureDetail(err))
  } finally {
    draft.saving = false
  }
}

// "Kiểm tra key": a one-line call to the provider. For 9router the check is
// listing the routes of the saved connection, which needs no model ID.
async function testProvider(provider: AIProvider) {
  if (!canEditProviderCredentials.value) return
  const draft = drafts[provider]
  const request = providerNotices[provider].start()
  const missing = missingProviderInput(provider)
  if (missing) {
    request.testFailed(missing)
    return
  }
  draft.testing = true
  try {
    if (provider === '9router') {
      if (!nineRouterDraftMatchesSaved.value) {
        request.testFailed(t('conn_save_before_test'))
        return
      }
      await loadNineRouterModels(tenantId.value, true)
      if (catalog.nineRouterStatus === 'loaded') {
        request.passed(t('nine_router_models_count', { count: catalog.nineRouter.length }))
      } else {
        request.testFailed()
      }
      return
    }
    const baseURL = draftBaseURL(provider)
    const model = provider === 'openrouter' ? draft.model.trim() : provider === creds.defaultProvider ? '' : defaultModelByProvider[provider]
    await api.post(`/tenants/${tenantId.value}/settings/ai/test`, {
      provider,
      api_key: draft.apiKey,
      base_url: baseURL,
      model,
    })
    request.passed()
  } catch (err: any) {
    request.testFailed(failureDetail(err))
  } finally {
    draft.testing = false
  }
}

// ---- model lists that feed the Model tác vụ dropdowns ----
const refreshingCatalogs = ref(false)

const nineRouterCatalogMessage = computed(() => {
  if (!hasSavedNineRouter.value) return t('ai_catalog_nine_router_not_saved')
  switch (catalog.nineRouterStatus) {
    case 'loading':
      return t('ai_catalog_loading')
    case 'error':
      return t('nine_router_models_failed')
    case 'loaded':
      return catalog.nineRouter.length ? t('nine_router_models_count', { count: catalog.nineRouter.length }) : t('nine_router_models_empty')
    default:
      return t('ai_catalog_not_loaded')
  }
})

const openRouterCatalogMessage = computed(() => {
  switch (catalog.openRouterStatus) {
    case 'loading':
      return t('ai_catalog_loading')
    case 'error':
      return t('openrouter_load_failed')
    case 'loaded':
      return t('ai_catalog_openrouter_count', { count: catalog.openRouter.length })
    default:
      return t('ai_catalog_not_loaded')
  }
})

const keyedProviderLabel: Record<KeyedProvider, string> = { claude: 'Claude', gemini: 'Gemini', openai: 'OpenAI' }

// A saved key whose list could not be read (the dropdown then shows the
// built-in list, or the last list that worked).
function keyedCatalogProblem(provider: KeyedProvider) {
  const list = catalog.providers[provider]
  return !!creds.apiKeys[provider] && (list.status === 'error' || (list.status === 'loaded' && !!list.reason && list.reason !== 'no_api_key'))
}

function keyedCatalogMessage(provider: KeyedProvider) {
  if (!creds.apiKeys[provider]) return t('ai_catalog_no_key')
  const list = catalog.providers[provider]
  if (list.status === 'loading') return t('ai_catalog_loading')
  if (list.status === 'idle') return t('ai_catalog_not_loaded')
  if (list.reason === 'invalid_api_key') return t('ai_catalog_key_rejected')
  if (list.status === 'error' || list.reason) {
    return list.models.length ? t('ai_catalog_stale', { count: list.models.length }) : t('ai_catalog_provider_failed')
  }
  return t('ai_catalog_live_count', { count: list.models.length })
}

const savedKeyedProviders = computed(() => keyedProviders.filter(provider => !!creds.apiKeys[provider]))

async function refreshCatalogs() {
  refreshingCatalogs.value = true
  try {
    await Promise.all([
      loadOpenRouterModels(tenantId.value, true),
      hasSavedNineRouter.value ? loadNineRouterModels(tenantId.value, true) : Promise.resolve(),
      ...savedKeyedProviders.value.map(provider => loadProviderModels(tenantId.value, provider, true)),
    ])
    const failed = catalog.openRouterStatus === 'error' || (hasSavedNineRouter.value && catalog.nineRouterStatus === 'error') ||
      savedKeyedProviders.value.some(keyedCatalogProblem)
    showSnack(failed ? t('ai_catalogs_refresh_partial') : t('ai_catalogs_refreshed'), failed ? 'warning' : 'success')
  } finally {
    refreshingCatalogs.value = false
  }
}

// ---- analysis + general ----
const analysisSettings = reactive({ batchMode: true, batchSize: 5 })
const generalSettings = reactive({ companyName: '', timezone: 'Asia/Ho_Chi_Minh', language: 'vi', exchangeRate: 26000, appUrl: '' })

const appUrlRules = [
  (v: string) => !v || /^https?:\/\/.+/.test(v) || 'URL phải bắt đầu bằng http:// hoặc https://',
  (v: string) => !v || !v.endsWith('/') || 'URL không nên có dấu / ở cuối',
]

let settingsLoadToken = 0

async function loadSettings(resetProviders: AIProvider[] = providerOptions.map(({ value }) => value)) {
  const requestedTenant = tenantId.value
  const loadToken = ++settingsLoadToken
  try {
    const { data } = await api.get(`/tenants/${requestedTenant}/settings`)
    if (loadToken !== settingsLoadToken || requestedTenant !== tenantId.value) return false
    const settings = data.settings || {}
    Object.assign(creds, parseProviderCredentials(settings))
    for (const provider of resetProviders) resetDraft(provider)

    if (settings.ai_batch_mode) analysisSettings.batchMode = settings.ai_batch_mode === 'true'
    if (settings.ai_batch_size) analysisSettings.batchSize = parseInt(settings.ai_batch_size) || 5
    if (settings.exchange_rate_vnd) generalSettings.exchangeRate = parseFloat(settings.exchange_rate_vnd) || 26000
    if (settings.app_url) generalSettings.appUrl = settings.app_url
    if (data.tenant) {
      generalSettings.companyName = data.tenant.name || ''
      generalSettings.timezone = data.tenant.timezone || 'Asia/Ho_Chi_Minh'
      generalSettings.language = data.tenant.language || 'vi'
    }
    return true
  } catch {
    // Settings not yet saved
    return false
  }
}

const savingAnalysis = ref(false)

async function saveAnalysis() {
  savingAnalysis.value = true
  try {
    await api.put(`/tenants/${tenantId.value}/settings/analysis`, {
      batch_mode: analysisSettings.batchMode ? 'true' : 'false',
      batch_size: String(analysisSettings.batchSize),
    })
    showSnack(t('success'), 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('error'), 'error')
  } finally {
    savingAnalysis.value = false
  }
}

async function saveGeneral() {
  savingGeneral.value = true
  try {
    await api.put(`/tenants/${tenantId.value}/settings/general`, {
      company_name: generalSettings.companyName,
      timezone: generalSettings.timezone,
      language: generalSettings.language,
      exchange_rate_vnd: generalSettings.exchangeRate,
      app_url: generalSettings.appUrl,
    })
    showSnack(t('success'), 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('error'), 'error')
  } finally {
    savingGeneral.value = false
  }
}

function showSnack(text: string, color: string) {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}

async function loadTenantSettings() {
  if (!await loadSettings() || !canViewAI.value) return
  // Open the default provider so its key is one click away.
  openProviders.value = [creds.defaultProvider]
  loadOpenRouterModels(tenantId.value)
  if (hasSavedNineRouter.value) loadNineRouterModels(tenantId.value)
  for (const provider of savedKeyedProviders.value) loadProviderModels(tenantId.value, provider)
}

watch(tenantId, loadTenantSettings)
onMounted(loadTenantSettings)

defineExpose({ creds, drafts, saveProvider, testProvider, refreshCatalogs, analysisSettings })
</script>

<style scoped>
.ai-task-provider-priorities {
  scroll-margin-top: 64px;
}

.catalog-table :deep(td:first-child) {
  width: 260px;
}
</style>
