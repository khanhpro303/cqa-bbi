// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import CasesPanel from '../components/chat-memory/CasesPanel.vue'
import CaseDialog from '../components/chat-memory/CaseDialog.vue'
import InternalWorkAssigneesDialog from '../components/chat-memory/InternalWorkAssigneesDialog.vue'
import { buildSystemUserOptions, elapsedMinutes, formatCaseDuration, matchesFoldedSearch, mergeCaseImages, parseCaseImages, waitingHours } from '../components/chat-memory/labels'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const sampleCase = {
  id: 'c1', subject_type: 'user', subject_id: 'u1', customer_name: 'Anh Bình', customer_code: 'KH01',
  type: 'product_defect', severity: 'high', title: 'Kính FF800 bị nứt', detail: 'Nhận hàng thấy nứt',
  evidence: 'kính nứt rồi em', images: '[{"url":"https://f1.zdn.vn/a.jpg","description":"kính nứt"}]',
  status: 'open', source: 'bot', followup_count: 1, assignee_name: '', assignee_id: '',
  customer_update: '', resolution: '', opened_session_id: 's1', created_at: new Date().toISOString(),
}

describe('Complaint cases panel', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases')) return { data: { data: [sampleCase], total: 1, counts: { open: 1, resolved: 2 } } }
      if (url.endsWith('/customer-cases/c1')) return { data: { case: sampleCase, events: [] } }
      if (url.endsWith('/users')) return { data: [{ user_id: 'u-staff', name: 'Hậu', email: 'h@x' }, { user_id: 'u-other', name: 'Hậu', email: 'hau2@x' }] }
      return { data: {} }
    })
    mocks.patch.mockReset()
    mocks.put.mockReset()
  })

  it.each([
    ['complaint', 'customer-cases'],
    ['internal_work', 'internal-work'],
  ] as const)('confirms permanent deletion in the %s dialog and closes on success', async (caseKind, resource) => {
    mocks.get.mockImplementation(async (url: string) => url.endsWith('/c1')
      ? { data: { case: { ...sampleCase, case_kind: caseKind }, events: [] } }
      : { data: [] })
    mocks.delete.mockReset().mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({})
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'c1', caseKind },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="case-delete"]').exists()).toBe(false)
    await wrapper.setProps({ canDelete: true })
    await wrapper.get('[data-testid="case-delete"]').trigger('click')
    expect(mocks.delete).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="case-delete-confirm"]').trigger('click')
    await flushPromises()
    expect(mocks.delete).toHaveBeenCalledWith(`/tenants/t1/${resource}/c1`)
    expect(wrapper.text()).toContain('cc_delete_failed')
    expect(wrapper.emitted('deleted')).toBeUndefined()
    await wrapper.get('[data-testid="case-delete-confirm"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
    expect(wrapper.emitted('deleted')).toEqual([['c1']])
  })

  it('refreshes the list after its detail dialog deletes a case', async () => {
    const wrapper = shallowMount(CasesPanel, { props: { tenantId: 't1', canDelete: true }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    expect(wrapper.find('[data-testid="case-c1"]').exists()).toBe(true)
    mocks.get.mockResolvedValueOnce({ data: { data: [], total: 0 } })
    wrapper.getComponent(CaseDialog).vm.$emit('deleted', 'c1')
    await flushPromises()
    expect(wrapper.find('[data-testid="case-c1"]').exists()).toBe(false)
    expect(wrapper.getComponent(CaseDialog).props('caseId')).toBe('')
    expect(wrapper.emitted('deleted')).toEqual([['c1']])
  })

  it('lists open cases first and filters by status', async () => {
    const wrapper = shallowMount(CasesPanel, { props: { tenantId: 't1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/customer-cases', { params: expect.objectContaining({ status: 'active', page: 1 }) })
    const vm = wrapper.vm as any
    expect(vm.cases).toHaveLength(1)
    vm.status = 'resolved'
    await vm.load(1)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/t1/customer-cases', { params: expect.objectContaining({ status: 'resolved' }) })
  })

  it('shows one customer\'s cases in the profile', async () => {
    shallowMount(CasesPanel, { props: { tenantId: 't1', compact: true, subjectType: 'group', subjectId: 'g1', customerCode: 'KH01' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/customer-cases', {
      params: expect.objectContaining({ status: 'all', subject_type: 'group', subject_id: 'g1', customer_code: 'KH01' }),
    })
  })

  it('loads internal work separately and reports exact processing duration', async () => {
    const resolved = {
      ...sampleCase,
      case_kind: 'internal_work',
      work_ref: '8231461891e0',
      work_source: 'internbot',
      status: 'resolved',
      created_at: '2026-12-01T01:15:00Z',
      resolved_at: '2026-12-02T04:45:00Z',
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work')) return { data: { data: [resolved], total: 1, counts: { resolved: 1 }, channels: [] } }
      if (url.endsWith('/internal-work/c1')) return { data: { case: resolved, events: [] } }
      return { data: [] }
    })
    const wrapper = shallowMount(CasesPanel, {
      props: { tenantId: 't1', caseKind: 'internal_work' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/internal-work', {
      params: expect.objectContaining({ case_kind: 'internal_work', status: 'active' }),
    })
    expect((wrapper.vm as any).internalWork).toBe(true)
    expect((wrapper.vm as any).durationLabel(resolved.created_at, resolved.resolved_at)).toBe('iw_days_hours')
    expect((wrapper.vm as any).compactDurationLabel(resolved.created_at, resolved.resolved_at)).toBe('iw_days_hours_compact')
    expect(elapsedMinutes(resolved.created_at, resolved.resolved_at)).toBe(1_650)
    const durationEl = wrapper.get('[data-testid="internal-work-duration"]')
    expect(durationEl.find('.iw-duration-badge--resolved').exists()).toBe(true)
    expect(durationEl.get('.iw-duration-badge').attributes('title')).toBe('iw_resolved_in')
    expect(durationEl.text()).toContain('iw_days_hours_compact')
  })

  it('renders compact overdue and normal duration badges without overflowing adjacent cells', async () => {
    const overdueWork = {
      ...sampleCase,
      id: 'iw-overdue',
      case_kind: 'internal_work' as const,
      status: 'open',
      created_at: new Date(Date.now() - (70 * 3_600_000)).toISOString(),
      due_at: new Date(Date.now() - 3_600_000).toISOString(),
    }
    const freshWork = {
      ...sampleCase,
      id: 'iw-fresh',
      case_kind: 'internal_work' as const,
      status: 'in_progress',
      created_at: new Date(Date.now() - (3 * 3_600_000)).toISOString(),
    }
    const undatedWork = { ...overdueWork, id: 'iw-undated', due_at: undefined }
    const workStillInTime = { ...overdueWork, id: 'iw-in-time', due_at: new Date(Date.now() + 3_600_000).toISOString() }
    mocks.get.mockResolvedValue({
      data: { data: [overdueWork, freshWork, undatedWork, workStillInTime], total: 4, counts: { open: 3, in_progress: 1 }, channels: [] },
    })
    const wrapper = shallowMount(CasesPanel, {
      props: { tenantId: 't1', caseKind: 'internal_work' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()

    const overdueBadge = wrapper.get('[data-testid="case-iw-overdue"] [data-testid="case-active-duration"]')
    expect(overdueBadge.classes()).toContain('iw-duration-badge--overdue')
    expect(overdueBadge.attributes('title')).toBe('iw_processing')
    expect(overdueBadge.text()).toContain('iw_days_hours_compact')
    expect(overdueBadge.html()).toContain('mdi-timer-alert-outline')

    const freshBadge = wrapper.get('[data-testid="case-iw-fresh"] [data-testid="case-active-duration"]')
    expect(freshBadge.classes()).toContain('iw-duration-badge--normal')
    expect(freshBadge.attributes('title')).toBe('iw_processing')
    expect(freshBadge.text()).toContain('cc_hours')
    expect(freshBadge.html()).toContain('mdi-timer-outline')
    expect(wrapper.findAll('.iw-duration-badge--overdue')).toHaveLength(1)
  })

  it('does not label a cancelled internal work item as resolved', async () => {
    const cancelled = {
      ...sampleCase,
      case_kind: 'internal_work',
      work_ref: 'cancelled',
      status: 'cancelled',
      resolved_at: '2026-12-02T04:45:00Z',
    }
    mocks.get.mockResolvedValue({ data: { data: [cancelled], total: 1, counts: { cancelled: 1 }, channels: [] } })
    const wrapper = shallowMount(CasesPanel, {
      props: { tenantId: 't1', caseKind: 'internal_work' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="internal-work-duration"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="case-active-duration"]').exists()).toBe(false)
  })

  it('uses the internal-work detail API and keeps assignment read-only for members', async () => {
    const work = {
      ...sampleCase,
      case_kind: 'internal_work' as const,
      assignee_name: 'Bbi - Châu',
      assignee_zalo_id: '20003',
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work/c1')) return { data: { case: work, events: [] } }
      if (url.endsWith('/users')) throw new Error('members must not load the assignee picker')
      return { data: [] }
    })
    mocks.patch.mockResolvedValue({ data: { case: { ...work, status: 'resolved' } } })
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'c1', caseKind: 'internal_work', canManageAssignees: false, canOpenSource: false },
      global: { mocks: { $t: (k: string) => k } },
    })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/internal-work/c1')
    expect(mocks.get).not.toHaveBeenCalledWith('/tenants/t1/users')
    expect(mocks.get).not.toHaveBeenCalledWith('/tenants/t1/internal-work/assignee-options')
    expect(wrapper.find('[data-testid="case-assignee"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="case-assignee-readonly"]').text()).toContain('Bbi - Châu')
    expect(wrapper.find('[data-testid="case-assignee-zalo-id"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="case-open-session"]').exists()).toBe(false)

    const vm = wrapper.vm as any
    vm.form.status = 'resolved'
    vm.form.resolution = 'Đã báo kho'
    vm.form.assignee = 'Người khác'
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/internal-work/c1', {
      status: 'resolved',
      resolution: 'Đã báo kho',
    })
  })

  it('renders compact internal-work rows and deduplicates legacy detail/history/reporter text in CaseDialog', async () => {
    const rawMsg = 'cho anh lấy thêm cái quần nữa dc 2 km dc hen bé'
    const staffTask = 'Nhân viên tiếp nhận yêu cầu thêm 1 quần vào đơn/CTKM 2 món và chốt mẫu quần khách chọn.'
    const legacyWork = {
      ...sampleCase,
      id: 'iw-legacy',
      case_kind: 'internal_work' as const,
      work_ref: '4ae534abffb3',
      work_source: 'internbot' as const,
      subject_type: 'group' as const,
      subject_id: 'zg-1',
      zalo_group_id: 'zg-1',
      customer_name: '',
      customer_code: 'S079',
      reporter_name: 'Youen Dat',
      channel_name: 'karien đoàn',
      source_group_name: 'HỖ TRỢ - S079 Tài Đạt',
      title: rawMsg,
      detail: `${rawMsg}\n${staffTask}`,
      evidence: '',
      status: 'open',
      created_at: '2026-12-03T01:27:00Z',
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work')) return { data: { data: [legacyWork], total: 1, counts: { open: 1 }, channels: [] } }
      if (url.endsWith('/internal-work/iw-legacy')) {
        return {
          data: {
            case: legacyWork,
            events: [
              { id: 'e-open', kind: 'opened', actor: 'bot', actor_name: 'internbot', text: `${rawMsg}\n${rawMsg}\n${staffTask}`, created_at: '2026-12-03T01:27:00Z' },
              { id: 'e-note', kind: 'note', actor: 'staff', actor_name: 'Châu', text: 'Đã báo kho kiểm tra size', created_at: '2026-12-03T02:00:00Z' },
            ],
          },
        }
      }
      if (url.endsWith('/internal-work/iw-legacy/attachments')) return { data: { data: [] } }
      return { data: [] }
    })

    const panel = shallowMount(CasesPanel, {
      props: { tenantId: 't1', caseKind: 'internal_work' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    const rowText = panel.get('[data-testid="case-iw-legacy"]').text()
    expect(rowText).toContain('#4ae534abffb3')
    expect(rowText).toContain('S079')
    expect(rowText).toContain('Youen Dat')
    expect(rowText).toContain('HỖ TRỢ - S079 Tài Đạt · karien đoàn')
    expect(rowText).not.toContain('cc_source_group')
    expect(panel.find('[data-testid="quick-resolve-iw-legacy"]').exists()).toBe(true)

    const dialog = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'iw-legacy', caseKind: 'internal_work', canManageAssignees: false },
      global: { mocks: { $t: (k: string) => k }, stubs: { MessageText: false } },
    })
    await flushPromises()
    const dialogHtml = dialog.html()
    expect(dialog.find('[data-testid="case-alert-none"]').exists()).toBe(false)
    expect(dialog.text()).toContain('iw_history')
    expect(dialog.text()).not.toContain('cc_alert_history')
    expect(dialog.text()).not.toContain('cc_reporter')
    expect(dialogHtml).not.toContain('surface-variant')
    expect(dialogHtml).toContain('mdi-clock-outline')
    expect(dialogHtml).toContain('mdi-calendar-outline')
    expect((dialog.vm as any).displayDetail).toBe(staffTask)
    expect(dialog.get('.case-detail-body').text()).toBe(staffTask)
    const openedEventText = dialog.get('[data-testid="case-event-opened"]').text()
    expect(openedEventText).toContain('iw_event_opened')
    expect(openedEventText).toContain('iw_source_internbot')
    expect(openedEventText).not.toContain(staffTask)
    expect(openedEventText).not.toContain(rawMsg)
    expect(dialog.get('[data-testid="case-event-note"]').text()).toContain('Đã báo kho kiểm tra size')
  })

  it('quick-resolves an active internal work item and supports undo without opening the modal', async () => {
    const activeWork = {
      ...sampleCase,
      id: 'iw-open',
      case_kind: 'internal_work' as const,
      work_ref: 'de8babd7660e',
      work_source: 'internbot' as const,
      status: 'open',
      title: 'Kiểm tra hỗ trợ găng Rust Man mất 1 chiếc',
      detail: 'Em xem có hỗ trợ được chị không @Bbi Mia\nChờ từ tháng 3 tới hết năm rồi\nGăng rust man bị mất 1 chiếc bên phải, chỉ còn 1 chiếc bên trái',
    }
    const doneWork = { ...activeWork, id: 'iw-done', status: 'resolved' }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work')) return { data: { data: [activeWork, doneWork], total: 2, counts: { open: 1, resolved: 1 }, channels: [] } }
      if (url.endsWith('/internal-work/iw-open')) {
        return {
          data: {
            case: activeWork,
            events: [
              { id: 'e-open', kind: 'opened', actor: 'bot', actor_name: 'internbot', text: activeWork.detail, created_at: '2026-12-03T02:48:00Z' },
              { id: 'e-follow', kind: 'followup', actor: 'bot', actor_name: 'internbot', text: 'Khách gửi thêm ảnh\nKhách gửi thêm ảnh', created_at: '2026-12-03T03:00:00Z' },
            ],
          },
        }
      }
      if (url.endsWith('/internal-work/iw-open/attachments')) return { data: { data: [] } }
      return { data: [] }
    })
    mocks.patch.mockResolvedValue({ data: { case: { ...activeWork, status: 'resolved' } } })

    const panel = shallowMount(CasesPanel, {
      props: { tenantId: 't1', caseKind: 'internal_work' },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    expect(panel.find('[data-testid="quick-resolve-iw-open"]').exists()).toBe(true)
    expect(panel.find('[data-testid="quick-resolve-iw-done"]').exists()).toBe(false)

    await panel.get('[data-testid="quick-resolve-iw-open"]').trigger('click')
    await flushPromises()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/internal-work/iw-open', { status: 'resolved' })
    expect((panel.vm as any).cases).toHaveLength(2)

    await (panel.vm as any).undoQuickResolve()
    await flushPromises()
    expect(mocks.patch).toHaveBeenLastCalledWith('/tenants/t1/internal-work/iw-open', { status: 'open' })

    const dialog = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'iw-open', caseKind: 'internal_work', canManageAssignees: false },
      global: { mocks: { $t: (k: string) => k }, stubs: { MessageText: false } },
    })
    await flushPromises()
    const opened = dialog.get('[data-testid="case-event-opened"]').text()
    expect(opened).not.toContain('Găng rust man')
    const followup = dialog.get('[data-testid="case-event-followup"]').text()
    expect(followup).toContain('iw_event_followup')
    expect(followup).toContain('Khách gửi thêm ảnh')
  })

  it('opens a linked work item directly and loads its exact attachment', async () => {
    const caseId = '1dd97edf-faba-4de2-bf51-9d2673d68602'
    const imageId = '27d2a5ad8d384f4f93c3d0f7bc673b81'
    const fileId = 'f6622d0412214e16931ab92e4fd9be67'
    const videoId = 'b99e09fa7a9e4520af4214db22f0e0ed'
    const work = { ...sampleCase, id: caseId, case_kind: 'internal_work' as const }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith(`/internal-work/${caseId}`)) return { data: { case: work, events: [] } }
      if (url.endsWith(`/internal-work/${caseId}/attachments`)) return {
        data: { data: [
          { id: imageId, type: 'image', name: 'mau-3x.jpg' },
          { id: fileId, type: 'file', name: 'bao-gia.pdf' },
          { id: videoId, type: 'video', name: 'Video khách gửi' },
        ] },
      }
      if (url.endsWith(`/attachments/${imageId}`)) return { data: new Blob(['image'], { type: 'image/jpeg' }) }
      if (url.endsWith(`/attachments/${fileId}`)) return { data: new Blob(['pdf'], { type: 'application/pdf' }) }
      if (url.endsWith(`/attachments/${videoId}`)) return {
        data: new Blob(['video'], { type: 'video/mp4' }),
        headers: { 'content-disposition': "attachment; filename*=UTF-8''Video%20kh%C3%A1ch%20g%E1%BB%ADi.mp4" },
      }
      return { data: [] }
    })
    const createURL = vi.spyOn(URL, 'createObjectURL').mockReturnValueOnce('blob:work-image').mockReturnValueOnce('blob:work-file')
    const revokeURL = vi.spyOn(URL, 'revokeObjectURL')
    const downloadedNames: string[] = []
    const download = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      downloadedNames.push(this.download)
    })
    const wrapper = shallowMount(CaseDialog, {
      props: {
        modelValue: true, tenantId: 't1', caseId, caseKind: 'internal_work',
        requestedAttachmentId: imageId, canManageAssignees: false,
      },
      global: { mocks: { $t: (k: string) => k } },
    })
    await flushPromises()

    expect(mocks.get).toHaveBeenCalledWith(`/tenants/t1/internal-work/${caseId}/attachments`)
    expect(mocks.get).toHaveBeenCalledWith(
      `/tenants/t1/internal-work/${caseId}/attachments/${imageId}`,
      expect.objectContaining({ responseType: 'blob' }),
    )
    expect(wrapper.get('[data-testid="work-attachment-preview"]').attributes('href')).toBe('blob:work-image')
    expect(wrapper.get(`[data-testid="work-attachment-${imageId}"]`).attributes('aria-current')).toBe('true')

    await wrapper.get('[data-testid="work-attachment-download"]').trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(
      `/tenants/t1/internal-work/${caseId}/attachments/${fileId}`,
      expect.objectContaining({ responseType: 'blob' }),
    )
    expect(download).toHaveBeenCalledTimes(1)
    expect(createURL).toHaveBeenCalledTimes(2)

    const video = wrapper.get(`[data-testid="work-attachment-${videoId}"]`)
    expect(video.text()).toContain('Video khách gửi')
    await video.get('[data-testid="work-attachment-download"]').trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(
      `/tenants/t1/internal-work/${caseId}/attachments/${videoId}`,
      expect.objectContaining({ responseType: 'blob' }),
    )
    expect(download).toHaveBeenCalledTimes(2)
    expect(downloadedNames).toEqual(['bao-gia.pdf', 'Video khách gửi.mp4'])
    expect(createURL).toHaveBeenCalledTimes(3)

    wrapper.unmount()
    expect(revokeURL).toHaveBeenCalledWith('blob:work-image')
    download.mockRestore()
    createURL.mockRestore()
    revokeURL.mockRestore()
  })

  it('shows native Zalo assignment details and the mapped whitelist picker to admins', async () => {
    const work = {
      ...sampleCase,
      case_kind: 'internal_work' as const,
      assignee_name: 'Bbi - Châu',
      assignee_zalo_id: '20003',
      assignee_whitelist_id: 'wl-chau',
      assignee_id: 'u-chau',
      assignee_avatar: 'https://s120.zadn.vn/chau.jpg',
    }
    const mappedOptions = [
      {
        whitelist_id: 'wl-chau',
        user_id: 'u-chau',
        zalo_user_id: '20003',
        name: 'Bbi - Châu',
        avatar: 'https://s120.zadn.vn/chau.jpg',
        channel_id: 'oa-1',
        channel_name: 'OA BBI',
        user_name: 'Nguyễn Châu',
        user_email: 'chau@bbi.vn',
      },
      {
        whitelist_id: 'wl-minh',
        user_id: 'u-minh',
        zalo_user_id: '20004',
        name: 'Bbi - Minh',
        avatar: 'https://s120.zadn.vn/minh.jpg',
        channel_id: 'oa-1',
        channel_name: 'OA BBI',
        user_name: 'Trần Minh',
        user_email: 'minh@bbi.vn',
      },
    ]
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work/c1')) return { data: { case: work, events: [] } }
      if (url.endsWith('/internal-work/assignee-options')) return { data: mappedOptions }
      if (url.endsWith('/users')) throw new Error('internal work must pick from mapped whitelist assignees, not raw /users')
      return { data: [] }
    })
    const VAutocompleteStub = defineComponent({
      name: 'VAutocomplete',
      props: {
        modelValue: null,
        items: null,
        search: String,
        clearOnSelect: Boolean,
        menuProps: Object,
        customFilter: Function,
      },
      setup(_, { attrs }) {
        return () => h('div', attrs)
      },
    })
    mocks.patch.mockResolvedValue({ data: { case: { ...work, assignee_whitelist_id: 'wl-minh', assignee_id: 'u-minh', assignee_name: 'Bbi - Minh' } } })
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'c1', caseKind: 'internal_work', canManageAssignees: true },
      global: {
        mocks: { $t: (k: string) => k },
        renderStubDefaultSlot: true,
        stubs: { VAutocomplete: VAutocompleteStub },
      },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="case-assignee"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="case-assignee-zalo-id"]').text()).toContain('20003')
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/internal-work/assignee-options')
    expect(mocks.get).not.toHaveBeenCalledWith('/tenants/t1/users')

    const vm = wrapper.vm as any
    expect(vm.form.whitelistAssignee?.value).toBe('wl-chau')
    const assigneeAutocomplete = wrapper.findComponent(VAutocompleteStub)
    expect(assigneeAutocomplete.props('clearOnSelect')).toBe(true)
    expect(assigneeAutocomplete.props('menuProps')).toMatchObject({ minWidth: 300 })
    const assigneeFilter = assigneeAutocomplete.props('customFilter') as any
    expect(assigneeFilter('', 'chau', { raw: vm.form.whitelistAssignee })).toBe(true)
    expect(assigneeFilter('', 'oa bbi', { raw: vm.form.whitelistAssignee })).toBe(true)
    expect(assigneeFilter('', 'khong-khop', { raw: vm.form.whitelistAssignee })).toBe(false)
    vm.form.whitelistAssignee = vm.whitelistAssigneeOptions.find((o: any) => o.value === 'wl-minh')
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/internal-work/c1', {
      assignee_whitelist_id: 'wl-minh',
    })

    vm.form.whitelistAssignee = null
    await vm.save()
    expect(mocks.patch).toHaveBeenLastCalledWith('/tenants/t1/internal-work/c1', {
      assignee_whitelist_id: '',
    })
  })

  it.each(['', 'u-original'])('preserves the stored assignee %j until staff explicitly reassign the work', async (assigneeId) => {
    const legacyWork = {
      ...sampleCase,
      case_kind: 'internal_work' as const,
      assignee_name: 'Bbi - Châu',
      assignee_zalo_id: '20003',
      assignee_whitelist_id: 'wl-chau',
      assignee_id: assigneeId,
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work/c1')) return { data: { case: legacyWork, events: [] } }
      if (url.endsWith('/internal-work/assignee-options')) return { data: [{
        whitelist_id: 'wl-chau', user_id: 'u-new', zalo_user_id: '20003', name: 'Bbi - Châu', channel_id: 'oa-1',
      }] }
      return { data: [] }
    })
    mocks.patch.mockResolvedValue({ data: { case: { ...legacyWork, status: 'in_progress' } } })
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'c1', caseKind: 'internal_work', canManageAssignees: true },
      global: { mocks: { $t: (k: string) => k } },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.form.whitelistAssignee).toMatchObject({ value: '__legacy__' })
    vm.form.status = 'in_progress'
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/internal-work/c1', { status: 'in_progress' })
    vm.form.whitelistAssignee = vm.whitelistAssigneeOptions.find((o: any) => o.value === 'wl-chau')
    await vm.save()
    expect(mocks.patch).toHaveBeenLastCalledWith('/tenants/t1/internal-work/c1', { assignee_whitelist_id: 'wl-chau' })
  })

  it('renders mapped Zalo avatars in the internal-work table and falls back when missing or unsafe', async () => {
    const withAvatar = {
      ...sampleCase,
      id: 'iw-avatar',
      case_kind: 'internal_work' as const,
      assignee_id: 'u-chau',
      assignee_name: 'Bbi - Châu',
      assignee_zalo_id: '20003',
      assignee_avatar: 'https://s120.zadn.vn/chau.jpg',
    }
    const unsafeAvatar = {
      ...sampleCase,
      id: 'iw-unsafe',
      case_kind: 'internal_work' as const,
      assignee_id: 'u-minh',
      assignee_name: 'Trần Minh',
      assignee_avatar: 'http://insecure.example/minh.jpg',
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/internal-work')) return { data: { data: [withAvatar, unsafeAvatar], total: 2, counts: { open: 2 }, channels: [] } }
      return { data: [] }
    })
    const panel = shallowMount(CasesPanel, {
      props: { tenantId: 't1', caseKind: 'internal_work', canManageAssignees: true },
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true, stubs: { IdentityAvatar: false } },
    })
    await flushPromises()
    const avatarRow = panel.get('[data-testid="case-iw-avatar"]')
    expect(avatarRow.get('[data-testid="internal-work-assignee-avatar"] img').attributes('src')).toBe('https://s120.zadn.vn/chau.jpg')
    const unsafe = panel.get('[data-testid="case-iw-unsafe"] [data-testid="internal-work-assignee-avatar"]')
    expect(unsafe.find('img').exists()).toBe(false)
    expect(unsafe.text()).toBe('TM')
  })

  it('maps Zalo whitelist staff to system users inside InternalWorkAssigneesDialog and reloads on save', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/zalo-whitelist')) {
        return { data: [{ id: 'wl-1', name: 'Bbi - Châu', status: 'active', zalo_user_id: '20003', user_id: '' }] }
      }
      if (url.endsWith('/users')) {
        return { data: [{ user_id: 'user-chau', name: 'Châu', email: 'chau@bbi.vn' }] }
      }
      return { data: { assignees: [], users: [] } }
    })
    mocks.put.mockResolvedValue({ data: { id: 'wl-1', user_id: 'user-chau', user_name: 'Châu', user_email: 'chau@bbi.vn' } })
    const wrapper = shallowMount(InternalWorkAssigneesDialog, {
      props: {
        modelValue: true,
        tenantId: 't1',
        channels: [{ id: 'oa-1', name: 'OA BBI', channel_type: 'zalo_oa' }],
      },
      global: { mocks: { $t: (k: string) => k } },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.mapWhitelistUser(vm.whitelist[0], 'user-chau')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: 'user-chau' })
    expect(vm.whitelist[0].user_id).toBe('user-chau')
    expect(wrapper.emitted('saved')).toBeTruthy()

    // Somebody taught the AI on this Zalo before: ask who uses it now.
    vm.whitelist[0].user_id = ''
    mocks.put.mockRejectedValueOnce({ response: { status: 409, data: { error: 'memory_owner_unconfirmed', taught: 2 } } })
    const linking = vm.mapWhitelistUser(vm.whitelist[0], 'user-chau')
    await flushPromises()
    expect(vm.handover).toMatchObject({ zalo: 'Bbi - Châu', user: 'Châu', taught: 2 })
    vm.answerHandover(true)
    await linking
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: 'user-chau', same_person: true })
    expect(vm.whitelist[0].user_id).toBe('user-chau')
    expect(vm.error).toBe('')
  })

  it('uses plain inline user pickers and filters long whitelist lists in InternalWorkAssigneesDialog', async () => {
    const whitelistRows = [
      { id: 'wl-1', name: 'Lâm Khải', status: 'active', zalo_user_id: '10001', user_id: '', channel: { name: 'OA BBI' } },
      { id: 'wl-2', name: 'Performance', status: 'active', zalo_user_id: '10002', user_id: '', channel: { name: 'OA BBI' } },
      { id: 'wl-3', name: 'Sales Admin 1', status: 'active', zalo_user_id: '10003', user_id: '', channel: { name: 'OA BBI' } },
      { id: 'wl-4', name: 'Sales Admin 2', status: 'active', zalo_user_id: '10004', user_id: '', channel: { name: 'OA BBI' } },
      { id: 'wl-5', name: 'Sales Thị trường 1', status: 'active', zalo_user_id: '10005', user_id: '', channel: { name: 'OA BBI' } },
      { id: 'wl-6', name: 'BB', status: 'active', zalo_user_id: '10006', user_id: '', channel: { name: 'OA BBI' } },
    ]
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/zalo-whitelist')) return { data: whitelistRows }
      if (url.endsWith('/users')) return { data: [{ user_id: 'user-chau', name: 'Nguyễn Châu', email: 'chau@bbi.vn', role: 'admin' }] }
      return { data: { assignees: [], users: [] } }
    })
    const VAutocompleteStub = defineComponent({
      name: 'VAutocomplete',
      props: {
        modelValue: null,
        items: null,
        variant: String,
        singleLine: Boolean,
        placeholder: String,
        menuProps: Object,
        customFilter: Function,
      },
      setup(_, { attrs }) {
        return () => h('div', attrs)
      },
    })
    const VTextFieldStub = defineComponent({
      name: 'VTextField',
      props: { modelValue: String, placeholder: String },
      emits: ['update:modelValue'],
      setup(props, { attrs }) {
        return () => h('input', { ...attrs, value: props.modelValue, placeholder: props.placeholder })
      },
    })
    const wrapper = shallowMount(InternalWorkAssigneesDialog, {
      props: { modelValue: true, tenantId: 't1', channels: [] },
      global: {
        mocks: { $t: (k: string) => k },
        renderStubDefaultSlot: true,
        stubs: { VAutocomplete: VAutocompleteStub, VTextField: VTextFieldStub, UserSelect: false },
      },
    })
    await flushPromises()

    const pickers = wrapper.findAllComponents(VAutocompleteStub)
    expect(pickers).toHaveLength(6)
    expect(pickers[0].props('variant')).toBe('plain')
    expect(pickers[0].props('singleLine')).toBe(true)
    expect(pickers[0].props('placeholder')).toBe('users_whitelist_select_system_user')
    expect(pickers[0].props('menuProps')).toMatchObject({ minWidth: 300 })

    const filterInput = wrapper.findComponent(VTextFieldStub)
    expect(filterInput.exists()).toBe(true)
    expect(filterInput.props('placeholder')).toBe('iw_whitelist_filter_placeholder')
    await filterInput.vm.$emit('update:modelValue', 'lam khai')
    await flushPromises()
    expect(wrapper.findAllComponents(VAutocompleteStub)).toHaveLength(1)
    expect(wrapper.find('[data-testid="iw-whitelist-user-wl-1"]').exists()).toBe(true)
  })

  it('saves Zalo-to-staff assignment mappings per channel', async () => {
    mocks.get.mockResolvedValue({
      data: {
        assignees: [{ zalo_user_id: 'zalo-chau', user_id: 'user-chau' }],
        users: [{ user_id: 'user-chau', name: 'Châu', email: 'chau@bbi.vn' }],
      },
    })
    mocks.put.mockResolvedValue({ data: { assignees: [{ zalo_user_id: 'zalo-chau', user_id: 'user-chau' }] } })
    const wrapper = shallowMount(InternalWorkAssigneesDialog, {
      props: {
        modelValue: true,
        tenantId: 't1',
        channels: [{ id: 'personal-1', name: 'Zalo BBI', channel_type: 'personal_zalo_import' }],
      },
      global: { mocks: { $t: (k: string) => k } },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.channelId).toBe('personal-1')
    expect(vm.assignees).toEqual([{ zalo_user_id: 'zalo-chau', user_id: 'user-chau' }])
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/channels/personal-1/internal-work-assignees', {
      assignees: [{ zalo_user_id: 'zalo-chau', user_id: 'user-chau' }],
    })
  })

  it('saves status, assignee, customer update and note', async () => {
    mocks.patch.mockResolvedValue({ data: { case: { ...sampleCase, status: 'in_progress' } } })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.item.title).toBe('Kính FF800 bị nứt')
    vm.form.status = 'in_progress'
    // Two staff named Hậu: the list tells them apart, the saved name stays plain.
    expect(vm.userOptions.map((o: any) => o.title)).toEqual(['Hậu (h@x)', 'Hậu (hau2@x)'])
    vm.form.assignee = vm.userOptions[0]
    vm.form.customer_update = 'Bên em đổi kính mới, giao thứ 5'
    vm.form.note = 'Đã gọi khách'
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/customer-cases/c1', {
      status: 'in_progress', assignee_name: 'Hậu', assignee_id: 'u-staff',
      customer_update: 'Bên em đổi kính mới, giao thứ 5', note: 'Đã gọi khách',
    })
  })

  it('moves a case to another stream and filters by stream', async () => {
    mocks.patch.mockResolvedValue({ data: { case: { ...sampleCase, stream: 'marketing' } } })
    const streams = [{ key: 'bao_hanh', name: 'Bảo hành' }, { key: 'marketing', name: 'Marketing' }]
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/c1')) return { data: { case: sampleCase, events: [], streams, alerts: [] } }
      if (url.endsWith('/users')) return { data: [] }
      return { data: {} }
    })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.form.stream).toBe('')
    vm.form.stream = 'marketing'
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/customer-cases/c1', { stream: 'marketing' })

    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases')) return {
        data: {
          data: [sampleCase], total: 1, counts: {}, streams,
          channels: [{ id: 'oa-1', name: 'OA chính', channel_type: 'zalo_oa' }],
        },
      }
      return { data: {} }
    })
    const panel = shallowMount(CasesPanel, { props: { tenantId: 't1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const pvm = panel.vm as any
    expect(pvm.channelOptions.map((o: any) => o.value)).toEqual(['', 'oa-1'])
    pvm.channel = 'oa-1'
    await pvm.selectChannel()
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/t1/customer-cases', { params: expect.objectContaining({ channel_id: 'oa-1', stream: undefined }) })
    pvm.stream = 'bao_hanh'
    await pvm.load(1)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/t1/customer-cases', { params: expect.objectContaining({ channel_id: 'oa-1', stream: 'bao_hanh' }) })
  })

  it('loads source metadata and exact alert delivery history for a case', async () => {
    const enriched = {
      ...sampleCase,
      channel_name: 'Zalo cá nhân Hậu', source_group_name: 'BBI x Shop A', zalo_group_id: 'zg-1', conversation_id: 'conv-1',
    }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/c1')) return {
        data: {
          case: enriched,
          events: [],
          streams: [{ key: 'bao_hanh', name: 'Bảo hành' }],
          alerts: [
            { group_name: 'Nhóm bảo hành', group_id: 'g-bh', status: 'sent', kind: 'created', created_at: '2026-11-27T10:00:00Z' },
            { group_name: 'Nhóm CSKH', group_id: 'g-cs', status: 'failed', error: 'zalo_timeout', kind: 'moved', created_at: '2026-11-27T11:00:00Z' },
          ],
        },
      }
      if (url.endsWith('/users')) return { data: [] }
      return { data: {} }
    })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.item.source_group_name).toBe('BBI x Shop A')
    expect(vm.streams).toEqual([{ key: 'bao_hanh', name: 'Bảo hành' }])
    expect(vm.alerts.map((a: any) => [a.group_name, a.status, a.error])).toEqual([
      ['Nhóm bảo hành', 'sent', undefined],
      ['Nhóm CSKH', 'failed', 'zalo_timeout'],
    ])
  })

  it('saves only the note when only the note changed', async () => {
    mocks.patch.mockResolvedValue({ data: { case: sampleCase } })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.form.note = 'Đã gọi khách'
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/customer-cases/c1', { note: 'Đã gọi khách' })
  })

  it('refreshes a case that used the deleted session without losing draft changes', async () => {
    const wrapper = shallowMount(CaseDialog, {
      props: { modelValue: true, tenantId: 't1', caseId: 'c1' },
      global: { mocks: { $t: (key: string) => key } },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="case-open-session"]').exists()).toBe(true)
    vm.form.note = 'Đã trao đổi với kho'

    mocks.get.mockResolvedValueOnce({ data: { case: { ...sampleCase, detail: '', opened_session_id: '' }, events: [] } })
    await wrapper.setProps({ deletedSessionId: 's1' })
    await flushPromises()

    expect(wrapper.find('[data-testid="case-open-session"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain(sampleCase.detail)
    expect(vm.form.note).toBe('Đã trao đổi với kho')
  })

  it('does not resend the assignee when only their directory name changed', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/c1')) return { data: { case: { ...sampleCase, assignee_name: 'Hậu cũ', assignee_id: 'u-staff' }, events: [] } }
      if (url.endsWith('/users')) return { data: [{ user_id: 'u-staff', name: 'Hậu mới', email: 'h@x' }] }
      return { data: {} }
    })
    mocks.patch.mockResolvedValue({ data: { case: sampleCase } })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.form.note = 'ghi chú'
    await vm.save()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/t1/customer-cases/c1', { note: 'ghi chú' })
  })

  it('keeps the case that was opened last', async () => {
    let releaseA: (v: unknown) => void = () => {}
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/a')) { await new Promise(r => { releaseA = r }); return { data: { case: { ...sampleCase, id: 'a', title: 'A' }, events: [] } } }
      if (url.endsWith('/customer-cases/b')) return { data: { case: { ...sampleCase, id: 'b', title: 'B' }, events: [] } }
      return { data: [] }
    })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'a' }, global: { mocks: { $t: (k: string) => k } } })
    await wrapper.setProps({ caseId: 'b' })
    await flushPromises()
    releaseA(undefined)
    await flushPromises()
    expect((wrapper.vm as any).item.id).toBe('b')
  })

  it('loads archived evidence only when staff asks to view it and releases the blob on close', async () => {
    const imageId = '27d2a5ad-8d38-4f4f-93c3-d0f7bc673b81'
    const archivedCase = { ...sampleCase, images: JSON.stringify([{ image_id: imageId, description: 'kính bị nứt' }]) }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/c1')) return { data: { case: archivedCase, events: [] } }
      if (url.endsWith('/users')) return { data: [] }
      if (url.endsWith(`/images/${imageId}`)) return { data: new Blob(['jpeg'], { type: 'image/jpeg' }) }
      return { data: {} }
    })
    const createURL = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:case-image')
    const revokeURL = vi.spyOn(URL, 'revokeObjectURL')
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    expect(mocks.get).not.toHaveBeenCalledWith(expect.stringContaining('/images/'), expect.anything())

    await wrapper.get('[data-testid="case-image-show"]').trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith(
      `/tenants/t1/customer-cases/c1/images/${imageId}`,
      expect.objectContaining({ responseType: 'blob' }),
    )
    expect(createURL).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="case-image-preview"]').attributes('href')).toBe('blob:case-image')

    await wrapper.setProps({ modelValue: false })
    expect(revokeURL).toHaveBeenCalledWith('blob:case-image')
  })

  it('does not fall back to an expiring Zalo URL when archived evidence is gone', async () => {
    const imageId = '27d2a5ad-8d38-4f4f-93c3-d0f7bc673b81'
    const archivedCase = { ...sampleCase, images: JSON.stringify([{ image_id: imageId, url: 'https://f1.zdn.vn/a.jpg' }]) }
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/c1')) return { data: { case: archivedCase, events: [] } }
      if (url.endsWith('/users')) return { data: [] }
      if (url.endsWith(`/images/${imageId}`)) throw new Error('404')
      return { data: {} }
    })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.loadCaseImage(vm.images[0])
    expect(vm.activeImageUrl).toBe('')
    expect(vm.imageErrorId).toBe(imageId)
    expect(mocks.get).toHaveBeenCalledTimes(3)
  })

  it('includes evidence attached on later case events', async () => {
    const imageId = '27d2a5ad-8d38-4f4f-93c3-d0f7bc673b81'
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/customer-cases/c1')) return {
        data: {
          case: { ...sampleCase, images: '[]' },
          events: [{ id: 'e1', kind: 'followup', images: JSON.stringify([{ image_id: imageId, description: 'ảnh bổ sung' }]) }],
        },
      }
      if (url.endsWith('/users')) return { data: [] }
      return { data: {} }
    })
    const wrapper = shallowMount(CaseDialog, { props: { modelValue: true, tenantId: 't1', caseId: 'c1' }, global: { mocks: { $t: (k: string) => k } } })
    await flushPromises()
    expect((wrapper.vm as any).images).toEqual([{ image_id: imageId, description: 'ảnh bổ sung' }])
  })

  it('ignores an older list response that finishes last', async () => {
    let releaseSlow: (v: unknown) => void = () => {}
    mocks.get.mockImplementation(async (url: string, opts: any) => {
      if (url.endsWith('/customer-cases') && opts?.params?.status === 'active') {
        await new Promise(r => { releaseSlow = r })
        return { data: { data: [sampleCase], total: 1, counts: {} } }
      }
      return { data: { data: [], total: 0, counts: {} } }
    })
    const wrapper = shallowMount(CasesPanel, { props: { tenantId: 't1' }, global: { mocks: { $t: (k: string) => k } } })
    const vm = wrapper.vm as any
    vm.status = 'resolved'
    await vm.load(1)
    releaseSlow(undefined)
    await flushPromises()
    expect(vm.cases).toHaveLength(0)
  })
})

describe('case labels', () => {
  it('parses images and measures waiting time', () => {
    expect(parseCaseImages('[{"url":"https://f1.zdn.vn/a.jpg"},{"x":1}]')).toEqual([{ url: 'https://f1.zdn.vn/a.jpg' }])
    // Only Zalo CDN images are shown: opening a case must not make the
    // browser load an arbitrary address.
    expect(parseCaseImages(JSON.stringify([
      { url: 'http://f1.zdn.vn/a.jpg' }, { url: 'https://evil.example/x.png' },
      { url: 'https://f1.zdn.vn.evil.example/x.png' }, { url: 'https://user@f1.zdn.vn/x.png' }, { url: 'javascript:alert(1)' },
    ]))).toEqual([])
    expect(parseCaseImages('bad')).toEqual([])
    expect(parseCaseImages('[{"image_id":"27d2a5ad-8d38-4f4f-93c3-d0f7bc673b81","description":"nứt"}]')).toEqual([
      { image_id: '27d2a5ad-8d38-4f4f-93c3-d0f7bc673b81', description: 'nứt' },
    ])
    expect(Math.round(waitingHours(new Date(Date.now() - 3 * 3_600_000).toISOString()))).toBe(3)
  })

  it('merges case and history evidence and prefers an archived image id', () => {
    const legacy = { url: 'https://f1.zdn.vn/a.jpg', description: 'cũ' }
    const archived = { image_id: '27d2a5ad-8d38-4f4f-93c3-d0f7bc673b81', url: legacy.url, description: 'đã lưu' }
    expect(mergeCaseImages([legacy], [archived], [archived])).toEqual([archived])
  })

  it('builds concise disambiguated user options and supports folded Vietnamese search', () => {
    const options = buildSystemUserOptions([
      { user_id: '1', name: 'Lâm Khải', email: 'khai@bbi.vn', role: 'owner' },
      { user_id: '2', name: 'Nguyễn Châu', email: 'chau1@bbi.vn', role: 'admin' },
      { user_id: '3', name: 'Nguyễn Châu', email: 'chau2@bbi.vn', role: 'member' },
    ])
    expect(options.map(o => o.title)).toEqual([
      'Lâm Khải',
      'Nguyễn Châu (chau1@bbi.vn)',
      'Nguyễn Châu (chau2@bbi.vn)',
    ])
    expect(matchesFoldedSearch('lam khai', ['Lâm Khải'])).toBe(true)
    expect(matchesFoldedSearch('cong no', ['Sales Admin Công Nợ'])).toBe(true)
    expect(matchesFoldedSearch('khai2', ['Lâm Khải', 'khai@bbi.vn'])).toBe(false)
  })

  it('formats full and compact durations consistently across ranges', () => {
    const mockT = (k: string, p?: Record<string, unknown>) => `${k}:${p?.n ?? `${p?.d}-${p?.h}`}`
    const now = Date.parse('2026-12-07T12:00:00Z')
    expect(formatCaseDuration('2026-12-07T11:35:00Z', mockT, { now })).toBe('cc_minutes:25')
    expect(formatCaseDuration('2026-12-07T07:00:00Z', mockT, { now })).toBe('cc_hours:5')
    expect(formatCaseDuration('2026-12-04T12:00:00Z', mockT, { now, compact: true })).toBe('cc_days:3')
    expect(formatCaseDuration('2026-12-04T14:00:00Z', mockT, { now })).toBe('iw_days_hours:2-22')
    expect(formatCaseDuration('2026-12-04T14:00:00Z', mockT, { now, compact: true })).toBe('iw_days_hours_compact:2-22')
  })
})
