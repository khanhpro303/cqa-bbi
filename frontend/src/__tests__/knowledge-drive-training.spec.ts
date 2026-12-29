// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import KnowledgeDriveTraining from '../components/KnowledgeDriveTraining.vue'
import i18n from '../i18n'

const mocks = vi.hoisted(() => ({ api: { get: vi.fn(), post: vi.fn(), delete: vi.fn() }, query: {} as Record<string, string>, replace: vi.fn() }))
vi.mock('../api', () => ({ default: mocks.api }))
vi.mock('vue-router', () => ({ useRoute: () => ({ path: '/t1/knowledge', query: mocks.query, hash: '' }), useRouter: () => ({ replace: mocks.replace }) }))
enableAutoUnmount(afterEach)

const base = '/tenants/t1/knowledge/drive'
const find = (id: string) => `[data-testid=${id}]`
const fresh = { can_edit: true, edit_error: '', needs_author: true, author: null, author_works: false, google_ready: true, trainers: [{ user_id: 'u1', name: 'Lan' }, { user_id: 'u2', name: 'Minh' }] }
const author = { email: 'kho@example.com', error: '' }
const slot = { template: '<div><slot /></div>' }

async function show(training: object, canEdit = true) {
  mocks.api.get.mockResolvedValue({ data: training })
  const wrapper = mount(KnowledgeDriveTraining, {
    props: { tenantId: 't1', canEdit, serviceEmail: 'bot@x.iam' },
    global: { plugins: [i18n], stubs: {
      VBtn: { props: ['to'], template: '<button><slot /></button>' }, VDialog: { props: ['modelValue'], template: '<div v-if="modelValue"><slot /></div>' },
      VCard: slot, VAlert: slot, VCardTitle: slot, VCardText: slot, VCardActions: slot, VIcon: true, VSpacer: true, VSkeletonLoader: true,
    } },
  })
  await flushPromises()
  return wrapper
}

describe('training the Drive notes by chat', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'vi'
    mocks.query = {}
    Object.values(mocks.api).forEach(call => call.mockReset())
    mocks.replace.mockReset()
  })
  afterEach(() => { vi.unstubAllGlobals() })

  it('says what works, and who may train', async () => {
    const wrapper = await show(fresh)
    expect(wrapper.get(find('kd-train-edit')).text()).toContain('Sẵn sàng')
    expect(wrapper.get(find('kd-train-new')).text()).toContain('Chưa có')
    const who = wrapper.get(find('kd-train-who'))
    expect(who.findAll('.train-person').map(person => person.text())).toEqual([expect.stringContaining('Lan'), expect.stringContaining('Minh')])
    expect(who.findAll('.profile-avatar')).toHaveLength(2)
    expect((await show({ ...fresh, trainers: [] })).get(find('kd-train-who')).text()).toContain('Owner bật quyền')
    expect((await show({ ...fresh, can_edit: false })).get(find('kd-train-edit')).text()).toContain('đổi quyền của bot@x.iam')
    expect((await show({ ...fresh, can_edit: false, edit_error: 'drive_api_disabled' })).get(find('kd-train-edit')).text()).toContain('Google Drive API chưa được bật')
  })

  it('says why new notes cannot be made when notes cannot be changed', async () => {
    for (const place of [{}, { author, author_works: true }, { needs_author: false }]) {
      const row = async (more: object) => (await show({ ...fresh, ...place, can_edit: false, ...more })).get(find('kd-train-new')).text()
      expect(await row({})).toContain('Cần xử lý')
      expect(await row({})).toContain('đổi quyền của bot@x.iam')
      expect(await row({})).not.toContain('kho@example.com')
      expect(await row({ edit_error: 'drive_api_disabled' })).toContain('Google Drive API chưa được bật')
    }
    // The app does not come back to this by itself, as it does to syncing.
    const down = await show({ ...fresh, can_edit: false, edit_error: 'drive_unavailable' })
    expect(down.get(find('kd-train-edit')).text()).toContain('Google Drive tạm thời không trả lời. Hãy thử lại sau.')
  })

  it('sends the admin to Google, and only there', async () => {
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })
    const wrapper = await show(fresh)
    mocks.api.post.mockResolvedValueOnce({ data: { redirect_url: 'https://accounts.google.com/o/oauth2/v2/auth?x=1' } })
    await wrapper.get(find('kd-train-connect')).trigger('click')
    await flushPromises()
    expect(mocks.api.post).toHaveBeenCalledWith(`${base}/author/start`, { wide: false }, expect.anything())
    expect(assign).toHaveBeenCalledWith('https://accounts.google.com/o/oauth2/v2/auth?x=1')

    mocks.api.post.mockResolvedValueOnce({ data: { redirect_url: 'https://evil.test/' } })
    await wrapper.get(find('kd-train-connect')).trigger('click')
    await flushPromises()
    expect(assign).toHaveBeenCalledTimes(1)
    expect(wrapper.find(find('kd-train-outcome')).exists()).toBe(true)
  })

  it('tells how it went on the way back, and offers wider access only when that helps', async () => {
    mocks.query = { drive_author: 'success', tab: 'x' }
    const done = await show({ ...fresh, author, author_works: true })
    expect(done.get(find('kd-train-outcome')).text()).toContain('Đã nối')
    expect(done.get(find('kd-train-new')).text()).toContain('kho@example.com')
    expect(done.find(find('kd-train-connect')).exists()).toBe(false)
    expect(mocks.replace).toHaveBeenCalledWith({ path: '/t1/knowledge', query: { tab: 'x' }, hash: '' })

    mocks.query = { drive_author: 'author_needs_access' }
    const narrow = await show(fresh)
    mocks.api.post.mockRejectedValueOnce({ response: { data: { error: 'not_connected' } } })
    await narrow.get(find('kd-train-wide')).trigger('click')
    await flushPromises()
    expect(mocks.api.post).toHaveBeenCalledWith(`${base}/author/start`, { wide: true }, expect.anything())
    expect(narrow.get(find('kd-train-outcome')).text()).toContain('Chưa kết nối thư mục')
    expect(narrow.find(find('kd-train-wide')).exists()).toBe(false)

    for (const code of ['drive_not_allowed', 'permission_denied', 'session_expired', 'oauth_denied', 'google_rejected', 'google_service_unavailable', 'author_files_hidden', 'drive_api_disabled']) {
      mocks.query = { drive_author: code }
      expect((await show(fresh)).get(find('kd-train-outcome')).text(), code).not.toContain('Có lỗi trong app')
    }
  })

  it('asks before it removes the account', async () => {
    const wrapper = await show({ ...fresh, author: { ...author, error: 'author_signed_out' } })
    expect(wrapper.get(find('kd-train-new')).text()).toContain('Google đã ngắt tài khoản này')
    expect(wrapper.get(find('kd-train-connect')).text()).toContain('Nối lại')
    await wrapper.get(find('kd-train-remove')).trigger('click')
    expect(mocks.api.delete).not.toHaveBeenCalled()
    mocks.api.delete.mockResolvedValue({ data: fresh })
    await wrapper.get(find('kd-train-remove-confirm')).trigger('click')
    await flushPromises()
    expect(mocks.api.delete).toHaveBeenCalledWith(`${base}/author`)
    expect(wrapper.find(find('kd-train-remove')).exists()).toBe(false)
  })

  it('needs no account in a shared drive, no Google setup shown as a button, and no buttons for readers', async () => {
    const shared = await show({ ...fresh, needs_author: false })
    expect(shared.get(find('kd-train-new')).text()).toContain('Sẵn sàng')
    expect(shared.find(find('kd-train-connect')).exists()).toBe(false)
    expect((await show({ ...fresh, google_ready: false })).find(find('kd-train-connect')).exists()).toBe(false)
    expect((await show(fresh, false)).find(find('kd-train-connect')).exists()).toBe(false)
  })
})
