import { useChannelStore } from '../stores/channels'
import { normalizeChannelType } from '../utils/channel'

/** What a screen already knows about a channel; the rest is looked up by id. */
export interface ChannelRef {
  id?: string | null
  name?: string | null
  type?: string | null
  avatarUrl?: string | null
}

export interface ChannelIdentity {
  id: string
  name: string
  type: string
  avatarUrl: string
}

// Many endpoints return only a channel id and name. The app layout keeps the
// channel list loaded, so any screen can still show the right photo and logo.
export function useChannelDirectory() {
  const store = useChannelStore()

  function describeChannel(ref: ChannelRef): ChannelIdentity {
    const known = ref.id ? store.channels.find(channel => channel.id === ref.id) : undefined
    return {
      id: ref.id || '',
      name: ref.name || known?.name || '',
      type: normalizeChannelType(known?.channel_type || ref.type),
      avatarUrl: ref.avatarUrl || known?.avatar_url || '',
    }
  }

  return { describeChannel }
}
