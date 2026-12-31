// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { useTenantEvents } from '../composables/useTenantEvents'
import PermissionEditor from '../components/users/PermissionEditor.vue'
import Users from '../views/Users.vue'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
  updateRole: vi.fn(),
  fetchProfile: vi.fn().mockResolvedValue(undefined),
  fetchUsers: vi.fn().mockResolvedValue(undefined),
  authRole: 'admin',
  users: [
    { user_id: 'u-chau', name: 'Nguyễn Châu', email: 'chau@bbi.vn', role: 'member', permissions: '' },
    { user_id: 'u-minh', name: 'Trần Minh', email: 'minh@bbi.vn', role: 'member', permissions: '' },
  ] as Array<{ user_id: string, name: string, email: string, role: string, permissions: string, avatar?: string }>,
  channels: [
    { id: 'oa-1', name: 'Zalo OA BBI', channel_type: 'zalo_oa', external_id: 'oa-ext-1', is_active: true },
  ],
}))

vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 't1' } }),
}))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (k: string) => k }),
}))
vi.mock('../composables/useTenantEvents', () => ({
  useTenantEvents: vi.fn(),
}))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({
    user: { id: 'admin-1', avatar: 'mascot:panda' },
    tenantPerms: { role: mocks.authRole, permissions: '' },
    fetchProfile: mocks.fetchProfile,
  }),
}))
vi.mock('../stores/users', () => ({
  useUserStore: () => ({
    users: mocks.users,
    fetchUsers: mocks.fetchUsers,
    inviteUser: vi.fn(),
    updateRole: mocks.updateRole,
    removeUser: vi.fn(),
  }),
}))
vi.mock('../stores/channels', () => ({
  useChannelStore: () => ({
    channels: mocks.channels,
    fetchChannels: vi.fn().mockResolvedValue(undefined),
  }),
}))

describe('Users view Zalo whitelist mapping', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockImplementation(async (url: string) => {
      if (url.endsWith('/zalo-whitelist')) {
        return {
          data: [
            {
              id: 'wl-1',
              name: 'Bbi - Châu',
              zalo_user_id: '20003',
              avatar: 'https://s120.zadn.vn/chau.jpg',
              status: 'active',
              user_id: '',
              channel: { id: 'oa-1', name: 'Zalo OA BBI' },
            },
            {
              id: 'wl-2',
              name: 'Bbi - Minh',
              zalo_user_id: '20004',
              avatar: 'https://s120.zadn.vn/minh.jpg',
              status: 'active',
              user_id: 'u-minh',
              user_name: 'Trần Minh',
              user_email: 'minh@bbi.vn',
              channel: { id: 'oa-1', name: 'Zalo OA BBI' },
            },
          ],
        }
      }
      return { data: [] }
    })
    mocks.put.mockReset()
    mocks.post.mockReset()
    mocks.fetchUsers.mockClear()
    mocks.fetchProfile.mockClear()
  })

  it('draws each account with the avatar the API gives it, and the signed-in one with its current avatar', async () => {
    const users = mocks.users
    mocks.users = [
      { ...users[0]!, avatar: 'photo:0b8f7c3e-3d0e-4a53-9d8e-0c1f5a5e7b11' },
      { ...users[1]!, avatar: 'https://s120.zadn.vn/minh.jpg' },
      { ...users[0]!, user_id: 'admin-1', name: 'Quản trị', avatar: 'mascot:fox' },
    ]
    try {
      const wrapper = shallowMount(Users, {
        global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true, stubs: { IdentityAvatar: false } },
      })
      await flushPromises()
      const photoOf = (name: string) => wrapper.findAll('tr').find(row => row.text().includes(name))!.get('img').attributes('src')
      expect(photoOf('Nguyễn Châu')).toBe('/api/v1/avatars/0b8f7c3e-3d0e-4a53-9d8e-0c1f5a5e7b11')
      expect(photoOf('Trần Minh')).toBe('https://s120.zadn.vn/minh.jpg')
      expect(photoOf('Quản trị')).toContain('panda')
      wrapper.unmount()
    } finally {
      mocks.users = users
    }
  })

  it.each(['event', 'reconnect'])('updates the displayed Sales Admin 2 avatar on %s', async signal => {
    const oldAvatar = 'https://s120.zadn.vn/sales-admin-2-old.jpg'
    const newAvatar = 'https://s120.zadn.vn/sales-admin-2-new.jpg'
    const staff = {
      id: 'wl-sales-admin-2',
      name: 'Sales Admin 2',
      zalo_user_id: '20005',
      avatar: oldAvatar,
      status: 'active',
      user_id: 'u-minh',
      channel: { id: 'oa-1', name: 'Zalo OA BBI' },
    }
    mocks.get.mockResolvedValueOnce({ data: [staff] })
    const wrapper = shallowMount(Users, {
      global: {
        mocks: { $t: (k: string) => k },
        renderStubDefaultSlot: true,
        stubs: { IdentityAvatar: false },
      },
    })
    await flushPromises()
    const avatarSrc = () => wrapper.findAll('tr')
      .find(row => row.text().includes('Sales Admin 2'))?.get('img').attributes('src')
    expect(avatarSrc()).toBe(oldAvatar)

    mocks.get.mockResolvedValueOnce({ data: [{ ...staff, avatar: newAvatar }] })
    const [, onEvent, onConnected] = vi.mocked(useTenantEvents).mock.lastCall!
    if (signal === 'event') onEvent('zalo_whitelist_updated')
    else onConnected!()
    await flushPromises()

    expect(mocks.get).toHaveBeenCalledTimes(2)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/t1/zalo-whitelist')
    expect(avatarSrc()).toBe(newAvatar)
    // The link also decides the default avatar of the linked account.
    expect(mocks.fetchUsers).toHaveBeenCalledTimes(2)
    expect(mocks.fetchProfile).toHaveBeenCalledTimes(1)
    expect(mocks.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('lists active personal Zalo channels in the note, each with its own photo, and hides the note without any', async () => {
    const render = async () => {
      const wrapper = shallowMount(Users, {
        global: {
          mocks: { $t: (k: string) => k },
          renderStubDefaultSlot: true,
          stubs: { ChannelLabel: false, ChannelAvatar: false, VImg: { props: ['src'], template: '<img :src="src">' } },
        },
      })
      await flushPromises()
      return wrapper
    }
    expect((await render()).text()).not.toContain('users_whitelist_personal_zalo_note')

    const personal = { id: 'pz-1', name: 'Bibiai', channel_type: 'personal_zalo_import', external_id: 'pz', is_active: true, avatar_url: 'https://s120.zadn.vn/bibiai.jpg' }
    mocks.channels.push(personal, { ...personal, id: 'pz-off', name: 'Kênh đã tắt', is_active: false })
    try {
      const wrapper = await render()
      expect(wrapper.text()).toContain('users_whitelist_personal_zalo_note')
      expect(wrapper.text()).toContain('Bibiai')
      expect(wrapper.text()).not.toContain('Kênh đã tắt')
      expect(wrapper.find('img[src="https://s120.zadn.vn/bibiai.jpg"]').exists()).toBe(true)
    } finally {
      mocks.channels.splice(1)
    }
  })

  it('maps and unmaps a system user from the Zalo whitelist tab', async () => {
    mocks.put.mockResolvedValueOnce({
      data: { id: 'wl-1', user_id: 'u-chau', user_name: 'Nguyễn Châu', user_email: 'chau@bbi.vn' },
    }).mockResolvedValueOnce({
      data: { id: 'wl-1', user_id: '', user_name: '', user_email: '' },
    })

    const wrapper = shallowMount(Users, {
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    const vm = wrapper.vm as any

    expect(wrapper.find('[data-testid="whitelist-user-select-wl-1"]').exists()).toBe(true)
    await vm.mapWhitelistSystemUser(vm.whitelist[0], 'u-chau')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: 'u-chau' })
    expect(vm.whitelist[0].user_id).toBe('u-chau')

    // Clearing asks first; kept, the picker is drawn anew with the name still in it.
    const ask = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true)
    vi.stubGlobal('confirm', ask)
    const picker = () => wrapper.get('[data-testid="whitelist-user-select-wl-1"]').element
    const before = picker()
    await vm.mapWhitelistSystemUser(vm.whitelist[0], null)
    expect(vm.whitelist[0].user_id).toBe('u-chau')
    expect(picker()).not.toBe(before)
    await vm.mapWhitelistSystemUser(vm.whitelist[0], null)
    vi.unstubAllGlobals()
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: '' })
    expect(vm.whitelist[0].user_id).toBe('')
  })

  it('asks whose memories are on a Zalo before it goes to another account', async () => {
    mocks.put.mockRejectedValueOnce({ response: { status: 409, data: { error: 'memory_owner_unconfirmed', taught: 3 } } })
      .mockResolvedValueOnce({ data: { id: 'wl-2', user_id: 'u-chau', user_name: 'Nguyễn Châu', user_email: 'chau@bbi.vn' } })
    const wrapper = shallowMount(Users, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    const vm = wrapper.vm as any
    const linking = vm.mapWhitelistSystemUser(vm.whitelist[1], 'u-chau')
    await flushPromises()
    expect(vm.handover).toMatchObject({ zalo: 'Bbi - Minh', user: 'Nguyễn Châu', taught: 3 })
    vm.answerHandover(false)
    await linking
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/t1/zalo-whitelist/wl-2/user', { user_id: 'u-chau', same_person: false })
    expect(vm.whitelist[1].user_id).toBe('u-chau')

    // Closing the question links nothing.
    mocks.put.mockRejectedValueOnce({ response: { status: 409, data: { error: 'memory_owner_unconfirmed', taught: 3 } } })
    const calls = mocks.put.mock.calls.length
    const taken = vm.mapWhitelistSystemUser(vm.whitelist[1], 'u-minh')
    await flushPromises()
    vm.answerHandover(null)
    await taken
    expect(mocks.put).toHaveBeenCalledTimes(calls + 1)
    expect(vm.whitelist[1].user_id).toBe('u-chau')
  })

  it('maps whitelist staff from the system users tab and disables entries mapped to another user', async () => {
    mocks.put.mockResolvedValue({
      data: { id: 'wl-1', user_id: 'u-chau', user_name: 'Nguyễn Châu', user_email: 'chau@bbi.vn' },
    })

    const wrapper = shallowMount(Users, {
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    const vm = wrapper.vm as any

    const optionsForChau = vm.whitelistOptionsForUser('u-chau')
    expect(optionsForChau.find((o: any) => o.id === 'wl-2').disabled).toBe(true)
    expect(optionsForChau.find((o: any) => o.id === 'wl-1').disabled).toBe(false)

    await vm.updateUserWhitelistMappings('u-chau', ['wl-1'])
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: 'u-chau' })
    expect(vm.mappedWhitelistIdsForUser('u-chau')).toEqual(['wl-1'])

    // The small ✕ of a chip asks first.
    const ask = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true)
    vi.stubGlobal('confirm', ask)
    mocks.put.mockClear()
    await vm.updateUserWhitelistMappings('u-chau', [])
    expect(mocks.put).not.toHaveBeenCalled()
    expect(vm.mappedWhitelistIdsForUser('u-chau')).toEqual(['wl-1'])
    await vm.updateUserWhitelistMappings('u-chau', [])
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: '' })
    vi.unstubAllGlobals()
  })

  it('sends optional user_id when inviting or adding Zalo whitelist staff', async () => {
    mocks.post.mockResolvedValue({ data: { id: 'wl-new', verify_token: 'ABC123' } })
    const wrapper = shallowMount(Users, {
      global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.whitelistFormRef = { validate: vi.fn().mockResolvedValue({ valid: true }) }
    vm.whitelistForm = {
      name: 'Nguyễn Châu',
      zalo_user_id: '',
      mode: 'qr',
      selectedOA: 'oa-ext-1',
      user_id: 'u-chau',
    }
    await vm.addWhitelist()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/zalo-whitelist/invite', {
      name: 'Nguyễn Châu',
      channel_id: 'oa-1',
      user_id: 'u-chau',
    })
  })

  it('uses borderless plain inline pickers in tables and matches diacritic-insensitive search', async () => {
    const VAutocompleteStub = defineComponent({
      name: 'VAutocomplete',
      props: {
        modelValue: null,
        items: null,
        variant: String,
        density: String,
        placeholder: String,
        clearOnSelect: Boolean,
        singleLine: Boolean,
        menuProps: Object,
        customFilter: Function,
      },
      setup(props, { attrs }) {
        return () => h('div', {
          ...attrs,
          'data-variant': props.variant,
          'data-density': props.density,
          'data-placeholder': props.placeholder,
          'data-clear-on-select': String(props.clearOnSelect),
          'data-single-line': String(props.singleLine),
        })
      },
    })
    const wrapper = shallowMount(Users, {
      global: {
        mocks: { $t: (k: string) => k },
        renderStubDefaultSlot: true,
        stubs: { VAutocomplete: VAutocompleteStub, UserSelect: false },
      },
    })
    await flushPromises()
    const vm = wrapper.vm as any

    const userTabPicker = wrapper.get('[data-testid="user-whitelist-select-u-chau"]')
    expect(userTabPicker.attributes('data-variant')).toBe('plain')
    expect(userTabPicker.attributes('data-placeholder')).toBe('users_whitelist_pick_staff')
    expect(userTabPicker.attributes('data-clear-on-select')).toBe('true')
    expect(userTabPicker.attributes('data-single-line')).toBe('true')

    const whitelistTabPicker = wrapper.get('[data-testid="whitelist-user-select-wl-1"]')
    expect(whitelistTabPicker.attributes('data-variant')).toBe('plain')
    expect(whitelistTabPicker.attributes('data-placeholder')).toBe('users_whitelist_select_system_user')
    expect(whitelistTabPicker.attributes('data-single-line')).toBe('true')

    const modalPicker = wrapper.get('[data-testid="whitelist-create-user-select"]')
    expect(modalPicker.attributes('data-density')).toBeUndefined()

    const autocompletes = wrapper.findAllComponents(VAutocompleteStub)
    const userAutocomplete = autocompletes.find(c => c.attributes('data-testid') === 'user-whitelist-select-u-chau')!
    const wlAutocomplete = autocompletes.find(c => c.attributes('data-testid') === 'whitelist-user-select-wl-1')!
    expect(userAutocomplete.props('menuProps')).toMatchObject({ minWidth: 300 })
    expect(wlAutocomplete.props('menuProps')).toMatchObject({ minWidth: 300 })

    const opts = vm.whitelistOptionsForUser('u-chau')
    const wlFilter = userAutocomplete.props('customFilter') as any
    expect(wlFilter('', 'chau', { raw: opts[0] })).toBe(true)
    expect(wlFilter('', 'zalo oa bbi', { raw: opts[0] })).toBe(true)
    expect(wlFilter('', 'khong-khop', { raw: opts[0] })).toBe(false)

    const userOpts = wlAutocomplete.props('items') as any[]
    const userFilter = wlAutocomplete.props('customFilter') as any
    expect(userFilter('', 'nguyen chau', { raw: userOpts[0] })).toBe(true)
    expect(userFilter('', 'chau@bbi.vn', { raw: userOpts[0] })).toBe(true)
    expect(userFilter('', 'unknown', { raw: userOpts[0] })).toBe(false)
  })
})

it('lets only the Owner edit an Admin’s AI grants and preserves read access when enabling edit', async () => {
  const admin = { user_id: 'u-admin', name: 'Workspace Admin', email: 'admin@example.test', role: 'admin', permissions: '{"ai_engines":"r"}' }
  mocks.get.mockResolvedValue({ data: [] })
  mocks.updateRole.mockReset().mockResolvedValue(undefined)
  mocks.users.push(admin)
  const mountUsers = () => shallowMount(Users, {
    global: {
      mocks: { $t: (key: string) => key },
      renderStubDefaultSlot: true,
      stubs: { PermissionEditor: false },
    },
  })
  try {
    const unprivileged = mountUsers()
    expect(unprivileged.find('[data-testid="user-permissions-u-admin"]').exists()).toBe(false)
    unprivileged.unmount()

    mocks.authRole = 'owner'
    const owner = mountUsers()
    await owner.get('[data-testid="user-permissions-u-admin"]').trigger('click')
    const editor = owner.findAllComponents(PermissionEditor).find(each => each.props('role') === 'admin')!
    const row = editor.get('[data-testid="permission-ai_engines"]')
    expect(editor.find('[data-testid="permission-settings"]').exists()).toBe(false)
    const read = row.get<HTMLInputElement>('input[aria-label="AI Engines — view"]')
    const write = row.get<HTMLInputElement>('input[aria-label="AI Engines — edit"]')
    expect(read.element.checked).toBe(true)
    expect(write.element.checked).toBe(false)
    await write.setValue(true)
    await owner.get('[data-testid="save-user-permissions"]').trigger('click')
    expect(mocks.updateRole).toHaveBeenCalledWith('t1', admin.user_id, 'admin', JSON.stringify({
      ai_engines: 'rw', ai_agent_management: '', ai_configuration: '', sales_agent_management: '', personal_assistants: '', app_chat_telegram: '', second_brain: '',
    }))
    owner.unmount()
  } finally {
    mocks.authRole = 'admin'
    mocks.users.pop()
  }
})
