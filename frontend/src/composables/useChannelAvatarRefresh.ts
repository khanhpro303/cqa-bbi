import { onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import api from '../api'

export const channelAvatarRefreshIntervalMs = 60_000

type AvatarRefreshSource = 'channels' | 'ai-teams'
type AvatarChannel = { id?: string; channel_type?: string; avatar_url?: string }
type AvatarTeam = { channels?: AvatarChannel[] }

function channelsFromResponse(source: AvatarRefreshSource, data: unknown): AvatarChannel[] {
  if (source === 'channels') return Array.isArray(data) ? data : []
  const teams = (data as { teams?: AvatarTeam[] } | null)?.teams
  return Array.isArray(teams) ? teams.flatMap(team => team.channels || []) : []
}

export function useChannelAvatarRefresh(
  tenantId: Ref<string>,
  enabled: Ref<boolean>,
  source: AvatarRefreshSource = 'channels',
) {
  const refreshedAvatarUrls = ref<Record<string, string>>({})
  let mounted = false
  let refreshTimer: number | null = null
  let refreshRunning = false
  let refreshRequest = 0

  function clearRefreshTimer() {
    if (refreshTimer === null) return
    window.clearInterval(refreshTimer)
    refreshTimer = null
  }

  async function refresh() {
    const tenant = tenantId.value
    if (!mounted || !tenant || !enabled.value || document.hidden || refreshRunning) return
    const request = ++refreshRequest
    refreshRunning = true
    try {
      const endpoint = source === 'channels'
        ? `/tenants/${tenant}/channels`
        : `/tenants/${tenant}/ai-teams`
      const { data } = await api.get(endpoint)
      if (!mounted || !enabled.value || request !== refreshRequest || tenant !== tenantId.value) return
      const nextAvatarUrls = { ...refreshedAvatarUrls.value }
      let changed = false
      for (const channel of channelsFromResponse(source, data)) {
        if (!channel.id || channel.channel_type !== 'personal_zalo_import' ||
            !Object.prototype.hasOwnProperty.call(channel, 'avatar_url')) continue
        const avatarUrl = typeof channel.avatar_url === 'string'
          ? channel.avatar_url.trim()
          : ''
        if (nextAvatarUrls[channel.id] === avatarUrl) continue
        nextAvatarUrls[channel.id] = avatarUrl
        changed = true
      }
      if (changed) refreshedAvatarUrls.value = nextAvatarUrls
    } catch {
      // Avatar refresh is best-effort and should not interrupt the active page.
    } finally {
      refreshRunning = false
    }
  }

  function restart(runNow = false) {
    clearRefreshTimer()
    if (!mounted || !tenantId.value || !enabled.value || document.hidden) return
    if (runNow) void refresh()
    refreshTimer = window.setInterval(refresh, channelAvatarRefreshIntervalMs)
  }

  function handleVisibilityChange() {
    restart(!document.hidden)
  }

  watch(tenantId, () => {
    refreshedAvatarUrls.value = {}
    refreshRequest++
    restart()
  })
  watch(enabled, value => {
    if (!value) refreshRequest++
    restart()
  })

  onMounted(() => {
    mounted = true
    document.addEventListener('visibilitychange', handleVisibilityChange)
    restart()
  })

  onUnmounted(() => {
    mounted = false
    refreshRequest++
    clearRefreshTimer()
    document.removeEventListener('visibilitychange', handleVisibilityChange)
  })

  function channelAvatarUrl(channelId: string, fallback = ''): string {
    return refreshedAvatarUrls.value[channelId] ?? fallback
  }

  return channelAvatarUrl
}
