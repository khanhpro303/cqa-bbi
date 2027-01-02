// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ChatReport from '../components/app-chat/ChatReport.vue'
import SuggestionSettings from '../components/work-suggestions/SuggestionSettings.vue'
import SuggestionsView from '../components/work-suggestions/SuggestionsView.vue'
import WelcomeSuggestions from '../components/work-suggestions/WelcomeSuggestions.vue'
import { cronOf, hoursOf, partOf, type Suggestion, type SuggestionMine, type SuggestionReading } from '../components/work-suggestions/types'
import i18n from '../i18n'
import { useAppChatStore } from '../stores/appChat'
import { useAuthStore } from '../stores/auth'
import { UNDO_FOR, useWorkSuggestionsStore } from '../stores/workSuggestions'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() } }))
vi.mock('../api', () => ({ default: mocks.api }))
const routes = vi.hoisted(() => ({ resolve: (path: string) => ({ meta: path.includes('/messages') ? { perm: 'messages' } : path.includes('/crm') ? { anyPerm: ['crm', 'orders'] } : {} }) }))
vi.mock('vue-router', async original => ({ ...await original<object>(), useRouter: () => routes }))
vi.mock('../utils/eventStream', () => ({ readEventStream: () => new Promise(() => {}) }))
enableAutoUnmount(afterEach)
afterEach(() => { vi.useRealTimers() })

const at = '2027-01-02T00:00:00Z'
const suggestion = (id: string, over: Partial<Suggestion> = {}): Suggestion => ({
  id, title: `Việc ${id}`, reason: 'Nhóm có thẻ nhắc hẹn', todo: 'Giao nhóm Kho kiểm kho', tool: 'internal_work_plan', at: '2027-01-04T02:00:00Z', past: false, unsure: false,
  group: { id: 'g1', name: 'Kho', channel: 'Zalo văn phòng', channel_type: 'personal_zalo_import' }, conversation_id: 'c1',
  evidence: [{ message_id: 'm1', from: 'Lan', at, text: 'Kiểm kho quý 1\nThứ Hai lúc 09:00', group: 'Kho', channel_type: 'personal_zalo_import', page: 'messages?conv=c1' }], sources: ['Kho'], shared: true, same_work: null, done: false, created_at: at, seen_at: at, ...over,
})
const reading = (over: Partial<SuggestionReading> = {}): SuggestionReading => ({
  on: true, agents_on: true, app: true, saved: true, cron: '0 7,13 * * *', budget_usd: 1, spent_usd: 0.42, unsorted_groups: 0,
  lookers: [{ name: '', looked_at: at, problem: '', pages: ['Khiếu nại', 'Tin nhắn'] }], last_run_at: at, last_run_status: 'success', last_run_error: '',
  groups: [{ id: 'g1', name: 'Kho', channel: 'Zalo văn phòng', problem: '', chosen: true, read_at: at }, { id: 'g2', name: 'Khách sỉ', channel: 'OA', problem: 'has_customer_data', chosen: false, read_at: null }], ...over,
})

let server: { open: Suggestion[]; closed: Suggestion[]; reading?: SuggestionReading; mine?: SuggestionMine }
const find = (id: string) => `[data-testid=${id}]`
const global = {
  plugins: [i18n],
  stubs: {
    VBtn: { props: ['disabled', 'loading'], template: '<button type="button" :disabled="disabled"><slot /></button>' }, VIcon: true, VProgressCircular: true,
    VDialog: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' }, VCard: { template: '<div><slot /></div>' }, VCardTitle: { template: '<h2><slot /></h2>' },
    VCardText: { template: '<div><slot /></div>' }, VCardActions: { template: '<div><slot /></div>' }, VSpacer: true, VAlert: { template: '<p><slot /></p>' }, VSwitch: true, VSelect: true, VTextField: true,
    VCheckbox: { props: ['modelValue', 'value', 'disabled'], template: '<label :data-disabled="disabled || undefined"><slot name="label" /></label>' },
  },
}

function person(role = 'member', permissions: Record<string, string> = { messages: 'r', work_suggestions: 'rw' }) {
  useAuthStore().tenantPerms = { role, permissions } as never
  const chat = useAppChatStore()
  chat.enter('t1', 'u1', true)
  chat.abilities = { ready: true, problem: '', max_text: 4000, tools: [{ name: 'internal_work_plan', writes: true }], actions: [{ name: 'channel_sync', module: 'channels' }] } as never
  return chat
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  i18n.global.locale.value = 'vi'
  server = { open: [suggestion('s1')], closed: [] }
  Object.values(mocks.api).forEach(call => call.mockReset())
  mocks.api.get.mockImplementation((path: string, config?: { params?: { state?: string } }) => Promise.resolve({ data: path.endsWith('/work-suggestions')
    ? { suggestions: config?.params?.state === 'closed' ? server.closed : server.open, ...(server.reading ? { reading: server.reading } : {}), ...(server.mine ? { mine: server.mine } : {}) } : {} }))
  mocks.api.post.mockImplementation((path: string, body: { text?: string }) => Promise.resolve({ data: path.endsWith('/messages')
    ? { chat: { id: 'k1', title: '', created_at: at, updated_at: at }, question: { id: 'q1', chat_id: 'k1', role: 'user', status: 'done', text: body.text, created_at: at }, answer: { id: 'r1', chat_id: 'k1', role: 'assistant', status: 'running', text: '', created_at: at } } : {} }))
})

describe('what is suggested in the empty chat', () => {
  async function welcome() {
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await flushPromises()
    return { store, wrapper: mount(WelcomeSuggestions, { global }) }
  }

  it('shows three at most, leaves out what is work already, and leads to all', async () => {
    person()
    server.open = [suggestion('s1'), suggestion('s2', { same_work: { title: 'Kiểm kê' } }), suggestion('s3'), suggestion('s4', { unsure: true }), suggestion('s5')]
    const { wrapper } = await welcome()
    expect(wrapper.findAll(find('suggestion')).map(c => c.find('strong').text())).toEqual(['Việc s1', 'Việc s3', 'Việc s4'])
    expect(wrapper.text()).not.toContain('Nhóm có thẻ nhắc hẹn') // the reasons wait to be asked for
    await wrapper.find(find('suggestions-all')).trigger('click')
    expect(wrapper.emitted('all')).toHaveLength(1)
  })

  it('asks nothing for who may not see them, and shows nothing when there is nothing', async () => {
    person('member', { messages: 'r' })
    const { wrapper } = await welcome()
    expect(mocks.api.get.mock.calls.filter(([path]) => path.endsWith('/work-suggestions'))).toEqual([])
    expect(wrapper.html()).not.toContain('button')
  })

  it('invites an owner to set it up until they put it off', async () => {
    person('owner', {})
    server = { open: [], closed: [], reading: reading({ on: false, saved: false, groups: [] }) }
    const { wrapper } = await welcome()
    expect(wrapper.find(find('welcome-setup')).exists()).toBe(true)
    await wrapper.findAll('button')[1]!.trigger('click')
    expect(wrapper.find(find('welcome-setup')).exists()).toBe(false)
    expect(mount(WelcomeSuggestions, { global }).find(find('welcome-setup')).exists()).toBe(false)
  })

  it('has the chat prepare one that is pressed, in a new conversation', async () => {
    const chat = person()
    const { wrapper } = await welcome()
    await wrapper.find(find('suggestion-main')).trigger('click')
    await flushPromises()
    const sent = mocks.api.post.mock.calls.find(([path]) => path.endsWith('/messages'))![1]
    expect(sent).toMatchObject({ chat_id: '', suggestion_id: 's1', text: 'Làm giúp mình đề xuất này: Việc s1' })
    expect(chat.isOpen).toBe(true)
    expect(chat.chat?.id).toBe('k1')
    // While an answer is written, another one is not lost in the queue.
    const store = useWorkSuggestionsStore()
    await store.start(suggestion('s2'), 'x')
    expect(store.trouble).toEqual({ id: 's2', key: 'wsug_chat_busy' })
    expect(mocks.api.post.mock.calls.filter(([path]) => path.endsWith('/messages'))).toHaveLength(1)
  })

  it('reads the list again when one could not be started, as it may be done by now', async () => {
    const chat = person()
    const { wrapper } = await welcome()
    server.open = []
    mocks.api.post.mockRejectedValueOnce(Object.assign(new Error('409'), { isAxiosError: true, response: { status: 409, data: { error: 'suggestion_gone' } } }))
    await wrapper.find(find('suggestion-main')).trigger('click')
    await flushPromises()
    expect(useWorkSuggestionsStore().list).toEqual([])
    expect(chat.problem).toBe('suggestion_gone')
    expect(chat.draft).toBe('')
  })

  it('keeps the keyboard where it was', async () => {
    person()
    server.open = [suggestion('s1'), suggestion('s2')]
    useWorkSuggestionsStore().enter('t1')
    await flushPromises()
    const wrapper = mount(WelcomeSuggestions, { global, attachTo: document.body })
    const away = wrapper.find<HTMLElement>(find('suggestion-away'))
    away.element.focus()
    await away.trigger('click')
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.find(find('suggestion-undo')).element)
    useWorkSuggestionsStore().list.shift() // its time is over
    await flushPromises()
    expect(document.activeElement?.textContent).toContain('Việc s2')
  })

  it('says who had one prepared, and to oneself that it was oneself', async () => {
    person()
    server.open = [suggestion('s1', { taken_by: 'Lan' }), suggestion('s2', { taken_by: 'Minh', taken_by_me: true })]
    const { wrapper } = await welcome()
    expect(wrapper.text()).toContain('Lan đã nhờ app soạn')
    expect(wrapper.text()).toContain('Bạn đã nhờ app soạn')
  })

  it('unfolds one the app cannot do in place of sending it', async () => {
    person()
    server.open = [suggestion('s1', { tool: '' })]
    const { wrapper } = await welcome()
    await wrapper.find(find('suggestion-main')).trigger('click')
    expect(mocks.api.post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('App chưa làm thay được việc này')
    expect(wrapper.text()).toContain('Kiểm kho quý 1')
  })

  it('does one with a button of a page, for who has that button', async () => {
    const chat = person()
    server.open = [suggestion('s1', { tool: 'app_do:channel_sync' }), suggestion('s2', { tool: 'app_do:job_edit' })]
    const { store } = await welcome()
    expect(server.open.map(store.canDo)).toEqual([true, false])
    chat.abilities = { ...chat.abilities!, actions: undefined }
    expect(store.canDo(server.open[0]!)).toBe(false)
  })

  it('says where the AI saw it, and leads there who may go', async () => {
    person('member', { work_suggestions: 'r' })
    server.open = [suggestion('s1', { tool: '', sources: ['Khiếu nại', 'Kho', 'Chiến dịch'], evidence: [
      { title: 'Khiếu nại', saw: '4 khiếu nại đang mở', page: 'chat-memory?tab=cases' },
      { message_id: 'm2', from: 'Chị Hoa', at, text: 'sao giao thiếu hoài', channel: 'OA Sỉ', channel_type: 'zalo_oa', customer: true, page: 'messages?conv=c2' },
    ] })]
    const { wrapper } = await welcome()
    expect(wrapper.find('small').text()).toContain('Khiếu nại, Kho +1')
    await wrapper.find(find('suggestion-more')).trigger('click')
    const [page, said] = wrapper.findAll(find('suggestion-evidence'))
    expect(page!.text()).toContain('4 khiếu nại đang mở')
    await page!.find('button').trigger('click')
    expect(wrapper.emitted('go')).toEqual([['/t1/chat-memory?tab=cases']])
    expect(said!.text()).toContain('Có lời khách')
    expect(said!.find('img').exists()).toBe(true)
    expect(said!.find('button').exists()).toBe(false) // they may not open chats
  })

  it('puts one aside with a way back', async () => {
    vi.useFakeTimers()
    person()
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await vi.advanceTimersByTimeAsync(0)
    const wrapper = mount(WelcomeSuggestions, { global })
    await wrapper.find(find('suggestion-away')).trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(mocks.api.post).toHaveBeenLastCalledWith('/tenants/t1/work-suggestions/s1/mark', { mark: 'not_needed' })
    await wrapper.find(find('suggestion-undo')).trigger('click')
    await vi.advanceTimersByTimeAsync(UNDO_FOR + 10)
    expect(mocks.api.post).toHaveBeenLastCalledWith('/tenants/t1/work-suggestions/s1/mark', { mark: 'open' })
    expect(store.list.map(s => s.id)).toEqual(['s1']) // the timer of the first word takes nothing away
    await wrapper.find(find('suggestion-away')).trigger('click')
    server.open = []
    await vi.advanceTimersByTimeAsync(UNDO_FOR + 10)
    expect(store.list).toEqual([])
  })

  it('keeps one in the list when its mark was not saved', async () => {
    person()
    const { store, wrapper } = await welcome()
    mocks.api.post.mockRejectedValueOnce(new Error('offline'))
    await wrapper.find(find('suggestion-away')).trigger('click')
    await flushPromises()
    expect(store.list).toHaveLength(1)
    expect(wrapper.text()).toContain('Chưa lưu được')
  })

  it('offers no buttons to who may only look', async () => {
    person('member', { messages: 'r', work_suggestions: 'r' })
    const { wrapper } = await welcome()
    expect(wrapper.find(find('suggestion-away')).exists()).toBe(false)
    await wrapper.find(find('suggestion-main')).trigger('click')
    expect(wrapper.find(find('suggestion-done')).exists()).toBe(false)
    expect(mocks.api.post).not.toHaveBeenCalled()
  })
})

describe('the view with all of them', () => {
  async function view() {
    useWorkSuggestionsStore().enter('t1')
    await flushPromises()
    return mount(SuggestionsView, { global })
  }

  it('puts what needs a closer look under a heading of its own', async () => {
    person()
    server.open = [suggestion('s1'), suggestion('s2', { unsure: true }), suggestion('s3', { unsure: true, same_work: {} })]
    const wrapper = await view()
    expect(wrapper.findAll('h3').map(h => h.text())).toEqual(['Chưa chắc, bạn xem giúp', 'Có thể đã có việc'])
    expect(wrapper.find(find('suggestions-settings')).exists()).toBe(false) // a member sets nothing up
  })

  it('tells an owner which group was not read and why', async () => {
    person('owner', {})
    server.reading = reading({ last_run_status: 'error', groups: [{ id: 'g1', name: 'Kho', channel: 'Z', problem: 'stranger', chosen: true, read_at: at }] })
    const wrapper = await view()
    expect(wrapper.find(find('suggestions-trouble')).text()).toContain('Kho: Có người chưa nhận diện là nhân viên')
  })

  it('says what was looked at, for whom it did not get through, and offers the whole app to who reads groups alone', async () => {
    person('owner', {})
    server.reading = reading({ lookers: [{ name: '', looked_at: at, problem: 'budget', pages: ['Khiếu nại', 'Tin nhắn'] }, { name: 'Lan', looked_at: null, problem: 'not_reached', pages: [] }],
      groups: [{ id: 'g1', name: 'Kho', channel: 'Z', problem: 'budget', chosen: true, read_at: at }] })
    let wrapper = await view()
    expect(wrapper.find(find('suggestions-last')).text()).toContain('2 trang, 1 nhóm')
    const trouble = wrapper.find(find('suggestions-trouble')).text()
    expect(trouble).toContain('Xem cho Owner và Admin: Đã chạm mức chi')
    expect(trouble).toContain('Xem cho Lan: Chưa tới lượt')
    expect(trouble).not.toContain('Kho') // the same reason once
    expect(wrapper.find(find('suggestions-wider')).exists()).toBe(false)

    server.reading = reading({ app: false })
    await useWorkSuggestionsStore().load()
    wrapper = mount(SuggestionsView, { global })
    await wrapper.find(find('suggestions-wider')).trigger('click')
    mocks.api.put.mockResolvedValue({ data: reading() })
    await wrapper.find(find('suggestion-save')).trigger('click')
    await flushPromises()
    expect(mocks.api.put.mock.calls[0]![1]).toMatchObject({ on: true, app: true, groups: ['g1'] })
  })

  it('tells nothing to do from nothing looked at', async () => {
    person()
    const says = async (mine: SuggestionMine) => {
      server = { open: [], closed: [], mine }
      await useWorkSuggestionsStore().load()
      return (await view()).find(find('suggestions-empty')).text()
    }
    useWorkSuggestionsStore().enter('t1')
    expect(await says({ on: true, looked_at: at, problem: '' })).toContain('Chưa có gì cần làm thêm')
    expect(await says({ on: true, looked_at: null, problem: '' })).toContain('AI chưa xem xong cho bạn')
    expect(await says({ on: true, looked_at: at, problem: 'budget' })).toContain('AI chưa xem xong cho bạn')
    expect(await says({ on: false, looked_at: at, problem: '' })).toContain('đang tắt')
  })

  it('reads now and follows until the run ended', async () => {
    vi.useFakeTimers()
    person('owner', {})
    server.reading = reading()
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await vi.advanceTimersByTimeAsync(0)
    const wrapper = mount(SuggestionsView, { global })
    useAppChatStore().visible = true
    await wrapper.find(find('suggestions-run')).trigger('click')
    await vi.advanceTimersByTimeAsync(5001)
    expect(store.running).toBe(true)
    server.reading = reading({ last_run_at: '2027-01-02T01:00:00Z' })
    await vi.advanceTimersByTimeAsync(5001)
    expect(store.running).toBe(false)
  })

  it('follows a run it did not start, and asks nothing while nobody looks', async () => {
    vi.useFakeTimers()
    const chat = person('owner', {})
    server.reading = reading({ last_run_status: 'running' })
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await vi.advanceTimersByTimeAsync(0)
    expect(store.running).toBe(true)
    const asked = () => mocks.api.get.mock.calls.filter(([path]) => path.endsWith('/work-suggestions')).length
    const before = asked()
    await vi.advanceTimersByTimeAsync(20_000)
    expect(asked()).toBe(before)
    chat.visible = true
    server.reading = reading()
    await vi.advanceTimersByTimeAsync(20_000)
    expect(store.running).toBe(false)
  })

  it('says why there is nothing when the AI agents are switched off, and still lets it be set up', async () => {
    person('owner', {})
    server = { open: [], closed: [], reading: reading({ on: false, saved: false, agents_on: false, groups: [] }) }
    const wrapper = await view()
    expect(wrapper.text()).toContain('Công tắc Agents AI đang tắt')
    expect(wrapper.find(find('suggestions-empty')).text()).toContain('Cài đặt')
  })

  it('opens one again that was put aside here and closed by somebody else', async () => {
    person()
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await flushPromises()
    mocks.api.post.mockResolvedValueOnce({ data: { suggestion: { done: true } } }).mockResolvedValueOnce({ data: { suggestion: { done: false } } })
    await store.mark(suggestion('s9', { done: true, mark: 'not_needed' }), 'open')
    expect(mocks.api.post.mock.calls.filter(([path]) => path.endsWith('/s9/mark'))).toHaveLength(2)
    expect(store.said).toBe('wsug_said_open')
    // Taking back a word said just now opens nothing that another closed meanwhile.
    mocks.api.post.mockClear().mockResolvedValueOnce({ data: { suggestion: { done: true } } })
    await store.mark(suggestion('s1'), 'open')
    expect(mocks.api.post).toHaveBeenCalledTimes(1)
    expect(store.said).toBe('wsug_said_closed')
  })

  it('shows what was done only when asked', async () => {
    person()
    server.closed = [suggestion('s9', { done: true, done_by: 'Lan' })]
    const wrapper = await view()
    expect(wrapper.text()).not.toContain('Lan đã làm')
    await wrapper.find(find('suggestions-closed')).trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Lan đã làm')
  })
})

describe('setting it up', () => {
  it('saves the chosen groups and hours, and cannot take a group with customers', async () => {
    person('owner', {})
    const now = reading({ on: false, saved: false, unsorted_groups: 3, lookers: [...reading().lookers, { name: 'Lan', looked_at: null, problem: '', pages: [] }], groups: reading().groups.map(g => ({ ...g, chosen: false })) })
    mocks.api.put.mockResolvedValue({ data: reading() })
    const wrapper = mount(SuggestionSettings, { global, props: { modelValue: true, tenantId: 't1', reading: now } })
    expect(wrapper.find(find('suggestion-group-g2')).attributes('data-disabled')).toBe('true')
    expect(wrapper.text()).toContain('Nhóm có khách hoặc mã khách')
    expect(wrapper.find(find('suggestion-unsorted')).text()).toContain('3 nhóm Zalo chưa rõ')
    expect(wrapper.find(find('suggestion-lookers')).text()).toContain('Nhận danh sách riêng: Lan.')
    await wrapper.find(find('suggestion-save')).trigger('click')
    await flushPromises()
    expect(mocks.api.put).toHaveBeenCalledWith('/tenants/t1/work-suggestion-settings', { on: true, app: true, groups: [], cron: '0 7,13 * * *', budget_usd: 1 })
    expect(wrapper.emitted('saved')).toHaveLength(1)
    const again = mount(SuggestionSettings, { global, props: { modelValue: true, tenantId: 't1', reading: now } })
    await again.find(find('suggestion-lookers')).find('button').trigger('click')
    expect(again.emitted('go')).toEqual([['/t1/users?tab=users']])
  })

  it('reads at once after the first time', async () => {
    person('owner', {})
    server.reading = reading({ on: false, saved: false, groups: [] })
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await flushPromises()
    store.saved(reading())
    expect(mocks.api.post).toHaveBeenCalledWith('/tenants/t1/work-suggestion-settings/run')
    // And again when it may look through the whole app from now on.
    store.reading = reading({ app: false })
    mocks.api.post.mockClear()
    store.saved(reading({ app: false }))
    expect(mocks.api.post).not.toHaveBeenCalled()
    store.saved(reading())
    expect(mocks.api.post).toHaveBeenCalledWith('/tenants/t1/work-suggestion-settings/run')
  })

  it('knows a schedule of whole hours from one written by hand', () => {
    expect(hoursOf('0 7,13 * * *')).toEqual([7, 13])
    expect(hoursOf('30 7 * * 1-5')).toBeNull()
    expect(hoursOf('0 7,25 * * *')).toBeNull()
    expect(cronOf([13, 7])).toBe('0 7,13 * * *')
    expect(partOf(suggestion('a', { unsure: true, same_work: {} }))).toBe('same')
  })
})

describe('the news of them', () => {
  const news = { id: 'k7', title: 'Đề xuất hôm nay', news_at: at, kind: 'suggestions' as const, agent: '', work: 'Có 2 đề xuất mới' }

  it('leads to the suggestions, and is no news any more once they are on screen', async () => {
    const chat = person()
    chat.news = [news]
    chat.visible = true
    await chat.openNews('k7')
    expect(chat.view).toBe('suggestions')
    await chat.lookAtNews()
    expect(chat.news).toHaveLength(1) // the list on screen is older than the news
    chat.suggestionsRead = at // the panel says so
    await chat.lookAtNews()
    expect(chat.news).toEqual([])
    expect(mocks.api.post).toHaveBeenCalledWith('/tenants/t1/app-chat/chats/k7/seen', { until: at })
  })

  it('reads the list again for news, however fresh it is, and once for each', async () => {
    const chat = person()
    const store = useWorkSuggestionsStore()
    store.enter('t1')
    await flushPromises()
    server.open = [suggestion('s1'), suggestion('s2')]
    const answers = mocks.api.get.getMockImplementation()!
    mocks.api.get.mockImplementation((path: string, config) => path.endsWith('/news') ? Promise.resolve({ data: { chats: [news], waiting: 0 } }) : answers(path, config))
    await chat.checkNews()
    store.hear(chat.suggestionsAt)
    store.hear(chat.suggestionsAt)
    await flushPromises()
    expect(store.list).toHaveLength(2)
    expect(mocks.api.get.mock.calls.filter(([path]) => path.endsWith('/work-suggestions'))).toHaveLength(2)
  })

  it('opens them from the chat it is told in', async () => {
    const chat = person()
    const wrapper = mount(ChatReport, { global, props: { report: { kind: 'suggestions', agent: '', title: 'Có 2 đề xuất mới', personal: false, task_id: '', root_id: '' } } })
    expect(wrapper.text()).toContain('Đề xuất hôm nay')
    await wrapper.find(find('chat-report-open')).trigger('click')
    expect(chat.view).toBe('suggestions')
    expect(wrapper.emitted('go')).toBeUndefined()
  })
})
