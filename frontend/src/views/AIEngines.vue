<template>
  <div>
    <h1 class="text-h5 font-weight-bold mb-6">{{ $t('ai_engines') }}</h1>
    <div class="text-grey-darken-1 mb-6">{{ $t('ai_engines_desc') }}</div>

    <SePayConnectionCard v-if="canManageSePay" :readonly="!canEdit" :key="tenantId" :tenant-id="tenantId" class="mb-6" />

    <!-- Chatbot health: effective runtime config per channel -->
    <ChatbotHealthCard ref="healthCard" :tenant-id="tenantId" />
    <BrowserSettingsCard
      v-if="isManager && authStore.canView('ai_engines')"
      :key="tenantId"
      :tenant-id="tenantId"
      :readonly="!canEdit"
      @notify="showSnack"
    />
    <CloudifyOrderWatchCard :tenant-id="tenantId" :readonly="!canEdit" />
    <KiotVietSettingsCard :tenant-id="tenantId" :readonly="!canEdit" />

    <!-- Langflow Config -->
    <v-card class="pa-4 pa-sm-6 mb-6" data-testid="langflow-config">
      <div class="text-subtitle-1 font-weight-bold mb-4">
        <v-icon start size="small">mdi-brain</v-icon>
        {{ $t('langflow_config') }}
      </div>

      <v-text-field
        :readonly="!isOwner" v-model="langflow.baseUrl"
        :label="$t('base_url')"
        placeholder="https://langflow.example.com"
        hint="URL của Langflow server (Bỏ dấu / ở cuối)"
        persistent-hint
        clearable
        class="mb-3"
      />

      <v-row>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!canEdit" v-model="langflow.flowId"
            :label="$t('flow_id')"
            placeholder="e.g. 12345678-1234-1234-1234-123456789012"
            class="mb-3"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!canEdit" v-model="langflow.publicFlowId"
            label="Flow ID (Public / General Users)"
            placeholder="e.g. 87654321-4321-4321-4321-210987654321"
            class="mb-3"
          />
        </v-col>
      </v-row>

      <v-text-field
        :readonly="!isOwner" v-model="langflow.token"
        :label="$t('application_token')"
        :type="showKey ? 'text' : 'password'"
        :append-inner-icon="showKey ? 'mdi-eye-off' : 'mdi-eye'"
        @click:append-inner="showKey = !showKey"
        placeholder="••••••••"
        class="mb-3"
      />

      <v-alert
        v-if="agentsOn"
        type="info"
        variant="tonal"
        density="compact"
        class="mb-4"
        data-testid="agents-on-notice"
      >
        {{ $t('ag_engine_agents_on') }}
        <template #append>
          <v-btn v-if="authStore.canView('ai_agent_management')" size="small" variant="text" color="primary" :to="`/${tenantId}/ai-agents`">{{ $t('ag_engine_open_agents') }}</v-btn>
        </template>
      </v-alert>

      <v-text-field
        :model-value="langflow.systemPrompt"
        :label="$t('langflow_system_prompt')"
        :placeholder="$t('langflow_system_prompt_placeholder')"
        :hint="agentsOn ? $t('ag_engine_prompt_readonly_hint') : $t('langflow_system_prompt_hint')"
        persistent-hint
        density="comfortable"
        :prepend-inner-icon="agentsOn ? 'mdi-lock-outline' : 'mdi-message-text-outline'"
        append-inner-icon="mdi-arrow-expand-all"
        @click="openPromptModal('public')"
        @click:append-inner.stop="openPromptModal('public')"
        readonly
        class="mb-3 cursor-pointer-field"
      />

      <v-text-field
        :model-value="langflow.systemPromptInternal"
        :label="$t('langflow_system_prompt_internal')"
        :placeholder="$t('langflow_system_prompt_internal_placeholder')"
        :hint="agentsOn ? $t('ag_engine_prompt_readonly_hint') : $t('langflow_system_prompt_internal_hint')"
        persistent-hint
        density="comfortable"
        :prepend-inner-icon="agentsOn ? 'mdi-lock-outline' : 'mdi-account-tie-outline'"
        append-inner-icon="mdi-arrow-expand-all"
        @click="openPromptModal('internal')"
        @click:append-inner.stop="openPromptModal('internal')"
        readonly
        class="mb-3 mt-4 cursor-pointer-field"
      />

      <div class="d-flex ga-2 mt-4">
        <v-btn v-if="canEdit" color="primary" :loading="saving" @click="save">{{ $t('save') }}</v-btn>
        <v-btn v-if="isOwner" variant="outlined" :loading="testing" @click="testConnection">
          {{ $t('test_connection') }}
        </v-btn>
      </div>
    </v-card>

    <!-- CRM System Prompts -->
    <v-card class="pa-4 pa-sm-6 mb-6" data-testid="crm-system-prompts">
      <div class="text-subtitle-1 font-weight-bold mb-4">
        <v-icon start size="small">mdi-account-box-outline</v-icon>
        {{ $t('crm_system_prompts_section') }}
      </div>

      <v-text-field
        :model-value="langflow.systemPromptCrmAnalysis"
        :label="$t('crm_system_prompt_crm_analysis')"
        placeholder="Đang dùng prompt mặc định. Nhấn để xem và sửa..."
        :hint="$t('crm_system_prompt_crm_analysis_hint')"
        persistent-hint
        density="comfortable"
        prepend-inner-icon="mdi-robot"
        append-inner-icon="mdi-arrow-expand-all"
        @click="openPromptModal('crm_analysis')"
        @click:append-inner.stop="openPromptModal('crm_analysis')"
        readonly
        class="mb-3 mt-4 cursor-pointer-field"
      />

      <v-text-field
        :model-value="langflow.systemPromptMessengerInsights"
        :label="$t('messenger_insights_system_prompt')"
        :placeholder="$t('messenger_insights_system_prompt_placeholder')"
        :hint="$t('messenger_insights_system_prompt_hint')"
        persistent-hint
        density="comfortable"
        prepend-inner-icon="mdi-facebook-messenger"
        append-inner-icon="mdi-arrow-expand-all"
        @click="openPromptModal('messenger_insights')"
        @click:append-inner.stop="openPromptModal('messenger_insights')"
        readonly
        class="mb-3 mt-4 cursor-pointer-field"
      />

      <div class="d-flex ga-2 mt-4">
        <v-btn v-if="canEdit" color="primary" :loading="saving" @click="save">{{ $t('save') }}</v-btn>
      </div>
    </v-card>

    <!-- Editable task prompts (chat memory, chatbot helpers, ERP matching) -->
    <TaskPromptsCard :tenant-id="tenantId" :can-open-agents="authStore.canView('ai_agent_management')" />

    <DocumentParserCard :tenant-id="tenantId" :readonly="!isOwner" />
    <FirecrawlCard :tenant-id="tenantId" :readonly="!isOwner" />

    <!-- Astra DB Config -->
    <v-card class="pa-4 pa-sm-6 mb-6">
      <div class="text-subtitle-1 font-weight-bold mb-4 d-flex align-center">
        <v-icon start size="small" color="primary" class="mr-2">mdi-database-cog</v-icon>
        Cấu hình Astra DB (AI Memory & Product Cache)
      </div>

      <v-row>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!isOwner" v-model="astradb.apiEndpoint"
            label="Astra DB API Endpoint"
            placeholder="https://<database-id>-<region>.apps.astra.datastax.com"
            class="mb-3"
            clearable
            density="compact"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!isOwner" v-model="astradb.token"
            label="Astra DB Application Token"
            type="password"
            placeholder="••••••••"
            class="mb-3"
            clearable
            density="compact"
          />
        </v-col>
      </v-row>

      <v-row>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!canEdit" v-model="astradb.keyspace"
            label="Keyspace"
            placeholder="cqa_bbi"
            class="mb-3"
            clearable
            density="compact"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!canEdit" v-model="astradb.collection"
            label="Chat History Collection"
            placeholder="zalo_chat_history"
            class="mb-3"
            clearable
            density="compact"
          />
        </v-col>
      </v-row>

      <div class="d-flex ga-2 mt-4">
        <v-btn v-if="canEdit" color="primary" :loading="saving" @click="save">{{ $t('save') }}</v-btn>
      </div>
    </v-card>

    <!-- ERP Config -->
    <v-card class="pa-4 pa-sm-6 mb-6">
      <div class="text-subtitle-1 font-weight-bold mb-4 d-flex align-center">
        <v-icon start size="small" color="primary" class="mr-2">mdi-database-sync</v-icon>
        {{ $t('erp_config_title') }}
      </div>

      <!-- Part 1: ERP Cloudify Connection (Shared) -->
      <div class="text-subtitle-2 mb-3 font-weight-bold" :class="isDark ? 'text-grey-lighten-1' : 'text-grey-darken-3'">{{ $t('erp_part1_title') }}</div>
      
      <v-row class="mb-4">
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!isOwner" v-model="erp.url"
            :label="$t('erp_url_label')"
            placeholder="https://bbiapi.cloudify.vn"
            class="mb-3"
            clearable
            density="compact"
          />
          <v-text-field
            :readonly="!isOwner" v-model="erp.username"
            :label="$t('erp_username_label')"
            placeholder="bien.la@cloudify.vn"
            class="mb-3"
            clearable
            density="compact"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            :readonly="!isOwner" v-model="erp.dbName"
            :label="$t('erp_db_label')"
            :hint="$t('erp_db_hint')"
            persistent-hint
            placeholder="demobienla"
            class="mb-3"
            clearable
            density="compact"
          />
          <v-text-field
            :readonly="!isOwner" v-model="erp.password"
            :label="$t('erp_password_label')"
            type="password"
            placeholder="••••••••"
            class="mb-3"
            clearable
            density="compact"
          />
        </v-col>
      </v-row>

      <div class="d-flex ga-2 mb-6">
        <v-btn v-if="isOwner" variant="outlined" size="small" :loading="testingERP" @click="testERPConnection">
          {{ $t('erp_connection_test') }}
        </v-btn>
      </div>

      <v-divider class="mb-4"></v-divider>

      <!-- Advanced Section Toggle -->
      <div 
        class="d-flex align-center cursor-pointer py-2 px-3 rounded advanced-header mb-4"
        @click="showAdvanced = !showAdvanced"
        style="user-select: none;"
      >
        <div class="text-subtitle-2 font-weight-bold d-flex align-center">
          <v-icon start size="small" class="mr-2">mdi-cog-outline</v-icon>
          Nâng cao
        </div>
        <v-spacer></v-spacer>
        <v-icon>{{ showAdvanced ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
      </div>

      <v-expand-transition>
        <div v-show="showAdvanced" class="mb-6">
          <div class="text-subtitle-2 font-weight-bold mb-3 d-flex align-center" :class="isDark ? 'text-grey-lighten-1' : 'text-grey-darken-3'">
            <v-icon start size="small" color="primary" class="mr-2">mdi-information-outline</v-icon>
            {{ $t('erp_agent_credentials') }}
          </div>
          
          <v-alert color="info" variant="tonal" class="mb-4">
            <div class="text-caption" :class="isDark ? 'text-grey-lighten-1' : 'text-grey-darken-2'">
              {{ $t('erp_agent_token_hint') }}
            </div>
          </v-alert>

          <v-row>
            <v-col cols="12" md="4">
              <v-text-field
                :model-value="gatewayUrl"
                label="CQA Secure Gateway Endpoint"
                readonly
                append-inner-icon="mdi-content-copy"
                @click:append-inner="copyToClipboard(gatewayUrl, 'Đã copy URL Endpoint')"
                density="compact"
                variant="outlined"
                class="mb-3"
                :bg-color="isDark ? '#2a2a2a' : 'white'"
              />
            </v-col>
            <v-col cols="12" md="4">
              <v-text-field
                :model-value="erp.publicAgentToken"
                label="Agent Secure Token (Public Bot)"
                readonly
                append-inner-icon="mdi-content-copy"
                @click:append-inner="copyToClipboard(erp.publicAgentToken, 'Đã copy Public Agent Token')"
                density="compact"
                variant="outlined"
                class="mb-3"
                :bg-color="isDark ? '#2a2a2a' : 'white'"
              />
            </v-col>
            <v-col cols="12" md="4">
              <v-text-field
                :model-value="erp.privateAgentToken"
                label="Agent Secure Token (Private/Whitelist Bot)"
                readonly
                append-inner-icon="mdi-content-copy"
                @click:append-inner="copyToClipboard(erp.privateAgentToken, 'Đã copy Private Agent Token')"
                density="compact"
                variant="outlined"
                class="mb-3"
                :bg-color="isDark ? '#2a2a2a' : 'white'"
              />
            </v-col>
          </v-row>

          <v-divider class="my-6"></v-divider>

          <!-- Part 2: Private Bot Permissions -->
          <div class="text-subtitle-2 font-weight-bold mb-3 d-flex align-center" :class="isDark ? 'text-grey-lighten-1' : 'text-grey-darken-3'">
            <v-icon start size="small" color="indigo" class="mr-2">mdi-robot-outline</v-icon>
            Phân quyền Endpoint cho Private Chatbot (Nhân viên nội bộ)
          </div>

          <v-card variant="outlined" class="rounded-lg pa-1" :bg-color="isDark ? '#2a2a2a' : 'white'">
            <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
              <v-table density="compact" style="min-width: 650px;">
              <thead>
                <tr>
                  <th style="width: 22%;">Tài nguyên</th>
                  <th style="width: 12%;" class="text-center">Cho phép truy cập</th>
                  <th style="width: 18%;">Phạm vi dữ liệu</th>
                  <th style="width: 24%;">Bộ lọc nhóm sản phẩm (VTHH)</th>
                  <th style="width: 24%;">{{ $t('erp_endpoint_brands') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="ep in privateEndpoints" :key="ep.resource">
                  <td class="text-caption font-weight-bold py-2">{{ resourceLabels[ep.resource] || ep.resource }}</td>
                  <td class="text-center">
                    <v-switch
                      :disabled="!canEdit" v-model="ep.is_enabled"
                      color="indigo"
                      density="compact"
                      hide-details
                      class="d-inline-flex"
                    />
                  </td>
                  <td>
                    <v-select
                      :readonly="!canEdit" v-model="ep.scope_type"
                      :items="scopeOptions"
                      density="compact"
                      variant="plain"
                      hide-details
                      :disabled="!ep.is_enabled"
                      style="font-size: 0.75rem;"
                    />
                  </td>
                  <td>
                    <v-select
                      v-if="ep.resource === 'products' || ep.resource === 'inventory'"
                      :readonly="!canEdit" v-model="ep.product_groups_arr"
                      :items="listTenNhomVthh"
                      multiple
                      density="compact"
                      variant="plain"
                      hide-details
                      :disabled="!ep.is_enabled"
                      placeholder="Chọn nhóm..."
                      style="font-size: 0.75rem;"
                    >
                      <template #selection="{ index }">
                        <span v-if="index === 0" class="text-caption">
                          ({{ ep.product_groups_arr.length }})
                        </span>
                      </template>
                    </v-select>
                    <span v-else class="text-caption text-grey-darken-1">—</span>
                  </td>
                  <td>
                    <template v-if="ep.resource === 'products' || ep.resource === 'inventory'">
                      <v-checkbox
                        v-model="ep.all_brands"
                        density="compact"
                        hide-details
                        :disabled="!canEdit || !ep.is_enabled"
                        :label="$t('erp_endpoint_all_brands')"
                        style="font-size: 0.75rem;"
                        @update:model-value="(v: boolean | null) => { if (v) ep.brands_arr = [] }"
                      />
                      <v-select
                        v-if="!ep.all_brands"
                        :readonly="!canEdit" v-model="ep.brands_arr"
                        :items="listNhanHieu"
                        multiple
                        density="compact"
                        variant="plain"
                        hide-details
                        :disabled="!ep.is_enabled"
                        placeholder="Chọn nhãn hiệu..."
                        style="font-size: 0.75rem;"
                      >
                        <template #selection="{ index }">
                          <span v-if="index === 0" class="text-caption">
                            ({{ ep.brands_arr.length }})
                          </span>
                        </template>
                      </v-select>
                    </template>
                    <span v-else class="text-caption text-grey-darken-1">—</span>
                  </td>
                </tr>
              </tbody>
              </v-table>
            </div>
          </v-card>
        </div>
      </v-expand-transition>

      <v-divider class="mb-6"></v-divider>

      <!-- Action Save Settings -->
      <div class="d-flex ga-2">
        <v-btn v-if="canEdit" color="primary" :loading="savingERP" @click="saveERP">{{ $t('save') }}</v-btn>
      </div>
    </v-card>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>

    <ProductGroupRequiredModal
      v-model="groupFilterModal"
      :resources="missingGroupResources"
    />

    <!-- Dialog for System Prompt Editing -->
    <v-dialog v-model="promptModalOpen" max-width="900px" persistent>
      <v-card>
        <v-card-title class="text-h6 font-weight-bold d-flex align-center pa-4">
          <v-icon start color="primary" class="mr-2">
            {{ promptModalType === 'public' ? 'mdi-message-text-outline' : (promptModalType === 'internal' ? 'mdi-account-tie-outline' : (promptModalType === 'messenger_insights' ? 'mdi-facebook-messenger' : 'mdi-robot')) }}
          </v-icon>
          {{ promptModalType === 'public' ? $t('langflow_system_prompt') : (promptModalType === 'internal' ? $t('langflow_system_prompt_internal') : (promptModalType === 'messenger_insights' ? $t('messenger_insights_system_prompt') : $t('crm_system_prompt_crm_analysis'))) }}
          <v-spacer></v-spacer>
          <v-btn icon="mdi-close" variant="text" size="small" @click="promptModalOpen = false" />
        </v-card-title>
        
        <v-divider></v-divider>

        <v-card-text class="pa-4">
          <v-alert
            v-if="promptModalType === 'messenger_insights'"
            type="info"
            variant="tonal"
            class="mb-4"
          >
            {{ $t('messenger_insights_system_prompt_note') }}
          </v-alert>
          <v-alert
            v-if="promptModalReadonly"
            type="info"
            variant="tonal"
            density="compact"
            class="mb-4"
          >
            {{ $t('ag_engine_agents_on') }}
          </v-alert>
          <v-textarea
            v-model="promptModalText"
            :readonly="promptModalReadonly"
            data-testid="prompt-modal-text"
            rows="18"
            variant="outlined"
            density="comfortable"
            auto-grow
            class="font-monospace"
            placeholder="Nhập system prompt ở đây..."
            hide-details
          />
        </v-card-text>

        <v-divider></v-divider>

        <v-card-actions class="pa-4 d-flex justify-end ga-2">
          <v-btn
            v-if="!promptModalReadonly && promptModalType === 'messenger_insights'"
            variant="text"
            @click="promptModalText = messengerInsightsDefaultPrompt"
          >
            {{ $t('messenger_insights_restore_default') }}
          </v-btn>
          <v-btn
            v-if="!promptModalReadonly && promptModalType === 'crm_analysis' && crmAnalysisDefaultPrompt"
            variant="text"
            data-testid="crm-prompt-restore-default"
            @click="promptModalText = crmAnalysisDefaultPrompt"
          >
            {{ $t('messenger_insights_restore_default') }}
          </v-btn>
          <v-btn variant="outlined" @click="promptModalOpen = false">
            {{ promptModalReadonly ? $t('ag_close') : $t('cancel') }}
          </v-btn>
          <v-btn v-if="!promptModalReadonly" variant="flat" color="primary" @click="savePromptModal">
            {{ $t('confirm') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useTheme } from 'vuetify'
import api from '../api'
import ProductGroupRequiredModal from '../components/erp-permissions/ProductGroupRequiredModal.vue'
import ChatbotHealthCard from '../components/ChatbotHealthCard.vue'
import CloudifyOrderWatchCard from '../components/CloudifyOrderWatchCard.vue'
import KiotVietSettingsCard from '../components/settings/KiotVietSettingsCard.vue'
import SePayConnectionCard from '../components/settings/SePayConnectionCard.vue'
import { useAuthStore } from '../stores/auth'
import TaskPromptsCard from '../components/TaskPromptsCard.vue'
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
const canManageSePay = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))

const theme = useTheme()
const isDark = computed(() => theme.global.current.value.dark)

const showKey = ref(false)
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')

const saving = ref(false)
const testing = ref(false)
const healthCard = ref<InstanceType<typeof ChatbotHealthCard> | null>(null)

const savingERP = ref(false)
const testingERP = ref(false)
const showAdvanced = ref(false)

const groupFilterModal = ref(false)
const missingGroupResources = ref<string[]>([])

// System Prompt Modal refs & functions
const promptModalOpen = ref(false)
const promptModalType = ref<'public' | 'internal' | 'crm_analysis' | 'messenger_insights'>('public')
const promptModalText = ref('')
const messengerInsightsDefaultPrompt = ref('')
const crmAnalysisDefaultPrompt = ref('')

// While specialist agents answer chats, the two chatbot prompts here are the
// copy the agents were made from and the rollback for turning agents off:
// they are shown read-only (the backend also keeps them on save).
const agentsOn = ref(false)
const promptModalReadonly = computed(() =>
  !canEdit.value || (agentsOn.value && (promptModalType.value === 'public' || promptModalType.value === 'internal')))

function openPromptModal(type: 'public' | 'internal' | 'crm_analysis' | 'messenger_insights') {
  promptModalType.value = type
  if (type === 'public') {
    promptModalText.value = langflow.systemPrompt
  } else if (type === 'internal') {
    promptModalText.value = langflow.systemPromptInternal
  } else if (type === 'messenger_insights') {
    promptModalText.value = langflow.systemPromptMessengerInsights
  } else {
    // Unedited: start from the default the backend uses.
    promptModalText.value = langflow.systemPromptCrmAnalysis || crmAnalysisDefaultPrompt.value
  }
  promptModalOpen.value = true
}

function savePromptModal() {
  if (promptModalReadonly.value) {
    promptModalOpen.value = false
    return
  }
  if (promptModalType.value === 'public') {
    langflow.systemPrompt = promptModalText.value
  } else if (promptModalType.value === 'internal') {
    langflow.systemPromptInternal = promptModalText.value
  } else if (promptModalType.value === 'messenger_insights') {
    langflow.systemPromptMessengerInsights = promptModalText.value
  } else {
    // Saving the default unchanged keeps following future default updates.
    const text = promptModalText.value
    langflow.systemPromptCrmAnalysis = text.trim() === crmAnalysisDefaultPrompt.value.trim() ? '' : text
  }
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
  products: '🛍 Sản phẩm',
  inventory: '📦 Tồn kho',
  orders: '📋 Đơn hàng',
  customers: '👥 Khách hàng',
  debt: '💰 Công nợ',
  order_create: '🛒 Tạo đơn (chatbot)',
  order_update: '✏️ Sửa đơn (chatbot)',
  order_cancel: '🚫 Huỷ đơn (chatbot)',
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

function copyToClipboard(text: string, msg: string) {
  navigator.clipboard.writeText(text)
  showSnack(msg, 'success')
}

async function loadSettings() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/settings`)
    const settings = data.settings || {}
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
    // Ignore
  }
}

async function save() {
  if (!canEdit.value) return
  saving.value = true
  try {
    await api.put(`/tenants/${tenantId.value}/settings/ai-engines`, {
      langflow_base_url: langflow.baseUrl,
      langflow_flow_id: langflow.flowId,
      langflow_public_flow_id: langflow.publicFlowId,
      langflow_token: langflow.token,
      system_prompt: langflow.systemPrompt,
      system_prompt_internal: langflow.systemPromptInternal,
      system_prompt_crm_analysis: langflow.systemPromptCrmAnalysis,
      system_prompt_messenger_insights: langflow.systemPromptMessengerInsights,

      astradb_api_endpoint: astradb.apiEndpoint,
      astradb_token: astradb.token,
      astradb_keyspace: astradb.keyspace,
      astradb_collection: astradb.collection,
    })
    showSnack(t('success'), 'success')
    // Re-check what the bot will actually use after this change.
    healthCard.value?.run()
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('error'), 'error')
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

async function fetchListTenNhomVthh() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/list-ten-nhom-vthh`)
    listTenNhomVthh.value = data || []
  } catch (err: any) {
    // Ignore
  }
}

async function fetchListNhanHieu() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/list-nhan-hieu`)
    listNhanHieu.value = data || []
  } catch (err: any) {
    // Ignore — the brand boundary is optional; an empty option list just means
    // the admin must run the product-catalog sync job before choosing brands.
  }
}

async function saveERP() {
  if (!canEdit.value) return
  // Block save when an enabled product/inventory endpoint has no VTHH filter.
  const missing = findEndpointsMissingGroups(privateEndpoints.value)
  if (missing.length > 0) {
    missingGroupResources.value = missing
    groupFilterModal.value = true
    return
  }

  // Block save when an enabled product/inventory endpoint has made no explicit
  // brand choice (neither "all brands" nor a specific list). Runtime still
  // treats empty as "all", so this requirement is save-time only.
  const missingBrands = findEndpointsMissingBrands(privateEndpoints.value)
  if (missingBrands.length > 0) {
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

onMounted(async () => {
  await loadSettings()
  await fetchListTenNhomVthh()
  await fetchListNhanHieu()
})
</script>

<style scoped>
/* Scoped styles are kept minimal here */
.advanced-header {
  transition: background-color 0.2s ease;
}
.advanced-header:hover {
  background-color: rgba(128, 128, 128, 0.08);
}
.cursor-pointer-field :deep(input) {
  cursor: pointer !important;
}
.cursor-pointer-field :deep(.v-field) {
  cursor: pointer !important;
}
.font-monospace :deep(textarea) {
  font-family: monospace, Courier, monospace;
  font-size: 0.875rem;
  line-height: 1.5;
}
</style>
