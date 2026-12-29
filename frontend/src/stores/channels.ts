import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '../api'

export interface Channel {
  id: string
  tenant_id: string
  channel_type: string
  name: string
  external_id: string
  avatar_url?: string
  is_active: boolean
  supports_auto_reply: boolean
  auto_reply_enabled: boolean
  has_legacy_langflow_override?: boolean
  metadata: string
  last_sync_at: string | null
  last_sync_status: string
  last_sync_error?: string
  conversation_count: number
  import_endpoint?: string
  import_endpoint_internal?: string
  import_secret?: string
  import_secret_masked?: string
  account_owners?: PersonalZaloAccountOwner[]
  /** The account is a staff member's own Zalo: that of `staff_owner` in the list, '' while it has no owner. */
  staff_account?: boolean
  staff_owner?: string
  created_at: string
}

export interface ChannelSyncLog {
  id: string
  created_at: string
  action: string
  detail: string
  error_message: string
}

export interface PersonalZaloAccountOwner {
  account_external_id: string
  user_id: string
  user_name?: string
  user_email?: string
}

export interface PersonalZaloGatewayAccount {
  id: string
  account_external_id?: string
  status: 'connected' | 'disconnected' | 'qr_pending' | 'connecting'
  display_name?: string
  avatar_url?: string
  zalo_uid?: string
  qr_image?: string
  qr_generated_at?: string
  last_error?: string
  last_imported_at?: string
  created_at?: string
  updated_at?: string
}

export interface PersonalZaloGatewayState {
  gateway_configured: boolean
  gateway_reachable: boolean
  account_exists: boolean
  next_action?: string
  message?: string
  account?: PersonalZaloGatewayAccount
}

export interface PersonalZaloGroup {
  id: string
  name: string
}

export interface PersonalZaloGroupsResponse {
  items: PersonalZaloGroup[]
  total: number
  captured_at?: string | null
  status: 'ready' | 'waiting' | 'unavailable'
  supervisor_available?: boolean
}

export type InternbotAudienceStatus = 'ready' | 'chatbot_off' | 'no_agent' | 'no_document_agent' |
  'knowledge_not_configured' | 'flow_not_configured' | 'erp_off'

export interface InternbotAudience {
  status: InternbotAudienceStatus
  tools: string[]
  agents: string[]
}

// What Internbot can look up on a channel with today's settings
// (GET /channels/:id/personal-zalo/internbot-capabilities).
export interface InternbotCapabilities {
  guest: InternbotAudience
  verified: InternbotAudience
  crm_group: InternbotAudience
  /** Write tools Internbot runs without writing: the would-be record goes to the supervisor group. */
  simulated?: string[]
  blocked: { name: string; reason: 'personal_zalo' | 'internbot_escalates' | 'complaints_off' | 'live_customer_only' | 'sales_mission' }[]
}

export const useChannelStore = defineStore('channels', () => {
  const channels = ref<Channel[]>([])
  const accountOwners = ref<PersonalZaloAccountOwner[]>([])
  let channelListRequest = 0
  let pendingList: { tenantId: string; done: Promise<void> } | null = null

  async function loadChannels(tenantId: string) {
    const request = ++channelListRequest
    const { data } = await api.get(`/tenants/${tenantId}/channels`)
    if (request === channelListRequest) channels.value = data
  }

  function fetchChannels(tenantId: string): Promise<void> {
    const done = loadChannels(tenantId).finally(() => {
      if (pendingList?.done === done) pendingList = null
    })
    pendingList = { tenantId, done }
    return done
  }

  /** Loads the list only when this tenant's channels are neither here nor on their way. */
  async function ensureChannels(tenantId: string): Promise<void> {
    if (pendingList?.tenantId === tenantId) return pendingList.done
    if (channels.value.some(channel => channel.tenant_id === tenantId)) {
      // Back on this tenant before another tenant's list arrived: drop that answer.
      if (pendingList) {
        channelListRequest++
        pendingList = null
      }
      return
    }
    return fetchChannels(tenantId)
  }

  async function createChannel(tenantId: string, payload: Record<string, unknown>) {
    const { data } = await api.post(`/tenants/${tenantId}/channels`, payload)
    channels.value.unshift(data)
    return data
  }

  async function updateChannel(tenantId: string, channelId: string, payload: Record<string, unknown>) {
    await api.put(`/tenants/${tenantId}/channels/${channelId}`, payload)
    const listedChannel = channels.value.find((channel) => channel.id === channelId)
    const detailedChannel = currentChannel.value?.id === channelId ? currentChannel.value : null

    for (const channel of new Set([listedChannel, detailedChannel])) {
      if (!channel) continue
      const changes = { ...payload }
      delete changes.page_access_token // written, never shown
      const mergesMetadata = channel.channel_type === 'zalo_oa' || channel.channel_type === 'personal_zalo_import'
      if (mergesMetadata && typeof payload.metadata === 'string' && payload.metadata) {
        try {
          changes.metadata = JSON.stringify({ ...JSON.parse(channel.metadata || '{}'), ...JSON.parse(payload.metadata) })
        } catch {
          delete changes.metadata
        }
      }
      if (payload.is_active === false) changes.auto_reply_enabled = false
      Object.assign(channel, changes)
    }
  }

  async function deleteChannel(tenantId: string, channelId: string) {
    await api.delete(`/tenants/${tenantId}/channels/${channelId}`)
    channels.value = channels.value.filter((c) => c.id !== channelId)
  }

  async function testConnection(tenantId: string, channelId: string) {
    const { data } = await api.post(`/tenants/${tenantId}/channels/${channelId}/test`)
    return data
  }

  async function syncChannel(tenantId: string, channelId: string) {
    const { data } = await api.post(`/tenants/${tenantId}/channels/${channelId}/sync`)
    return data
  }

  const currentChannel = ref<Channel | null>(null)
  let channelRequest = 0

  async function fetchChannel(tenantId: string, channelId: string) {
    const request = ++channelRequest
    const { data } = await api.get<Channel>(`/tenants/${tenantId}/channels/${channelId}`)
    if (request === channelRequest) currentChannel.value = data
    return data
  }

  async function fetchSyncHistory(tenantId: string, channelId: string, page = 1, status = '') {
    const params = { page, per_page: 10, ...(status && { status }) }
    const { data } = await api.get<{ data: ChannelSyncLog[] | null; total: number }>(
      `/tenants/${tenantId}/channels/${channelId}/sync-history`, { params },
    )
    return data
  }

  async function purgeConversations(tenantId: string, channelId: string) {
    const { data } = await api.delete(`/tenants/${tenantId}/channels/${channelId}/conversations`)
    return data
  }

  async function fetchAccountOwners(tenantId: string, channelId: string) {
    const { data } = await api.get(`/tenants/${tenantId}/channels/${channelId}/account-owners`)
    accountOwners.value = data.account_owners || []
    return { owners: accountOwners.value, staff: data.staff_account === true, account: (data.account_external_id || '') as string }
  }

  /** `staff`: the account is its owner's own Zalo, not the company's. */
  async function updateAccountOwners(tenantId: string, channelId: string, owners: PersonalZaloAccountOwner[], staff: boolean) {
    const { data } = await api.put(`/tenants/${tenantId}/channels/${channelId}/account-owners`, { account_owners: owners, staff_account: staff })
    accountOwners.value = data.account_owners || []
    const channel = currentChannel.value
    if (channel?.id === channelId && channel.tenant_id === tenantId) {
      channel.account_owners = accountOwners.value
      channel.staff_account = data.staff_account === true
    }
    return accountOwners.value
  }

  async function fetchPersonalZaloGatewayState(tenantId: string, channelId: string): Promise<PersonalZaloGatewayState> {
    const { data } = await api.get(`/tenants/${tenantId}/channels/${channelId}/personal-zalo-gateway`)
    return data
  }

  async function fetchPersonalZaloGroups(tenantId: string, channelId: string, params: {
    q?: string
    offset?: number
    limit?: number
    group_id?: string
    refresh?: boolean
  }): Promise<PersonalZaloGroupsResponse> {
    const { data } = await api.get<PersonalZaloGroupsResponse>(`/tenants/${tenantId}/channels/${channelId}/personal-zalo/groups`, { params })
    return data
  }

  async function fetchInternbotCapabilities(tenantId: string, channelId: string): Promise<InternbotCapabilities> {
    const { data } = await api.get<InternbotCapabilities>(`/tenants/${tenantId}/channels/${channelId}/personal-zalo/internbot-capabilities`)
    return data
  }

  async function connectPersonalZaloGateway(tenantId: string, channelId: string): Promise<PersonalZaloGatewayState> {
    const { data } = await api.post(`/tenants/${tenantId}/channels/${channelId}/personal-zalo-gateway/connect`)
    return data
  }

  async function reconnectPersonalZaloGateway(tenantId: string, channelId: string): Promise<PersonalZaloGatewayState> {
    const { data } = await api.post(`/tenants/${tenantId}/channels/${channelId}/personal-zalo-gateway/reconnect`)
    return data
  }

  async function syncPersonalZaloGateway(tenantId: string, channelId: string): Promise<PersonalZaloGatewayState> {
    const { data } = await api.post(`/tenants/${tenantId}/channels/${channelId}/personal-zalo-gateway/sync`)
    return data.state || data
  }

  return {
    channels,
    currentChannel,
    accountOwners,
    fetchChannels,
    ensureChannels,
    fetchChannel,
    createChannel,
    updateChannel,
    deleteChannel,
    testConnection,
    syncChannel,
    fetchSyncHistory,
    purgeConversations,
    fetchAccountOwners,
    updateAccountOwners,
    fetchPersonalZaloGatewayState,
    fetchPersonalZaloGroups,
    fetchInternbotCapabilities,
    connectPersonalZaloGateway,
    reconnectPersonalZaloGateway,
    syncPersonalZaloGateway,
  }
})
