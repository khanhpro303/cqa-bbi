// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, defineComponent, h, inject, provide } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import en from '../i18n/en'
import { useAuthStore } from '../stores/auth'
import { useChannelStore, type Channel } from '../stores/channels'
import App from '../App.vue'
import PersonalZaloBotModePicker from '../components/channels/PersonalZaloBotModePicker.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import Channels from '../views/Channels.vue'
import ChannelDetail from '../views/Channels/ChannelDetail.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const activePanel = Symbol('active panel')
const tabs = Symbol('tabs')
const panelStubs = {
  VDialog: { props: ['modelValue'], template: '<div v-if="modelValue" role="dialog"><slot /></div>' },
  VTabs: defineComponent({
    props: { modelValue: String },
    emits: ['update:modelValue'],
    setup(_, { emit, slots }) {
      provide(tabs, (value: string) => emit('update:modelValue', value))
      return () => h('div', slots.default?.())
    },
  }),
  VTab: defineComponent({
    props: { value: { type: String, required: true } },
    setup(props, { slots }) {
      const selectTab = inject<(value: string) => void>(tabs)!
      return () => h('button', { role: 'tab', onClick: () => selectTab(props.value) }, slots.default?.())
    },
  }),
  VWindow: defineComponent({
    props: { modelValue: String },
    setup(props, { slots }) {
      provide(activePanel, computed(() => props.modelValue))
      return () => h('div', slots.default?.())
    },
  }),
  VWindowItem: defineComponent({
    props: { value: String },
    setup(props, { slots }) {
      const selected = inject(activePanel, computed(() => undefined as string | undefined))
      return () => selected.value === props.value ? h('div', slots.default?.()) : null
    },
  }),
}

const toggleStub = {
  props: ['modelValue', 'label', 'disabled'],
  emits: ['update:modelValue'],
  template: '<input type="checkbox" :aria-label="label" :checked="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.checked)">',
}

const stubs = {
  ...panelStubs,
  VBtn: { template: '<button><slot /></button>' },
  VBtnToggle: { template: '<div><slot /></div>' },
  VTextField: {
    props: ['modelValue', 'label', 'type', 'placeholder'],
    emits: ['update:modelValue'],
    template: '<input :aria-label="label" :value="modelValue" :placeholder="placeholder" :type="type || \'text\'" @input="$emit(\'update:modelValue\', $event.target.value)">',
  },
  VSelect: {
    props: ['modelValue', 'label', 'items'],
    emits: ['update:modelValue'],
    template: '<select :aria-label="label" :value="modelValue" @change="$emit(\'update:modelValue\', items[$event.target.selectedIndex].value)"><option v-for="item in items" :key="item.value" :value="item.value" :disabled="item.props?.disabled">{{ item.title }}</option></select>',
  },
  VAutocomplete: {
    props: ['modelValue', 'label', 'items', 'disabled'],
    emits: ['update:modelValue'],
    template: '<select :aria-label="label" :value="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.value)"><option value=""></option><option v-for="item in items" :key="item.value" :value="item.value">{{ item.title }}</option></select>',
  },
  VSnackbar: {
    props: ['modelValue', 'timeout'],
    template: '<div v-if="modelValue" :data-timeout="timeout"><slot /></div>',
  },
  VSwitch: toggleStub,
  VCheckbox: toggleStub,
  FacebookPageConnect: true,
  PersonalZaloApprovals: {
    props: ['focusReview'],
    template: '<aside data-testid="personal-zalo-approvals" :data-focus-review="String(focusReview)" />',
  },
}

const tenant = '/tenants/tenant'
const channelPath = tenant + '/channels/personal'
const originalMetadata = { sync_scope: 'direct', session_keyword: 'Hello Bull', session_timeout_minutes: 45, account_owners: ['keep'] }
const personal = {
  id: 'personal', tenant_id: 'tenant', name: 'Personal Zalo', channel_type: 'personal_zalo_import',
  external_id: '999',
  is_active: true, auto_reply_enabled: true, supports_auto_reply: true,
  metadata: JSON.stringify(originalMetadata),
} as Channel
const oa = { id: 'oa', tenant_id: 'tenant', channel_type: 'zalo_oa', is_active: true, supports_auto_reply: true }
let storedChannel: Channel
let unmount: (() => void) | undefined

beforeEach(() => {
  vi.stubGlobal('localStorage', { getItem: () => null })
  storedChannel = { ...personal }
  api.get.mockReset().mockImplementation(async (url: string) => {
    if (url === tenant + '/channels') return { data: [{ ...storedChannel }, oa] }
    if (url === channelPath) return { data: { ...storedChannel } }
    if (url.endsWith('/account-owners')) return { data: { account_owners: [], staff_account: false, account_external_id: '999' } }
    if (url.endsWith('/personal-zalo-gateway')) return { data: { gateway_configured: true, gateway_reachable: true, account_exists: false } }
    if (url.endsWith('/zalo-whitelist')) return { data: [
      { id: 'staff', name: 'An', zalo_user_id: '123', status: 'active' },
      { id: 'self', name: 'Tài khoản gửi', zalo_user_id: '999', status: 'active', channel_id: 'personal', channel: { channel_type: 'personal_zalo_import', is_active: true, name: 'Personal Zalo' } },
    ] }
    if (url.endsWith('/sync-history')) return { data: { data: [], total: 0 } }
    return { data: [] }
  })
  api.put.mockReset().mockImplementation(async (_url: string, { metadata, ...fields }: Partial<Channel>) => {
    storedChannel = {
      ...storedChannel,
      ...fields,
      metadata: JSON.stringify({ ...JSON.parse(storedChannel.metadata), ...JSON.parse(metadata ?? '{}') }),
    }
    return { data: { message: 'updated' } }
  })
})

afterEach(() => {
  unmount?.()
  unmount = undefined
  vi.unstubAllGlobals()
})

async function mountPage(detail: boolean, canEdit = true, cachedChannel?: Channel, role = 'member', hash = '') {
  const pinia = createPinia()
  const channelStore = useChannelStore(pinia)
  if (cachedChannel) channelStore.currentChannel = cachedChannel
  useAuthStore(pinia).tenantPerms = { role, permissions: { channels: canEdit ? 'rw' : 'r' } }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/:tenantId/channels', component: Channels },
      { path: '/:tenantId/channels/:channelId', component: ChannelDetail },
    ],
  })
  await router.push(detail ? '/tenant/channels/personal' + hash : '/tenant/channels')
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const wrapper = mount(detail ? ChannelDetail : Channels, { global: { plugins: [pinia, router, i18n], stubs } })
  unmount = () => wrapper.unmount()
  await flushPromises()
  return { wrapper, channelStore, router }
}

it.each([
  ['active Internbot for an admin', 'internbot', true, true, 'admin', true],
  ['paused Internbot for an admin', 'internbot', true, false, 'admin', false],
  ['inactive Internbot for an admin', 'internbot', false, true, 'admin', false],
  ['active Internbot for a member', 'internbot', true, true, 'member', false],
  ['Chatbot for an admin', 'chatbot', true, false, 'admin', true],
] as const)('shows personal Zalo approvals for %s', async (_name, mode, active, internbotEnabled, role, visible) => {
  storedChannel = {
    ...personal,
    is_active: active,
    metadata: JSON.stringify({ ...originalMetadata, chatbot_mode: mode, internbot_enabled: internbotEnabled }),
  }
  const { wrapper } = await mountPage(true, true, undefined, role)
  expect(wrapper.find('[data-testid="personal-zalo-approvals"]').exists()).toBe(visible)
})

it.each([
  ['personal_zalo_import', en.channel_paused_personal_zalo, true],
  ['zalo_oa', en.channel_paused, false],
])('says what happens to new messages when a %s channel is switched off', async (channel_type, snackbar, warned) => {
  storedChannel = { ...personal, channel_type }
  const list = (await mountPage(false)).wrapper
  await list.get(`[aria-label="${en.status} · ${personal.name}"]`).setValue(false)
  await flushPromises()
  expect(storedChannel.is_active).toBe(false)
  expect(list.get('[data-timeout]').text()).toBe(snackbar)
  unmount?.()

  const { wrapper } = await mountPage(true)
  expect(wrapper.text()).toContain(en.channel_inactive_error)
  expect(wrapper.text().includes(en.channel_off_personal_zalo_notice)).toBe(warned)
  await wrapper.get('button[aria-label="' + en.edit_channel + '"]').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="dialog"]').text().includes(en.channel_off_personal_zalo_notice)).toBe(warned)
})

it('retains owner drafts across channel sections without refetching or saving', async () => {
  const { wrapper } = await mountPage(true, true, undefined, 'admin')
  const requests = api.get.mock.calls.length
  await wrapper.get('#channel-tab-people').trigger('click')
  await wrapper.get(staffUse).trigger('change')
  await wrapper.get('#channel-tab-history').trigger('click')
  expect(wrapper.get<HTMLElement>('#channel-panel-people').element.style.display).toBe('none')
  expect(wrapper.get<HTMLElement>('#channel-panel-history').element.style.display).not.toBe('none')
  await wrapper.get('#channel-tab-people').trigger('click')
  expect(wrapper.get<HTMLInputElement>(staffUse).element.checked).toBe(true)
  expect(api.get.mock.calls).toHaveLength(requests)
  expect(api.put).not.toHaveBeenCalled()
})

it.each(['facebook', 'zalo_oa'])('shows information and sync history together for %s', async channel_type => {
  storedChannel = { ...personal, channel_type }
  const { wrapper } = await mountPage(true)
  expect(wrapper.get('#channel-panel-overview').isVisible()).toBe(true)
  expect(wrapper.get<HTMLElement>('#channel-panel-history').element.style.display).not.toBe('none')
  expect(wrapper.find('#channel-tab-people').exists()).toBe(false)
  expect(wrapper.find('#channel-panel-technical').exists()).toBe(false)
  expect(api.get.mock.calls.some(([url]) => url.includes('personal-zalo'))).toBe(false)
})

it('opens linked staff directly from Users even when Internbot approvals are paused', async () => {
  storedChannel = {
    ...personal,
    metadata: JSON.stringify({ ...originalMetadata, chatbot_mode: 'internbot', internbot_enabled: false }),
  }
  const { wrapper } = await mountPage(true, true, undefined, 'admin', '#personal-zalo-staff')
  expect(wrapper.get<HTMLElement>('#channel-panel-people').element.style.display).not.toBe('none')
  expect(wrapper.get<HTMLElement>('#channel-panel-overview').element.style.display).toBe('none')
  expect(wrapper.find('#channel-tab-approvals').exists()).toBe(false)
})

it('refreshes stale Internbot metadata before opening approvals from the global notice', async () => {
  storedChannel = {
    ...personal,
    metadata: JSON.stringify({ ...originalMetadata, chatbot_mode: 'internbot', internbot_enabled: false }),
  }
  const { wrapper, router } = await mountPage(true, true, undefined, 'admin')
  expect(wrapper.find('[data-testid="personal-zalo-approvals"]').exists()).toBe(false)

  storedChannel = {
    ...storedChannel,
    metadata: JSON.stringify({ ...originalMetadata, chatbot_mode: 'internbot', internbot_enabled: true }),
  }
  await router.push('/tenant/channels/personal#personal-zalo-approvals')
  await flushPromises()

  const approvals = wrapper.get('[data-testid="personal-zalo-approvals"]')
  expect(approvals.attributes('data-focus-review')).toBe('true')
  expect(wrapper.get<HTMLElement>('#channel-panel-approvals').element.style.display).not.toBe('none')
  await router.replace({ hash: '' })
  await flushPromises()
  expect(wrapper.get<HTMLElement>('#channel-panel-approvals').element.style.display).not.toBe('none')
  expect(api.get).toHaveBeenLastCalledWith(channelPath)
})

const editButton = 'button[aria-label="' + en.edit_channel + '"]'
const field = (label: string) => '[aria-label="' + label + '"]'

const staffUse = '[data-testid=account-use-staff] input'
const saveButton = (panel: { findAll: (selector: string) => { text: () => string; attributes: (name: string) => string | undefined; trigger: (event: string) => Promise<void> }[] }) => panel.findAll('button').find(b => b.text() === en.save)
/** The channel's people as the server has them. */
function answerPeople(owners: { account_external_id: string; user_id: string }[], staff = false) {
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/users')) return { data: [{ user_id: 'u1', name: 'Vy', email: 'vy@example.com' }, { user_id: 'u2', name: 'An', email: 'an@example.com' }] }
    return url.endsWith('/account-owners') ? { data: { account_owners: owners, staff_account: staff, account_external_id: '999' } } : get(url)
  })
}

it('waits for the assignment list before allowing an intentional clear', async () => {
  answerPeople([{ account_external_id: '999', user_id: 'u1' }, { account_external_id: 'old', user_id: 'u2' }])
  const get = api.get.getMockImplementation()!
  let finish!: () => void
  const pending = new Promise<void>(resolve => { finish = resolve })
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/account-owners')) await pending
    return get(url)
  })
  const { wrapper } = await mountPage(true, true, undefined, 'admin', '#personal-zalo-staff')
  const people = wrapper.get('#channel-panel-people')
  expect(saveButton(people)).toBeUndefined()
  expect(wrapper.text()).not.toContain(en.personal_zalo_start_connect)
  expect(api.put).not.toHaveBeenCalled()
  finish()
  await flushPromises()
  // The account of the channel needs no ID typed; one that is no longer on it can be let go.
  expect(people.findAll(field(en.channel_zalo_account_id)).map(input => (input.element as HTMLInputElement).value)).toEqual(['old'])
  await people.get('.owner-row button').trigger('click')
  await saveButton(people)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath + '/account-owners', { account_owners: [{ account_external_id: '999', user_id: 'u1' }], staff_account: false })
})

it('makes a Zalo the own one of a person, and never of nobody', async () => {
  answerPeople([])
  const { wrapper } = await mountPage(true, true, undefined, 'admin')
  const people = wrapper.get('#channel-panel-people')
  expect(people.find('[data-testid=account-nobody]').exists()).toBe(false)
  await people.get(staffUse).trigger('change')
  expect(people.find('[data-testid=account-nobody]').exists()).toBe(true)
  expect(saveButton(people)!.attributes('disabled')).toBeDefined()
  await people.get(field(en.channel_account_owner)).setValue('u2')
  expect(people.find('[data-testid=account-nobody]').exists()).toBe(false)
  await saveButton(people)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath + '/account-owners', { account_owners: [{ account_external_id: '999', user_id: 'u2' }], staff_account: true })
})

it.each([
  ['staff_account_runs_bot', en.channel_staff_account_runs_bot],
  ['staff_account_runs_sales', en.channel_staff_account_runs_sales],
  ['staff_account_alerts', en.channel_staff_account_alerts],
  ['something_new', 'Từ máy chủ'],
])('says what a Zalo still does for the company: %s', async (error, words) => {
  answerPeople([{ account_external_id: '999', user_id: 'u1' }])
  api.put.mockRejectedValue({ response: { data: { error, details: 'Từ máy chủ' } } })
  const { wrapper } = await mountPage(true, true, undefined, 'owner')
  const people = wrapper.get('#channel-panel-people')
  await people.get(staffUse).trigger('change')
  await saveButton(people)!.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain(words)
})

it('shows whose Zalo it is in the list of channels, and no switch for a bot', async () => {
  storedChannel = { ...personal, auto_reply_enabled: false, supports_auto_reply: false, staff_account: true, staff_owner: 'Vy' }
  const { wrapper } = await mountPage(false, true, undefined, 'admin')
  expect(wrapper.get('[data-testid=channel-staff-zalo]').text()).toBe('Vy’s Zalo')
  expect(wrapper.find('.bot-mode-row--personal').exists()).toBe(false)
  unmount?.()

  // Its settings say why instead of offering one.
  const detail = (await mountPage(true, true, undefined, 'admin')).wrapper
  await detail.get(editButton).trigger('click')
  await flushPromises()
  expect(detail.get('[data-testid=edit-staff-zalo]').text()).toBe(en.channel_staff_no_bot)
})

it.each(['/users', '/account-owners'])('prevents empty saves after %s fails and keeps gateway status available', async endpoint => {
  const get = api.get.getMockImplementation()!
  let failing = true
  api.get.mockImplementation(async (url: string) => {
    if (failing && url.endsWith(endpoint)) throw new Error('failed to load')
    return get(url)
  })
  const { wrapper } = await mountPage(true, true, undefined, 'admin')
  const people = wrapper.get('#channel-panel-people')
  expect(saveButton(people)).toBeUndefined()
  expect(wrapper.text()).toContain(en.personal_zalo_start_connect)
  failing = false
  await people.findAll('button').find(b => b.text() === en.retry)!.trigger('click')
  await flushPromises()
  expect(saveButton(people)).toBeDefined()
  expect(api.put).not.toHaveBeenCalled()
})

it('does not report a failed write or allow a duplicate save when only the refresh fails', async () => {
  const { wrapper } = await mountPage(true, true, undefined, 'admin')
  const people = wrapper.get('#channel-panel-people')
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/account-owners')) throw new Error('failed to refresh')
    return get(url)
  })
  await saveButton(people)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledTimes(1)
  expect(wrapper.text()).toContain(en.save_assignments_success)
  expect(wrapper.text()).not.toContain(en.save_assignments_failed)
  expect(people.text()).toContain(en.channel_assignments_load_error)
  expect(saveButton(people)).toBeUndefined()
})

it.each([['a viewer', false], ['somebody who may only edit channels', true]] as const)('shows whose Zalo it is without write actions to %s', async (_who, canEdit) => {
  answerPeople([{ account_external_id: '999', user_id: 'u1' }, { account_external_id: 'old', user_id: 'u2' }], true)
  const { wrapper } = await mountPage(true, canEdit)
  const people = wrapper.get('#channel-panel-people')
  expect(people.get<HTMLInputElement>(staffUse).element).toMatchObject({ checked: true, disabled: true })
  expect(people.get(field(en.channel_account_owner)).attributes()).toHaveProperty('readonly')
  expect(saveButton(people)).toBeUndefined()
  expect(people.find('.owner-row button').exists()).toBe(false)
  expect(people.text().includes(en.channel_account_admins)).toBe(canEdit)
  expect(wrapper.find('.channel-actions').exists()).toBe(canEdit)
  expect(wrapper.text().includes(en.personal_zalo_start_connect)).toBe(canEdit)
})

it.each([['member', false], ['owner', true], ['admin', true]] as const)(
  'shows the destructive menu only with delete permission for %s', async (role, canDelete) => {
    const { wrapper } = await mountPage(true, true, undefined, role)
    expect(wrapper.find(editButton).exists()).toBe(true)
    expect(wrapper.find('v-menu').exists()).toBe(canDelete)
  },
)

it.each(['connecting', 'disconnected', 'unconfigured'] as const)('renders consistent gateway actions for %s', async status => {
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation(async (url: string) => url.endsWith('/personal-zalo-gateway')
    ? { data: status === 'unconfigured'
      ? { gateway_configured: false, gateway_reachable: false, account_exists: false, next_action: 'configure_gateway' }
      : { gateway_configured: true, gateway_reachable: true, account_exists: true,
        next_action: status === 'connecting' ? 'wait_for_connection' : 'reconnect',
        account: { id: 'a', status, last_error: status === 'disconnected' ? 'Session offline' : '' } } }
    : get(url))
  const { wrapper } = await mountPage(true)
  const copy = wrapper.get('.connection').text()
  expect(copy).not.toContain(en.personal_zalo_start_connect)
  if (status === 'connecting') {
    expect(copy).toContain(en.gateway_body_reconnecting)
    expect(copy).not.toContain(en.gateway_alert_fallback)
  } else if (status === 'disconnected') {
    expect(copy.match(/Session offline/g)).toHaveLength(1)
    expect(copy).toContain(en.personal_zalo_reconnect)
  } else {
    expect(copy).toContain(en.gateway_alert_unconfigured)
  }
})

describe.each([false, true])('channel editor on detail page = %s', (detail) => {
  it('opens the same five tabs and saves sync, session, handover, complaint and internal work settings', async () => {
    const { wrapper, channelStore } = await mountPage(detail)
    if (detail) expect(channelStore.channels).toEqual([])

    const settingsButton = wrapper.get(editButton)
    expect(settingsButton.attributes(detail ? 'prepend-icon' : 'icon')).toBe('mdi-cog')
    if (detail) expect(settingsButton.text()).toBe(en.edit_channel)
    else expect(settingsButton.attributes('title')).toBe(en.edit_channel)
    await settingsButton.trigger('click')
    const dialog = wrapper.get('[role="dialog"]')
    const tabs = dialog.findAll('button[role="tab"]')
    expect(tabs.map(tab => tab.text())).toEqual([en.general_settings, en.chatbot_session, en.zalo_group_settings_tab, en.complaint_settings_tab, en.iw_alert_tab])
    expect((dialog.get(field(en.sync_scope)).element as HTMLSelectElement).value).toBe('direct')
    await dialog.get(field(en.sync_scope)).setValue('all')
    const storageSwitch = dialog.get<HTMLInputElement>(field(en.sync_files))
    expect(storageSwitch.element.checked).toBe(false)
    await storageSwitch.setValue(true)

    await tabs[1]!.trigger('click')
    expect((dialog.get(field(en.session_keyword)).element as HTMLInputElement).value).toBe('Hello Bull')
    expect((dialog.get(field(en.session_timeout)).element as HTMLInputElement).value).toBe('45')
    await dialog.get(field(en.session_keyword)).setValue('Call Bull')
    await dialog.get(field(en.session_timeout)).setValue('60')

    await tabs[2]!.trigger('click')
    await flushPromises()
    await dialog.get('[data-testid="personal-zalo-group-reply-enabled"]').setValue(true)
    const staffSelect = dialog.get('[data-testid="personal-zalo-handover-staff"]')
    expect(staffSelect.text()).toContain('An · 123')
    await staffSelect.setValue('staff')

    await tabs[3]!.trigger('click')
    await flushPromises()
    await dialog.get('[data-testid="personal-zalo-complaint-cases"]').setValue(true)

    await tabs[4]!.trigger('click')
    await flushPromises()
    await dialog.get('[data-testid="iw-alert-enabled"]').setValue(true)
    await dialog.get('[data-testid="iw-alert-default-staff"]').setValue('staff')
    await dialog.get('[data-testid="iw-alert-stream-add"]').trigger('click')
    await dialog.get('[data-testid="iw-alert-stream-0"] [aria-label="' + en.iw_alert_stream_name + '"]').setValue(' Kho ')

    await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
    await flushPromises()

    expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { metadata: expect.any(String) })
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({
      sync_scope: 'all', sync_files: true, session_keyword: 'Call Bull', session_timeout_minutes: 60,
      personal_zalo_group_reply_enabled: true, personal_zalo_handover_staff_id: 'staff', handover_alert_group_id: '',
      personal_zalo_handover_group_id: '',
      complaint_cases: true,
      internal_work_alerts: {
        enabled: true, auto_deadline: false, notify_assignee: true, also_group: false, include_handover: false,
        default_group_id: '', default_personal_zalo_group_id: '', default_staff_id: 'staff',
        streams: [{ key: 'kho', name: 'Kho', description: '', group_id: '', personal_zalo_group_id: '', staff_id: '' }],
      },
    })
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    const refreshed = detail ? channelStore.currentChannel : channelStore.channels[0]
    expect(JSON.parse(refreshed!.metadata)).toMatchObject({ account_owners: ['keep'], session_keyword: 'Call Bull' })

    await wrapper.get(editButton).trigger('click')
    expect(wrapper.get<HTMLInputElement>(field(en.sync_files)).element.checked).toBe(true)
    await wrapper.get('[role="dialog"]').findAll('button[role="tab"]')[1]!.trigger('click')
    expect((wrapper.get(field(en.session_keyword)).element as HTMLInputElement).value).toBe('Call Bull')
  })

  it('hides the edit button for read-only users', async () => {
    const { wrapper } = await mountPage(detail, false)
    expect(wrapper.find(editButton).exists()).toBe(false)
  })
})

it('shows the dedicated complaint settings tab for a Zalo OA channel', async () => {
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string) => url === tenant + '/crm/groups'
    ? Promise.resolve({ data: [
      { id: 'internal', name: 'Internal team', channel_id: 'personal', zalo_group_id: '100' },
      { id: 'shared', name: 'Shared internal team', zalo_group_id: '101' },
      { id: 'owner', name: 'Group with owner', channel_id: 'personal', zalo_group_id: '103', owner_count: 1 },
      { id: 'customer', name: 'Customer group', channel_id: 'personal', zalo_group_id: '102', customer_code: 'KH001' },
    ] })
    : get(url))
  storedChannel = {
    ...personal,
    channel_type: 'zalo_oa',
    name: 'Zalo OA',
    metadata: JSON.stringify({ complaint_cases: false, handover_alert_group_id: 'shared' }),
  }
  const { wrapper } = await mountPage(true)
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.findComponent(PersonalZaloBotModePicker).exists()).toBe(false)
  const tabs = dialog.findAll('button[role="tab"]')
  expect(tabs.map(tab => tab.text())).toContain(en.complaint_settings_tab)
  await tabs.find(tab => tab.text() === en.complaint_settings_tab)!.trigger('click')
  await flushPromises()
  expect(dialog.get('[data-testid="complaint-cases"]').attributes('aria-label')).toBe(en.complaint_cases_switch)
  await dialog.get('[data-testid="complaint-cases"]').setValue(true)
  const fallback = dialog.get('[data-testid="complaint-fallback-group"]')
  expect(fallback.text()).toContain('Internal team')
  expect(fallback.text()).toContain('Shared internal team')
  expect(fallback.text()).not.toContain('Customer group')
  expect(fallback.text()).not.toContain('Group with owner')
  await fallback.setValue('internal')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({
    complaint_cases: true, complaint_fallback_group_id: 'internal',
  })
})

it('requires staff-only confirmation before saving a personal Zalo complaint fallback and stream', async () => {
  const get = api.get.getMockImplementation()!
  const path = channelPath + '/personal-zalo/alert-groups'
  api.get.mockImplementation((url: string) => url === path ? Promise.resolve({
    data: [{ id: '123', name: 'Đội CSKH' }, { id: '456', name: 'Bảo hành' }],
  }) : get(url))
  storedChannel = {
    ...storedChannel,
    metadata: JSON.stringify({ ...originalMetadata, handover_alert_group_id: 'old-oa' }),
  }
  const { wrapper } = await mountPage(true, true, undefined, 'admin')
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  const tabs = dialog.findAll('button[role="tab"]')
  await tabs.find(tab => tab.text() === en.complaint_settings_tab)!.trigger('click')
  await flushPromises()
  await dialog.get('[data-testid="personal-zalo-complaint-cases"]').setValue(true)
  const fallback = dialog.get('[data-testid="complaint-fallback-group"]')
  expect(fallback.text()).toContain('Đội CSKH · Personal Zalo')
  await fallback.setValue('personal:123')
  await dialog.get('[data-testid="complaint-stream-add"]').trigger('click')
  await dialog.get(field(en.complaint_stream_name)).setValue('Warranty')
  await dialog.get(field(en.complaint_stream_group)).setValue('personal:456')
  const save = dialog.findAll('button').find(button => button.text() === en.save_settings)!
  const confirmation = dialog.get<HTMLInputElement>('[data-testid="personal-zalo-alert-confirm-staff-only"]')
  expect(confirmation.attributes('aria-label')).toContain('Đội CSKH, Bảo hành')
  await save.trigger('click')
  expect(api.put).not.toHaveBeenCalled()
  expect(dialog.get('[role="alert"]').text()).toBe(en.personal_zalo_alert_confirmation_required)

  await confirmation.setValue(true)
  await save.trigger('click')
  await flushPromises()

  expect(api.get.mock.calls.filter(([url]) => url === path)).toHaveLength(1)
  expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({
    complaint_fallback_personal_zalo_group_id: '123', personal_zalo_alert_confirmed_groups: ['123', '456'], complaint_cases: true,
    complaint_streams: [{ key: 'warranty', name: 'Warranty', description: '', alert_group_id: '', personal_zalo_group_id: '456' }],
  })
})

it('offers approved personal Zalo groups for internal work even when CRM groups fail', async () => {
  const get = api.get.getMockImplementation()!
  const alertGroupsPath = channelPath + '/personal-zalo/alert-groups'
  api.get.mockImplementation((url: string) => {
    if (url === alertGroupsPath) {
      return Promise.resolve({ data: [{ id: '123', name: 'Điều phối' }, { id: '456', name: 'Kho cá nhân' }] })
    }
    if (url === tenant + '/crm/groups') return Promise.reject(new Error('CRM unavailable'))
    if (url.endsWith('/zalo-whitelist')) return Promise.resolve({ data: [
      { id: 'self', name: 'Tài khoản gửi', zalo_user_id: '999', status: 'active', channel_id: 'personal', channel: personal },
      { id: 'oa-staff', name: 'OA employee', zalo_user_id: '999', status: 'active', channel_id: 'oa', channel: oa },
    ] })
    return get(url)
  })
  const { wrapper } = await mountPage(true, true, undefined, 'admin')
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.iw_alert_tab)!.trigger('click')
  await flushPromises()

  await dialog.get('[data-testid="iw-alert-enabled"]').setValue(true)
  const staff = dialog.get('[data-testid="iw-alert-default-staff"]').text()
  expect(staff).not.toContain('Tài khoản gửi')
  expect(staff).toContain('OA employee')
  const defaultGroup = dialog.get('[data-testid="iw-alert-default-group"]')
  expect(defaultGroup.text()).toContain('Điều phối · Personal Zalo')
  expect(defaultGroup.text()).toContain('Kho cá nhân · Personal Zalo')
  await defaultGroup.setValue('personal:123')
  await dialog.get('[data-testid="iw-alert-stream-add"]').trigger('click')
  await dialog.get(field(en.iw_alert_stream_name)).setValue('Warehouse')
  await dialog.get('[data-testid="iw-alert-stream-group"]').setValue('personal:456')

  const confirmation = dialog.get<HTMLInputElement>('[data-testid="personal-zalo-alert-confirm-staff-only"]')
  expect(confirmation.attributes('aria-label')).toContain('Điều phối, Kho cá nhân')
  await confirmation.setValue(true)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()

  expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({
    internal_work_alerts: {
      enabled: true, auto_deadline: false, notify_assignee: true, also_group: false, include_handover: false,
      default_group_id: '', default_personal_zalo_group_id: '123', default_staff_id: '',
      streams: [{
        key: 'warehouse', name: 'Warehouse', description: '', group_id: '', personal_zalo_group_id: '456', staff_id: '',
      }],
    },
    personal_zalo_alert_confirmed_groups: ['123', '456'],
  })
})

it('asks staff-only confirmation again after choosing a different group and drops a removed confirmation', async () => {
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string) => url === channelPath + '/personal-zalo/alert-groups'
    ? Promise.resolve({ data: [{ id: '123', name: 'Old staff' }, { id: '456', name: 'New staff' }, { id: '789', name: 'Returns' }] })
    : get(url))
  storedChannel = {
    ...storedChannel,
    metadata: JSON.stringify({
      ...originalMetadata, personal_zalo_handover_group_id: '123', personal_zalo_alert_confirmed_groups: ['123'],
    }),
  }
  const { wrapper } = await mountPage(true, true, undefined, 'owner')
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.zalo_group_settings_tab)!.trigger('click')
  await flushPromises()
  const fallback = dialog.get('[data-testid="personal-zalo-handover-group"]')
  const confirmation = '[data-testid="personal-zalo-alert-confirm-staff-only"]'
  expect(dialog.find(confirmation).exists()).toBe(false)
  await fallback.setValue('personal:456')
  await dialog.get<HTMLInputElement>(confirmation).setValue(true)
  await fallback.setValue('personal:789')
  expect(dialog.get<HTMLInputElement>(confirmation).element.checked).toBe(false)
  expect(dialog.get(confirmation).attributes('aria-label')).toContain('Returns')

  const save = dialog.findAll('button').find(button => button.text() === en.save_settings)!
  await save.trigger('click')
  expect(api.put).not.toHaveBeenCalled()
  await dialog.get<HTMLInputElement>(confirmation).setValue(true)
  await save.trigger('click')
  await flushPromises()

  expect(JSON.parse(api.put.mock.calls[0]![1].metadata).personal_zalo_alert_confirmed_groups).toEqual(['789'])
})

it('allows a channel editor to retain a confirmed group without offering new personal groups', async () => {
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string) => url === channelPath + '/personal-zalo/alert-groups'
    ? Promise.resolve({ data: [{ id: '123', name: 'Existing staff' }, { id: '456', name: 'Unconfirmed staff' }] })
    : get(url))
  storedChannel = {
    ...storedChannel,
    metadata: JSON.stringify({
      ...originalMetadata, personal_zalo_handover_group_id: '123', personal_zalo_alert_confirmed_groups: ['123'],
    }),
  }
  const { wrapper } = await mountPage(true, true, undefined, 'member')
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.get(field(en.channel_name)).setValue('Updated channel')
  await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.zalo_group_settings_tab)!.trigger('click')
  await flushPromises()

  const fallback = dialog.get('[data-testid="personal-zalo-handover-group"]')
  expect(fallback.text()).toContain('Existing staff')
  expect(fallback.text()).not.toContain('Unconfirmed staff')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { name: 'Updated channel' })
})

it('allows complaint recording without a fallback group', async () => {
  const { wrapper } = await mountPage(true)
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.complaint_settings_tab)!.trigger('click')
  await dialog.get('[data-testid="personal-zalo-complaint-cases"]').setValue(true)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()

  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, {
    metadata: JSON.stringify({ complaint_cases: true }),
  })
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
})

it.each([
  { requestFails: false, message: en.personal_zalo_handover_no_groups },
  { requestFails: true, message: en.complaint_stream_groups_load_error },
])('explains empty complaint alert options (request fails = $requestFails)', async ({ requestFails, message }) => {
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation(async (url: string) => {
    if (url === tenant + '/crm/groups') {
      if (requestFails) throw new Error('offline')
      return { data: [] }
    }
    return get(url)
  })
  const { wrapper } = await mountPage(true)
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.complaint_settings_tab)!.trigger('click')
  await dialog.get('[data-testid="personal-zalo-complaint-cases"]').setValue(true)
  await dialog.get('[data-testid="complaint-stream-add"]').trigger('click')
  await flushPromises()

  expect(dialog.get(field(en.complaint_stream_group)).attributes('no-data-text')).toBe(message)
})

it.each([
  ['personal_zalo_import', 'personal-zalo'],
  ['zalo_oa', 'zalo-oa'],
] as const)('saves and clears independent Zalo recipients for %s', async (channelType, prefix) => {
  storedChannel = {
    ...personal,
    channel_type: channelType,
    metadata: JSON.stringify({
      ...originalMetadata,
      staff_request_zalo_recipient: { kind: 'staff', id: 'no-longer-listed' },
    }),
  }
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/crm/groups')) return { data: [{
      id: 'tech-group', name: 'Technical support', channel_id: oa.id, zalo_group_id: '100',
      channel: { ...oa, name: 'Support OA' },
    }] }
    if (url.endsWith('/zalo-whitelist')) return { data: [{
      id: 'staff', name: 'An', zalo_user_id: '123', status: 'active', channel_id: oa.id, channel: oa,
    }] }
    return get(url)
  })
  const { wrapper } = await mountPage(true)

  async function openGroups() {
    await wrapper.get(editButton).trigger('click')
    const dialog = wrapper.get('[role="dialog"]')
    await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.zalo_group_settings_tab)!.trigger('click')
    await flushPromises()
    return dialog
  }

  const staffField = `[data-testid="${prefix}-staff-request-recipient"]`
  const aiField = `[data-testid="${prefix}-ai-failure-recipient"]`
  const summaryField = `[data-testid="${prefix}-session-issue-recipient"]`
  const dialog = await openGroups()
  const staffSelect = dialog.get<HTMLSelectElement>(staffField)
  expect(staffSelect.attributes('aria-label')).toBe(en.staff_request_recipient_label)
  expect(dialog.get(aiField).attributes('aria-label')).toBe(en.ai_failure_recipient_label)
  expect(dialog.get(summaryField).attributes('aria-label')).toBe(en.session_issue_recipient_label)
  const unavailableOption = staffSelect.get<HTMLOptionElement>('option[value="staff:no-longer-listed"]')
  expect(unavailableOption.element.disabled).toBe(true)
  expect(unavailableOption.text()).toBe(en.zalo_event_recipient_unavailable)
  expect(staffSelect.element.value).toBe('staff:no-longer-listed')

  await staffSelect.setValue('staff:staff')
  await dialog.get(aiField).setValue('group:tech-group')
  await dialog.get(summaryField).setValue('none')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { metadata: expect.any(String) })
  expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({
    staff_request_zalo_recipient: { kind: 'staff', id: 'staff' },
    ai_failure_zalo_recipient: { kind: 'group', id: 'tech-group' },
    chat_memory_issue_zalo_recipient: { kind: 'none' },
  })

  const reopened = await openGroups()
  expect(reopened.get<HTMLSelectElement>(staffField).element.value).toBe('staff:staff')
  expect(reopened.get<HTMLSelectElement>(aiField).element.value).toBe('group:tech-group')
  expect(reopened.get<HTMLSelectElement>(summaryField).element.value).toBe('none')
  await reopened.get(aiField).setValue('inherit')
  await reopened.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledTimes(2)
  expect(JSON.parse(api.put.mock.calls[1]![1].metadata)).toEqual({ ai_failure_zalo_recipient: null })
})

describe('session timeout message', () => {
  const defaults = {
    session_keyword: 'chào bull', session_end_keyword: 'tạm biệt', session_welcome_message: 'Chào bạn',
    session_goodbye_message: 'Phiên hỗ trợ đã kết thúc.', session_timeout_minutes: 30, session_timeout_message: 'Nếu bạn không cần mình hỗ trợ gì thêm',
  }
  beforeEach(() => {
    const get = api.get.getMockImplementation()!
    api.get.mockImplementation((url: string) => url === tenant + '/channels/session-defaults' ? Promise.resolve({ data: defaults }) : get(url))
  })

  async function openSessionTab() {
    const { wrapper } = await mountPage(true)
    await wrapper.get(editButton).trigger('click')
    await flushPromises()
    const dialog = wrapper.get('[role="dialog"]')
    await dialog.findAll('button[role="tab"]').find(tab => tab.text() === en.chatbot_session)!.trigger('click')
    return dialog
  }
  const save = async (dialog: ReturnType<Awaited<ReturnType<typeof mountPage>>['wrapper']['get']>) => {
    await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
    await flushPromises()
  }

  it('is on by default for Zalo OA, shows the default text, and saves an edited message', async () => {
    storedChannel = { ...personal, channel_type: 'zalo_oa', name: 'Zalo OA', metadata: '{}' }
    const dialog = await openSessionTab()
    expect(dialog.get<HTMLInputElement>('[data-testid="session-timeout-notice"]').element.checked).toBe(true)
    const message = dialog.get<HTMLInputElement>(field(en.session_timeout_message))
    expect(message.element.value).toBe('')
    expect(message.attributes('placeholder')).toBe(defaults.session_timeout_message)
    expect(dialog.get(field(en.session_goodbye)).attributes('placeholder')).toBe(defaults.session_goodbye_message)
    await message.setValue('Em xin phép đóng phiên ạ')
    await save(dialog)
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ session_timeout_message: 'Em xin phép đóng phiên ạ' })
  })

  it('says what an empty start keyword does on each channel', async () => {
    storedChannel = { ...personal, channel_type: 'zalo_oa', name: 'Zalo OA', metadata: '{}' }
    const hint = async () => (await openSessionTab()).get(field(en.session_keyword)).attributes('hint')
    expect(await hint()).toBe(`${en.session_keyword_hint} ${en.session_keyword_empty_default}`)
    storedChannel = { ...personal, metadata: '{}' }
    expect(await hint()).toBe(`${en.session_keyword_hint} ${en.session_keyword_empty_personal}`)
  })

  it('needs no keyword on an OA either once the shared rules are on for everyone', async () => {
    defaults.session_keyword = ''
    storedChannel = { ...personal, channel_type: 'zalo_oa', name: 'Zalo OA', metadata: '{}' }
    const dialog = await openSessionTab()
    defaults.session_keyword = 'chào bull'
    expect(dialog.get(field(en.session_keyword)).attributes('hint')).toContain(en.session_keyword_empty_open)
    expect(dialog.get(field(en.session_keyword)).attributes('placeholder')).toBeUndefined()
  })

  it('turns the OA message off without touching other settings', async () => {
    storedChannel = { ...personal, channel_type: 'zalo_oa', name: 'Zalo OA', metadata: '{}' }
    const dialog = await openSessionTab()
    await dialog.get('[data-testid="session-timeout-notice"]').setValue(false)
    expect(dialog.find(field(en.session_timeout_message)).exists()).toBe(false)
    await save(dialog)
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ session_timeout_notice: false })
  })

  it('is off by default for personal Zalo and hides misleading defaults', async () => {
    const dialog = await openSessionTab()
    const toggle = dialog.get<HTMLInputElement>('[data-testid="session-timeout-notice"]')
    expect(toggle.element.checked).toBe(false)
    expect(dialog.find(field(en.session_timeout_message)).exists()).toBe(false)
    expect(dialog.get(field(en.session_keyword)).attributes('placeholder')).toBeUndefined()
    expect(dialog.get(field(en.session_welcome)).attributes('placeholder')).toBeUndefined()
    await toggle.setValue(true)
    await save(dialog)
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ session_timeout_notice: true })
  })

  const quiet = '[data-testid="colleague-quiet"]', minutes = '[data-testid="colleague-quiet-minutes"]'

  it.each(['zalo_oa', 'personal_zalo_import'])('is off until the channel turns it on: %s', async (channelType) => {
    storedChannel = { ...personal, channel_type: channelType, metadata: '{}' }
    const dialog = await openSessionTab()
    expect(dialog.get<HTMLInputElement>(quiet).element.checked).toBe(false)
    expect(dialog.find(minutes).exists()).toBe(false)
    await dialog.get(quiet).setValue(true)
    expect(dialog.get<HTMLInputElement>(minutes).element.value).toBe('30')
    await save(dialog)
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ colleague_quiet_minutes: 30 })
  })

  it('has no place in an Internbot channel, which answers no customer itself', async () => {
    storedChannel = { ...personal, metadata: JSON.stringify({ chatbot_mode: 'internbot', colleague_quiet_minutes: 15 }) }
    const dialog = await openSessionTab()
    expect(dialog.find(quiet).exists()).toBe(false)
    expect(dialog.find(minutes).exists()).toBe(false)
    await dialog.get(field(en.session_keyword)).setValue('bot')
    await save(dialog)
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ session_keyword: 'bot' })
  })

  it('keeps the minutes set, takes only whole ones, and turns off with 0', async () => {
    storedChannel = { ...personal, channel_type: 'zalo_oa', metadata: JSON.stringify({ colleague_quiet_minutes: 15 }) }
    const dialog = await openSessionTab()
    expect(dialog.get<HTMLInputElement>(minutes).element.value).toBe('15')
    for (const wrong of ['0', '1.5', '181', '']) {
      await dialog.get(minutes).setValue(wrong)
      await save(dialog)
      expect(api.put).not.toHaveBeenCalled()
      expect(dialog.text()).toContain('Enter a whole number from 1 to')
    }
    await dialog.get(quiet).setValue(false)
    await save(dialog)
    expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ colleague_quiet_minutes: 0 })
  })
})

it('creates an Internbot channel in setup mode before connecting Zalo', async () => {
  api.post.mockReset().mockResolvedValueOnce({ data: { ...personal, id: 'new-internbot' } })
  const { wrapper } = await mountPage(false, true, undefined, 'admin')
  await wrapper.findAll('button').find(button => button.text() === en.connect_channel)!.trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.findComponent(PersonalZaloBotModePicker).exists()).toBe(false)
  await dialog.get(field(en.sync_files)).setValue(true)
  await dialog.get(field(en.channel_type)).setValue('personal_zalo_import')
  dialog.getComponent(PersonalZaloBotModePicker).vm.$emit('update:modelValue', 'internbot')
  await dialog.get(field(en.sync_interval)).setValue('30')
  const storageSwitch = dialog.get<HTMLInputElement>(field(en.sync_files))
  expect(storageSwitch.element.checked).toBe(false)
  await storageSwitch.setValue(true)
  await dialog.get(field(en.channel_name)).setValue('Intern account')
  await dialog.findAll('button').find(button => button.text() === en.create_personal_zalo)!.trigger('click')
  await flushPromises()

  expect(api.post).toHaveBeenCalledExactlyOnceWith(tenant + '/channels', {
    name: 'Intern account', channel_type: 'personal_zalo_import', credentials: {},
    metadata: JSON.stringify({ sync_scope: 'all', sync_interval: 30, sync_files: true, chatbot_mode: 'internbot' }),
  })
})

it('saves and clears personal import settings independently', async () => {
  const { wrapper } = await mountPage(false)
  await wrapper.get(editButton).trigger('click')
  let dialog = wrapper.get('[role="dialog"]')
  expect(dialog.get<HTMLSelectElement>(field(en.sync_interval)).element.value).toBe('gateway')
  await dialog.get(field(en.sync_interval)).setValue('30')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenNthCalledWith(1, channelPath, { metadata: JSON.stringify({ sync_interval: 30 }) })

  await wrapper.get(editButton).trigger('click')
  dialog = wrapper.get('[role="dialog"]')
  await dialog.get(field(en.sync_interval)).setValue('gateway')
  await dialog.get(field(en.sync_files)).setValue(true)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenNthCalledWith(2, channelPath, { metadata: JSON.stringify({ sync_interval: null, sync_files: true }) })

  await wrapper.get(editButton).trigger('click')
  dialog = wrapper.get('[role="dialog"]')
  await dialog.get(field(en.sync_files)).setValue(false)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenNthCalledWith(3, channelPath, { metadata: JSON.stringify({ sync_files: false }) })
})

it('labels both Zalo card modes and uses the gateway for a personal channel sync', async () => {
  api.post.mockReset().mockResolvedValue({ data: { state: {} } })
  const { wrapper } = await mountPage(false, true, undefined, 'admin')
  expect(wrapper.findAll('span').filter(label => label.text() === en.personal_zalo_bot_mode)).toHaveLength(2)
  expect(wrapper.findAllComponents(PersonalZaloBotModePicker)).toHaveLength(1)

  await wrapper.findAll('button').find(button => button.text() === en.sync_now)!.trigger('click')
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text() === en.test_connection)!.trigger('click')
  await flushPromises()
  expect(api.post.mock.calls).toEqual([
    [channelPath + '/personal-zalo-gateway/sync'],
    [channelPath + '/test'],
  ])
  expect(wrapper.vm.$route.path).toBe('/tenant/channels')
})

it('switches modes from a personal Zalo card without opening the editor or enabling the bot', async () => {
  storedChannel.metadata = JSON.stringify({ ...originalMetadata, supervisor_group_id: '101' })
  const { wrapper, channelStore } = await mountPage(false, true, undefined, 'admin')
  const picker = wrapper.getComponent(PersonalZaloBotModePicker)
  expect(picker.props('compact')).toBe(true)
  expect(picker.props('modelValue')).toBe('chatbot')

  await picker.get('button[value="internbot"]').trigger('click')
  picker.vm.$emit('update:modelValue', 'internbot')
  await flushPromises()

  expect(wrapper.vm.$route.path).toBe('/tenant/channels')
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  expect(api.put).toHaveBeenNthCalledWith(1, channelPath, {
    auto_reply_enabled: false,
    metadata: JSON.stringify({ chatbot_mode: 'internbot', internbot_enabled: false }),
  })
  expect(picker.props('modelValue')).toBe('internbot')
  expect(JSON.parse(channelStore.channels[0]!.metadata)).toMatchObject({
    supervisor_group_id: '101', account_owners: ['keep'],
  })

  picker.vm.$emit('update:modelValue', 'chatbot')
  await flushPromises()
  expect(api.put).toHaveBeenNthCalledWith(2, channelPath, {
    auto_reply_enabled: false,
    metadata: JSON.stringify({ chatbot_mode: 'chatbot', internbot_enabled: false }),
  })
  expect(picker.props('modelValue')).toBe('chatbot')
  expect(channelStore.channels[0]!.auto_reply_enabled).toBe(false)
})

it('retains the saved mode when the inline update fails', async () => {
  api.put.mockRejectedValueOnce(new Error('update failed'))
  const { wrapper, channelStore } = await mountPage(false, true, undefined, 'owner')
  const picker = wrapper.getComponent(PersonalZaloBotModePicker)
  picker.vm.$emit('update:modelValue', 'internbot')
  await flushPromises()

  expect(picker.props('modelValue')).toBe('chatbot')
  expect(picker.props('disabled')).toBe(false)
  expect(channelStore.channels[0]!.auto_reply_enabled).toBe(true)
  expect(wrapper.text()).toContain(en.personal_zalo_bot_mode_update_failed)
})

it('keeps the newly saved mode when an earlier channel list response arrives late', async () => {
  const { wrapper, channelStore } = await mountPage(false, true, undefined, 'admin')
  const staleChannel = { ...storedChannel }
  let finishEarlierList!: () => void
  api.get.mockImplementationOnce(() => new Promise(resolve => {
    finishEarlierList = () => resolve({ data: [staleChannel, oa] })
  }))
  const earlierList = channelStore.fetchChannels('tenant')

  const picker = wrapper.getComponent(PersonalZaloBotModePicker)
  picker.vm.$emit('update:modelValue', 'internbot')
  await flushPromises()
  finishEarlierList()
  await earlierList
  await flushPromises()

  expect(picker.props('modelValue')).toBe('internbot')
})

it.each([
  ['personal_zalo_import', 'member', true],
  ['personal_zalo_import', 'member', false],
  ['zalo_oa', 'admin', true],
])('does not show the card mode picker for %s with role %s and write permission %s', async (type, role, writable) => {
  storedChannel.channel_type = type
  const { wrapper } = await mountPage(false, writable, undefined, role)
  expect(wrapper.findComponent(PersonalZaloBotModePicker).exists()).toBe(false)
})

it('saves the mode change before exposing Internbot enablement', async () => {
  const { wrapper } = await mountPage(false, true, undefined, 'admin')
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  dialog.getComponent(PersonalZaloBotModePicker).vm.$emit('update:modelValue', 'internbot')
  await flushPromises()

  expect(dialog.text()).toContain(en.personal_zalo_internbot_save_mode_first)
  expect(dialog.find(field(en.personal_zalo_internbot_enable)).exists()).toBe(false)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { metadata: JSON.stringify({ chatbot_mode: 'internbot' }) })
  expect(wrapper.text()).toContain('Internbot')
  expect(wrapper.text()).toContain(en.personal_zalo_internbot_no_group_selected)
})

it('requires a current group and confirmation before enabling Internbot', async () => {
  storedChannel.metadata = JSON.stringify({ chatbot_mode: 'internbot' })
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string, params?: unknown) => url.endsWith('/personal-zalo/groups') ? Promise.resolve({ data: {
    status: 'ready', captured_at: '2026-11-27T03:15:00Z', total: 2,
    items: [{ id: '101', name: 'Supervisors' }, { id: '102', name: 'Supervisors' }],
  } }) : get(url, params))
  const { wrapper } = await mountPage(false, true, undefined, 'admin')
  await wrapper.get(editButton).trigger('click')
  await flushPromises()
  const dialog = wrapper.get('[role="dialog"]')
  const enableSwitch = dialog.get<HTMLInputElement>(field(en.personal_zalo_internbot_enable))
  expect(enableSwitch.element.disabled).toBe(true)
  const group = dialog.get(field(en.personal_zalo_internbot_group))
  expect(group.text()).toContain('Supervisors · 101')
  expect(group.text()).toContain('Supervisors · 102')
  expect(api.get).toHaveBeenCalledWith(channelPath + '/personal-zalo/groups', { params: expect.objectContaining({ refresh: true }) })

  await group.setValue('102')
  expect(enableSwitch.element.disabled).toBe(true)
  await dialog.get(field(en.personal_zalo_internbot_confirm_group)).setValue(true)
  expect(enableSwitch.element.disabled).toBe(false)
  await enableSwitch.setValue(true)
  await group.setValue('101')
  expect(enableSwitch.element.checked).toBe(false)
  expect(enableSwitch.element.disabled).toBe(true)
  await dialog.get(field(en.personal_zalo_internbot_confirm_group)).setValue(true)
  await enableSwitch.setValue(true)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()

  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { metadata: expect.any(String) })
  expect(JSON.parse(api.put.mock.calls[0]![1].metadata)).toEqual({ supervisor_group_id: '101', internbot_enabled: true })
})

it('allows pausing Internbot when the existing supervisor binding becomes unavailable', async () => {
  storedChannel.metadata = JSON.stringify({ chatbot_mode: 'internbot', supervisor_group_id: '102', internbot_enabled: true })
  const get = api.get.getMockImplementation()!
  api.get.mockImplementation((url: string) => url.endsWith('/personal-zalo/groups') ? Promise.resolve({ data: {
    status: 'ready', total: 1, items: [{ id: '102', name: 'Supervisors' }], supervisor_available: false,
  } }) : get(url))
  const { wrapper } = await mountPage(false, true, undefined, 'admin')
  await wrapper.get(editButton).trigger('click')
  await flushPromises()
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.get('[role="status"]').text()).toBe(en.personal_zalo_internbot_group_unavailable)
  const enableSwitch = dialog.get<HTMLInputElement>(field(en.personal_zalo_internbot_enable))
  expect(enableSwitch.element.disabled).toBe(false)
  await enableSwitch.setValue(false)
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()

  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { metadata: JSON.stringify({ internbot_enabled: false }) })
})

it('keeps the edit dialog open with the original draft after a validation error', async () => {
  const { wrapper } = await mountPage(true)
  api.put.mockRejectedValueOnce({ isAxiosError: true, response: { data: { details: 'Session keywords must differ.' } } })
  await wrapper.get(editButton).trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.get(field(en.channel_name)).setValue('New name')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(dialog.get('[role="alert"]').text()).toBe('Session keywords must differ.')
  expect((dialog.get(field(en.channel_name)).element as HTMLInputElement).value).toBe('New name')
})


it('keeps newer settings on the server when saving only a name change', async () => {
  const { wrapper } = await mountPage(true)
  await wrapper.get(editButton).trigger('click')
  storedChannel.metadata = JSON.stringify({ ...originalMetadata, session_keyword: 'Newer session keyword' })
  const dialog = wrapper.get('[role="dialog"]')
  await dialog.get(field(en.channel_name)).setValue('New name')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledExactlyOnceWith(channelPath, { name: 'New name' })
  expect(JSON.parse(storedChannel.metadata).session_keyword).toBe('Newer session keyword')
})

it('only exposes the edit button for the channel loaded for the current URL', async () => {
  const get = api.get.getMockImplementation()!
  let respond!: (value: { data: Channel }) => void
  const pending = new Promise<{ data: Channel }>((resolve) => { respond = resolve })
  api.get.mockImplementation((url: string) => url === channelPath ? pending : get(url))

  const { wrapper } = await mountPage(true, true, { ...personal, id: 'previous' })
  expect(wrapper.find(editButton).exists()).toBe(false)

  respond({ data: personal })
  await flushPromises()
  expect(wrapper.find(editButton).exists()).toBe(true)
})

it('keeps OA details and history when personal Zalo requests finish after navigation', async () => {
  const get = api.get.getMockImplementation()!
  const personalHistory = { data: { data: [{
    id: 'personal-log', created_at: '2026-11-26T15:19:00Z', action: 'import.personal_zalo.error',
    detail: 'Personal Zalo import', error_message: 'invalid Messenger journey input',
  }], total: 1 } }
  const oaHistory = { data: { data: [{
    id: 'oa-log', created_at: '2026-11-26T15:20:00Z', action: 'sync.completed', detail: 'OA sync',
  }], total: 1 } }
  let finishPersonalHistory!: (response: typeof personalHistory) => void
  const latePersonalHistory = new Promise<typeof personalHistory>((resolve) => { finishPersonalHistory = resolve })
  const gateway = { data: { gateway_configured: true, gateway_reachable: true, account_exists: true, account: { id: 'personal-account', status: 'connected' } } }
  let finishPersonalSync!: (response: typeof gateway) => void
  api.post.mockReset().mockReturnValue(new Promise<typeof gateway>((resolve) => { finishPersonalSync = resolve }))
  const oaPath = tenant + '/channels/oa'
  api.get.mockImplementation((url: string) => {
    if (url === channelPath + '/sync-history') return latePersonalHistory
    if (url === channelPath + '/personal-zalo-gateway') return Promise.resolve(gateway)
    if (url === oaPath) return Promise.resolve({ data: { ...personal, ...oa, name: 'Zalo OA' } })
    if (url === oaPath + '/sync-history') return Promise.resolve(oaHistory)
    return get(url)
  })

  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:tenantId/channels/:channelId', component: ChannelDetail }],
  })
  await router.push('/tenant/channels/personal')
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  const pinia = createPinia()
  useAuthStore(pinia).tenantPerms = { role: 'member', permissions: { channels: 'rw' } }
  const wrapper = mount(App, {
    global: {
      plugins: [pinia, router, i18n],
      stubs: { ...stubs, DefaultLayout: { template: '<main><slot /></main>' } },
    },
  })
  unmount = () => wrapper.unmount()
  await flushPromises()
  expect(api.get).toHaveBeenCalledWith(channelPath + '/sync-history', expect.anything())
  const syncButton = wrapper.findAll('button').find(button => button.text() === en.sync_now)
  expect(syncButton).toBeDefined()
  await syncButton!.trigger('click')
  expect(api.post).toHaveBeenCalledOnce()
  await router.push('/tenant/channels/oa')
  await flushPromises()
  expect(wrapper.get('h1').text()).toBe('Zalo OA')
  expect(wrapper.text()).toContain('OA sync')

  finishPersonalHistory(personalHistory)
  finishPersonalSync(gateway)
  await flushPromises()
  expect(wrapper.get('h1').text()).toBe('Zalo OA')
  expect(wrapper.text()).toContain('OA sync')
  expect(wrapper.text()).not.toContain('invalid Messenger journey input')
})

it('renders the segmented bot mode toggle cleanly on both channel cards and the edit dialog', async () => {
  const { wrapper } = await mountPage(false, true, undefined, 'admin')

  const row = wrapper.get('.bot-mode-row--personal')
  expect(row.find('.bot-mode-row__label').exists()).toBe(true)
  expect(row.find('.bot-mode-row__status').exists()).toBe(true)

  const cardPicker = row.getComponent(PersonalZaloBotModePicker)
  const cardToggle = cardPicker.get('.bot-mode-toggle')
  expect(cardToggle.classes()).toContain('bot-mode-toggle--compact')
  expect(cardToggle.attributes('variant')).toBe('text')
  const cardButtons = cardPicker.findAll('button.bot-mode-option')
  expect(cardButtons).toHaveLength(2)
  expect(cardButtons[0]!.attributes('rounded')).toBe('md')
  expect(cardButtons[0]!.classes()).toContain('bot-mode-option--active')
  expect(cardButtons[1]!.classes()).not.toContain('bot-mode-option--active')

  await wrapper.get(editButton).trigger('click')
  const dialogPicker = wrapper.get('[role="dialog"]').getComponent(PersonalZaloBotModePicker)
  const dialogToggle = dialogPicker.get('.bot-mode-toggle')
  expect(dialogToggle.classes()).not.toContain('bot-mode-toggle--compact')
  expect(dialogToggle.attributes('variant')).toBe('text')
  expect(dialogPicker.get('button[value="chatbot"]').classes()).toContain('bot-mode-option--active')
})

it.each(['.channel-name', '.channel-status', '.channel-actions'])('opens settings in one click on %s without navigating', async selector => {
  const { wrapper, router } = await mountPage(false)
  await wrapper.get(selector).trigger('click')
  await flushPromises()
  expect(wrapper.findAll('[role="dialog"]')).toHaveLength(1)
  expect(wrapper.get('.channel-editor__name').text()).toBe(personal.name)
  expect(router.currentRoute.value.path).toBe('/tenant/channels')
  expect(api.put).not.toHaveBeenCalled()
})

it('keeps channel controls independent and the details route available', async () => {
  const { wrapper, router } = await mountPage(false)
  await wrapper.get('.channel-card input[type="checkbox"]').trigger('click')
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  await wrapper.get('.channel-details').trigger('click')
  await flushPromises()
  expect(router.currentRoute.value.path).toBe('/tenant/channels/personal')
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
})

it('routes a read-only card to details without opening settings', async () => {
  const { wrapper, router } = await mountPage(false, false)
  await wrapper.get('.channel-name').trigger('click')
  await flushPromises()
  expect(router.currentRoute.value.path).toBe('/tenant/channels/personal')
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
})

it.each([false, true])('uses the gateway photo in settings when the channel has none (detail = %s)', async detail => {
  const get = api.get.getMockImplementation()!
  const photo = 'https://example.org/account.png'
  api.get.mockImplementation(async (url: string) => url.endsWith('/personal-zalo-gateway')
    ? { data: { gateway_configured: true, gateway_reachable: true, account_exists: true, account: { status: 'connected', avatar_url: photo } } }
    : get(url))
  const { wrapper } = await mountPage(detail)
  await wrapper.get(editButton).trigger('click')
  await flushPromises()
  expect(wrapper.get('[role="dialog"]').getComponent(ChannelAvatar).props('avatarUrl')).toBe(photo)
})

it('updates the open editor photo without resetting the draft when the channel list refreshes', async () => {
  storedChannel.avatar_url = 'https://example.org/old.png'
  const { wrapper } = await mountPage(false)
  await wrapper.get('.channel-name').trigger('click')
  const dialog = wrapper.get('[role="dialog"]')
  const input = dialog.get<HTMLInputElement>(field(en.channel_name))
  await input.setValue('Unsaved name')
  storedChannel.avatar_url = 'https://example.org/new.png'
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  try {
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(dialog.getComponent(ChannelAvatar).props('avatarUrl')).toBe(storedChannel.avatar_url)
    expect(input.element.value).toBe('Unsaved name')
  } finally {
    hidden.mockRestore()
  }
})

it('hides cached cards and closes their settings when changing tenants', async () => {
  const { wrapper, router } = await mountPage(false)
  await wrapper.get('.channel-name').trigger('click')
  expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
  await router.push('/other/channels')
  await flushPromises()
  expect(wrapper.find('.channel-card').exists()).toBe(false)
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
})

it('offers a retry instead of showing an empty channel list on failure', async () => {
  api.get.mockRejectedValueOnce(new Error('offline'))
  const { wrapper } = await mountPage(false)
  expect(wrapper.text()).not.toContain(en.no_chat_channels)
  await wrapper.get('.channel-list-retry').trigger('click')
  await flushPromises()
  expect(wrapper.findAll('.channel-card')).toHaveLength(2)
  expect(wrapper.find('.channel-list-retry').exists()).toBe(false)
})

it.each([
  ['member', false, false],
  ['member', true, false],
  ['admin', true, true],
] as const)('checks channel actions independently for %s with edit=%s', async (role, edit, canDelete) => {
  const { wrapper, channelStore } = await mountPage(false, edit, undefined, role)
  channelStore.channels = [{ ...personal, channel_type: 'zalo_oa', last_sync_status: 'error' }]
  await flushPromises()
  expect(wrapper.get('.channel-card').text().includes(en.reauth)).toBe(edit)
  expect(wrapper.find('.channel-card v-menu').exists()).toBe(canDelete)
})

it.each(['tenant', 'other'])('uses a listed Zalo photo only for the current tenant (cache = %s)', async tenantId => {
  const { wrapper, channelStore } = await mountPage(true)
  const photo = 'https://example.org/listed.png'
  channelStore.channels = [{ ...personal, tenant_id: tenantId, avatar_url: photo }]
  await wrapper.get(editButton).trigger('click')
  await flushPromises()
  const avatar = wrapper.get('[role="dialog"]').getComponent(ChannelAvatar)
  expect(avatar.props('avatarUrl') || '').toBe(tenantId === 'tenant' ? photo : '')
})

it('replaces the Pancake token of a Shopee channel without keeping or showing it', async () => {
  storedChannel = { ...personal, channel_type: 'shopee', external_id: 'spo_1' }
  const { wrapper, channelStore } = await mountPage(true)
  await wrapper.get('button[aria-label="' + en.edit_channel + '"]').trigger('click')
  await flushPromises()
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.get<HTMLInputElement>(`[aria-label="${en.pancake_page_id}"]`).element.value).toBe('spo_1')
  await dialog.get(`[aria-label="${en.pancake_page_token_new}"]`).setValue(' new-token ')
  await dialog.findAll('button').find(button => button.text() === en.save_settings)!.trigger('click')
  await flushPromises()
  expect(api.put).toHaveBeenCalledWith(channelPath, { page_access_token: 'new-token' })
  expect(JSON.stringify(channelStore.channels) + JSON.stringify(channelStore.currentChannel?.name)).not.toContain('new-token')
})

it('keeps the Pancake token field away from other channels', async () => {
  const { wrapper } = await mountPage(true)
  await wrapper.get('button[aria-label="' + en.edit_channel + '"]').trigger('click')
  await flushPromises()
  expect(wrapper.find(`[aria-label="${en.pancake_page_token_new}"]`).exists()).toBe(false)
})

it.each([['instagram', 'igo_'], ['shopee', 'spo_']])('connects %s with its Pancake Page ID and token', async (type, prefix) => {
  api.post.mockReset().mockRejectedValueOnce({ isAxiosError: true, response: { data: { error: 'pancake_page_invalid' } } }).mockResolvedValue({ data: { id: 'new' } })
  const { wrapper } = await mountPage(false)
  const page = wrapper.vm as unknown as { showDialog: boolean; newChannel: { channel_type: string } }
  page.newChannel.channel_type = type
  page.showDialog = true
  await flushPromises()
  const dialog = wrapper.get('[role="dialog"]')
  expect(dialog.text()).not.toContain(en.personal_zalo_note)
  expect(dialog.get(`[aria-label="${en.pancake_page_id}"]`).attributes('placeholder')).toBe(prefix + '…')
  await dialog.get(`[aria-label="${en.channel_name}"]`).setValue('Shop')
  await dialog.get(`[aria-label="${en.pancake_page_id}"]`).setValue(prefix + '1')
  await dialog.get(`[aria-label="${en.pancake_page_token}"]`).setValue('token')
  const create = dialog.findAll('button').find(button => button.text() === en.create)!
  await create.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain(en.pancake_err_page.replace('{prefix}', prefix))
  await create.trigger('click')
  await flushPromises()
  expect(api.post).toHaveBeenLastCalledWith(tenant + '/channels', expect.objectContaining({ channel_type: type, name: 'Shop', credentials: { page_id: prefix + '1', page_access_token: 'token' } }))
  expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
})
