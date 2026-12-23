// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ChannelLabel from '../components/channels/ChannelLabel.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import { useChannelStore } from '../stores/channels'
import { avatarInitials, avatarTone, mascots, safeAvatarUrl } from '../utils/avatar'

const api = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const photo = 'https://cdn.example.com/bibiai.jpg'
const channels = [
  { id: 'pz', tenant_id: 't1', name: 'Bibiai', channel_type: 'personal_zalo_import', avatar_url: photo },
  { id: 'oa', tenant_id: 't1', name: 'BBI', channel_type: 'zalo_oa' },
]
const stubs = {
  VIcon: { props: ['icon'], template: '<i>{{ icon }}<slot /></i>' },
  VAvatar: { template: '<span><slot /></span>' },
  VImg: { props: ['src'], template: '<img :src="src">' },
}

beforeEach(() => {
  setActivePinia(createPinia())
  api.get.mockReset().mockResolvedValue({ data: channels })
})

describe('IdentityAvatar', () => {
  it('shows the photo, then initials when it breaks, then the new photo when the URL changes', async () => {
    const wrapper = mount(IdentityAvatar, { props: { name: 'Nguyễn Mạnh Cường', src: photo }, global: { stubs } })
    await wrapper.get('img').trigger('error')
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).toBe('NC')
    await wrapper.setProps({ src: `${photo}?v=2` })
    expect(wrapper.get('img').attributes('src')).toBe(`${photo}?v=2`)
  })

  it.each(['', '?', null])('shows a person icon when the name is %j', name => {
    const wrapper = mount(IdentityAvatar, { props: { name }, global: { stubs } })
    expect(wrapper.text()).toBe('mdi-account')
  })

  it('uses one letter when tiny and never loads an unsafe photo', () => {
    const wrapper = mount(IdentityAvatar, { props: { name: 'Bbi - Châu', size: 18, src: 'javascript:alert(1)' }, global: { stubs } })
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).toBe('C')
  })

  it('shares one set of rules for initials, colors and photo URLs', () => {
    expect(avatarInitials('Bbi - Châu')).toBe('BC')
    expect(avatarInitials('(BOD)')).toBe('B')
    expect(avatarInitials('Kế toán 2')).toBe('K2')
    expect(avatarInitials('Kế toán 2', 1)).toBe('T')
    expect(avatarTone('Kế toán 2')).toBe(avatarTone(' Kế toán 2 '))
    expect(safeAvatarUrl(` ${photo} `)).toBe(photo)
    expect(safeAvatarUrl('http://cdn.example.com/a.jpg')).toBe('')
    expect(safeAvatarUrl('https://user:pass@cdn.example.com/a.jpg')).toBe('')
  })

  it('resolves the avatar a system user chose: a mascot or an uploaded photo', () => {
    expect(mascots.length).toBeGreaterThan(30)
    // The backend saves these names and refuses any other shape.
    for (const { name, url } of mascots) {
      expect(name).toMatch(/^[a-z0-9-]{1,40}$/)
      expect(safeAvatarUrl(`mascot:${name}`)).toBe(url)
    }
    expect(safeAvatarUrl('mascot:gone')).toBe('')
    const id = '0b8f7c3e-3d0e-4a53-9d8e-0c1f5a5e7b11'
    expect(safeAvatarUrl(`photo:${id}`)).toBe(`/api/v1/avatars/${id}`)
    expect(safeAvatarUrl('photo:../../profile')).toBe('')
  })
})

describe('channel photo and logo', () => {
  it('looks up type and photo by channel id, and follows the list as it loads', async () => {
    const wrapper = mount(ChannelLabel, { props: { channelId: 'pz', name: 'Bibiai' }, global: { stubs } })
    expect(wrapper.find('img').exists()).toBe(false)
    await useChannelStore().ensureChannels('t1')
    await flushPromises()
    expect(wrapper.get('img').attributes('src')).toBe(photo)
    expect(wrapper.text()).toContain('Bibiai')
  })

  it('names a channel by its bot kind when the list is not available', () => {
    const wrapper = mount(ChannelLabel, { props: { channelId: 'x', name: 'Trợ lý', channelType: 'internbot' }, global: { stubs } })
    expect(wrapper.getComponent(ChannelAvatar).props('channelType')).toBe('personal_zalo_import')
  })

  it('draws every channel option with its avatar and other options with an icon', async () => {
    await useChannelStore().ensureChannels('t1')
    const wrapper = mount(ChannelSelect, {
      props: { items: [{ title: 'Tất cả', value: '' }, { title: 'Bibiai', value: 'pz' }, { title: 'BBI', value: 'oa' }, { title: 'Email', value: 'mail', icon: 'mdi-email-outline' }] },
      global: { stubs: {
        ...stubs,
        VListItem: { template: '<li><slot name="prepend" /></li>' },
        VSelect: { props: ['items'], template: '<ul><slot v-for="item in items" name="item" :item="item" :props="{}" /></ul>' },
      } },
    })
    const rows = wrapper.findAll('li')
    expect(rows[0]!.text()).toBe('mdi-forum-outline')
    expect(rows[1]!.get('img').attributes('src')).toBe(photo)
    expect(rows[2]!.get('img').attributes('src')).toContain('zalo-logo')
    expect(rows[3]!.text()).toBe('mdi-email-outline')
  })

  it('still names a saved channel that is not in the options', async () => {
    await useChannelStore().ensureChannels('t1')
    const wrapper = mount(ChannelSelect, {
      props: { items: [] },
      // Vuetify hands the slot the bare value when no option matches it.
      global: { stubs: { ...stubs, VSelect: { template: '<div><p v-for="item in [\'pz\', \'gone\']"><slot name="selection" :item="item" /></p></div>' } } },
    })
    const fields = wrapper.findAll('p')
    expect(fields[0]!.get('img').attributes('src')).toBe(photo)
    expect(fields[0]!.text()).toBe('Bibiai')
    expect(fields[1]!.text()).toContain('gone')
    expect(fields[1]!.text()).not.toContain('mdi-forum-outline')
  })
})

describe('ensureChannels', () => {
  it('shares one request between callers and does not reload a loaded tenant', async () => {
    const store = useChannelStore()
    await Promise.all([store.fetchChannels('t1'), store.ensureChannels('t1'), store.ensureChannels('t1')])
    await store.ensureChannels('t1')
    expect(api.get).toHaveBeenCalledTimes(1)
    await store.ensureChannels('t2')
    expect(api.get).toHaveBeenLastCalledWith('/tenants/t2/channels')
  })

  it('ignores a late answer for a tenant the user already left', async () => {
    const store = useChannelStore()
    await store.ensureChannels('t1')
    let answer = (_: unknown) => {}
    api.get.mockReturnValueOnce(new Promise(resolve => { answer = resolve }))
    const left = store.ensureChannels('t2')
    await store.ensureChannels('t1')
    answer({ data: [{ id: 'z', tenant_id: 't2', name: 'Khác', channel_type: 'facebook' }] })
    await left
    expect(store.channels.map(channel => channel.id)).toEqual(['pz', 'oa'])
  })

  it('tries again after a failed load', async () => {
    api.get.mockRejectedValueOnce(new Error('offline'))
    const store = useChannelStore()
    await expect(store.ensureChannels('t1')).rejects.toThrow('offline')
    await store.ensureChannels('t1')
    expect(store.channels).toHaveLength(2)
  })
})
