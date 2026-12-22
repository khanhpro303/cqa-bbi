// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import router, { clearTenantCache } from '../router'
import { rememberTenantPaths } from '../router/tenant-paths'
import { internalWorkReturnTarget } from '../utils/internal-work-return'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('../views/Tenants.vue', () => ({ default: {} }))
vi.mock('../views/Dashboard.vue', () => ({ default: {} }))
vi.mock('../views/Dropship.vue', () => ({ default: {} }))
vi.mock('../views/NotFound.vue', () => ({ default: {} }))

const bbi = { id: '0a8b810e-331e-11f1-a848-0242c0a87002', path: 'bbi' }
// The backend keeps the ID as the address when the slug is taken by a page.
const reserved = { id: '30753255-b6b4-4f67-a682-9bf944a0ea3e', path: '30753255-b6b4-4f67-a682-9bf944a0ea3e' }
const browserPath = () => window.location.pathname + window.location.search + window.location.hash

beforeEach(async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  api.get.mockReset().mockImplementation(async (path: string) => {
    if (path === '/tenants') return { data: [bbi, reserved] }
    if (path.endsWith('/me')) return { data: { role: 'owner', permissions: '{}' } }
    const tenant = [bbi, reserved].find(t => path === `/tenants/${t.id}`)
    if (!tenant && path.startsWith('/tenants/')) throw new Error('403')
    return { data: tenant || {} }
  })
  await router.push('/')
})
afterEach(() => {
  vi.unstubAllGlobals()
  clearTenantCache()
})

it('turns an address with the company ID into the short one, keeping query and hash', async () => {
  await router.push(`/${bbi.id}/dropship?tab=create#draft=x`)
  expect(browserPath()).toBe('/bbi/dropship?tab=create#draft=x')
  expect(router.currentRoute.value.params.tenantId).toBe(bbi.id)
  expect(router.resolve(`/${bbi.id}/crm`).href).toBe('/bbi/crm')
})

it('opens a short address and still gives pages the company ID', async () => {
  await router.push('/bbi/dropship?tab=create#draft=x')
  expect(browserPath()).toBe('/bbi/dropship?tab=create#draft=x')
  expect(router.currentRoute.value.name).toBe('dropship')
  expect(router.currentRoute.value.params.tenantId).toBe(bbi.id)
  expect(api.get).not.toHaveBeenCalledWith('/tenants/bbi')
})

it('goes back to a short address', async () => {
  await router.push(`/${bbi.id}/dropship`)
  await router.push(`/${bbi.id}`)
  expect(browserPath()).toBe('/bbi')
  const returned = new Promise<void>(resolve => {
    const stop = router.afterEach(() => { stop(); resolve() })
  })
  router.back()
  await returned
  expect(browserPath()).toBe('/bbi/dropship')
  expect(router.currentRoute.value.params.tenantId).toBe(bbi.id)
})

it('keeps the ID for a company whose slug is taken by a page', async () => {
  await router.push(`/${reserved.id}/dropship`)
  expect(browserPath()).toBe(`/${reserved.id}/dropship`)
})

it('shows not found for a company this person does not belong to', async () => {
  await router.push('/other-company/dropship')
  expect(router.currentRoute.value.name).toBe('not-found')
})

it('forgets the names on sign-out', () => {
  rememberTenantPaths([bbi])
  expect(router.resolve(`/${bbi.id}`).href).toBe('/bbi')
  clearTenantCache()
  expect(router.resolve(`/${bbi.id}`).href).toBe(`/${bbi.id}`)
})

it('returns to a short internal-work link after sign-in', () => {
  const link = '/bbi/chat-memory?tab=internal-work&case=1dd97edf-faba-4de2-bf51-9d2673d68602'
  expect(internalWorkReturnTarget(link)).toBe(link)
})
