// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import Users from '../views/Users.vue'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn(),
  users: [
    { user_id: 'u-chau', name: 'Nguyễn Châu', email: 'chau@bbi.vn', role: 'member', permissions: '' },
    { user_id: 'u-minh', name: 'Trần Minh', email: 'minh@bbi.vn', role: 'member', permissions: '' },
  ],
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
    user: { id: 'admin-1' },
    tenantPerms: { role: 'admin', permissions: '' },
  }),
}))
vi.mock('../stores/users', () => ({
  useUserStore: () => ({
    users: mocks.users,
    fetchUsers: vi.fn().mockResolvedValue(undefined),
    inviteUser: vi.fn(),
    updateRole: vi.fn(),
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

    await vm.mapWhitelistSystemUser(vm.whitelist[0], null)
    expect(mocks.put).toHaveBeenLastCalledWith('/tenants/t1/zalo-whitelist/wl-1/user', { user_id: '' })
    expect(vm.whitelist[0].user_id).toBe('')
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
})
