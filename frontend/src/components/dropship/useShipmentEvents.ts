import { ref, watch } from 'vue'
import api from '../../api'
import type { Shipment, ShipmentEvent } from './shipping'

// A shipment's timeline, newest first. It reloads when another shipment
// opens or when a live update moved this one, and ignores answers that
// arrive after a newer request.
export function useShipmentEvents(baseUrl: () => string, shipment: () => Shipment | null | undefined) {
  const events = ref<ShipmentEvent[]>([])
  const loading = ref(false)
  const failed = ref(false)
  const loaded = ref(false)
  let request = 0

  async function load() {
    const id = shipment()?.id
    if (!id) return
    const current = ++request
    loading.value = true
    failed.value = false
    try {
      const { data } = await api.get(`${baseUrl()}/shipments/${id}/events`)
      if (current === request) events.value = Array.isArray(data?.events) ? data.events : []
    } catch {
      if (current === request) failed.value = true
    } finally {
      if (current === request) {
        loading.value = false
        loaded.value = true
      }
    }
  }

  watch(() => [shipment()?.id, shipment()?.status_at, shipment()?.carrier_status], ([id], previous) => {
    if (!previous || previous[0] !== id) {
      events.value = []
      loaded.value = false
    }
    void load()
  }, { immediate: true })

  return { events, loading, failed, loaded, load }
}
