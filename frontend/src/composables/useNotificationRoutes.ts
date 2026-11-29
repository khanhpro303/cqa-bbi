import { computed, ref, toValue, watch, type MaybeRef } from 'vue'
import api from '../api'

export type NotificationRouteProvider = 'smtp' | 'resend' | 'telegram'

export interface NotificationRouteOption {
  id: string
  name: string
  provider: NotificationRouteProvider
  enabled: boolean
  configured: boolean
}

export const notificationProviderLabels = { smtp: 'SMTP', resend: 'Resend', telegram: 'Telegram' }

export interface NotificationRouteSelectItem {
  title: string
  value: string
  provider?: NotificationRouteProvider | 'zalo'
  props: { disabled: boolean }
}

export function routeOptions(routes: NotificationRouteOption[], selected?: string): NotificationRouteSelectItem[] {
  const items: NotificationRouteSelectItem[] = routes.map(route => ({
    title: `${route.name} · ${notificationProviderLabels[route.provider]}` +
      (!route.configured ? ' · Chưa cấu hình' : !route.enabled ? ' · Đang tắt' : ''),
    value: route.id,
    provider: route.provider,
    props: { disabled: !route.enabled || !route.configured },
  }))
  if (selected && !items.some(item => item.value === selected)) {
    items.push({ title: 'Đường gửi đã lưu · Chưa tải được cấu hình', value: selected, props: { disabled: true } })
  }
  return items
}

export function useNotificationRoutes(tenantId: MaybeRef<string>) {
  const routes = ref<NotificationRouteOption[]>([])
  const loading = ref(true)
  const loadError = ref(false)

  const availableRoutes = computed(() => routes.value.filter(route => route.enabled && route.configured))
  const unavailableRoutes = computed(() => routes.value.filter(route => !route.enabled || !route.configured))
  const providerStatuses = computed(() => (Object.keys(notificationProviderLabels) as NotificationRouteProvider[]).map(provider => {
    const configured = routes.value.filter(route => route.provider === provider && route.configured)
    return {
      key: provider,
      provider: notificationProviderLabels[provider],
      status: configured.some(route => route.enabled) ? 'Đang bật' : configured.length ? 'Đang tắt' : 'Chưa cấu hình',
    }
  }))

  let requestID = 0

  async function loadRoutes() {
    const id = ++requestID
    loading.value = true
    loadError.value = false
    try {
      const { data } = await api.get(`/tenants/${toValue(tenantId)}/notification-routes/options`)
      if (id !== requestID) return
      routes.value = Array.isArray(data?.routes) ? data.routes : []
    } catch {
      if (id !== requestID) return
      routes.value = []
      loadError.value = true
    } finally {
      if (id === requestID) loading.value = false
    }
  }

  watch(() => toValue(tenantId), () => {
    routes.value = []
    void loadRoutes()
  }, { immediate: true })

  return { routes, availableRoutes, unavailableRoutes, providerStatuses, loading, loadError, loadRoutes }
}
