// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h, ref } from 'vue'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import CRM from '../views/CRM.vue'

vi.mock('../api', () => ({ default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() } }))
vi.mock('vue-router', async (original) => ({
  ...await original(),
  useRoute: () => ({ params: { tenantId: 'tenant' }, query: {} }),
}))
vi.mock('vue-i18n', async () => {
  const { default: viMessages } = await import('../i18n/vi')
  const messages: Record<string, unknown> = viMessages
  return { useI18n: () => ({ t: (key: string, params: Record<string, string> = {}) =>
    (key.startsWith('crm_directory_') || key.startsWith('crm_bot_') || key.startsWith('erp_resource_')) ? String(messages[key]).replace(/\{(\w+)\}/g, (_, k) => params[k] ?? '') : key }) }
})

const stubs = {
  ...Object.fromEntries([
    'VAlert', 'VAutocomplete', 'VAvatar', 'VBtnToggle', 'VCard', 'VCardActions', 'VCardSubtitle', 'VCardText', 'VCardTitle',
    'VCheckbox', 'VChip', 'VCol', 'VDivider', 'VForm', 'VIcon', 'VImg', 'VList', 'VListItem',
    'VListItemSubtitle', 'VListItemTitle', 'VPagination', 'VProgressCircular', 'VRow', 'VSelect',
    'VSnackbar', 'VSpacer', 'VSwitch', 'VTab', 'VTable', 'VTabs', 'VTextField', 'VTextarea',
    'VWindow', 'VWindowItem', 'CRMOrderTracking', 'CampaignList', 'CampaignDashboard', 'ProductGroupRequiredModal',
  ].map(name => [name, true])),
  VBtn: defineComponent({
    emits: ['click'],
    setup: (_, { emit, slots }) => () => h('button', { onClick: (event: MouseEvent) => emit('click', event) }, slots.default?.()),
  }),
  VDialog: defineComponent({
    props: { modelValue: Boolean },
    setup: (props, { slots }) => () => props.modelValue ? h('div', slots.default?.()) : null,
  }),
}

const field = defineComponent({
  props: ['modelValue'], emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})

const bot = (id: string, name: string, number: string, more = {}) => ({
  channel_id: id, channel_name: name, zalo_group_id: number, mode: 'chatbot', status: 'ready', can_serve: true, ...more,
})

let wrapper: VueWrapper | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.unstubAllGlobals()
})

it('keeps linked CRM customer codes compact and opens the full list', async () => {
  const codes = Array.from({ length: 19 }, (_, index) => `S${index + 1} - Cửa hàng ${index + 1}`)
  vi.mocked(api.get).mockImplementation(async url => ({ data: url.endsWith('/crm/groups') ? [
    { id: 'many', name: 'Nhóm nhiều mã', customer_codes: codes },
    { id: 'legacy', name: 'Nhóm một mã', customer_code: 'S084' },
    { id: 'empty', name: 'Nhóm chưa gắn' },
    { id: 'internal', name: 'Nhóm nội bộ', bot_internal: true },
  ] : [] }))
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const dialog = defineComponent({
    setup(_, { slots }) {
      const isActive = ref(false)
      return () => slots.activator ? [
        slots.activator({ props: { onClick: () => { isActive.value = true } } }),
        isActive.value ? h('div', { role: 'dialog' }, slots.default?.({ isActive })) : null,
      ] : null
    },
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VDialog: dialog }, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()

  const summary = wrapper.get('button[aria-label="Xem 19 mã khách hàng của Nhóm nhiều mã"]')
  expect(summary.get('.crm-group-code-preview').text()).toBe(codes[0])
  expect(summary.text()).toContain('+18')
  expect(wrapper.get('button[aria-label="Xem 1 mã khách hàng của Nhóm một mã"]').text()).toBe('S084')
  expect(wrapper.findAll('.crm-group-codes')).toHaveLength(2)
  expect(wrapper.text()).not.toContain(codes[18])
  expect(wrapper.text()).toContain('Nội bộ')
  expect(wrapper.text()).toContain('Chưa phân loại · Bot tắt')

  await summary.trigger('click')
  expect(wrapper.get('[role="dialog"]').findAll('li').map(item => item.text())).toEqual(codes)
})

it('opens ERP permissions for a linked personal Zalo CRM group', async () => {
  const group = {
    id: 'personal-crm', name: 'Nhóm S052', zalo_group_id: '9001', customer_codes: ['S052'],
    channel: { channel_type: 'personal_zalo_import', name: 'Zalo cá nhân' },
  }
  const endpointsURL = '/tenants/tenant/crm/groups/personal-crm/erp/endpoints'
  vi.mocked(api.get).mockImplementation(async url => ({
    data: url === endpointsURL
      ? { endpoints: [{ group_id: group.id, resource: 'debt', is_enabled: true, scope_type: 'own' }] }
      : url.endsWith('/crm/groups') ? [group] : [],
  }))
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))

  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()

  await wrapper.get('[data-group-id="personal-crm"] .group-toggle').trigger('click')
  await wrapper.get('[title="Phân quyền ERP"]').trigger('click')
  await flushPromises()

  expect(api.get).toHaveBeenCalledWith(endpointsURL)
  expect(wrapper.text()).toContain('Công nợ')
  expect(wrapper.get('.permissions-dialog').text()).not.toContain('erp_save_endpoints')
})

it('confirms a quick management label and quick removal for linked CRM groups', async () => {
  const group = { id: 'linked', name: 'Nhóm xác nhận', zalo_group_id: '9001', customers: [] }
  const assigned = { id: 'assigned', name: 'Nhóm đã gán trực tiếp', zalo_group_id: '9002', needs_management: true, needs_management_explicit: true }
  vi.mocked(api.get).mockImplementation(async url => ({ data: url.endsWith('/crm/groups') ? [
    group,
    { id: 'unlinked', name: 'Nhóm chưa liên kết' },
    { id: 'inherited', name: 'Nhóm kế thừa', zalo_group_id: '9003', needs_management: true, needs_management_explicit: false },
    assigned,
  ] : [] }))
  vi.mocked(api.post).mockReset().mockResolvedValue({ data: { updated: 1, pending_roster: 0 } })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const pinia = createPinia()
  const auth = useAuthStore(pinia)
  auth.tenantPerms = { role: 'member', permissions: { crm: 'rw' } }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  const assignAction = '[aria-label="crm_managed_group_quick_action"]'
  const removeAction = '[aria-label="crm_managed_group_quick_remove_action"]'
  await wrapper.get('[data-group-id="linked"] .group-toggle').trigger('click')
  expect(wrapper.find(assignAction).exists()).toBe(false)
  expect(wrapper.find(removeAction).exists()).toBe(false)
  auth.tenantPerms = { role: 'admin', permissions: {} }
  await flushPromises()
  expect(wrapper.findAll(assignAction)).toHaveLength(1)
  expect(wrapper.find(removeAction).exists()).toBe(false)
  await wrapper.get('[data-group-id="unlinked"] .group-toggle').trigger('click')
  expect(wrapper.find(assignAction).exists()).toBe(false)
  await wrapper.get('[data-group-id="inherited"] .group-toggle').trigger('click')
  expect(wrapper.find(assignAction).exists()).toBe(true)
  await wrapper.get('[data-group-id="linked"] .group-toggle').trigger('click')

  await wrapper.get(assignAction).trigger('click')
  const dialog = wrapper.get('[aria-labelledby="crm-managed-groups-title"]')
  expect(dialog.text()).toContain(group.name)
  expect(dialog.find('[data-testid="managed-groups-select"]').exists()).toBe(false)
  expect(api.post).not.toHaveBeenCalled()

  await dialog.findAll('button').find(button => button.text() === 'cancel')!.trigger('click')
  expect(api.post).not.toHaveBeenCalled()
  await wrapper.get(assignAction).trigger('click')
  await wrapper.get('[data-testid="managed-groups-save"]').trigger('click')
  expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups/management', {
    group_ids: ['linked'], needs_management: true,
  })

  await flushPromises()
  await wrapper.get('[data-group-id="assigned"] .group-toggle').trigger('click')
  await wrapper.get(removeAction).trigger('click')
  const removeDialog = wrapper.get('[aria-labelledby="crm-managed-groups-title"]')
  expect(removeDialog.text()).toContain(assigned.name)
  expect(removeDialog.text()).toContain('crm_managed_group_quick_remove_title')
  expect(removeDialog.text()).toContain('crm_managed_groups_remove_note')
  expect(removeDialog.find('[data-testid="managed-groups-select"]').exists()).toBe(false)
  await wrapper.get('[data-testid="managed-groups-save"]').trigger('click')
  expect(api.post).toHaveBeenLastCalledWith('/tenants/tenant/crm/groups/management', {
    group_ids: ['assigned'], needs_management: false,
  })
})

it.each([false, true])('keeps the managed customer empty and error states distinct (failed: %s)', async (failed) => {
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/crm/customers/managed-unverified')) {
      if (failed) throw new Error('Unavailable')
      return { data: { customers: [] } }
    }
    return { data: [] }
  })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  const card = wrapper.get('[aria-labelledby="crm-managed-unverified-title"]')
  expect(card.text()).toContain('crm_managed_unverified_title')
  expect(card.text().includes('crm_managed_unverified_error')).toBe(failed)
  expect(card.text().includes('crm_unverified_done')).toBe(!failed)
  expect(card.get('[data-testid="unverified-toggle"]').attributes('disabled')).toBeDefined()
})

it('refreshes the group count and open member dialog after an addition and after coming online', async () => {
  const customer = { id: 'customer', name: 'Khách mới', zalo_user_id: 'zalo-user', customer_code: 'KH01' }
  let groupCustomers: typeof customer[] = []
  let zaloMembers: typeof customer[] = []
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/crm/groups')) {
      return { data: [{ id: 'group', name: 'Nhóm thử', zalo_group_id: 'gmf', customers: groupCustomers }] }
    }
    if (url.endsWith('/members')) return { data: { customers: zaloMembers } }
    return { data: [] }
  })

  const streams: { controller: ReadableStreamDefaultController<Uint8Array>; signal: AbortSignal }[] = []
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async (_url: string, { signal }: { signal: AbortSignal }) => ({
    ok: true,
    body: new ReadableStream<Uint8Array>({ start(controller) { streams.push({ controller, signal }) } }),
  })))

  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs, renderStubDefaultSlot: true },
  })
  await flushPromises()
  expect(wrapper.find('[aria-label="0 Khách hàng"]').exists()).toBe(true)
  await wrapper.get('[title="Quản lý thành viên"]').trigger('click')
  await flushPromises()

  groupCustomers = [customer]
  const original = streams[0]!
  original.controller.enqueue(new TextEncoder().encode('event: crm_group_members_updated\ndata: {}\n\n'))
  await flushPromises()
  expect(wrapper.find('[aria-label="1 Khách hàng"]').exists()).toBe(true)
  expect(wrapper.text()).toContain('Khách mới')
  expect(wrapper.text()).toContain('Đã thêm vào CRM')

  zaloMembers = [customer]
  window.dispatchEvent(new Event('online'))
  await flushPromises()
  expect(original.signal.aborted).toBe(true)
  expect(streams).toHaveLength(2)
  expect(wrapper.text()).toContain('Khách mới')
  expect(wrapper.text()).toContain('Zalo ID: zalo-user')
  expect(wrapper.text()).not.toContain('Đã thêm vào CRM')
})

it('links a synced personal Zalo group with the existing CRM customer code selector', async () => {
  // Both of the workspace's accounts are in the group, each with its own number for it.
  const source = { key: 'global:g1', name: 'Nhóm khách S084', bots: [bot('a', 'Bot A', '9001'), bot('b', 'Bot B', '7002')] }
  const others: typeof source[] = []
  const personalChannel = { id: 'a', channel_type: 'personal_zalo_import', name: 'Bot A', is_active: true }
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/channels')) return { data: [personalChannel] }
    if (url.endsWith('/crm/groups/personal-zalo-unlinked')) return { data: structuredClone([...others, source]) }
    if (url.endsWith('/crm/customer-profiles')) return { data: ['S084'] }
    return { data: [] }
  })
  vi.mocked(api.post).mockReset().mockResolvedValue({ data: {} })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const form = defineComponent({
    setup(_, { expose, slots }) {
      expose({ validate: async () => ({ valid: true }) })
      return () => h('div', slots.default?.())
    },
  })
  const autocomplete = defineComponent({
    props: ['modelValue', 'items', 'disabled'],
    emits: ['update:modelValue', 'update:search'],
    setup: props => () => h('div', { 'data-model': String(props.modelValue ?? '') }),
  })
  const checkbox = defineComponent({
    props: ['modelValue'],
    emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-model': String(props.modelValue ?? false) }),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VForm: form, VAutocomplete: autocomplete, VCheckbox: checkbox }, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text() === 'Thêm nhóm mới')!.trigger('click')
  await vi.waitFor(() => expect(api.get).toHaveBeenCalledWith('/tenants/tenant/crm/groups/personal-zalo-unlinked', expect.any(Object)))
  await flushPromises()
  const pickGroup = wrapper.findAllComponents(autocomplete).find(control => control.attributes('data-testid') === 'crm-personal-group-conversation')!
  expect(pickGroup.props('items')).toEqual([{ value: source.key, title: 'Nhóm khách S084 · Bot A, Bot B' }])
  pickGroup.vm.$emit('update:modelValue', source.key)
  const pickCustomer = wrapper.findAllComponents(autocomplete).find(control => control.attributes('data-testid') === 'crm-group-customer-codes')!
  const internal = wrapper.findAllComponents(checkbox).find(control => control.attributes('data-testid') === 'crm-group-bot-internal')!
  pickCustomer.vm.$emit('update:modelValue', ['S084'])
  await wrapper.vm.$nextTick()
  internal.vm.$emit('update:modelValue', true)
  await wrapper.vm.$nextTick()
  expect(pickCustomer.props('disabled')).toBe(true)
  expect(pickCustomer.props('modelValue')).toEqual(['S084'])
  expect(wrapper.find('[data-testid="crm-group-internal-code-warning"]').exists()).toBe(true)
  internal.vm.$emit('update:modelValue', false)
  const save = wrapper.findAll('button').find(button => button.text() === 'Lưu lại')!
  await save.trigger('click')
  await flushPromises()
  // Nobody guesses the bot in charge: staff say it first.
  expect(api.post).not.toHaveBeenCalled()
  expect(wrapper.get('[data-testid="crm-bot-picker"] [role="alert"]').text()).toContain('Hãy chọn một bot')

  await wrapper.get('[data-testid="crm-bot-b"]').setValue()
  expect(wrapper.get('[data-testid="crm-bot-result"]').text())
    .toContain('Bot B sẽ trả lời nhóm này. Bot A vẫn ở trong nhóm nhưng im lặng.')

  // The list is read again while the dialog is open, and B has left the group.
  const search = async (text: string, bots: typeof source.bots) => {
    source.bots = bots
    pickGroup.vm.$emit('update:search', text)
    await vi.waitFor(() => expect(api.get).toHaveBeenCalledWith(
      '/tenants/tenant/crm/groups/personal-zalo-unlinked', expect.objectContaining({ params: { search: text } })))
    await flushPromises()
  }
  const both = source.bots
  await search('S084', [both[0]!, { ...both[1]!, status: 'left', can_serve: false }])
  expect((wrapper.get('[data-testid="crm-bot-b"]').element as HTMLInputElement).disabled).toBe(true)
  expect(wrapper.get('[data-testid="crm-bot-result"]').text()).toContain('Bot A sẽ trả lời nhóm này.')
  await search('S08', both)
  // A was the only choice then, nobody asked for it.
  expect(wrapper.find('[data-testid="crm-bot-result"]').exists()).toBe(false)
  // Zalo has not told yet that B's group is the same one as A's. Then it does.
  source.key = 'id:9001'
  await search('S0', [both[0]!])
  expect(wrapper.get('[data-testid="crm-bot-result"]').text()).toContain('Bot A sẽ trả lời nhóm này.')
  source.key = 'global:g1'
  await search('S', both)
  expect(wrapper.find('[data-testid="crm-bot-result"]').exists()).toBe(false)
  await wrapper.get('[data-testid="crm-bot-b"]').setValue()
  // They turn out to be two groups. The one of the chosen bot stays.
  others.push({ key: 'global:g1', name: 'Nhóm khác', bots: [both[0]!] })
  source.key = 'global:g2'
  await search('S084 S', [both[1]!])
  expect(wrapper.get('[data-testid="crm-bot-result"]').text()).toContain('Bot B sẽ trả lời nhóm này.')
  await save.trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups', {
    name: source.name, description: '', customer_codes: ['S084'], bot_internal: false, personal_zalo_group_id: '7002', channel_id: 'b',
  })
})

it('checks again what a change of bot stops when a colleague changed it back and forth', async () => {
  const group = {
    id: 'shared', name: 'Đại lý Minh', zalo_group_id: '9001', customer_codes: ['S001'], channel_id: 'a',
    channel: { channel_type: 'personal_zalo_import', name: 'Bot A' },
  }
  const stops = { unknown_staff: [], campaigns: [], jobs: [], hidden_jobs: 0, open_orders: 1, open_works: 0, unconfirmed: false }
  vi.mocked(api.get).mockImplementation(async url => ({ data:
    url.endsWith('/crm/groups') ? [{ ...group }]
      : url.endsWith('/personal-zalo-bots') ? { shared: { bots: [bot('a', 'Bot A', '9001'), bot('b', 'Bot B', '7002')], duplicates: [] } }
        : url.endsWith('/shared/bot-change') ? { ...stops } : [],
  }))
  const signal = mockWhitelistEvents('crm_group_members_updated')
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs, renderStubDefaultSlot: true },
  })
  await flushPromises()
  await wrapper.get('[data-group-id="shared"] .group-toggle').trigger('click')
  await wrapper.get('[data-testid="crm-change-bot-shared"]').trigger('click')
  await flushPromises()
  expect(wrapper.get('[data-testid="crm-bot-change-effects"]').text()).toContain('1 giỏ hàng')

  // A to C and back to A: the list shows the same bot, the group has new carts.
  stops.open_orders = 3
  signal()
  await vi.waitFor(() => expect(wrapper!.get('[data-testid="crm-bot-change-effects"]').text()).toContain('3 giỏ hàng'))
})

it('keeps draft customer codes visible but removes them when saving an internal group', async () => {
  const group = { id: 'group-1', name: 'Nhóm khách', description: '', customer_codes: ['S084'], bot_internal: false }
  vi.mocked(api.get).mockImplementation(async url => ({
    data: url.endsWith('/crm/groups') ? [group] : url.endsWith('/crm/customer-profiles') ? ['S084'] : [],
  }))
  vi.mocked(api.put).mockResolvedValue({ data: {} })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const form = defineComponent({
    setup(_, { expose, slots }) {
      expose({ validate: async () => ({ valid: true }) })
      return () => h('div', slots.default?.())
    },
  })
  const autocomplete = defineComponent({
    props: ['modelValue', 'disabled'],
    emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-model': JSON.stringify(props.modelValue) }),
  })
  const checkbox = defineComponent({
    props: ['modelValue'],
    emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-model': String(props.modelValue ?? false) }),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VForm: form, VAutocomplete: autocomplete, VCheckbox: checkbox }, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  ;(wrapper.vm as any).openEditGroupDialog(group)
  await wrapper.vm.$nextTick()
  const internal = wrapper.findAllComponents(checkbox).find(control => control.attributes('data-testid') === 'crm-group-bot-internal')!
  const customerCodes = wrapper.findAllComponents(autocomplete).find(control => control.attributes('data-testid') === 'crm-group-customer-codes')!
  internal.vm.$emit('update:modelValue', true)
  await wrapper.vm.$nextTick()
  expect(customerCodes.props('modelValue')).toEqual(['S084'])
  expect(wrapper.find('[data-testid="crm-group-internal-code-warning"]').exists()).toBe(true)
  await wrapper.findAll('button').find(button => button.text() === 'Lưu lại')!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/groups/group-1', {
    name: group.name,
    description: '',
    customer_codes: [],
    bot_internal: true,
  })
})

it.each([
  ['admin', false, true], ['admin', true, false], ['member', true, false],
])('saves work updates of an internal group for an %s only (now %s)', async (role, on, next) => {
  const group = { id: 'group-1', name: 'Kho vận', description: '', bot_internal: true, bot_work_updates: on }
  vi.mocked(api.get).mockImplementation(async url => ({ data: url.endsWith('/crm/groups') ? [group] : [] }))
  vi.mocked(api.put).mockResolvedValue({ data: {} })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const form = defineComponent({
    setup(_, { expose, slots }) {
      expose({ validate: async () => ({ valid: true }) })
      return () => h('div', slots.default?.())
    },
  })
  const control = () => defineComponent({
    props: ['modelValue', 'disabled'], emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-model': String(props.modelValue), 'data-disabled': String(props.disabled) }),
  })
  const [checkbox, toggle] = [control(), control()]
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role, permissions: { crm: 'rw' } }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VForm: form, VCheckbox: checkbox, VSwitch: toggle }, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  expect(wrapper.get('[data-group-id="group-1"]').text().includes('crm_group_work_updates_row')).toBe(on)
  ;(wrapper.vm as any).openEditGroupDialog(group)
  await wrapper.vm.$nextTick()
  const find = (id: string) => [...wrapper!.findAllComponents(checkbox), ...wrapper!.findAllComponents(toggle)].find(item => item.attributes('data-testid') === id)
  const updates = find('crm-group-work-updates')!
  expect(updates.attributes()).toMatchObject({ 'data-model': String(on), 'data-disabled': String(role === 'member') })

  find('crm-group-bot-internal')!.vm.$emit('update:modelValue', false)
  await wrapper.vm.$nextTick()
  expect(find('crm-group-work-updates')).toBeUndefined()
  find('crm-group-bot-internal')!.vm.$emit('update:modelValue', true)
  await wrapper.vm.$nextTick()
  find('crm-group-work-updates')!.vm.$emit('update:modelValue', next)
  await wrapper.findAll('button').find(button => button.text() === 'Lưu lại')!.trigger('click')
  await flushPromises()
  const body = { name: group.name, description: '', customer_codes: [], bot_internal: true }
  expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/groups/group-1', role === 'admin' ? { ...body, bot_work_updates: next } : body)
})

it('unlinks a CRM customer without removing the real Zalo member before internal reclassification', async () => {
  const customer = { id: 'customer-1', name: 'Khách đã rời quy trình', zalo_user_id: '20001' }
  const group = { id: 'group-1', name: 'Nhóm khách', customer_codes: ['S084'], customers: [customer], owner_count: 0, bot_internal: false }
  const legacyInternal = { ...group, id: 'legacy-internal', name: 'Nhóm nội bộ cũ', bot_internal: true, customers: [customer] }
  vi.mocked(api.get).mockImplementation(async url => ({ data: url.endsWith('/crm/groups') ? [group, legacyInternal] : [] }))
  vi.mocked(api.delete).mockResolvedValue({ data: {} })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  vi.stubGlobal('confirm', vi.fn(() => true))
  const checkbox = defineComponent({
    props: ['modelValue', 'disabled'], emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-disabled': String(props.disabled) }),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs: { ...stubs, VCheckbox: checkbox }, renderStubDefaultSlot: true },
  })
  await flushPromises()

  ;(wrapper.vm as any).openEditGroupDialog(group)
  await wrapper.vm.$nextTick()
  let internal = wrapper.findAllComponents(checkbox).find(control => control.attributes('data-testid') === 'crm-group-bot-internal')!
  expect(internal.props('disabled')).toBe(true)
  await wrapper.get('[title="Gỡ liên kết CRM của Khách đã rời quy trình"]').trigger('click')
  await flushPromises()
  expect(api.delete).toHaveBeenCalledWith('/tenants/tenant/crm/groups/group-1/members', {
    data: { customer_ids: ['customer-1'], crm_only: true },
  })
  expect(group.customers).toEqual([])
  expect(internal.props('disabled')).toBe(false)

  ;(wrapper.vm as any).openEditGroupDialog(legacyInternal)
  await wrapper.vm.$nextTick()
  internal = wrapper.findAllComponents(checkbox).find(control => control.attributes('data-testid') === 'crm-group-bot-internal')!
  expect(internal.props('disabled')).toBe(false)
})

it('excludes internal groups from the customer approval picker', async () => {
  const groups = [
    { id: 'customer-group', name: 'Nhóm khách', customer_codes: ['S084'] },
    { id: 'multi', name: 'Hai cửa hàng', customer_codes: ['S084', 'S085'] },
    { id: 'internal-group', name: 'Nhóm nội bộ', bot_internal: true },
  ]
  vi.mocked(api.get).mockImplementation(async url => ({
    data: url.endsWith('/crm/groups') ? groups : url.endsWith('/crm/customer-profiles') ? ['S084'] : [],
  }))
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const select = defineComponent({
    props: ['modelValue', 'items', 'label'],
    emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-label': props.label }),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VSelect: select }, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  ;(wrapper.vm as any).openApproveDialog({ id: 'pending', name: 'Khách chờ', zalo_user_id: 'zalo-1' })
  await wrapper.vm.$nextTick()
  const groupPicker = wrapper.findAllComponents(select).find(control => control.props('label') === 'Gán vào các nhóm CRM (Tùy chọn)')!
  expect(groupPicker.props('items')).toEqual([])
  ;(wrapper.vm as any).approveForm.customer_codes = ['S084']
  await wrapper.vm.$nextTick()
  expect(groupPicker.props('items').map((group: { id: string }) => group.id)).toEqual(['customer-group'])
  ;(wrapper.vm as any).approveForm.customer_codes = ['S084', 'S085']
  ;(wrapper.vm as any).approveForm.group_ids = ['customer-group', 'multi']
  await wrapper.vm.$nextTick()
  ;(wrapper.vm as any).approveForm.customer_codes = ['S084']
  await wrapper.vm.$nextTick()
  expect((wrapper.vm as any).approveForm.group_ids).toEqual(['customer-group'])
})

it('adds an existing Zalo attendee to CRM without sending another invitation', async () => {
  const customer = { id: 'customer', name: 'Khách có mặt', zalo_user_id: '20002', status: 'approved', customer_code: 'S084' }
  const group = { id: 'group', name: 'Nhóm S084', zalo_group_id: 'gmf', customer_codes: ['S084'], customers: [], employees: [] }
  vi.mocked(api.get).mockImplementation(async url => {
    if (url.endsWith('/crm/groups')) return { data: [group] }
    if (url.endsWith('/crm/customers')) return { data: [customer] }
    if (url.endsWith('/members')) return { data: { customers: [customer], employees: [] } }
    return { data: [] }
  })
  vi.mocked(api.post).mockResolvedValue({ data: {} })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const autocomplete = defineComponent({
    props: ['modelValue', 'items', 'placeholder'], emits: ['update:modelValue'],
    setup: props => () => h('div', { 'data-items': String(props.items?.length || 0) }),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs: { ...stubs, VAutocomplete: autocomplete }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  await wrapper.get('[title="Quản lý thành viên"]').trigger('click')
  await flushPromises()
  const picker = wrapper.findAllComponents(autocomplete).find(control => control.props('placeholder') === 'Tìm và chọn khách hàng...')!
  expect(picker.props('items')).toEqual([customer])
  picker.vm.$emit('update:modelValue', customer)
  await wrapper.vm.$nextTick()
  await wrapper.findAll('button').find(button => button.text() === 'Thêm' && button.attributes('disabled') === undefined)!.trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups/group/members', {
    customer_ids: ['customer'], crm_only: true,
  })
})

it('shows a newly discovered personal Zalo group in CRM and assigns a customer before any message', async () => {
  const source = { key: 'id:9001', name: 'Nhóm vừa tạo', bots: [bot('personal', 'Zalo cá nhân', '9001')] }
  const personalChannel = { id: 'personal', channel_type: 'personal_zalo_import', name: 'Zalo cá nhân', is_active: true }
  let roster: typeof source[] = []
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/channels')) return { data: [personalChannel] }
    if (url.endsWith('/crm/groups/personal-zalo-unlinked')) return { data: roster }
    return { data: [] }
  })
  vi.mocked(api.post).mockImplementation(async () => {
    roster = []
    return { data: {} }
  })
  const streams: ReadableStreamDefaultController<Uint8Array>[] = []
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({
    ok: true,
    body: new ReadableStream<Uint8Array>({ start(controller) { streams.push(controller) } }),
  })))
  const form = defineComponent({
    setup(_, { expose, slots }) {
      expose({ validate: async () => ({ valid: true }) })
      return () => h('div', slots.default?.())
    },
  })
  const autocomplete = defineComponent({ emits: ['update:modelValue'], setup: () => () => h('div') })
  const listItem = defineComponent({
    props: ['title', 'subtitle'],
    setup: (props, { slots }) => () => h('div', [props.title, props.subtitle, slots.append?.()]),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VForm: form, VAutocomplete: autocomplete, VListItem: listItem }, renderStubDefaultSlot: true,
    },
  })
  await vi.waitFor(() => expect(wrapper!.text()).toContain('Chưa có nhóm Zalo cá nhân cần gắn mã khách.'))
  roster = [source]
  for (const stream of streams) {
    stream.enqueue(new TextEncoder().encode('event: crm_personal_zalo_groups_updated\ndata: {}\n\n'))
  }
  const action = '[aria-label="Phân loại nhóm Nhóm vừa tạo"]'
  await vi.waitFor(() => expect(wrapper!.find(action).exists()).toBe(true))
  await wrapper.get(action).trigger('click')
  expect(wrapper.find('[data-testid="crm-personal-group-conversation"]').exists()).toBe(false)
  const customer = wrapper.findAllComponents(autocomplete).find(control => control.attributes('data-testid') === 'crm-group-customer-codes')!
  customer.vm.$emit('update:modelValue', ['S084'])
  await wrapper.findAll('button').find(button => button.text() === 'Lưu lại')!.trigger('click')
  expect(api.post).toHaveBeenLastCalledWith('/tenants/tenant/crm/groups', {
    name: source.name, description: '', customer_codes: ['S084'], bot_internal: false, personal_zalo_group_id: '9001', channel_id: 'personal',
  })
  await vi.waitFor(() => expect(wrapper!.find(action).exists()).toBe(false))
})

it('shows only order tracking for an orders-only member', async () => {
  vi.mocked(api.get).mockClear()
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'member', permissions: { orders: 'r' } }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs, renderStubDefaultSlot: true },
  })
  await flushPromises()
  expect(wrapper.text()).toContain('crm_order_tracking')
  expect(wrapper.text()).not.toContain('crm_groups')
  expect(vi.mocked(api.get).mock.calls.some(([url]) => url.startsWith('/tenants/tenant/'))).toBe(false)
})

it('shows the Zalo roster count and clears hidden filters when the roster is collapsed', async () => {
  const source = { key: 'id:9001', name: 'Nhóm test UI', bots: [bot('personal', 'Tài khoản Zalo mẫu', '9001')] }
  const personalChannel = { id: 'personal', channel_type: 'personal_zalo_import', name: 'Tài khoản Zalo mẫu', is_active: true }
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/channels')) return { data: [personalChannel] }
    if (url.endsWith('/crm/groups/personal-zalo-unlinked')) return { data: [structuredClone(source)] }
    return { data: [] }
  })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const listItem = defineComponent({
    props: ['title', 'subtitle'],
    setup: (_, { slots }) => () => h('div', [slots.prepend?.(), slots.title?.(), slots.subtitle?.(), slots.append?.()]),
  })
  const textField = defineComponent({
    props: ['modelValue', 'placeholder'],
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('input', {
      value: props.modelValue,
      placeholder: props.placeholder,
      onInput: (e: Event) => emit('update:modelValue', (e.target as HTMLInputElement).value),
    }),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VListItem: listItem, VTextField: textField }, renderStubDefaultSlot: true,
    },
  })
  await vi.waitFor(() => expect(wrapper!.text()).toContain('ID: 9001'))
  expect(wrapper.get('.personal-roster-count').text()).toBe('1')
  expect(wrapper.text()).toContain('Tài khoản Zalo mẫu')

  const toggle = wrapper.get('.roster-toggle')
  const input = wrapper.get('input[placeholder="Tìm theo tên hoặc ID nhóm"]')
  expect(toggle.attributes('aria-expanded')).toBe('true')
  await input.setValue('9001')
  await toggle.trigger('click')
  expect(toggle.attributes('aria-expanded')).toBe('false')
  expect((input.element as HTMLInputElement).value).toBe('')
  await toggle.trigger('click')
  expect(toggle.attributes('aria-expanded')).toBe('true')
})

function mockWhitelistEvents(event = 'zalo_whitelist_updated') {
  const streams: ReadableStreamDefaultController<Uint8Array>[] = []
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({
    ok: true, body: new ReadableStream<Uint8Array>({ start(controller) { streams.push(controller) } }),
  })))
  return () => streams.at(-1)!.enqueue(new TextEncoder().encode(`event: ${event}\ndata: {}\n\n`))
}

it('refreshes the employee picker for the open channel even while a member is being added', async () => {
  const group = { id: 'oa-group', name: 'Nhóm OA', channel_id: 'oa', employees: [] }
  const employee = { id: 'staff', name: 'Nhân viên A', status: 'active' }
  let options = [employee]
  const signal = mockWhitelistEvents()
  vi.mocked(api.get).mockClear().mockImplementation(async url => {
    if (url.endsWith('/crm/groups')) return { data: [group] }
    if (url.endsWith('/zalo-whitelist?channel_id=oa')) return { data: options }
    return { data: [] }
  })
  let finishAdd!: () => void
  vi.mocked(api.post).mockImplementationOnce(async () => {
    await new Promise<void>(resolve => { finishAdd = resolve })
    return { data: {} }
  })
  const picker = defineComponent({
    props: ['items', 'modelValue', 'placeholder'], emits: ['update:modelValue'], setup: () => () => h('div'),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs: { ...stubs, VAutocomplete: picker }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  await wrapper.get('[title="Quản lý thành viên"]').trigger('click')
  await flushPromises()
  const select = wrapper.findAllComponents(picker).find(c => c.props('placeholder') === 'Tìm và chọn nhân viên...')!
  expect(select.props('items')).toEqual([employee])
  select.vm.$emit('update:modelValue', employee)
  await wrapper.vm.$nextTick()
  await wrapper.findAll('button').find(b => b.text() === 'Thêm' && b.attributes('disabled') === undefined)!.trigger('click')
  expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups/oa-group/members', { employee_ids: ['staff'] })
  options = [{ ...employee, id: 'other', name: 'Nhân viên B' }]
  signal()
  await flushPromises()
  expect(select.props('items')).toEqual(options)
  expect(select.props('modelValue')).toBeNull()
  finishAdd()
  await flushPromises()
  expect(group.employees).toEqual([])
  expect(api.get).not.toHaveBeenCalledWith('/tenants/tenant/zalo-whitelist')
})

it('keeps Zalo profile photos visible as the open roster changes roles on whitelist updates and reconnect', async () => {
  const group = { id: 'personal', name: 'Nhóm A', zalo_group_id: '9001', channel: { channel_type: 'personal_zalo_import' } }
  let staff = false
  let reads = 0
  let release: (() => void) | undefined
  let delay = false
  let errorStatus = 0
  vi.mocked(api.get).mockImplementation(async url => {
    if (url.endsWith('/crm/groups')) return { data: [group] }
    if (url.endsWith('/personal/member-counts')) return { data: { groups: [{ group_id: 'personal', total: 2, status: 'ready' }] } }
    if (!url.endsWith('/personal/personal-members')) return { data: [] }
    reads++
    if (errorStatus) throw { response: { status: errorStatus } }
    const data = {
      group_id: group.id, status: 'ready', total: 2,
      staff_count: Number(staff), customer_count: 1, unverified_count: Number(!staff),
      members: [
        { id: '1', name: staff ? 'Nhân viên mới' : 'Chưa nhận diện', role: staff ? 'staff' : 'unverified', avatar: 'https://example.test/one.jpg' },
        { id: '2', name: 'Khách', role: 'customer', avatar: 'https://example.test/customer.jpg' },
      ],
    }
    if (delay) await new Promise<void>(resolve => { release = resolve })
    return { data }
  })
  const signal = mockWhitelistEvents()
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  const listItem = defineComponent({
    setup: (_, { slots }) => () => h('div', [slots.prepend?.(), slots.default?.(), slots.append?.()]),
  })
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs: { ...stubs, VListItem: listItem }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  const trigger = wrapper.get('[aria-label="Xem 2 thành viên Zalo của Nhóm A"]')
  await trigger.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('1 Chưa xác minh')
  expect(wrapper.find('[src="https://example.test/one.jpg"]').exists()).toBe(true)
  expect(wrapper.find('[src="https://example.test/customer.jpg"]').exists()).toBe(true)
  delay = true
  staff = true
  signal()
  await flushPromises()
  expect(reads).toBe(2)
  expect(wrapper.text()).toContain('1 Chưa xác minh')
  expect(wrapper.text()).not.toContain('Đang đối chiếu')
  signal()
  signal()
  await flushPromises()
  expect(reads).toBe(2)
  delay = false
  release!()
  await flushPromises()
  expect(reads).toBe(3)
  expect(wrapper.text()).toContain('1 Nhân viên')
  expect(wrapper.text()).toContain('0 Chưa xác minh')
  expect(wrapper.text()).toContain('Nhân viên mới')
  expect(wrapper.find('[src="https://example.test/one.jpg"]').exists()).toBe(true)

  staff = false
  window.dispatchEvent(new Event('online'))
  await flushPromises()
  expect(wrapper.text()).toContain('1 Chưa xác minh')
  expect(wrapper.find('[src="https://example.test/one.jpg"]').exists()).toBe(true)
  expect(reads).toBe(4)
  errorStatus = 503
  signal()
  await flushPromises()
  expect(wrapper.text()).toContain('1 Chưa xác minh')
  expect(wrapper.text()).toContain('Đang hiển thị danh sách lần trước')
  errorStatus = 403
  signal()
  await flushPromises()
  expect(wrapper.find('[src="https://example.test/customer.jpg"]').exists()).toBe(false)
  expect(wrapper.find('[src="https://example.test/one.jpg"]').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('1 Chưa xác minh')
  await wrapper.findAll('button').find(button => button.text() === 'Đóng')!.trigger('click')
  signal()
  await flushPromises()
  expect(reads).toBe(6)
})

it('shows live personal Zalo totals and opens the read-only CRM identity breakdown', async () => {
  vi.mocked(api.get).mockClear()
  const groups = [
    { id: 's062', name: 'S062 - LS22', zalo_group_id: '9001', channel: { channel_type: 'personal_zalo_import', name: 'karien đoàn' } },
    { id: 's079', name: 'S079 - Tài Đạt', zalo_group_id: '9002', channel: { channel_type: 'personal_zalo_import', name: 'karien đoàn' } },
    { id: 'stale', name: 'Nhóm dữ liệu cũ', zalo_group_id: '9003', channel: { channel_type: 'personal_zalo_import', name: 'karien đoàn' } },
    { id: 'offline', name: 'Nhóm chưa kết nối', zalo_group_id: '9004', channel: { channel_type: 'personal_zalo_import', name: 'karien đoàn' } },
  ]
  vi.mocked(api.get).mockImplementation(async (url) => {
    if (url.endsWith('/crm/groups')) return { data: groups }
    if (url.endsWith('/crm/groups/personal/member-counts')) return { data: { groups: [
      { group_id: 's062', total: 13, status: 'ready', captured_at: '2026-12-02T12:15:00Z' },
      { group_id: 's079', total: 17, status: 'partial', captured_at: '2026-12-02T12:15:00Z' },
      { group_id: 'stale', total: 8, status: 'stale', captured_at: '2026-12-01T12:15:00Z' },
      { group_id: 'offline', total: null, status: 'unavailable' },
    ] } }
    if (url.endsWith('/crm/groups/s062/personal-members')) return { data: {
      group_id: 's062', total: 13, status: 'ready', captured_at: '2026-12-02T12:15:00Z',
      staff_count: 4, customer_count: 0, unverified_count: 9,
      members: [
        { id: '1001', name: 'Nhân viên A', role: 'staff', avatar: 'https://example.test/staff.jpg' },
        { id: '1002', name: 'Khách chưa xác minh', role: 'unverified', avatar: 'https://example.test/other.jpg' },
        { id: '1003', name: 'Nhân viên B', role: 'staff' },
      ],
    } }
    if (url.endsWith('/crm/groups/s079/personal-members')) return { data: {
      group_id: 's079', total: 17, status: 'partial', captured_at: '2026-12-02T12:15:00Z',
      staff_count: 0, customer_count: 0, unverified_count: 0, members: [],
    } }
    return { data: [] }
  })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const listItem = defineComponent({
    setup: (_, { slots }) => () => h('div', [slots.prepend?.(), slots.default?.(), slots.append?.()]),
  })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'admin', permissions: {} }
  wrapper = mount(CRM, {
    attachTo: document.body,
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, IdentityAvatar: false, VListItem: listItem, VSelect: field }, renderStubDefaultSlot: true,
    },
  })

  await vi.waitFor(() => expect(wrapper!.find('[aria-label="Xem 13 thành viên Zalo của S062 - LS22"]').exists()).toBe(true))
  await wrapper.get('[data-testid="crm-group-sort"]').setValue('members')
  expect(wrapper.findAll('[data-group-id]').map(row => row.attributes('data-group-id')))
    .toEqual(['s079', 's062', 'stale', 'offline'])
  const partialButton = wrapper.get('[aria-label="Xem 17 thành viên Zalo của S079 - Tài Đạt"]')
  expect(partialButton.text()).toContain('17 thành viên')
  expect(partialButton.attributes('color')).toBe('indigo')
  expect(partialButton.text()).not.toContain('mdi-alert-circle-outline')
  expect(wrapper.get('[aria-label="8 thành viên Zalo của Nhóm dữ liệu cũ, dữ liệu gần nhất"]').text()).toContain('8 thành viên')
  expect(wrapper.get('[aria-label="Chưa lấy được thành viên Zalo của Nhóm chưa kết nối"]').text()).toContain('Chưa lấy được')

  await partialButton.trigger('click')
  await vi.waitFor(() => expect(wrapper!.text()).toContain('Chưa tải đủ danh sách thành viên để nhận diện nhân viên và khách hàng.'))
  expect(wrapper.text()).not.toContain('0 Nhân viên')
  expect(wrapper.text()).not.toContain('0 Khách hàng')
  await wrapper.findAll('button').find(button => button.text() === 'Đóng')!.trigger('click')
  await flushPromises()
  expect(document.activeElement).toBe(partialButton.element)

  await wrapper.get('[aria-label="Xem 13 thành viên Zalo của S062 - LS22"]').trigger('click')
  await vi.waitFor(() => expect(wrapper!.text()).toContain('4 Nhân viên'))
  expect(api.get).toHaveBeenCalledWith('/tenants/tenant/crm/groups/s062/personal-members')
  expect(wrapper.text()).toContain('0 Khách hàng')
  expect(wrapper.text()).toContain('9 Chưa xác minh')
  expect(wrapper.text()).toContain('Nhân viên A')
  expect(wrapper.text()).toContain('Khách chưa xác minh')
  const staffAvatar = wrapper.get('img[src="https://example.test/staff.jpg"]')
  expect(staffAvatar.attributes('alt')).toBe('')
  const unverifiedAvatar = wrapper.get('img[src="https://example.test/other.jpg"]')
  expect(unverifiedAvatar.attributes('referrerpolicy')).toBe('no-referrer')
  await unverifiedAvatar.trigger('error')
  await staffAvatar.trigger('error')
  // Without a photo the shared avatar shows initials; the role stays on the chip.
  const initials = wrapper.findAll('.profile-avatar').map(avatar => avatar.text())
  expect(initials).toEqual(expect.arrayContaining(['KM', 'NA']))
  expect(wrapper.text()).not.toContain('Zalo ID: 1001')

  await wrapper.findAll('button').find(button => button.text() === 'Đóng')!.trigger('click')
  await wrapper.findAll('button').find(button => button.text() === 'Đã lưu trữ')!.trigger('click')
  await vi.waitFor(() => expect(wrapper!.find('[aria-label="Dữ liệu thành viên ngừng đồng bộ khi nhóm S062 - LS22 được lưu trữ"]').exists()).toBe(true))
  expect(vi.mocked(api.get).mock.calls.filter(([url]) => url.endsWith('/crm/groups/personal/member-counts'))).toHaveLength(1)
})

it('navigates the group hierarchy and searches all codes, accounts, IDs and descriptions without accents', async () => {
  const groups = [
    { id: 'a', name: 'Đại lý 10', description: 'Miền Đông', customer_codes: ['S010', 'S084'], created_at: '2026-12-02' },
    { id: 'b', name: 'Đại lý 2', customer_code: 'S002', needs_management: true, created_at: '2026-12-01' },
    { id: 'c', name: 'Kho vận', bot_internal: true, channel: { name: 'Điều phối' }, zalo_group_id: '9876' },
    { id: 'd', name: 'Chờ xử lý' },
  ]
  const archived = [
    { ...groups[0], archived_at: '2026-12-05' },
    { ...groups[1], archived_at: '2026-12-07' },
  ]
  vi.mocked(api.get).mockImplementation(async (url, config) => ({
    data: url.endsWith('/crm/groups') ? (config?.params?.archived ? archived : groups) : [],
  }))
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'member', permissions: { crm: 'r' } }
  wrapper = mount(CRM, {
    global: {
      plugins: [pinia], mocks: { $t: (key: string) => key },
      stubs: { ...stubs, VTextField: field, VSelect: field }, renderStubDefaultSlot: true,
    },
  })
  await flushPromises()
  const visible = () => wrapper!.findAll('[data-group-id]').map(row => row.attributes('data-group-id'))
  expect(visible()).toEqual(['b', 'a', 'c', 'd'])
  await wrapper.get('[data-group-id="a"] .group-toggle').trigger('click')
  expect(wrapper.get('[data-group-id="a"]').text()).toContain('Miền Đông')
  expect(wrapper.find('[title="Sửa nhóm"]').exists()).toBe(false)
  await wrapper.get('[data-section="customers"]').trigger('click')
  expect(visible()).toEqual(['c', 'd'])
  const search = wrapper.get('[data-testid="crm-group-search"]')
  for (const [query, id] of [['s084', 'a'], ['mien dong', 'a'], ['S002', 'b'], ['dieu PHOI', 'c'], ['9876', 'c']]) {
    await search.setValue(query)
    expect(visible()).toEqual([id])
  }
  await search.setValue('dai ly')
  await wrapper.get('[data-testid="crm-group-sort"]').setValue('newest')
  expect(visible()).toEqual(['a', 'b'])
  await wrapper.get('[data-testid="crm-group-managed"]').trigger('click')
  expect(visible()).toEqual(['b'])
  await search.setValue('không có')
  expect(visible()).toEqual([])
  await wrapper.get('[data-testid="crm-group-reset"]').trigger('click')
  expect(visible()).toEqual(['a', 'b', 'c', 'd'])
  const channel = wrapper.get('[data-testid="crm-group-channel"]')
  await channel.setValue('gmf')
  expect(visible()).toEqual(['c'])
  await channel.setValue('all')
  await wrapper.get('[data-testid="crm-group-sort"]').setValue('oldest')
  expect(visible()).toEqual(['b', 'a', 'c', 'd'])
  expect(groups.map(group => group.id)).toEqual(['a', 'b', 'c', 'd'])
  await wrapper.findAll('.directory-switch button')[1]!.trigger('click')
  await flushPromises()
  expect(visible()).toEqual(['a', 'b'])
  await wrapper.get('[data-group-id="a"] .group-toggle').trigger('click')
  expect(wrapper.text()).not.toContain('Khôi phục nhóm')
  expect(wrapper.text()).not.toContain('Xoá vĩnh viễn')
})

it.each(['a', 'b', 'save', 'late'])('hides old ERP settings on a pending or failed reload (%s)', async action => {
  const nextId = action === 'b' ? 'b' : 'a'
  vi.mocked(api.put).mockReset().mockResolvedValue({ data: {} })
  const groups = ['a', 'b'].map(id => ({ id, name: 'Group ' + id, zalo_group_id: id, customers: [] }))
  let firstLoad = true
  let releaseLoad!: () => void
  const delayed = new Promise<void>(resolve => { releaseLoad = resolve })
  vi.mocked(api.get).mockImplementation(async url => {
    if (url.endsWith('/crm/groups')) return { data: groups }
    if (firstLoad && url.endsWith('/groups/a/erp/endpoints')) {
      firstLoad = false
      return { data: { endpoints: [{ group_id: 'a', resource: 'debt', is_enabled: true, scope_type: 'own' }] } }
    }
    if (url.endsWith(`/groups/${nextId}/erp/endpoints`)) {
      await delayed
      if (action === 'late') return { data: { endpoints: [{ group_id: 'a', resource: 'debt', is_enabled: true }] } }
      throw new Error('unavailable')
    }
    if (url.endsWith('/groups/b/erp/endpoints')) {
      return { data: { endpoints: [{ group_id: 'b', resource: 'orders', is_enabled: true }] } }
    }
    return { data: [] }
  })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'owner', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs, renderStubDefaultSlot: true },
  })
  await flushPromises()
  const dialog = () => wrapper!.get('.permissions-dialog')
  const openGroup = async (id: string) => {
    const group = wrapper!.get(`[data-group-id="${id}"]`)
    await group.get('.group-toggle').trigger('click')
    await group.get('[title="Phân quyền ERP"]').trigger('click')
    await flushPromises()
  }
  await openGroup('a')
  expect(dialog().text()).toContain('Công nợ')
  expect(dialog().text()).toContain('erp_save_endpoints')
  if (action === 'save') {
    await dialog().findAll('button').find(button => button.text().includes('erp_save_endpoints'))!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/groups/a/erp/endpoints', {
      endpoints: [{ group_id: 'a', resource: 'debt', is_enabled: true, scope_type: 'own',
        product_groups: '', brands: '', all_brands: true }],
    })
  } else {
    await dialog().findAll('button').find(button => button.text() === 'mcp_close')!.trigger('click')
    if (nextId === 'a') await wrapper.get('[title="Phân quyền ERP"]').trigger('click')
    else await openGroup(nextId)
  }
  expect(dialog().text()).toContain('Group ' + nextId)
  expect(dialog().text()).not.toContain('Công nợ')
  expect(dialog().text()).not.toContain('erp_save_endpoints')
  if (action === 'late') {
    await dialog().findAll('button').find(button => button.text() === 'mcp_close')!.trigger('click')
    await openGroup('b')
    expect(dialog().text()).toContain('Đơn hàng')
  }
  releaseLoad()
  await flushPromises()
  if (action === 'late') {
    expect(dialog().text()).toContain('Đơn hàng')
    expect(dialog().text()).not.toContain('Công nợ')
    expect(dialog().text()).toContain('erp_save_endpoints')
    return
  }
  expect(dialog().text()).toContain('crm_load_perms_error')
  expect(dialog().find('.permission-table').exists()).toBe(false)
  expect(dialog().text()).not.toContain('erp_save_endpoints')
})

it('leaves the newly opened ERP group alone when an earlier save finishes', async () => {
  let finishSave!: () => void
  vi.mocked(api.put).mockImplementationOnce(() => new Promise(resolve => {
    finishSave = () => resolve({ data: {} })
  }))
  const groups = ['a', 'b'].map(id => ({ id, name: 'Group ' + id, zalo_group_id: id, customers: [] }))
  vi.mocked(api.get).mockImplementation(async url => {
    if (url.endsWith('/crm/groups')) return { data: groups }
    if (url.endsWith('/groups/a/erp/endpoints')) {
      return { data: { endpoints: [{ group_id: 'a', resource: 'debt', is_enabled: true }] } }
    }
    if (url.endsWith('/groups/b/erp/endpoints')) {
      return { data: { endpoints: [{ group_id: 'b', resource: 'orders', is_enabled: true }] } }
    }
    return { data: [] }
  })
  vi.stubGlobal('localStorage', { getItem: () => null })
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401 })))
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'owner', permissions: {} }
  wrapper = mount(CRM, {
    global: { plugins: [pinia], mocks: { $t: (key: string) => key }, stubs, renderStubDefaultSlot: true },
  })
  await flushPromises()
  const dialog = () => wrapper!.get('.permissions-dialog')
  const openGroup = async (id: string) => {
    const group = wrapper!.get(`[data-group-id="${id}"]`)
    await group.get('.group-toggle').trigger('click')
    await group.get('[title="Phân quyền ERP"]').trigger('click')
    await flushPromises()
  }
  await openGroup('a')
  await dialog().findAll('button').find(button => button.text().includes('erp_save_endpoints'))!.trigger('click')
  expect(api.put).toHaveBeenCalledWith('/tenants/tenant/crm/groups/a/erp/endpoints', expect.any(Object))
  await dialog().findAll('button').find(button => button.text() === 'mcp_close')!.trigger('click')
  await openGroup('b')
  expect(dialog().text()).toContain('Đơn hàng')
  const groupRequests = () => vi.mocked(api.get).mock.calls.filter(([url]) => url.endsWith('/groups/b/erp/endpoints')).length
  const openedRequests = groupRequests()
  finishSave()
  await flushPromises()
  expect(dialog().text()).toContain('Đơn hàng')
  expect(groupRequests()).toBe(openedRequests)
})
