// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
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

describe('managed internal work board', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockImplementation(async (url: string) => {
      if (url.endsWith('/options')) return { data: { can_create: true, employees: [{ user_id: 'mia', name: 'Bbi Mia Mỹ Anh' }, { user_id: 'chau', name: 'Bbi - Châu Châu' }], groups: [{ id: 'group-sales', name: 'Nhóm Sales nội bộ' }] } }
      return { data: { items: structuredClone(items), total: 2 } }
    })
    mocks.patch.mockReset().mockResolvedValue({ data: { item: { ...items[1], status: 'in_progress', version: 3 } } })
    mocks.post.mockReset().mockResolvedValue({ data: { items: [] } })
    mocks.put.mockReset()
  })

  it('shows the Mia and Châu cards with three attachments and performs versioned status updates', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    expect((wrapper.vm as any).items).toHaveLength(2)
    expect(wrapper.get('[data-testid="managed-work-mia"]').text()).toContain('Bbi Mia Mỹ Anh')
    expect(wrapper.get('[data-testid="managed-work-chau"]').text()).toContain('3 tệp')
    await (wrapper.vm as any).move((wrapper.vm as any).items[1], 'in_progress')
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/managed-internal-work/chau', { version: 2, status: 'in_progress' })
  })

  it('builds one multipart batch with two assignees and exactly three PDFs', async () => {
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1' } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.title = 'Thông báo 3 CTKM'
    vm.draft.assigneeIds = ['mia', 'chau']
    vm.draft.deliveryGroupId = 'group-sales'
    vm.draft.dueAt = '2026-12-12T15:00'
    vm.draft.reminderAt = '2026-12-12T14:30'
    vm.draft.attachments = [1, 2, 3].map(n => new File(['%PDF'], `KM27${n}.pdf`, { type: 'application/pdf' }))
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    const form = mocks.post.mock.calls[0]![1] as FormData
    expect(form.getAll('assignee_ids')).toEqual(['mia', 'chau'])
    expect(form.get('delivery_group_id')).toBe('group-sales')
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
