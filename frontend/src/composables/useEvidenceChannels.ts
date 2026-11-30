import { computed, type Ref } from 'vue'
import { useAuthStore } from '../stores/auth'
import { useChannelStore, type Channel } from '../stores/channels'
import { useChannelAvatarRefresh } from './useChannelAvatarRefresh'

export interface EvidenceChannelProps {
  channelType: string
  channelId: string
  channelAvatarUrl: string
  channelName: string
}

// Looks up a channel's type, name and avatar so evidence can be drawn as a
// chat with the page/OA avatar on the agent side.
export function useEvidenceChannels(tenantId: Ref<string>) {
  const channelStore = useChannelStore()
  const authStore = useAuthStore()
  const refreshChannelAvatars = computed(() =>
    authStore.canView('channels') &&
    channelStore.channels.some(channel => channel.channel_type === 'personal_zalo_import'),
  )
  const channelAvatarUrl = useChannelAvatarRefresh(tenantId, refreshChannelAvatars)

  const byId = computed(() => {
    const map: Record<string, Channel> = {}
    for (const channel of channelStore.channels) {
      if (!channel.tenant_id || channel.tenant_id === tenantId.value) map[channel.id] = channel
    }
    return map
  })

  async function ensureEvidenceChannels() {
    if (!tenantId.value || !authStore.canView('channels')) return
    if (channelStore.channels.some(channel => channel.tenant_id === tenantId.value)) return
    try {
      await channelStore.fetchChannels(tenantId.value)
    } catch {
      // Avatars are decoration; evidence still renders with channel icons.
    }
  }

  function evidenceChannel(channelId?: string, fallback: Partial<EvidenceChannelProps> = {}): EvidenceChannelProps {
    const channel = channelId ? byId.value[channelId] : undefined
    return {
      channelType: channel?.channel_type || fallback.channelType || '',
      channelId: channelId || '',
      channelAvatarUrl: channelAvatarUrl(channelId || '', channel?.avatar_url || fallback.channelAvatarUrl || ''),
      channelName: channel?.name || fallback.channelName || '',
    }
  }

  return { ensureEvidenceChannels, evidenceChannel }
}
