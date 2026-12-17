<template>
  <div class="engines">
    <header class="engine-header">
      <div>
        <h1 class="text-h5 font-weight-bold">{{ t('ai_engines') }}</h1>
        <p class="text-body-2 text-medium-emphasis mt-1">{{ t('ai_engines_desc') }}</p>
      </div>
      <v-btn v-if="canOpenAgents" variant="outlined" prepend-icon="mdi-robot-outline" append-icon="mdi-arrow-top-right"
        :to="`/${tenantId}/ai-agents`" data-testid="engine-agents">{{ t(isManager ? 'engine_agents_mcp' : 'nav_ai_agents') }}</v-btn>
    </header>

    <div class="engine-layout">
      <nav :aria-label="t('ai_engines')" class="engine-nav">
        <div v-for="group in navigation" :key="group.label" class="nav-section">
          <div class="nav-label">{{ t(group.label) }}</div>
          <button v-for="item in group.items" :key="item.key" type="button" class="nav-item"
            :aria-current="section === item.key ? 'page' : undefined" :data-testid="`engine-nav-${item.key}`"
            @click="selectSection(item.key)">
            <v-icon :icon="item.icon" size="19" />{{ t(item.label) }}
          </button>
        </div>
      </nav>
      <v-select class="mobile-nav" :model-value="section" :items="sectionOptions" :label="t('engine_section')"
        density="comfortable" bg-color="surface" hide-details @update:model-value="selectSection" />

      <div class="engine-content">
        <div v-show="section === 'langflow'">
          <ChatbotHealthCard ref="healthCard" :tenant-id="tenantId" />
        </div>

        <template v-if="['langflow', 'prompts', 'memory', 'erp'].includes(section)">
          <v-progress-linear v-if="loading" indeterminate color="primary" :aria-label="t('loading')" />
          <v-alert v-else-if="loadFailed" variant="tonal" type="error">
            {{ t('engine_load_error') }}
            <v-btn variant="text" @click="loadSettings">{{ t('retry') }}</v-btn>
          </v-alert>
        </template>

        <template v-if="!loading && !loadFailed">
          <v-card v-show="section === 'langflow'" data-testid="langflow-config">
            <div class="panel-heading">
              <v-icon class="panel-icon" icon="mdi-transit-connection-variant" />
              <div>
                <h2>Langflow</h2>
                <p>{{ t('engine_langflow_desc') }}</p>
              </div>
            </div>
            <div class="form-body">
              <div class="field-label">{{ t('engine_connection') }}
                <span v-if="!isOwner"><v-icon size="14">mdi-lock-outline</v-icon> {{ t('engine_owner_only') }}</span>
              </div>
              <v-text-field v-model="langflow.baseUrl" :readonly="!isOwner" :label="t('base_url')"
                placeholder="https://langflow.example.com" prepend-inner-icon="mdi-link-variant" hide-details />
              <v-text-field v-model="langflow.token" :readonly="!isOwner" :label="t('application_token')"
                :type="showKey ? 'text' : 'password'" prepend-inner-icon="mdi-key-outline"
                :append-inner-icon="showKey ? 'mdi-eye-off' : 'mdi-eye'" @click:append-inner="showKey = !showKey"
                placeholder="••••••••" hide-details />
              <div class="field-label">{{ t('engine_flows') }}</div>
              <div class="pair">
                <v-text-field v-model="langflow.publicFlowId" :readonly="!canEdit" :label="t('engine_flow_public')"
                  prepend-inner-icon="mdi-account-group-outline" hide-details />
                <v-text-field v-model="langflow.flowId" :readonly="!canEdit" :label="t('engine_flow_internal')"
                  prepend-inner-icon="mdi-badge-account-outline" hide-details />
              </div>
            </div>
            <div v-if="canEdit" class="panel-actions">
              <v-btn v-if="isOwner" variant="outlined" :loading="testing" @click="testConnection">{{ t('test_connection') }}</v-btn>
              <v-btn color="primary" variant="flat" :loading="saving" @click="save('langflow')">{{ t('save') }}</v-btn>
            </div>
          </v-card>

          <div v-if="visited.has('prompts')" v-show="section === 'prompts'">
            <TaskPromptsCard :tenant-id="tenantId" :can-open-agents="canOpenAgents" :engine-prompts="enginePrompts"
              :agents-on="agentsOn" @open-engine-prompt="openPromptModal" />
          </div>

          <v-card v-show="section === 'memory'" data-testid="astra-config">
            <div class="panel-heading">
              <v-icon class="panel-icon" icon="mdi-database-outline" />
              <div><h2>Astra DB</h2><p>{{ t('engine_memory_desc') }}</p></div>
            </div>
            <div class="form-body">
              <div class="field-label">{{ t('engine_connection') }}
                <span v-if="!isOwner"><v-icon size="14">mdi-lock-outline</v-icon> {{ t('engine_owner_only') }}</span>
              </div>
              <v-text-field v-model="astradb.apiEndpoint" :readonly="!isOwner" label="API Endpoint"
                placeholder="https://<database-id>-<region>.apps.astra.datastax.com" hide-details />
              <v-text-field v-model="astradb.token" :readonly="!isOwner" :label="t('application_token')" type="password"
                placeholder="••••••••" hide-details />
              <div class="field-label">{{ t('engine_data') }}</div>
              <div class="pair">
                <v-text-field v-model="astradb.keyspace" :readonly="!canEdit" label="Keyspace" placeholder="cqa_bbi" hide-details />
                <v-text-field v-model="astradb.collection" :readonly="!canEdit" label="Chat History Collection" placeholder="zalo_chat_history" hide-details />
              </div>
            </div>
            <div v-if="canEdit" class="panel-actions">
              <v-btn color="primary" variant="flat" :loading="saving" @click="save('memory')">{{ t('save') }}</v-btn>
            </div>
          </v-card>

          <v-alert v-if="section === 'erp' && optionsFailed" variant="tonal" type="warning" class="mb-3">
            {{ t('engine_erp_filters_error') }}
            <v-btn variant="text" data-testid="erp-options-retry" @click="loadERPOptions">{{ t('retry') }}</v-btn>
          </v-alert>
          <CloudifyErpCard ref="erpCard" v-if="visited.has('erp')" v-show="section === 'erp'"
            :erp="erp" :private-endpoints="privateEndpoints" :list-ten-nhom-vthh="listTenNhomVthh"
            :list-nhan-hieu="listNhanHieu" :gateway-url="gatewayUrl" :is-owner="isOwner" :can-edit="canEdit"
            :saving="savingERP" :testing="testingERP" :resource-labels="resourceLabels" :scope-options="scopeOptions"
            @test="testERPConnection" @save="saveERP" @copy="copyToClipboard" />
        </template>

        <DocumentParserCard v-if="visited.has('parser')" v-show="section === 'parser'" :tenant-id="tenantId" :readonly="!isOwner" />
        <FirecrawlCard v-if="visited.has('firecrawl')" v-show="section === 'firecrawl'" :tenant-id="tenantId" :readonly="!isOwner" />
        <div v-if="visited.has('orders')" v-show="section === 'orders'">
          <CloudifyOrderWatchCard :tenant-id="tenantId" :readonly="!canEdit" />
        </div>
        <template v-if="isManager">
          <KiotVietSettingsCard v-if="visited.has('kiotviet')" v-show="section === 'kiotviet'" :tenant-id="tenantId" :readonly="!canEdit" />
          <SePayConnectionCard v-show="section === 'sepay'" :key="tenantId" :tenant-id="tenantId" :readonly="!canEdit" />
          <BrowserSettingsCard v-if="showBrowserFallback && visited.has('browser')" v-show="section === 'browser'"
            :tenant-id="tenantId" :readonly="!canEdit" @notify="showSnack" />
        </template>
      </div>
    </div>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>
    <ProductGroupRequiredModal v-model="groupFilterModal" :resources="missingGroupResources" />

    <v-dialog v-model="promptModalOpen" max-width="900" persistent scrollable aria-labelledby="engine-prompt-title">
      <v-card>
        <v-card-title class="d-flex align-center ga-2 text-wrap">
          <span id="engine-prompt-title" class="text-h6">{{ currentPrompt.title }}</span>
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" :disabled="saving" :aria-label="t('ag_close')" @click="promptModalOpen = false" />
        </v-card-title>
        <v-card-text>
          <p class="text-body-2 text-medium-emphasis mb-4">{{ t(currentPrompt.hint) }}</p>
          <v-alert v-if="agentsOn && currentPrompt.group === 'chatbot'" type="info" variant="tonal" density="compact" class="mb-3">
            {{ t('ag_engine_agents_on') }}
          </v-alert>
          <v-textarea v-model="promptModalText" :readonly="promptModalReadonly || saving" data-testid="prompt-modal-text"
            :label="t('task_prompt_instructions')" rows="15" variant="outlined" class="font-monospace" hide-details />
          <v-alert v-if="promptError" type="error" variant="tonal" class="mt-3" role="alert">{{ promptError }}</v-alert>
        </v-card-text>
        <v-card-actions class="pa-4 flex-wrap ga-2">
          <v-btn v-if="!promptModalReadonly && currentPrompt.default" variant="text" :disabled="saving"
            data-testid="crm-prompt-restore-default" @click="promptModalText = currentPrompt.default">
            {{ t('messenger_insights_restore_default') }}
          </v-btn>
          <v-spacer />
          <v-btn variant="outlined" :disabled="saving" @click="promptModalOpen = false">{{ t(promptModalReadonly ? 'ag_close' : 'cancel') }}</v-btn>
          <v-btn v-if="!promptModalReadonly" variant="flat" color="primary" :loading="saving" @click="savePromptModal">{{ t('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { sepayOAuthCallbackKeys } from '../utils/sepay-oauth'
import CloudifyErpCard from '../components/ai-engines/CloudifyErpCard.vue'
import api from '../api'
import ProductGroupRequiredModal from '../components/erp-permissions/ProductGroupRequiredModal.vue'
import ChatbotHealthCard from '../components/ChatbotHealthCard.vue'
import CloudifyOrderWatchCard from '../components/CloudifyOrderWatchCard.vue'
import KiotVietSettingsCard from '../components/settings/KiotVietSettingsCard.vue'
import SePayConnectionCard from '../components/settings/SePayConnectionCard.vue'
import { useAuthStore } from '../stores/auth'
import TaskPromptsCard, { type EnginePrompt } from '../components/TaskPromptsCard.vue'
import DocumentParserCard from '../components/DocumentParserCard.vue'
import FirecrawlCard from '../components/FirecrawlCard.vue'
import BrowserSettingsCard from '../components/ai-agents/BrowserSettingsCard.vue'
import { findEndpointsMissingGroups, findEndpointsMissingBrands } from '../utils/erp-permission-validation'

const route = useRoute()
const { t } = useI18n()
const tenantId = computed(() => route.params.tenantId as string)
const authStore = useAuthStore()
const canEdit = computed(() => authStore.canEdit('ai_engines'))
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')
const isManager = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const canOpenAgents = computed(() => authStore.canView('ai_agent_management'))
const showBrowserFallback = computed(() => isManager.value && authStore.canView('ai_engines') && !authStore.canEdit('ai_agent_management'))
const navigation = computed(() => [
  { label: 'engine_operations', items: [
    { key: 'langflow', label: 'engine_langflow', icon: 'mdi-transit-connection-variant' },
    { key: 'prompts', label: 'engine_prompts', icon: 'mdi-script-text-outline' },
    ...(showBrowserFallback.value ? [{ key: 'browser', label: 'engine_browser', icon: 'mdi-web' }] : []),
  ] },
  { label: 'engine_data', items: [
    { key: 'memory', label: 'engine_memory', icon: 'mdi-database-outline' },
    { key: 'parser', label: 'engine_parser', icon: 'mdi-file-document-outline' },
    { key: 'firecrawl', label: 'engine_firecrawl', icon: 'mdi-web' },
  ] },
  { label: 'engine_integrations', items: [
    { key: 'erp', label: 'engine_erp', icon: 'mdi-database-sync-outline' },
    { key: 'orders', label: 'engine_orders', icon: 'mdi-package-variant-closed' },
    ...(isManager.value ? [
      { key: 'kiotviet', label: 'engine_kiotviet', icon: 'mdi-store-outline' },
      { key: 'sepay', label: 'engine_sepay', icon: 'mdi-bank-outline' },
    ] : []),
  ] },
])
const sectionOptions = computed(() => navigation.value.flatMap(group =>
  group.items.map(item => ({ title: t(item.label), value: item.key }))))
// The callback card removes the OAuth query immediately. Keep its outcome visible.
const initialSection = sepayOAuthCallbackKeys.some(key => key in route.query) ? 'sepay' : 'langflow'
const section = computed(() => {
  const requested = route.query.section || initialSection
  return sectionOptions.value.find(option => option.value === requested)?.value || 'langflow'
})
const router = useRouter()
function selectSection(key: string) {
  void router.replace({ query: { ...route.query, section: key }, hash: route.hash })
}

// Load integrations on first visit, then keep their local drafts across navigation.
const visited = reactive(new Set<string>())
const loading = ref(true)
const loadFailed = ref(false)

const showKey = ref(false)
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')

const saving = ref(false)
const testing = ref(false)
const healthCard = ref<InstanceType<typeof ChatbotHealthCard> | null>(null)

const savingERP = ref(false)
const testingERP = ref(false)

const groupFilterModal = ref(false)
const missingGroupResources = ref<string[]>([])

const promptModalOpen = ref(false)
const promptModalType = ref<EnginePrompt['key']>('public')
const promptModalText = ref('')
const promptError = ref('')
const messengerInsightsDefaultPrompt = ref('')
const crmAnalysisDefaultPrompt = ref('')
const agentsOn = ref(false)
const promptFields = {
  public: 'system_prompt', internal: 'system_prompt_internal',
  crm_analysis: 'system_prompt_crm_analysis', messenger_insights: 'system_prompt_messenger_insights',
} as const

const enginePrompts = computed(() => {
  const chatbotReadonly = !canEdit.value || agentsOn.value
  return [
    { key: 'public', group: 'chatbot', title: t('engine_prompt_public'), description: t('engine_public_desc'),
      hint: 'langflow_system_prompt_hint', value: langflow.systemPrompt, default: '', readonly: chatbotReadonly },
    { key: 'internal', group: 'chatbot', title: t('engine_prompt_internal'), description: t('engine_internal_desc'),
      hint: 'langflow_system_prompt_internal_hint', value: langflow.systemPromptInternal, default: '', readonly: chatbotReadonly },
    { key: 'crm_analysis', group: 'crm', title: t('engine_prompt_zalo'), description: t('crm_system_prompt_crm_analysis_hint'),
      hint: 'crm_system_prompt_crm_analysis_hint', value: langflow.systemPromptCrmAnalysis || crmAnalysisDefaultPrompt.value,
      default: crmAnalysisDefaultPrompt.value, readonly: !canEdit.value },
    { key: 'messenger_insights', group: 'crm', title: t('engine_prompt_messenger'), description: t('messenger_insights_system_prompt_hint'),
      hint: 'messenger_insights_system_prompt_note', value: langflow.systemPromptMessengerInsights || messengerInsightsDefaultPrompt.value,
      default: messengerInsightsDefaultPrompt.value, readonly: !canEdit.value },
  ] satisfies EnginePrompt[]
})
const currentPrompt = computed(() => enginePrompts.value.find(p => p.key === promptModalType.value)!)
const promptModalReadonly = computed(() => currentPrompt.value.readonly)

function openPromptModal(type: EnginePrompt['key']) {
  promptModalType.value = type
  promptModalText.value = currentPrompt.value.value
  promptError.value = ''
  promptModalOpen.value = true
}

async function savePromptModal() {
  if (promptModalReadonly.value || saving.value) return
  const prompt = currentPrompt.value
  const text = promptModalText.value
  const value = prompt.key === 'crm_analysis' && text.trim() === prompt.default.trim() ? '' : text
  if (!await save('prompts', { [promptFields[prompt.key]]: value })) return
  if (prompt.key === 'public') langflow.systemPrompt = value
  if (prompt.key === 'internal') langflow.systemPromptInternal = value
  if (prompt.key === 'crm_analysis') langflow.systemPromptCrmAnalysis = value
  if (prompt.key === 'messenger_insights') langflow.systemPromptMessengerInsights = value
  promptModalOpen.value = false
}

const langflow = reactive({
  baseUrl: '',
  flowId: '',
  publicFlowId: '',
  token: '',
  systemPrompt: '',
  systemPromptInternal: '',
  systemPromptCrmAnalysis: '',
  systemPromptMessengerInsights: '',
})

const erp = reactive({
  url: '',
  dbName: '',
  username: '',
  password: '',
  publicAgentToken: '',
  privateAgentToken: '',
})

const astradb = reactive({
  apiEndpoint: '',
  token: '',
  keyspace: '',
  collection: '',
})

const listTenNhomVthh = ref<string[]>([])

const resourceLabels: Record<string, string> = {
  products: 'Sản phẩm',
  inventory: 'Tồn kho',
  orders: 'Đơn hàng',
  customers: 'Khách hàng',
  debt: 'Công nợ',
  order_create: 'Tạo đơn (chatbot)',
  order_update: 'Sửa đơn (chatbot)',
  order_cancel: 'Huỷ đơn (chatbot)',
}

const scopeOptions = [
  { title: 'Tất cả', value: 'all' },
  { title: 'Của họ (OWN)', value: 'own' },
  { title: 'Phân công (ASSIGNED)', value: 'assigned' },
]

const privateEndpoints = ref<any[]>([
  { resource: 'products', is_enabled: true, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  { resource: 'inventory', is_enabled: true, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  { resource: 'orders', is_enabled: true, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  { resource: 'customers', is_enabled: true, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  { resource: 'debt', is_enabled: true, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  // Order writes are off until an admin turns them on.
  { resource: 'order_create', is_enabled: false, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  { resource: 'order_update', is_enabled: false, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
  { resource: 'order_cancel', is_enabled: false, scope_type: 'all', product_groups_arr: [], brands_arr: [], all_brands: true },
])

// Brand (nhãn hiệu) options — distinct brands from the local product cache,
// the same source the backend brand boundary filter matches against.
const listNhanHieu = ref<string[]>([])

const gatewayUrl = computed(() => {
  return `${window.location.origin}/api/v1/tenants/${tenantId.value}/erp/query`
})

async function copyToClipboard(text: string, msg: string) {
  try {
    await navigator.clipboard.writeText(text)
    showSnack(msg, 'success')
  } catch {
    showSnack(t('engine_copy_error'), 'error')
  }
}

async function loadSettings() {
  loading.value = true
  loadFailed.value = false
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/settings`)
    const settings = data.settings
    if (!settings || typeof settings !== 'object') throw new Error('missing settings')
    agentsOn.value = settings.ai_agents_enabled === 'true'

    langflow.baseUrl = settings.ai_engine_langflow_url || ''
    langflow.flowId = settings.ai_engine_langflow_flow_id || ''
    langflow.publicFlowId = settings.ai_engine_langflow_public_flow_id || ''
    langflow.systemPrompt = settings.ai_engine_system_prompt || ''
    langflow.systemPromptInternal = settings.ai_engine_system_prompt_internal || ''
    langflow.systemPromptCrmAnalysis = settings.ai_engine_system_prompt_crm_analysis || ''
    langflow.systemPromptMessengerInsights = settings.ai_engine_system_prompt_messenger_insights || ''
    messengerInsightsDefaultPrompt.value = settings.ai_engine_system_prompt_messenger_insights_default || ''
    crmAnalysisDefaultPrompt.value = settings.ai_engine_system_prompt_crm_analysis_default || ''

    if (settings.ai_engine_langflow_token) {
      langflow.token = settings.ai_engine_langflow_token
    }

    erp.url = settings.erp_api_url || ''
    erp.dbName = settings.erp_api_db || ''
    erp.username = settings.erp_api_username || ''

    if (settings.erp_api_password) {
      erp.password = settings.erp_api_password
    }

    erp.publicAgentToken = settings.ai_agent_erp_token_public || ''
    erp.privateAgentToken = settings.ai_agent_erp_token_private || ''

    astradb.apiEndpoint = settings.astradb_api_endpoint || ''
    astradb.keyspace = settings.astradb_keyspace || ''
    astradb.collection = settings.astradb_collection || ''
    if (settings.astradb_token) {
      astradb.token = settings.astradb_token
    }

    if (data.private_endpoints && data.private_endpoints.length > 0) {
      privateEndpoints.value = privateEndpoints.value.map(ep => {
        const dbEp = data.private_endpoints.find((d: any) => d.resource === ep.resource)
        if (dbEp) {
          const groupsArr = dbEp.product_groups
            ? dbEp.product_groups.split(',').map((g: string) => g.trim()).filter((g: string) => g)
            : []
          const brandsArr = dbEp.brands
            ? dbEp.brands.split(',').map((b: string) => b.trim()).filter((b: string) => b)
            : []
          return {
            ...ep,
            is_enabled: dbEp.is_enabled,
            scope_type: dbEp.scope_type || 'all',
            product_groups_arr: groupsArr,
            brands_arr: brandsArr,
            // Default a not-yet-configured resource to "all brands" (no restriction).
            all_brands: dbEp.all_brands ?? true
          }
        }
        return ep
      })
    }
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

// A prompt or connection save must not write settings from another panel.
async function save(panel: 'langflow' | 'memory' | 'prompts', prompt?: Record<string, string>) {
  if (!canEdit.value || saving.value || loading.value || loadFailed.value) return false
  saving.value = true
  promptError.value = ''
  const changes = panel === 'langflow'
    ? { langflow_flow_id: langflow.flowId ?? '', langflow_public_flow_id: langflow.publicFlowId ?? '' }
    : panel === 'memory'
      ? { astradb_keyspace: astradb.keyspace ?? '', astradb_collection: astradb.collection ?? '' }
      : prompt
  const connection = !isOwner.value || panel === 'prompts' ? {} : panel === 'langflow'
    ? { langflow_base_url: langflow.baseUrl, langflow_token: langflow.token }
    : { astradb_api_endpoint: astradb.apiEndpoint, astradb_token: astradb.token }
  try {
    await api.patch(`/tenants/${tenantId.value}/settings/ai-engines`, { ...changes, ...connection })
    showSnack(t('success'), 'success')
    void healthCard.value?.run?.()
    return true
  } catch (err: any) {
    const message = err.response?.data?.error || t('error')
    if (panel === 'prompts' && message === 'chatbot_prompt_managed_by_agents') {
      agentsOn.value = true
      promptError.value = t('engine_prompt_locked')
    } else if (panel === 'prompts') promptError.value = message
    else showSnack(message, 'error')
    return false
  } finally {
    saving.value = false
  }
}

async function testConnection() {
  if (!langflow.baseUrl || !langflow.flowId) {
    showSnack('Vui lòng nhập Base URL và Flow ID', 'warning')
    return
  }
  
  testing.value = true
  try {
    const { data } = await api.post(`/tenants/${tenantId.value}/settings/ai-engines/test`, {
      langflow_base_url: langflow.baseUrl,
      langflow_flow_id: langflow.flowId,
      langflow_public_flow_id: langflow.publicFlowId,
      langflow_token: langflow.token,
    })
    showSnack(data.message || 'Kết nối thành công', 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.message || err.response?.data?.error || t('error'), 'error')
  } finally {
    testing.value = false
  }
}

const erpCard = ref<InstanceType<typeof CloudifyErpCard> | null>(null)
const optionsFailed = ref(false)
async function loadERPOptions() {
  optionsFailed.value = false
  const [groups, brands] = await Promise.allSettled([
    api.get(`/tenants/${tenantId.value}/crm/list-ten-nhom-vthh`),
    api.get(`/tenants/${tenantId.value}/crm/list-nhan-hieu`),
  ])
  if (groups.status === 'fulfilled') listTenNhomVthh.value = groups.value.data || []
  if (brands.status === 'fulfilled') listNhanHieu.value = brands.value.data || []
  optionsFailed.value = groups.status === 'rejected' || brands.status === 'rejected'
}

watch(section, key => {
  if (visited.has(key)) return
  visited.add(key)
  if (key === 'erp') void loadERPOptions()
}, { immediate: true })

async function saveERP() {
  if (!canEdit.value) return
  // Block save when an enabled product/inventory endpoint has no VTHH filter.
  const missing = findEndpointsMissingGroups(privateEndpoints.value)
  if (missing.length > 0) {
    if (erpCard.value) erpCard.value.showAdvanced = true
    missingGroupResources.value = missing
    groupFilterModal.value = true
    return
  }

  // Block save when an enabled product/inventory endpoint has made no explicit
  // brand choice (neither "all brands" nor a specific list). Runtime still
  // treats empty as "all", so this requirement is save-time only.
  const missingBrands = findEndpointsMissingBrands(privateEndpoints.value)
  if (missingBrands.length > 0) {
    if (erpCard.value) erpCard.value.showAdvanced = true
    showSnack(
      t('erp_brands_required', { resources: missingBrands.map(r => resourceLabels[r] || r).join(', ') }),
      'warning'
    )
    return
  }

  savingERP.value = true
  try {
    const privateEndpointsPayload = privateEndpoints.value.map(ep => {
      return {
        resource: ep.resource,
        is_enabled: ep.is_enabled,
        scope_type: ep.scope_type || 'all',
        product_groups: ep.product_groups_arr ? ep.product_groups_arr.join(',') : '',
        // "all brands" stores an empty list (runtime = no filter).
        brands: ep.all_brands ? '' : (ep.brands_arr || []).join(','),
        all_brands: ep.all_brands ?? true,
      }
    })

    await api.put(`/tenants/${tenantId.value}/settings/erp`, {
      url: erp.url,
      db: erp.dbName,
      username: erp.username,
      password: erp.password,
      // Public bot settings defaulted to false as they are managed per crm group
      public_active: 'false',
      public_scopes: '',
      public_product_groups: '',
      // Private bot settings defaulted to true for staff integration
      private_active: 'true',
      private_scopes: '',
      private_product_groups: '',
      private_endpoints: privateEndpointsPayload
    })
    showSnack(t('success'), 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('error'), 'error')
  } finally {
    savingERP.value = false
  }
}

async function testERPConnection() {
  if (!erp.url) {
    showSnack('Vui lòng nhập URL của Cloudify API', 'warning')
    return
  }
  if (!erp.username) {
    showSnack('Vui lòng nhập tài khoản Cloudify', 'warning')
    return
  }

  testingERP.value = true
  try {
    const { data } = await api.post(`/tenants/${tenantId.value}/settings/erp/test`, {
      url: erp.url,
      db: erp.dbName,
      username: erp.username,
      password: erp.password,
    })
    showSnack(data.message || 'Kết nối thành công', 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.message || err.response?.data?.error || t('error'), 'error')
  } finally {
    testingERP.value = false
  }
}

function showSnack(text: string, color: string) {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}

onMounted(loadSettings)
</script>

<style scoped>
.engines { max-width: 1280px; margin-inline: auto; }
.engine-header, .panel-heading, .panel-actions, .nav-item { display: flex; align-items: center; gap: 12px; }
.engine-header p, .panel-heading h2, .panel-heading p { margin: 0; }
.engine-header { flex-wrap: wrap; justify-content: space-between; margin-bottom: 24px; }
.engine-layout { display: grid; grid-template-columns: 224px minmax(0, 1fr); gap: 24px; align-items: start; }
.engine-nav, .engine-content :deep(.v-card:not(.v-card .v-card)) {
  border: 1px solid rgba(var(--v-border-color), .1);
  border-radius: 16px;
  box-shadow: 0 2px 5px rgba(var(--v-border-color), .035) !important;
  background: rgb(var(--v-theme-surface));
}
.engine-nav { padding: 12px; position: sticky; top: 80px; }
.nav-section + .nav-section { border-top: 1px solid rgba(var(--v-border-color), .1); margin-top: 12px; padding-top: 12px; }
.nav-label { padding: 6px 12px 8px; font-size: 11px; text-transform: uppercase; font-weight: 700; letter-spacing: .08em; opacity: .62; }
.nav-item { background: transparent; border: 0; color: inherit; cursor: pointer; width: 100%; padding: 11px 12px; font-size: 14px; font-weight: 500; text-align: left; border-radius: 10px; }
.nav-item:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.nav-item:hover { background: rgba(var(--v-theme-on-surface), .05); }
.nav-item[aria-current] { color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .085); font-weight: 700; }
.mobile-nav { display: none; }
.engine-content { min-width: 0; container-type: inline-size; }
.engine-content :deep(.mb-6.v-card) { margin-bottom: 16px !important; }
.panel-heading { padding: 20px 24px; border-bottom: 1px solid rgba(var(--v-border-color), .1); }
.panel-heading h2 { font-size: 18px; font-weight: 650; }
.panel-heading p { font-size: 14px; color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.panel-icon { padding: 22px; background: rgba(var(--v-theme-primary), .08); color: rgb(var(--v-theme-primary)); border-radius: 13px; }
.form-body { display: grid; padding: 24px; gap: 20px; }
.field-label { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; font-size: 14px; font-weight: 600; }
.field-label:not(:first-child) { margin-top: 8px; }
.field-label span { font-size: 12px; font-weight: 400; opacity: .7; }
.pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 20px; }
.panel-actions { padding: 16px 24px; border-top: 1px solid rgba(var(--v-border-color), .1); justify-content: flex-end; flex-wrap: wrap; }
.font-monospace :deep(textarea) { font: 14px/1.6 ui-monospace, monospace; }
@container (max-width: 660px) {
  .pair { grid-template-columns: minmax(0, 1fr); }
  .panel-heading, .panel-actions, .form-body { padding: 16px; }
}
@media (max-width: 959px) {
  .engine-header { margin-bottom: 16px; }
  .engine-layout { grid-template-columns: minmax(0, 1fr); gap: 16px; }
  .engine-nav { display: none; }
  .mobile-nav { display: grid; }
}
</style>
