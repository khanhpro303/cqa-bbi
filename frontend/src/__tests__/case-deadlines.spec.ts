// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import CaseDialog from '../components/chat-memory/CaseDialog.vue'
import InternalWorkBoardCard from '../components/chat-memory/InternalWorkBoardCard.vue'
import ManagedInternalWorkBoard from '../components/chat-memory/ManagedInternalWorkBoard.vue'
import { isCaseOverdue } from '../components/chat-memory/labels'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ user: { id: 'staff' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const global = { renderStubDefaultSlot: true, mocks: { $t: (key: string) => key } }
const oldCase = { status: 'open', created_at: '2000-01-01T00:00:00Z', severity: 'medium', type: 'other', title: 'Kiểm tra' }
const future = new Date(Date.now() + 86_400_000).toISOString()
const past = '2000-01-02T00:00:00Z'

describe('case deadlines', () => {
  it('uses a complaint deadline before falling back to the exact 24-hour threshold', () => {
    const threshold = Date.parse(past)
    expect(isCaseOverdue(oldCase, false, threshold - 1)).toBe(false)
    expect(isCaseOverdue(oldCase, false, threshold)).toBe(true)
    expect(isCaseOverdue({ ...oldCase, complaint_due_at: future }, false)).toBe(false)
    expect(isCaseOverdue({ ...oldCase, complaint_due_at: past }, false)).toBe(true)
    expect(isCaseOverdue({ ...oldCase, status: 'resolved', complaint_due_at: past }, false)).toBe(false)
  })

  it('uses the latest complaint deadline after a move, including when it was cleared', async () => {
    const card = { ...oldCase, id: 'complaint' }
    mocks.get.mockResolvedValue({ data: {
      data: [{ ...card, complaint_due_at: future }],
      lists: [
        { id: 'todo', name: 'Mới', status: 'open', color: 'slate', position: 0 },
        { id: 'doing', name: 'Đang xử lý', status: 'in_progress', color: 'amber', position: 1 },
      ],
    } })
    mocks.put.mockResolvedValue({ data: {
      item: { ...card, status: 'in_progress' },
      ranks: [{ case_id: card.id, list_id: 'doing', position: 1, pinned: true }],
    } })
    const wrapper = shallowMount(ManagedInternalWorkBoard, { props: { tenantId: 't1', caseKind: 'complaint' }, global })
    await flushPromises()
    const cardBeforeMove = wrapper.getComponent(InternalWorkBoardCard)
    expect(cardBeforeMove.props()).toMatchObject({ overdue: false, showDueDate: true })
    cardBeforeMove.vm.$emit('move-to', 'doing')
    await flushPromises()
    expect(wrapper.getComponent(InternalWorkBoardCard).props()).toMatchObject({ overdue: true, showDueDate: false, listId: 'doing' })
    wrapper.unmount()
  })

  it('saves and clears a deadline but blocks saving an incomplete date', async () => {
    const deadline = '2027-01-15T13:45'
    const iso = new Date(deadline).toISOString()
    let saved = { ...oldCase, id: 'complaint', complaint_due_at: '' }
    mocks.get.mockImplementation(async (url: string) => ({ data: url.endsWith('/complaint') ? { case: saved } : [] }))
    mocks.patch.mockReset().mockImplementation(async (_url: string, body: { complaint_due_at: string }) => {
      saved = { ...saved, complaint_due_at: body.complaint_due_at }
      return { data: { case: saved } }
    })
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'complaint', caseKind: 'complaint' },
      global: { ...global, stubs: { VTextField: {
        props: ['modelValue'],
        emits: ['update:modelValue'],
        template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
      } } },
    })
    await flushPromises()
    await wrapper.get('[data-testid="complaint-due-at"]').setValue(deadline)
    await wrapper.get('[data-testid="case-save"]').trigger('click')
    await flushPromises()
    const endpoint = '/tenants/t1/customer-cases/complaint'
    expect(mocks.patch).toHaveBeenNthCalledWith(1, endpoint, { complaint_due_at: iso })
    expect((wrapper.get('[data-testid="complaint-due-at"]').element as HTMLInputElement).value).toBe(deadline)
    const input = wrapper.get<HTMLInputElement>('[data-testid="complaint-due-at"]')
    await input.setValue('')
    const reportValidity = vi.spyOn(input.element, 'reportValidity').mockReturnValueOnce(false)
    await wrapper.get('[data-testid="case-save"]').trigger('click')
    await flushPromises()
    expect(mocks.patch).toHaveBeenCalledTimes(1)
    reportValidity.mockRestore()

    await wrapper.get('[data-testid="case-save"]').trigger('click')
    await flushPromises()
    expect(mocks.patch).toHaveBeenNthCalledWith(2, endpoint, { complaint_due_at: '' })
    wrapper.unmount()
  })
})
