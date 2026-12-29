import { ref, watch } from 'vue'
import api from '../../api'

const BATCH = 100
/** A conversation is asked about again after this long: the server keeps the answers. */
const ASK_AGAIN = 10 * 60 * 1000

/**
 * The photos of who the conversations are with (the customer, or the group),
 * asked for after the list has come, so the list never waits for Zalo or Meta.
 * Without one, a row keeps its initials.
 */
export function useConversationPhotos(tenantId: () => string, ids: () => string[]) {
  const photos = ref<Record<string, string>>({})
  const asked = new Map<string, number>()

  watch(tenantId, () => { asked.clear(); photos.value = {} })
  watch(() => [tenantId(), ids().join(',')], async () => {
    const tenant = tenantId(), now = Date.now()
    const wanted = ids().filter(id => now - (asked.get(id) ?? 0) >= ASK_AGAIN)
    for (const id of wanted) asked.set(id, now)
    for (let at = 0; at < wanted.length; at += BATCH) {
      const batch = wanted.slice(at, at + BATCH)
      try {
        const { data } = await api.get(`/tenants/${tenant}/conversations/avatars`, { params: { ids: batch.join(',') } })
        if (tenant === tenantId()) photos.value = { ...photos.value, ...data?.data }
      } catch {
        // Asked again when the list next changes.
        for (const id of batch) asked.delete(id)
      }
    }
  }, { immediate: true })

  return (id: string): string => photos.value[id] ?? ''
}
