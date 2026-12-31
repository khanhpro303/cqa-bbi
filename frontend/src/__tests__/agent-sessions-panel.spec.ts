// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AgentSessionsPanel from '../components/agent-sessions/AgentSessionsPanel.vue'
import SessionTimeline from '../components/agent-sessions/SessionTimeline.vue'
import SessionDetail from '../components/agent-sessions/SessionDetail.vue'
import SessionRetentionDialog from '../components/agent-sessions/SessionRetentionDialog.vue'
import SessionReviewDialog from '../components/agent-sessions/SessionReviewDialog.vue'
import SessionDeleteMatchingDialog from '../components/agent-sessions/SessionDeleteMatchingDialog.vue'
import AIAgents from '../views/AIAgents.vue'
import { useAuthStore } from '../stores/auth'
import {
  argsPreview, groupTimeline, humanize, planProgress, toolLabel, transcript, workLink, type Translator,
} from '../components/agent-sessions/sessionFormat'
import type { AgentSession, SessionEvent } from '../components/agent-sessions/types'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  request: vi.fn(),
  put: vi.fn(),
  del: vi.fn(),
  replace: vi.fn(),
  live: vi.fn(),
  route: { name: 'ai-agents', params: { tenantId: 'tenant-1' }, query: {} as Record<string, string>, path: '/tenant-1/ai-agents' },
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post, request: mocks.request, put: mocks.put, delete: mocks.del } }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: mocks.live }))
vi.mock('vue-router', () => ({
  useRoute: () => mocks.route,
  useRouter: () => ({ replace: mocks.replace }),
  createRouter: vi.fn(),
  createWebHistory: vi.fn(),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => false }) }))

const tr: Translator = { t: key => key, te: () => false }
// The parts of the panel and of an open run are drawn; what they are made of is not.
const parts = { SessionListHead: false, SessionList: false, SessionRow: false, SessionFacts: false, SessionDock: false, SmoothFold: false }
const global = { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true, stubs: parts }

const agent = {
  id: 'agent-1', key: 'support', name: 'CSKH', description: '', audience: 'all', runtime: 'native',
  provider: 'openai', model: 'gpt-test', langflow_flow_id: '', tools: [], knowledge_tags: [], options: {}, is_active: true,
}

function session(overrides: Partial<AgentSession> = {}): AgentSession {
  return {
    id: 'run:abc', source: 'chat', runtime: 'native', status: 'succeeded', title: 'Đơn DH1 giao chưa?',
    agent: { id: 'agent-1', key: 'support', name: 'CSKH', model: 'openai/gpt-test' },
    requester: { id: 's:1', name: 'Lan', kind: 'staff' }, group: { id: 'g1', name: 'Nhóm Đại lý A' },
    works: [{ id: '7c9e6679-7425-40de-944b-e07fc1f90ae7', kind: 'complaint', title: 'Giao trễ', code: 'KN-1' }],
    tool_calls: 2, tool_errors: 0, started_at: '2026-12-17T01:00:00Z', updated_at: '2026-12-17T01:00:05Z',
    ...overrides,
  }
}

const browserSession = session({
  id: 'browser:task-1', source: 'browser', status: 'waiting', title: 'Gửi báo cáo', works: [], tool_calls: 3,
  target: { url: 'https://portal.example.com/report' },
  plan: [
    { key: 'r1p1', title: 'Mở báo cáo cũ', status: 'superseded' },
    { key: 'r2p1', title: 'Mở báo cáo', status: 'succeeded' },
    { key: 'r2p2', title: 'Bấm gửi', status: 'in_progress', current: true },
  ],
  actions: [
    { key: 'approve', style: 'primary', method: 'POST', path: '/browser-tasks/task-1/approval', body: { approval_id: 'a1', decision: 'approve' } },
    { key: 'reject', style: 'danger', method: 'POST', path: '/browser-tasks/task-1/approval', body: { approval_id: 'a1', decision: 'reject' } },
  ],
})

const browserEvents: SessionEvent[] = [
  { id: '1', at: '2026-12-17T01:00:00Z', kind: 'request', text: 'Gửi báo cáo', input: { entry_url: 'https://portal.example.com/report' } },
  { id: '2', at: '2026-12-17T01:00:01Z', kind: 'tool', tool: 'browser_snapshot', status: 'ok', step: 'r1p1' },
  { id: '3', at: '2026-12-17T01:00:02Z', kind: 'plan', input: [{ goal: 'Mở báo cáo' }, { goal: 'Bấm gửi' }] },
  { id: '4', at: '2026-12-17T01:00:03Z', kind: 'tool', tool: 'browser_navigate', status: 'ok', step: 'r2p1' },
  { id: '5', at: '2026-12-17T01:00:04Z', kind: 'check', status: 'ok', name: 'verified_ai', step: 'r2p1', text: 'Mở báo cáo' },
  { id: '6', at: '2026-12-17T01:00:05Z', kind: 'approval', tool: 'browser_click', status: 'waiting', step: 'r2p2', input: { ref: 'e2' }, output: 'Nút Gửi', text: 'https://portal.example.com/report' },
]

function page(sessions: AgentSession[], next: unknown = null) {
  return { data: { sessions, next, sources: [{ key: 'chat' }, { key: 'console' }, { key: 'browser', can_create: true }] } }
}

const mountOptions = { props: { tenantId: 'tenant-1', agents: [agent] as any[], canEdit: true, canReview: true }, global }

beforeEach(() => {
  vi.useFakeTimers()
  const storage = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
    removeItem: (key: string) => storage.delete(key),
  })
  mocks.get.mockReset()
  mocks.post.mockReset()
  mocks.request.mockReset()
  mocks.put.mockReset()
  mocks.del.mockReset()
  mocks.replace.mockReset()
  mocks.live.mockReset()
  mocks.route.query = {}
})

afterEach(() => {
  vi.useRealTimers()
})

describe('session format helpers', () => {
  it('names tools and arguments without per-tool code', () => {
    const labels: Translator = { t: key => `label:${key}`, te: key => key === 'ag_tool_lookup_order' }
    expect(toolLabel('lookup_order', labels)).toBe('label:ag_tool_lookup_order')
    expect(toolLabel('brand_new_tool', labels)).toBe('Brand new tool')
    expect(humanize('needs_review')).toBe('Needs review')
    expect(argsPreview('{"order_code":"DH1","limit":5,"empty":""}')).toBe('order_code: "DH1", limit: 5')
    expect(argsPreview({ items: [1, 2], filter: { a: 1 } })).toBe('items: [2], filter: {…}')
  })

  it('folds browser events under the step they served and keeps order', () => {
    const blocks = groupTimeline(browserEvents, browserSession.plan)
    expect(blocks.map(block => block.type === 'step' ? `step:${block.item?.title}:${block.events.length}` : `event:${block.event.kind}`)).toEqual([
      'event:request', 'step:Mở báo cáo cũ:1', 'event:plan', 'step:Mở báo cáo:2', 'step:Bấm gửi:1',
    ])
    // Superseded steps keep their name in the transcript but not in the progress.
    expect(planProgress(browserSession.plan)).toEqual({ done: 1, total: 2 })
  })

  it('adds the request and answer when trimmed events lack them', () => {
    const rows = transcript(session({ brief: 'Hỏi đơn', answer: 'Đã giao' }), [{ id: '9', at: '', kind: 'tool', tool: 'lookup_order' }])
    expect(rows.map(row => row.kind)).toEqual(['request', 'tool', 'answer'])
    expect(workLink('t1', { id: 'c1', kind: 'internal_work', title: '' })).toBe('/t1/chat-memory?tab=internal-work&case=c1')
  })
})

describe('Agent sessions panel', () => {
  it('lists sessions from every source and opens one with its transcript', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/agent-sessions')) return page([session(), browserSession])
      return { data: { session: session({ brief: 'Đơn DH1 giao chưa?', answer: 'Đã giao' }), events: [] } }
    })
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions', { params: expect.objectContaining({ limit: 30 }) })
    expect(wrapper.find('[data-testid="session-run:abc"]').text()).toContain('Đơn DH1 giao chưa?')
    expect(wrapper.find('[data-testid="session-run:abc"]').text()).toContain('Nhóm Đại lý A')
    expect(wrapper.find('[data-testid="sessions-create-browser"]').exists()).toBe(true)

    await wrapper.find('[data-testid="session-run:abc"]').trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/run%3Aabc')
    expect(mocks.replace).toHaveBeenCalledWith({ query: { session: 'run:abc' } })
    expect((wrapper.vm as any).detail.session.answer).toBe('Đã giao')
    wrapper.unmount()
  })

  it('sends filters to the API and pages with the cursor', async () => {
    mocks.get.mockResolvedValue(page([session()], { at: '2026-12-17T01:00:05Z', id: 'run:abc' }))
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any

    vm.filters.source = 'browser'
    vm.filters.state = 'attention'
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions', {
      params: expect.objectContaining({ source: 'browser', state: 'attention', limit: 30 }),
    })

    vm.filters.q = 'DH1'
    await vi.advanceTimersByTimeAsync(400)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions', { params: expect.objectContaining({ q: 'DH1' }) })

    mocks.get.mockResolvedValueOnce(page([session({ id: 'run:older' })]))
    await vm.loadMore()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions', {
      params: expect.objectContaining({ before: '2026-12-17T01:00:05Z', before_id: 'run:abc' }),
    })
    expect(vm.sessions.map((s: AgentSession) => s.id)).toEqual(['run:abc', 'run:older'])
    expect(vm.next).toBe(null)
    wrapper.unmount()
  })

  it('runs the action the session offers and refreshes on a conflict', async () => {
    mocks.route.query = { session: 'browser:task-1' }
    mocks.get.mockImplementation(async (url: string) => (url.endsWith('/agent-sessions')
      ? page([browserSession])
      : { data: { session: browserSession, events: browserEvents } }))
    const notify = vi.fn()
    const wrapper = shallowMount(AgentSessionsPanel, { ...mountOptions, attrs: { onNotify: notify } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.detail.session.id).toBe('browser:task-1')

    mocks.request.mockResolvedValueOnce({ data: {} })
    await vm.act(browserSession.actions![0], '')
    expect(mocks.request).toHaveBeenCalledWith({
      method: 'POST', url: '/tenants/tenant-1/browser-tasks/task-1/approval', data: { approval_id: 'a1', decision: 'approve' },
    })
    expect(notify).toHaveBeenLastCalledWith('as_action_done', 'success')

    const acknowledge = { key: 'acknowledge', method: 'POST', path: '/browser-tasks/task-1/review', body: { decision: 'acknowledge' }, input: { field: 'note', max: 160, required: true } }
    await vm.act(acknowledge, '')
    expect(mocks.request).toHaveBeenCalledTimes(1)
    const reads = mocks.get.mock.calls.length
    mocks.request.mockRejectedValueOnce({ response: { status: 409 } })
    await vm.act(acknowledge, 'Đã kiểm tra')
    expect(mocks.request).toHaveBeenLastCalledWith({
      method: 'POST', url: '/tenants/tenant-1/browser-tasks/task-1/review', data: { decision: 'acknowledge', note: 'Đã kiểm tra' },
    })
    expect(notify).toHaveBeenLastCalledWith('as_action_conflict', 'warning')
    expect(mocks.get.mock.calls.length).toBeGreaterThan(reads)
    wrapper.unmount()
  })

  it('polls only while a session moves and stops after unmount', async () => {
    mocks.get.mockResolvedValue(page([session({ status: 'running', group: undefined })]))
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    expect(mocks.live).toHaveBeenCalledWith(expect.any(Function), 'agent_sessions_updated', expect.any(Function))
    expect(mocks.get).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(5000)
    expect(mocks.get).toHaveBeenCalledTimes(2)

    mocks.get.mockResolvedValue(page([session({ group: undefined })]))
    await vi.advanceTimersByTimeAsync(5000)
    const settled = mocks.get.mock.calls.length
    await vi.advanceTimersByTimeAsync(15000)
    expect(mocks.get).toHaveBeenCalledTimes(settled)

    mocks.get.mockResolvedValue(page([session({ status: 'running', group: undefined })]))
    await (wrapper.vm as any).loadList(true)
    const before = mocks.get.mock.calls.length
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(15000)
    expect(mocks.get).toHaveBeenCalledTimes(before)
  })

  it('opens a new browser task in the same view', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/agent-sessions')) return page([])
      if (url.endsWith('/browser-tasks')) return { data: { tasks: [], agents: [{ agent_id: 'agent-1', entries: ['https://portal.example.com/report'] }] } }
      return { data: { session: { ...browserSession, group: undefined }, events: [] } }
    })
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    vm.openCreate()
    await flushPromises()
    expect(vm.createDialog).toBe(true)
    expect(vm.grants).toHaveLength(1)
    expect(vm.configSubtitle(agent)).toBe('Native · as_config_granted')

    await vm.onCreated('task-1')
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions/browser%3Atask-1')
    expect(vm.selectedId).toBe('browser:task-1')
    wrapper.unmount()
  })

  it('keeps pages loaded past a refresh and survives a cleared search', async () => {
    const at = (minutes: number) => new Date(Date.UTC(2026, 11, 17, 2, 0) - minutes * 60000).toISOString()
    const rows = Array.from({ length: 100 }, (_, i) => session({ id: `run:${String(i).padStart(3, '0')}`, updated_at: at(i) }))
    mocks.get.mockResolvedValueOnce(page(rows.slice(0, 30), { at: rows[29].updated_at, id: rows[29].id }))
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    mocks.get.mockResolvedValueOnce(page(rows.slice(30, 60), { at: rows[59].updated_at, id: rows[59].id }))
    await vm.loadMore()
    mocks.get.mockResolvedValueOnce(page(rows.slice(60, 100), { at: rows[99].updated_at, id: rows[99].id }))
    await vm.loadMore()
    mocks.get.mockResolvedValueOnce(page([session({ id: 'run:older', updated_at: at(200) })], null))
    await vm.loadMore()
    expect(vm.sessions).toHaveLength(101)

    // A live refresh reads the newest 100 (one new run on top).
    const fresh = session({ id: 'run:new', updated_at: at(-1) })
    mocks.get.mockResolvedValueOnce(page([fresh, ...rows.slice(0, 99)], { at: rows[98].updated_at, id: rows[98].id }))
    await vm.loadList(true)
    expect(vm.sessions.map((row: AgentSession) => row.id).slice(0, 2)).toEqual(['run:new', 'run:000'])
    expect(vm.sessions.map((row: AgentSession) => row.id).slice(-2)).toEqual(['run:099', 'run:older'])
    expect(vm.next).toBe(null)

    // More new runs than the refresh reads: no tail, the API cursor instead.
    const burst = Array.from({ length: 100 }, (_, i) => session({ id: `run:b${String(i).padStart(3, '0')}`, updated_at: at(-10 - i) }))
    mocks.get.mockResolvedValueOnce(page(burst, { at: burst[99].updated_at, id: burst[99].id }))
    await vm.loadList(true)
    expect(vm.sessions).toHaveLength(100)
    expect(vm.next).toEqual({ at: burst[99].updated_at, id: burst[99].id })

    mocks.get.mockResolvedValue(page([]))
    vm.filters.q = null
    await vi.advanceTimersByTimeAsync(400)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions', { params: expect.objectContaining({ q: undefined }) })
    expect(wrapper.find('[data-testid="sessions-empty"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('deletes the picked sessions the server lets go and keeps the rest', async () => {
    const done = session({ id: 'run:done', deletable: true })
    const done2 = session({ id: 'browser:t2', source: 'browser', deletable: true })
    const running = session({ id: 'run:live', status: 'running' })
    mocks.get.mockResolvedValue(page([done, done2, running]))
    const notify = vi.fn()
    const wrapper = shallowMount(AgentSessionsPanel, { ...mountOptions, attrs: { onNotify: notify } })
    await flushPromises()
    const vm = wrapper.vm as any

    vm.startSelect('delete')
    await flushPromises()
    await wrapper.find('[data-testid="session-run:live"]').trigger('click')
    expect(vm.selected).toEqual([])
    expect(vm.selectedId).toBe('')
    vm.selectAll()
    expect(vm.selected).toEqual(['run:done', 'browser:t2'])

    vm.askDelete(vm.selected)
    mocks.post.mockResolvedValueOnce({ data: { deleted: ['run:done'], kept: 1 } })
    mocks.get.mockResolvedValue(page([done2, running]))
    await vm.deleteIds()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/delete', { ids: ['run:done', 'browser:t2'] })
    expect(notify).toHaveBeenLastCalledWith('as_deleted_kept', 'warning')
    expect(vm.sessions.map((row: AgentSession) => row.id)).toEqual(['browser:t2', 'run:live'])
    expect(vm.confirmIds).toEqual([])
    wrapper.unmount()
  })

  it('sends the picked sessions to the AI review and opens one it cites', async () => {
    // Seen but not the viewer's to delete: it can still be reviewed.
    const first = session({ id: 'run:first', deletable: false })
    const second = session({ id: 'run:second', deletable: true })
    const live = session({ id: 'run:live', status: 'running' })
    mocks.get.mockResolvedValue(page([first, live, browserSession]))
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    const vm = wrapper.vm as any
    await wrapper.find('[data-testid="sessions-review-mode"]').trigger('click')
    expect(wrapper.find('[data-testid="sessions-delete-selected"]').exists()).toBe(false)
    await wrapper.find('[data-testid="session-run:live"]').trigger('click')
    await wrapper.find('[data-testid="session-browser:task-1"]').trigger('click')
    expect(vm.selected).toEqual([])
    await wrapper.find('[data-testid="session-run:first"]').trigger('click')

    // A search takes the first pick off the list; it stays picked.
    mocks.get.mockResolvedValue(page([second]))
    vm.filters.q = 'second'
    await vi.advanceTimersByTimeAsync(400)
    await flushPromises()
    // "Select all" adds the rows shown, and pressed again takes only them off.
    const all = wrapper.find('[data-testid="sessions-select-all"]')
    await all.trigger('click')
    expect(vm.selected).toEqual(['run:first', 'run:second'])
    await all.trigger('click')
    expect(vm.selected).toEqual(['run:first'])
    await wrapper.find('[data-testid="session-run:second"]').trigger('click')
    await wrapper.find('[data-testid="sessions-review-selected"]').trigger('click')
    const dialog = wrapper.findComponent(SessionReviewDialog)
    expect(dialog.props('modelValue')).toBe(true)
    expect((dialog.props('sessions') as AgentSession[]).map(row => row.id)).toEqual(['run:first', 'run:second'])

    mocks.get.mockResolvedValue({ data: { session: second, events: [] } })
    dialog.vm.$emit('open', 'run:second')
    await flushPromises()
    expect(vm.selecting).toBe(false)
    expect(vm.selectedId).toBe('run:second')

    vm.reviewDialog = false
    vm.askReview([])
    vm.askReview(Array.from({ length: 11 }, () => first))
    expect(vm.reviewDialog).toBe(false)
    wrapper.unmount()

    // Without the right to read the AI Engine rules there is no review.
    mocks.get.mockResolvedValue(page([first]))
    const editor = shallowMount(AgentSessionsPanel, { props: { ...mountOptions.props, canReview: false }, global })
    await flushPromises()
    expect(editor.find('[data-testid="sessions-review-mode"]').exists()).toBe(false)
    expect(editor.findComponent(SessionReviewDialog).exists()).toBe(false)
    editor.unmount()
  })

  it('deletes the open session from its detail and closes it', async () => {
    const done = session({ id: 'run:done', deletable: true })
    mocks.route.query = { session: 'run:done' }
    mocks.get.mockImplementation(async (url: string) => (url.endsWith('/agent-sessions') ? page([done]) : { data: { session: done, events: [] } }))
    const notify = vi.fn()
    const wrapper = shallowMount(AgentSessionsPanel, { ...mountOptions, attrs: { onNotify: notify } })
    await flushPromises()
    const vm = wrapper.vm as any
    wrapper.findComponent(SessionDetail).vm.$emit('delete')
    expect(vm.confirmIds).toEqual(['run:done'])

    mocks.del.mockResolvedValueOnce({ data: { deleted: ['run:done'] } })
    mocks.get.mockImplementation(async () => page([]))
    await vm.deleteIds()
    expect(mocks.del).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/run%3Adone')
    expect(notify).toHaveBeenLastCalledWith('as_deleted', 'success')
    expect(vm.selectedId).toBe('')
    expect(vm.sessions).toEqual([])

    // A run that started again in between: the server says no, nothing goes.
    mocks.get.mockResolvedValue(page([done]))
    await vm.loadList()
    vm.askDelete(['run:done'])
    mocks.del.mockRejectedValueOnce({ response: { status: 409 } })
    await vm.deleteIds()
    expect(notify).toHaveBeenLastCalledWith('as_delete_not_allowed', 'warning')
    expect(vm.sessions.map((row: AgentSession) => row.id)).toEqual(['run:done'])
    wrapper.unmount()
  })

  it('hands the list filters to delete-by-filter and reloads after it', async () => {
    mocks.get.mockResolvedValue(page([session({ deletable: true })]))
    const notify = vi.fn()
    const wrapper = shallowMount(AgentSessionsPanel, { ...mountOptions, attrs: { onNotify: notify } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.filters.source = 'chat'
    vm.filters.agent = 'agent-1'
    await flushPromises()
    expect(vm.filterParams()).toEqual({ source: 'chat', agent: 'agent-1', state: undefined, q: undefined })
    expect(vm.scopeLabels).toEqual(['Chat', 'CSKH'])
    const reads = mocks.get.mock.calls.length
    await vm.onDeletedMatching(12, true)
    expect(notify).toHaveBeenLastCalledWith('as_deleted_more', 'success')
    expect(mocks.get.mock.calls.length).toBeGreaterThan(reads)
    wrapper.unmount()
  })

  it('says when a linked session is gone', async () => {
    mocks.route.query = { session: 'run:gone' }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/agent-sessions')) return page([])
      throw { response: { status: 404 } }
    })
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    expect((wrapper.vm as any).detailError).toBe('as_not_found')
    // On a phone the list is hidden: the way back stays on screen.
    await wrapper.find('[data-testid="sessions-back"]').trigger('click')
    expect((wrapper.vm as any).selectedId).toBe('')
    wrapper.unmount()
  })
})

describe('Session transcript', () => {
  it('draws calls, steps and approvals like a coding agent transcript', () => {
    const wrapper = mount(SessionTimeline, { props: { session: browserSession, events: browserEvents, tr, locale: 'vi-VN' }, global })
    expect(wrapper.find('[data-testid="ev-request"]').text()).toContain('Gửi báo cáo')
    expect(wrapper.find('[data-testid="tl-step-r1p1"]').text()).toContain('as_step_old')
    expect(wrapper.find('[data-testid="tl-step-r2p1"]').text()).toContain('Mở báo cáo')
    expect(wrapper.find('[data-testid="tl-step-r2p1"]').text()).toContain('browser_navigate')
    expect(wrapper.find('[data-testid="tl-step-r2p2"]').text()).toContain('Nút Gửi')
  })

  it('shows a tool call with its arguments and folded result', async () => {
    const events: SessionEvent[] = [
      { id: '1', at: '2026-12-17T01:00:00Z', kind: 'request', text: 'Đơn DH1 giao chưa?' },
      { id: '2', at: '2026-12-17T01:00:01Z', kind: 'thinking', text: 'Cần tra đơn trước.' },
      { id: '3', at: '2026-12-17T01:00:02Z', kind: 'tool', tool: 'lookup_order', status: 'ok', duration_ms: 1200, input: { order_code: 'DH1' }, output: '{"status":"delivered"}' },
      { id: '4', at: '2026-12-17T01:00:03Z', kind: 'answer', text: 'Đơn đã giao.' },
    ]
    const wrapper = mount(SessionTimeline, { props: { session: session(), events, tr, locale: 'vi-VN' }, global })
    const tool = wrapper.find('[data-testid="ev-tool"]')
    expect(tool.text()).toContain('lookup_order(order_code: "DH1")')
    expect(tool.text()).toContain('1.2s')
    expect(tool.text()).toContain('delivered')
    await tool.find('button').trigger('click')
    expect(tool.find('pre').text()).toContain('"order_code": "DH1"')
    expect(wrapper.find('[data-testid="ev-thinking"]').text()).toContain('Cần tra đơn trước.')
    expect(wrapper.find('[data-testid="ev-answer"]').text()).toContain('Đơn đã giao.')
  })

  it('shows which version of the setup the run had', () => {
    const run = session()
    const wrapper = shallowMount(SessionDetail, {
      props: { tenantId: 'tenant-1', session: { ...run, agent: { ...run.agent, setup: '0a1b2c3d4e5f60718293a4b5c6d7e8f9' } }, events: [], tr, locale: 'vi-VN' },
      global,
    })
    expect(wrapper.find('[data-testid="fact-setup"]').text()).toBe('0a1b2c3d')
  })

  it('shows who asked, from which group and for which work', () => {
    const wrapper = shallowMount(SessionDetail, {
      props: { tenantId: 'tenant-1', session: session({ customer_code: 'KH01' }), events: [], tr, locale: 'vi-VN' },
      global,
    })
    expect(wrapper.find('[data-testid="fact-requester"]').text()).toContain('Lan')
    expect(wrapper.find('[data-testid="fact-group"]').text()).toContain('Nhóm Đại lý A')
    expect(wrapper.find('[data-testid="fact-customer"]').text()).toContain('KH01')
    // A run recorded without its setup does not show a version.
    expect(wrapper.find('[data-testid="fact-setup"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="session-work-7c9e6679-7425-40de-944b-e07fc1f90ae7"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="session-actions"]').exists()).toBe(false)
  })
})

describe('the photo of who asked', () => {
  const zalo = session({ channel: { id: 'c1', type: 'personal_zalo_import' } })
  const photoURL = '/tenants/tenant-1/agent-sessions/run%3Aabc/requester-photo'
  const src = (wrapper: ReturnType<typeof shallowMount>) => wrapper.getComponent(SessionDetail).props('requesterPhoto')

  async function open(run: AgentSession, photo: () => Promise<unknown>) {
    mocks.route.query = { session: run.id }
    mocks.get.mockImplementation((url: string) => {
      if (url.endsWith('/requester-photo')) return photo()
      if (url.endsWith('/agent-sessions')) return Promise.resolve(page([run]))
      return Promise.resolve({ data: { session: run, events: [] } })
    })
    const wrapper = shallowMount(AgentSessionsPanel, mountOptions)
    await flushPromises()
    return wrapper
  }
  const asked = () => mocks.get.mock.calls.filter(([url]) => String(url).endsWith('/requester-photo')).map(([url]) => url)

  it('comes from Zalo after the run, once, and stays while the run refreshes', async () => {
    const wrapper = await open(zalo, () => Promise.resolve({ data: { avatar: 'https://img.example/lan.jpg' } }))
    expect(asked()).toEqual([photoURL])
    expect(src(wrapper)).toBe('https://img.example/lan.jpg')
    await (wrapper.vm as any).refreshAll()
    await flushPromises()
    expect(asked()).toHaveLength(1)
    expect(src(wrapper)).toBe('https://img.example/lan.jpg')
    wrapper.unmount()
  })

  it('leaves the initials when Zalo gives none, or does not answer', async () => {
    for (const photo of [() => Promise.resolve({ data: { avatar: '' } }), () => Promise.reject(new Error('timeout'))]) {
      const wrapper = await open(zalo, photo)
      expect(wrapper.findComponent(SessionDetail).exists()).toBe(true)
      expect(src(wrapper)).toBe('')
      // The run refreshes every few seconds while it works; Zalo is not asked each time.
      const before = asked().length
      await (wrapper.vm as any).refreshAll()
      await flushPromises()
      expect(asked()).toHaveLength(before)
      wrapper.unmount()
    }
  })

  it('is not asked for when the run already has it, or no channel can give one', async () => {
    for (const run of [session({ group: undefined }), session({ requester: { id: 'u1', name: 'Lan', kind: 'user', avatar: 'photo:1' }, group: undefined, channel: { id: 'c1' } })]) {
      const wrapper = await open(run, () => Promise.resolve({ data: { avatar: 'https://img.example/x.jpg' } }))
      expect(asked()).toEqual([])
      wrapper.unmount()
    }
  })

  it('is worn by the requester', () => {
    const wrapper = shallowMount(SessionDetail, {
      props: { tenantId: 'tenant-1', session: zalo, events: [], requesterPhoto: 'https://img.example/lan.jpg', tr, locale: 'vi-VN' },
      global,
    })
    expect(wrapper.find('[data-testid="fact-requester"]').html()).toContain('https://img.example/lan.jpg')
  })
})

describe('Session cleanup dialogs', () => {
  it('counts first, then deletes with the same cut-off', async () => {
    vi.setSystemTime(new Date('2026-12-17T08:00:00Z'))
    mocks.post.mockResolvedValue({ data: { count: 3, more: false } })
    const wrapper = shallowMount(SessionDeleteMatchingDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', filters: { source: 'chat', q: undefined }, scopeLabels: ['as_source_chat'] },
      global,
    })
    await flushPromises()
    const before = new Date(Date.parse('2026-12-17T08:00:00Z') - 7 * 86400000).toISOString()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/delete-matching', null, {
      params: { source: 'chat', q: undefined, before, dry_run: 1 },
    })
    const vm = wrapper.vm as any
    expect(vm.count).toBe(3)
    vi.setSystemTime(new Date('2026-12-17T09:00:00Z'))
    await vm.confirm()
    expect(mocks.post).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions/delete-matching', null, {
      params: { source: 'chat', q: undefined, before, dry_run: undefined },
    })
    expect(wrapper.emitted('deleted')?.[0]).toEqual([3, false])
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([false])

    vm.age = 0
    mocks.post.mockResolvedValueOnce({ data: { count: 0 } })
    await flushPromises()
    expect(vm.count).toBe(0)
    mocks.post.mockClear()
    await vm.confirm()
    expect(mocks.post).not.toHaveBeenCalled()
  })

  it('reads and saves retention within the bounds the server checks', async () => {
    const view = { policy: { steps_days: 14, runs_days: 90 }, default: { steps_days: 14, runs_days: 90 }, custom: false, max_days: 365 }
    mocks.get.mockResolvedValue({ data: view })
    const notify = vi.fn()
    const wrapper = shallowMount(SessionRetentionDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', canEdit: true }, attrs: { onNotify: notify }, global,
    })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/retention')
    const vm = wrapper.vm as any
    vm.form.steps_days = 30
    vm.form.runs_days = 20
    expect(vm.invalid).toBe(true)
    await vm.save(false)
    expect(mocks.put).not.toHaveBeenCalled()

    vm.form.runs_days = 60
    mocks.put.mockResolvedValueOnce({ data: { ...view, policy: { steps_days: 30, runs_days: 60 }, custom: true } })
    await vm.save(false)
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/retention', { steps_days: 30, runs_days: 60 })
    expect(notify).toHaveBeenLastCalledWith('as_retention_saved', 'success')
    expect(vm.view.custom).toBe(true)

    mocks.put.mockResolvedValueOnce({ data: view })
    await vm.save(true)
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/tenant-1/agent-sessions/retention', { steps_days: 0, runs_days: 0 })
  })

  it('offers delete only when the server allows it and says when steps were cleaned', () => {
    const plain = shallowMount(SessionDetail, { props: { tenantId: 'tenant-1', session: session(), events: [], tr, locale: 'vi-VN' }, global })
    expect(plain.find('[data-testid="session-delete"]').exists()).toBe(false)
    expect(plain.find('[data-testid="session-steps-pruned"]').exists()).toBe(false)
    const old = shallowMount(SessionDetail, {
      props: { tenantId: 'tenant-1', session: session({ deletable: true, steps_pruned: true }), events: [], tr, locale: 'vi-VN' },
      global,
    })
    expect(old.find('[data-testid="session-delete"]').exists()).toBe(true)
    expect(old.find('[data-testid="session-steps-pruned"]').exists()).toBe(true)
  })
})

describe('AI Agents sessions tab', () => {
  it('shows the sessions tab to owners and admins and keeps old browser links working', async () => {
    const apiRoutes: Record<string, unknown> = {
      '/tenants/tenant-1/settings/ai-agents': { enabled: true, has_agents: true },
      '/tenants/tenant-1/ai-agent-tools': { tools: [], runtimes: ['native', 'langflow'] },
      '/tenants/tenant-1/ai-agents': { agents: [agent] },
      '/tenants/tenant-1/ai-teams': { teams: [] },
      '/tenants/tenant-1/users': [],
      '/tenants/tenant-1/knowledge/tags': { tags: [] },
    }
    mocks.get.mockImplementation(async (url: string) => ({ data: apiRoutes[url] }))
    mocks.route.query = { tab: 'browser-tasks' }

    setActivePinia(createPinia())
    const auth = useAuthStore()
    auth.tenantPerms = { role: 'admin', permissions: { ai_agent_management: 'rw' } }
    const manager = shallowMount(AIAgents, { global })
    await flushPromises()
    const vm = manager.vm as any
    expect(manager.find('[data-testid="tab-sessions"]').exists()).toBe(true)
    expect(vm.tab).toBe('sessions')
    expect(vm.browserTasksVersion).toBe(0)
    await vm.agentChanged()
    vm.browserGrantSaved()
    expect(vm.browserTasksVersion).toBe(2)
    manager.unmount()

    mocks.route.query = {}
    setActivePinia(createPinia())
    const memberAuth = useAuthStore()
    memberAuth.tenantPerms = { role: 'member', permissions: { ai_agent_management: 'rw' } }
    const member = shallowMount(AIAgents, { global })
    await flushPromises()
    expect(member.find('[data-testid="tab-sessions"]').exists()).toBe(false)
    member.unmount()
  })
})

describe('AI review of sessions', () => {
  const picked = [session({ id: 'run:a', title: 'Hỏi tồn FF901' }), session({ id: 'run:b' })]
  const props = { modelValue: true, tenantId: 'tenant-1', sessions: picked, canEditRules: true }

  it('shows causes, cited sessions and a rule to copy', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    mocks.post.mockResolvedValueOnce({ data: { summary: 'Thiếu quy tắc.', findings: [
      { cause: 'rule_missing', title: 'Không hỏi lại', detail: 'd', fix: 'f', runs: ['run:a'], rule: { title: 'Hỏi lại', text: 'Thiếu mã thì hỏi.' } },
    ] } })
    const wrapper = shallowMount(SessionReviewDialog, { props, global })
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/agent-sessions/review', { ids: ['run:a', 'run:b'] }, expect.objectContaining({ timeout: 270000 }))
    expect(wrapper.find('[data-testid="session-review-finding-0"]').text()).toContain('Hỏi tồn FF901')
    expect(wrapper.find('[data-testid="session-review-rules-link"]').exists()).toBe(true)
    await wrapper.find('[data-testid="session-review-copy-0"]').trigger('click')
    expect(writeText).toHaveBeenCalledWith('Hỏi lại\nThiếu mã thì hỏi.')
    ;(wrapper.vm as any).open('run:a')
    expect(wrapper.emitted('open')).toEqual([['run:a']])
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
    wrapper.unmount()
    vi.unstubAllGlobals()
  })

  it('says when nothing needs fixing, and when the AI failed', async () => {
    mocks.post.mockResolvedValueOnce({ data: { summary: '', findings: [] } })
    const wrapper = shallowMount(SessionReviewDialog, { props, global })
    await flushPromises()
    expect(wrapper.find('[data-testid="session-review-none"]').exists()).toBe(true)
    mocks.post.mockRejectedValueOnce({ response: { status: 502, data: { error: 'ai_review_failed' } } })
    await (wrapper.vm as any).review()
    expect((wrapper.vm as any).error).toBe('as_review_failed')
    wrapper.unmount()
  })

  it('drops an answer that arrives after the dialog closed', async () => {
    let answer: (value: unknown) => void = () => {}
    mocks.post.mockReturnValueOnce(new Promise(resolve => { answer = resolve }))
    const wrapper = shallowMount(SessionReviewDialog, { props, global })
    const signal = mocks.post.mock.calls[0][2].signal as AbortSignal
    await wrapper.setProps({ modelValue: false })
    expect(signal.aborted).toBe(true)
    answer({ data: { summary: 'muộn', findings: [] } })
    await flushPromises()
    expect((wrapper.vm as any).report).toBe(null)
    wrapper.unmount()
  })
})
