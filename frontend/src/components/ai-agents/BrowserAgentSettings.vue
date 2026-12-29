<template>
  <v-card :inert="saving" variant="outlined" class="browser-capability" elevation="0" data-testid="browser-agent-settings">
    <div class="browser-capability__hero">
      <div class="flex-grow-1 min-w-0">
        <div class="d-flex align-center flex-wrap ga-2">
          <span class="font-weight-bold">Quyền của agent này</span>
          <v-chip v-if="!isNew && !loading && !unavailable" size="x-small" variant="tonal" :color="tenantEnabled ? 'success' : 'warning'">
            {{ tenantEnabled ? 'Dịch vụ đang bật' : 'Dịch vụ đang tắt' }}
          </v-chip>
        </div>
        <div class="text-body-2 text-medium-emphasis mt-1">
          Cho agent đọc website và thực hiện đúng các thao tác được cấp.
        </div>
      </div>
      <v-switch
        v-if="!isNew"
        v-model="grant.enabled"
        hide-details
        color="primary"
        label="Cấp cho agent"
        class="browser-capability__switch"
        :disabled="!managerCanEdit || loading || saving || unavailable || (!tenantEnabled && !grant.enabled)"
      />
    </div>

    <v-expansion-panels
      v-if="canViewTenantSetup"
      variant="accordion"
      class="tenant-setup"
      data-testid="browser-tenant-inline"
    >
      <v-expansion-panel elevation="0" value="tenant">
        <v-expansion-panel-title>
          <div class="d-flex align-center ga-3">
            <v-icon size="19" color="primary">mdi-shield-check-outline</v-icon>
            <div>
              <div class="font-weight-medium">Thiết lập dùng chung</div>
              <div class="text-caption text-medium-emphasis">Website an toàn, giới hạn chạy và trạng thái dịch vụ</div>
            </div>
          </div>
        </v-expansion-panel-title>
        <v-expansion-panel-text eager>
          <BrowserSettingsCard
            ref="sharedSettings"
            :blocked="loading || saving || testing"
            :tenant-id="tenantId"
            :readonly="!canEditTenantSetup"
            compact
            @notify="(text, color) => emit('notify', text, color)"
            @saved="refreshPolicyChoices"
            @logins-changed="refreshLogins"
          />
        </v-expansion-panel-text>
      </v-expansion-panel>
    </v-expansion-panels>

    <div class="agent-grant">
      <v-alert v-if="isNew" type="info" variant="tonal" density="compact" class="mt-3">
        Lưu agent trước, sau đó mở lại để cấp quyền trình duyệt.
      </v-alert>
      <v-progress-linear v-else-if="loading" indeterminate color="primary" class="mt-3" />
      <template v-else>
        <v-alert v-if="message" :type="messageType" variant="tonal" density="compact" class="mt-3" data-testid="browser-agent-message">
          {{ message }}
        </v-alert>
        <v-alert v-if="!tenantEnabled && !unavailable" type="warning" variant="tonal" density="compact" class="mt-3">
          {{ canEditTenantSetup ? 'Bật Browser MCP trong Thiết lập dùng chung để cấp quyền.' : 'Browser MCP đang tắt. Liên hệ người quản lý cấu hình AI để bật.' }}
        </v-alert>
        <v-alert v-if="runtimeChanged" type="warning" variant="tonal" density="compact" class="mt-3">
          Runtime đang sửa khác runtime đã lưu. Hãy lưu agent trước khi cập nhật quyền trình duyệt.
        </v-alert>

        <v-select
          v-model="grant.entries"
          :items="siteItems"
          multiple
          chips
          closable-chips
          label="Trang bắt đầu được phép"
          :hint="openSites ? 'Không bắt buộc. Người giao việc có thể nhập website khác.' : undefined"
          :persistent-hint="openSites"
          class="mt-3"
          :readonly="!managerCanEdit"
          :disabled="unavailable"
          :error-messages="errors.entries"
        />
        <v-select
          v-model="grant.tools"
          :items="BROWSER_ACTIONS"
          item-title="title"
          item-value="value"
          multiple
          chips
          closable-chips
          label="Thao tác được phép"
          :readonly="!managerCanEdit"
          :disabled="unavailable"
          :error-messages="errors.tools"
          hint="Để trống nếu agent chỉ được điều hướng và đọc snapshot."
          persistent-hint
        />
        <v-select
          v-if="loginOptions.length"
          v-model="grant.logins"
          :items="loginItems"
          multiple
          chips
          closable-chips
          :label="$t('bw_agent_logins')"
          :hint="$t('bw_agent_logins_hint')"
          persistent-hint
          :readonly="!managerCanEdit"
          :disabled="unavailable"
          :error-messages="errors.logins"
          class="mt-3"
          data-testid="browser-agent-logins"
        />
        <v-text-field
          v-if="grant.runtime === 'langflow'"
          v-model.trim="grant.flow_id"
          label="Browser Decision Flow ID riêng"
          hint="Khai báo URL và API key Langflow cho tenant trong AI Engines. Flow riêng chỉ trả quyết định JSON."
          persistent-hint
          :readonly="!managerCanEdit"
          :disabled="unavailable"
          :error-messages="errors.flow_id"
        />
        <div v-if="managerCanEdit && grantDirty && !unavailable" class="text-caption text-medium-emphasis mt-2" role="status">
          Quyền đã thay đổi. Bấm Lưu quyền trình duyệt trước khi đóng agent.
        </div>
        <div v-if="managerCanEdit" class="d-flex flex-wrap justify-end ga-2 mt-2">
          <v-select
            v-if="grant.entries.length > 1"
            v-model="testEntry"
            :items="grant.entries"
            label="Trang kiểm tra"
            density="compact"
            hide-details
            class="test-entry"
          />
          <v-btn
            variant="outlined"
            :loading="testing"
            :disabled="sharedBusy || saving || testing || unavailable || !grant.enabled || runtimeChanged || grantDirty || !testEntryAvailable"
            @click="testConnection"
          >Kiểm tra kết nối</v-btn>
          <v-btn
            color="primary"
            :loading="saving"
            :disabled="sharedBusy || saving || testing || unavailable || runtimeChanged || (!tenantEnabled && grant.enabled)"
            @click="save"
          >Lưu quyền trình duyệt</v-btn>
        </div>
      </template>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { useI18n } from 'vue-i18n'
import { BROWSER_ACTIONS, browserError, siteHost, type BrowserAgentGrant, type BrowserLogin, type BrowserSite, type BrowserTenantSettings } from './browserTypes'
import BrowserSettingsCard from './BrowserSettingsCard.vue'

const props = defineProps<{
  tenantId: string
  agentId: string
  runtime: string
  readonly?: boolean
}>()
const emit = defineEmits<{
  notify: [text: string, color: string]
  'grant-saved': []
}>()
const authStore = useAuthStore()
const { t } = useI18n()
const managerCanEdit = computed(() =>
  ['owner', 'admin'].includes(authStore.tenantPerms.role) &&
  authStore.canEdit('ai_agent_management') &&
  !props.readonly)
const canViewTenantSetup = computed(() =>
  ['owner', 'admin'].includes(authStore.tenantPerms.role) && authStore.canView('ai_engines'))
const canEditTenantSetup = computed(() =>
  ['owner', 'admin'].includes(authStore.tenantPerms.role) && authStore.canEdit('ai_engines'))
const isNew = computed(() => !props.agentId)
const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const unavailable = ref(false)
const tenantEnabled = ref(false)
// With open websites, an agent may work without any saved start page.
const openSites = ref(false)
const sites = ref<BrowserSite[]>([])
const loginOptions = ref<BrowserLogin[]>([])
const message = ref('')
const messageType = ref<'error' | 'success' | 'info'>('error')
const errors = ref<Record<string, string>>({})
const testEntry = ref('')
const savedGrant = ref('')
const sharedSettings = ref<InstanceType<typeof BrowserSettingsCard> | null>(null)
const grant = ref<BrowserAgentGrant>({
  version: '', enabled: false, runtime: props.runtime, entries: [], tools: [], flow_id: '', logins: [],
})
const runtimeChanged = computed(() => !!grant.value.runtime && grant.value.runtime !== props.runtime)
const grantPayload = computed(() => ({
  enabled: grant.value.enabled,
  runtime: grant.value.runtime,
  entries: grant.value.entries,
  tools: grant.value.tools,
  flow_id: grant.value.runtime === 'langflow' ? grant.value.flow_id.trim() : '',
  logins: grant.value.logins || [],
}))
const grantDirty = computed(() => JSON.stringify(grantPayload.value) !== savedGrant.value)
const sharedBusy = computed(() => sharedSettings.value?.loading || sharedSettings.value?.saving)
const browserDirty = computed(() => (!!savedGrant.value && grantDirty.value) || !!sharedSettings.value?.dirty)
const browserSaving = computed(() => saving.value || !!sharedSettings.value?.saving)
const siteItems = computed(() => sites.value.map(site => ({ title: site.entry_url, value: site.entry_url })))
const loginItems = computed(() => loginOptions.value.map(login => ({
  title: `${login.name} · ${siteHost(login.site)}${login.state === 'needed' ? ` (${t('bw_state_needed')})` : ''}`, value: login.id,
})))
const testEntryAvailable = computed(() => tenantEnabled.value && grant.value.enabled && sites.value.some(site => site.entry_url === testEntry.value))

function validate(): boolean {
  const next: Record<string, string> = {}
  const allowedEntries = new Set(sites.value.map(site => site.entry_url))
  const allowedTools = new Set(BROWSER_ACTIONS.map(action => action.value))
  if (grant.value.enabled && !grant.value.entries.length && !openSites.value) next.entries = 'Chọn ít nhất một trang bắt đầu.'
  else if (grant.value.entries.some(entry => !allowedEntries.has(entry))) next.entries = 'Có trang không còn trong cấu hình tenant.'
  if (grant.value.tools.some(tool => !allowedTools.has(tool as typeof BROWSER_ACTIONS[number]['value']))) {
    next.tools = 'Có thao tác không được Browser MCP hỗ trợ.'
  }
  if (grant.value.enabled && grant.value.runtime === 'langflow' && !grant.value.flow_id.trim()) {
    next.flow_id = 'Langflow cần Browser Decision Flow ID riêng.'
  }
  const chosen = loginOptions.value.filter(login => grant.value.logins?.includes(login.id)).map(login => login.site)
  if (new Set(chosen).size !== chosen.length) next.logins = t('bw_agent_logins_duplicate')
  errors.value = next
  return Object.keys(next).length === 0
}

async function load() {
  if (isNew.value) return
  loading.value = true
  unavailable.value = false
  message.value = ''
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/browser-tasks/agents/${props.agentId}`)
    grant.value = {
      version: data.version,
      enabled: !!data.enabled,
      runtime: data.runtime,
      entries: data.entries || [],
      tools: data.tools || [],
      flow_id: data.flow_id || '',
      logins: data.logins || [],
    }
    loginOptions.value = data.login_options || []
    sites.value = data.sites || []
    tenantEnabled.value = !!data.tenant_enabled
    openSites.value = !!data.open_sites
    testEntry.value = grant.value.entries[0] || ''
    savedGrant.value = JSON.stringify(grantPayload.value)
  } catch (cause: any) {
    unavailable.value = true
    message.value = browserError(cause, 'Không tải được quyền trình duyệt của agent.')
    messageType.value = cause?.response?.status === 404 ? 'info' : 'error'
  } finally {
    loading.value = false
  }
}

// Keep unsaved edits: only the sign-ins on offer change, and a deleted one
// leaves both the draft and the saved baseline.
async function refreshLogins() {
  if (isNew.value || unavailable.value || !savedGrant.value) return
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/browser-tasks/agents/${props.agentId}`)
    loginOptions.value = data.login_options || []
    const known = new Set(loginOptions.value.map(login => login.id))
    const baseline = JSON.parse(savedGrant.value) as typeof grantPayload.value
    baseline.logins = baseline.logins.filter(id => known.has(id))
    grant.value.logins = (grant.value.logins || []).filter(id => known.has(id))
    savedGrant.value = JSON.stringify(baseline)
  } catch {
    // The list refreshes again when the agent opens.
  }
}

function refreshPolicyChoices(previous: string, policy: BrowserTenantSettings) {
  if (isNew.value) return
  if (grant.value.version !== previous || !savedGrant.value) {
    // Never advance a stale grant past a change made by another administrator.
    if (!grantDirty.value || unavailable.value) void load()
    else {
      message.value = 'Quyền của agent đã thay đổi. Mở lại agent để tải phiên bản mới.'
      messageType.value = 'error'
    }
    return
  }
  sites.value = policy.sites || []
  tenantEnabled.value = policy.enabled
  openSites.value = !!policy.open_sites
  grant.value.version = policy.version
  // The API revokes removed sites for every agent. Apply that same change to
  // both the current draft and saved baseline, keeping any other unsaved edits.
  const allowed = new Set(sites.value.map(site => site.entry_url))
  const baseline = JSON.parse(savedGrant.value) as typeof grantPayload.value
  const clean = !grantDirty.value
  for (const item of [baseline, grant.value]) {
    const hadEntries = item.entries.length > 0
    item.entries = item.entries.filter(entry => allowed.has(entry))
    if (!item.entries.length && !openSites.value && (item === baseline || hadEntries || clean)) item.enabled = false
  }
  savedGrant.value = JSON.stringify(baseline)
  errors.value = {}
}

async function save() {
  if (sharedBusy.value || testing.value || !managerCanEdit.value || loading.value || unavailable.value || saving.value || runtimeChanged.value || (!tenantEnabled.value && grant.value.enabled) || !validate()) return
  saving.value = true
  message.value = ''
  try {
    const body = {
      version: grant.value.version,
      enabled: grant.value.enabled,
      runtime: grant.value.runtime,
      entries: grant.value.entries,
      tools: grant.value.tools,
      flow_id: grant.value.runtime === 'langflow' ? grant.value.flow_id.trim() : '',
      logins: grant.value.logins || [],
    }
    const { data } = await api.put(`/tenants/${props.tenantId}/browser-tasks/agents/${props.agentId}`, body)
    grant.value = { ...body, version: data.version || body.version }
    sharedSettings.value?.grantSaved?.(body.version, grant.value.version)
    savedGrant.value = JSON.stringify(grantPayload.value)
    message.value = 'Đã lưu quyền Browser MCP.'
    messageType.value = 'success'
    emit('notify', message.value, 'success')
    emit('grant-saved')
  } catch (cause: any) {
    message.value = browserError(cause, 'Không lưu được quyền trình duyệt.')
    messageType.value = 'error'
  } finally {
    saving.value = false
  }
}

async function testConnection() {
  if (sharedBusy.value || testing.value || saving.value || !managerCanEdit.value || !testEntryAvailable.value || unavailable.value || runtimeChanged.value || grantDirty.value) return
  testing.value = true
  message.value = ''
  try {
    const { data } = await api.post(
      `/tenants/${props.tenantId}/browser-tasks/agents/${props.agentId}/test`,
      { entry_url: testEntry.value },
    )
    message.value = data.interaction_allowed
      ? `Đã mở ${data.page}. Agent có thể xin duyệt thao tác trên trang này.`
      : `Đã mở ${data.page}. Trang hiện chỉ cho phép đọc.`
    messageType.value = 'success'
  } catch (cause: any) {
    message.value = browserError(cause, 'Kiểm tra Browser MCP thất bại.')
    messageType.value = 'error'
  } finally {
    testing.value = false
  }
}

watch(() => [props.agentId, props.tenantId] as const, load, { immediate: true })
watch(() => grant.value.entries, (entries) => {
  if (!entries.includes(testEntry.value)) testEntry.value = entries[0] || ''
}, { deep: true })
defineExpose({ browserDirty, browserSaving, grant, sites, tenantEnabled, load, save, testConnection, validate, refreshPolicyChoices, refreshLogins, loginOptions, runtimeChanged, grantDirty, testEntry, unavailable, errors })
</script>

<style scoped>
.browser-capability {
  overflow: hidden;
  border-color: rgba(var(--v-theme-primary), 0.24);
  background: linear-gradient(145deg, rgba(var(--v-theme-primary), 0.045), transparent 38%);
}
.browser-capability__hero {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 16px;
}
.browser-capability__switch { flex: 0 0 auto; }
.tenant-setup {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.tenant-setup :deep(.v-expansion-panel),
.tenant-setup :deep(.v-expansion-panel-title) { background: transparent; }
.tenant-setup :deep(.v-expansion-panel-text__wrapper) { padding: 4px 16px 16px; }
.agent-grant { padding: 16px; }
.test-entry { min-width: min(240px, 100%); max-width: 420px; }
@media (max-width: 600px) {
  .browser-capability__hero { align-items: flex-start; flex-wrap: wrap; }
  .browser-capability__switch { width: 100%; }
  .agent-grant { padding: 10px; }
  .agent-grant :deep(.v-btn) { height: auto; min-height: 40px; max-width: 100%; }
  .agent-grant :deep(.v-btn__content) { white-space: normal; }
  .tenant-setup :deep(.v-expansion-panel-text__wrapper) { padding-inline: 8px; }
}
</style>
