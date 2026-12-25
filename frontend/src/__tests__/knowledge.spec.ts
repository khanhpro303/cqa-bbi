// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import Knowledge from '../views/Knowledge.vue'
import KnowledgeDocumentImages from '../components/KnowledgeDocumentImages.vue'
import KnowledgeImagePreview from '../components/KnowledgeImagePreview.vue'
import KnowledgePlayground from '../components/KnowledgePlayground.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: {} }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
const auth = vi.hoisted(() => ({ canEdit: () => true, tenantPerms: { role: 'owner' } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => auth }))

const doc = { id: 'd1', title: 'Bảo hành', file_name: 'bh.pdf', source: 'upload', audience: 'public', enabled: true, status: 'ready', char_count: 100, chunk_count: 2, created_by: 'a@b', created_at: '2026-11-22T10:00:00Z' }
const linkDoc = { ...doc, file_name: '', source: 'url', source_url: 'https://example.com/warranty', parser: 'firecrawl' }
const base = '/tenants/tenant-1/knowledge'
const image = {
  id: 'img1', document_id: doc.id, url: `/api/v1${base}/${doc.id}/images/img1/content`,
  file_name: 'warranty.png', caption: 'Bảng bảo hành', enabled: true, width: 64, height: 32,
}

const LinkField = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
  }),
})
const AudienceField = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('select', {
    value: props.modelValue,
    onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
  }, [h('option', { value: 'public' }), h('option', { value: 'internal' })]),
})
const TextAreaField = defineComponent({
  props: ['modelValue'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('textarea', {
    value: props.modelValue,
    onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLTextAreaElement).value),
  }),
})

function mountLinkImport() {
  return shallowMount(Knowledge, {
    global: {
      mocks: { $t: (key: string) => key },
      stubs: { VTextField: LinkField, KnowledgeAudience: AudienceField },
      renderStubDefaultSlot: true,
    },
  })
}

describe('Knowledge page', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: { documents: [doc], vector_store: 'none', supported_extensions: ['.pdf'], max_upload_mb: 20 } })
    mocks.post.mockReset().mockResolvedValue({ data: {} })
    mocks.patch.mockReset().mockResolvedValue({ data: {} })
  })

  it('lists documents and shows the keyword-search warning', async () => {
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/knowledge', { params: { view: 'active' } })
    const vm = wrapper.vm as any
    expect(vm.documents).toHaveLength(1)
    expect(vm.vectorStore).toBe('none')
    expect(wrapper.find('[data-testid="kb-keyword-warning"]').exists()).toBe(true)
  })

  it('mounts the playground in the current tenant', () => {
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    expect(wrapper.getComponent(KnowledgePlayground).props()).toEqual({
      base: '/tenants/tenant-1/knowledge',
      isAdmin: true,
      knownTags: [],
    })
    wrapper.unmount()
  })

  it('offers file and text input and still lists previously imported documents', async () => {
    const imported = { ...doc, source: 'astra_import', file_name: doc.title }
    mocks.get.mockResolvedValueOnce({ data: { documents: [imported] } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      expect(wrapper.get('[prepend-icon="mdi-upload"]').text()).toBe('kb_upload')
      expect(wrapper.get('[prepend-icon="mdi-text-box-plus-outline"]').text()).toBe('kb_add_text')
      expect(wrapper.text()).not.toContain('kb_import_astra')
      expect(wrapper.get('.document-link').text()).toBe(imported.title)
      expect(wrapper.text()).toContain('kb_source_astra')
    } finally {
      wrapper.unmount()
    }
  })

  it('uploads each file, tracks automatic summaries, and reports their combined result', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const queuedA = { ...doc, id: 'd-a', title: 'A', summary_status: 'queued' }
    const queuedB = { ...doc, id: 'd-b', title: 'B', summary_status: 'queued' }
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [] } })
      .mockResolvedValueOnce({ data: { documents: [queuedA, queuedB] } })
      .mockResolvedValueOnce({ data: { documents: [
        { ...queuedA, summary_status: 'ready' },
        { ...queuedB, summary_status: 'failed' },
      ] } })
    mocks.post
      .mockResolvedValueOnce({ data: queuedA })
      .mockResolvedValueOnce({ data: queuedB })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      const vm = wrapper.vm as any
      vm.uploadFiles = [new File(['a'], 'a.txt'), new File(['b'], 'b.txt')]
      await vm.upload()
      const uploads = mocks.post.mock.calls.filter((c: any[]) => c[0] === '/tenants/tenant-1/knowledge/upload')
      expect(uploads).toHaveLength(2)
      expect((uploads[0][1] as FormData).get('audience')).toBe('public')
      expect(vm.snackText).toBe('kb_summary_auto_started')

      await vi.advanceTimersByTimeAsync(4000)
      expect(vm.snackText).toBe('kb_summary_auto_mixed')
      expect(vm.snackColor).toBe('warning')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('creates a text document and sends its images and captions in the same order', async () => {
    const textDoc = { ...doc, source: 'text', summary_status: 'queued' as const }
    mocks.post
      .mockResolvedValueOnce({ data: textDoc })
      .mockResolvedValueOnce({ data: { images: [image] } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      const vm = wrapper.vm as any
      vm.textDialog = true
      vm.textTitle = doc.title
      vm.textContent = 'Điều kiện bảo hành'
      vm.textImageDrafts = [
        { key: 1, file: new File(['first'], image.file_name, { type: 'image/png' }), caption: image.caption },
        { key: 2, file: new File(['second'], 'terms.jpg', { type: 'image/jpeg' }), caption: '' },
      ]
      await vm.saveText()
      expect(mocks.post.mock.calls[0]).toEqual([`${base}/text`, {
        title: doc.title, content: 'Điều kiện bảo hành', audience: 'public',
      }])
      const [url, form] = mocks.post.mock.calls[1]!
      expect(url).toBe(`${base}/${doc.id}/images`)
      expect((form as FormData).getAll('images').map((file) => (file as File).name)).toEqual([image.file_name, 'terms.jpg'])
      expect((form as FormData).get('captions')).toBe(JSON.stringify([image.caption, '']))
      expect(vm.textImageDrafts).toEqual([])
      expect(vm.snackText).toBe('kb_summary_auto_started')
    } finally {
      wrapper.unmount()
    }
  })

  it('opens the saved document with the original attachment draft when upload fails', async () => {
    const textDoc = { ...doc, source: 'text' }
    mocks.get.mockImplementation(async (path: string) => ({
      data: path === `${base}/${doc.id}`
        ? { document: textDoc, images: [], summary: { status: 'missing' }, content: 'Điều kiện bảo hành' }
        : { documents: [textDoc] },
    }))
    mocks.post.mockResolvedValueOnce({ data: textDoc }).mockRejectedValueOnce(new Error('upload failed'))
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      const vm = wrapper.vm as any
      const draft = { key: 1, file: new File(['png'], image.file_name, { type: 'image/png' }), caption: image.caption }
      vm.textDialog = true
      vm.textTitle = doc.title
      vm.textContent = 'Điều kiện bảo hành'
      vm.textImageDrafts = [draft]
      await vm.saveText()
      await flushPromises()
      expect(vm.textDialog).toBe(false)
      expect(vm.docDialog).toBe(true)
      expect(wrapper.getComponent(KnowledgeDocumentImages).props('drafts')).toEqual([draft])
      expect(wrapper.text()).toContain('kb_images_partial_upload')
      expect(mocks.post).toHaveBeenCalledTimes(2)
    } finally {
      wrapper.unmount()
    }
  })

  it('sends topic tags with uploads, filters the list by tag and saves edited tags', async () => {
    const tagged = { ...doc, tags: ['công nợ'] }
    const plain = { ...doc, id: 'd2', title: 'Giao hàng', tags: [] }
    mocks.get.mockResolvedValue({ data: { documents: [tagged, plain], tags: [{ tag: 'công nợ', documents: 1 }] } })
    mocks.patch.mockResolvedValue({ data: { ...tagged, tags: ['bảo hành', 'công nợ'] } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      const vm = wrapper.vm as any
      expect(vm.knownTags).toEqual(['công nợ'])
      expect(wrapper.findAll('[data-testid="kb-doc-tag"]').map((c) => c.text())).toEqual(['công nợ'])

      vm.tagFilter = 'công nợ'
      await flushPromises()
      expect(vm.visibleDocuments.map((d: any) => d.id)).toEqual(['d1'])

      vm.uploadFiles = [new File(['a'], 'a.txt')]
      vm.uploadTags = ['công nợ', 'bảo hành']
      await vm.upload()
      const upload = mocks.post.mock.calls.find((c: any[]) => c[0] === `${base}/upload`)!
      expect((upload[1] as FormData).getAll('tags')).toEqual(['công nợ', 'bảo hành'])
      expect(vm.uploadTags).toEqual([])

      vm.selected = tagged
      vm.docDialog = true
      vm.toggleDocSettings()
      vm.editTags = ['công nợ', 'bảo hành']
      await vm.saveDoc()
      expect(mocks.patch).toHaveBeenCalledWith(`${base}/d1`, { tags: ['công nợ', 'bảo hành'] })
    } finally {
      wrapper.unmount()
    }
  })

  // Mounted with sheets that only note what they were asked to throw.
  function mountPage() {
    const toss = vi.fn()
    const wrapper = shallowMount(Knowledge, {
      global: {
        mocks: { $t: (k: string) => k },
        stubs: { KnowledgeSheets: defineComponent({ setup: (_, { expose }) => { expose({ toss }); return () => null } }) },
        renderStubDefaultSlot: true,
      },
    })
    return { wrapper, vm: wrapper.vm as any, toss }
  }
  const uploads = () => mocks.post.mock.calls.filter(([url]) => url === `${base}/upload`).map(([, form]) => form as FormData)

  it('gives every file of an import the audience and tags chosen when it started', async () => {
    const { wrapper, vm, toss } = mountPage()
    try {
      await flushPromises()
      vm.uploadDialog = true
      vm.uploadFiles = [new File(['a'], 'a.pdf'), new File(['b'], 'b.txt')]
      vm.uploadTags = ['bảo hành']
      vm.uploadAudience = 'internal'
      mocks.post.mockImplementationOnce(async () => {
        vm.uploadTags = ['khác']
        vm.uploadAudience = 'public'
        return { data: {} }
      })
      await vm.upload()
      await flushPromises()
      expect(uploads().map((form) => [form.get('audience'), ...form.getAll('tags')])).toEqual([['internal', 'bảo hành'], ['internal', 'bảo hành']])
      expect(vm.uploadDialog).toBe(false)
      expect(toss).toHaveBeenCalledTimes(1)
      expect(toss.mock.calls[0]![2]).toHaveLength(2)
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps only the files that failed, with their tags and the reason', async () => {
    const { wrapper, vm, toss } = mountPage()
    try {
      await flushPromises()
      const [ok, big, lost] = [new File(['a'], 'a.pdf'), new File(['b'], 'b.pdf'), new File(['c'], 'c.pdf')]
      vm.uploadDialog = true
      vm.uploadFiles = [ok, big, lost]
      vm.uploadTags = ['bảo hành']
      mocks.post.mockResolvedValueOnce({ data: {} })
        .mockRejectedValueOnce({ response: { status: 413, data: '<html>' } })
        .mockRejectedValueOnce(new Error('timeout'))
      await vm.upload()
      expect(vm.uploadDialog).toBe(true)
      expect(vm.uploadTags).toEqual(['bảo hành'])
      expect(vm.uploadFiles.map((file: File) => file.name)).toEqual(['b.pdf', 'c.pdf'])
      expect([big, lost].map((file) => vm.uploadStates.get(file).error)).toEqual(['kb_upload_too_large', 'kb_upload_no_answer'])
      expect(toss).not.toHaveBeenCalled()

      await vm.upload()
      expect(uploads().map((form) => (form.get('file') as File).name)).toEqual(['a.pdf', 'b.pdf', 'c.pdf', 'b.pdf', 'c.pdf'])
      expect(vm.uploadDialog).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('goes on sending when the dialog is closed, without touching the page that is in use', async () => {
    const { wrapper, vm, toss } = mountPage()
    try {
      await flushPromises()
      vm.uploadDialog = true
      vm.uploadFiles = [new File(['a'], 'a.pdf'), new File(['b'], 'b.pdf')]
      mocks.post.mockImplementationOnce(async () => {
        vm.uploadDialog = false
        vm.search = 'bảo hành'
        return { data: {} }
      }).mockRejectedValueOnce({ response: { status: 504 } })
      await vm.upload()
      expect(uploads()).toHaveLength(2)
      expect([vm.snackText, vm.snackColor]).toEqual(['kb_upload_left', 'error'])
      expect([...vm.uploadStates.values()].at(-1).error).toBe('kb_upload_no_answer')
      expect(vm.search).toBe('bảo hành')
      expect(toss).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
    }
  })

  it('throws a sheet for a written document and a link', async () => {
    mocks.get.mockResolvedValue({ data: { documents: [], firecrawl_enabled: true } })
    const { wrapper, vm, toss } = mountPage()
    try {
      await flushPromises()
      Object.assign(vm, { textTitle: 'Bảo hành', textContent: '12 tháng' })
      await vm.saveText()
      await flushPromises()
      expect(toss).toHaveBeenCalledTimes(1)
      vm.linkForm = { url: 'https://example.com', title: '', audience: 'public' }
      await vm.saveLink()
      await flushPromises()
      expect(toss).toHaveBeenCalledTimes(2)
      mocks.post.mockRejectedValueOnce(new Error('failed'))
      vm.linkForm = { url: 'https://example.com', title: '', audience: 'public' }
      await vm.saveLink()
      await flushPromises()
      expect(toss).toHaveBeenCalledTimes(2)
    } finally {
      wrapper.unmount()
    }
  })

  it('counts every document once, and filters by state, words and page', async () => {
    const list = [
      { ...doc, id: 'off', enabled: false, status: 'failed' },
      { ...doc, id: 'bad', status: 'failed' },
      { ...doc, id: 'new', status: 'processing' },
      ...Array.from({ length: 42 }, (_, i) => ({ ...doc, id: `r${i}`, title: `Đổi trả ${i}` })),
    ]
    mocks.get.mockResolvedValue({ data: { documents: list } })
    const { wrapper, vm } = mountPage()
    try {
      await flushPromises()
      expect(vm.stateTiles.map((tile: any) => tile.count)).toEqual(['45', '42', '1', '1', '1'])
      expect(wrapper.findAll('.document-link')).toHaveLength(20)
      vm.stateFilter = 'failed'
      await flushPromises()
      expect(vm.visibleDocuments.map((d: any) => d.id)).toEqual(['bad'])
      vm.stateFilter = 'all'
      vm.search = 'doi tra 1'
      await flushPromises()
      expect(vm.visibleDocuments).toHaveLength(11)
      vm.search = ''
      await flushPromises()
      vm.page = 3
      await flushPromises()
      expect(wrapper.findAll('.document-link')).toHaveLength(5)
      // The list refreshes with fewer documents: the last page that is left is shown.
      mocks.get.mockResolvedValue({ data: { documents: list.slice(0, 22) } })
      await vm.load()
      await flushPromises()
      expect(vm.page).toBe(2)
      expect(wrapper.findAll('.document-link')).toHaveLength(2)
    } finally {
      wrapper.unmount()
    }
  })

  it('leaves a person who may only look without anything that changes a document', async () => {
    Object.assign(auth, { canEdit: () => false, tenantPerms: { role: 'member' } })
    const { wrapper } = mountPage()
    try {
      await flushPromises()
      expect(wrapper.find('.document-link').exists()).toBe(true)
      for (const icon of ['mdi-upload', 'mdi-text-box-plus-outline', 'mdi-link-variant']) expect(wrapper.find(`[prepend-icon="${icon}"]`).exists()).toBe(false)
      for (const icon of ['mdi-refresh', 'mdi-archive-arrow-down-outline']) expect(wrapper.find(`[icon="${icon}"]`).exists()).toBe(false)
      expect(wrapper.find('[data-testid="kb-row-tags"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="tab-drive"]').exists()).toBe(false)
      expect(wrapper.get('.document-actions v-switch').attributes('disabled')).toBe('true')
    } finally {
      wrapper.unmount()
      Object.assign(auth, { canEdit: () => true, tenantPerms: { role: 'owner' } })
    }
  })

  it('tags an existing document from its row and sends nothing but the tags', async () => {
    const plain = { ...doc, source: 'astra_import', tags: [] as string[] }
    mocks.get.mockImplementation(async () => ({ data: {
      documents: [plain], tags: plain.tags.map((tag) => ({ tag, documents: 1 })),
    } }))
    mocks.patch.mockImplementation(async (_url: string, body: { tags: string[] }) => ({ data: Object.assign(plain, body) }))
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      const vm = wrapper.vm as any
      const button = () => wrapper.get('[data-testid="kb-row-tags"]')
      expect(button().text()).toBe('kb_tags_add')

      await button().trigger('click')
      expect(vm.tagDialog).toBe(true)
      expect(vm.docDialog).toBe(false)
      await vm.saveTags()
      expect(mocks.patch).not.toHaveBeenCalled()
      expect(vm.tagDialog).toBe(false)

      await button().trigger('click')
      vm.rowTags = ['bảo hành']
      expect(plain.tags).toEqual([])
      await vm.saveTags()
      await flushPromises()
      expect(mocks.patch.mock.calls).toEqual([[`${base}/${doc.id}`, { tags: ['bảo hành'] }]])
      expect(vm.tagDialog).toBe(false)
      expect(wrapper.findAll('[data-testid="kb-doc-tag"]').map((c) => c.text())).toEqual(['bảo hành'])
      expect(vm.knownTags).toEqual(['bảo hành'])
      expect(button().text()).toBe('kb_tags_edit')

      vm.view = 'archived'
      await flushPromises()
      expect(wrapper.find('[data-testid="kb-row-tags"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it.each([
    [{ error: 'invalid_tag', message: 'nhãn "a/b" không hợp lệ' }, 'kb_tags_invalid'],
    [{ error: 'too_many_tags', max: 20 }, 'kb_tags_too_many'],
    [{ error: 'index_busy' }, 'kb_index_busy'],
    [{ error: 'reindex_failed', message: 'timeout' }, 'kb_update_failed'],
  ])('keeps the tags being edited and explains %o', async (data, message) => {
    mocks.patch.mockRejectedValue({ response: { data } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      const vm = wrapper.vm as any
      await wrapper.get('[data-testid="kb-row-tags"]').trigger('click')
      vm.rowTags = ['a/b']
      await vm.saveTags()
      expect(vm.snackText).toBe(message)
      expect(vm.tagDialog).toBe(true)
      expect(vm.rowTags).toEqual(['a/b'])
      expect(vm.savingTags).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('toggles a document off through PATCH', async () => {
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    await (wrapper.vm as any).patchDoc(doc, { enabled: false })
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/tenant-1/knowledge/d1', { enabled: false })
  })

  it('opens an existing manual document with its saved text and replaces the content', async () => {
    const manual = { ...doc, source: 'text', file_name: '' }
    const original = 'Nội dung bảo hành\n\n-  Thời hạn 6 tháng'
    const updated = original.replace('6 tháng', '12 tháng')
    mocks.get.mockImplementation(async (path: string) => ({
      data: path === `${base}/${manual.id}`
        ? { document: manual, summary: { status: 'ready', text: 'Tóm tắt cũ' }, content: original }
        : { documents: [manual] },
    }))
    mocks.patch.mockResolvedValue({ data: manual })
    const wrapper = shallowMount(Knowledge, {
      global: { mocks: { $t: (k: string) => k }, stubs: { VTextarea: TextAreaField }, renderStubDefaultSlot: true },
    })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      expect(mocks.get).toHaveBeenCalledWith(`${base}/${manual.id}`, { params: { include_content: true } })
      await wrapper.get('[data-testid="kb-edit-document"]').trigger('click')
      const textarea = wrapper.get<HTMLTextAreaElement>('[data-testid="kb-edit-content"]')
      expect(textarea.element.value).toBe(original)
      await textarea.setValue(updated)
      await wrapper.get('[data-testid="kb-save-document"]').trigger('click')
      await flushPromises()
      expect(mocks.patch).toHaveBeenCalledWith(`${base}/${manual.id}`, { content: updated })
      expect(wrapper.text()).not.toContain('Tóm tắt cũ')
      expect(wrapper.text()).toContain('kb_text_saved')
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps polling a queued summary after editing a new manual document', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const manual = { ...doc, source: 'text', file_name: '', summary_status: 'queued' }
    let ready = false
    mocks.get.mockImplementation(async (path: string) => {
      if (path !== `${base}/${manual.id}`) return { data: { documents: [manual] } }
      return { data: {
        document: ready ? { ...manual, summary_status: 'ready' } : manual,
        content: 'Nội dung cũ',
        summary: ready ? { status: 'ready', text: 'Tóm tắt nội dung mới' } : { status: 'queued' },
      } }
    })
    mocks.patch.mockResolvedValue({ data: manual })
    const wrapper = shallowMount(Knowledge, {
      global: { mocks: { $t: (k: string) => k }, stubs: { VTextarea: TextAreaField }, renderStubDefaultSlot: true },
    })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="kb-edit-document"]').trigger('click')
      await wrapper.get<HTMLTextAreaElement>('[data-testid="kb-edit-content"]').setValue('Nội dung mới')
      await wrapper.get('[data-testid="kb-save-document"]').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('kb_summary_queued')
      expect(mocks.patch).toHaveBeenCalledWith(`${base}/${manual.id}`, { content: 'Nội dung mới' })
      ready = true
      await vi.advanceTimersByTimeAsync(4000)
      expect(wrapper.get('.document-summary').text()).toBe('Tóm tắt nội dung mới')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('imports a public URL with the chosen audience and reloads the processing document', async () => {
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [], firecrawl_enabled: true } })
      .mockResolvedValueOnce({ data: { documents: [{ ...linkDoc, status: 'processing', chunk_count: 0 }], firecrawl_enabled: true } })
      .mockResolvedValueOnce({ data: { document: linkDoc, summary: { status: 'missing' } } })
    mocks.post.mockResolvedValueOnce({ data: { ...linkDoc, status: 'processing', chunk_count: 0, summary_status: 'queued' } })
    const wrapper = mountLinkImport()
    try {
      await flushPromises()
      await wrapper.get('[data-testid="kb-add-link"]').trigger('click')
      await wrapper.get('[data-testid="kb-link-url"]').setValue(`  ${linkDoc.source_url}  `)
      await wrapper.get('[data-testid="kb-link-title"]').setValue(' Bảo hành ')
      await wrapper.get('[data-testid="kb-link-audience"]').setValue('internal')
      await wrapper.get('[data-testid="kb-link-form"]').trigger('submit')
      await flushPromises()
      expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/knowledge/url', {
        url: linkDoc.source_url,
        title: linkDoc.title,
        audience: 'internal',
      })
      expect((wrapper.vm as any).snackText).toBe('kb_summary_auto_started')
      expect(wrapper.text()).toContain('kb_link_extracting')
      expect(wrapper.text()).toContain('kb_source_link')
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      const source = wrapper.get('[data-testid="kb-source-url"]')
      expect(source.attributes('href')).toBe(linkDoc.source_url)
      expect(source.attributes('rel')).toContain('noopener')
    } finally {
      wrapper.unmount()
    }
  })

  it('directs the user to AI Engine when Firecrawl is missing', async () => {
    const wrapper = mountLinkImport()
    try {
      await flushPromises()
      await wrapper.get('[data-testid="kb-add-link"]').trigger('click')
      expect(wrapper.get('[data-testid="kb-firecrawl-setup"]').text()).toContain('nav_ai_engines')
      await wrapper.get('[data-testid="kb-link-url"]').setValue(linkDoc.source_url)
      await wrapper.get('[data-testid="kb-link-form"]').trigger('submit')
      expect(mocks.post).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
    }
  })

  it('rejects unsafe URL schemes in the form and as a stored source', async () => {
    const unsafeURL = 'javascript:alert(1)'
    const unsafeDoc = { ...linkDoc, source_url: unsafeURL }
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [unsafeDoc], firecrawl_enabled: true } })
      .mockResolvedValueOnce({ data: { document: unsafeDoc, summary: { status: 'missing' } } })
    const wrapper = mountLinkImport()
    try {
      await flushPromises()
      await wrapper.get('[data-testid="kb-add-link"]').trigger('click')
      await wrapper.get('[data-testid="kb-link-url"]').setValue(unsafeURL)
      await wrapper.get('[data-testid="kb-link-form"]').trigger('submit')
      expect(wrapper.get('[data-testid="kb-link-error"]').text()).toBe('kb_link_invalid')
      expect(mocks.post).not.toHaveBeenCalled()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      expect(wrapper.find('[data-testid="kb-source-url"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('shows a saved summary for an indexing failure without rendering technical errors or chunks', async () => {
    const failedDoc = { ...doc, status: 'failed', error: 'vector upsert: context deadline exceeded' }
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [failedDoc] } })
      .mockResolvedValueOnce({
        data: { document: failedDoc, summary: { status: 'ready', text: 'Bảo hành trong 12 tháng.' }, chunks: [{ content: 'Raw passage' }] },
      })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      expect(wrapper.get('.document-summary').text()).toBe('Bảo hành trong 12 tháng.')
      expect(wrapper.text()).toContain('kb_index_failed')
      expect(wrapper.text()).not.toContain('context deadline exceeded')
      expect(wrapper.text()).not.toContain('Raw passage')
      expect(mocks.post).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
    }
  })

  it('shows a short persisted automatic-summary error and keeps retry available', async () => {
    const failedSummaryDoc = { ...doc, summary_status: 'failed' }
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [failedSummaryDoc] } })
      .mockResolvedValueOnce({
        data: { document: failedSummaryDoc, summary: { status: 'failed', error: 'summary_no_ai', detail: 'provider connection refused' } },
      })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('kb_summary_no_ai')
      expect(wrapper.get('[data-testid="kb-generate-summary"]').text()).toBe('kb_retry')
      expect(wrapper.text()).not.toContain('provider connection refused')
    } finally {
      wrapper.unmount()
    }
  })

  it('does not offer retry when the persisted summary failure is a size limit', async () => {
    const oversized = { ...doc, summary_status: 'failed' }
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [oversized] } })
      .mockResolvedValueOnce({ data: { document: oversized, summary: { status: 'failed', error: 'summary_too_large' } } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('kb_summary_too_large')
      expect(wrapper.find('[data-testid="kb-generate-summary"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('polls an automatically queued summary while extraction finishes', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const extracting = { ...doc, status: 'processing', chunk_count: 0, summary_status: 'queued' }
    let detailLoads = 0
    mocks.get.mockImplementation(async (path: string) => {
      if (path !== `${base}/${doc.id}`) return { data: { documents: [extracting] } }
      detailLoads++
      return detailLoads === 1
        ? { data: { document: extracting, summary: { status: 'queued' } } }
        : { data: { document: doc, summary: { status: 'ready', text: 'Tóm tắt tự động' } } }
    })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('kb_summary_queued')

      await vi.advanceTimersByTimeAsync(4000)
      expect(wrapper.get('.document-summary').text()).toBe('Tóm tắt tự động')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('generates a missing summary and refreshes the dialog when it is ready', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [doc] } })
      .mockResolvedValueOnce({ data: { document: doc, summary: { status: 'missing' } } })
      .mockResolvedValueOnce({ data: { document: doc, summary: { status: 'ready', text: 'Mũ bảo hành 12 tháng.' } } })
    mocks.post.mockResolvedValueOnce({ data: { summary: { status: 'processing' } } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="kb-generate-summary"]').trigger('click')
      await flushPromises()
      expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/knowledge/d1/summary')
      expect(wrapper.text()).toContain('kb_summary_processing')

      await vi.advanceTimersByTimeAsync(4000)
      expect(wrapper.get('.document-summary').text()).toBe('Mũ bảo hành 12 tháng.')
      expect(wrapper.find('[data-testid="kb-generate-summary"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('keeps the attachment editor mounted through a failed summary poll and retry', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    mocks.get
      .mockResolvedValueOnce({ data: { documents: [doc] } })
      .mockResolvedValueOnce({ data: { document: doc, images: [image], summary: { status: 'processing' } } })
      .mockRejectedValueOnce(new Error('temporary connection problem'))
      .mockResolvedValueOnce({ data: { document: doc, images: [image], summary: { status: 'ready', text: 'Tóm tắt bảo hành' } } })
    const wrapper = shallowMount(Knowledge, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    try {
      await flushPromises()
      await wrapper.get('.document-link').trigger('click')
      await flushPromises()
      const editor = wrapper.getComponent(KnowledgeDocumentImages).vm
      await vi.advanceTimersByTimeAsync(4000)
      expect(wrapper.text()).toContain('kb_summary_load_failed')
      expect(wrapper.getComponent(KnowledgeDocumentImages).vm).toBe(editor)
      await (wrapper.vm as any).retryDetail()
      expect(wrapper.getComponent(KnowledgeDocumentImages).vm).toBe(editor)
      expect(wrapper.get('.document-summary').text()).toBe('Tóm tắt bảo hành')
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })
})

describe('Knowledge document images', () => {
  it('keeps the AI caption as a draft, saves it explicitly, and can disable and delete the image', async () => {
    const caption = 'Bảng thời gian bảo hành'
    mocks.post.mockReset().mockResolvedValueOnce({ data: { caption } })
    mocks.patch.mockReset()
      .mockResolvedValueOnce({ data: { ...image, caption } })
      .mockResolvedValueOnce({ data: { ...image, caption, enabled: false } })
    mocks.delete.mockReset().mockResolvedValueOnce({ status: 204 })
    const wrapper = shallowMount(KnowledgeDocumentImages, {
      props: { base, documentId: doc.id, images: [image], drafts: [], canEdit: true },
      global: { stubs: { VTextField: LinkField }, renderStubDefaultSlot: true },
    })
    try {
      const vm = wrapper.vm as any
      await vm.describe(image)
      expect(mocks.post).toHaveBeenCalledWith(`${base}/${doc.id}/images/${image.id}/describe`, undefined, expect.objectContaining({ signal: expect.any(AbortSignal) }))
      expect(mocks.patch).not.toHaveBeenCalled()
      expect(wrapper.get('input[type="text"], input:not([type])').element).toHaveProperty('value', caption)
      await vm.patch(image, { caption })
      expect(wrapper.emitted('update:images')?.[0]).toEqual([[{ ...image, caption }]])
      await vm.patch({ ...image, caption }, { enabled: false })
      expect(mocks.patch).toHaveBeenLastCalledWith(`${base}/${doc.id}/images/${image.id}`, { enabled: false })
      await vm.removeImage(image)
      expect(mocks.delete).toHaveBeenCalledWith(`${base}/${doc.id}/images/${image.id}`)
      expect(wrapper.emitted('update:images')?.at(-1)).toEqual([[]])
    } finally {
      wrapper.unmount()
    }
  })

  it('uses protected same-tenant URLs for preview and releases the blob when invalidated', async () => {
    mocks.get.mockReset().mockResolvedValueOnce({ data: new Blob(['png'], { type: 'image/png' }) })
    const createURL = vi.spyOn(URL, 'createObjectURL')
    const revokeURL = vi.spyOn(URL, 'revokeObjectURL')
    const wrapper = shallowMount(KnowledgeImagePreview, { props: { base, image, alt: image.caption } })
    try {
      await flushPromises()
      expect(mocks.get).toHaveBeenCalledWith(image.url.slice('/api/v1'.length), expect.objectContaining({ responseType: 'blob' }))
      const blobURL = createURL.mock.results[0]?.value
      expect(wrapper.get('img').attributes('src')).toBe(blobURL)
      await wrapper.setProps({ image: { ...image, url: image.url.replace('tenant-1', 'tenant-2') } })
      expect(wrapper.text()).toBe('kb_images_preview_failed')
      expect(mocks.get).toHaveBeenCalledTimes(1)
      expect(revokeURL).toHaveBeenCalledWith(blobURL)
    } finally {
      wrapper.unmount()
      createURL.mockRestore()
      revokeURL.mockRestore()
    }
  })
})

describe('Knowledge playground', () => {
  const PreviewChannelField = defineComponent({
    props: ['modelValue', 'items'],
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('select', {
      value: props.modelValue,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
    }, props.items.map((item: { title: string; value: string }) => h('option', { value: item.value }, item.title))),
  })

  function mountPlayground() {
    return shallowMount(KnowledgePlayground, {
      props: { base, isAdmin: true },
      global: { stubs: { ChannelSelect: false, VSelect: PreviewChannelField }, renderStubDefaultSlot: true },
    })
  }

  it('automatically uses the only OA channel in new and continuing chats', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [{ id: 'oa-bbi', name: 'BBI' }] })
    mocks.post.mockReset().mockResolvedValue({ data: { answer: 'Có tài liệu.', session_id: 'preview-1' } })
    const wrapper = mountPlayground()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      expect(wrapper.get<HTMLSelectElement>('[data-testid="kb-chat-channel"]').element.value).toBe('oa-bbi')
      vm.chatInput = { focus: vi.fn() }
      vm.question = 'Thời gian bảo hành?'
      await vm.sendQuestion()
      vm.question = 'Áp dụng cho mũ nào?'
      await vm.sendQuestion()
      expect(mocks.post).toHaveBeenNthCalledWith(1, `${base}/chat-preview`, {
        question: 'Thời gian bảo hành?', agent_type: 'public', channel_id: 'oa-bbi',
      }, expect.any(Object))
      expect(mocks.post).toHaveBeenNthCalledWith(2, `${base}/chat-preview`, {
        question: 'Áp dụng cho mũ nào?', agent_type: 'public', channel_id: 'oa-bbi', session_id: 'preview-1',
      }, expect.any(Object))
    } finally {
      wrapper.unmount()
    }
  })

  it('uses the default team for multiple channels and discards the old reply when switching', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [{ id: 'oa-a', name: 'OA A' }, { id: 'oa-b', name: 'OA B' }] })
    let finishFirst!: (value: { data: { answer: string; session_id: string } }) => void
    mocks.post.mockReset()
      .mockReturnValueOnce(new Promise(resolve => { finishFirst = resolve }))
      .mockResolvedValueOnce({ data: { answer: 'Trả lời mới', session_id: 'new-preview' } })
    const wrapper = mountPlayground()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      const channelField = wrapper.get<HTMLSelectElement>('[data-testid="kb-chat-channel"]')
      expect(channelField.element.value).toBe('')
      vm.chatInput = { focus: vi.fn() }
      vm.question = 'Câu hỏi cũ'
      const oldReply = vm.sendQuestion()
      const [, , oldRequest] = mocks.post.mock.calls[0]!
      expect(mocks.post).toHaveBeenNthCalledWith(1, `${base}/chat-preview`, {
        question: 'Câu hỏi cũ', agent_type: 'public',
      }, expect.any(Object))
      await channelField.setValue('oa-b')
      expect(oldRequest.signal.aborted).toBe(true)
      finishFirst({ data: { answer: 'Câu trả lời cũ', session_id: 'old-preview' } })
      await oldReply
      vm.question = 'Câu hỏi mới'
      await vm.sendQuestion()
      expect(mocks.post).toHaveBeenNthCalledWith(2, `${base}/chat-preview`, {
        question: 'Câu hỏi mới', agent_type: 'public', channel_id: 'oa-b',
      }, expect.any(Object))
      expect(wrapper.text()).toContain('Trả lời mới')
      expect(wrapper.text()).not.toContain('Câu trả lời cũ')
    } finally {
      wrapper.unmount()
    }
  })

  it('ignores the OA channel list from a tenant that is no longer open', async () => {
    const nextBase = '/tenants/tenant-2/knowledge'
    let finishFirst!: (value: { data: { id: string; name: string }[] }) => void
    mocks.get.mockReset()
      .mockReturnValueOnce(new Promise(resolve => { finishFirst = resolve }))
      .mockResolvedValueOnce({ data: [{ id: 'oa-next', name: 'Kênh mới' }] })
    mocks.post.mockReset().mockResolvedValue({ data: { answer: 'Dữ liệu mới', session_id: 'new-preview' } })
    const wrapper = mountPlayground()
    try {
      const vm = wrapper.vm as any
      expect(wrapper.get('[role="status"]').text()).toBe('kb_chat_channels_loading')
      const [, oldRequest] = mocks.get.mock.calls[0]!
      await wrapper.setProps({ base: nextBase })
      finishFirst({ data: [{ id: 'oa-old', name: 'Kênh cũ' }] })
      await flushPromises()
      expect(oldRequest.signal.aborted).toBe(true)
      expect(wrapper.text()).not.toContain('kb_chat_channels_loading')
      const channelField = wrapper.get<HTMLSelectElement>('[data-testid="kb-chat-channel"]')
      expect(channelField.element.value).toBe('oa-next')
      expect(channelField.text()).not.toContain('Kênh cũ')
      vm.chatInput = { focus: vi.fn() }
      vm.question = 'Câu hỏi của tenant mới'
      await vm.sendQuestion()
      expect(mocks.post).toHaveBeenCalledWith(`${nextBase}/chat-preview`, {
        question: 'Câu hỏi của tenant mới', agent_type: 'public', channel_id: 'oa-next',
      }, expect.any(Object))
    } finally {
      wrapper.unmount()
    }
  })

  it('shows the fallback and preserves chat with the default configuration if channel discovery fails', async () => {
    mocks.get.mockReset().mockRejectedValue(new Error('request timed out'))
    mocks.post.mockReset().mockResolvedValue({ data: { answer: 'Có tài liệu.', session_id: 'preview-1' } })
    const wrapper = mountPlayground()
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      expect(mocks.get).toHaveBeenCalledWith(`${base}/chat-preview/channels`, {
        signal: expect.any(AbortSignal), timeout: 7000,
      })
      expect(wrapper.get('[role="status"]').text()).toBe('kb_chat_channels_fallback')
      vm.chatInput = { focus: vi.fn() }
      vm.question = 'Thời gian bảo hành?'
      await vm.sendQuestion()
      expect(mocks.post).toHaveBeenCalledWith(`${base}/chat-preview`, {
        question: 'Thời gian bảo hành?', agent_type: 'public',
      }, expect.any(Object))
    } finally {
      wrapper.unmount()
    }
  })

  it('shows the image in the bot response and counts matched images by document in search', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: [] })
    mocks.post.mockReset()
      .mockResolvedValueOnce({ data: { answer: 'Xem bảng bên dưới.', session_id: 'preview-1', images: [image] } })
      .mockResolvedValueOnce({ data: {
        hits: [{ document_id: doc.id, title: doc.title, content: 'Một đoạn', score: 1 },
          { document_id: 'd2', title: 'Tài liệu khác', content: 'Đoạn khác', score: 0.6 }],
        images: [image],
      } })
    const wrapper = shallowMount(KnowledgePlayground, {
      props: { base, isAdmin: true },
      global: { renderStubDefaultSlot: true },
    })
    try {
      const vm = wrapper.vm as any
      await flushPromises()
      vm.question = 'Thời gian bảo hành?'
      vm.chatInput = { focus: vi.fn() }
      await vm.sendQuestion()
      await flushPromises()
      expect(wrapper.getComponent(KnowledgeImagePreview).props('image')).toEqual(image)
      expect(wrapper.get('figcaption').text()).toBe(image.caption)
      vm.mode = 'search'
      vm.searchQuery = 'bảo hành'
      await vm.runSearch()
      await flushPromises()
      const results = wrapper.findAll('.search-hit')
      expect(results[0]?.find('.hit-image-count').exists()).toBe(true)
      expect(results[1]?.find('.hit-image-count').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })
})

describe('Knowledge tags input', () => {
  it('normalizes tags like the server', async () => {
    const { normalizeTag } = await import('../components/KnowledgeTagsInput.vue')
    expect(normalizeTag('  Công   Nợ ')).toBe('công nợ')
    expect(normalizeTag('công nợ')).toBe('công nợ')
  })
})
