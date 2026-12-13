// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import router, { clearTenantCache } from '../router'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

it('keeps active permissions when a canceled tenant navigation finishes later', async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  const auth = useAuthStore()
  let finishB!: (value: { data: { role: string; permissions: string } }) => void
  let startB!: () => void
  const whenBStarts = new Promise<void>(resolve => { startB = resolve })
  api.get.mockImplementation(async (path: string) => {
    if (path === '/tenants/tenant-a/me') {
      return { data: { role: 'member', permissions: '{"settings":"r"}' } }
    }
    if (path === '/tenants/tenant-b/me') {
      startB()
      return new Promise(resolve => { finishB = resolve })
    }
    return { data: {} }
  })

  try {
    await router.push('/tenant-a')
    expect(auth.tenantPerms.role).toBe('member')
    const canceled = router.push('/tenant-b')
    await whenBStarts
    await router.push('/tenant-a/settings')
    finishB({ data: { role: 'owner', permissions: '{}' } })
    await canceled
    expect(router.currentRoute.value.path).toBe('/tenant-a/settings')
    expect(auth.tenantPerms.role).toBe('member')
    expect(auth.canEdit('settings')).toBe(false)
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})

it('allows a tenant member without messages or cases permission to open internal work', async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  api.get.mockImplementation(async (path: string) => {
    if (path === '/tenants/tenant-internal/me') {
      return { data: { role: 'member', permissions: '{}' } }
    }
    return { data: {} }
  })

  try {
    await router.push('/tenant-internal/chat-memory?tab=internal-work')
    expect(router.currentRoute.value.name).toBe('chat-memory')
    expect(router.currentRoute.value.query.tab).toBe('internal-work')
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})

it.each([
  { allowed: 'service-quality', denied: 'messages', permissions: { service_quality: 'r', messages: '' } },
  { allowed: 'messages', denied: 'service-quality', permissions: { service_quality: '', messages: 'r' } },
])('allows $allowed independently of $denied', async ({ allowed, denied, permissions }) => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  const tenant = `/tenant-${allowed}`
  api.get.mockImplementation(async (path: string) => path === `/tenants${tenant}/me`
    ? { data: { role: 'member', permissions: JSON.stringify(permissions) } }
    : { data: {} })

  try {
    await router.push(`${tenant}/${allowed}`)
    expect(router.currentRoute.value.name).toBe(allowed)
    await router.push(`${tenant}/${denied}`)
    expect(router.currentRoute.value.path).toBe(tenant)
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})

it('requires server-enabled dropship and orders access through the existing tenant permissions response', async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  api.get.mockImplementation(async (path: string) => {
    if (path === '/tenants/tenant-off/me') return { data: { role: 'owner', permissions: '{}' } }
    if (path === '/tenants/tenant-on/me') {
      return { data: { role: 'member', permissions: '{"orders":"r"}', dropship_enabled: true } }
    }
    if (path === '/tenants/tenant-no-orders/me') {
      return { data: { role: 'member', permissions: '{}', dropship_enabled: true } }
    }
    return { data: {} }
  })

  try {
    await router.push('/tenant-off/dropship')
    expect(router.currentRoute.value.path).toBe('/tenant-off')
    await router.push('/tenant-on/dropship')
    expect(router.currentRoute.value.name).toBe('dropship')
    await router.push('/tenant-no-orders/dropship')
    expect(router.currentRoute.value.path).toBe('/tenant-no-orders')
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})
