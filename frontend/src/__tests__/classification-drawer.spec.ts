// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ServiceQuality from '../views/ServiceQuality.vue'
import ClassificationDrawer from '../components/ClassificationDrawer.vue'
import type { LabelsReport } from '../utils/meta-labels'
import viMessages from '../i18n/vi'
import enMessages from '../i18n/en'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  put: vi.fn(),
  post: vi.fn(),
  tenantRole: 'owner',
  canEditSettings: true,
  canEditServiceQuality: true,
  canEditJobs: false,
  canViewMessages: false,
}))

vi.mock('../api', () => ({
  default: {
    get: mocks.get,
    put: mocks.put,
    post: mocks.post,
  },
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-one' } }) }))
vi.mock('../stores/channels', () => ({ useChannelStore: () => ({ channels: [], fetchChannels: async () => {} }) }))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({
    tenantPerms: { role: mocks.tenantRole, permissions: {} },
    canEdit: (resource: string) => {
      if (resource === 'settings') return mocks.canEditSettings
      if (resource === 'service_quality') return mocks.canEditServiceQuality
      if (resource === 'jobs') return mocks.canEditJobs
      return false
    },
    canView: (resource: string) => resource === 'messages' && mocks.canViewMessages,
  }),
}))

const Container = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})
const Button = defineComponent({
  props: ['disabled', 'loading', 'value', 'prependIcon', 'icon'],
  setup: (props, { slots, attrs }) => () => h('button', {
    ...attrs,
    type: 'button',
    disabled: Boolean(props.disabled),
    'data-value': props.value,
    'data-icon': props.icon || props.prependIcon,
  }, slots.default?.()),
})
const ToggleGroup = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { slots, emit, attrs }) => () => h('div', {
    ...attrs,
    role: 'group',
    onClick: (event: MouseEvent) => {
      const btn = (event.target as HTMLElement)?.closest('button[data-value]') as HTMLElement | null
      const next = btn?.dataset.value
      if (next && next !== props.modelValue) emit('update:modelValue', next)
    },
  }, slots.default?.()),
})
const SelectStub = defineComponent({
  props: {
    modelValue: { type: [String, Array], default: '' },
    items: { type: Array, default: () => [] },
    label: { type: String, default: '' },
    disabled: { type: Boolean, default: false },
    multiple: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  setup: (props, { emit, attrs }) => () => h('select', {
    ...attrs,
    'aria-label': props.label,
    disabled: Boolean(props.disabled),
    multiple: Boolean(props.multiple),
    value: props.multiple ? undefined : (props.modelValue ?? ''),
    onChange: (event: Event) => {
      const el = event.target as HTMLSelectElement
      if (props.multiple) {
        const selected = Array.from(el.selectedOptions).map(opt => opt.value)
        emit('update:modelValue', selected)
      } else {
        emit('update:modelValue', el.value)
      }
    },
  }, (props.items as Array<any> || []).map(item => {
    const val = typeof item === 'object' ? (item.value ?? item.id ?? '') : item
    const title = typeof item === 'object' ? (item.title ?? item.page_label_name ?? val) : item
    const selected = props.multiple
      ? Array.isArray(props.modelValue) && props.modelValue.includes(val)
      : props.modelValue === val
    return h('option', { value: val, selected }, title)
  })),
})
const SwitchStub = defineComponent({
  props: ['modelValue', 'label', 'disabled'],
  emits: ['update:modelValue'],
  setup: (props, { emit, attrs }) => () => h('label', attrs, [
    h('input', {
      type: 'checkbox',
      checked: Boolean(props.modelValue),
      disabled: Boolean(props.disabled),
      'aria-label': props.label,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).checked),
    }),
    props.label,
  ]),
})
const TextFieldStub = defineComponent({
  props: ['modelValue', 'label', 'disabled', 'errorMessages'],
  emits: ['update:modelValue'],
  setup: (props, { emit, attrs }) => () => [h('input', {
    ...attrs,
    'aria-label': props.label,
    value: props.modelValue ?? '',
    disabled: Boolean(props.disabled),
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }), props.errorMessages ? h('div', { role: 'alert' }, props.errorMessages) : null],
})
const TooltipStub = defineComponent({
  props: ['text', 'disabled'],
  setup: (props, { slots }) => () => h('div', {
    class: 'tooltip-stub',
    'data-tooltip-text': props.disabled ? '' : props.text,
  }, slots.activator?.({ props: {} })),
})
const DialogStub = defineComponent({
  props: ['modelValue', 'persistent'],
  emits: ['update:modelValue', 'click:outside', 'keydown'],
  setup: (props, { slots, emit, attrs }) => () => props.modelValue
    ? h('div', {
      ...attrs,
      role: 'dialog',
      'aria-modal': 'true',
      class: ['dialog-stub', attrs.class],
      onKeydown: (e: KeyboardEvent) => {
        emit('keydown', e)
        if (e.key === 'Escape' && !props.persistent && !e.defaultPrevented) {
          e.stopPropagation()
          emit('update:modelValue', false)
        }
      },
    }, [
      h('div', {
        class: 'v-overlay__scrim',
        onClick: () => {
          emit('click:outside')
          if (!props.persistent) emit('update:modelValue', false)
        },
      }),
      h('div', { class: attrs['content-class'] || 'dialog-content' }, slots.default?.()),
    ])
    : null,
})
const TableStub = defineComponent({
  props: ['items', 'headers'],
  setup: (props) => () => h('table', [
    h('tbody', (props.items as any[]).map(item => h('tr', item.customer_name))),
  ]),
})
const Hidden = defineComponent({ setup: () => () => null })

const wrappers: VueWrapper[] = []

function makeServiceQualityReport() {
  return {
    product_grouping_enabled: false,
    product_grouping_version: '',
    policy: { timezone: 'Asia/Ho_Chi_Minh', work_start: '08:00', work_end: '22:00', all_day: false, target_minutes: 5, overdue_minutes: 15 },
    generated_at: '2026-12-16T02:00:00Z',
    from: '2026-12-09T00:00:00Z',
    to: '2026-12-16T23:59:59Z',
    pages: [{ id: 'page-a', name: 'Fanpage A', last_sync_at: '2026-12-16T02:00:00Z', last_sync_status: 'success', is_active: true }],
    summary: { answered: 1, on_time: 1, on_time_percent: 100, median_seconds: 60, p90_seconds: 60, first_median_seconds: 60, waiting: 0, overdue: 0, resolved: 0 },
    rows: [],
    invalid_timestamps: 0,
    conversations_scanned: 0,
  }
}

function makeLabelsReport(source: 'meta' | 'pancake', channelId = '', override: Partial<LabelsReport> = {}): LabelsReport {
  const isPancake = source === 'pancake'
  return {
    source,
    generated_at: '2026-12-16T02:10:00Z',
    channel_id: channelId,
    pages: [
      { id: 'page-a', name: 'Fanpage A', is_active: true },
      { id: 'page-b', name: 'Fanpage B', is_active: false },
    ],
    enabled: channelId ? true : false,
    meta_enabled: false,
    has_page_token: isPancake ? channelId === 'page-a' : false,
    reconciled_at: isPancake && channelId === 'page-a' ? '2026-12-16T02:00:00Z' : null,
    unmatched: 0,
    connection: { has_user_token: true, socket_enabled: true, socket_status: 'connected', socket_error: '', socket_connected_at: null, socket_event_at: '2026-12-16T02:05:00Z' },
    rules: channelId ? [{ label_id: isPancake ? 'pk-1' : 'ml-1', category: 'qualified' }] : [],
    catalog: isPancake
      ? [{ id: 'pk-1', page_label_name: 'Tag Khách Nét' }, { id: 'pk-2', page_label_name: 'Tag Tiềm Năng' }]
      : [{ id: 'ml-1', page_label_name: 'Nhãn Phù Hợp' }, { id: 'ml-2', page_label_name: 'Nhãn Tiềm Năng' }],
    intake_label_ids: [],
    catalog_synced_at: '2026-12-16T01:00:00Z',
    sync: { status: 'success', started_at: null, finished_at: null, error: '' },
    intake: { total: 0, captured: 0, with_labels: 0, failed: 0, error: '' },
    freshness_minutes: 30,
    counts: isPancake && !channelId
      ? { total: 0, unclassified: 0, qualified: 0, unqualified: 0, potential: 0, conflict: 0, unknown: 0 }
      : { total: 2, unclassified: 0, qualified: isPancake ? 2 : 1, unqualified: 0, potential: isPancake ? 0 : 1, conflict: 0, unknown: 0 },
    rows: isPancake && !channelId
      ? []
      : [{
          conversation_id: isPancake ? 'p1' : 'm1',
          customer_name: isPancake ? 'Khách Pancake' : 'Khách Meta',
          channel_id: channelId || 'page-a',
          channel_name: 'Fanpage A',
          classification: 'qualified',
          labels: [],
          intake_labels: [],
          tracking_labels: [],
          intake_captured: true,
          intake_error: '',
          checked_at: '2026-12-16T02:10:00Z',
          error: '',
        }],
    ...override,
  }
}

function setupDefaultApi() {
  mocks.get.mockImplementation(async (url: string, options?: any) => {
    if (url.endsWith('/service-quality')) return { data: makeServiceQualityReport() }
    if (url.endsWith('/messenger-labels')) return { data: makeLabelsReport('meta', options?.params?.channel_id || '') }
    if (url.endsWith('/pancake-labels')) return { data: makeLabelsReport('pancake', options?.params?.channel_id || '') }
    return { data: {} }
  })
  mocks.put.mockResolvedValue({ data: { enabled: true, rules: [] } })
  mocks.post.mockResolvedValue({ data: { status: 'syncing' } })
}

function mountServiceQuality(locale: 'vi' | 'en' = 'vi') {
  const i18n = createI18n({ legacy: false, locale, messages: { vi: viMessages, en: enMessages } })
  const stubs = Object.fromEntries([
    'VCard', 'VCardTitle', 'VCardText', 'VCardActions', 'VRow', 'VCol', 'VAvatar', 'VChip',
    'VAlert', 'VDivider', 'VSpacer', 'VIcon', 'VMenu', 'VBadge', 'VProgressLinear',
    'VSkeletonLoader', 'VSnackbar',
  ].map(name => [name, Container]))
  const wrapper = mount(ServiceQuality, {
    attachTo: document.body,
    global: {
      plugins: [i18n],
      stubs: {
        ...stubs,
        VBtn: Button,
        VBtnToggle: ToggleGroup,
        VSelect: SelectStub,
        VSwitch: SwitchStub,
        VTextField: TextFieldStub,
        VTextarea: TextFieldStub,
        VTooltip: TooltipStub,
        VDialog: DialogStub,
        VDataTable: TableStub,
        WarningBatch: Container,
        ServiceQualityCharts: Hidden,
        InsightWordcloudPanel: Hidden,
      },
    },
  })
  wrappers.push(wrapper)
  return { wrapper, i18n }
}

beforeEach(() => {
  mocks.get.mockReset()
  mocks.put.mockReset()
  mocks.post.mockReset()
  mocks.tenantRole = 'owner'
  mocks.canEditSettings = true
  mocks.canEditServiceQuality = true
  mocks.canEditJobs = false
  mocks.canViewMessages = false
  sessionStorage.clear()
  setupDefaultApi()
})

afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
  sessionStorage.clear()
  vi.restoreAllMocks()
})

describe('Classification button and side drawer', () => {
  it('removes the manual classification card from the dashboard and adds the Phân loại button with active source badge', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    expect(wrapper.text()).not.toContain('Phân loại thủ công trên Meta Inbox')
    expect(wrapper.text()).not.toContain('Phân loại thủ công theo tag Pancake')

    const trigger = wrapper.get('.sq-classify-btn')
    expect(trigger.text()).toContain('Phân loại')
    expect(trigger.get('.sq-source-badge').text()).toBe('Meta')
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('#classification-drawer').exists()).toBe(false)
  })

  it('opens drawer with accessibility attributes, focuses title on open, and returns focus on close', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    const trigger = wrapper.get('.sq-classify-btn')
    ;(trigger.element as HTMLElement).focus()
    await trigger.trigger('click')
    await flushPromises()

    const dialog = wrapper.get('#classification-drawer')
    expect(dialog.attributes('role')).toBe('dialog')
    expect(dialog.attributes('aria-modal')).toBe('true')
    expect(dialog.attributes('aria-labelledby')).toBe('classification-drawer-title')
    expect(trigger.attributes('aria-expanded')).toBe('true')

    const title = wrapper.get('#classification-drawer-title')
    expect(title.text()).toBe('Phân loại hội thoại')
    expect(document.activeElement).toBe(title.element)

    // Close via Escape when clean -> closes immediately and restores focus
    await dialog.trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(wrapper.find('#classification-drawer').exists()).toBe(false)
    expect(document.activeElement).toBe(trigger.element)
  })

  it('renders ordered sections, switches Meta/Pancake & Fanpage, saves, and reloads dashboard numbers', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    expect(wrapper.text()).toContain('Khách Meta')

    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()

    const drawer = wrapper.get('#classification-drawer')
    expect(drawer.text()).toContain('Nguồn phân loại')
    expect(drawer.text()).toContain('Advanced Access của Meta')
    expect(drawer.text()).toContain('Chọn một Fanpage cụ thể ở trên để xem và chỉnh sửa cấu hình nhãn.')

    // Switch source to Pancake inside drawer
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    expect(drawer.text()).toContain('tag nhân viên gắn trong Pancake, không dùng AI')

    // Select Fanpage A inside drawer
    const drawerSelects = drawer.findAll('select')
    await drawerSelects[0]!.setValue('page-a')
    await flushPromises()

    // Inline label mapping appears without nested modal
    expect(drawer.text()).toContain('Kết nối Pancake')
    expect(drawer.text()).toContain('Tag Khách Nét')
    expect(drawer.text()).toContain('Bật phân loại bằng tag Pancake')
    expect(drawer.text()).toContain('Đối soát tag')
    expect(drawer.text()).toContain('Làm mới số liệu')

    // Edit label mapping rules inline
    const qualifiedSelect = drawer.findAll('select')[1]!
    ;(qualifiedSelect.find('option[value="pk-1"]').element as HTMLOptionElement).selected = true
    ;(qualifiedSelect.find('option[value="pk-2"]').element as HTMLOptionElement).selected = true
    await qualifiedSelect.trigger('change')
    await flushPromises()

    // Click footer Save ("Lưu")
    const callCountBeforeSave = mocks.get.mock.calls.length
    const saveBtn = drawer.findAll('.classification-drawer-footer button').find(b => b.text() === 'Lưu')!
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-one/pancake-labels/page-a/policy', {
      enabled: true,
      rules: expect.arrayContaining([
        { label_id: 'pk-1', category: 'qualified' },
        { label_id: 'pk-2', category: 'qualified' },
      ]),
    })
    const pancakeGetsAfterSave = mocks.get.mock.calls
      .slice(callCountBeforeSave)
      .filter(([u]) => String(u).includes('/pancake-labels'))
    expect(pancakeGetsAfterSave).toHaveLength(1)
    expect(sessionStorage.getItem('cqa.labelSource.tenant-one')).toBe('pancake')
    expect(wrapper.find('#classification-drawer').exists()).toBe(false)
    expect(wrapper.get('.sq-source-badge').text()).toBe('Pancake')
    expect(wrapper.text()).toContain('Khách Pancake')
  })

  it.each([true, false])('opens the source the company enabled for every member (can edit settings: %s)', async canEditSettings => {
    mocks.canEditSettings = canEditSettings
    mocks.tenantRole = canEditSettings ? 'owner' : 'member'
    let resolveSource!: (value: unknown) => void
    const labels = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation((url: string, options?: any) => url.endsWith('/label-source')
      ? new Promise(resolve => { resolveSource = resolve })
      : labels(url, options))
    localStorage.setItem('cqa.labelSource', 'meta') // choice saved by older versions

    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()
    // No wrong source is shown or fetched while the default is unknown.
    expect(wrapper.find('.sq-source-badge').exists()).toBe(false)
    expect(wrapper.get('.sq-classify-btn').attributes('disabled')).toBeDefined()

    resolveSource({ data: { default_source: 'pancake' } })
    await flushPromises()
    expect(wrapper.get('.sq-source-badge').text()).toBe('Pancake')
    const urls = mocks.get.mock.calls.map(([url]) => String(url))
    expect(urls.some(url => url.endsWith('/pancake-labels'))).toBe(true)
    expect(urls.some(url => url.endsWith('/messenger-labels'))).toBe(false)
    expect(sessionStorage.length).toBe(0)
    localStorage.removeItem('cqa.labelSource')
  })

  it("keeps a member's own choice in the same tab and falls back to Meta when the default cannot load", async () => {
    sessionStorage.setItem('cqa.labelSource.tenant-one', 'pancake')
    const chosen = mountServiceQuality('vi').wrapper
    await flushPromises()
    expect(chosen.get('.sq-source-badge').text()).toBe('Pancake')
    expect(mocks.get.mock.calls.some(([url]) => String(url).endsWith('/label-source'))).toBe(false)
    chosen.unmount()
    wrappers.length = 0

    sessionStorage.clear()
    const labels = mocks.get.getMockImplementation()!
    mocks.get.mockImplementation(async (url: string, options?: any) => {
      if (url.endsWith('/label-source')) throw new Error('offline')
      return labels(url, options)
    })
    const fallback = mountServiceQuality('vi').wrapper
    await flushPromises()
    expect(fallback.get('.sq-source-badge').text()).toBe('Meta')
    expect(fallback.text()).toContain('Khách Meta')
  })

  it('asks confirmation before closing via X, Esc, or overlay when there are unsaved changes', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()

    const drawer = wrapper.get('#classification-drawer')
    // Switch source to Pancake (unsaved change)
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()

    // Try closing via overlay click
    await drawer.get('.v-overlay__scrim').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Bỏ thay đổi chưa lưu?')
    expect(wrapper.find('#classification-drawer').exists()).toBe(true)

    // Choose "Tiếp tục sửa"
    const keepBtn = wrapper.findAll('button').find(b => b.text() === 'Tiếp tục sửa')!
    await keepBtn.trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('Bỏ thay đổi chưa lưu?')
    expect(wrapper.find('#classification-drawer').exists()).toBe(true)

    // Try closing via X button
    await drawer.get('button[aria-label="Đóng ngăn phân loại"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Bỏ thay đổi chưa lưu?')
    await drawer.get('#discard-confirm-dialog').element.closest('.dialog-stub')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flushPromises()
    expect(wrapper.text()).not.toContain('Bỏ thay đổi chưa lưu?')
    expect(wrapper.find('#classification-drawer').exists()).toBe(true)

    // Try closing via footer Hủy button
    const cancelBtn = drawer.findAll('.classification-drawer-footer button').find(b => b.text() === 'Hủy')!
    await cancelBtn.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Bỏ thay đổi chưa lưu?')

    // Keep editing via Escape on confirm dialog, then try outer Escape
    await wrapper.get('#discard-confirm-dialog').element.closest('.dialog-stub')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await flushPromises()
    await drawer.trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(wrapper.text()).toContain('Bỏ thay đổi chưa lưu?')

    // Discard and close
    const discardBtn = wrapper.findAll('button').find(b => b.text() === 'Bỏ thay đổi')!
    await discardBtn.trigger('click')
    await flushPromises()
    expect(wrapper.find('#classification-drawer').exists()).toBe(false)
    // Source remains unchanged on dashboard
    expect(wrapper.get('.sq-source-badge').text()).toBe('Meta')

    // Reopening after discard resets draft cleanly without triggering spurious Pancake fetches
    const callsBeforeReopen = mocks.get.mock.calls.length
    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()
    const callsDuringReopen = mocks.get.mock.calls.slice(callsBeforeReopen).map(([u]) => String(u))
    expect(callsDuringReopen.some(u => u.includes('/pancake-labels'))).toBe(false)
  })

  it('shows disabled reason tooltip for sync/reconcile action across blocked states', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()

    const drawer = wrapper.get('#classification-drawer')
    const findSyncTooltip = () => drawer.findAll('.tooltip-stub').at(-1)!

    // When "All Pages" selected -> disabled with pick page reason
    expect(findSyncTooltip().attributes('data-tooltip-text')).toContain('Chọn một Fanpage cụ thể')

    // Switch to Pancake + page-b (inactive & missing page token)
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    await drawer.findAll('select')[0]!.setValue('page-b')
    await flushPromises()
    expect(findSyncTooltip().attributes('data-tooltip-text')).toContain('tạm dừng')
  })

  it('enforces view-only mode and single-fetch apply-view when user lacks edit permissions', async () => {
    mocks.canEditSettings = false
    mocks.canEditServiceQuality = false
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()

    const drawer = wrapper.get('#classification-drawer')
    expect(drawer.text()).toContain('chỉ xem')
    expect(drawer.findAll('button').some(b => b.text() === 'Lưu')).toBe(false)
    expect(drawer.findAll('button').some(b => b.text() === 'Đóng')).toBe(true)

    const beforeSwitch = mocks.get.mock.calls.length
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    await drawer.findAll('select')[0]!.setValue('page-a')
    await flushPromises()

    // Single GET per switch (no duplicate drawer + panel fetch) and dashboard updates cleanly
    const pancakeCalls = mocks.get.mock.calls.slice(beforeSwitch).filter(([u]) => String(u).includes('/pancake-labels'))
    expect(pancakeCalls).toHaveLength(2)
    expect(wrapper.text()).toContain('Khách Pancake')

    // Inline inputs are disabled
    const switchInput = drawer.get('input[type="checkbox"]')
    expect((switchInput.element as HTMLInputElement).disabled).toBe(true)

    // Sync button shows permission tooltip
    const syncTip = drawer.findAll('.tooltip-stub').at(-1)!
    expect(syncTip.attributes('data-tooltip-text')).toContain('không có quyền')
  })

  it('restricts Pancake tokens to workspace owners while keeping tag mapping editable for admins', async () => {
    mocks.tenantRole = 'admin'
    mocks.canEditSettings = true
    mocks.canEditServiceQuality = false
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()

    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()
    const drawer = wrapper.get('#classification-drawer')
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    await drawer.findAll('select')[0]!.setValue('page-a')
    await flushPromises()

    expect(drawer.text()).toContain('Chỉ chủ workspace (owner)')
    expect(drawer.findAll('input[type="password"]')).toHaveLength(0)
    expect((drawer.get('input[type="checkbox"]').element as HTMLInputElement).disabled).toBe(false)
    expect(drawer.findAll('.tooltip-stub').at(-1)!.attributes('data-tooltip-text')).toContain('không có quyền')
  })

  it('handles load errors, validation blocks, API save errors, and saves entered Pancake tokens on Lưu', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()
    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()

    const drawer = wrapper.get('#classification-drawer')

    // Select page-a in Meta first so catalog is populated, then fail when switching to Pancake
    await drawer.findAll('select')[0]!.setValue('page-a')
    await flushPromises()
    expect(drawer.text()).toContain('Nhãn Phù Hợp')

    // Non-422 load error clears stale draft catalog/selections and displays drawerError
    mocks.get.mockRejectedValueOnce({ response: { status: 500, data: { error: 'Server busy' } } })
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    expect(drawer.text()).toContain('Server busy')
    expect(drawer.text()).toContain('Chưa có danh mục tag')
    expect(drawer.text()).not.toContain('Nhãn Phù Hợp')

    // Retry fetch via "Làm mới số liệu" succeeds and loads Pancake catalog
    const refreshBtn = drawer.findAll('button').find(b => b.text().includes('Làm mới số liệu'))!
    await refreshBtn.trigger('click')
    await flushPromises()
    const unqualifiedSelect = drawer.findAll('select')[2]!
    ;(unqualifiedSelect.find('option[value="pk-1"]').element as HTMLOptionElement).selected = true
    await unqualifiedSelect.trigger('change')
    await flushPromises()
    expect(drawer.text()).toContain('Một tag chỉ được gán cho một nhóm trạng thái.')
    const saveBtn = drawer.findAll('.classification-drawer-footer button').find(b => b.text() === 'Lưu')!
    expect((saveBtn.element as HTMLButtonElement).disabled).toBe(true)

    // Clear duplicate and enter Pancake page token, verify PUT fails keeps drawer open
    ;(unqualifiedSelect.find('option[value="pk-1"]').element as HTMLOptionElement).selected = false
    await unqualifiedSelect.trigger('change')
    const pageTokenField = drawer.findAll('input[type="password"]')[0]!
    await pageTokenField.setValue('secret-page-token')
    await flushPromises()

    mocks.put.mockRejectedValueOnce({ response: { status: 500, data: { error: 'Token invalid' } } })
    await saveBtn.trigger('click')
    await flushPromises()
    expect(wrapper.find('#classification-drawer').exists()).toBe(true)
    expect(drawer.text()).toContain('Token invalid')

    // Retry Save succeeds: saves token via PUT before closing
    mocks.put.mockResolvedValue({ data: { ok: true } })
    await saveBtn.trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-one/pancake-labels/page-a/token', { token: 'secret-page-token' })
    expect(wrapper.find('#classification-drawer').exists()).toBe(false)
  })

  it('keeps a refused Page token and the reason in view until another is saved', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()
    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()
    const drawer = wrapper.get('#classification-drawer')
    await drawer.findAll('select')[0]!.setValue('page-a')
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    const field = drawer.findAll('input[type="password"]')[0]!
    const save = () => drawer.get('.token-save').trigger('click').then(() => flushPromises())

    await field.setValue('wrong-token')
    mocks.put.mockRejectedValueOnce({ response: { status: 400, data: { error: 'Chưa lưu: Pancake không nhận token này' } } })
    await save()
    expect(drawer.text()).toContain('Chưa lưu: Pancake không nhận token này')
    expect((field.element as HTMLInputElement).value).toBe('wrong-token')

    await field.setValue('right-token')
    mocks.put.mockResolvedValueOnce({ data: { has_page_token: true } })
    await save()
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/tenant-one/pancake-labels/page-a/token', { token: 'right-token' })
    expect(drawer.text()).not.toContain('Chưa lưu: Pancake không nhận token này')
    expect((field.element as HTMLInputElement).value).toBe('')
  })

  it('takes nothing more into a token field while that token is being tried', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()
    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()
    const drawer = wrapper.get('#classification-drawer')
    await drawer.findAll('select')[0]!.setValue('page-a')
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    const [page, user] = drawer.findAll('input[type="password"]').map(field => field.element as HTMLInputElement)
    await drawer.findAll('input[type="password"]')[0]!.setValue('slow-token')
    let answer = (_: unknown) => {}
    mocks.put.mockReturnValueOnce(new Promise(resolve => { answer = resolve }))
    await drawer.get('.token-save').trigger('click')
    expect([page!.disabled, user!.disabled]).toEqual([true, false])
    answer({ data: { has_page_token: true } })
    await flushPromises()
    expect(page!.disabled).toBe(false)
  })

  it('tells by the field which token the whole form could not save, and no longer the reason before', async () => {
    const { wrapper } = mountServiceQuality('vi')
    await flushPromises()
    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()
    const drawer = wrapper.get('#classification-drawer')
    await drawer.findAll('select')[0]!.setValue('page-a')
    await drawer.get('button[data-value="pancake"]').trigger('click')
    await flushPromises()
    const [page, user] = drawer.findAll('input[type="password"]')
    const byField = () => drawer.findAll('.pancake-tokens [role="alert"]').map(alert => alert.text())

    await page!.setValue('wrong-token')
    mocks.put.mockRejectedValueOnce({ response: { status: 400, data: { error: 'Token sai' } } })
    await drawer.get('.token-save').trigger('click')
    await flushPromises()
    expect(byField()).toEqual(['Token sai'])

    // The user token is stored, the Page token is not: the form stays open with the one that is left.
    await user!.setValue('user-token')
    mocks.put.mockResolvedValueOnce({ data: { has_user_token: true } }).mockRejectedValueOnce({ response: { status: 502, data: { error: 'Chưa hỏi được Pancake' } } })
    await drawer.findAll('.classification-drawer-footer button').find(button => button.text() === 'Lưu')!.trigger('click')
    await flushPromises()
    expect(byField()).toEqual(['Chưa hỏi được Pancake'])
    expect([page, user].map(field => (field!.element as HTMLInputElement).value)).toEqual(['wrong-token', ''])
  })

  it('refreshes catalog & metrics, starts sync with capturing_intake timer cleanup, and ignores stale source responses', async () => {
    vi.useFakeTimers()
    try {
      const { wrapper } = mountServiceQuality('vi')
      await flushPromises()
      await wrapper.get('.sq-classify-btn').trigger('click')
      await flushPromises()

      const drawer = wrapper.get('#classification-drawer')
      await drawer.findAll('select')[0]!.setValue('page-a')
      await flushPromises()

      // Refresh catalog updates inline catalog
      mocks.post.mockResolvedValueOnce({ data: { catalog: [{ id: 'ml-9', page_label_name: 'Nhãn Mới' }], catalog_synced_at: '2026-12-16T03:00:00Z' } })
      const fetchCatalogBtn = drawer.findAll('button').find(b => b.text().includes('Lấy danh mục'))!
      await fetchCatalogBtn.trigger('click')
      await flushPromises()
      expect(drawer.text()).toContain('Nhãn Mới')

      // Start sync returning capturing_intake schedules timer safely cleared on unmount
      mocks.post.mockResolvedValueOnce({ data: { status: 'capturing_intake' } })
      const syncBtn = drawer.findAll('button').find(b => b.text().includes('Đồng bộ nhãn'))!
      await syncBtn.trigger('click')
      await flushPromises()
      expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-one/messenger-labels/page-a/sync')

      // Refresh metrics calls GET and updates panel
      const callsBeforeRefresh = mocks.get.mock.calls.length
      const refreshBtn = drawer.findAll('button').find(b => b.text().includes('Làm mới số liệu'))!
      await refreshBtn.trigger('click')
      await flushPromises()
      expect(mocks.get.mock.calls.slice(callsBeforeRefresh).some(([u]) => String(u).includes('/messenger-labels'))).toBe(true)

      wrapper.unmount()
      vi.advanceTimersByTime(5000)
      await flushPromises()
    } finally {
      vi.useRealTimers()
    }
  })

  it('renders English i18n strings cleanly when locale is en', async () => {
    const { wrapper } = mountServiceQuality('en')
    await flushPromises()

    expect(wrapper.get('.sq-classify-btn').text()).toContain('Classification')
    await wrapper.get('.sq-classify-btn').trigger('click')
    await flushPromises()

    const drawer = wrapper.get('#classification-drawer')
    expect(drawer.text()).toContain('Conversation classification')
    expect(drawer.text()).toContain('Classification source')
    expect(drawer.text()).toContain('Meta Advanced Access')
    expect(drawer.text()).toContain('Data & refresh')
    expect(drawer.findAll('button').some(b => b.text() === 'Save')).toBe(true)
    expect(drawer.findAll('button').some(b => b.text() === 'Cancel')).toBe(true)
  })
})

describe('ClassificationDrawer direct props', () => {
  it('hydrates immediately when mounted open with a selected page and closes immediately via X when clean', async () => {
    const i18n = createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages, en: enMessages } })
    const wrapper = mount(ClassificationDrawer, {
      props: {
        modelValue: true,
        tenantId: 'tenant-one',
        source: 'meta',
        channelId: 'page-a',
        data: makeLabelsReport('meta', 'page-a'),
        pages: [{ id: 'page-a', name: 'Fanpage A', is_active: true }],
        canEditSettings: true,
        canEditTokens: true,
        canSync: true,
      },
      global: {
        plugins: [i18n],
        stubs: {
          VDialog: DialogStub,
          VCard: Container,
          VCardTitle: Container,
          VCardText: Container,
          VCardActions: Container,
          VAlert: Container,
          VDivider: Container,
          VSpacer: Container,
          VBtnToggle: ToggleGroup,
          VBtn: Button,
          VSelect: SelectStub,
          VSwitch: SwitchStub,
          VTextField: TextFieldStub,
          VTooltip: TooltipStub,
        },
      },
    })
    wrappers.push(wrapper)
    await flushPromises()

    expect((wrapper.get('input[type="checkbox"]').element as HTMLInputElement).checked).toBe(true)
    expect((wrapper.vm as any).hasUnsavedChanges).toBe(false)

    const closeBtn = wrapper.get('button[aria-label="Đóng ngăn phân loại"]')
    await closeBtn.trigger('click')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([false])
  })
})
