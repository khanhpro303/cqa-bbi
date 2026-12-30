<template>
  <div>
    <ModuleHero scene="mcp" :title="$t('mcp_connections')">
      <template #actions>
        <v-btn color="primary" prepend-icon="mdi-plus" data-guide="mcp-create" @click="openDialog">
          {{ $t('create_connection') }}
        </v-btn>
      </template>
    </ModuleHero>

    <v-card class="pa-4 mb-4">
      <div class="d-flex flex-wrap align-center ga-3 mb-2">
        <span class="text-body-2 font-weight-medium">{{ $t('mcp_server_url') }}</span>
        <CopyText :text="serverURL" :label="$t('mcp_server_url')" />
      </div>
      <p class="text-body-2 text-medium-emphasis mb-0">{{ $t('mcp_read_only') }}</p>
    </v-card>

    <v-alert v-if="error" type="error" variant="tonal" class="mb-4" data-testid="mcp-error">{{ error }}</v-alert>

    <v-card v-if="clients.length">
      <v-table density="compact">
        <thead>
          <tr>
            <th>{{ $t('name') }}</th>
            <th>{{ $t('type') }}</th>
            <th>{{ $t('status') }}</th>
            <th>{{ $t('mcp_created_at') }}</th>
            <th>{{ $t('actions') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="client in clients" :key="client.id" data-testid="mcp-row">
            <td class="py-2">
              <div class="font-weight-medium">{{ client.name }}</div>
              <div v-if="client.kind === 'oauth'" class="text-caption text-medium-emphasis">{{ client.client_id }}</div>
            </td>
            <td class="text-body-2">{{ $t(`mcp_kind_${client.kind}`) }}</td>
            <td>
              <v-chip size="small" variant="tonal" :color="client.connected ? 'success' : undefined">{{ statusOf(client) }}</v-chip>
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
    <div v-else-if="loaded" class="text-center pa-8">
      <v-icon size="48" color="grey-lighten-1" class="mb-3">mdi-connection</v-icon>
      <div class="text-medium-emphasis mb-2">{{ $t('mcp_empty_desc') }}</div>
    </div>

    <!-- Create Dialog -->
    <v-dialog v-model="dialog" max-width="600" :persistent="creating || !!created" scrollable>
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2">{{ created?.name || $t('create_connection') }}</v-card-title>

        <v-card-text v-if="!created" class="px-6 py-2">
          <v-radio-group v-model="kind" hide-details class="mb-4">
            <v-radio v-for="option in kinds" :key="option" :value="option" :data-testid="`mcp-kind-${option}`">
              <template #label>
                <div class="py-1">
                  <div class="font-weight-medium">{{ $t(`mcp_kind_${option}`) }}</div>
                  <div class="text-caption text-medium-emphasis">{{ $t(`mcp_kind_${option}_hint`) }}</div>
                </div>
              </template>
            </v-radio>
          </v-radio-group>

          <v-text-field v-model="name" :label="$t('name')" :hint="$t('mcp_name_hint')" maxlength="255" persistent-hint class="mb-4" />

          <v-combobox
            v-if="kind === 'oauth'"
            v-model="redirectURIs"
            :label="$t('mcp_redirect_uris')"
            multiple
            chips
            closable-chips
            :hint="$t('mcp_redirect_uris_hint')"
            persistent-hint
          />
          <v-text-field
            v-else
            v-model="password"
            type="password"
            autocomplete="current-password"
            :label="$t('current_password')"
            hide-details
          />

          <v-alert v-if="createError" type="error" variant="tonal" density="compact" class="mt-4" data-testid="mcp-create-error">{{ createError }}</v-alert>
        </v-card-text>

        <v-card-text v-else class="px-6 py-2 created" data-testid="mcp-created">
          <v-alert type="warning" variant="tonal" density="compact" class="mb-4">{{ $t('mcp_secret_warning') }}</v-alert>
          <template v-for="field in createdFields" :key="field.label">
            <div class="text-caption text-medium-emphasis mb-1">{{ field.label }}</div>
            <CopyText :text="field.text" :label="field.label" class="mb-4" />
          </template>
        </v-card-text>

        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" :disabled="creating" @click="dialog = false">{{ created ? $t('mcp_close') : $t('cancel') }}</v-btn>
          <v-btn v-if="!created" color="primary" :loading="creating" :disabled="!name.trim() || (kind === 'token' && !password)" data-testid="mcp-create" @click="createClient">{{ $t('create') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import CopyText from '../components/CopyText.vue'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

type Kind = 'oauth' | 'token'
interface Client { id: string; client_id: string; name: string; kind: Kind; connected: boolean; expires_at: string | null; created_at: string }
interface Created { name: string; client_id: string; client_secret?: string; access_token?: string }

const { t } = useI18n()
const kinds: Kind[] = ['oauth', 'token']
const knownApps = ['https://claude.ai/api/mcp/auth_callback', 'https://chatgpt.com/connector_platform_oauth_redirect']
const serverURL = `${window.location.origin}/mcp`

const clients = ref<Client[]>([])
const loaded = ref(false)
const error = ref('')
const dialog = ref(false)
const kind = ref<Kind>('oauth')
const name = ref('')
const redirectURIs = ref<string[]>([])
const password = ref('')
const creating = ref(false)
const createError = ref('')
const created = ref<Created | null>(null)

const createdFields = computed(() => {
  const it = created.value
  if (!it) return []
  if (!it.access_token) {
    return [
      { label: t('mcp_server_url'), text: serverURL },
      { label: t('client_id'), text: it.client_id },
      { label: t('client_secret'), text: it.client_secret || '' },
    ]
  }
  return [
    { label: t('mcp_access_token'), text: it.access_token },
    { label: t('mcp_command_claude_code'), text: `claude mcp add --transport http cqa ${serverURL} --header "Authorization: Bearer ${it.access_token}"` },
    { label: t('mcp_command_codex'), text: `[mcp_servers.cqa]\nurl = "${serverURL}"\nhttp_headers = { Authorization = "Bearer ${it.access_token}" }` },
  ]
})

onMounted(loadClients)

function statusOf(client: Client) {
  if (client.kind === 'oauth') return t(client.connected ? 'mcp_connected' : 'mcp_waiting')
  if (!client.connected || !client.expires_at) return t('mcp_expired')
  return t('mcp_valid_until', { date: new Date(client.expires_at).toLocaleDateString('vi-VN') })
}

async function loadClients() {
  try {
    const { data } = await api.get('/mcp/clients')
    clients.value = data || []
    loaded.value = true
    error.value = ''
  } catch {
    error.value = t('mcp_load_error')
  }
}

function openDialog() {
  kind.value = 'oauth'
  name.value = ''
  redirectURIs.value = [...knownApps]
  password.value = ''
  createError.value = ''
  created.value = null
  dialog.value = true
}

const createErrors: Record<string, string> = {
  wrong_current_password: 'wrong_password',
  account_locked: 'mcp_locked',
  invalid_redirect_uri: 'mcp_invalid_redirect_uri',
  permission_denied: 'mcp_no_permission',
}

async function createClient() {
  creating.value = true
  createError.value = ''
  try {
    const { data } = await api.post('/mcp/clients', {
      name: name.value.trim(),
      kind: kind.value,
      ...(kind.value === 'oauth' ? { redirect_uris: redirectURIs.value } : { current_password: password.value }),
    })
    created.value = data
    password.value = ''
    await loadClients()
  } catch (err: any) {
    createError.value = t(createErrors[err.response?.data?.error] || 'mcp_create_error')
  } finally {
    creating.value = false
  }
}

async function revokeClient(id: string) {
  if (!confirm(t('mcp_revoke_confirm'))) return
  try {
    await api.delete(`/mcp/clients/${id}`)
    await loadClients()
  } catch {
    error.value = t('mcp_revoke_error')
  }
}
</script>

<style scoped>
.created :deep(.copy-text) { display: flex; justify-content: space-between; width: 100%; }
.created :deep(.copy-text code) { white-space: pre-wrap; }
</style>
