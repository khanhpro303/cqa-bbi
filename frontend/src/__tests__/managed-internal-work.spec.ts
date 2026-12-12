// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import ManagedInternalWorkBoard from '../components/chat-memory/ManagedInternalWorkBoard.vue'
import CaseDialog from '../components/chat-memory/CaseDialog.vue'
import InternalWorkStaffDialog from '../components/users/InternalWorkStaffDialog.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), patch: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ user: { id: 'manager-1' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const items = [
  { id: 'mia', version: 1, batch_id: 'batch-km', title: 'Thông báo KM2702, KM2701, KM2612', detail: 'Gửi 3 PDF', status: 'in_progress', assignee_id: 'mia', assignee_name: 'Bbi Mia Mỹ Anh', creator_user_id: 'manager-1', due_at: '2026-12-12T08:00:00Z', next_reminder_at: '2026-12-12T07:30:00Z', attachment_count: 3, position: 1 },
  { id: 'chau', version: 2, batch_id: 'batch-km', title: 'Thông báo KM2702, KM2701, KM2612', detail: 'Gửi 3 PDF', status: 'open', assignee_id: 'chau', assignee_name: 'Bbi - Châu Châu', creator_user_id: 'manager-1', due_at: '2026-12-12T08:00:00Z', next_reminder_at: '2026-12-12T07:30:00Z', attachment_count: 3, position: 2 },
]

const reminderChannels = [
  { id: 'oa-bbi', name: 'BBI', channel_type: 'zalo_oa' },
  { id: 'staff-zalo', name: 'Đồng nghiệp', channel_type: 'personal_zalo_import' },
]

function dispatchDrag(element: Element, type: string, dataTransfer: DataTransfer, clientY = 0) {
  const event = new Event(type, { bubbles: true, cancelable: true })
  element.dispatchEvent(Object.assign(event, { clientY, dataTransfer }))
}

describe('managed internal work board', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockImplementation(async (url: string) => {
      if (url.endsWith('/options')) return { data: {
        can_create: true,
        employees: [{ user_id: 'mia', name: 'Bbi Mia Mỹ Anh' }, { user_id: 'chau', name: 'Bbi - Châu Châu' }],
        groups: [{ id: 'group-sales', name: 'Nhóm Sales nội bộ' }],
        reminder_channels: reminderChannels,
      } }
      return { data: { items: structuredClone(items), total: 2 } }
    })
    mocks.patch.mockReset().mockResolvedValue({ data: { item: { ...items[1], status: 'in_progress', version: 3 } } })
    mocks.post.mockReset().mockResolvedValue({ data: { items: [] } })
    mocks.put.mockReset()
  })
  afterEach(() => vi.unstubAllGlobals())

  it('shows the Mia and Châu cards with three attachments and performs versioned status updates', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    expect((wrapper.vm as any).items).toHaveLength(2)
    expect(wrapper.get('[data-testid="managed-work-mia"]').text()).toContain('Bbi Mia Mỹ Anh')
    expect(wrapper.get('[data-testid="managed-work-chau"]').text()).toContain('3 tệp')
    await (wrapper.vm as any).move((wrapper.vm as any).items[1], 'in_progress')
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/managed-internal-work/chau', { version: 2, status: 'in_progress' })
  })

  it('restores reordered legacy cards after remount without changing filtered-out cards on a no-op drop', async () => {
    const storage = new Map<string, string>()
    vi.stubGlobal('localStorage', { getItem: storage.get.bind(storage), setItem: storage.set.bind(storage) })
    const cards = [
      { ...items[1], id: 'legacy', title: 'Hiển thị: việc cũ', version: 0, position: 0 },
      { ...items[1], id: 'hidden', title: 'Việc khác', position: 1 },
      { ...items[1], title: 'Hiển thị: việc mới' },
    ]
    mocks.get.mockImplementation(async (url: string) => ({
      data: url.endsWith('/options') ? {} : { items: structuredClone(cards) },
    }))
    const mountBoard = () => shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    const openOrder = (board: ReturnType<typeof mountBoard>) =>
      board.findAll('[data-status="open"] [data-work-id]').map(slot => slot.attributes('data-work-id'))
    const wrapper = mountBoard()
    await flushPromises()
    const source = wrapper.get('[data-testid="managed-work-legacy"]').element
    const target = wrapper.get('[data-testid="managed-work-chau"]').element
    const vm = wrapper.vm as typeof wrapper.vm & { search: string }
    vm.search = 'Hiển thị'
    await vm.$nextTick()
    const transfer = new DataTransfer()

    dispatchDrag(source, 'dragstart', transfer)
    dispatchDrag(target, 'drop', transfer)
    expect(storage.size).toBe(0)
    expect(openOrder(wrapper)).toEqual(['legacy', 'chau'])

    dispatchDrag(source, 'dragstart', transfer)
    dispatchDrag(target, 'dragover', transfer, 10)
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-work-id="chau"]').classes()).toContain('managed-card-slot--after')
    dispatchDrag(target, 'drop', transfer, 10)
    await wrapper.vm.$nextTick()
    expect(openOrder(wrapper)).toEqual(['chau', 'legacy'])
    expect(mocks.patch).not.toHaveBeenCalled()
    wrapper.unmount()

    const reopened = mountBoard()
    await flushPromises()
    expect(openOrder(reopened)).toEqual(['hidden', 'chau', 'legacy'])
    reopened.unmount()
  })

  it('clears a cancelled drag and only patches a status on a cross-column drop', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    const source = wrapper.get('[data-testid="managed-work-chau"]').element
    const destination = wrapper.get('[data-status="in_progress"]').element
    const dataTransfer = new DataTransfer()

    dispatchDrag(source, 'dragstart', dataTransfer)
    dispatchDrag(destination, 'dragover', dataTransfer)
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-status="in_progress"]').classes()).toContain('managed-column--over')
    dispatchDrag(source, 'dragend', dataTransfer)
    dispatchDrag(destination, 'drop', dataTransfer)
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-status="in_progress"]').classes()).not.toContain('managed-column--over')
    expect(mocks.patch).not.toHaveBeenCalled()

    dispatchDrag(source, 'dragstart', dataTransfer)
    dispatchDrag(destination, 'drop', dataTransfer)
    await flushPromises()
    expect(mocks.patch).toHaveBeenCalledExactlyOnceWith('/tenants/t1/managed-internal-work/chau', { version: 2, status: 'in_progress' })
    expect(wrapper.find('[data-status="in_progress"] [data-testid="managed-work-chau"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('keeps group delivery and an explicit private reminder channel separate when creating a batch', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.title = 'Thông báo 3 CTKM'
    vm.draft.assigneeIds = ['mia', 'chau']
    vm.draft.deliveryGroupId = 'group-sales'
    vm.draft.reminderChannelId = 'staff-zalo'
    vm.draft.dueAt = '2026-12-12T15:00'
    vm.draft.reminderAt = '2026-12-12T14:30'
    vm.draft.attachments = [1, 2, 3].map(n => new File(['%PDF'], `KM27${n}.pdf`, { type: 'application/pdf' }))
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    const form = mocks.post.mock.calls[0]![1] as FormData
    expect(form.getAll('assignee_ids')).toEqual(['mia', 'chau'])
    expect(form.get('delivery_group_id')).toBe('group-sales')
    expect(form.get('reminder_channel_id')).toBe('staff-zalo')
    expect((form.getAll('attachments') as File[]).map(file => file.name)).toEqual(['KM271.pdf', 'KM272.pdf', 'KM273.pdf'])
    expect(form.get('due_at')).toBeTruthy()
    expect(form.get('reminder_at')).toBeTruthy()
    expect(vm.snackText).toContain('Nhóm Sales nội bộ')
  })

  it('stops before posting when a previously selected group is unavailable', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.title = 'Thông báo 3 CTKM'
    vm.draft.assigneeIds = ['mia']
    vm.draft.deliveryGroupId = 'group-da-xoa'
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    expect(mocks.post).not.toHaveBeenCalled()
    expect(vm.createError).toContain('không còn khả dụng')
  })

  it('omits the reminder channel when the assignment destination is inherited', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.title = 'Thông báo CTKM'
    vm.draft.assigneeIds = ['mia']
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    const form = mocks.post.mock.calls[0]![1] as FormData
    expect(form.has('reminder_channel_id')).toBe(false)
  })

  it('shows the selected group and file delivery receipts in the case dialog', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work/mia')) return { data: {
        case: { ...items[0], case_kind: 'internal_work', created_at: '2026-12-12T06:00:00Z', customer_name: 'Nội bộ', severity: 'medium', type: 'other' },
        events: [],
        managed: { version: 1, delivery_group_id: 'group-sales', delivery_group_name: 'Nhóm Sales nội bộ' },
        reminders: [{ id: 'pdf-1', kind: 'file', attachment_name: 'KM2702.pdf', status: 'sent', created_at: '2026-12-12T07:00:00Z' }],
      } }
      if (url.endsWith('/internal-work/mia/attachments')) return { data: { data: [] } }
      return { data: [] }
    })
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'mia', caseKind: 'internal_work', managedVersion: 1 },
      global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="managed-work-schedule"]').text()).toContain('Nhóm Sales nội bộ')
    expect(wrapper.get('[data-testid="managed-work-schedule"]').text()).toContain('KM2702.pdf')
    expect(wrapper.find('[data-testid="managed-work-reminder-channel"]').exists()).toBe(false)
  })

  it('changes and resets a reminder channel without rescheduling or sending a reminder', async () => {
    const managed = { version: 1, can_manage: true, assignment_channel_id: 'staff-zalo', next_reminder_at: items[0]!.next_reminder_at }
    let resolveReminderOptions!: (response: { data: { reminder_channels: typeof reminderChannels } }) => void
    const reminderOptions = new Promise<{ data: { reminder_channels: typeof reminderChannels } }>(resolve => { resolveReminderOptions = resolve })
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work/mia')) return { data: {
        case: { ...items[0], case_kind: 'internal_work', created_at: '2026-12-12T06:00:00Z', customer_name: 'Nội bộ', severity: 'medium', type: 'other' },
        managed, events: [],
      } }
      if (url.endsWith('/options')) return reminderOptions
      return { data: [] }
    })
    mocks.put.mockResolvedValueOnce({ data: { item: { ...managed, version: 2, reminder_channel_id: 'oa-bbi' } } })
      .mockResolvedValueOnce({ data: { item: { ...managed, version: 3 } } })
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'mia', caseKind: 'internal_work', managedVersion: 1, canManageAssignees: true },
      global: {
        mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true,
        stubs: {
          VSelect: {
            props: ['modelValue', 'items'],
            template: `<select :value="modelValue" @change="$emit('update:modelValue', $event.target.value)">
              <option v-for="option in items" :key="option.value" :value="option.value">{{ option.title }}</option>
            </select>`,
          },
        },
      },
    })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/internal-work/assignee-options')
    resolveReminderOptions({ data: { reminder_channels: reminderChannels } })
    await flushPromises()
    const selector = wrapper.get<HTMLSelectElement>('[data-testid="managed-work-reminder-channel"]')
    const summary = () => wrapper.get('[data-testid="managed-work-reminder-channel-summary"]').text()
    expect(selector.text()).toContain('BBI · Zalo OA')
    expect(selector.text()).toContain('Đồng nghiệp · Zalo cá nhân')
    expect(summary()).toContain('Theo kênh giao việc · Đồng nghiệp · Zalo cá nhân')
    expect(wrapper.find('[data-testid="managed-work-save-reminder-channel"]').exists()).toBe(false)

    await selector.setValue('oa-bbi')
    await wrapper.get('[data-testid="managed-work-save-reminder-channel"]').trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenNthCalledWith(1, '/tenants/t1/managed-internal-work/mia/reminder', { version: 1, reminder_channel_id: 'oa-bbi' })
    expect(summary()).toContain('BBI · Zalo OA')

    await selector.setValue('')
    await wrapper.get('[data-testid="managed-work-save-reminder-channel"]').trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenNthCalledWith(2, '/tenants/t1/managed-internal-work/mia/reminder', { version: 2, reminder_channel_id: '' })
    expect(summary()).toContain('Theo kênh giao việc · Đồng nghiệp · Zalo cá nhân')
  })
})

describe('internal work staff settings', () => {
  it('loads and saves job title, manager and explicit assignment scope', async () => {
    mocks.get.mockResolvedValueOnce({ data: { job_title: 'Trưởng nhóm', department: 'CSKH', manager_user_id: 'owner', assignee_user_ids: ['mia', 'chau'] } })
    mocks.put.mockResolvedValueOnce({ data: {} })
    const user = { user_id: 'manager-1', name: 'Quản lý' }
    const wrapper = shallowMount(InternalWorkStaffDialog, { props: { modelValue: true, tenantId: 't1', user, users: [user, { user_id: 'owner', name: 'Owner' }, { user_id: 'mia', name: 'Mia' }, { user_id: 'chau', name: 'Châu' }] } })
    await flushPromises()
    expect((wrapper.vm as any).form.assignee_user_ids).toEqual(['mia', 'chau'])
    await (wrapper.vm as any).save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/managed-internal-work/staff/manager-1', expect.objectContaining({ job_title: 'Trưởng nhóm', assignee_user_ids: ['mia', 'chau'] }))
  })
})
