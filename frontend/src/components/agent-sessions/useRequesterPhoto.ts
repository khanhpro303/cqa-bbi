import { computed, ref, watch } from 'vue'
import api from '../../api'
import type { AgentSession } from './types'

/** Someone without a photo is asked about again after this long: the server keeps the answers. */
const ASK_AGAIN = 10 * 60 * 1000

/**
 * The photo of who asked for the open run. A CQA user's comes with the run; one
 * from Zalo is asked for after, so the run never waits for it. It stays while
 * the run refreshes. Without one, they keep their initials.
 */
export function useRequesterPhoto(tenantId: () => string, session: () => AgentSession | undefined) {
  const photos = ref<Record<string, string>>({})
  const asked = new Map<string, number>()
  /** The person on their channel: their other runs show the same photo. */
  const person = computed(() => {
    const { requester, channel } = session() ?? {}
    if (!requester?.id || !channel?.id || requester.kind === 'user') return ''
    return `${channel.id}|${requester.id}`
  })

  watch(tenantId, () => { asked.clear(); photos.value = {} })
  watch([tenantId, person, () => session()?.id], async () => {
    const tenant = tenantId(), key = person.value, id = session()?.id, now = Date.now()
    if (!key || !id || photos.value[key] || now - (asked.get(key) ?? 0) < ASK_AGAIN) return
    asked.set(key, now)
    try {
      const { data } = await api.get<{ avatar?: string }>(`/tenants/${tenant}/agent-sessions/${encodeURIComponent(id)}/requester-photo`)
      if (tenant === tenantId() && data?.avatar) photos.value = { ...photos.value, [key]: data.avatar }
    } catch {
      asked.delete(key) // asked again when a run of theirs is next opened
    }
  }, { immediate: true })

  return computed(() => photos.value[person.value] || '')
}
