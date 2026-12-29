// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import AgentTaskDetail from '../components/agent-tasks/AgentTaskDetail.vue'
import AgentTaskAnswer from '../components/agent-tasks/AgentTaskAnswer.vue'
import AgentTaskComposer from '../components/agent-tasks/AgentTaskComposer.vue'
import SaveToInstructions from '../components/my-assistants/SaveToInstructions.vue'
import TaskReplies from '../components/agent-tasks/TaskReplies.vue'
import TaskAttachments from '../components/agent-tasks/TaskAttachments.vue'
import AgentTaskLimitsDialog from '../components/agent-tasks/AgentTaskLimitsDialog.vue'
import AgentTaskSession from '../components/agent-tasks/AgentTaskSession.vue'
import AIAgents from '../views/AIAgents.vue'
import { useAuthStore } from '../stores/auth'
import { emptyDraft, isOpen, treeOrder, type AgentTask, type TaskTree } from '../components/agent-tasks/types'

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

  it('reads the default budgets again once the limits change', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    mocks.get.mockClear()
    const vm = wrapper.vm as any
    vm.limitsSaved({ limits: { max_depth: 3, budget_usd: 9 } })
    await flushPromises()
    expect(vm.limitsView.limits.budget_usd).toBe(9)
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks/agents', expect.anything())
  })

  it('gives tasks from the page itself, with the edit grant only', async () => {
    routes()
    const focus = vi.fn()
    const stub = { name: 'AgentTaskComposer', emits: ['created'], methods: { focus }, template: '<form />' }
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global: { ...global, stubs: { AgentTaskComposer: stub } } })
    await flushPromises()
    const vm = wrapper.vm as any
    const composer = wrapper.findComponent(stub)
    // The way back to it shows once a task is open.
    expect(wrapper.find('[data-testid="tasks-create"]').exists()).toBe(false)
    composer.vm.$emit('created', task({ id: 'new', status: 'queued' }))
    await flushPromises()
    expect(vm.selectedId).toBe('new')
    // Still there under the open task, with what the person was writing.
    expect(wrapper.findComponent(stub).exists()).toBe(true)
    await wrapper.find('[data-testid="tasks-create"]').trigger('click')
    await flushPromises()
    expect(vm.selectedId).toBe('')
    expect(focus).toHaveBeenCalled()

    const reader = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: false }, global })
    await flushPromises()
    ;(reader.vm as any).select('root')
    await flushPromises()
    expect(reader.findComponent(AgentTaskComposer).exists()).toBe(false)
    expect(reader.find('[data-testid="tasks-create"]').exists()).toBe(false)
  })

  it('keeps what is written while other tasks are looked at, and fills in an old one to give again', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global: { ...global, stubs: { AgentTaskComposer: false } } })
    await flushPromises()
    const vm = wrapper.vm as any
    const form = () => (wrapper.findComponent(AgentTaskComposer).vm as any).form
    form().goal = 'Viết dở'
    for (const shown of ['personal', '']) {
      vm.shown = shown
      await flushPromises()
    }
    expect(form().goal).toBe('Viết dở')

    // A failure while a task is open is said out loud.
    vm.select('root')
    await flushPromises()
    wrapper.findComponent(AgentTaskComposer).vm.$emit('failed', 'at_err_create')
    expect(wrapper.emitted('notify')?.[0]).toEqual(['at_err_create', 'error'])

    // The open task knows that something unsent would be replaced, and who takes work.
    const open = () => wrapper.findComponent(AgentTaskDetail).props()
    expect(open()).toMatchObject({ unsent: true, takers: ['lead'] })
    // None is offered while the box is sending, or closed.
    form().sending = true
    await flushPromises()
    expect(open().takers).toEqual([])
    form().sending = false
    await wrapper.setProps({ paused: true })
    expect(open().takers).toEqual([])
    expect(wrapper.findComponent(AgentTaskComposer).props('disabled')).toBe(true)
    await wrapper.setProps({ paused: false })
    wrapper.findComponent(AgentTaskDetail).vm.$emit('again', task({ status: 'failed', expected: 'File Excel' }))
    await flushPromises()
    expect(vm.selectedId).toBe('')
    expect(form()).toMatchObject({ agent_id: 'lead', goal: 'Lập file đối soát rồi gửi sếp', expected: 'File Excel', again_of: 'root' })
  })

  it('leaves the task the person went on to open when an earlier one is given', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.filter = 'done'
    vm.select('root')
    wrapper.findComponent(AgentTaskComposer).vm.$emit('created', task({ id: 'new', status: 'queued' }))
    await flushPromises()
    expect(vm.selectedId).toBe('root')
    expect(vm.filter).toBe('done')
    expect(wrapper.emitted('notify')?.[0]).toEqual(['at_created', undefined])
  })

  it('takes an answered question away at once, and keeps the others through a failed refresh', async () => {
    const other = task({ ...waiting, id: 'other', root_id: 'other-root' })
    routes({ '/tenants/tenant-1/agent-tasks/inbox': { tasks: [waiting, other] } })
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    mocks.get.mockRejectedValue(new Error('offline'))
    wrapper.findComponent(AgentTaskAnswer).vm.$emit('answered', 'child')
    expect(vm.inbox.map((x: AgentTask) => x.id)).toEqual(['other'])
    await flushPromises()
    expect(vm.inbox.map((x: AgentTask) => x.id)).toEqual(['other'])
    expect(vm.tasks).toHaveLength(1)
    expect(wrapper.find('[data-testid="tasks-load-error"]').exists()).toBe(true)
  })

  it('asks for the agents again when the first try failed', async () => {
    routes()
    const answer = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string) => { if (url.endsWith('/agents')) throw new Error('offline'); return answer(url) })
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    // Not "no agent takes work": that is not known.
    expect(wrapper.find('[data-testid="tasks-no-agents"]').exists()).toBe(false)
    expect(wrapper.findComponent(AgentTaskComposer).attributes('style') || '').not.toContain('display: none')
    // The list, which came, does not hide that.
    expect(wrapper.find('[data-testid="tasks-load-error"]').exists()).toBe(true)
    routes()
    await vm.refreshAll()
    expect(vm.taskAgents).toHaveLength(1)
    expect(wrapper.find('[data-testid="tasks-load-error"]').exists()).toBe(false)
  })

  it('brings back as many trees as the person asked to see', async () => {
    const trees = Array.from({ length: 140 }, (_, i) => task({ id: `t${i}`, updated_at: new Date(Date.UTC(2026, 11, 17, 2) - i * 1000).toISOString() }))
    routes()
    const answer = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string, config: any) => {
      if (!url.endsWith('/agent-tasks')) return answer(url)
      const from = config.params.before ? trees.findIndex(x => x.updated_at < config.params.before) : 0
      return { data: { tasks: trees.slice(from, from + config.params.limit) } }
    })
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.tasks).toHaveLength(30)
    // Asked for while the list is loading: it waits its turn.
    void vm.refreshAll()
    await vm.loadMore()
    expect(vm.tasks).toHaveLength(60)
    await vm.refreshAll()
    expect(vm.tasks).toHaveLength(60)
    // Past what the server gives at once, up to the last one.
    for (const n of [90, 120, 140, 140]) {
      await vm.loadMore()
      await vm.refreshAll()
      expect(vm.tasks).toHaveLength(n)
      expect(new Set(vm.tasks.map((x: AgentTask) => x.id)).size).toBe(n)
    }
    expect(vm.next).toBe('')
    vm.filter = 'all'
    await flushPromises()
    expect(vm.tasks).toHaveLength(30)
  })

  it('puts a tree whose sub-task waits for the person first, and says so', async () => {
    routes({ '/tenants/tenant-1/agent-tasks': { tasks: [task({ id: 'newer' }), task({ status: 'waiting_children' })] } })
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    expect((wrapper.vm as any).rows.map((x: AgentTask) => x.id)).toEqual(['root', 'newer'])
    expect(wrapper.find('[data-testid="tasks-row-root"]').text()).toContain('at_status_waiting_human')
  })

  it("shows one agent's work, and what every agent asks", async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true, mine: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="tasks-filter-attention"] b').text()).toBe('1')
    vm.select('root')
    routes({ '/tenants/tenant-1/agent-tasks': { tasks: [] } })
    await wrapper.setProps({ agentId: 'mail' })
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'open', limit: 30, agent: 'mail', scope: 'mine' } })
    expect(vm.selectedId).toBe('')
    expect(vm.inbox).toHaveLength(1)
    // The number is of all agents, the list of one.
    expect(wrapper.find('[data-testid="tasks-filter-attention"] b').exists()).toBe(false)
    vm.filter = 'attention'
    await flushPromises()
    expect(wrapper.find('[data-testid="tasks-empty"]').text()).toContain('at_empty_elsewhere')
  })

  it('shows managers the work of personal assistants apart, without giving or answering it', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.select('root')
    await flushPromises()
    mocks.get.mockClear()
    vm.shown = 'personal'
    await flushPromises()
    expect(vm.selectedId).toBe('')
    vm.select('root')
    await flushPromises()
    expect(wrapper.find('[data-testid="tasks-create"]').exists()).toBe(false)
    vm.select('')
    await flushPromises()
    expect(wrapper.findComponent(AgentTaskComposer).attributes('style')).toContain('display: none')
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'open', limit: 30, scope: 'personal' } })
    expect(mocks.get.mock.calls.some(([url]) => String(url).endsWith('/inbox'))).toBe(false)
    expect(vm.inbox).toEqual([])
  })

  it("leaves the viewer's own tasks out of everyone's", async () => {
    const own = Array.from({ length: 100 }, (_, i) => task({ id: `own-${i}`, updated_at: new Date(Date.UTC(2026, 11, 17, 2) - i * 1000).toISOString() }))
    const staff = task({ id: 'staff', assigner: { kind: 'user', id: 'u2', name: 'Tuấn' } })
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true, ownElsewhere: 'u1' }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.tasks).toHaveLength(1) // the company's list keeps them
    // Theirs fill the first page: the next one is asked for as well.
    mocks.get.mockImplementation(async (url: string, config: any) => ({ data: url.endsWith('/agent-tasks') ? { tasks: config.params.before ? [staff] : own } : {} }))
    vm.shown = 'personal'
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'open', limit: 100, scope: 'personal' } })
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'open', limit: 100, scope: 'personal', before: own[99].updated_at } })
    expect(vm.tasks.map((x: AgentTask) => x.id)).toEqual(['staff'])
    expect(wrapper.find('[data-testid="tasks-more"]').exists()).toBe(false)
  })

  it('turns the Zalo notices of personal assistants off and on again', async () => {
    const limits = { max_depth: 3, budget_usd: 2 } as any
    mocks.put.mockResolvedValue({ data: {} })
    const wrapper = shallowMount(AgentTaskLimitsDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', canEdit: true, view: { limits, default: limits, custom: false, email_ready: true, runner_ready: true } }, global,
    })
    const vm = wrapper.vm as any
    expect(vm.noticesOn).toBe(true)
    vm.noticesOn = false
    vm.save()
    await flushPromises()
    expect(mocks.put.mock.calls[0]).toMatchObject(['/tenants/tenant-1/agent-tasks/limits', { max_depth: 3, personal_notices_off: true }])

    await wrapper.setProps({ view: { limits: { ...limits, personal_notices_off: true }, default: limits, custom: true, email_ready: true, runner_ready: true } })
    expect(vm.noticesOn).toBe(false)
    vm.reset()
    await flushPromises()
    expect(mocks.put.mock.calls[1]?.[1]).toMatchObject({ max_depth: 0, personal_notices_off: false })
  })

  it("keeps a person's own tasks to themselves and opens runs in place", async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true, mine: true }, global })
    await flushPromises()
    for (const [path, params] of [['', { status: 'open', limit: 30, scope: 'mine' }], ['/inbox', { scope: 'mine' }], ['/agents', { scope: 'mine' }]] as const) {
      expect(mocks.get).toHaveBeenCalledWith(`/tenants/tenant-1/agent-tasks${path}`, { params })
    }
    expect(wrapper.find('[data-testid="tasks-scope"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="tasks-limits"]').exists()).toBe(false)

    const vm = wrapper.vm as any
    vm.select('root')
    await flushPromises()
    wrapper.findComponent(AgentTaskDetail).vm.$emit('open-session', 'run:abc', 'child')
    await flushPromises()
    const run = wrapper.findComponent(AgentTaskSession)
    expect(run.props()).toMatchObject({ taskId: 'child', sessionId: 'run:abc' })
    expect(wrapper.emitted('open-session')).toBeUndefined()
    run.vm.$emit('back')
    await flushPromises()
    expect(wrapper.findComponent(AgentTaskDetail).exists()).toBe(true)
  })
})

describe('AgentTaskSession', () => {
  it('follows the run at work and keeps it once it has ended', async () => {
    mocks.get.mockRejectedValueOnce({ response: { status: 404 } })
    const wrapper = mount(AgentTaskSession, { props: { tenantId: 'tenant-1', taskId: 'root' }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-session-none"]').text()).toBe('at_session_starting')

    // The next step arrives with the live event.
    const [, name, refresh] = mocks.live.mock.calls[0]
    expect(name).toBe('agent_sessions_updated')
    mocks.get.mockResolvedValue({ data: { session: { id: 'run:abc' }, events: [] } })
    await refresh()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks/root/session', { params: {} })
    await refresh()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks/root/session', { params: { id: 'run:abc' } })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-session-none"]').exists()).toBe(false)
  })

  it('says when an old run is no longer kept', async () => {
    mocks.get.mockRejectedValueOnce({ response: { status: 404 } })
    const wrapper = mount(AgentTaskSession, { props: { tenantId: 'tenant-1', taskId: 'root', sessionId: 'run:old' }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-session-none"]').text()).toBe('at_session_gone')
  })
})

describe('AgentTaskDetail', () => {
  it('shows the tree, files and the run link, and stops the tree', async () => {
    routes()
    mocks.post.mockResolvedValue({ data: { ok: true } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true, canOpenSessions: true }, global, shallow: true })
    await flushPromises()
    // The task itself is the page; the list holds its sub-tasks.
    expect(wrapper.find('[data-testid="task-node-root"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="task-node-child"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-detail-status"]').text()).toBe('at_status_waiting_human')
    expect(wrapper.find('[data-testid="task-file-f1"]').exists()).toBe(true)
    // The waiting sub-task offers its answer in place.
    expect(wrapper.findComponent(AgentTaskAnswer).exists()).toBe(true)
    const link = wrapper.find('[data-testid="task-session-2"]')
    await link.trigger('click')
    expect(wrapper.emitted('open-session')?.[0]).toEqual(['run:abc', 'root'])
    // Watching live is for the person's own tasks.
    expect(wrapper.find('[data-testid="task-live-root"]').exists()).toBe(false)

    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="task-delete"]').exists()).toBe(false)
    await wrapper.find('[data-testid="task-cancel"]').trigger('click')
    await vm.act()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks/root/cancel')
    expect(vm.tree.tasks).toHaveLength(2)

    // What is asked about one task never lands on the next.
    await wrapper.find('[data-testid="task-cancel"]').trigger('click')
    expect(vm.confirming).toBe(true)
    await wrapper.setProps({ taskId: 'next' })
    expect(vm.confirming).toBe(false)
  })

  it('keeps the tree, and an answer half written, when a refresh fails', async () => {
    routes()
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global, shallow: true })
    await flushPromises()
    const answer = wrapper.findComponent(AgentTaskAnswer).element
    mocks.get.mockRejectedValueOnce({ response: { status: 502 } })
    await (wrapper.vm as any).load()
    await flushPromises()
    expect(wrapper.find('[data-testid="task-load-error"]').text()).toContain('at_load_failed')
    expect(wrapper.findComponent(AgentTaskAnswer).element).toBe(answer)
    await (wrapper.vm as any).load()
    await flushPromises()
    expect(wrapper.find('[data-testid="task-load-error"]').exists()).toBe(false)
  })

  it('names the task it deleted, whichever is open by then', async () => {
    routes({ '/tenants/tenant-1/agent-tasks/root': { ...tree, tasks: [task({ status: 'succeeded' })] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global, shallow: true })
    await flushPromises()
    let done = () => {}
    mocks.del.mockReturnValueOnce(new Promise<void>(resolve => { done = resolve }))
    await wrapper.find('[data-testid="task-delete"]').trigger('click')
    const deleting = (wrapper.vm as any).act()
    routes({ '/tenants/tenant-1/agent-tasks/next': { ...tree, root_id: 'next', tasks: [task({ id: 'next' })] } })
    await wrapper.setProps({ taskId: 'next' })
    await flushPromises()
    done()
    await deleting
    expect(wrapper.emitted('deleted')).toEqual([['root']])
  })
})

describe('AgentTaskDetail for a manager who looks on', () => {
  it("says the assistant's owner has to answer, and folds the history once the work ended", async () => {
    routes({ '/tenants/tenant-1/agent-tasks/root': { ...tree, tasks: [task({ status: 'waiting_children' }), { ...waiting, can_answer: false }] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-detail-status"]').text()).toBe('at_waiting_owner')
    expect(wrapper.find('[data-testid="task-ask-child"]').text()).not.toContain('at_asks')
    expect(wrapper.find('[data-testid="task-event-run"]').exists()).toBe(true)

    routes({ '/tenants/tenant-1/agent-tasks/done': { ...tree, root_id: 'done', tasks: [task({ id: 'done', status: 'succeeded', result: 'Xong' })] } })
    await wrapper.setProps({ taskId: 'done' })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-result-done"]').text()).toBe('Xong')
    expect(wrapper.find('[data-testid="task-event-run"]').exists()).toBe(false)
    await wrapper.find('[data-testid="task-history"]').trigger('click')
    expect(wrapper.find('[data-testid="task-event-run"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-again"]').exists()).toBe(false)
  })

  it('shows why a sub-task failed at once, and offers the work again', async () => {
    const root = task({ status: 'failed', error: 'Việc con lỗi' })
    routes({ '/tenants/tenant-1/agent-tasks/root': { ...tree, tasks: [root, task({ ...waiting, status: 'failed', question: undefined, error: 'Hết hạn chờ' })] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true, takers: ['lead'] }, global, shallow: true })
    await flushPromises()
    expect(wrapper.text()).toContain('at_why_failed')
    expect(wrapper.find('[data-testid="task-node-child"]').text()).toContain('Hết hạn chờ')
    await wrapper.find('[data-testid="task-again"]').trigger('click')
    expect(wrapper.emitted('again')?.[0]).toEqual([root])

    // Something unsent is not replaced without asking.
    await wrapper.setProps({ unsent: true })
    await wrapper.find('[data-testid="task-again"]').trigger('click')
    expect(wrapper.emitted('again')).toHaveLength(1)
    await (wrapper.vm as any).act()
    expect(wrapper.emitted('again')).toHaveLength(2)

    // Its agent takes no work now: the button would give it to another.
    await wrapper.setProps({ takers: ['mail'] })
    expect(wrapper.find('[data-testid="task-again"]').exists()).toBe(false)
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

  it('keeps what is written through a refresh, and starts clean on another question', async () => {
    const asks = (kind: 'question' | 'budget', at: string) => task({ status: 'waiting_human', question: { kind, text: 'Kho nào?', at } })
    const wrapper = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: asks('question', '1'), canEdit: true }, global, shallow: true })
    const vm = wrapper.vm as any
    vm.reply = 'Kho Quận 7'
    vm.budget = 7
    await wrapper.setProps({ task: asks('question', '1') })
    expect([vm.reply, vm.budget]).toEqual(['Kho Quận 7', 7])
    // The most allowed comes later than the question: it only holds the number down.
    await wrapper.setProps({ maxBudget: 9 })
    expect(vm.budget).toBe(7)
    await wrapper.setProps({ maxBudget: 6 })
    expect(vm.budget).toBe(6)
    vm.budget = 5.5
    await wrapper.setProps({ task: asks('budget', '2') })
    expect(vm.reply).toBe('')
    expect(vm.budget).not.toBe(5.5)
  })

  it('shows approve and reject only to the person who gave the task or the owner', () => {
    const other = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: task({ ...waiting, can_decide: false }), canEdit: true }, global, shallow: true })
    expect(other.find('[data-testid="task-approve"]').exists()).toBe(false)
    expect(other.find('[data-testid="task-approve-owner-only"]').exists()).toBe(true)
    const assigner = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: task({ ...waiting, can_decide: true }), canEdit: true }, global, shallow: true })
    expect(assigner.find('[data-testid="task-approve"]').exists()).toBe(true)
  })

  it('says what approving does: sending an email, or making the change', () => {
    const label = (tool: string) => mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', canEdit: true,
      task: task({ ...waiting, question: { ...waiting.question!, action: { id: 'approval-1', tool, summary: 'x' } } }) }, global, shallow: true }).find('[data-testid="task-approve"]').text()
    expect(label('send_email')).toBe('at_approve')
    expect(label('email_customer')).toBe('at_approve')
    expect(label('propose_order')).toBe('at_approve_do')
  })

  describe('messages an agent drafted', () => {
    const item = (key: string, over = {}) => ({ key, conversation_id: `c${key}`, name: `Khách ${key}`, channel: 'Zalo OA', channel_type: 'zalo_oa', text: `Chào ${key}`, max_text: 20, last_id: `m${key}`, ...over })
    const drafted = (over: Partial<AgentTask> = {}, items = [item('1'), item('2', { files: ['gia.pdf'] })]) => task({ ...waiting, can_decide: true,
      question: { ...waiting.question!, action: { id: 'approval-1', tool: 'propose_reply', summary: 'Trả lời 2 khách', items } }, ...over })
    const answer = (of = drafted()) => mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: of, canEdit: true }, global: { ...global, stubs: { TaskReplies: false } }, shallow: true })
    const approve = async (wrapper: ReturnType<typeof answer>) => { await wrapper.find('[data-testid="task-approve"]').trigger('click'); await flushPromises() }

    it('go out as the approver left them, with the message each was last read at', async () => {
      mocks.post.mockResolvedValue({ data: {} })
      const wrapper = answer()
      expect(wrapper.find('[data-testid="task-approve"]').text()).toBe('at_approve')
      const list = wrapper.getComponent(TaskReplies)
      list.vm.$emit('update:texts', { 1: ' Chào chị Lan ' })
      await approve(wrapper)
      expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks/child/answer', { decision: 'approve', text: '', approval_id: 'approval-1',
        items: [{ key: '1', text: 'Chào chị Lan', last_id: 'm1' }, { key: '2', text: 'Chào 2', last_id: 'm2' }] })
      list.vm.$emit('update:off', ['1'])
      await approve(wrapper)
      expect(mocks.post.mock.lastCall![1].items.map((x: { key: string }) => x.key)).toEqual(['2'])
      expect(wrapper.emitted('answered')).toHaveLength(2)
    })

    it('do not go out empty, too long, or with none chosen', async () => {
      const wrapper = answer()
      const list = wrapper.getComponent(TaskReplies)
      const held = async (event: 'update:texts' | 'update:off', value: unknown) => {
        list.vm.$emit(event as 'update:off', value as string[])
        await wrapper.vm.$nextTick()
        return wrapper.find('[data-testid="task-approve"]').attributes('disabled') !== undefined && wrapper.find('[data-testid="task-approve"]').attributes('disabled') !== 'false'
      }
      expect(await held('update:texts', { 1: ' ' })).toBe(true)
      expect(await held('update:texts', { 1: 'x'.repeat(21) })).toBe(true)
      // A file goes without words.
      expect(await held('update:texts', { 2: '' })).toBe(false)
      expect(await held('update:off', ['1', '2'])).toBe(true)
    })

    it('wait, as they were changed, when the customer wrote in the meantime', async () => {
      mocks.post.mockRejectedValueOnce({ response: { status: 409, data: { error: 'agent_task_conversation_moved' } } })
      const wrapper = answer()
      wrapper.getComponent(TaskReplies).vm.$emit('update:texts', { 1: 'Chào chị' })
      await approve(wrapper)
      expect([wrapper.emitted('notify')?.[0], wrapper.emitted('stale')?.length, wrapper.emitted('answered')]).toEqual([['at_reply_moved', 'warning'], 1, undefined])
      await wrapper.setProps({ task: drafted({}, [item('1', { last_id: 'm9', newer: [{ sender: 'Lan', text: 'Thôi khỏi' }] })]) })
      expect(wrapper.find('[data-testid="task-reply-newer-1"]').text()).toContain('Thôi khỏi')
      mocks.post.mockResolvedValue({ data: {} })
      await approve(wrapper)
      expect(mocks.post.mock.lastCall![1].items).toEqual([{ key: '1', text: 'Chào chị', last_id: 'm9' }])
    })

    it('are only read by someone else than who gave the task', () => {
      const wrapper = answer(drafted({ can_decide: false }, [item('1', { account: 'mine' })]))
      expect(wrapper.text()).toContain('at_reply_account_giver')
      expect(wrapper.find('[data-testid="task-approve-owner-only"]').text()).toBe('at_approve_giver_only')
      expect(wrapper.getComponent(TaskReplies).props('editable')).toBe(false)
      expect(wrapper.text()).toContain('Chào 1')
      expect(wrapper.find('[data-testid="task-reply-text-1"]').exists()).toBe(false)
    })

    it('say what to look at twice and lead to the conversation', async () => {
      const wrapper = answer(drafted({}, [item('1', { warnings: ['hide_prices'], account: 'mine', asked: { sender: 'Lan', text: 'Giá sao em?' }, newer: [{ sender: 'Lan', text: 'Alo' }], more_newer: true })]))
      expect(wrapper.text()).toContain('at_reply_warn_hide_prices')
      expect(wrapper.text()).toContain('Zalo OA · at_reply_account_mine')
      expect(wrapper.get('[data-testid="task-reply-asked-1"]').text()).toBe('Lan: Giá sao em?')
      expect(wrapper.get('[data-testid="task-reply-newer-1"]').text()).toContain('at_reply_newer_more')
      expect(wrapper.find('[data-testid="task-reply-pick-1"]').exists()).toBe(false)
      // In another tab: what is written here stays.
      expect(wrapper.get('a.reply-open').attributes()).toMatchObject({ href: '/tenant-1/messages?conv=c1', target: '_blank' })
    })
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

  it('leaves the answer to the person the assistant works for', () => {
    const wrapper = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: task({ ...waiting, can_answer: false, can_decide: false }), canEdit: true }, global, shallow: true })
    expect(wrapper.find('[data-testid="task-approve"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="task-answer-note"]').exists()).toBe(false)
  })

  describe('keeping an answer in the prompt', () => {
    const asks = task({
      id: 'child', status: 'waiting_human', agent: { kind: 'agent', id: 'kho', name: 'Kho' },
      question: { kind: 'question', text: 'Khách Lan S084 lấy ở kho nào?', options: ['Quận 7'], at: '' },
    })
    const kho = { id: 'kho', name: 'Kho', system_prompt: 'Bạn là Kho\n', tools: ['lookup_order'], budget_usd: 1 }
    const saved = 'Bạn là Kho\n- Luôn lấy ở kho Quận 7'
    function answer(mine = true, line: string | null = null) {
      const wrapper = mount(AgentTaskAnswer, { props: { tenantId: 'tenant-1', task: asks, canEdit: true, mine }, global: { ...global, stubs: { SaveToInstructions: false } }, shallow: true })
      const box = wrapper.findComponent(SaveToInstructions)
      if (box.exists() && line !== null) Object.assign((box.vm as any).$.setupState, { on: true }, line ? { line } : {})
      return { wrapper, box, send: (text: string) => (wrapper.vm as any).$.setupState.send({ text }) }
    }

    it('adds the line the owner wrote, not the question, then answers', async () => {
      const calls: string[] = []
      mocks.get.mockResolvedValue({ data: { assistants: [{ id: 'x' }, kho] } })
      mocks.put.mockImplementation(async () => { calls.push('put') })
      mocks.post.mockImplementation(async () => { calls.push('post') })
      const { wrapper, send } = answer(true, ' Luôn lấy ở\nkho  Quận 7 ')
      await send('Quận 7')
      expect(calls).toEqual(['put', 'post'])
      expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/my-assistants/kho', { ...kho, system_prompt: saved })
      expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks/child/answer', { text: 'Quận 7' })
      expect(wrapper.emitted('taught')).toHaveLength(1)
      expect(wrapper.emitted('notify')?.[0]).toEqual(['at_answered_taught'])
    })

    it('starts the line from what is typed, until it is edited', async () => {
      const { wrapper, box } = answer(true, '')
      const parent = (wrapper.vm as any).$.setupState
      const state = (box.vm as any).$.setupState
      parent.reply = 'Kho Quận 7'
      await wrapper.vm.$nextTick()
      expect(state.line).toBe('Kho Quận 7')
      state.line = 'Luôn kho Quận 7'
      parent.reply = 'Kho Quận 1'
      await wrapper.vm.$nextTick()
      expect(state.line).toBe('Luôn kho Quận 7')
    })

    it('keeps the line as it was sent, whatever is typed meanwhile', async () => {
      const { wrapper, send } = answer(true, '')
      const parent = (wrapper.vm as any).$.setupState
      parent.reply = 'Luôn lấy ở kho Quận 7'
      await wrapper.vm.$nextTick()
      mocks.get.mockImplementation(async () => {
        parent.reply = 'câu khác'
        await wrapper.vm.$nextTick()
        return { data: { assistants: [kho] } }
      })
      mocks.put.mockResolvedValue({ data: kho })
      mocks.post.mockResolvedValue({ data: { ok: true } })
      await send('Luôn lấy ở kho Quận 7')
      expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/my-assistants/kho', { ...kho, system_prompt: saved })
    })

    it('asks for the line when an option is picked without one', async () => {
      const { wrapper, send } = answer(true, '')
      await send('Quận 7')
      expect(mocks.put).not.toHaveBeenCalled()
      expect(mocks.post).not.toHaveBeenCalled()
      expect(wrapper.emitted('notify')).toEqual([['at_teach_empty', 'error']])
    })

    it('does not add the same line twice', async () => {
      mocks.get.mockResolvedValue({ data: { assistants: [{ ...kho, system_prompt: saved }] } })
      mocks.post.mockResolvedValue({ data: { ok: true } })
      await answer(true, 'Luôn lấy ở kho Quận 7').send('Quận 7')
      expect(mocks.put).not.toHaveBeenCalled()
      expect(mocks.post).toHaveBeenCalledTimes(1)
    })

    it('says so and does not answer when it could not be kept', async () => {
      mocks.get.mockResolvedValue({ data: { assistants: [kho] } })
      mocks.put.mockRejectedValue({ response: { status: 400 } })
      const { wrapper, send } = answer(true, 'Luôn kho Quận 7')
      await send('Quận 7')
      expect(mocks.post).not.toHaveBeenCalled()
      expect(wrapper.emitted('notify')).toEqual([['at_teach_failed', 'error']])
      expect((wrapper.vm as any).$.setupState.busy).toBe('')
    })

    it('says the line stayed when the answer came too late', async () => {
      mocks.get.mockResolvedValue({ data: { assistants: [kho] } })
      mocks.put.mockResolvedValue({ data: kho })
      mocks.post.mockRejectedValue({ response: { status: 409 } })
      const { wrapper, send } = answer(true, 'Luôn kho Quận 7')
      await send('Quận 7')
      expect(wrapper.emitted('notify')).toEqual([['at_answer_conflict at_teach_kept', 'error']])
    })

    it('is only for the viewer\'s own assistants, and off until ticked', async () => {
      mocks.post.mockResolvedValue({ data: { ok: true } })
      const company = answer(false)
      expect(company.box.exists()).toBe(false)
      await company.send('Quận 7')
      await answer().send('Quận 7')
      expect(mocks.get).not.toHaveBeenCalled()
      expect(mocks.put).not.toHaveBeenCalled()
      expect(mocks.post).toHaveBeenCalledTimes(2)
    })
  })

  it('raises the budget above what the tree spent', () => {
    const wrapper = mount(AgentTaskAnswer, {
      props: { tenantId: 'tenant-1', task: task({ status: 'waiting_human', spent_usd: 2.4, budget_usd: 2, question: { kind: 'budget', text: 'Hết', at: '' } }), canEdit: true },
      global, shallow: true,
    })
    expect((wrapper.vm as any).$.setupState.budget).toBeGreaterThan(2.4)
  })

  it('counts what the whole tree spent when a sub-task asks for budget', () => {
    const asks = (budget_usd: number, spent_usd: number) => mount(AgentTaskAnswer, {
      props: {
        tenantId: 'tenant-1', canEdit: true, maxBudget: 5,
        task: task({ id: 'child', parent_id: 'root', status: 'waiting_human', spent_usd: 0.4, budget_usd: undefined, question: { kind: 'budget', text: 'Hết', at: '', budget_usd, spent_usd } }),
      },
      global, shallow: true,
    })
    const state = (asks(2, 2.1).vm as any).$.setupState
    expect(state.budget).toBeGreaterThan(2.1)
    expect(state.budget).toBeLessThanOrEqual(5)
    const full = asks(5, 5.1)
    expect(full.find('[data-testid="task-budget-cap"]').exists()).toBe(true)
    expect(full.find('[data-testid="task-raise-budget"]').exists()).toBe(false)
  })
})

describe('AgentTaskDetail', () => {
  it('says why a tree with data the viewer may not see is empty', async () => {
    routes({ '/tenants/tenant-1/agent-tasks/root': { root_id: 'root', tasks: [task({ status: 'succeeded', restricted: true })], events: [], files: [] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-restricted"]').text()).toBe('at_restricted')
    expect(wrapper.text()).not.toContain('at_history')

    routes()
    await wrapper.setProps({ taskId: 'root', tenantId: 'tenant-1' })
    await (wrapper.vm as any).load()
    await flushPromises()
    expect(wrapper.find('[data-testid="task-restricted"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('at_history')
  })
})

describe("work of someone's personal assistant", () => {
  const hidden = task({ title: '', goal: '', status: 'running', restricted: true, assigner: { kind: 'user', id: 'u2', name: 'Tuấn' } })

  it('says whose it is and lets a manager stop it, without its words', async () => {
    routes({ '/tenants/tenant-1/agent-tasks/root': { root_id: 'root', tasks: [hidden], events: [], files: [] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-detail-title"]').text()).toBe('at_private_title')
    expect(wrapper.find('[data-testid="task-restricted"]').text()).toBe('at_restricted_personal')
    expect(wrapper.find('.atd-request').exists()).toBe(false)
    expect(wrapper.find('[data-testid="task-cancel"]').exists()).toBe(true)
    // Once it ended there is nothing left to do: deleting is its owner's.
    routes({ '/tenants/tenant-1/agent-tasks/root': { root_id: 'root', tasks: [{ ...hidden, status: 'succeeded' }], events: [], files: [] } })
    await (wrapper.vm as any).load()
    await flushPromises()
    expect(wrapper.find('[data-testid="task-delete"]').exists()).toBe(false)
  })

  it('has a name in the list when only its owner may read it', async () => {
    routes({ '/tenants/tenant-1/agent-tasks': { tasks: [hidden] } })
    const wrapper = mount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: true }, global, shallow: true })
    await flushPromises()
    expect(wrapper.find('.atp-item-title').text()).toBe('at_private_title')
  })
})

describe('AgentTaskComposer', () => {
  const agent = (id: string) => ({ id, key: id, name: id, description: '', delegates: [], budget_usd: 2 })

  it('gives a task to the chosen agent', async () => {
    mocks.post.mockResolvedValue({ data: { task: task({ status: 'queued' }) } })
    const wrapper = mount(AgentTaskComposer, { props: { tenantId: 'tenant-1', maxBudget: 5, agents: [agent('lead')] }, global, shallow: true })
    const vm = wrapper.vm as any
    expect(vm.form.agent_id).toBe('lead')
    expect(vm.ready).toBe(false)
    const goal = wrapper.find('[data-testid="task-create-goal"]')
    vm.form.goal = '  Lập file đối soát  '
    // Enter alone makes a new line.
    await goal.trigger('keydown', { key: 'Enter' })
    vm.options = true
    await flushPromises()
    // Nor does it send the form from a field of one line.
    for (const field of ['title', 'budget']) {
      const event = new KeyboardEvent('keydown', { key: 'Enter', cancelable: true, bubbles: true })
      wrapper.find(`[data-testid="task-create-${field}"]`).element.dispatchEvent(event)
      expect(event.defaultPrevented, field).toBe(true)
    }
    expect(mocks.post).not.toHaveBeenCalled()
    await goal.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', {
      agent_id: 'lead', title: '', goal: 'Lập file đối soát', expected: '', budget_usd: 0,
    })
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(vm.form.goal).toBe('')

    // The words of an old task may be an AI's: the server hears which task.
    vm.fill(task({ goal: 'Đọc trang này', expected: '' }))
    await vm.submit()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-tasks', {
      agent_id: 'lead', title: '', goal: 'Đọc trang này', expected: '', budget_usd: 0, again_of: 'root',
    })
    expect(vm.form.again_of).toBe('')

    // Work about a conversation stays about it, until the person takes it off.
    const conversation = { id: 'c1', name: 'Lan', channel_name: 'OA', channel_type: 'zalo_oa' }
    vm.fill(task({ goal: 'Trả lời khách', expected: '', conversation }))
    await flushPromises()
    expect(wrapper.find('[data-testid="task-create-conversation"]').exists()).toBe(true)
    await vm.submit()
    expect(mocks.post.mock.lastCall![1]).toMatchObject({ again_of: 'root', conversation_id: 'c1' })
    await flushPromises()
    expect(wrapper.find('[data-testid="task-create-conversation"]').exists()).toBe(false)

    // Above what the person may set: not sent.
    vm.form.goal = 'Lập file'
    vm.form.budget_usd = 6
    expect(vm.ready).toBe(false)
    await flushPromises()
    expect(wrapper.find('[data-testid="task-create-error"]').text()).toBe('at_err_budget')
    vm.form.budget_usd = 5
    vm.form.goal = 'x'.repeat(8001)
    expect(vm.ready).toBe(false)
    vm.form.goal = 'Lập file'
    mocks.post.mockRejectedValueOnce({ response: { status: 409, data: { error: 'agent_task_too_many_open' } } })
    await vm.submit()
    expect(vm.error).toBe('at_err_too_many_open')
    expect(wrapper.emitted('failed')?.[0]).toEqual(['at_err_too_many_open'])
    // What was written stays, to send again.
    expect(vm.form.goal).toBe('Lập file')
  })

  it('follows the agent the page has chosen, and keeps what is written', async () => {
    const wrapper = mount(AgentTaskComposer, { props: { tenantId: 'tenant-1', agents: [agent('lead'), agent('mail')], agentId: 'mail' }, global, shallow: true })
    const vm = wrapper.vm as any
    expect(vm.form.agent_id).toBe('mail')
    expect(wrapper.find('[data-testid="task-create-agent"]').exists()).toBe(false)
    vm.form.goal = 'Lập file'
    await wrapper.setProps({ agentId: '' })
    expect(vm.form).toMatchObject({ agent_id: 'mail', goal: 'Lập file' })
    await wrapper.setProps({ disabled: true })
    expect(vm.ready).toBe(false)
  })

  it('writes in the draft a page holds, so it is there when the box comes back', async () => {
    const draft = reactive(emptyDraft())
    const props = { tenantId: 'tenant-1', agents: [agent('lead'), agent('mail')], draft }
    const first = mount(AgentTaskComposer, { props, global, shallow: true })
    Object.assign((first.vm as any).form, { agent_id: 'mail', goal: 'Viết dở' })
    // Sent on a slow network, then the page shows something else.
    let answer!: (value: unknown) => void
    mocks.post.mockReturnValueOnce(new Promise(resolve => { answer = resolve }))
    const sent = (first.vm as any).submit()
    first.unmount()
    // Back, before the agents are known again.
    const again = mount(AgentTaskComposer, { props: { ...props, agents: [] }, global, shallow: true })
    await again.setProps({ agents: props.agents })
    const vm = again.vm as any
    expect(vm.form).toMatchObject({ agent_id: 'mail', goal: 'Viết dở' })
    expect(vm.unsent).toBe(true)
    expect(vm.ready).toBe(false) // not a second time
    answer({ data: { task: task({ status: 'queued' }) } })
    await sent
    expect(vm.form).toMatchObject({ agent_id: 'mail', goal: '', sending: false })
  })
})

describe('files with a task', () => {
  const agents = [{ id: 'mine', key: 'mine', name: 'Trợ lý', description: '', delegates: [], budget_usd: 2 }]
  const file = (name: string, size = 10) => {
    const f = new File(['x'], name)
    Object.defineProperty(f, 'size', { value: size })
    return f
  }

  it('sends them as a form, for personal assistants only', async () => {
    mocks.post.mockResolvedValue({ data: { task: task({ status: 'queued' }) } })
    for (const allowFiles of [true, false]) {
      const wrapper = mount(AgentTaskComposer, { props: { tenantId: 'tenant-1', agents, allowFiles }, global, shallow: true })
      const state = (wrapper.vm as any).$.setupState
      expect(wrapper.findComponent(TaskAttachments).exists()).toBe(allowFiles)
      const write = () => Object.assign(state.form, { goal: 'Đối chiếu', files: [file('a.xlsx'), file('b.pdf')] })
      write()
      await state.submit()
      expect(state.form.files).toEqual([]) // the next task starts without them
      const [url, body, config] = mocks.post.mock.lastCall!
      expect(url).toBe('/tenants/tenant-1/agent-tasks')
      if (!allowFiles) {
        expect(body).toEqual({ agent_id: 'mine', title: '', goal: 'Đối chiếu', expected: '', budget_usd: 0 })
        continue
      }
      expect(JSON.parse(body.get('task'))).toEqual({ agent_id: 'mine', title: '', goal: 'Đối chiếu', expected: '', budget_usd: 0 })
      expect(body.getAll('files').map((f: File) => f.name)).toEqual(['a.xlsx', 'b.pdf'])
      expect(config).toEqual({ headers: { 'Content-Type': 'multipart/form-data' } })

      // Refused: the files stay, to change and send again.
      write()
      mocks.post.mockRejectedValueOnce({ response: { status: 400, data: { error: 'agent_task_file_refused', reason: 'no_text', file: 'b.pdf' } } })
      await state.submit()
      expect(state.error).toBe('at_file_err_no_text')
      expect(state.form.files).toHaveLength(2)
      mocks.post.mockRejectedValueOnce({ response: { status: 413, data: '<html>' } })
      await state.submit()
      expect(state.error).toBe('at_file_err_count')

      // Saved again in Excel after it was chosen: the browser reads it no more.
      const calls = mocks.post.mock.calls.length
      vi.spyOn(state.form.files[1], 'slice').mockReturnValue({ arrayBuffer: () => Promise.reject(new Error('NotReadableError')) } as unknown as Blob)
      await state.submit()
      expect(state.error).toBe('at_file_err_changed')
      expect(mocks.post.mock.calls).toHaveLength(calls)
    }
  })

  it('takes the files an assistant reads, within the limits', async () => {
    const wrapper = mount(TaskAttachments, { props: { modelValue: [] as File[], 'onUpdate:modelValue': (files: File[]) => wrapper.setProps({ modelValue: files }) }, global, shallow: true })
    const input = wrapper.get('[data-testid="task-attach-input"]')
    const choose = async (...files: File[]) => {
      Object.defineProperty(input.element, 'files', { value: files, configurable: true })
      await input.trigger('change')
      return { names: wrapper.props('modelValue').map(f => f.name), error: wrapper.find('[data-testid="task-attach-error"]').exists() && wrapper.get('[data-testid="task-attach-error"]').text() }
    }
    const a = file('a.XLSX')
    expect(await choose(a, file('b.csv'))).toEqual({ names: ['a.XLSX', 'b.csv'], error: false })
    expect(await choose(a)).toEqual({ names: ['a.XLSX', 'b.csv'], error: false })
    expect(await choose(file('c.doc'))).toEqual({ names: ['a.XLSX', 'b.csv'], error: 'at_file_err_type' })
    expect(await choose(file('c.pdf', 5 * 1024 * 1024 + 1))).toEqual({ names: ['a.XLSX', 'b.csv'], error: 'at_file_err_size' })
    expect((await choose(file('c.pdf'), file('d.pdf'), file('e.pdf'), file('f.pdf')))).toEqual({ names: ['a.XLSX', 'b.csv', 'c.pdf', 'd.pdf', 'e.pdf'], error: 'at_file_err_count' })
    ;(wrapper.vm as any).$.setupState.remove(0)
    await flushPromises()
    expect(wrapper.props('modelValue')).toHaveLength(4)
  })

  // A chip that was closed hides itself: the file left must have its own.
  it('shows the file left when its namesake is removed', async () => {
    const [old, fresh] = [1, 2].map(lastModified => new File(['x'], 'a.csv', { lastModified }))
    const wrapper = mount(TaskAttachments, { props: { modelValue: [old, fresh] }, global, shallow: true })
    const left = wrapper.get('[data-testid="task-attached-1"]').element
    await wrapper.setProps({ modelValue: [fresh] })
    expect(wrapper.get('[data-testid="task-attached-0"]').element).toBe(left)
  })

  it('counts them as unsent, and says they are not copied when a task is given again', async () => {
    const box = mount(AgentTaskComposer, { props: { tenantId: 'tenant-1', agents, allowFiles: true }, global, shallow: true })
    const state = (box.vm as any).$.setupState
    expect(state.unsent).toBe(false)
    state.form.files = [file('a.csv')]
    expect(state.unsent).toBe(true)
    state.fill(task())
    expect(state.form.files).toEqual([])

    routes({ '/tenants/tenant-1/agent-tasks/root': { ...tree, tasks: [task({ status: 'failed' })], files: [{ ...tree.files[0], uploaded: true }] } })
    const wrapper = mount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true, takers: ['lead'] }, global, shallow: true })
    await flushPromises()
    await wrapper.find('[data-testid="task-again"]').trigger('click')
    expect(wrapper.emitted('notify')?.[0]).toEqual(['at_again_files'])
    expect(wrapper.emitted('again')).toHaveLength(1)
  })

  it('shows them apart from the files agents made', async () => {
    routes({ '/tenants/tenant-1/agent-tasks/root': { ...tree, files: [...tree.files, { ...tree.files[0], id: 'f0', name: 'bang-ke.csv', uploaded: true }] } })
    const wrapper = shallowMount(AgentTaskDetail, { props: { tenantId: 'tenant-1', taskId: 'root', canEdit: true }, global })
    await flushPromises()
    expect(wrapper.get('[data-testid="at_files_given"]').find('[data-testid="task-file-f0"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="at_files"]').find('[data-testid="task-file-f0"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="at_files"]').find('[data-testid="task-file-f1"]').exists()).toBe(true)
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
    const panel = () => wrapper.findComponent(AgentTasksPanel).props()
    // Their own work has its page, for those who have it; what they write stays through other tabs.
    expect(panel().ownElsewhere).toBeUndefined()
    useAuthStore().user = { id: 'u1' } as any
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agent_management: 'r', personal_assistants: 'r' } }
    await flushPromises()
    expect(panel().ownElsewhere).toBe('u1')
    panel().draft!.goal = 'Viết dở'
    for (const tab of ['channels', 'tasks']) {
      ;(wrapper.vm as any).tab = tab
      await flushPromises()
    }
    expect(panel().draft!.goal).toBe('Viết dở')
    ;(wrapper.vm as any).$.setupState.openSession('run:abc')
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'sessions', session: 'run:abc', task: undefined } })
  })
})
