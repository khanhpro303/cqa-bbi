<template>
  <v-card variant="outlined" class="pa-3 mt-4" data-testid="browser-agent-settings">
    <div class="d-flex align-center flex-wrap ga-2">
      <div>
        <div class="font-weight-medium"><v-icon start size="small">mdi-web</v-icon>Trình duyệt MCP</div>
        <div class="text-caption text-medium-emphasis">Cấp riêng website và thao tác cho agent này.</div>
      </div>
      <v-spacer />
      <v-switch
        v-if="!isNew"
        v-model="grant.enabled"
        hide-details
        color="primary"
        label="Cho phép"
        :disabled="!managerCanEdit || unavailable || (!tenantEnabled && !grant.enabled)"
      />
    </div>

    <v-alert v-if="isNew" type="info" variant="tonal" density="compact" class="mt-3">
      Lưu agent trước, sau đó mở lại để cấp quyền trình duyệt.
    </v-alert>
    <v-progress-linear v-else-if="loading" indeterminate color="primary" class="mt-3" />
    <template v-else>
      <v-alert v-if="message" :type="messageType" variant="tonal" density="compact" class="mt-3" data-testid="browser-agent-message">
        {{ message }}
      </v-alert>
      <v-alert v-if="!tenantEnabled && !unavailable" type="warning" variant="tonal" density="compact" class="mt-3">
        Browser MCP đang tắt ở AI Engines.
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
          :disabled="unavailable || !grant.enabled || runtimeChanged || grantDirty || !testEntry"
          @click="testConnection"
        >Kiểm tra kết nối</v-btn>
        <v-btn
          color="primary"
          :loading="saving"
          :disabled="unavailable || runtimeChanged || (!tenantEnabled && grant.enabled)"
          @click="save"
        >Lưu quyền trình duyệt</v-btn>
      </div>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { BROWSER_ACTIONS, browserError, type BrowserAgentGrant, type BrowserSite } from './browserTypes'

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
const managerCanEdit = computed(() =>
  ['owner', 'admin'].includes(authStore.tenantPerms.role) &&
  authStore.canEdit('ai_agent_management') &&
  !props.readonly)
const isNew = computed(() => !props.agentId)
const loading = ref(false)
const saving = ref(false)
const testing = ref(false)
const unavailable = ref(false)
const tenantEnabled = ref(false)
const sites = ref<BrowserSite[]>([])
const message = ref('')
const messageType = ref<'error' | 'success' | 'info'>('error')
const errors = ref<Record<string, string>>({})
const testEntry = ref('')
const savedGrant = ref('')
const grant = ref<BrowserAgentGrant>({
  version: '', enabled: false, runtime: props.runtime, entries: [], tools: [], flow_id: '',
})
const runtimeChanged = computed(() => !!grant.value.runtime && grant.value.runtime !== props.runtime)
const grantPayload = computed(() => ({
  enabled: grant.value.enabled,
  runtime: grant.value.runtime,
  entries: grant.value.entries,
  tools: grant.value.tools,
  flow_id: grant.value.runtime === 'langflow' ? grant.value.flow_id.trim() : '',
}))
const grantDirty = computed(() => JSON.stringify(grantPayload.value) !== savedGrant.value)
const siteItems = computed(() => sites.value.map(site => ({ title: site.entry_url, value: site.entry_url })))

function validate(): boolean {
  const next: Record<string, string> = {}
  const allowedEntries = new Set(sites.value.map(site => site.entry_url))
  const allowedTools = new Set(BROWSER_ACTIONS.map(action => action.value))
  if (grant.value.enabled && !grant.value.entries.length) next.entries = 'Chọn ít nhất một trang bắt đầu.'
  else if (grant.value.entries.some(entry => !allowedEntries.has(entry))) next.entries = 'Có trang không còn trong cấu hình tenant.'
  if (grant.value.tools.some(tool => !allowedTools.has(tool as typeof BROWSER_ACTIONS[number]['value']))) {
    next.tools = 'Có thao tác không được Browser MCP hỗ trợ.'
  }
  if (grant.value.enabled && grant.value.runtime === 'langflow' && !grant.value.flow_id.trim()) {
    next.flow_id = 'Langflow cần Browser Decision Flow ID riêng.'
  }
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
    }
    sites.value = data.sites || []
    tenantEnabled.value = !!data.tenant_enabled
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

async function save() {
  if (!managerCanEdit.value || runtimeChanged.value || !validate()) return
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
    }
    const { data } = await api.put(`/tenants/${props.tenantId}/browser-tasks/agents/${props.agentId}`, body)
    grant.value = { ...body, version: data.version || body.version }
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
  if (!testEntry.value || grantDirty.value) return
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
defineExpose({ grant, load, save, testConnection, validate, runtimeChanged, grantDirty, testEntry, unavailable, errors })
</script>

<style scoped>
.test-entry { min-width: 240px; max-width: 420px; }
</style>
