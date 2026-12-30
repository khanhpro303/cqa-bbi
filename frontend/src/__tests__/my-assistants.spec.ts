// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import MyAssistants from '../views/MyAssistants.vue'
import AssistantDialog from '../components/my-assistants/AssistantDialog.vue'
import ToolAccordion from '../components/ai-agents/ToolAccordion.vue'
import ConfirmZaloDialog from '../components/my-assistants/ConfirmZaloDialog.vue'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import AssistantCard from '../components/my-assistants/AssistantCard.vue'
import AssistantRail from '../components/my-assistants/AssistantRail.vue'
import AssistantSchedules from '../components/my-assistants/AssistantSchedules.vue'
import ScheduleDialog from '../components/my-assistants/ScheduleDialog.vue'
import { useAuthStore } from '../stores/auth'
import { currentWork, runsAMonth, scheduleText, scheduleTime, type Assistant, type AssistantOptions, type AssistantSchedule, type AssistantWork } from '../components/my-assistants/types'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  del: vi.fn(),
  live: vi.fn(),
  catalog: vi.fn(),
  replace: vi.fn(),
  route: { name: 'my-assistants', params: { tenantId: 'tenant-1' }, query: {} as Record<string, string>, path: '/tenant-1/my-assistants' },
}))

vi.mock('../api', () => ({ default: { get: mocks.get, post: mocks.post, put: mocks.put, delete: mocks.del } }))
vi.mock('../composables/useTenantEvents', () => ({ useTenantEventRefresh: mocks.live }))
vi.mock('../composables/aiModelCatalog', async original => ({ ...await original<object>(), ensureModelCatalog: mocks.catalog }))
vi.mock('vue-router', () => ({
  useRoute: () => mocks.route,
  useRouter: () => ({ replace: mocks.replace }),
  createRouter: vi.fn(),
  createWebHistory: vi.fn(),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: () => false, locale: { value: 'vi' } }) }))
vi.mock('vuetify', () => ({ useDisplay: () => ({ xs: { value: false } }) }))

const global = { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true }

function assistant(overrides: Partial<Assistant> = {}): Assistant {
  return {
    id: 'a1', name: 'Mai tồn kho', description: 'Tra tồn', system_prompt: 'Bạn lo tồn kho.', tools: ['inventory_by_sku'], knowledge_tags: [],
    provider: 'openai', model: 'model-a', budget_usd: 0, delegates: [], is_active: true, ...overrides,
  }
}
function options(overrides: Partial<AssistantOptions> = {}): AssistantOptions {
  return {
    tools: [
      { name: 'search_knowledge', group: 'knowledge', writes: false, needs: [] },
      { name: 'inventory_by_sku', group: 'products', writes: false, needs: [] },
      { name: 'lookup_order', group: 'orders', writes: false, needs: ['orders'] },
    ],
    providers: [{ provider: 'openai', default_model: 'model-a' }, { provider: 'gemini', default_model: 'model-b' }],
    enabled: true,
    limits: { agents: 3, open_tasks: 2, budget_usd: 1, max_budget_usd: 5, schedules: 3 },
    ...overrides,
  }
}
function schedule(overrides: Partial<AssistantSchedule> = {}): AssistantSchedule {
  return {
    id: 's1', assistant_id: 'a1', title: 'Tồn sáng', goal: 'Liệt kê mã sắp hết', expected: '', budget_usd: 0, when: { repeat: 'weekly', weekdays: [1, 2, 3, 4, 5], month_day: 0, time: '08:00' },
    chat_id: '', on: true, next_run_at: '2026-12-28T01:00:00Z', ...overrides,
  }
}
const base = '/tenants/tenant-1/my-assistants'

beforeEach(() => {
  vi.clearAllMocks()
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role: 'member', permissions: { personal_assistants: 'rw' } } as never
})

describe('currentWork', () => {
  it('shows what waits for the person before what runs or waits', () => {
    const at = (task_id: string, status: AssistantWork['status'], assistant_id = 'a1') => ({ assistant_id, task_id, root_id: task_id, title: task_id, status })
    const work = [at('q', 'queued'), at('r', 'running'), at('w', 'waiting_human'), at('other', 'waiting_human', 'a2')]
    expect(currentWork(work, 'a1')?.task_id).toBe('w')
    expect(currentWork(work, 'a3')).toBeUndefined()
  })
})

describe('MyAssistants', () => {
  function serve(list: Assistant[], work: AssistantWork[] = [], opts = options(), schedules: AssistantSchedule[] = []) {
    mocks.get.mockImplementation(async (url: string) => ({ data: url === base ? { assistants: list, work } : url.endsWith('/schedules') ? { schedules, time_zone: 'Asia/Ho_Chi_Minh' } : opts }))
  }

  const select = vi.fn()
  // The panel shows the page's own parts in its slots.
  const page = () => shallowMount(MyAssistants, {
    global: { ...global, stubs: { AgentTasksPanel: { name: 'AgentTasksPanel', props: AgentTasksPanel.props, emits: ['live'], methods: { select, loadAgents: vi.fn() }, template: '<div><slot name="agents" /><slot name="agent" /></div>' }, AssistantRail: false, AssistantCard: false, AssistantSchedules: false } },
  })

  it('shows each assistant with its work, and one with only its own', async () => {
    serve([assistant({ delegates: ['a2'] }), assistant({ id: 'a2', name: 'Lan', is_active: false })],
      [{ assistant_id: 'a1', task_id: 'child', root_id: 'root', title: 'Tra kho', status: 'running' }])
    const wrapper = page()
    await flushPromises()
    const panel = wrapper.findComponent({ name: 'AgentTasksPanel' })
    expect(panel.props()).toMatchObject({ mine: true, canEdit: true, paused: false, agentId: undefined })
    expect(wrapper.find('[data-testid="assistant-a1"]').text()).toContain('Mai tồn kho')
    expect(wrapper.find('[data-testid="assistant-a1"]').text()).toContain('Tra kho')
    expect(wrapper.find('[data-testid="assistant-a2"]').text()).toContain('ma_paused')
    expect(wrapper.findComponent(AssistantCard).exists()).toBe(false)

    await wrapper.find('[data-testid="assistant-a1"]').trigger('click')
    expect(panel.props('agentId')).toBe('a1')
    expect(wrapper.findComponent(AssistantCard).props()).toMatchObject({ mates: 'Lan', work: { root_id: 'root' } })
    expect(wrapper.find('[data-testid="assistant-work-a1"]').text()).toContain('Tra kho')
    await wrapper.find('[data-testid="assistant-work-a1"]').trigger('click')
    expect(select).toHaveBeenCalledWith('root')

    const dialog = wrapper.findComponent(AssistantDialog)
    await wrapper.find('[data-testid="assistant-edit-a1"]').trigger('click')
    expect(dialog.props()).toMatchObject({ modelValue: true, assistant: { id: 'a1' } })
    await wrapper.find('[data-testid="assistant-create"]').trigger('click')
    expect(dialog.props('assistant')).toBeNull()
    // Again: everyone's.
    await wrapper.find('[data-testid="assistant-a1"]').trigger('click')
    expect(panel.props('agentId')).toBeUndefined()
  })

  it('lists the schedules of all assistants or of one, and switches them', async () => {
    serve([assistant(), assistant({ id: 'a2', name: 'Lan' })], [], options(), [schedule(), schedule({ id: 's2', assistant_id: 'a2', on: false, note: 'Bỏ qua lần 08:00', next_run_at: null }),
      schedule({ id: 's3', on: false, over: true, next_run_at: null })])
    const wrapper = page()
    await flushPromises()
    expect(wrapper.find('[data-testid="schedule-s3"]').text()).toContain('ma_schedule_over')
    expect(wrapper.find('[data-testid="schedule-add"]').attributes('disabled')).not.toBe('true') // the third is over
    expect(wrapper.find('[data-testid="schedule-s1"]').text()).toContain('Mai tồn kho · ma_when_workdays')
    expect(wrapper.find('[data-testid="schedule-s2"]').text()).toContain('Bỏ qua lần 08:00')
    wrapper.findComponent(AssistantSchedules).vm.$emit('switch', schedule(), false)
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith(`${base}/schedules/s1`, { ...schedule(), on: false })

    await wrapper.find('[data-testid="assistant-a2"]').trigger('click')
    expect(wrapper.find('[data-testid="schedule-s1"]').exists()).toBe(false)
    const dialog = wrapper.findComponent(ScheduleDialog)
    await wrapper.find('[data-testid="schedule-add"]').trigger('click')
    expect(dialog.props()).toMatchObject({ modelValue: true, schedule: null, assistantId: 'a2', timeZone: 'Asia/Ho_Chi_Minh' })
    await wrapper.find('[data-testid="schedule-s2"] button').trigger('click')
    expect(dialog.props('schedule')?.id).toBe('s2')
    dialog.vm.$emit('open', 'task-9')
    expect(select).toHaveBeenCalledWith('task-9')
  })

  it('hides schedules the company has off, unless the person has some', async () => {
    const off = options({ limits: { ...options().limits, schedules: 0 } })
    serve([assistant()], [], off)
    const none = page()
    await flushPromises()
    expect(none.findComponent(AssistantSchedules).exists()).toBe(false)
    serve([assistant()], [], off, [schedule()])
    const some = page()
    await flushPromises()
    expect(some.findComponent(AssistantSchedules).text()).toContain('ma_schedules_off')
    expect(some.find('[data-testid="schedule-add"]').exists()).toBe(false)
  })

  it('follows the work through the task list, on one stream', async () => {
    serve([assistant()])
    const wrapper = page()
    await flushPromises()
    expect(mocks.live).not.toHaveBeenCalled()
    serve([assistant()], [{ assistant_id: 'a1', task_id: 'root', root_id: 'root', title: 'Tra kho', status: 'running' }])
    wrapper.findComponent({ name: 'AgentTasksPanel' }).vm.$emit('live')
    await flushPromises()
    expect(wrapper.find('[data-testid="assistant-a1"]').text()).toContain('Tra kho')
  })

  it('invites to make the first one, and stops at the limit', async () => {
    serve([])
    const empty = page()
    await flushPromises()
    expect(empty.find('[data-testid="assistants-empty"]').exists()).toBe(true)
    expect(empty.findComponent(AssistantRail).exists()).toBe(false)
    // Work given before stays in reach.
    expect(empty.findComponent({ name: 'AgentTasksPanel' }).exists()).toBe(true)

    serve(['a1', 'a2', 'a3'].map(id => assistant({ id })), [], options({ enabled: false }))
    const full = page()
    await flushPromises()
    expect(full.find('[data-testid="assistant-create"]').attributes('disabled')).toBe('true')
    expect(full.find('[data-testid="assistants-off"]').exists()).toBe(true)
    expect(full.findComponent({ name: 'AgentTasksPanel' }).props('paused')).toBe(true)
  })

  it('only shows them to a person without the edit grant', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { personal_assistants: 'r' } } as never
    serve([assistant()])
    const wrapper = page()
    await flushPromises()
    await wrapper.find('[data-testid="assistant-a1"]').trigger('click')
    expect(wrapper.findComponent(AssistantCard).exists()).toBe(true)
    for (const id of ['assistant-create', 'assistant-edit-a1', 'assistant-delete-a1']) expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'AgentTasksPanel' }).props('canEdit')).toBe(false)
  })

  it('deletes one after asking', async () => {
    serve([assistant()])
    mocks.del.mockResolvedValue({ data: {} })
    const wrapper = page()
    await flushPromises()
    const vm = wrapper.vm as any
    await wrapper.find('[data-testid="assistant-a1"]').trigger('click')
    await wrapper.find('[data-testid="assistant-delete-a1"]').trigger('click')
    expect(vm.removing.id).toBe('a1')
    expect(mocks.del).not.toHaveBeenCalled()
    serve([])
    await vm.remove()
    await flushPromises()
    expect(mocks.del).toHaveBeenCalledWith(`${base}/a1`)
    expect(vm.assistants).toEqual([])
    expect(vm.removing).toBeNull()
  })
})

describe('AssistantDialog', () => {
  function open(extra: Partial<{ assistant: Assistant | null, all: Assistant[], options: AssistantOptions }> = {}) {
    const wrapper = mount(AssistantDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', assistant: null, all: [], options: options(), ...extra }, global: { ...global, stubs: { ToolAccordion: false } }, shallow: true,
    })
    return { wrapper, vm: wrapper.vm as any }
  }

  it("makes one with the person's own prompt, tools, model, budget and team", async () => {
    mocks.post.mockResolvedValue({ data: assistant({ id: 'new' }) })
    const { wrapper, vm } = open({ all: [assistant()] })
    expect(vm.ready).toBe(false)
    expect(vm.form).toMatchObject({ provider: 'openai', model: 'model-a' })
    Object.assign(vm.form, { name: 'Điều phối', system_prompt: 'Chia việc.' })
    vm.setTools(['search_knowledge'], true)
    vm.form.provider = 'gemini'
    vm.pickProvider('gemini')
    vm.form.budget_usd = 2
    vm.form.delegates = ['a1']
    expect(vm.mates).toEqual([{ title: 'Mai tồn kho', value: 'a1' }])
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith(base, expect.objectContaining({
      name: 'Điều phối', system_prompt: 'Chia việc.', tools: ['search_knowledge'], provider: 'gemini', model: 'model-b', budget_usd: 2, delegates: ['a1'], is_active: true,
    }))
    expect(wrapper.emitted('saved')?.[0]).toEqual([assistant({ id: 'new' })])
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([false])
  })

  it('locks a tool the person has no right to, unless it is already ticked', async () => {
    const { wrapper } = open()
    expect(wrapper.find('[data-testid="assistant-tool-lookup_order"]').attributes('disabled')).toBe('true')
    expect(wrapper.find('[data-testid="assistant-tool-inventory_by_sku"]').attributes('disabled')).toBe('false')
    const ticked = open({ assistant: assistant({ tools: ['lookup_order'] }) })
    expect(ticked.wrapper.find('[data-testid="assistant-tool-lookup_order"]').attributes('disabled')).toBe('false')
  })

  it('lists the tools in closed groups that say what is chosen in each', async () => {
    const { wrapper, vm } = open({ assistant: assistant() })
    const text = (id: string) => wrapper.get(`[data-testid="assistant-tool-${id}"]`).text()
    expect(wrapper.findAll('.tool-panel').map(panel => panel.attributes('data-testid'))).toEqual(['assistant-tool-group-products', 'assistant-tool-group-orders', 'assistant-tool-group-knowledge'])
    expect(wrapper.getComponent(ToolAccordion).props('open')).toEqual([])
    expect(text('group-summary-products')).toBe('inventory_by_sku')
    expect(text('group-count-products')).toBe('1/1')
    expect(text('group-count-orders')).toBe('0/1')
    // "Select all" leaves out what the person has no right to.
    expect(wrapper.find('[data-testid="assistant-tool-group-toggle-orders"]').exists()).toBe(false)
    await wrapper.get('[data-testid="assistant-tool-group-toggle-knowledge"]').trigger('click')
    expect(vm.form.tools).toEqual(['inventory_by_sku', 'search_knowledge'])
    await wrapper.get('[data-testid="assistant-tool-group-toggle-products"]').trigger('click')
    expect(vm.form.tools).toEqual(['search_knowledge'])
  })

  it('tells the right to change data from the right to see it', () => {
    const { vm } = open()
    expect(vm.needs({ name: 'propose_order', group: 'orders', writes: true, needs: ['orders', 'crm'], edit: 'orders' })).toBe('ma_tool_needs_edit, CRM')
    expect(vm.needs({ name: 'lookup_order', group: 'orders', writes: false, needs: ['orders'] })).toBe('Đơn hàng')
    expect(vm.needs({ name: 'customer_purchase_history', group: 'orders', writes: false, needs: ['admin'] })).toBe('ma_tool_needs_admin')
  })

  it('edits a copy, never itself as a teammate, and shows which field was refused', async () => {
    const own = assistant()
    const { wrapper, vm } = open({ assistant: own, all: [own, assistant({ id: 'a2', name: 'Lan' })] })
    vm.setTools(['search_knowledge'], true)
    expect(own.tools).toEqual(['inventory_by_sku'])
    expect(vm.mates.map((m: { value: string }) => m.value)).toEqual(['a2'])
    mocks.put.mockRejectedValueOnce({ response: { status: 400, data: { error: 'invalid_agent', field: 'name', message: 'Tên đã có' } } })
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith(`${base}/a1`, expect.objectContaining({ tools: ['inventory_by_sku', 'search_knowledge'] }))
    expect(vm.errors).toEqual({ name: 'Tên đã có' })
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('holds the cost under the company cap and keeps a provider that lost its key', async () => {
    const { vm } = open({ assistant: assistant({ provider: 'claude', budget_usd: 6 }) })
    expect(vm.ready).toBe(false)
    vm.form.budget_usd = 5
    expect(vm.ready).toBe(true)
    expect(vm.providerItems.map((p: { value: string }) => p.value).sort()).toEqual(['claude', 'gemini', 'openai'])
  })
})

describe('scheduleText', () => {
  const say = (key: string, values?: Record<string, unknown>) => `${key} ${JSON.stringify(values || {})}`
  it('says when it runs in few words', () => {
    const at = (when: Partial<AssistantSchedule['when']>) => scheduleText({ repeat: 'weekly', month_day: 0, time: '08:00', ...when }, say)
    expect(at({ weekdays: [0, 1, 2, 3, 4, 5, 6] })).toContain('ma_when_daily')
    expect(at({ weekdays: [5, 1, 2, 3, 4] })).toContain('ma_when_workdays')
    expect(at({ weekdays: [0, 1] })).toContain('ma_day_1 {}, ma_day_0 {}')
    expect(at({ repeat: 'once', date: '2026-12-26' })).toContain('26/12/2026')
    expect(at({ repeat: 'monthly' })).toContain('ma_when_month_end')
    expect(at({ repeat: 'monthly', month_day: 5 })).toContain('ma_when_month_day')
  })
  it('counts the runs of a month and reads the company clock', () => {
    expect(runsAMonth({ repeat: 'daily', month_day: 0, time: '08:00' })).toBe(31)
    expect(runsAMonth({ repeat: 'weekly', weekdays: [1], month_day: 0, time: '08:00' })).toBe(5)
    expect(runsAMonth({ repeat: 'monthly', month_day: 1, time: '08:00' })).toBe(1)
    expect(scheduleTime('2026-12-28T01:00:00Z', 'Asia/Ho_Chi_Minh', 'vi')).toContain('08:00')
  })
})

describe('ScheduleDialog', () => {
  const chats = [{ id: 'oa', channel: 'BBI', kind: 'zalo_oa', can_write: true }, { id: 'ib', channel: 'Internbot', kind: 'personal_zalo', can_write: false }, { id: 'cb', channel: 'Bot', kind: 'personal_zalo', can_write: true }]
  async function open(extra: Record<string, unknown> = {}) {
    mocks.get.mockResolvedValue({ data: { chats } })
    const wrapper = mount(ScheduleDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', schedule: null, assistants: [assistant()], limits: options().limits, timeZone: 'Asia/Ho_Chi_Minh', canEdit: true, ...extra }, global, shallow: true,
    })
    await flushPromises()
    return { wrapper, vm: wrapper.vm as any }
  }

  it('makes one that reports in a chat where the bot may always write', async () => {
    mocks.post.mockResolvedValue({ data: {} })
    const { wrapper, vm } = await open()
    expect(vm.form).toMatchObject({ assistant_id: 'a1', chat_id: 'cb', on: true })
    expect(vm.chatItems.map((c: { props?: { disabled: boolean } }) => !!c.props?.disabled)).toEqual([false, false, true, false])
    expect(vm.ready).toBe(false)
    vm.form.goal = 'Liệt kê mã sắp hết'
    vm.form.when.repeat = 'daily'
    expect(vm.ready).toBe(true)
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith(`${base}/schedules`, expect.objectContaining({ assistant_id: 'a1', goal: 'Liệt kê mã sắp hết', chat_id: 'cb', when: expect.objectContaining({ repeat: 'daily', time: '08:00' }) }))
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('keeps one off while its text changes, and turns a past single time on with a new day', async () => {
    mocks.put.mockResolvedValue({ data: {} })
    const over = schedule({ on: false, over: true, updated_at: 'v1', next_run_at: null, when: { repeat: 'once', date: '2026-12-01', month_day: 0, time: '08:00' } })
    const { wrapper, vm } = await open({ schedule: over })
    await vm.save()
    expect(mocks.put).toHaveBeenLastCalledWith(`${base}/schedules/s1`, expect.objectContaining({ on: false, chat_id: '', updated_at: 'v1' }))
    vm.form.when.date = '2027-01-05'
    await vm.save()
    expect(mocks.put).toHaveBeenLastCalledWith(`${base}/schedules/s1`, expect.objectContaining({ on: true }))
    mocks.put.mockRejectedValueOnce({ response: { data: { error: 'invalid_agent', field: 'date', message: 'ngày giờ này đã qua' } } })
    await vm.save()
    expect(vm.errors).toEqual({ date: 'ngày giờ này đã qua' })
    vm.form.when.repeat = 'daily'
    await vm.save()
    expect(mocks.put).toHaveBeenLastCalledWith(`${base}/schedules/s1`, expect.objectContaining({ on: true }))
    mocks.put.mockRejectedValueOnce({ response: { data: { error: 'schedule_changed', message: 'vừa được sửa' } } })
    await vm.save()
    expect(vm.error).toBe('vừa được sửa')
    expect(wrapper.emitted('stale')).toHaveLength(1)
  })

  it('deletes after a second click', async () => {
    mocks.del.mockResolvedValue({ data: {} })
    const { wrapper } = await open({ schedule: schedule() })
    await wrapper.find('[data-testid="schedule-delete"]').trigger('click')
    expect(mocks.del).not.toHaveBeenCalled()
    await wrapper.find('[data-testid="schedule-delete"]').trigger('click')
    await flushPromises()
    expect(mocks.del).toHaveBeenCalledWith(`${base}/schedules/s1`)
    expect(wrapper.emitted('deleted')).toHaveLength(1)
  })
})

describe('ConfirmZaloDialog', () => {
  const link = `${base}/chats/chat-1`
  const chat = { id: 'chat-1', channel: 'Zalo OA', confirmed_at: null }
  function open() {
    return shallowMount(ConfirmZaloDialog, { props: { tenantId: 'tenant-1', chatId: 'chat-1' }, global })
  }

  it('confirms only when the person says the account is theirs', async () => {
    mocks.get.mockResolvedValue({ data: chat })
    mocks.post.mockResolvedValue({ data: { ...chat, confirmed_at: '2026-12-24T00:00:00Z' } })
    const wrapper = open()
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(link)
    expect(mocks.post).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('ma_zalo_warn')
    await wrapper.find('[data-testid="zalo-confirm"]').trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith(`${link}/confirm`)
    expect(wrapper.find('[data-testid="zalo-confirmed"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="zalo-confirm"]').exists()).toBe(false)
  })

  it.each([403, 404])('says to sign in with the right account when the link is not theirs (%i)', async (status) => {
    mocks.get.mockRejectedValue({ response: { status } })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.find('[data-testid="zalo-error"]').text()).toBe('ma_zalo_not_found')
    expect(wrapper.find('[data-testid="zalo-confirm"]').exists()).toBe(false)
  })

  it('opens from the link and drops it from the address on close', async () => {
    mocks.route.query = { zalo: 'chat-1' }
    mocks.get.mockImplementation(async (url: string) => ({ data: url === link ? chat : url === base ? { assistants: [], work: [] } : url.endsWith('/schedules') ? { schedules: [] } : options() }))
    const wrapper = shallowMount(MyAssistants, { global })
    await flushPromises()
    const dialog = wrapper.findComponent(ConfirmZaloDialog)
    expect(dialog.props('chatId')).toBe('chat-1')
    dialog.vm.$emit('close')
    expect(mocks.replace).toHaveBeenCalledWith({ query: { zalo: undefined } })
    mocks.route.query = {}
  })
})
