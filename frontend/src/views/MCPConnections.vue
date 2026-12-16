<template>
  <div>
    <div class="d-flex align-center justify-space-between mb-6">
      <h1 class="text-h5 font-weight-bold">{{ canManageBotTools ? 'MCP' : $t('mcp_connections') }}</h1>
      <v-btn v-if="canViewConnections && !showBotTools" color="primary" prepend-icon="mdi-plus" @click="createDialog = true">
        {{ $t('create_connection') }}
      </v-btn>
    </div>

    <v-tabs v-if="canManageBotTools" v-model="tab" color="primary" class="mb-4" show-arrows>
      <v-tab v-if="canViewConnections" id="mcp-connections-tab" value="connections" aria-controls="mcp-connections-panel">
        <v-icon start size="small">mdi-connection</v-icon>{{ $t('mcp_connections') }}
      </v-tab>
      <v-tab id="mcp-bot-tools-tab" value="bot-tools" aria-controls="mcp-bot-tools-panel" data-testid="mcp-bot-tools-tab">
        <v-icon start size="small">mdi-robot-outline</v-icon>{{ $t('mcp_bot_tools_tab') }}
      </v-tab>
    </v-tabs>

    <div
      v-if="canViewConnections"
      :hidden="showBotTools"
      id="mcp-connections-panel"
      :role="canManageBotTools ? 'tabpanel' : undefined"
      :aria-labelledby="canManageBotTools ? 'mcp-connections-tab' : undefined"
    >
      <v-card v-if="clients.length">
        <v-table density="compact">
          <thead>
            <tr>
              <th>{{ $t('name') }}</th>
              <th>{{ $t('client_id') }}</th>
              <th>{{ $t('mcp_redirect_uris') }}</th>
              <th>{{ $t('scopes') }}</th>
              <th>{{ $t('mcp_created_at') }}</th>
              <th>{{ $t('actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="client in clients" :key="client.id">
              <td class="font-weight-medium">{{ client.name }}</td>
              <td class="text-body-2 font-mono">{{ client.client_id }}</td>
              <td>
                <template v-if="parseJSON(client.redirect_uris).length">
                  <v-chip v-for="uri in parseJSON(client.redirect_uris)" :key="uri" size="x-small" variant="tonal" class="mr-1 mb-1">{{ uri }}</v-chip>
                </template>
                <span v-else class="text-grey text-caption">{{ $t('mcp_not_configured') }}</span>
              </td>
              <td>
                <v-chip v-for="scope in parseJSON(client.scopes)" :key="scope" size="x-small" variant="tonal" color="primary" class="mr-1">{{ scope }}</v-chip>
              </td>
              <td class="text-caption">{{ new Date(client.created_at).toLocaleString('vi-VN') }}</td>
              <td>
                <v-btn size="small" variant="text" color="error" @click="revokeClient(client.id)">
                  {{ $t('revoke') }}
                </v-btn>
              </td>
            </tr>
          </tbody>
        </v-table>
      </v-card>
      <div v-else class="text-center pa-8">
        <v-icon size="48" color="grey-lighten-1" class="mb-3">mdi-connection</v-icon>
        <div class="text-grey-darken-1 mb-2">{{ $t('mcp_empty_desc') }}</div>
        <v-btn color="primary" prepend-icon="mdi-plus" @click="createDialog = true">{{ $t('create_connection') }}</v-btn>
      </div>
    </div>

    <div v-if="canManageBotTools" :hidden="!showBotTools" id="mcp-bot-tools-panel" role="tabpanel" aria-labelledby="mcp-bot-tools-tab">
      <MCPBotTools :key="tenantId" :tenant-id="tenantId" :can-edit="canEditBotTools" />
    </div>

    <!-- Create Dialog -->
    <v-dialog v-model="createDialog" max-width="560">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2">{{ $t('create_connection') }}</v-card-title>
        
        <v-card-text class="px-6 py-2">
          <v-text-field v-model="newName" :label="$t('name')" class="mt-1" :hint="$t('mcp_name_hint')" persistent-hint />

          <v-combobox
            v-model="newRedirectURIs"
            :label="$t('mcp_redirect_uris')"
            multiple
            chips
            closable-chips
            class="mt-4"
            :hint="$t('mcp_redirect_uris_hint')"
            persistent-hint
          />

          <v-select
            v-model="newScopes"
            :items="scopeOptions"
            :label="$t('scopes')"
            multiple
            chips
            class="mt-4"
            :hint="$t('mcp_scopes_hint')"
            persistent-hint
          />

          <div v-if="generatedSecret" class="bg-grey-lighten-4 pa-4 rounded mt-4">
            <div class="text-caption text-grey mb-1">{{ $t('client_id') }}</div>
            <div class="font-mono text-body-2 mb-3">{{ generatedClientId }}</div>
            <div class="text-caption text-grey mb-1">{{ $t('client_secret') }}</div>
            <div class="font-mono text-body-2 text-error mb-2">{{ generatedSecret }}</div>
            <v-alert type="warning" variant="tonal" density="compact">
              {{ $t('mcp_secret_warning') }}
            </v-alert>
            <v-btn variant="outlined" size="small" class="mt-2" @click="copySecret">
              <v-icon start size="small">mdi-content-copy</v-icon>
              {{ $t('mcp_copy_secret') }}
            </v-btn>
          </div>
        </v-card-text>

        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" @click="closeDialog">{{ generatedSecret ? $t('mcp_close') : $t('cancel') }}</v-btn>
          <v-btn v-if="!generatedSecret" color="primary" :loading="creating" :disabled="!newName" @click="generateClient">{{ $t('create') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar" color="success" timeout="2000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import api from '../api'
import { useI18n } from 'vue-i18n'
import MCPBotTools from '../components/mcp/MCPBotTools.vue'
import { useAuthStore } from '../stores/auth'

const { t } = useI18n()
const route = useRoute()
const auth = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const canManageBotTools = computed(() => auth.canView('ai_agent_management'))
const canEditBotTools = computed(() =>
  ['owner', 'admin'].includes(auth.tenantPerms.role) && auth.canEdit('ai_agent_management'))
const canViewConnections = computed(() => auth.canView('settings'))
const tab = ref(canViewConnections.value ? 'connections' : 'bot-tools')
const showBotTools = computed(() => canManageBotTools.value && tab.value === 'bot-tools')
const clients = ref<any[]>([])
const createDialog = ref(false)
const newName = ref('')
const newRedirectURIs = ref<string[]>([])
const newScopes = ref<string[]>(['read', 'write'])
const scopeOptions = ['read', 'write']
const generatedClientId = ref('')
const generatedSecret = ref('')
const creating = ref(false)
const snackbar = ref(false)
const snackText = ref('')

onMounted(() => { if (canViewConnections.value) void loadClients() })

function parseJSON(val: string): string[] {
  try {
    return JSON.parse(val) || []
  } catch {
    return []
  }
}

async function loadClients() {
  try {
    const { data } = await api.get('/mcp/clients')
    clients.value = data || []
  } catch { /* ignore */ }
}

async function generateClient() {
  creating.value = true
  try {
    const { data } = await api.post('/mcp/clients', {
      name: newName.value,
      redirect_uris: newRedirectURIs.value,
      scopes: newScopes.value,
    })
    generatedClientId.value = data.client_id
    generatedSecret.value = data.client_secret
    await loadClients()
    newName.value = ''
    newRedirectURIs.value = []
    newScopes.value = ['read', 'write']
  } catch (err: any) {
    snackText.value = err.response?.data?.error || t('mcp_create_error')
    snackbar.value = true
  } finally {
    creating.value = false
  }
}

async function revokeClient(id: string) {
  if (!confirm(t('mcp_revoke_confirm'))) return
  try {
    await api.delete(`/mcp/clients/${id}`)
    await loadClients()
  } catch { /* ignore */ }
}

function closeDialog() {
  createDialog.value = false
  generatedSecret.value = ''
  generatedClientId.value = ''
}

function copySecret() {
  navigator.clipboard.writeText(generatedSecret.value)
  snackText.value = t('mcp_secret_copied')
  snackbar.value = true
}
</script>
