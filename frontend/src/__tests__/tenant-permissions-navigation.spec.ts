// @vitest-environment happy-dom
import { expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import router, { clearTenantCache } from '../router'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
// Exercise the real route guards without compiling every lazy page in this suite.
vi.mock('../views/Dashboard.vue', () => ({ default: {} }))
vi.mock('../views/Settings.vue', () => ({ default: {} }))
vi.mock('../views/ChatMemory.vue', () => ({ default: {} }))
vi.mock('../views/ServiceQuality.vue', () => ({ default: {} }))
vi.mock('../views/Messages.vue', () => ({ default: {} }))
vi.mock('../views/Dropship.vue', () => ({ default: {} }))
vi.mock('../views/AIAgents.vue', () => ({ default: {} }))
vi.mock('../views/AIEngines.vue', () => ({ default: {} }))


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

it('opens the link that confirms a Zalo account to a member who may only train the second brain', async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  const id = '0a8b810e-1111-4222-8333-444455556666'
  api.get.mockImplementation(async (path: string) => {
    if (path === '/tenants') return { data: [{ id, path: 'bbi' }] }
    if (path === `/tenants/${id}/me`) return { data: { role: 'member', permissions: '{"second_brain":"rw"}' } }
    return { data: { id, path: 'bbi' } }
  })

  try {
    await router.push('/bbi?confirm_zalo=chat-1')
    expect(router.currentRoute.value.name).toBe('dashboard')
    expect(router.currentRoute.value.params.tenantId).toBe(id)
    expect(router.currentRoute.value.query).toEqual({ confirm_zalo: 'chat-1' })
    // The page of the assistants, where their own link leads, is shut to them.
    await router.push('/bbi/my-assistants?zalo=chat-1')
    expect(router.currentRoute.value.name).toBe('dashboard')
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})

it('opens dropship with its own right, which Orders does not give', async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  api.get.mockImplementation(async (path: string) => {
    if (path === '/tenants/tenant-new/me') return { data: { role: 'member', permissions: '{"dropship":"r"}' } }
    if (path === '/tenants/tenant-orders-only/me') return { data: { role: 'member', permissions: '{"orders":"rw"}' } }
    return { data: {} }
  })

  try {
    await router.push('/tenant-new/dropship')
    expect(router.currentRoute.value.name).toBe('dropship')
    await router.push('/tenant-orders-only/dropship')
    expect(router.currentRoute.value.path).toBe('/tenant-orders-only')
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})

it('requires separate AI grants for Admin and keeps Sales Missions reachable', async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  api.get.mockImplementation(async (path: string) => {
    if (path === '/tenants/tenant-ai-plain/me') return { data: { role: 'admin', permissions: '{}' } }
    if (path === '/tenants/tenant-ai-engines/me') return { data: { role: 'admin', permissions: '{"ai_engines":"r"}' } }
    if (path === '/tenants/tenant-sales-team-reader/me') {
      return { data: { role: 'member', permissions: '{"sales_agent_management":"r","sales_missions":"rw"}' } }
    }
    if (path === '/tenants/tenant-ai-config/me') return { data: { role: 'member', permissions: '{"ai_configuration":"rw"}' } }
    return { data: {} }
  })

  try {
    await router.push('/tenant-ai-plain/ai-engines')
    expect(router.currentRoute.value.path).toBe('/tenant-ai-plain')
    await router.push('/tenant-ai-plain/ai-agents')
    expect(router.currentRoute.value.path).toBe('/tenant-ai-plain')
    await router.push('/tenant-ai-plain/ai-agents?tab=missions')
    expect(router.currentRoute.value.name).toBe('sales-missions')
    await router.push('/tenant-ai-plain/ai-agents?tab=sales-test')
    expect(router.currentRoute.value.name).toBe('sales-missions')
    await router.push('/tenant-sales-team-reader/ai-agents?tab=sales-test')
    expect(router.currentRoute.value.name).toBe('ai-agents')
    expect(router.currentRoute.value.query.tab).toBe('sales-test')
    await router.push('/tenant-ai-engines/ai-engines')
    expect(router.currentRoute.value.name).toBe('ai-engines')
    expect(useAuthStore().canEdit('ai_engines')).toBe(false)
    expect(useAuthStore().canView('ai_configuration')).toBe(false)
    await router.push('/tenant-ai-config/settings?tab=ai')
    expect(router.currentRoute.value.name).toBe('settings')
    expect(useAuthStore().canEdit('ai_configuration')).toBe(true)
    expect(useAuthStore().canView('settings')).toBe(false)
  } finally {
    vi.unstubAllGlobals()
    clearTenantCache()
  }
})
