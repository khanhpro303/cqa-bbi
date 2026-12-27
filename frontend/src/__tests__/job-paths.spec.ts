// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import router, { clearTenantCache } from '../router'
import { rememberJobPaths } from '../router/job-paths'
import { useJobStore } from '../stores/jobs'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('../views/Tenants.vue', () => ({ default: {} }))
vi.mock('../views/Jobs/JobList.vue', () => ({ default: {} }))
vi.mock('../views/Jobs/JobDetail.vue', () => ({ default: {} }))
vi.mock('../views/Jobs/JobEdit.vue', () => ({ default: {} }))
vi.mock('../views/Jobs/JobCreate.vue', () => ({ default: {} }))
vi.mock('../views/NotFound.vue', () => ({ default: {} }))

const tenant = { id: '0a8b810e-331e-11f1-a848-0242c0a87002', path: 'bbi' }
const job = { id: '979e984c-943f-4107-831e-efe9ee08498f', tenant_id: tenant.id, name: 'Chất lượng CSKH Fanpage Messenger' }
const nameless = { id: '11111111-943f-4107-831e-efe9ee08498f', tenant_id: tenant.id, name: '🔥' }
const address = '/bbi/jobs/chat-luong-cskh-fanpage-messenger-979e984c'
const browserPath = () => window.location.pathname + window.location.search + window.location.hash
let jobs: unknown[]

beforeEach(async () => {
  setActivePinia(createPinia())
  clearTenantCache()
  jobs = [job, nameless]
  vi.stubGlobal('localStorage', { getItem: (key: string) => key === 'cqa_access_token' ? 'local-test-token' : null })
  api.get.mockReset().mockImplementation(async (path: string) => {
    if (path === '/tenants') return { data: [tenant] }
    if (path.endsWith('/me')) return { data: { role: 'owner', permissions: '{}' } }
    if (path === `/tenants/${tenant.id}/jobs`) return { data: jobs }
    const opened = [job, nameless].find(j => path === `/tenants/${tenant.id}/jobs/${j.id}`)
    if (opened) return { data: opened }
    return { data: path === `/tenants/${tenant.id}` ? tenant : {} }
  })
  await router.push('/')
})
afterEach(() => {
  vi.unstubAllGlobals()
  clearTenantCache()
})

it('opens an old link with the job ID and shows the readable address', async () => {
  await router.push(`/${tenant.id}/jobs/${job.id}?tab=history#x`)
  expect(browserPath()).toBe(`${address}?tab=history#x`)
  expect(router.currentRoute.value.params.jobId).toBe(job.id)
  expect(router.resolve(`/${tenant.id}/jobs/${job.id}/edit`).href).toBe(`${address}/edit`)
})

it('opens a readable address and gives the page the job ID', async () => {
  await router.push(`${address}/edit?a=1`)
  expect(router.currentRoute.value.name).toBe('job-edit')
  expect(router.currentRoute.value.params).toEqual({ tenantId: tenant.id, jobId: job.id })
  expect(browserPath()).toBe(`${address}/edit?a=1`)
})

it('still opens the address from before a rename', async () => {
  await router.push('/bbi/jobs/ten-cu-979e984c')
  expect(router.currentRoute.value.params.jobId).toBe(job.id)
  expect(browserPath()).toBe(address)
})

it('uses the new name right after a rename', async () => {
  rememberJobPaths([job])
  api.put.mockResolvedValue({ data: {} })
  await useJobStore().updateJob(tenant.id, job.id, { name: 'Tên mới' })
  await router.push(`/${tenant.id}/jobs/${job.id}`)
  expect(browserPath()).toBe('/bbi/jobs/ten-moi-979e984c')
})

it('leaves the other job pages alone', async () => {
  await router.push('/bbi/jobs/create')
  expect(router.currentRoute.value.name).toBe('job-create')
  await router.push(`/${tenant.id}/jobs/${nameless.id}`)
  expect(browserPath()).toBe(`/bbi/jobs/${nameless.id}`)
})

it('shows not found for an address that names no job', async () => {
  await router.push('/bbi/jobs/khong-co-aaaaaaaa')
  expect(router.currentRoute.value.name).toBe('not-found')
  expect(browserPath()).toBe('/bbi/jobs/khong-co-aaaaaaaa')
})

it('opens an ID when the job\'s name cannot be read', async () => {
  const answer = api.get.getMockImplementation()!
  api.get.mockImplementation(async (path: string) => {
    if (path.includes('/jobs')) throw new Error('500')
    return answer(path)
  })
  await router.push(`/${tenant.id}/jobs/${job.id}`)
  expect(router.currentRoute.value.params.jobId).toBe(job.id)
})

it('never guesses between two jobs whose IDs start alike', async () => {
  const twin = { ...job, id: '979e984c-0000-4107-831e-efe9ee08498f' }
  jobs = [job, twin]
  await router.push(address)
  expect(router.currentRoute.value.name).toBe('not-found')
  for (const { id } of [job, twin]) expect(router.resolve(`/${tenant.id}/jobs/${id}`).href).toBe(`/bbi/jobs/${id}`)
})
