import { ref, watch, type Ref } from 'vue'
import api from '../api'
import type { UnlinkedGroup } from '../components/crm/groupBots'

// The personal Zalo groups that have no CRM group yet, searched on the server.
// An empty tenant pauses the list; a new revision reads it again.
export function useUnlinkedGroups(tenant: () => string, search: () => string | undefined, revision: Ref<number>) {
  const groups = ref<UnlinkedGroup[]>([])
  const loading = ref(false)
  const failed = ref(false)
  let shownTenant = ''

  watch([tenant, search, revision], ([tenantId, text], _, onCleanup) => {
    loading.value = !!tenantId
    if (!tenantId) return
    if (tenantId !== shownTenant) groups.value = []
    shownTenant = tenantId
    failed.value = false
    const query = text?.trim()
    const controller = new AbortController()
    const timer = setTimeout(async () => {
      try {
        const { data } = await api.get<UnlinkedGroup[]>(`/tenants/${tenantId}/crm/groups/personal-zalo-unlinked`, {
          params: { search: query || undefined },
          signal: controller.signal,
        })
        if (!controller.signal.aborted) groups.value = data
      } catch {
        if (!controller.signal.aborted) failed.value = true
      } finally {
        if (!controller.signal.aborted) loading.value = false
      }
    }, query ? 250 : 0)
    onCleanup(() => {
      clearTimeout(timer)
      controller.abort()
    })
  }, { immediate: true })

  return { groups, loading, failed }
}
