// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import BrowserTaskCreateDialog from '../components/agent-sessions/BrowserTaskCreateDialog.vue'

const api = vi.hoisted(() => ({ post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: (key: string) => key.startsWith('as_err_browser_') }) }))

const agents = [{ id: 'a1', name: 'Agent', runtime: 'native' }] as any[]
const mountDialog = (grant: Record<string, unknown>) => shallowMount(BrowserTaskCreateDialog, {
  props: { modelValue: true, tenantId: 't1', agents, grants: [{ agent_id: 'a1', entries: [], ...grant }] as any },
  global: { mocks: { $t: (key: string) => key } },
})

beforeEach(() => api.post.mockReset())

describe('Browser task dialog', () => {
  it('takes any HTTPS page when the workspace allows open websites', async () => {
    api.post.mockResolvedValue({ data: { id: 'task-1' } })
    const wrapper = mountDialog({ open_sites: true })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.openSites).toBe(true)
    vm.draft.goal = 'Tải báo cáo đơn hàng'
    vm.draft.entry_url = 'http://vendor.example.com/orders'
    expect(vm.valid).toBe(false)
    vm.draft.entry_url = ' https://vendor.example.com/orders '
    expect(vm.valid).toBe(true)
    await vm.submit()
    expect(api.post).toHaveBeenCalledWith('/tenants/t1/browser-tasks', {
      agent_id: 'a1', entry_url: 'https://vendor.example.com/orders', goal: 'Tải báo cáo đơn hàng',
    })
  })

  it('keeps to saved start pages otherwise', async () => {
    const wrapper = mountDialog({ entries: ['https://portal.example.com/report'] })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.openSites).toBe(false)
    expect(vm.draft.entry_url).toBe('https://portal.example.com/report')
    vm.draft.goal = 'Đọc báo cáo'
    vm.draft.entry_url = 'https://vendor.example.com/orders'
    expect(vm.valid).toBe(false)
  })

  it('says why a task can not start', async () => {
    const wrapper = mountDialog({ entries: ['https://erp.example.com/'] })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.goal = 'Đếm đơn hôm nay'
    for (const [error, text] of [['browser_login_required', 'as_err_browser_login_required'], ['unknown', 'as_create_failed']]) {
      api.post.mockRejectedValueOnce({ response: { data: { error } } })
      await vm.submit()
      expect(wrapper.emitted('notify')?.at(-1)).toEqual([text, 'error'])
    }
  })
})
