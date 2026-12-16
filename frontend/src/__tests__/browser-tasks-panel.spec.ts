// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import BrowserTasksPanel from '../components/ai-agents/BrowserTasksPanel.vue'
import AIAgents from '../views/AIAgents.vue'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  replace: vi.fn(),
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post, put: vi.fn(), delete: vi.fn() } }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ name: 'ai-agents', params: { tenantId: 'tenant-1' }, query: {}, path: '/tenant-1/ai-agents' }),
  useRouter: () => ({ replace: mocks.replace }),
  createRouter: vi.fn(),
  createWebHistory: vi.fn(),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => false }) }))

const native = {
  id: 'native-1', key: 'native', name: 'Agent Native', description: '', audience: 'staff',
  runtime: 'native', provider: 'openai', model: 'gpt-test', langflow_flow_id: '', tools: [],
  knowledge_tags: [], options: {}, is_active: true,
}
const langflow = { ...native, id: 'flow-1', key: 'langflow', name: 'Agent Langflow', runtime: 'langflow' }
const queued = {
  id: 'task-1', agent_id: 'native-1', runtime: 'native', goal: 'Kiểm tra báo cáo',
  status: 'queued', entry_url: 'https://portal.example.com/report',
  created_at: '2026-12-16T08:00:00Z', updated_at: '2026-12-16T08:01:00Z',
}
const waiting = {
  ...queued, status: 'waiting_for_human',
  revision: 1, position: 1,
  approval: {
    id: 'approval-1', tool: 'browser_click', url: queued.entry_url, arguments: { target: 'e2' },
    target_labels: ['Nút Gửi báo cáo'], requested_at: '2026-12-16T08:02:00Z',
  },
  steps: [{ revision: 1, position: 1, status: 'running', attempts: 1, tool_calls: 2, definition: { goal: 'Mở báo cáo' } }],
  tokens: 120,
}

const mountOptions = {
  props: { tenantId: 'tenant-1', agents: [native, langflow] as any[], canEdit: true },
  global: { renderStubDefaultSlot: true },
}

function listResponse(tasks = [queued]) {
  return { tasks, agents: [
    { agent_id: 'native-1', entries: ['https://portal.example.com/report'] },
    { agent_id: 'flow-1', entries: ['https://portal.example.com/report'] },
  ] }
}

beforeEach(() => {
  vi.useFakeTimers()
  const storage = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
  vi.stubGlobal('sessionStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
  mocks.get.mockReset()
  mocks.post.mockReset()
  mocks.replace.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('Browser Tasks manager', () => {
  it('loads both runtimes and creates a configured task', async () => {
    mocks.get.mockResolvedValue({ data: listResponse() })
    mocks.post.mockResolvedValue({ data: { id: 'task-2', status: 'queued', runtime: 'langflow' } })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any

    expect(vm.tasks).toHaveLength(1)
    expect(vm.configuredAgents.map((row: any) => row.agent_id)).toEqual(['native-1', 'flow-1'])
    vm.draft.agent_id = 'flow-1'
    await flushPromises()
    vm.draft.goal = 'Lấy số liệu tuần'
    await vm.createTask()

    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/browser-tasks', {
      agent_id: 'flow-1',
      entry_url: 'https://portal.example.com/report',
      goal: 'Lấy số liệu tuần',
    })
    wrapper.unmount()
  })

  it('refreshes stale approval conflicts and preserves a single-use request', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/logs')) return { data: { logs: [{ id: 1, kind: 'approval_requested' }] } }
      if (url.endsWith('/task-1')) return { data: waiting }
      return { data: listResponse([{ ...queued, status: 'waiting_for_human' }]) }
    })
    mocks.post.mockRejectedValueOnce({ response: { status: 409 } })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.selectTask('task-1')
    expect(vm.approvalStepGoal).toBe('Mở báo cáo')
    await vm.decide('approve')

    expect(mocks.post).toHaveBeenCalledTimes(1)
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/browser-tasks/task-1/approval', {
      approval_id: 'approval-1',
      decision: 'approve',
    })
    expect(wrapper.emitted('notify')?.[0]?.[0]).toContain('đã thay đổi')
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/browser-tasks/task-1')
    wrapper.unmount()
  })

  it('loads every log page using next_after', async () => {
    const firstPage = Array.from({ length: 100 }, (_, index) => ({ id: index + 1, kind: 'tool' }))
    mocks.get.mockImplementation(async (url: string, options?: { params?: { after?: string } }) => {
      if (url.endsWith('/logs')) {
        return options?.params?.after === '0'
          ? { data: { logs: firstPage, next_after: '100' } }
          : { data: { logs: [{ id: 101, kind: 'checkpoint' }], next_after: '101' } }
      }
      if (url.endsWith('/task-1')) return { data: { ...queued, steps: [] } }
      return { data: listResponse() }
    })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.selectTask('task-1')

    expect(vm.logs).toHaveLength(101)
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/browser-tasks/task-1/logs', { params: { after: '100' } })
    wrapper.unmount()
  })

  it('ignores stale task detail and removes obsolete approval state', async () => {
    const taskTwo = { ...queued, id: 'task-2', goal: 'Tác vụ mới', status: 'running' }
    let resolveOld!: (value: unknown) => void
    const oldDetail = new Promise(resolve => { resolveOld = resolve })
    let taskOneDetail: Promise<unknown> = oldDetail
    let listCall = 0
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/logs')) return { data: { logs: [], next_after: '0' } }
      if (url.endsWith('/task-1')) return taskOneDetail
      if (url.endsWith('/task-2')) return { data: taskTwo }
      listCall++
      return { data: listResponse(listCall === 1 ? [{ ...queued, status: 'waiting_for_human' }, taskTwo] : [{ ...queued, status: 'running' }, taskTwo]) }
    })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    const oldRequest = vm.selectTask('task-1')
    await vm.selectTask('task-2')
    resolveOld({ data: waiting })
    await oldRequest
    expect(vm.selected.id).toBe('task-2')

    taskOneDetail = Promise.resolve({ data: waiting })
    await vm.selectTask('task-1')
    expect(vm.selected.approval.id).toBe('approval-1')
    taskOneDetail = Promise.resolve({ data: { ...queued, status: 'running', steps: [] } })
    await vm.refresh()
    expect(vm.selected?.approval).toBeUndefined()
    wrapper.unmount()
  })

  it('acknowledges a manually inspected task without rerunning it', async () => {
    const review = {
      ...queued, status: 'needs_review',
      steps: [{ revision: 1, position: 1, status: 'succeeded', evidence: { data: { total: 27 } } }],
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/logs')) return { data: { logs: [] } }
      if (url.endsWith('/task-1')) return { data: review }
      return { data: listResponse([review]) }
    })
    mocks.post.mockResolvedValue({ data: { status: 'reviewed' } })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.selectTask('task-1')
    expect(vm.stepData(vm.selected.steps[0])).toEqual({ total: 27 })
    vm.reviewNote = 'x'.repeat(161)
    await vm.acknowledgeReview()
    expect(mocks.post).not.toHaveBeenCalled()
    vm.reviewNote = 'Đã kiểm tra hệ thống đích, thao tác chỉ chạy một lần.'
    await vm.acknowledgeReview()

    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/browser-tasks/task-1/review', {
      decision: 'acknowledge',
      note: 'Đã kiểm tra hệ thống đích, thao tác chỉ chạy một lần.',
    })
    wrapper.unmount()
  })

  it('handles a disabled backend and opens any agent for configuration', async () => {
    mocks.get.mockRejectedValue({ response: { status: 404 } })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.unavailable).toBe(true)
    expect(wrapper.find('[data-testid="browser-tasks-disabled"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="browser-task-create-open"]').exists()).toBe(false)

    vm.configAgentID = 'flow-1'
    vm.openSelectedAgent()
    expect(wrapper.emitted('open-agent')?.[0]).toEqual(['flow-1'])
    expect(vm.errorLabel('runner_busy')).toContain('tự chạy lại')
    expect(vm.errorLabel('parked_capacity')).toContain('chờ duyệt')
    wrapper.unmount()
  })

  it('polls active tasks and stops polling after unmount', async () => {
    mocks.get.mockResolvedValue({ data: listResponse() })
    const wrapper = shallowMount(BrowserTasksPanel, mountOptions)
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(4000)
    expect(mocks.get).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(8000)
    expect(mocks.get).toHaveBeenCalledTimes(2)
  })

  it('shows the manager tab only to owners and admins with agent access', async () => {
    const apiRoutes: Record<string, unknown> = {
      '/tenants/tenant-1/settings/ai-agents': { enabled: true, has_agents: true, drift: [] },
      '/tenants/tenant-1/ai-agent-tools': { tools: [], runtimes: ['native', 'langflow'] },
      '/tenants/tenant-1/ai-agents': { agents: [native, langflow] },
      '/tenants/tenant-1/ai-teams': { teams: [] },
      '/tenants/tenant-1/users': [],
      '/tenants/tenant-1/knowledge/tags': { tags: [] },
    }
    mocks.get.mockImplementation(async (url: string) => ({ data: apiRoutes[url] }))

    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.tenantPerms = { role: 'admin', permissions: { ai_agent_management: 'rw' } }
    const manager = shallowMount(AIAgents, { global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(manager.find('[data-testid="tab-browser-tasks"]').exists()).toBe(true)
    const vm = manager.vm as any
    expect(vm.browserTasksVersion).toBe(0)
    await vm.agentChanged()
    expect(vm.browserTasksVersion).toBe(1)
    vm.browserGrantSaved()
    expect(vm.browserTasksVersion).toBe(2)
    manager.unmount()

    setActivePinia(createPinia())
    const memberAuth = useAuthStore()
    memberAuth.tenantPerms = { role: 'member', permissions: { ai_agent_management: 'rw' } }
    const member = shallowMount(AIAgents, { global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(member.find('[data-testid="tab-browser-tasks"]').exists()).toBe(false)
    member.unmount()
  })
})
