// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import Knowledge from '../views/Knowledge.vue'
import KnowledgeDrive from '../components/KnowledgeDrive.vue'
import KnowledgeDriveDate from '../components/KnowledgeDriveDate.vue'
import KnowledgeDrivePeople from '../components/KnowledgeDrivePeople.vue'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import vi_ from '../i18n/knowledge-drive-vi'
import en from '../i18n/knowledge-drive-en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn(), role: 'owner' }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: {} }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, params?: any) => params?.reason ? `${key}: ${params.reason}` : key }) }))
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

const users = [{ user_id: 'u1', email: 'lan@bbi.vn', name: 'Lan', role: 'member', permissions: '', avatar: 'mascot:robot' }]

async function mountDrive(data: object = overview) {
  mocks.get.mockImplementation((path: string) => Promise.resolve({ data: path === base ? data : path.endsWith('/users') ? users : { items: [], total: 0 } }))
  const wrapper = shallowMount(KnowledgeDrive, {
    props: { tenantId: 'tenant-1', canEdit: true },
    global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true },
  })
  await flushPromises()
  return { wrapper, vm: wrapper.vm as any }
}

describe('Drive knowledge tab', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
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

  it('asks to connect first, and says who uses it', async () => {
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

  it('sends what a tag is for only when it was changed', async () => {
    const saved = { ...overview.rights[0], purpose: 'Quy trình kho' }
    const { wrapper, vm } = await mountDrive({ ...overview, rights: [saved] })
    expect(wrapper.find('[data-testid="kd-right-purpose"]').exists()).toBe(true)
    vm.openRight(saved)
    expect(vm.right.purpose).toBe('Quy trình kho')
    await vm.saveRight()
    expect(mocks.put.mock.lastCall![1]).not.toHaveProperty('purpose')
    // The copy brought the words from MEMORY.md while the dialog was open.
    vm.openRight({ ...saved, purpose: null })
    await vm.load(true)
    await vm.saveRight()
    expect(mocks.put.mock.lastCall![1]).not.toHaveProperty('purpose')
    vm.openRight(saved)
    vm.right.purpose = ' '
    await vm.saveRight()
    expect(mocks.put.mock.lastCall![1]).toMatchObject({ tag: 'kho-van', purpose: '' })
  })

  it('tells how the copy into MEMORY.md stands and waits for it', async () => {
    const copy = (rights_copy: object | null) => ({ ...overview, rights_copy })
    const state = (wrapper: any) => wrapper.find('[data-testid="kd-rights-copy"]')
    expect(state((await mountDrive()).wrapper).exists()).toBe(false)
    expect(state((await mountDrive(copy({ next_at: null, copied_at: '2026-12-23T10:00:00Z', error: '' }))).wrapper).text()).toBe('kd_copied')
    expect(state((await mountDrive(copy({ next_at: '2026-12-23T10:00:00Z', copied_at: null, error: 'drive_unavailable' }))).wrapper).text()).toBe('kd_copy_retry: kd_err_drive_unavailable')
    expect(state((await mountDrive(copy({ next_at: null, copied_at: null, error: 'drive_forbidden' }))).wrapper).text()).toBe('kd_copy_failed: kd_copy_read_only')
    vi.useFakeTimers()
    try {
      const { wrapper } = await mountDrive(copy({ next_at: '2026-12-23T10:00:00Z', copied_at: null, error: '' }))
      expect(state(wrapper).text()).toBe('kd_copying')
      const asked = () => mocks.get.mock.calls.filter(([path]) => path === base).length
      const lists = () => mocks.get.mock.calls.filter(([path]) => path === `${base}/files`).length
      const answer = (data: object) => mocks.get.mockImplementation(() => Promise.resolve({ data }))
      const [before, listed] = [asked(), lists()]
      expect(listed).toBeGreaterThan(0)
      answer(copy({ next_at: '2026-12-23T10:01:00Z', copied_at: null, error: 'drive_unavailable' }))
      await vi.advanceTimersByTimeAsync(5000)
      expect(asked()).toBe(before + 1)
      // It waits for another try: look now and then.
      answer(copy({ next_at: null, copied_at: '2026-12-23T10:01:00Z', error: '' }))
      await vi.advanceTimersByTimeAsync(55000)
      expect(asked()).toBe(before + 1)
      await vi.advanceTimersByTimeAsync(5000)
      expect(state(wrapper).text()).toBe('kd_copied')
      await vi.advanceTimersByTimeAsync(120000)
      expect(asked()).toBe(before + 2)
      expect(lists()).toBe(listed)
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('offers no rights for the pending tag, only to take them away', async () => {
    const pending_tag = { tag: 'cho-duyet', files: 2 }
    const { wrapper } = await mountDrive({ ...overview, pending_tag })
    expect(wrapper.find('[data-testid="kd-pending"]').exists()).toBe(true)
    const open = await mountDrive({ ...overview, pending_tag: { ...pending_tag, files: 0 }, rights: [{ ...overview.rights[0], tag: 'cho-duyet' }] })
    expect(open.wrapper.find('[data-testid="kd-pending"]').exists()).toBe(false)
    expect(open.wrapper.find('[data-testid="kd-pending-open"]').exists()).toBe(true)
    expect(open.wrapper.findAll('[data-testid="kd-right"] v-btn')).toHaveLength(1)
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
  it('gives people their avatar, and their initials when the users cannot be loaded', async () => {
    const { wrapper, vm } = await mountDrive({ ...overview, source: { ...source, google_guard: true } })
    expect(wrapper.findComponent(KnowledgeDrivePeople).props('people')).toMatchObject([{ user_id: 'u1', avatar: 'mascot:robot' }, { user_id: 'u2', avatar: undefined }])
    expect(vm.askerOptions.find((option: any) => option.value === 'member:u1')).toMatchObject({ title: 'Lan (lan@bbi.vn)', avatar: 'mascot:robot' })
    expect(vm.askerOptions.find((option: any) => option.value === 'customer').icon).toBeTruthy()
    wrapper.unmount()

    setActivePinia(createPinia())
    mocks.get.mockImplementation((path: string) => path.endsWith('/users') ? Promise.reject(new Error('down')) : Promise.resolve({ data: path === base ? overview : { items: [], total: 0 } }))
    const again = shallowMount(KnowledgeDrive, { props: { tenantId: 'tenant-1', canEdit: true }, global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(again.findComponent(KnowledgeDrivePeople).props('people')).toHaveLength(2)
  })

  it('filters the files by the tile of a state, and keeps the chosen tile at zero', async () => {
    const { vm } = await mountDrive()
    expect(vm.stateTiles.map((tile: any) => [tile.value, tile.count])).toEqual([['all', 2], ['waiting', 2]])
    vm.state = 'waiting'
    await flushPromises()
    expect(mocks.get).toHaveBeenLastCalledWith(`${base}/files`, { params: { page: 1, state: 'waiting', q: '', reader: '', department: '' } })
    vm.data = { ...overview, states: { ready: 2 } }
    expect(vm.stateTiles.map((tile: any) => [tile.value, tile.count])).toEqual([['all', 2], ['ready', 2], ['waiting', 0]])
  })

  it('says which files are shown, not which are asked for, and leaves a page that a sync took away', async () => {
    const { vm } = await mountDrive()
    let total = 101
    let open = () => {}
    let gate = new Promise<void>((resolve) => { open = resolve })
    const some = (count: number) => Array.from({ length: count }, (_, i) => ({ file_id: `f${i}`, name: 'a.md', path: 'a.md', access_tags: [], state: 'ready' }))
    mocks.get.mockImplementation((path: string, options?: any) => {
      if (!path.endsWith('/files')) return Promise.resolve({ data: overview })
      const from = (options.params.page - 1) * 50
      return gate.then(() => ({ data: { items: some(Math.max(0, Math.min(50, total - from))), total, per_page: 50 } }))
    })
    vm.page = 3
    await flushPromises()
    expect(vm.loadedFrom).toBe(0)
    open()
    await flushPromises()
    expect([vm.loadedFrom, vm.files.length]).toEqual([100, 1])
    total = 100
    await vm.loadFiles()
    await flushPromises()
    expect([vm.page, vm.loadedFrom, vm.files.length]).toEqual([2, 50, 50])
    // The previous reader's files leave before the next ones arrive.
    gate = new Promise(() => {})
    vm.reader = 'customer'
    await flushPromises()
    expect(vm.files).toEqual([])
  })

  it('offers no change to someone who may only view', async () => {
    mocks.get.mockImplementation((path: string) => Promise.resolve({ data: path === base ? overview : path.endsWith('/users') ? users : { items: [], total: 0 } }))
    const wrapper = shallowMount(KnowledgeDrive, { props: { tenantId: 'tenant-1', canEdit: false }, global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true } })
    await flushPromises()
    for (const id of ['kd-sync', 'kd-settings', 'kd-add-right']) expect(wrapper.find(`[data-testid="${id}"]`).exists()).toBe(false)
    expect(wrapper.find('[data-testid="kd-try"]').exists()).toBe(true)
  })
})

describe('people behind the Google guard', () => {
  const people = Array.from({ length: 8 }, (_, i) => ({ user_id: `u${i}`, name: `Người ${i}`, email: `u${i}@bbi.vn`, department: '', google_linked: i !== 7, avatar: 'mascot:robot' }))
  it('puts who has not linked first, filters, and never stays on a page that is gone', async () => {
    const wrapper = shallowMount(KnowledgeDrivePeople, { props: { people }, global: { mocks: { $t: (key: string) => key } } })
    const names = () => wrapper.findAll('[data-testid="kd-person"] b').map((name) => name.text())
    expect(names()).toHaveLength(6)
    expect(names()[0]).toBe('Người 7')
    expect(wrapper.findAllComponents(IdentityAvatar)[0].props()).toMatchObject({ name: 'Người 7', src: 'mascot:robot' })
    ;(wrapper.vm as any).page = 2
    ;(wrapper.vm as any).shown = 'off'
    await flushPromises()
    expect(names()).toEqual(['Người 7'])
    expect(wrapper.text()).toContain('kd_people_off')
  })
})

describe('the calendar leaf of a note', () => {
  const stamp = (value?: string) => shallowMount(KnowledgeDriveDate, { props: { value, label: 'Sửa' }, global: { mocks: { $t: (_: string, values: { month: number }) => `Th ${values.month}` } } })
  it('shows day, month and time, the year for another year, and nothing without a date', () => {
    const now = new Date(new Date().getFullYear(), 11, 25, 22, 10)
    expect(stamp(now.toISOString()).text()).toContain('Th 12')
    expect(stamp(now.toISOString()).find('.beside').text()).toBe('22:10')
    expect(stamp(now.toISOString()).attributes('title')).toContain('22:10')
    expect(stamp('2019-03-04T05:00:00Z').find('.beside').text()).toBe('2019')
    expect(stamp('').find('time').exists()).toBe(false)
    expect(stamp('soon').find('time').exists()).toBe(false)
  })
})
