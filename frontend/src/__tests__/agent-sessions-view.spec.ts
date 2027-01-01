// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import AgentSessionsPanel from '../components/agent-sessions/AgentSessionsPanel.vue'
import SessionDetail from '../components/agent-sessions/SessionDetail.vue'
import SessionDock from '../components/agent-sessions/SessionDock.vue'
import SessionFace from '../components/agent-sessions/SessionFace.vue'
import SessionList from '../components/agent-sessions/SessionList.vue'
import SessionTimeline from '../components/agent-sessions/SessionTimeline.vue'
import { dayOfSession, previewText, sessionView, tileStatus, workSummary, type Translator } from '../components/agent-sessions/sessionFormat'
import type { AgentSession, SessionEvent } from '../components/agent-sessions/types'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  push: vi.fn(),
  replace: vi.fn(),
  back: vi.fn(),
  route: { value: null as unknown as { query: Record<string, string> } },
  phone: false,
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: vi.fn(), request: vi.fn(), put: vi.fn(), delete: vi.fn() } }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: vi.fn() }))
vi.mock('vue-router', () => ({
  useRoute: () => mocks.route.value,
  useRouter: () => ({ replace: mocks.replace, push: mocks.push, back: mocks.back }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => false }) }))

const tr: Translator = { t: (key, params) => (params ? `${key} ${Object.values(params).join(' ')}` : key), te: () => false }
const global = { mocks: { $t: (key: string, params?: Record<string, unknown>) => tr.t(key, params) }, renderStubDefaultSlot: true }
const panelGlobal = { ...global, stubs: { SessionList: false, SessionRow: false, SessionListHead: false, SessionFace: false, IdentityAvatar: false } }
const zaloFace = 'https://img.example/lan.jpg'
const groupFace = 'https://img.example/nhom.jpg'

function session(overrides: Partial<AgentSession> = {}): AgentSession {
  return {
    id: 'run:abc', source: 'chat', runtime: 'native', status: 'succeeded', title: 'Đơn DH1 giao chưa?',
    agent: { id: 'agent-1', key: 'support', name: 'CSKH' },
    requester: { id: 's:1', name: 'Lan', kind: 'staff' },
    group: { id: 'g1', name: 'Nhóm Đại lý A' }, in_group: true,
    channel: { id: 'c1', name: 'Zalo CSKH', type: 'personal_zalo_import' },
    works: [], tool_calls: 0, tool_errors: 0, started_at: '2026-12-17T01:00:00Z', updated_at: '2026-12-17T01:00:05Z',
    ...overrides,
  }
}

const tool = (id: string, name = 'lookup_order', extra: Partial<SessionEvent> = {}): SessionEvent =>
  ({ id, at: '2026-12-17T01:00:02Z', kind: 'tool', tool: name, status: 'ok', duration_ms: 1000, ...extra })

const page = (sessions: AgentSession[]) => ({ data: { sessions, next: null, sources: [{ key: 'chat' }] } })

/** The API: a list, the faces of its page, one run. */
function serve(rows: AgentSession[], photos: Record<string, { requester?: string, group?: string }> = {}) {
  mocks.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/agent-sessions')) return page(rows)
    if (url.endsWith('/agent-sessions/photos')) return { data: { photos } }
    if (url.endsWith('/requester-photo')) return { data: { avatar: '', group_avatar: '' } }
    const id = decodeURIComponent(url.split('/').pop()!)
    return { data: { session: rows.find(row => row.id === id), events: [] } }
  })
}
const askedPhotos = () => mocks.get.mock.calls.filter(([url]) => String(url).endsWith('/agent-sessions/photos'))
type Measure = (entries: { contentRect: { width: number } }[]) => void
/** Says how wide the page is to everything that measures itself (the panel, the list). */
function stubWidth() {
  const told = new Set<Measure>()
  vi.stubGlobal('ResizeObserver', class {
    tell: Measure
    constructor(tell: Measure) { this.tell = tell; told.add(tell) }
    observe() {}
    unobserve() {}
    disconnect() { told.delete(this.tell) }
  })
  return (width: number) => told.forEach(tell => tell([{ contentRect: { width } }]))
}
const mountPanel = () => shallowMount(AgentSessionsPanel, { props: { tenantId: 'tenant-1', agents: [], canEdit: true }, global: panelGlobal })

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-17T08:00:00'))
  mocks.get.mockReset()
  mocks.push.mockReset()
  mocks.replace.mockReset()
  mocks.back.mockReset()
  mocks.route.value = reactive({ query: {} })
  mocks.phone = false
  vi.spyOn(window, 'matchMedia').mockImplementation(query => ({
    matches: mocks.phone && query.includes('max-width'), media: query, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }) as unknown as MediaQueryList)
})
afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('the words and groups of a run', () => {
  it('puts a run under the day people call it by', () => {
    const now = new Date('2026-12-17T08:00:00').getTime()
    expect(dayOfSession('2026-12-17T00:05:00', now)).toBe('today')
    expect(dayOfSession('2026-12-16T23:50:00', now)).toBe('yesterday')
    expect(dayOfSession('2026-12-12T10:00:00', now)).toBe('week')
    expect(dayOfSession('2026-12-01T10:00:00', now)).toBe('older')
    expect(dayOfSession('', now)).toBe('older')
  })

  it('folds three tool calls in a row, with the thinking between them, and leaves fewer as they are', () => {
    const events: SessionEvent[] = [
      { id: 'q', at: '', kind: 'request', text: 'Hỏi' },
      { id: 't', at: '', kind: 'thinking', text: 'Nghĩ' },
      tool('a'), tool('b', 'lookup_stock'), tool('c', 'lookup_stock', { status: 'error' }),
      { id: 'z', at: '', kind: 'answer', text: 'Xong' },
    ]
    expect(sessionView(events, undefined).map(block => block.type === 'work' ? `work:${block.events.length}` : block.type === 'event' ? block.event.kind : 'step'))
      .toEqual(['request', 'work:4', 'answer'])
    expect(sessionView([events[1], events[2], events[3]], undefined).map(block => block.type)).toEqual(['event', 'event', 'event'])

    const summary = workSummary(events.slice(1, 5), tr)
    expect(summary).toEqual({ tools: 3, errors: 1, duration: '3.0s', names: 'Lookup order, Lookup stock ×2' })
  })

  it('never folds what a person must see: an approval splits the calls around it', () => {
    const events: SessionEvent[] = [tool('a'), tool('b'), { id: 'p', at: '', kind: 'approval', status: 'waiting' }, tool('c')]
    expect(sessionView(events, undefined).map(block => block.type)).toEqual(['event', 'event', 'event', 'event'])
  })

  it('folds the calls inside one browser step too', () => {
    const plan = [{ key: 'r1p1', title: 'Mở trang', status: 'succeeded' }]
    const blocks = sessionView(['a', 'b', 'c'].map(id => tool(id, 'browser_click', { step: 'r1p1' })), plan)
    expect(blocks).toHaveLength(1)
    expect(blocks[0].type === 'step' && blocks[0].blocks.map(block => block.type)).toEqual(['work'])
  })

  it('lights the agent while it works and rings it while it waits for a person', () => {
    expect(['queued', 'running', 'waiting', 'needs_review', 'succeeded', 'failed'].map(status => tileStatus(status)))
      .toEqual(['', 'running', 'waiting_human', 'waiting_human', '', ''])
  })
})

describe('the face of a run', () => {
  const face = (props: Record<string, unknown>) => mount(SessionFace, { props: { tr, ...props } as never, global })

  it('is the group when it was asked in one, with the logo of its channel', () => {
    const wrapper = face({ session: session(), photo: zaloFace, groupPhoto: groupFace })
    expect(wrapper.find('img').attributes('src')).toBe(groupFace)
    expect(wrapper.find('[data-testid="face-channel"]').exists()).toBe(true)
  })

  it('is a group tile when the group has no photo, never the photo of who asked', () => {
    const wrapper = face({ session: session(), photo: zaloFace })
    expect(wrapper.find('[data-testid="face-group"]').exists()).toBe(true)
    expect(wrapper.html()).not.toContain(zaloFace)
  })

  it('is the person in a chat of two, although the customer buys for a group', () => {
    const wrapper = face({ session: session({ in_group: false }), photo: zaloFace, groupPhoto: groupFace })
    expect(wrapper.find('img').attributes('src')).toBe(zaloFace)
  })

  it('is the agent when nobody is known to have asked, with the icon of where it ran', () => {
    const wrapper = face({ session: session({ requester: undefined, group: undefined, in_group: false, channel: undefined, source: 'browser' }) })
    expect(wrapper.find('.agent-tile').exists()).toBe(true)
    expect(wrapper.find('[data-testid="face-source"]').text()).toContain('mdi-web')
  })
})

describe('the line under a call', () => {
  it('reads the fields of an object and the first lines of a text', () => {
    expect(previewText('{"ton_kho": 12, "kho": "KHO-TONG", "rows": [1, 2]}')).toBe('ton_kho: 12, kho: "KHO-TONG", rows: [2]')
    expect(previewText({ data: [{ ma: 'SP1' }] })).toBe('data: [1]')
    expect(previewText('dòng một\n\ndòng hai\ndòng ba')).toBe('dòng một dòng hai')
  })
})

describe('the list', () => {
  it('shows who asked and the group on each row, with their photos', async () => {
    serve([session()], { 'run:abc': { requester: zaloFace, group: groupFace } })
    const wrapper = mountPanel()
    await flushPromises()
    const row = wrapper.find('[data-testid="session-run:abc"]')
    expect(row.text()).toContain('Lan')
    expect(row.text()).toContain('Nhóm Đại lý A')
    expect(row.findAll('img').map(img => img.attributes('src'))).toEqual(expect.arrayContaining([zaloFace, groupFace]))
    wrapper.unmount()
  })

  it('keeps the highlight on the open row when names wrap at another width', async () => {
    const measured = stubWidth()
    serve([session()])
    mocks.route.value.query = { session: 'run:abc' }
    const wrapper = mountPanel()
    await flushPromises()
    const row = wrapper.find('[data-testid="session-run:abc"]').element.parentElement!
    Object.defineProperty(row, 'offsetHeight', { configurable: true, value: 97 })
    measured(900)
    await nextTick()
    expect((wrapper.find('.sl-mark').element as HTMLElement).style.height).toBe('97px')
    wrapper.unmount()
    vi.unstubAllGlobals()
  })

  it('asks for the photos of a page once, with the filters of the list', async () => {
    serve([session()], { 'run:abc': { requester: zaloFace } })
    const wrapper = mountPanel()
    await flushPromises()
    expect(askedPhotos()).toEqual([['/tenants/tenant-1/agent-sessions/photos', { params: expect.objectContaining({ limit: 30 }) }]])

    // The list refreshes every few seconds while a run works.
    await (wrapper.vm as any).loadList(true)
    await flushPromises()
    expect(askedPhotos()).toHaveLength(1)

    // Someone new on the list is asked about.
    serve([session({ id: 'run:new', requester: { id: 's:2', name: 'Huy', kind: 'staff' } }), session()])
    await (wrapper.vm as any).loadList(true)
    await flushPromises()
    expect(askedPhotos()).toHaveLength(2)
    expect(wrapper.html()).toContain(zaloFace)
    wrapper.unmount()
  })

  it('does not ask when no channel can give a photo, and asks again after a failure', async () => {
    serve([session({ channel: undefined, group: undefined, in_group: false })])
    const none = mountPanel()
    await flushPromises()
    expect(askedPhotos()).toHaveLength(0)
    none.unmount()

    serve([session()])
    const answer = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/agent-sessions/photos')) throw new Error('timeout')
      return answer(url)
    })
    const wrapper = mountPanel()
    await flushPromises()
    // Not with the next refresh of the list, which is seconds away.
    await (wrapper.vm as any).loadList(true)
    await flushPromises()
    expect(askedPhotos()).toHaveLength(1)
    vi.setSystemTime(Date.now() + 31_000)
    await (wrapper.vm as any).loadList(true)
    await flushPromises()
    expect(askedPhotos()).toHaveLength(2)
    wrapper.unmount()
  })

  it('asks again soon for what was missing when the time ran out', async () => {
    serve([session()])
    const answer = mocks.get.getMockImplementation()!
    let partial = true
    mocks.get.mockImplementation(async (url: string) => (url.endsWith('/agent-sessions/photos')
      ? { data: partial ? { photos: { 'run:abc': { requester: zaloFace } }, partial } : { photos: { 'run:abc': { group: groupFace } }, partial } }
      : answer(url)))
    const wrapper = mountPanel()
    await flushPromises()
    partial = false
    vi.setSystemTime(Date.now() + 31_000)
    await (wrapper.vm as any).loadList(true)
    await flushPromises()
    expect(wrapper.find('[data-testid="session-run:abc"]').findAll('img').map(img => img.attributes('src'))).toEqual(expect.arrayContaining([zaloFace, groupFace]))
    // All known, or known to have none: not asked for again.
    vi.setSystemTime(Date.now() + 31_000)
    await (wrapper.vm as any).loadList(true)
    await flushPromises()
    expect(askedPhotos()).toHaveLength(2)
    wrapper.unmount()
  })

  it('asks once more by itself, for a list at rest and for the open run', async () => {
    mocks.route.value.query = { session: 'run:abc' }
    serve([session()])
    const answer = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string) => (/photos?$/.test(url) ? { data: { photos: {}, partial: true } } : answer(url)))
    const wrapper = mountPanel()
    await flushPromises()
    const askedAlone = () => mocks.get.mock.calls.filter(([url]) => String(url).endsWith('/requester-photo'))
    expect([askedPhotos().length, askedAlone().length]).toEqual([1, 1])
    await vi.advanceTimersByTimeAsync(32_000)
    expect([askedPhotos().length, askedAlone().length]).toEqual([2, 2])
    // Still nothing: the next refresh may ask, no timer does.
    await vi.advanceTimersByTimeAsync(300_000)
    expect([askedPhotos().length, askedAlone().length]).toEqual([2, 2])
    wrapper.unmount()
  })

  it('stops asking when the page is left', async () => {
    serve([session()])
    const answer = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/agent-sessions/photos')) throw new Error('timeout')
      return answer(url)
    })
    const wrapper = mountPanel()
    await flushPromises()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(askedPhotos()).toHaveLength(1)
  })

  it('asks for the photo of a group although the run came by no channel', async () => {
    serve([session({ channel: undefined, in_group: false })], { 'run:abc': { group: groupFace } })
    const wrapper = mountPanel()
    await flushPromises()
    expect((wrapper.vm as any).facesOf(session({ channel: undefined })).group).toBe(groupFace)
    wrapper.unmount()
  })

  it('puts the runs under their day, newest first', () => {
    const wrapper = mount(SessionList, {
      props: {
        sessions: [
          session({ id: 'run:1', updated_at: '2026-12-17T07:00:00' }),
          session({ id: 'run:2', updated_at: '2026-12-17T06:00:00' }),
          session({ id: 'run:3', updated_at: '2026-12-01T06:00:00' }),
        ],
        facesOf: () => ({ requester: '', group: '' }), openId: 'run:2', now: Date.now(), tr, locale: 'vi-VN',
      },
      global,
    })
    expect(wrapper.findAll('.sl-day').map(day => day.text())).toEqual(['as_day_today', 'as_day_older'])
    expect(wrapper.find('[data-testid="session-run:2"]').attributes('aria-current')).toBe('true')
  })
})

describe('the transcript', () => {
  it('shows who asked beside their words, and the agent before its work', () => {
    const wrapper = mount(SessionTimeline, {
      props: { session: session({ brief: 'Đơn DH1 giao chưa?', answer: 'Đã giao' }), events: [], requesterPhoto: zaloFace, tr, locale: 'vi-VN' }, global,
    })
    const request = wrapper.find('[data-testid="ev-request"]')
    expect(request.text()).toContain('Lan')
    expect(request.text()).toContain('Nhóm Đại lý A')
    expect(request.find('img').attributes('src')).toBe(zaloFace)
    expect(wrapper.find('[data-testid="tl-agent"]').text()).toContain('CSKH')
  })

  it('keeps many calls in one line until it is opened', async () => {
    const events: SessionEvent[] = [tool('a'), tool('b'), tool('c', 'lookup_stock', { status: 'error' }), { id: 'z', at: '', kind: 'answer', text: 'Xong' }]
    const wrapper = mount(SessionTimeline, { props: { session: session(), events, tr, locale: 'vi-VN' }, global })
    const work = wrapper.find('[data-testid="ev-work"]')
    expect(work.text()).toContain('as_tools_used 3')
    expect(work.text()).toContain('as_tool_error_count 1')
    expect(wrapper.findAll('[data-testid="ev-tool"]')).toHaveLength(0)
    await work.find('button').trigger('click')
    expect(work.find('button').attributes('aria-expanded')).toBe('true')
    expect(wrapper.findAll('[data-testid="ev-tool"]')).toHaveLength(3)
  })

  it('leaves the calls of a run at work open while they come in', () => {
    const wrapper = mount(SessionTimeline, { props: { session: session({ status: 'running' }), events: [tool('a'), tool('b'), tool('c')], tr, locale: 'vi-VN' }, global })
    expect(wrapper.findAll('[data-testid="ev-tool"]')).toHaveLength(3)
  })
})

describe('the open run', () => {
  const props = (overrides: Partial<AgentSession> = {}) => ({ tenantId: 'tenant-1', session: session(overrides), events: [] as SessionEvent[], tr, locale: 'vi-VN' })

  it('wears the faces of the group and of who asked, and names the channel by its own type', () => {
    const wrapper = mount(SessionDetail, { props: { ...props(), requesterPhoto: zaloFace, groupPhoto: groupFace }, global })
    expect(wrapper.find('[data-testid="fact-requester"] img').attributes('src')).toBe(zaloFace)
    expect(wrapper.find('[data-testid="fact-group"] img').attributes('src')).toBe(groupFace)
    expect(wrapper.findComponent({ name: 'ChannelLabel' }).props('channelType')).toBe('personal_zalo_import')
  })

  it('does not take the steps that arrive after its header for something just made', async () => {
    const wrapper = mount(SessionDetail, { props: { ...props({ status: 'running' }), pending: true }, global })
    const artifact: SessionEvent = { id: '1', at: '2026-12-17T01:00:01Z', kind: 'artifact', name: 'A.md', input: { id: 'f1', name: 'A.md', kind: 'markdown' } }
    await wrapper.setProps({ pending: false, events: [artifact] })
    const { useArtifactPanelStore } = await import('../stores/artifactPanel')
    expect(useArtifactPanelStore().isOpen).toBe(false)
  })
})

describe('the dock at the foot of a run', () => {
  const waiting = session({
    status: 'waiting',
    plan: [{ key: 'r1p1', title: 'Mở trang', status: 'succeeded' }, { key: 'r1p2', title: 'Bấm gửi', status: 'in_progress', current: true }],
    actions: [
      { key: 'approve', style: 'primary', method: 'POST', path: '/x', body: {} },
      { key: 'acknowledge', method: 'POST', path: '/y', input: { field: 'note', max: 20, required: true } },
    ],
  })

  it('holds the step at work and the buttons of the approval', async () => {
    const wrapper = mount(SessionDock, { props: { session: waiting, events: [], tr }, global })
    expect(wrapper.find('[data-testid="session-plan"]').text()).toContain('Bấm gửi')
    await wrapper.find('[data-testid="session-action-approve"]').trigger('click')
    expect(wrapper.emitted('act')).toEqual([[waiting.actions![0], '']])
  })

  it('is not there when the agent waits for nothing and has no plan', () => {
    const wrapper = mount(SessionDock, { props: { session: session(), events: [], tr }, global })
    expect(wrapper.find('[data-testid="session-dock"]').exists()).toBe(false)
  })
})

describe('opening a run', () => {
  it('is a page of its own on a phone, so Back leads to the list', async () => {
    mocks.phone = true
    serve([session()])
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.find('[data-testid="session-run:abc"]').trigger('click')
    await flushPromises()
    expect(mocks.push).toHaveBeenCalledWith({ query: { session: 'run:abc' } })
    expect(mocks.replace).not.toHaveBeenCalled()
    expect(wrapper.emitted('reading')?.at(-1)).toEqual([true])

    mocks.route.value.query = { session: 'run:abc' }
    await nextTick()
    // The Back button of the phone.
    mocks.route.value.query = {}
    await nextTick()
    expect((wrapper.vm as any).selectedId).toBe('')
    expect(wrapper.emitted('reading')?.at(-1)).toEqual([false])
    wrapper.unmount()
  })

  it('leaves no second list in the history when its own button leads back', async () => {
    mocks.phone = true
    serve([session()])
    const wrapper = mountPanel()
    await flushPromises()
    await wrapper.find('[data-testid="session-run:abc"]').trigger('click')
    mocks.route.value.query = { session: 'run:abc' }
    await flushPromises()
    window.history.replaceState({ back: '/t/ai-agents?tab=sessions' }, '', '/t/ai-agents?tab=sessions&session=run:abc')
    // Two quick taps: the second must not leave the page.
    wrapper.findComponent(SessionDetail).vm.$emit('back')
    wrapper.findComponent(SessionDetail).vm.$emit('back')
    mocks.route.value.query = {}
    await flushPromises()
    expect(mocks.back).toHaveBeenCalledTimes(1)
    expect(mocks.replace).not.toHaveBeenCalled()
    expect((wrapper.vm as any).selectedId).toBe('')
    wrapper.unmount()
  })

  it('goes to the list, not to the page before, from a run opened by its link', async () => {
    mocks.phone = true
    window.history.replaceState({ back: '/t/works' }, '', '/t/ai-agents?tab=sessions&session=run:abc')
    mocks.route.value.query = { tab: 'sessions', session: 'run:abc' }
    serve([session()])
    const wrapper = mountPanel()
    await flushPromises()
    wrapper.findComponent(SessionDetail).vm.$emit('back')
    expect(mocks.back).not.toHaveBeenCalled()
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'sessions' } })
    wrapper.unmount()
  })

  it('takes the place of the list on every phone width and where both do not fit', async () => {
    const measured = stubWidth()
    serve([session()])
    const wide = mountPanel()
    await flushPromises()
    const single = () => wide.find('.as-desk').classes('is-single')
    measured(900)
    await nextTick()
    expect(single()).toBe(false)
    measured(700)
    await nextTick()
    expect(single()).toBe(true)
    wide.unmount()

    mocks.phone = true
    const phone = mountPanel()
    measured(820) // a tablet held upright
    await flushPromises()
    expect(phone.find('.as-desk').classes('is-single')).toBe(true)
    phone.unmount()
    vi.unstubAllGlobals()
  })

  it('hands the keyboard to the way back, and then to the row again', async () => {
    mocks.phone = true
    serve([session()])
    const wrapper = mount(AgentSessionsPanel, {
      props: { tenantId: 'tenant-1', agents: [], canEdit: true }, attachTo: document.body, shallow: true,
      global: { ...panelGlobal, stubs: { ...panelGlobal.stubs, SessionDetail: { template: '<button class="sd-back" />' } } },
    })
    await flushPromises()
    await wrapper.find('[data-testid="session-run:abc"]').trigger('click')
    await flushPromises()
    expect(document.activeElement?.className).toContain('sd-back')
    mocks.route.value.query = { session: 'run:abc' }
    await flushPromises()
    mocks.route.value.query = {}
    await flushPromises()
    expect((document.activeElement as HTMLElement).dataset.testid).toBe('session-run:abc')
    wrapper.unmount()
  })

  it('leaves the keyboard where someone writes when the page narrows', async () => {
    const measured = stubWidth()
    serve([session()])
    mocks.route.value.query = { session: 'run:abc' }
    const wrapper = mount(AgentSessionsPanel, {
      props: { tenantId: 'tenant-1', agents: [], canEdit: true }, attachTo: document.body, shallow: true,
      global: { ...panelGlobal, stubs: { ...panelGlobal.stubs, SessionDetail: { template: '<div><button class="sd-back" /><textarea /></div>' } } },
    })
    await flushPromises()
    measured(900)
    await nextTick()
    const note = wrapper.find('textarea').element
    note.focus()
    measured(700)
    await flushPromises()
    expect(wrapper.find('.as-desk').classes('is-single')).toBe(true)
    expect(document.activeElement).toBe(note)
    wrapper.unmount()
    vi.unstubAllGlobals()
  })

  it('shows its header at once, from the row, while the steps load', async () => {
    serve([session()])
    const wrapper = mountPanel()
    await flushPromises()
    let answer: (value: unknown) => void = () => {}
    mocks.get.mockReturnValueOnce(new Promise(resolve => { answer = resolve }))
    await wrapper.find('[data-testid="session-run:abc"]').trigger('click')
    expect(wrapper.findComponent(SessionDetail).props('pending')).toBe(true)
    answer({ data: { session: session(), events: [] } })
    await flushPromises()
    expect(wrapper.findComponent(SessionDetail).props('pending')).toBe(false)
    wrapper.unmount()
  })
})
