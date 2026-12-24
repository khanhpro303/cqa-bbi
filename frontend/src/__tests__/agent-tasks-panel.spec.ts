// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import AgentTaskDetail from '../components/agent-tasks/AgentTaskDetail.vue'
import AgentTaskAnswer from '../components/agent-tasks/AgentTaskAnswer.vue'
import AgentTaskCreateDialog from '../components/agent-tasks/AgentTaskCreateDialog.vue'
import AIAgents from '../views/AIAgents.vue'
import { useAuthStore } from '../stores/auth'
import { isOpen, treeOrder, type AgentTask, type TaskTree } from '../components/agent-tasks/types'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  del: vi.fn(),
  replace: vi.fn(),
  live: vi.fn(),
  route: { name: 'ai-agents', params: { tenantId: 'tenant-1' }, query: {} as Record<string, string>, path: '/tenant-1/ai-agents' },
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post, put: mocks.put, delete: mocks.del } }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: mocks.live }))
vi.mock('../composables/useNotificationRoutes', () => ({
  useNotificationRoutes: () => ({ routes: { value: [] }, loading: { value: false } }),
  routeOptions: () => [],
}))
vi.mock('vue-router', () => ({
  useRoute: () => mocks.route,
  useRouter: () => ({ replace: mocks.replace }),
  createRouter: vi.fn(),
  createWebHistory: vi.fn(),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => false, locale: { value: 'vi' } }) }))

const global = { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true }

function task(overrides: Partial<AgentTask> = {}): AgentTask {
  return {
    id: 'root', root_id: 'root', depth: 0, title: 'Đối soát T11', goal: 'Lập file đối soát rồi gửi sếp', status: 'running',
    runs: 1, spent_usd: 0.02, budget_usd: 2, agent: { kind: 'agent', id: 'lead', name: 'Trưởng nhóm' },
    assigner: { kind: 'user', id: 'u1', name: 'Loan' }, created_at: '2026-12-17T01:00:00Z', updated_at: '2026-12-17T01:05:00Z',
    ...overrides,
  }
}

const waiting = task({
  id: 'child', parent_id: 'root', depth: 1, title: 'Gửi email', status: 'waiting_human', agent: { kind: 'agent', id: 'mail', name: 'Thư ký' },
  question: { kind: 'approval', text: 'Gửi email "Đối soát" tới sep@example.test', action: { id: 'approval-1', tool: 'send_email', summary: 'Gửi email' }, at: '2026-12-17T01:04:00Z' },
})

const tree: TaskTree = {
  root_id: 'root',
  tasks: [task({ status: 'waiting_children' }), waiting],
  events: [
    { id: 1, task_id: 'root', kind: 'assigned', actor: { kind: 'user', id: 'u1', name: 'Loan' }, text: 'Lập file', at: '2026-12-17T01:00:00Z' },
    { id: 2, task_id: 'root', kind: 'run', actor: { kind: 'agent', id: 'lead', name: 'Trưởng nhóm' }, data: { session_id: 'run:abc', cost_usd: 0.01 }, at: '2026-12-17T01:01:00Z' },
  ],
  files: [{ id: 'f1', task_id: 'root', name: 'doi-soat.xlsx', content_type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', size: 2048, created_at: '2026-12-17T01:02:00Z' }],
}

function routes(extra: Record<string, unknown> = {}) {
  const data: Record<string, unknown> = {
    '/tenants/tenant-1/agent-tasks': { tasks: [task({ status: 'waiting_children' })] },
    '/tenants/tenant-1/agent-tasks/inbox': { tasks: [waiting] },
    '/tenants/tenant-1/agent-tasks/agents': { agents: [{ id: 'lead', key: 'truong-nhom', name: 'Trưởng nhóm', description: '', delegates: ['mail'] }] },
    '/tenants/tenant-1/agent-tasks/limits': { limits: { max_depth: 3, budget_usd: 2 }, default: { max_depth: 3, budget_usd: 2 }, custom: false, email_ready: true, runner_ready: false },
    '/tenants/tenant-1/agent-tasks/root': tree,
    ...extra,
  }
  mocks.get.mockImplementation(async (url: string) => ({ data: data[url] }))
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.route.query = {}
})

describe('treeOrder', () => {
  it('puts each task before its sub-tasks', () => {
    const order = treeOrder([
      task({ id: 'b', parent_id: 'root', created_at: '2026-12-17T01:02:00Z' }),
      task({ id: 'root' }),
      task({ id: 'a', parent_id: 'root', created_at: '2026-12-17T01:01:00Z' }),
      task({ id: 'a1', parent_id: 'a' }),
      task({ id: 'orphan', parent_id: 'gone' }),
    ])
    expect(order.map(x => x.id)).toEqual(['root', 'a', 'a1', 'b', 'orphan'])
  })
})

describe('AgentTasksPanel', () => {
  it('lists trees, the inbox and warns when tasks cannot run', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.tasks).toHaveLength(1)
    expect(vm.inbox.map((x: AgentTask) => x.id)).toEqual(['child'])
    expect(wrapper.find('[data-testid="tasks-runner-off"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="tasks-inbox-child"]').exists()).toBe(true)
    expect(mocks.live).toHaveBeenCalledWith(expect.any(Function), 'agent_tasks_updated', expect.any(Function))
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'open', limit: 30 } })

    vm.filter = 'attention'
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'attention', limit: 30 } })

    vm.selectedId = 'root'
    await flushPromises()
    expect(mocks.replace).toHaveBeenCalledWith({ query: { task: 'root' } })
  })

  it('hides giving tasks without the edit grant', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: false }, global })
    await flushPromises()
    expect(wrapper.find('[data-testid="tasks-create"]').exists()).toBe(false)
  })
})

describe('AgentTaskDetail', () => {
  it('shows the tree, files and the run link, and stops the tree', async () => {
    routes()
    mocks.post.mockResolvedValue({ data: { ok: true } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true, canOpenSessions: true }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-node-root"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-node-child"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-file-f1"]').exists()).toBe(true)
    // The waiting sub-task offers its answer in place.
    expect(wrapper.findComponent(AgentTaskAnswer).exists()).toBe(true)
    const link = wrapper.find('[data-testid="task-session-2"]')
    await link.trigger('click')
    expect(wrapper.emitted('open-session')?.[0]).toEqual(['run:abc'])

    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="task-delete"]').exists()).toBe(false)
    ;(wrapper.vm as any).$.setupState.confirm = 'cancel'
    await (wrapper.vm as any).$.setupState.act()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks/root/cancel')
    expect(vm.tree.tasks).toHaveLength(2)
  })
})

describe('AgentTaskAnswer', () => {
  it('approves a held email once and reports a conflict', async () => {
    mocks.post.mockResolvedValueOnce({ data: { ok: true } })
    const wrapper = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: waiting, canEdit: true }, global, shallow: true })
    const state = (wrapper.vm as any).$.setupState
    await state.send({ decision: 'approve', text: '' })
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks/child/answer', { decision: 'approve', text: '', approval_id: 'approval-1' })
    expect(wrapper.emitted('answered')?.[0]).toEqual(['child'])

    await wrapper.setProps({ task: task({ ...waiting, question: { ...waiting.question!, action: { ...waiting.question!.action!, id: 'approval-2' } } }) })
    mocks.post.mockRejectedValueOnce({ response: { status: 409 } })
    await state.send({ decision: 'reject', text: '' })
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks/child/answer', { decision: 'reject', text: '', approval_id: 'approval-2' })
    expect(wrapper.emitted('notify')?.[1]).toEqual(['at_answer_conflict', 'error'])

    // Still waiting: it can be approved once AI Agents is on again.
    mocks.post.mockRejectedValueOnce({ response: { status: 409, data: { error: 'ai_agents_off' } } })
    await state.send({ decision: 'approve', text: '' })
    expect(wrapper.emitted('notify')?.[2]).toEqual(['ag_off_error', 'error'])
    expect(wrapper.emitted('answered')).toHaveLength(2)
  })

  it('shows approve and reject only to the person who gave the task or the owner', () => {
    const other = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: task({ ...waiting, can_decide: false }), canEdit: true }, global, shallow: true })
    expect(other.find('[data-testid="task-approve"]').exists()).toBe(false)
    expect(other.find('[data-testid="task-approve-owner-only"]').exists()).toBe(true)
    const assigner = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: task({ ...waiting, can_decide: true }), canEdit: true }, global, shallow: true })
    expect(assigner.find('[data-testid="task-approve"]').exists()).toBe(true)
  })

  it('refuses approval when the server did not provide an approval id', async () => {
    const withoutID = task({ ...waiting, question: { ...waiting.question!, action: { tool: 'send_email', summary: 'Gửi email' } as any } })
    const wrapper = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: withoutID, canEdit: true }, global, shallow: true })
    await (wrapper.vm as any).$.setupState.send({ decision: 'approve', text: '' })
    expect(mocks.post).not.toHaveBeenCalled()
    expect(wrapper.emitted('notify')?.[0]).toEqual(['at_answer_conflict', 'error'])
  })

  it('keeps an approved action open while the server sends it', () => {
    expect(isOpen('sending_action')).toBe(true)
  })

  it('raises the budget above what the tree spent', () => {
    const wrapper = mount(AgentTaskAnswer, {
      props: { tenantId: 'tenant-1', task: task({ status: 'waiting_human', spent_usd: 2.4, budget_usd: 2, question: { kind: 'budget', text: 'Hết', at: '' } }), canEdit: true },
      global, shallow: true,
    })
    expect((wrapper.vm as any).$.setupState.budget).toBeGreaterThan(2.4)
  })
})

describe('AgentTaskDetail', () => {
  it('says why a tree with data the viewer may not see is empty', async () => {
    routes({ '/tenants/tenant-1/agent-tasks/root': { root_id: 'root', tasks: [task({ status: 'succeeded', restricted: true })], events: [], files: [] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-restricted"]').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('at_history')

    routes()
    await wrapper.setProps({ taskId: 'root', tenantId: 'tenant-1' })
    await (wrapper.vm as any).load()
    await flushPromises()
    expect(wrapper.find('[data-testid="task-restricted"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('at_history')
  })
})

describe('AgentTaskCreateDialog', () => {
  it('gives a task to the chosen agent', async () => {
    mocks.post.mockResolvedValue({ data: { task: task({ status: 'queued' }) } })
    const wrapper = mount(AgentTaskCreateDialog, {
      props: { modelValue: false, tenantId: 'tenant-1', defaultBudget: 2, agents: [{ id: 'lead', key: 'truong-nhom', name: 'Trưởng nhóm', description: '', delegates: [] }] },
      global, shallow: true,
    })
    await wrapper.setProps({ modelValue: true })
    const state = (wrapper.vm as any).$.setupState
    expect(state.form.agent_id).toBe('lead')
    expect(state.ready).toBe(false)
    state.form.goal = '  Lập file đối soát  '
    await state.submit()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', {
      agent_id: 'lead', title: '', goal: 'Lập file đối soát', expected: '', budget_usd: 0,
    })
    expect(wrapper.emitted('created')).toHaveLength(1)
  })
})

describe('AI Agents coordination tab', () => {
  it('shows the tab with the agents read grant and opens a run on the sessions tab', async () => {
    const apiRoutes: Record<string, unknown> = {
      '/tenants/tenant-1/settings/ai-agents': { enabled: true, has_agents: true },
      '/tenants/tenant-1/ai-agent-tools': { tools: [], runtimes: ['native'] },
      '/tenants/tenant-1/ai-agents': { agents: [] },
      '/tenants/tenant-1/ai-teams': { teams: [] },
      '/tenants/tenant-1/users': [],
      '/tenants/tenant-1/knowledge/tags': { tags: [] },
    }
    mocks.get.mockImplementation(async (url: string) => ({ data: apiRoutes[url] }))
    mocks.route.query = { tab: 'tasks' }
    setActivePinia(createPinia())
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agent_management: 'r' } }
    const wrapper = shallowMount(AIAgents, { global })
    await flushPromises()
    expect(wrapper.find('[data-testid="tab-tasks"]').exists()).toBe(true)
    expect((wrapper.vm as any).tab).toBe('tasks')
    ;(wrapper.vm as any).$.setupState.openSession('run:abc')
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'sessions', session: 'run:abc', task: undefined } })
  })
})
