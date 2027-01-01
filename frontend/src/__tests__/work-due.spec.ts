// @vitest-environment happy-dom
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import CaseDialog from '../components/chat-memory/CaseDialog.vue'
import InternalWorkBoardCard from '../components/chat-memory/InternalWorkBoardCard.vue'
import ManagedInternalWorkBoard from '../components/chat-memory/ManagedInternalWorkBoard.vue'
import WorkDueEditor from '../components/chat-memory/WorkDueEditor.vue'
import InternalWorkAlertSettings from '../components/channels/InternalWorkAlertSettings.vue'
import { normalizeInternalWorkAlertSettings, readInternalWorkAlertSettings } from '../components/channels/internalWorkAlertSettings'
import WorkDeadlineSettings from '../components/settings/WorkDeadlineSettings.vue'
import { dateTimeInputValue } from '../components/chat-memory/labels'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), patch: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ user: { id: 'staff' } }) }))
const text = (key: string, values?: Record<string, unknown>) => values ? `${key} ${Object.values(values).join(' ')}` : key
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => text(key, values) }) }))

const field = { props: ['modelValue', 'errorMessages', 'readonly'], emits: ['update:modelValue'],
  template: '<div><input :value="modelValue" :readonly="readonly" @input="$emit(\'update:modelValue\', $event.target.value)" /><i>{{ errorMessages && errorMessages[0] }}</i></div>' }
const button = { props: ['disabled', 'loading', 'type'], template: '<button :type="type || \'button\'" :disabled="disabled || loading"><slot /></button>' }
const slot = { template: '<div><slot /></div>' }
const stubs = { VTextField: field, VBtn: button, VIcon: true, VSpacer: true, VAlert: slot, VCard: slot, VChip: slot, VSheet: slot, VProgressLinear: true, IdentityAvatar: true,
  VMenu: { props: ['modelValue'], emits: ['update:modelValue'], template: '<div><slot name="activator" :props="{ onClick: () => $emit(\'update:modelValue\', true) }" /><div v-if="modelValue"><slot /></div></div>' } }
const global = { stubs, mocks: { $t: text } }
const due = new Date(Date.now() + 26 * 3_600_000).toISOString()
const later = dateTimeInputValue(new Date(Date.now() + 50 * 3_600_000).toISOString())
const id = (name: string) => `[data-testid="${name}"]`

beforeEach(() => Object.values(api).forEach(call => call.mockReset()))

describe('the due time editor', () => {
  const show = (props: object) => mount(WorkDueEditor, { props: { tenantId: 't1', workId: 'w1', version: 0, dueAt: due, dueSource: 'ai', reason: 'Khách chờ', editable: true, ...props }, global })

  it('changes assigned work at the version seen, and recorded work without one', async () => {
    api.patch.mockResolvedValueOnce({ data: { item: { id: 'w1', version: 5 } } }).mockResolvedValueOnce({ data: { case: { id: 'w1' } } })
    const assigned = show({ version: 4 })
    expect(assigned.text()).toContain('Khách chờ')
    expect(assigned.get(id('work-due-save')).attributes('disabled')).toBeDefined()
    await assigned.get('input').setValue(later)
    await assigned.get('form').trigger('submit')
    await flushPromises()
    expect(api.patch).toHaveBeenLastCalledWith('/tenants/t1/managed-internal-work/w1', { version: 4, due_at: new Date(later).toISOString() })
    expect(assigned.emitted('saved')).toEqual([[{ id: 'w1', version: 5 }]])

    const recorded = show({})
    await recorded.get(id('work-due-remove')).trigger('click')
    await flushPromises()
    expect(api.patch).toHaveBeenLastCalledWith('/tenants/t1/internal-work/w1', { due_at: '', seen_due_at: due })
    expect(recorded.emitted('saved')).toEqual([[{ id: 'w1' }]])
  })

  it('says why a change was refused and keeps what was typed', async () => {
    api.patch.mockRejectedValueOnce({ isAxiosError: true, response: { status: 403, data: { message: 'Chỉ người giao đổi được' } } })
      .mockRejectedValueOnce({ isAxiosError: true, response: { status: 409, data: {} } })
    const wrapper = show({ version: 2 })
    await wrapper.get('input').setValue(later)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('Chỉ người giao đổi được')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('iw_due_conflict')
    expect(wrapper.get('input').element.value).toBe(later)
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('only explains to people who may not change it', () => {
    const wrapper = show({ editable: false })
    expect(wrapper.text()).toContain('Khách chờ')
    expect(wrapper.find('input').exists()).toBe(false)
  })
})

describe('a card on the board', () => {
  const item = { id: 'w1', title: 'Kiểm tồn FF901', status: 'open', due_at: due, due_source: 'ai' as const, due_reason: 'Khách hỏi tồn', version: 0, can_progress: true }
  const show = (change: object, props: object = { tenantId: 't1' }) => mount(InternalWorkBoardCard, {
    props: { item: { ...item, ...change }, lists: [], listId: 'l', listName: 'Mới', overdue: false, canMoveUp: false, canMoveDown: false, ...props }, global })

  it('marks a due time AI proposed and opens its editor without opening the card', async () => {
    const wrapper = show({})
    expect(wrapper.find(id('work-card-due-ai')).exists()).toBe(true)
    await wrapper.get(id('work-card-due')).trigger('click')
    expect(wrapper.emitted('open')).toBeUndefined()
    const editor = wrapper.getComponent(WorkDueEditor)
    expect(editor.props()).toMatchObject({ workId: 'w1', version: 0, editable: true, reason: 'Khách hỏi tồn' })
    editor.vm.$emit('saved', { id: 'w1' } as any)
    await flushPromises()
    expect(wrapper.emitted('due-saved')).toHaveLength(1)
    expect(wrapper.findComponent(WorkDueEditor).exists()).toBe(false)
  })

  it('follows who may change each kind of work', async () => {
    const assignee = show({ version: 3, can_progress: true, can_manage: false })
    await assignee.get(id('work-card-due')).trigger('click')
    expect(assignee.getComponent(WorkDueEditor).props('editable')).toBe(false)
    expect(show({ version: 3, can_manage: false, due_source: 'staff' }).find(id('work-card-due')).exists()).toBe(false)
    expect(show({ version: 3, can_manage: true, due_source: 'staff' }).find(id('work-card-due')).exists()).toBe(true)
    expect(show({ status: 'resolved', due_source: 'staff' }).find(id('work-card-due')).exists()).toBe(false)
    // A complaint keeps its own due time.
    expect(show({}, {}).find(id('work-card-due')).exists()).toBe(false)
  })
})

describe('the details of a work', () => {
  const work = { id: 'w1', case_kind: 'internal_work', title: 'Kiểm tồn FF901', status: 'open', severity: 'medium', type: 'other', created_at: due }
  async function show(data: object) {
    api.get.mockImplementation(async (url: string) => url.endsWith('/internal-work/w1') ? { data: { events: [], ...data } } : { data: { data: [] } })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'w1', caseKind: 'internal_work' },
      global: { renderStubDefaultSlot: true, mocks: { $t: text }, stubs: { WorkDueEditor: false, VTextField: field, VBtn: button } } })
    await flushPromises()
    return wrapper
  }

  it('shows and changes the due time of recorded work, keeping a typed note', async () => {
    const wrapper = await show({ case: { ...work, due_at: due, due_source: 'ai', due_reason: 'Khách hỏi tồn' } })
    expect(wrapper.find(id('work-due-ai')).exists()).toBe(true)
    expect(wrapper.get(id('work-due-reason')).text()).toContain('Khách hỏi tồn')
    ;(wrapper.vm as any).form.note = 'Đang đếm'
    await wrapper.get(id('work-due-edit')).trigger('click')
    wrapper.getComponent(WorkDueEditor).vm.$emit('saved', { ...work, due_at: new Date(later).toISOString(), due_source: 'staff' } as any)
    await flushPromises()
    expect(wrapper.find(id('work-due-ai')).exists()).toBe(false)
    expect(wrapper.findComponent(WorkDueEditor).exists()).toBe(false)
    expect((wrapper.vm as any).form.note).toBe('Đang đếm')
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('does not drop a typed due time when the rest is saved', async () => {
    const wrapper = await show({ case: { ...work, due_at: due, due_source: 'ai' } })
    ;(wrapper.vm as any).form.note = 'Đang đếm'
    await wrapper.get(id('work-due-edit')).trigger('click')
    await wrapper.getComponent(WorkDueEditor).get('input').setValue(later)
    await (wrapper.vm as any).save()
    expect(api.patch).not.toHaveBeenCalled()
    expect((wrapper.vm as any).snackText).toBe('iw_due_unsaved')
    expect(wrapper.getComponent(WorkDueEditor).get('input').element.value).toBe(later)
  })

  it('lets only managers of assigned work change it, while it is open', async () => {
    const managed = { version: 2, due_at: due, due_source: 'staff' }
    expect((await show({ case: work, managed: { ...managed, can_manage: false } })).find(id('work-due-edit')).exists()).toBe(false)
    expect((await show({ case: work, managed: { ...managed, can_manage: true } })).find(id('work-due-edit')).exists()).toBe(true)
    expect((await show({ case: { ...work, status: 'resolved' }, managed: { ...managed, can_manage: true } })).find(id('work-due-edit')).exists()).toBe(false)
  })
})

describe('the form for new work', () => {
  async function show(canSuggest: boolean) {
    api.get.mockImplementation(async (url: string) => url.endsWith('/options')
      ? { data: { can_create: true, can_suggest_due: canSuggest, employees: [{ user_id: 'mia', name: 'Mia' }], groups: [], reminder_channels: [] } }
      : { data: { items: [], lists: [] } })
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true, mocks: { $t: text },
      stubs: { VForm: { template: '<form><slot /></form>', methods: { validate: () => ({ valid: true }) } } } } })
    await flushPromises()
    await wrapper.get(id('managed-work-create')).trigger('click')
    return wrapper
  }

  it('offers a due time only where the company turned it on', async () => {
    expect((await show(false)).find(id('managed-work-suggest-due')).exists()).toBe(false)
  })

  it('sends the proposal as one, and a changed time as the person’s own', async () => {
    const remind = new Date(Date.parse(due) - 54_000_000).toISOString()
    api.post.mockImplementation(async (url: string) => ({ data: url.endsWith('/suggest-due') ? { due_at: due, due_level: 'trong_ngay', due_reason: 'Kiểm tồn', remind_at: remind } : { items: [] } }))
    const wrapper = await show(true)
    const vm = wrapper.vm as any
    Object.assign(vm.draft, { title: 'Kiểm tồn FF901', assigneeIds: ['mia'] })
    await wrapper.get(id('managed-work-suggest-due')).trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/tenants/t1/managed-internal-work/suggest-due', { title: 'Kiểm tồn FF901', detail: '' })
    expect(vm.draft.dueAt).toBe(dateTimeInputValue(due))
    expect(vm.draft.reminderAt).toBe(dateTimeInputValue(remind))
    expect(wrapper.get(id('managed-work-suggestion')).text()).toContain('Kiểm tồn')
    await vm.createWork()
    const sent = api.post.mock.calls.at(-1)![1] as FormData
    expect([sent.get('due_source'), sent.get('due_level'), sent.get('due_reason')]).toEqual(['ai', 'trong_ngay', 'Kiểm tồn'])

    vm.draft.dueAt = later
    await vm.createWork()
    expect((api.post.mock.calls.at(-1)![1] as FormData).has('due_source')).toBe(false)
  })
})

describe('settings', () => {
  it('keeps due times off until a channel turns them on, with or without alerts', async () => {
    expect(readInternalWorkAlertSettings({ enabled: true }).auto_deadline).toBe(false)
    expect(normalizeInternalWorkAlertSettings(readInternalWorkAlertSettings({ auto_deadline: true }))).toMatchObject({ enabled: false, auto_deadline: true })
    api.get.mockResolvedValue({ data: [] })
    const wrapper = shallowMount(InternalWorkAlertSettings, { props: { modelValue: readInternalWorkAlertSettings({}), tenantId: 't1', channelId: 'c1', channelType: 'zalo_oa' } as any,
      global: { renderStubDefaultSlot: true, mocks: { $t: text } } })
    await flushPromises()
    expect(wrapper.find(id('iw-auto-deadline')).exists()).toBe(true)
  })

  it('saves the length of each level and refuses what makes no sense', async () => {
    const saved = { urgent_hours: 2, same_day_cutoff: '15:00', next_day_time: '12:00', normal_days: 1, long_days: 3 }
    api.get.mockResolvedValue({ data: saved })
    api.put.mockImplementation(async (_url: string, body: object) => ({ data: body }))
    const wrapper = mount(WorkDeadlineSettings, { props: { tenantId: 't1', canEdit: true }, global })
    await flushPromises()
    const hours = wrapper.get(`${id('work-deadline-f-urgent_hours')} input`)
    await hours.setValue('0')
    await wrapper.get(id('work-deadline-save')).trigger('click')
    expect(api.put).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('work_deadline_invalid_number')
    await hours.setValue('4')
    await wrapper.get(id('work-deadline-save')).trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/t1/settings/work-deadlines', { ...saved, urgent_hours: 4 })
    expect(wrapper.text()).toContain('work_deadline_saved')

    const reader = mount(WorkDeadlineSettings, { props: { tenantId: 't1', canEdit: false }, global })
    await flushPromises()
    expect(reader.find(id('work-deadline-save')).exists()).toBe(false)
  })
})
