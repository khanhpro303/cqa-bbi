// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import ManagedInternalWorkBoard from '../components/chat-memory/ManagedInternalWorkBoard.vue'
import CaseDialog from '../components/chat-memory/CaseDialog.vue'
import InternalWorkStaffDialog from '../components/users/InternalWorkStaffDialog.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), patch: vi.fn(), put: vi.fn(), delete: vi.fn() }))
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

function dispatchDrag(element: Element, type: string, dataTransfer: DataTransfer, clientY = 0, clientX = 0) {
  const event = new Event(type, { bubbles: true, cancelable: true })
  element.dispatchEvent(Object.assign(event, { clientX, clientY, dataTransfer }))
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

  const mountBoard = () => shallowMount(ManagedInternalWorkBoard, {
    props: { tenantId: 't1' },
    global: { renderStubDefaultSlot: true, stubs: { InternalWorkBoardCard: false, IdentityAvatar: false } },
  })
  const boardLists = [
    { id: 'l-new', name: 'Việc mới', status: 'open', color: 'slate', position: 0 },
    { id: 'l-today', name: 'Làm hôm nay', status: 'open', color: 'blue', position: 1 },
    { id: 'l-doing', name: 'Đang làm', status: 'in_progress', color: 'amber', position: 2 },
    { id: 'l-done', name: 'Đã xong', status: 'resolved', color: 'green', position: 3 },
    { id: 'l-cancel', name: 'Đã hủy', status: 'cancelled', color: 'red', position: 4 },
  ]
  const cardsIn = (wrapper: ReturnType<typeof mountBoard>, listId: string) =>
    wrapper.findAll(`[data-list-cards="${listId}"] [data-work-id]`).map(slot => slot.attributes('data-work-id'))
  function serveBoard(cards: object[], placements: object[] = [], extra: Record<string, unknown> = {}) {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/options')) return { data: { can_create: true, employees: [], groups: [], reminder_channels: [] } }
      return { data: { items: structuredClone(cards), lists: boardLists, placements, can_edit_lists: true, ...extra } }
    })
  }

  it('shows the Mia and Châu cards with three attachments and performs versioned status updates', async () => {
    const wrapper = mountBoard()
    await flushPromises()
    expect((wrapper.vm as any).items).toHaveLength(2)
    expect(wrapper.get('[data-testid="managed-work-mia"]').text()).toContain('Bbi Mia Mỹ Anh')
    expect(wrapper.get('[data-testid="managed-work-chau"]').text()).toContain('3 tệp')
    await (wrapper.vm as any).move((wrapper.vm as any).items[1], 'in_progress')
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/managed-internal-work/chau', { version: 2, status: 'in_progress' })
  })

  it('shows the assignee photo and falls back for a broken or invalid URL', async () => {
    const avatar = 'https://example.test/mia.png'
    serveBoard([
      { ...items[0], assignee_avatar: avatar },
      { ...items[1], assignee_avatar: 'http://example.test/chau.png' },
    ])
    const wrapper = mountBoard()
    await flushPromises()
    const mia = wrapper.get('[data-testid="managed-work-mia"] .work-avatar')
    const chau = wrapper.get('[data-testid="managed-work-chau"] .work-avatar')
    const image = mia.get('img')
    expect(image.attributes()).toMatchObject({ src: avatar, referrerpolicy: 'no-referrer', draggable: 'false' })
    expect(chau.find('img').exists()).toBe(false)
    expect(chau.text()).toBe('BC')
    await image.trigger('error')
    expect(mia.find('img').exists()).toBe(false)
    expect(mia.text()).toBe('BA')
  })

  it('removes a deleted card when the list view updates the board', async () => {
    const wrapper = mountBoard()
    await wrapper.setProps({ canDelete: true })
    await flushPromises()
    await wrapper.get('[data-testid="managed-work-chau"] button').trigger('click')
    expect(wrapper.getComponent(CaseDialog).props()).toMatchObject({ caseId: 'chau', canDelete: true, modelValue: true })
    serveBoard([items[0]])
    await wrapper.setProps({ deletedCaseId: 'chau' })
    await flushPromises()
    expect(wrapper.find('[data-testid="managed-work-chau"]').exists()).toBe(false)
    expect(wrapper.getComponent(CaseDialog).props('modelValue')).toBe(false)
  })

  it('falls back to one list per status when the server sends no lists, changing only the status', async () => {
    const wrapper = mountBoard()
    await flushPromises()
    expect(cardsIn(wrapper, 'default-open')).toEqual(['chau'])
    expect(cardsIn(wrapper, 'default-in_progress')).toEqual(['mia'])
    expect(wrapper.find('[data-testid="board-add-list"]').exists()).toBe(false)
    const vm = wrapper.vm as any
    await vm.placeCard(vm.items[1], vm.lists[1], null)
    expect(mocks.patch).toHaveBeenCalledExactlyOnceWith('/tenants/t1/managed-internal-work/chau', { version: 2, status: 'in_progress' })
    expect(mocks.put).not.toHaveBeenCalled()
  })

  it('shows cards in their pinned lists, and in the first list of their status once a bot changed the status', async () => {
    const cards = [
      { ...items[1], id: 'a', title: 'A', position: 30 },
      { ...items[1], id: 'b', title: 'B', position: 10 },
      { ...items[1], id: 'c', title: 'C', position: 20 },
      { ...items[1], id: 'legacy', title: 'Việc Internbot', version: 0, position: 0, created_at: '2026-12-12T00:00:00Z' },
      { ...items[0], id: 'moved', title: 'Bot đã chuyển', status: 'in_progress' },
      { ...items[1], id: 'gone', title: 'Đã hủy', status: 'cancelled' },
    ]
    serveBoard(cards, [
      { case_id: 'c', list_id: 'l-today', position: 5, pinned: true },
      { case_id: 'a', list_id: 'l-today', position: 1, pinned: true },
      { case_id: 'moved', list_id: 'l-today', position: 3, pinned: true },
    ])
    const wrapper = mountBoard()
    await flushPromises()
    expect(cardsIn(wrapper, 'l-new')).toEqual(['b', 'legacy'])
    expect(cardsIn(wrapper, 'l-today')).toEqual(['a', 'c'])
    expect(cardsIn(wrapper, 'l-doing')).toEqual(['moved'])
    expect(cardsIn(wrapper, 'l-cancel')).toEqual(['gone'])
    expect(wrapper.get('[data-list-id="l-today"]').text()).toContain('Cần làm')
    expect(wrapper.find('[data-testid="board-add-list"]').exists()).toBe(true)
  })

  it('moves a card to a list of another status in one request, before the next visible card', async () => {
    serveBoard([
      { ...items[1], id: 'chau' },
      { ...items[0], id: 'x1', position: 1 },
      { ...items[0], id: 'x2', position: 2 },
    ])
    mocks.put.mockResolvedValue({ data: {
      item: { ...items[1], id: 'chau', status: 'in_progress', version: 3 },
      ranks: [{ case_id: 'chau', list_id: 'l-doing', position: 1.5, pinned: true }], renumbered: false, status_changed: true,
    } })
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.placeCard(vm.items[0], vm.lists[2], 'x2')
    expect(mocks.patch).not.toHaveBeenCalled()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith('/tenants/t1/internal-work-board/cards/chau',
      { list_id: 'l-doing', before_id: 'x2', from_status: 'open', version: 2 })
    expect(cardsIn(wrapper, 'l-doing')).toEqual(['x1', 'chau', 'x2'])
    expect(vm.items[0].version).toBe(3)
    expect(wrapper.text()).toContain('Đã chuyển sang Đang làm')
  })

  it('uses the shared board and complaint API for complaint cards', async () => {
    const base = '/tenants/t1/customer-cases/board'
    const complaint = {
      id: 'case-1', title: 'Giao thiếu hàng', status: 'open', receipt_code: 'KN0001',
      attachment_count: 2, customer_name: 'Chị An', customer_code: 'KH001', created_at: '2020-01-01T00:00:00Z',
      assignee_name: 'Bbi Mia Mỹ Anh', assignee_avatar: 'https://example.test/mia.png',
    }
    mocks.get.mockResolvedValue({ data: { data: [complaint], lists: boardLists, placements: [], can_edit_lists: true } })
    mocks.put.mockResolvedValue({ data: {
      item: { ...complaint, status: 'in_progress', assignee_avatar: 'https://example.test/mia-updated.png' },
      ranks: [{ case_id: complaint.id, list_id: 'l-doing', position: 1, pinned: true }],
    } })
    const complaintBoard = shallowMount(ManagedInternalWorkBoard, {
      props: { tenantId: 't1', caseKind: 'complaint' },
      global: { renderStubDefaultSlot: true, stubs: { InternalWorkBoardCard: false, IdentityAvatar: false } },
    })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledExactlyOnceWith(base)
    expect(cardsIn(complaintBoard, 'l-new')).toEqual(['case-1'])
    expect(complaintBoard.get('[data-testid="managed-work-case-1"]').text()).toContain('2 tệp')
    expect(complaintBoard.get('[data-testid="managed-work-case-1"]').text()).toContain('Quá hạn')
    expect(complaintBoard.get('[data-testid="managed-work-case-1"] .work-avatar img').attributes('src')).toBe(complaint.assignee_avatar)
    expect(complaintBoard.find('[data-testid="managed-work-create"]').exists()).toBe(false)

    const vm = complaintBoard.vm as any
    vm.search = '#KN0001'
    await flushPromises()
    expect(cardsIn(complaintBoard, 'l-new')).toEqual(['case-1'])
    await vm.placeCard(vm.items[0], vm.lists[2], null)
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(`${base}/cards/case-1`,
      { list_id: 'l-doing', before_id: '', from_status: 'open', version: 0 })
    expect(cardsIn(complaintBoard, 'l-doing')).toEqual(['case-1'])
    expect(complaintBoard.get('[data-testid="managed-work-case-1"] .work-avatar img').attributes('src')).toBe('https://example.test/mia-updated.png')

    await complaintBoard.get('[data-testid="managed-work-case-1"] button').trigger('click')
    expect(complaintBoard.getComponent(CaseDialog).props()).toMatchObject({
      caseKind: 'complaint', caseId: 'case-1', modelValue: true,
    })
    await complaintBoard.setProps({ canMoveCards: false })
    expect(complaintBoard.get('[data-testid="managed-work-case-1"]').attributes('draggable')).toBe('false')
    await vm.placeCard(vm.items[0], vm.lists[0], null)
    expect(mocks.put).toHaveBeenCalledTimes(1)
  })

  it('drops a dragged card at the end of another list, and does nothing for a drop back in place or outside the lists', async () => {
    serveBoard([{ ...items[1], id: 'chau' }, { ...items[1], id: 'other', position: 9 }])
    mocks.put.mockResolvedValue({ data: { item: { ...items[1], id: 'chau' }, ranks: [{ case_id: 'chau', list_id: 'l-today', position: 1024, pinned: true }], renumbered: false } })
    const wrapper = mountBoard()
    await flushPromises()
    const board = wrapper.get('[data-testid="managed-work-board"]').element
    const source = wrapper.get('[data-testid="managed-work-chau"]').element
    const today = wrapper.get('[data-list-id="l-today"]').element
    const transfer = new DataTransfer()

    // Dropped where it started: nothing is saved.
    dispatchDrag(source, 'dragstart', transfer)
    dispatchDrag(wrapper.get('[data-list-cards="l-new"]').element, 'dragover', transfer, -1)
    dispatchDrag(wrapper.get('[data-list-cards="l-new"]').element, 'drop', transfer, -1)
    await flushPromises()
    expect(mocks.put).not.toHaveBeenCalled()

    // Dragged over a list, then dropped on the empty board past the last list.
    dispatchDrag(source, 'dragstart', transfer)
    dispatchDrag(today, 'dragover', transfer)
    dispatchDrag(board, 'drop', transfer, 0, 5000)
    await flushPromises()
    expect(mocks.put).not.toHaveBeenCalled()
    expect(cardsIn(wrapper, 'l-new')).toEqual(['chau', 'other'])

    dispatchDrag(source, 'dragstart', transfer)
    dispatchDrag(today, 'dragover', transfer)
    await wrapper.vm.$nextTick()
    expect(today.classList).toContain('work-list--over')
    dispatchDrag(today, 'drop', transfer)
    await flushPromises()
    expect(mocks.patch).not.toHaveBeenCalled()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith('/tenants/t1/internal-work-board/cards/chau',
      { list_id: 'l-today', before_id: '', from_status: 'open', version: 2 })
    expect(cardsIn(wrapper, 'l-today')).toEqual(['chau'])
    expect(today.classList).not.toContain('work-list--over')
  })

  it('restores the card and reloads when the board changed underneath', async () => {
    serveBoard([{ ...items[1], id: 'chau' }])
    mocks.put.mockRejectedValue(Object.assign(new Error('stale'), { isAxiosError: true, response: { status: 409, data: { message: 'Bảng vừa được người khác sắp xếp lại. Bảng đã được tải lại.' } } }))
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    mocks.get.mockClear()
    await vm.placeCard(vm.items[0], vm.lists[2], null)
    await flushPromises()
    expect(cardsIn(wrapper, 'l-new')).toEqual(['chau'])
    expect(vm.items[0].status).toBe('open')
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/managed-internal-work')
    expect(wrapper.text()).toContain('Bảng vừa được người khác sắp xếp lại')
  })

  it('locks a card while its move is saving, and a failed move does not undo a newer reload', async () => {
    serveBoard([{ ...items[1], id: 'chau' }])
    let fail!: (error: unknown) => void
    mocks.put.mockReturnValue(new Promise((_, reject) => { fail = reject }))
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    const pending = vm.placeCard(vm.items[0], vm.lists[1], null)
    await flushPromises()
    expect(cardsIn(wrapper, 'l-today')).toEqual(['chau'])
    expect(wrapper.get('[data-testid="managed-work-chau"]').attributes('draggable')).toBe('false')
    expect(wrapper.get('[data-testid="managed-work-chau"]').classes()).toContain('work-card--saving')
    await vm.placeCard(vm.items[0], vm.lists[0], null)
    expect(mocks.put).toHaveBeenCalledTimes(1)

    // Someone else moved it meanwhile; the reload shows their move.
    serveBoard([{ ...items[1], id: 'chau', status: 'in_progress', version: 5 }])
    await vm.load()
    fail(new Error('offline'))
    await pending
    await flushPromises()
    expect(cardsIn(wrapper, 'l-doing')).toEqual(['chau'])
    expect(vm.items[0].version).toBe(5)
    expect(wrapper.get('[data-testid="managed-work-chau"]').attributes('draggable')).toBe('true')
  })

  it('reads the board again instead of applying a late answer over a newer reload', async () => {
    serveBoard([{ ...items[1], id: 'chau' }])
    let succeed!: (value: unknown) => void
    mocks.put.mockReturnValue(new Promise(resolve => { succeed = resolve }))
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    const pending = vm.placeCard(vm.items[0], vm.lists[1], null)
    await flushPromises()
    // Someone else moved it on after this move; the reload shows their move.
    serveBoard([{ ...items[1], id: 'chau', status: 'resolved', version: 9 }])
    await vm.load()
    mocks.get.mockClear()
    succeed({ data: { item: { ...items[1], id: 'chau', version: 2 }, ranks: [{ case_id: 'chau', list_id: 'l-today', position: 1024, pinned: true }], renumbered: false } })
    await pending
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/managed-internal-work')
    expect(cardsIn(wrapper, 'l-done')).toEqual(['chau'])
    expect(vm.items[0].version).toBe(9)
  })

  it('does not guess a place when the card it was dropped above has left the list', async () => {
    serveBoard([{ ...items[1], id: 'chau' }, { ...items[1], id: 'other', position: 9 }])
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.placeCard(vm.items[0], vm.lists[1], 'gone')
    await flushPromises()
    expect(mocks.put).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Bảng vừa thay đổi')
  })

  it('moves Internbot work in the same request and asks before cancelling', async () => {
    serveBoard([{ ...items[1], id: 'legacy', version: 0 }])
    mocks.put.mockResolvedValue({ data: {
      item: { ...items[1], id: 'legacy', version: 0, status: 'cancelled' },
      ranks: [{ case_id: 'legacy', list_id: 'l-cancel', position: 1024, pinned: true }], renumbered: false, status_changed: true,
    } })
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    const pending = vm.placeCard(vm.items[0], vm.lists[4], null)
    await flushPromises()
    expect(mocks.put).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="board-confirm"]').trigger('click')
    await pending
    expect(mocks.patch).not.toHaveBeenCalled()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith('/tenants/t1/internal-work-board/cards/legacy',
      { list_id: 'l-cancel', before_id: '', from_status: 'open', version: 0 })
    expect(cardsIn(wrapper, 'l-cancel')).toEqual(['legacy'])
  })

  it('opens a card from its title button, which keyboards reach', async () => {
    serveBoard([{ ...items[1], id: 'chau' }])
    const wrapper = mountBoard()
    await flushPromises()
    const card = wrapper.get('[data-testid="managed-work-chau"]')
    expect(card.attributes('tabindex')).toBeUndefined()
    const open = card.get('button.work-card-open')
    expect(open.attributes('aria-label')).toContain('Mở chi tiết')
    await open.trigger('click')
    expect((wrapper.vm as any).$.setupState.selectedId).toBe('chau')
    const overdue = wrapper.get('[data-testid="managed-work-overdue"]')
    expect(overdue.attributes('aria-pressed')).toBe('false')
    await overdue.trigger('click')
    expect(overdue.attributes('aria-pressed')).toBe('true')
  })

  it('saves a new list order and puts it back when saving fails', async () => {
    serveBoard([])
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    mocks.put.mockResolvedValueOnce({ data: { lists: [boardLists[0], boardLists[2], boardLists[1], boardLists[3], boardLists[4]] } })
    await vm.reorderLists('l-doing', 'l-today')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/internal-work-board/lists/order', { list_ids: ['l-new', 'l-doing', 'l-today', 'l-done', 'l-cancel'] })
    expect(vm.lists.map((list: { id: string }) => list.id)).toEqual(['l-new', 'l-doing', 'l-today', 'l-done', 'l-cancel'])
    mocks.put.mockRejectedValueOnce(new Error('offline'))
    await vm.reorderLists('l-cancel', 'l-new')
    expect(vm.lists.map((list: { id: string }) => list.id)).toEqual(['l-new', 'l-doing', 'l-today', 'l-done', 'l-cancel'])
  })

  it('sends the list a new card was added from with the create request', async () => {
    serveBoard([{ ...items[1], id: 'chau' }], [{ case_id: 'chau', list_id: 'l-today', position: 1, pinned: true }])
    mocks.post.mockResolvedValue({ data: { items: [{ id: 'new-1' }, { id: 'new-2' }] } })
    const wrapper = mountBoard()
    await flushPromises()
    const vm = wrapper.vm as any
    wrapper.findAll('.work-list-add-card').at(1)!.trigger('click')
    await flushPromises()
    vm.draft.title = 'Gọi lại khách'
    vm.draft.assigneeIds = ['mia']
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    const body = mocks.post.mock.calls[0]![1] as FormData
    expect(body.get('board_list_id')).toBe('l-today')
    expect(mocks.put).not.toHaveBeenCalled()

    // The list was deleted meanwhile: nothing was created, and the next try goes to the first open list.
    mocks.post.mockReset().mockRejectedValueOnce(Object.assign(new Error('stale'), { isAxiosError: true, response: { status: 409, data: { error: 'board_stale', message: 'Bảng vừa được người khác sắp xếp lại.' } } }))
    wrapper.findAll('.work-list-add-card').at(1)!.trigger('click')
    await flushPromises()
    vm.draft.title = 'Gọi lại khách'
    vm.draft.assigneeIds = ['mia']
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    await flushPromises()
    expect(wrapper.text()).toContain('Cột vừa bị xóa hoặc thay đổi')
    mocks.post.mockResolvedValueOnce({ data: { items: [] } })
    vm.createFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    await vm.createWork()
    expect((mocks.post.mock.calls[1]![1] as FormData).get('board_list_id')).toBeNull()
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
          ChannelSelect: false,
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
    const wrapper = shallowMount(InternalWorkStaffDialog, { props: { modelValue: true, tenantId: 't1', user, users: [user, { user_id: 'owner', name: 'Owner' }, { user_id: 'mia', name: 'Mia' }, { user_id: 'chau', name: 'Châu' }] }, global: { mocks: { $t: (key: string) => key } } })
    await flushPromises()
    expect((wrapper.vm as any).form.assignee_user_ids).toEqual(['mia', 'chau'])
    await (wrapper.vm as any).save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/managed-internal-work/staff/manager-1', expect.objectContaining({ job_title: 'Trưởng nhóm', assignee_user_ids: ['mia', 'chau'] }))
  })

  it('cannot save over settings it failed to load', async () => {
    mocks.get.mockReset().mockRejectedValue(new Error('500'))
    mocks.put.mockReset()
    const user = { user_id: 'mia', name: 'Mia' }
    const wrapper = shallowMount(InternalWorkStaffDialog, { props: { modelValue: true, tenantId: 't1', user, users: [user] }, global: { mocks: { $t: (key: string) => key } } })
    await flushPromises()
    await (wrapper.vm as any).save()
    expect(mocks.put).not.toHaveBeenCalled()
  })

  describe('department', () => {
    const user = { user_id: 'mia', name: 'Mia' }
    const open = async (data: object) => {
      mocks.get.mockResolvedValueOnce({ data })
      const wrapper = shallowMount(InternalWorkStaffDialog, { props: { modelValue: true, tenantId: 't1', user, users: [user] }, global: { renderStubDefaultSlot: true, mocks: { $t: (key: string) => key } } })
      await flushPromises()
      return { form: () => (wrapper.vm as any).form, select: wrapper.find('[data-testid="staff-department"]'), text: wrapper.find('[data-testid="staff-department-text"]'), wrapper }
    }
    const departments = ['Sales', 'Kho vận & Bảo hành']

    it('is chosen from the list of the Drive folder', async () => {
      const { form, select, text, wrapper } = await open({ department: 'Kho vận & Bảo hành', departments })
      expect(select.exists()).toBe(true)
      expect(text.exists()).toBe(false)
      expect(form().department).toBe('Kho vận & Bảo hành')
      expect((wrapper.vm as any).unlisted).toBe(false)
    })

    it.each(['Maketing', 'Sales\uFEFF', 'sales'])('keeps a stored department that is not in the list, and says so: %j', async (department) => {
      const { form, wrapper } = await open({ department, departments })
      expect((wrapper.vm as any).unlisted).toBe(true)
      mocks.put.mockResolvedValueOnce({ data: {} })
      await (wrapper.vm as any).save()
      expect(mocks.put).toHaveBeenLastCalledWith('/tenants/t1/managed-internal-work/staff/mia', expect.objectContaining({ department }))
      form().department = 'Sales'
      expect((wrapper.vm as any).unlisted).toBe(false)
    })

    it('stays empty until someone chooses', async () => {
      const { form, wrapper } = await open({ department: '', departments })
      expect(form().department).toBeNull()
      expect((wrapper.vm as any).unlisted).toBe(false)
    })

    it('is typed when there is no list', async () => {
      const { form, select, text } = await open({ department: 'CSKH', departments: [] })
      expect(select.exists()).toBe(false)
      expect(text.exists()).toBe(true)
      expect(form().department).toBe('CSKH')
    })

    const notice = '[data-testid="staff-departments-unreadable"]'
    it('warns that the list is the last readable one', async () => {
      const { select, wrapper } = await open({ department: 'Sales', departments, departments_unreadable: true })
      expect(select.exists()).toBe(true)
      expect(wrapper.find(notice).text()).toBe('uo_departments_last_read')
    })

    it('warns when no list was ever read', async () => {
      const { text, wrapper } = await open({ department: 'Sales', departments: [], departments_unreadable: true })
      expect(text.exists()).toBe(true)
      expect(wrapper.find(notice).text()).toBe('uo_departments_unread')
    })

    it('does not warn about a readable list', async () => {
      const { wrapper } = await open({ department: 'Sales', departments, departments_unreadable: false })
      expect(wrapper.find(notice).exists()).toBe(false)
    })
  })
})
