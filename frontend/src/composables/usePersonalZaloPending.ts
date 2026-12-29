import { computed, onMounted, onUnmounted, ref } from 'vue'
import api from '../api'
import { useTenantEventRefresh } from './useTenantEvents'

interface PendingChannel {
  channel_id: string
  name: string
  count: number
}

/** Personal Zalo contacts and groups waiting for approval, by channel. Owner and admin only. */
export function usePersonalZaloPending(tenantId: () => string) {
  const channels = ref<PendingChannel[]>([])
  const count = computed(() => channels.value.reduce((total, channel) => total + channel.count, 0))
  let request: AbortController | undefined

  async function refreshPending() {
    request?.abort()
    const attempt = new AbortController()
    request = attempt
    try {
      const { data } = await api.get<{ channels: PendingChannel[] }>(
        `/tenants/${tenantId()}/personal-zalo/approvals/pending`,
        { signal: attempt.signal },
      )
      if (!attempt.signal.aborted) channels.value = data.channels
    } catch (err) {
      const status = (err as { response?: { status?: number } }).response?.status
      if (!attempt.signal.aborted && (status === 401 || status === 403 || status === 404)) {
        channels.value = []
      }
    }
  }

  onMounted(refreshPending)
  useTenantEventRefresh(tenantId, 'personal_zalo_approvals_updated', refreshPending)
  onUnmounted(() => request?.abort())
  return { channels, count }
}
