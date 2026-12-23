import type { StatusTile } from '../StatusTiles.vue'
import type { Campaign, CampaignStatus } from './types'

/** The states of a campaign, in the order people ask for them. */
export const campaignStatuses: readonly { value: CampaignStatus; icon: string; tone?: StatusTile['tone'] }[] = [
  { value: 'active', icon: 'mdi-play-circle-outline', tone: 'success' },
  { value: 'paused', icon: 'mdi-pause-circle-outline', tone: 'warning' },
  { value: 'draft', icon: 'mdi-file-edit-outline' },
  { value: 'done', icon: 'mdi-check-circle-outline', tone: 'info' },
]

export type CampaignKind = 'broadcast' | 'offer' | 'debt' | 'follow_up'
const kindIcons: Record<CampaignKind, string> = {
  broadcast: 'mdi-bullhorn-outline',
  offer: 'mdi-tag-outline',
  debt: 'mdi-cash-clock',
  follow_up: 'mdi-truck-check-outline',
}
/** What a campaign sends, with its icon. The words are `campaign_kind_<kind>`. */
export function campaignKind(campaign: Pick<Campaign, 'offer' | 'debt' | 'followUp'>): { kind: CampaignKind; icon: string } {
  const kind = campaign.offer ? 'offer' : campaign.debt ? 'debt' : campaign.followUp ? 'follow_up' : 'broadcast'
  return { kind, icon: kindIcons[kind] }
}

export function formatRunTime(iso?: string): string {
  if (!iso) return '—'
  const date = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(date.getDate())}/${pad(date.getMonth() + 1)} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}
