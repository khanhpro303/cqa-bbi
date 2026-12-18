import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import api from '../api'
import { useAuthStore } from './auth'
import { useChannelStore } from './channels'
import type { Campaign } from '../components/crm-campaigns/types'

type CampaignTarget = Pick<Campaign, 'id' | 'name' | 'channelId'>

export const useCampaignWarningsStore = defineStore('campaignWarnings', () => {
  const channelStore = useChannelStore()
  const auth = useAuthStore()
  const canView = computed(() => auth.canView('crm') && auth.canView('channels'))
  const currentTenantId = ref('')
  const targets = ref<CampaignTarget[]>([])
  let request = 0

  const warnings = computed(() => {
    if (!canView.value) return []
    const inactive = new Map(
      channelStore.channels
        .filter(ch => ch.tenant_id === currentTenantId.value && ch.is_active === false
          && (ch.channel_type === 'zalo_oa' || ch.channel_type === 'personal_zalo_import'))
        .map(ch => [ch.id, ch] as const),
    )
    return targets.value.flatMap(c => {
      const channel = inactive.get(c.channelId)
      return channel ? [{
        campaignId: c.id,
        campaignName: c.name,
        channelName: channel.name,
        channelTypeKey: channel.channel_type === 'zalo_oa' ? 'channel_zalo' : 'channel_personal_zalo',
      }] : []
    })
  })
  const count = computed(() => warnings.value.length)

  // A fresh CRM list supersedes any older request started by the layout.
  function setCampaigns(tenantId: string, campaigns: Campaign[]) {
    request++
    currentTenantId.value = tenantId
    targets.value = campaigns
      .filter(c => c.status === 'active')
      .map(({ id, name, channelId }) => ({ id, name, channelId }))
  }

  async function fetchWarnings(tenantId: string): Promise<void> {
    if (!tenantId) return
    if (tenantId !== currentTenantId.value) setCampaigns(tenantId, [])
    const pending = ++request
    try {
      const [campaignsRes] = await Promise.all([
        api.get<Campaign[]>(`/tenants/${tenantId}/crm/campaigns`),
        channelStore.fetchChannels(tenantId),
      ])
      if (pending === request) setCampaigns(tenantId, campaignsRes.data ?? [])
    } catch {
      if (pending === request) targets.value = []
    }
  }

  return { canView, currentTenantId, warnings, count, fetchWarnings, setCampaigns }
})
