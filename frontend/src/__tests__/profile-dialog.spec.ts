// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import ProfileDialog from '../components/profile/ProfileDialog.vue'
import en from '../i18n/en'
import vi_ from '../i18n/vi'
import { useAuthStore } from '../stores/auth'
import { useGuideStore } from '../stores/guide'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const user = { id: 'u1', email: 'lan@bbi.test', name: 'Lan', is_admin: false, language: 'vi' }
const box = { template: '<div><slot /></div>' }
const stubs = {
  VDialog: {
    props: ['modelValue'], emits: ['afterLeave'], template: '<div v-if="modelValue" role="dialog"><slot /></div>',
    updated() { if (!(this as any).modelValue) (this as any).$emit('afterLeave') },
  },
  VCard: box, VCardTitle: box, VCardText: box, VAlert: box, VIcon: true, VSnackbar: true,
  VTextField: { props: ['modelValue', 'label'], emits: ['update:modelValue'], template: '<label>{{ label }}<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)"></label>' },
  VBtn: { props: ['disabled', 'loading'], template: '<button :disabled="disabled"><slot /></button>' },
}
let wrapper: ReturnType<typeof mount>

async function open({ hasCompany = true, locale = 'vi', signedIn = true, modelValue = true } = {}) {
  setActivePinia(createPinia())
  if (signedIn) useAuthStore().user = { ...user }
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<i />' } }] })
  await router.push('/')
  wrapper = mount(ProfileDialog, {
    props: { modelValue, hasCompany, 'onUpdate:modelValue': (value: boolean) => wrapper.setProps({ modelValue: value }) },
    attachTo: document.body,
    global: {
      plugins: [router, createI18n({ legacy: false, locale, messages: { vi: vi_, en } })],
      stubs,
    },
  })
  await flushPromises()
}
const at = (id: string) => wrapper.get(`[data-testid="${id}"]`)
const type = (id: string, value: string) => at(id).get('input').setValue(value)
async function submit(id: string) { await at(id).trigger('submit'); await flushPromises() }

beforeEach(() => {
  api.get.mockReset().mockImplementation(async (url: string) => ({ data: url === '/profile/google' ? { enabled: true, linked: true, google_name: 'lan@gmail.test' } : { enabled: true, linked: false } }))
  api.put.mockReset().mockResolvedValue({ data: {} })
})
afterEach(() => { wrapper.unmount(); document.body.innerHTML = '' })

describe('ProfileDialog', () => {
  it.each([['vi', vi_], ['en', en]] as const)('shows who is signed in and every setting folded to a line (%s)', async (locale, words) => {
    await open({ locale })
    const dialog = wrapper.get('[role="dialog"]')
    expect(document.getElementById(dialog.attributes('aria-labelledby')!)?.textContent).toBe(words.user_profile)
    expect(dialog.text()).toContain('Lan')
    expect(dialog.text()).toContain('lan@bbi.test')
    expect(at('profile-close').attributes('aria-label')).toBe(words.close)
    const folds = wrapper.findAll('details')
    expect(folds.map(fold => fold.attributes('open'))).toEqual([undefined, undefined, undefined])
    expect(folds.map(fold => fold.get('strong').text())).toEqual([words.change_password, words.google_account, words.facebook_account])
    expect(at('linked-account-google').text()).toContain('lan@gmail.test')
    expect(at('linked-account-google').get('.cqa-pill').text()).toBe(words.google_linked)
    expect(at('linked-account-facebook').get('.cqa-pill').text()).toBe(words.facebook_not_linked)
  })

  it('saves a new display name, and only a new one', async () => {
    api.put.mockResolvedValue({ data: { name: 'Lan Anh' } })
    await open()
    expect(at('profile-save').attributes('disabled')).toBeDefined()
    await type('profile-name', '  Lan Anh ')
    await submit('profile-name-form')
    expect(api.put).toHaveBeenCalledExactlyOnceWith('/profile', { name: 'Lan Anh' })
    expect(useAuthStore().user?.name).toBe('Lan Anh')
    expect(wrapper.emitted('notify')).toEqual([[vi_.profile_updated, 'success']])
  })

  it('refuses an empty name and passes on what the server says', async () => {
    await open()
    await type('profile-name', '  ')
    await submit('profile-name-form')
    expect(api.put).not.toHaveBeenCalled()
    api.put.mockRejectedValue({ response: { data: { error: 'busy' } } })
    await type('profile-name', 'Lan B')
    await submit('profile-name-form')
    expect(wrapper.emitted('notify')).toEqual([[vi_.validation_required, 'error'], ['busy', 'error']])
  })

  it('changes the password after the same checks as before', async () => {
    await open()
    const fill = async (next: string, confirm: string) => {
      await type('profile-password-current', 'old-secret')
      await type('profile-password-next', next)
      await type('profile-password-confirm', confirm)
      await submit('profile-password-form')
    }
    await fill('new-secret', 'other')
    await fill('short', 'short')
    expect(api.put).not.toHaveBeenCalled()
    api.put.mockRejectedValueOnce({ response: { data: { error: 'wrong_current_password' } } })
    await fill('new-secret', 'new-secret')
    await fill('new-secret', 'new-secret')
    expect(api.put).toHaveBeenLastCalledWith('/profile/password', { current_password: 'old-secret', new_password: 'new-secret' })
    expect(wrapper.emitted('notify')).toEqual([
      [vi_.password_mismatch, 'error'], [vi_.password_too_short, 'error'], [vi_.wrong_password, 'error'], [vi_.success, 'success'],
    ])
    expect((at('profile-password-current').get('input').element as HTMLInputElement).value).toBe('')
  })

  it('sends a second Enter nowhere while the first is on its way', async () => {
    api.put.mockReturnValue(new Promise(() => {}))
    await open()
    await type('profile-name', 'Lan Anh')
    await submit('profile-name-form')
    await submit('profile-name-form')
    expect(api.put).toHaveBeenCalledOnce()
  })

  it('offers the guide only inside a company', async () => {
    await open()
    await at('profile-guide').trigger('click')
    expect(wrapper.emitted('guide')).toHaveLength(1)
    wrapper.unmount()
    await open({ hasCompany: false })
    expect(at('profile-guide').attributes('disabled')).toBeDefined()
    expect(at('profile-guide').text()).toContain(vi_.guide_open_no_company)
  })

  it.each([['closed', true], ['paused', true], ['home', false]] as const)('closes, gives the focus back while the guide is %s: %s, and starts afresh', async (view, back) => {
    await open({ modelValue: false })
    const opener = document.body.appendChild(document.createElement('button'))
    opener.focus()
    await wrapper.setProps({ modelValue: true })
    await type('profile-name', 'Half typed')
    await type('profile-password-next', 'half typed')
    at('profile-name').get('input').element.focus()
    useGuideStore().view = view
    await at('profile-close').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
    expect(document.activeElement === opener).toBe(back)
    await wrapper.setProps({ modelValue: true })
    expect((at('profile-name').get('input').element as HTMLInputElement).value).toBe('Lan')
    expect((at('profile-password-next').get('input').element as HTMLInputElement).value).toBe('')
  })

  it('fills in the name when the user is loaded after it opened', async () => {
    await open({ signedIn: false })
    useAuthStore().user = { ...user }
    await flushPromises()
    expect((at('profile-name').get('input').element as HTMLInputElement).value).toBe('Lan')
  })
})
