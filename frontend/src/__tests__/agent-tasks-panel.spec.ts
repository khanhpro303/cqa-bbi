// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import AgentTaskDetail from '../components/agent-tasks/AgentTaskDetail.vue'
import AgentTaskAnswer from '../components/agent-tasks/AgentTaskAnswer.vue'
import SaveToInstructions from '../components/my-assistants/SaveToInstructions.vue'
import AgentTaskCreateDialog from '../components/agent-tasks/AgentTaskCreateDialog.vue'
import TaskAttachments from '../components/agent-tasks/TaskAttachments.vue'
import AgentTaskLimitsDialog from '../components/agent-tasks/AgentTaskLimitsDialog.vue'
import AgentTaskSession from '../components/agent-tasks/AgentTaskSession.vue'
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

  it('hides giving tasks without the edit grant', async () => {
    routes()
    const wrapper = shallowMount(AgentTasksPanel, { props: { tenantId: 'tenant-1', canEdit: false }, global })
    await flushPromises()
    expect(wrapper.find('[data-testid="tasks-create"]').exists()).toBe(false)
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
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks', { params: { status: 'open', limit: 30, scope: 'personal' } })
    expect(mocks.get.mock.calls.some(([url]) => String(url).endsWith('/inbox'))).toBe(false)
    expect(vm.inbox).toEqual([])
    expect(vm.selectedId).toBe('')
    expect(wrapper.find('[data-testid="tasks-create"]').exists()).toBe(false)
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
    expect(wrapper.find('[data-testid="task-node-root"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="task-node-child"]').exists()).toBe(true)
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
      props: { modelValue: false, tenantId: 'tenant-1', maxBudget: 5, agents: [{ id: 'lead', key: 'truong-nhom', name: 'Trưởng nhóm', description: '', delegates: [], budget_usd: 2 }] },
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

    // Above what the person may set: not sent.
    state.form.goal = 'Lập file'
    state.form.budget_usd = 6
    expect(state.ready).toBe(false)
    state.form.budget_usd = 5
    mocks.post.mockRejectedValueOnce({ response: { status: 409, data: { error: 'agent_task_too_many_open' } } })
    await state.submit()
    expect(state.error).toBe('at_err_too_many_open')
  })

  it('starts with the agent it was opened for', async () => {
    const agents = ['lead', 'mail'].map(id => ({ id, key: id, name: id, description: '', delegates: [], budget_usd: 2 }))
    const wrapper = mount(AgentTaskCreateDialog, { props: { modelValue: false, tenantId: 'tenant-1', agents, agentId: 'mail' }, global, shallow: true })
    await wrapper.setProps({ modelValue: true })
    expect((wrapper.vm as any).$.setupState.form.agent_id).toBe('mail')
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
      const wrapper = mount(AgentTaskCreateDialog, { props: { modelValue: false, tenantId: 'tenant-1', agents, allowFiles }, global, shallow: true })
      await wrapper.setProps({ modelValue: true })
      const state = (wrapper.vm as any).$.setupState
      expect(wrapper.findComponent(TaskAttachments).exists()).toBe(allowFiles)
      state.form.goal = 'Đối chiếu'
      state.files = [file('a.xlsx'), file('b.pdf')]
      await state.submit()
      const [url, body, config] = mocks.post.mock.lastCall!
      expect(url).toBe('/tenants/tenant-1/agent-tasks')
      if (!allowFiles) {
        expect(body).toEqual({ agent_id: 'mine', title: '', goal: 'Đối chiếu', expected: '', budget_usd: 0 })
        continue
      }
      expect(JSON.parse(body.get('task'))).toEqual({ agent_id: 'mine', title: '', goal: 'Đối chiếu', expected: '', budget_usd: 0 })
      expect(body.getAll('files').map((f: File) => f.name)).toEqual(['a.xlsx', 'b.pdf'])
      expect(config).toEqual({ headers: { 'Content-Type': 'multipart/form-data' } })

      mocks.post.mockRejectedValueOnce({ response: { status: 400, data: { error: 'agent_task_file_refused', reason: 'no_text', file: 'b.pdf' } } })
      await state.submit()
      expect(state.error).toBe('at_file_err_no_text')
      mocks.post.mockRejectedValueOnce({ response: { status: 413, data: '<html>' } })
      await state.submit()
      expect(state.error).toBe('at_file_err_count')

      // Saved again in Excel after it was chosen: the browser reads it no more.
      const calls = mocks.post.mock.calls.length
      vi.spyOn(state.files[1], 'slice').mockReturnValue({ arrayBuffer: () => Promise.reject(new Error('NotReadableError')) } as unknown as Blob)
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
    ;(wrapper.vm as any).$.setupState.openSession('run:abc')
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'sessions', session: 'run:abc', task: undefined } })
  })
})
