import { ref, shallowRef, watch } from 'vue'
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

// The timelines of several shipments, by id, for a map that places a return
// or an incident where it stopped. Each loads once per status (status time
// and carrier status); a failed one waits for the next status. At most
// `limit` are asked for at a time.
export function useShipmentTimelines(baseUrl: () => string, shipments: () => Shipment[], limit = 12) {
  const timelines = shallowRef<Record<string, ShipmentEvent[]>>({})
  const asked = new Map<string, string>()
  const statusKey = (shipment: Shipment) => `${baseUrl()}|${shipment.status_at ?? ''}|${shipment.carrier_status}`

  watch(() => shipments().slice(0, limit).map(shipment => `${shipment.id}|${statusKey(shipment)}`).join(','), () => {
    const wanted = shipments().slice(0, limit)
    const ids = new Set(wanted.map(shipment => shipment.id))
    for (const id of asked.keys()) if (!ids.has(id)) asked.delete(id)
    if (Object.keys(timelines.value).some(id => !ids.has(id))) {
      timelines.value = Object.fromEntries(Object.entries(timelines.value).filter(([id]) => ids.has(id)))
    }
    for (const shipment of wanted) {
      const key = statusKey(shipment)
      if (asked.get(shipment.id) === key) continue
      asked.set(shipment.id, key)
      void api.get(`${baseUrl()}/shipments/${shipment.id}/events`).then(({ data }) => {
        if (asked.get(shipment.id) !== key) return
        timelines.value = { ...timelines.value, [shipment.id]: Array.isArray(data?.events) ? data.events : [] }
      }, () => undefined)
    }
  }, { immediate: true })

  return timelines
}
