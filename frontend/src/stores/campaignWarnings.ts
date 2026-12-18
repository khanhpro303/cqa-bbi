import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import api from '../api'
import { useChannelStore } from './channels'
import type { Campaign } from '../components/crm-campaigns/types'

// A campaign that targets a Zalo channel which is currently deactivated
// (is_active=false). Such campaigns cannot run — the webhook/automation is off —
// so the app surfaces a global warning bell.
export interface CampaignWarning {
  campaignId: string
  campaignName: string
  channelId: string
  channelName: string
  channelType: string
}

export const useCampaignWarningsStore = defineStore('campaignWarnings', () => {
  const warnings = ref<CampaignWarning[]>([])
  const currentTenantId = ref<string>('')
  const count = computed(() => warnings.value.length)

  async function fetchWarnings(tenantId: string): Promise<void> {
    if (currentTenantId.value !== tenantId) warnings.value = []
    currentTenantId.value = tenantId
    if (!tenantId) return
    const channelStore = useChannelStore()
    try {
      const [campaignsRes] = await Promise.all([
        api.get<Campaign[]>(`/tenants/${tenantId}/crm/campaigns`),
        channelStore.fetchChannels(tenantId),
      ])
      const inactive = new Map(
        channelStore.channels
          .filter((ch) => ['zalo_oa', 'personal_zalo_import'].includes(ch.channel_type) && !ch.is_active)
          .map((ch) => [ch.id, ch] as const),
      )
      if (currentTenantId.value !== tenantId) return
      const campaigns = campaignsRes.data ?? []
      warnings.value = campaigns
        .filter((c) => c.status === 'active' && inactive.has(c.channelId))
        .map((c) => ({
          campaignId: c.id,
          campaignName: c.name,
          channelId: c.channelId,
          channelName: inactive.get(c.channelId)!.name,
          channelType: inactive.get(c.channelId)!.channel_type,
        }))
    } catch {
      if (currentTenantId.value === tenantId) warnings.value = []
    }
  }

  async function refresh(): Promise<void> {
    if (currentTenantId.value) await fetchWarnings(currentTenantId.value)
  }

  return { warnings, count, fetchWarnings, refresh }
})
