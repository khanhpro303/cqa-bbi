// A personal Zalo group can hold several of the workspace's accounts. One is
// in charge and serves the group, the others stay silent in it.

export interface GroupBot {
  channel_id: string
  channel_name: string
  // The number this account knows the group by: Zalo gives each account its own.
  zalo_group_id: string
  mode: 'chatbot' | 'internbot' | 'off'
  status: 'ready' | 'needs_approval' | 'left' | 'unverified'
  can_serve: boolean
}

// A Zalo group without a CRM group yet, listed once however many accounts are in it.
export interface UnlinkedGroup {
  key: string
  name: string
  bots: GroupBot[]
}

// What the page knows about a CRM group: the accounts in its Zalo group, and
// other CRM groups for that same Zalo group.
export interface GroupBots {
  bots: GroupBot[]
  duplicates: { id: string; name: string; channel_id: string }[]
}

// The bot to start with. Staff choose when several could serve the group.
export function onlyBot(bots: GroupBot[]): string {
  const able = bots.filter(bot => bot.can_serve)
  return able.length === 1 ? able[0]!.channel_id : ''
}

export function botNames(bots: GroupBot[]): string {
  return bots.map(bot => bot.channel_name).join(', ')
}

// The accounts that are in the group beside the one in charge.
export function silentBots(bots: GroupBot[], inCharge: string): GroupBot[] {
  return bots.filter(bot => bot.channel_id !== inCharge && bot.status !== 'left')
}
