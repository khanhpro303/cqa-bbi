// @vitest-environment happy-dom
import { createPinia } from 'pinia'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-router', async original => ({
  ...await original<typeof import('vue-router')>(),
  useRoute: () => ({ params: { tenantId: 't', jobId: 'j' }, query: {} }),
  useRouter: () => ({ push: vi.fn() }),
}))
vi.mock('vuetify', () => ({ useDisplay: () => ({ mdAndUp: { value: true } }) }))

import JobDetail from '../views/Jobs/JobDetail.vue'

it('shows every result of a run that ends while the page opens', async () => {
  let saved = 9
  api.get.mockImplementation(async (path: string) => {
    if (path.endsWith('/runs')) {
      await Promise.resolve()
      saved = 10 // the last result is saved, then the run ends
      return { data: [{ id: 'r', status: 'success', started_at: '2026-12-26T00:00:00Z' }] }
    }
    if (path.endsWith('/results')) {
      return { data: { summary: { conversations: saved }, tags: [], trend: [], total: saved, page: 1, page_size: 10, conversations: [] } }
    }
    return { data: path.endsWith('/jobs/j') ? { id: 'j', tenant_id: 't', name: 'QC', job_type: 'qc_analysis' } : [] }
  })
  const wrapper = shallowMount(JobDetail, { global: { plugins: [createPinia()], mocks: { $t: (key: string) => key, $route: { params: {} } } } })
  await flushPromises()
  const page = wrapper.vm as unknown as { resultSummary: { conversations: number } }
  expect(page.resultSummary.conversations).toBe(10)
  wrapper.unmount()
})
