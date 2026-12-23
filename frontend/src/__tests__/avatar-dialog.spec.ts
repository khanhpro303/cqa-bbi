// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AvatarDialog from '../components/profile/AvatarDialog.vue'
import { useAuthStore } from '../stores/auth'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }, photoToCanvas: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('../utils/photo', () => ({ photoToCanvas: mocks.photoToCanvas }))
vi.mock('vuetify', () => ({ useDisplay: () => ({ xs: false }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, te: (key: string) => key === 'avatar_err_image_too_large' }) }))

const cropped = new Blob(['jpeg'], { type: 'image/jpeg' })
const box = { template: '<div><slot /></div>' }
const stubs = {
  VDialog: box, VCard: box, VCardTitle: box, VCardText: box, VCardActions: box, VTabs: box, VAlert: box,
  VTab: { props: ['value'], template: '<button :data-tab="value"><slot /></button>' },
  VBtn: { props: ['disabled', 'loading'], template: '<button :disabled="disabled"><slot name="prepend" /><slot /></button>' },
  VSpacer: true, VDivider: true, VIcon: true, VProgressCircular: true,
  AvatarCropper: defineComponent({
    setup(_, { expose }) {
      expose({ result: async () => cropped })
      return () => h('div', { 'data-testid': 'cropper' })
    },
  }),
}

function open(user: { avatar?: string, zalo_avatar?: string }) {
  useAuthStore().user = { id: 'u1', email: 'a@bbi.vn', name: 'An', is_admin: false, language: 'vi', ...user }
  return mount(AvatarDialog, { props: { modelValue: true }, global: { stubs, mocks: { $t: (key: string) => key } } })
}
async function choose(wrapper: ReturnType<typeof open>, file: File) {
  const input = wrapper.get<HTMLInputElement>('[data-testid="avatar-file"]')
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
  await flushPromises()
}

beforeEach(() => {
  setActivePinia(createPinia())
  Object.values(mocks.api).forEach(call => call.mockReset())
  mocks.photoToCanvas.mockReset().mockResolvedValue(document.createElement('canvas'))
})

describe('AvatarDialog', () => {
  it('uploads the cropped photo, not the picked file, and shows the answer everywhere', async () => {
    mocks.api.post.mockResolvedValue({ data: { avatar: 'photo:new', zalo_avatar: '' } })
    const wrapper = open({})
    const save = wrapper.get('[data-testid="avatar-save"]')
    expect(save.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="avatar-remove"]').exists()).toBe(false)

    await choose(wrapper, new File(['x'], 'me.png', { type: 'image/png' }))
    expect(wrapper.find('[data-testid="cropper"]').exists()).toBe(true)
    await save.trigger('click')
    await flushPromises()

    const [path, form] = mocks.api.post.mock.lastCall!
    expect(path).toBe('/profile/avatar')
    expect((form as FormData).get('image')).toMatchObject({ size: cropped.size, type: 'image/jpeg' })
    expect(useAuthStore().user?.avatar).toBe('photo:new')
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })

  it('says so when the file is not a readable image or the server refuses it', async () => {
    const wrapper = open({})
    mocks.photoToCanvas.mockRejectedValueOnce(new Error('decode'))
    await choose(wrapper, new File(['x'], 'notes.txt'))
    expect(wrapper.text()).toContain('avatar_err_invalid_image')
    expect(wrapper.find('[data-testid="cropper"]').exists()).toBe(false)

    mocks.api.post.mockRejectedValueOnce({ response: { data: { error: 'image_too_large' } } })
    await choose(wrapper, new File(['x'], 'me.png'))
    await wrapper.get('[data-testid="avatar-save"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('avatar_err_image_too_large')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('opens on the mascot in use and saves another one by name', async () => {
    mocks.api.put.mockResolvedValue({ data: { avatar: 'mascot:panda', zalo_avatar: '' } })
    const wrapper = open({ avatar: 'mascot:fox' })
    expect(wrapper.get('[data-testid="mascot-fox"]').attributes('aria-pressed')).toBe('true')
    expect(wrapper.get('[data-testid="avatar-save"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="mascot-panda"]').trigger('click')
    await wrapper.get('[data-testid="avatar-save"]').trigger('click')
    await flushPromises()
    expect(mocks.api.put).toHaveBeenCalledWith('/profile/avatar', { mascot: 'panda' })
    expect(useAuthStore().user?.avatar).toBe('mascot:panda')
  })

  it('offers the Zalo photo back only when the user has an avatar of their own', async () => {
    const zalo = 'https://s120.zadn.vn/an.jpg'
    expect(open({ avatar: zalo, zalo_avatar: zalo }).find('[data-testid="avatar-remove"]').exists()).toBe(false)

    mocks.api.delete.mockResolvedValue({ data: { avatar: zalo, zalo_avatar: zalo } })
    const wrapper = open({ avatar: 'mascot:fox', zalo_avatar: zalo })
    const remove = wrapper.get('[data-testid="avatar-remove"]')
    expect(remove.text()).toContain('avatar_use_zalo')
    await remove.trigger('click')
    await flushPromises()
    expect(mocks.api.delete).toHaveBeenCalledWith('/profile/avatar')
    expect(useAuthStore().user?.avatar).toBe(zalo)
  })
})
