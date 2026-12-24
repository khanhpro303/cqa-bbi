// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import Knowledge from '../views/Knowledge.vue'
import KnowledgeDrive from '../components/KnowledgeDrive.vue'
import vi_ from '../i18n/knowledge-drive-vi'
import en from '../i18n/knowledge-drive-en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(), role: 'owner' }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: {} }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: mocks.role } }) }))

const base = '/tenants/tenant-1/knowledge/drive'
const source = {
  enabled: true, client_email: 'bot@x.iam', folder_id: 'folder00001', folder_name: 'Vault', max_file_kb: 1024,
  load_from_hour: 22, load_to_hour: 6, sync_requested_at: null, checked_at: '2026-12-23T10:00:00Z', error: '', google_guard: false,
}
const overview = {
  source, running: false, loaded_at: null, states: { waiting: 2 }, tag_prefix: 'quyen/',
  rights: [{ tag: 'kho-van', audience: 'department', departments: ['kho vận'], files: 2 }],
  unknown_tags: [{ tag: 'mua-hang', files: 3 }, { tag: 'noi-bo', files: 1 }],
  departments: [{ name: 'mua hàng', people: 2 }],
  members: [
    { user_id: 'u1', name: 'Lan', email: 'lan@bbi.vn', department: 'mua hàng', google_linked: true },
    { user_id: 'u2', name: '', email: 'minh@bbi.vn', department: '', google_linked: false },
  ],
  sharing: null,
}

async function mountDrive(data: object = overview) {
  mocks.get.mockImplementation((path: string) => Promise.resolve({ data: path === base ? data : { items: [], total: 0 } }))
  const wrapper = shallowMount(KnowledgeDrive, {
    props: { tenantId: 'tenant-1', canEdit: true },
    global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  return { wrapper, vm: wrapper.vm as any }
}

describe('Drive knowledge tab', () => {
  beforeEach(() => {
    mocks.role = 'owner'
    for (const call of [mocks.get, mocks.post, mocks.put, mocks.delete]) call.mockReset()
    mocks.put.mockResolvedValue({ data: overview })
    mocks.post.mockResolvedValue({ data: {} })
  })

  it('has the same strings in both languages', () => {
    expect(Object.keys(en)).toEqual(Object.keys(vi_))
  })

  it('is offered to owners and admins only', async () => {
    for (const [role, shown] of [['owner', true], ['admin', true], ['member', false]] as const) {
      mocks.role = role
      mocks.get.mockResolvedValue({ data: { documents: [] } })
      const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true } })
      await flushPromises()
      expect(wrapper.find('[data-testid="tab-drive"]').exists()).toBe(shown)
      ;(wrapper.vm as any).section = 'drive'
      await flushPromises()
      expect(wrapper.findComponent(KnowledgeDrive).exists()).toBe(shown)
    }
  })

  it('asks to connect first, and says that the bot does not use it yet', async () => {
    const { wrapper } = await mountDrive({ ...overview, source: { ...source, enabled: false } })
    expect(wrapper.find('[data-testid="kd-setup"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="kd-who-uses"]').exists()).toBe(true)
    expect(mocks.get).toHaveBeenCalledTimes(1)
  })

  it('suggests a department for an unknown tag but never saves by itself', async () => {
    const { wrapper, vm } = await mountDrive()
    const tags = wrapper.findAll('[data-testid="kd-unknown-tag"]')
    await tags[0].trigger('click')
    expect(vm.right).toMatchObject({ tag: 'mua-hang', audience: 'department', departments: ['mua hàng'] })
    expect(mocks.put).not.toHaveBeenCalled()
    await vm.saveRight()
    expect(mocks.put).toHaveBeenCalledWith(`${base}/rights`, { tag: 'mua-hang', audience: 'department', departments: ['mua hàng'] })
    await tags[1].trigger('click')
    expect(vm.right.departments).toEqual([])
    expect(vm.rightReady).toBe(false)
  })

  it('needs a confirmation before customers can read', async () => {
    const { vm } = await mountDrive()
    vm.openRight()
    Object.assign(vm.right, { tag: 'khach-hang', audience: 'external' })
    expect(vm.rightReady).toBe(false)
    vm.externalConfirmed = true
    expect(vm.rightReady).toBe(true)
  })

  it('warns when a department has no staff', async () => {
    const { wrapper } = await mountDrive()
    expect(wrapper.find('[data-testid="kd-right"]').text()).toContain('kd_department_nobody')
  })

  it('sends only the limits when the folder and key stay the same', async () => {
    const { vm } = await mountDrive()
    vm.openConnect()
    vm.form.load_from_hour = 0
    await vm.saveConnection()
    expect(mocks.put).toHaveBeenLastCalledWith(base, { max_file_kb: 1024, load_from_hour: 0, load_to_hour: 6 })
    vm.openConnect()
    vm.form.key = { text: () => Promise.resolve('{"type":"service_account"}') }
    await vm.saveConnection()
    expect(mocks.put).toHaveBeenLastCalledWith(base, expect.objectContaining({ credentials: '{"type":"service_account"}', folder: 'folder00001' }))
  })

  it('keeps the dialog open and explains a refused connection', async () => {
    const { vm } = await mountDrive({ ...overview, source: { ...source, enabled: false } })
    mocks.put.mockRejectedValue({ response: { data: { error: 'folder_not_found' } } })
    vm.openConnect()
    Object.assign(vm.form, { folder: 'folder00001', key: { text: () => Promise.resolve('{}') } })
    await vm.saveConnection()
    expect(vm.connectDialog).toBe(true)
    expect(vm.errorText(vm.formError)).toBe('kd_err_folder_not_found')
    expect(vm.errorText('something new')).toBe('kd_err_internal')
  })

  it('previews the files as one kind of reader', async () => {
    const { vm } = await mountDrive()
    vm.reader = 'department:mua hàng'
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith(`${base}/files`, { params: { page: 1, state: '', q: '', reader: 'department', department: 'mua hàng' } })
  })

  it('turns the Google guard on and says why it cannot', async () => {
    const { wrapper, vm } = await mountDrive()
    expect(wrapper.find('[data-testid="kd-guard"]').text()).toContain('kd_guard_needs')
    await vm.saveGuard(true)
    expect(mocks.put).toHaveBeenLastCalledWith(`${base}/google-guard`, { enabled: true })
    mocks.put.mockRejectedValue({ response: { data: { error: 'sharing_hidden' } } })
    await vm.saveGuard(true)
    expect(wrapper.find('[data-testid="kd-guard-error"]').text()).toBe('kd_err_sharing_hidden')
  })

  it('shows whom the Google guard does not cover', async () => {
    const guarded = { ...overview, source: { ...source, google_guard: true } }
    const reading = await mountDrive(guarded)
    expect(reading.wrapper.find('[data-testid="kd-guard-reading"]').exists()).toBe(true)
    expect(reading.vm.working).toBe(true)
    reading.wrapper.unmount()
    const { wrapper, vm } = await mountDrive({ ...guarded, sharing: { hidden: 1, grouped: 0, public: 2 } })
    expect(vm.guardNotes).toEqual(['kd_guard_unlinked', 'kd_guard_hidden', 'kd_guard_public'])
    expect(wrapper.find('[data-testid="kd-guard-reading"]').exists()).toBe(false)
    expect(vm.working).toBe(false)
    for (const [reader, note] of [['', ''], [null, ''], ['customer', ''], ['staff', 'kd_reader_tags_only'], ['member:u1', 'kd_reader_google'], ['member:u2', 'kd_reader_unlinked']]) {
      vm.reader = reader
      expect(vm.noteOf(reader)).toBe(note)
    }
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith(`${base}/files`, { params: { page: 1, state: '', q: '', reader: 'member', user_id: 'u2' } })
  })

  it('drops the files of the previous reader when the next ones fail to load', async () => {
    const { wrapper, vm } = await mountDrive()
    vm.files = [{ file_id: 'f1', name: 'Giá.md', path: 'Giá.md', access_tags: [], state: 'ready' }]
    mocks.get.mockRejectedValue(new Error('left the company'))
    vm.reader = 'member:u2'
    await flushPromises()
    expect(vm.files).toEqual([])
    expect(wrapper.text()).toContain('kd_load_failed')
  })

  it('tries a search as one person and hides what the admin may not read', async () => {
    const { wrapper, vm } = await mountDrive()
    const passage = { file_id: 'f1', name: 'Giá.md', path: 'Areas/Giá.md', url: 'https://drive.google.com/file/d/f1/view', heading: 'LS2', content: 'Giá nhập 1 triệu', score: 0.91234, by_words: false }
    const closed = [{ file_id: 'f2', name: 'Lương.md', url: 'https://drive.google.com/file/d/f2/view' }]
    mocks.post.mockResolvedValue({ data: { passages: [passage, { ...passage, file_id: 'f3', score: 0, by_words: true }], closed, problem: 'embedding_failed' } })
    await vm.trySearch()
    expect(mocks.post).not.toHaveBeenCalled()
    vm.question = ' giá nhập '
    vm.asker = 'member:u1'
    await flushPromises()
    await vm.trySearch()
    expect(mocks.post).toHaveBeenLastCalledWith(`${base}/search`, { query: 'giá nhập', reader: 'member', user_id: 'u1' })
    const shown = wrapper.findAll('[data-testid="kd-try-passage"]').map((p) => p.text())
    expect(shown[0]).toContain('Giá nhập 1 triệu')
    expect(shown[0]).toContain('0.912')
    expect(shown[1]).toContain('kd_try_by_words')
    expect(shown[1]).not.toContain('kb_score')
    expect(wrapper.find('[data-testid="kd-try-closed"]').text()).toContain('Lương.md')
    expect(wrapper.find('[data-testid="kd-try-problem"]').text()).toBe('kd_try_embedding_failed')
    // The answer keeps the question it belongs to while a new one is typed.
    vm.question = 'khác'
    await flushPromises()
    expect(vm.answer).toMatchObject({ question: 'giá nhập', asker: 'Lan (lan@bbi.vn)' })
    for (const problem of ['embedding_failed', 'vector_store_failed', 'vector_store_off']) expect(vi_).toHaveProperty(`kd_try_${problem}`)

    // A finished sync, changed rights, or another person: the results go away,
    // also late ones.
    vm.data = { ...overview, running: true }
    await vm.load()
    expect(vm.answer).toBeNull()
    await vm.trySearch()
    expect(vm.answer).not.toBeNull()
    await vm.saveGuard(true)
    expect(vm.answer).toBeNull()
    let answer: (value: unknown) => void = () => {}
    mocks.post.mockReturnValue(new Promise((resolve) => { answer = resolve }))
    const late = vm.trySearch()
    vm.asker = 'customer'
    await flushPromises()
    answer({ data: { passages: [passage], closed: [], problem: '' } })
    await late
    expect(vm.answer).toBeNull()
    expect(vm.trying).toBe(false)

    mocks.post.mockRejectedValue(new Error('down'))
    await vm.trySearch()
    await flushPromises()
    expect(wrapper.text()).toContain('kd_try_failed')
  })
})
