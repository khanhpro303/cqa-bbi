// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import ChatAttachmentLink from '../components/ChatAttachmentLink.vue'
import ArtifactView from '../components/artifacts/ArtifactView.vue'
import { artifactOfMessageFile, kindOf } from '../components/artifacts/artifactKinds'
import { useArtifactPanelStore } from '../stores/artifactPanel'

const mocks = vi.hoisted(() => ({ get: vi.fn(), docxHTML: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('../components/artifacts/docx', () => ({ docxHTML: mocks.docxHTML }))
vi.mock('../components/artifacts/PdfPages.vue', () => ({ __esModule: true, __isTeleport: false, __isKeepAlive: false, default: { name: 'PdfPages', props: ['blob'], template: '<div data-testid="pdf">{{ blob.size }}</div>' } }))

const Menu = defineComponent({
  props: { modelValue: Boolean, openOnHover: Boolean, disabled: Boolean },
  setup: (props, { slots }) => () => h('div', [slots.activator?.({ props: {} }), props.modelValue ? slots.default?.() : null]),
})
const Chip = defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) })
const global = { mocks: { $t: (key: string) => key }, stubs: { VMenu: Menu, VChip: Chip }, renderStubDefaultSlot: true }
const path = 'tenant-1/conv-1/personal-zalo/ab #1.bin'

beforeEach(() => {
  setActivePinia(createPinia())
  mocks.get.mockReset()
  mocks.docxHTML.mockReset()
})

describe('message files as artifacts', () => {
  it('knows which files have a preview by the name the message gave them', () => {
    const kinds = Object.fromEntries(['a.pdf', 'a.docx', 'a.txt', 'a.xlsx', 'a.csv', 'a.md', 'a.html', 'a.json', 'a.PNG', 'a.doc', 'a.xls', 'a.pptx', 'a.zip', 'a'].map(n => [n, kindOf(n)]))
    expect(kinds).toEqual({ 'a.pdf': 'pdf', 'a.docx': 'docx', 'a.txt': 'text', 'a.xlsx': 'table', 'a.csv': 'table', 'a.md': 'markdown', 'a.html': 'html',
      'a.json': 'code', 'a.PNG': 'image', 'a.doc': 'binary', 'a.xls': 'binary', 'a.pptx': 'binary', 'a.zip': 'binary', a: 'binary' })
  })

  it('points at the message-files route and refuses odd paths', () => {
    expect(artifactOfMessageFile('YCSC101339.pdf', path)).toEqual({
      id: path, name: 'YCSC101339.pdf', tenantId: 'tenant-1', href: '/message-files/conv-1/personal-zalo/ab%20%231.bin',
    })
    for (const bad of [undefined, '', 't/c', 't/../c/x.pdf', 't//x.pdf']) expect(artifactOfMessageFile('a.pdf', bad)).toBeNull()
    expect(artifactOfMessageFile('a.zip', path)).toBeNull()
  })
})

describe('attachment chip', () => {
  it('opens the side panel on click', async () => {
    const wrapper = mount(ChatAttachmentLink, { props: { fileName: 'YCSC101339.pdf', localPath: path }, global })
    await wrapper.get('[data-testid="chat-attachment"]').trigger('click')
    expect(useArtifactPanelStore().active).toMatchObject({ id: path, name: 'YCSC101339.pdf' })
    expect(mocks.get).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('previews in its card inside a dialog, which covers the panel', async () => {
    const overlay = document.createElement('div')
    overlay.className = 'v-overlay'
    document.body.append(overlay)
    mocks.get.mockResolvedValue({ data: { kind: 'text', name: 'a.txt', content_type: '', size: 3, text: 'abc' } })
    const wrapper = mount(ChatAttachmentLink, { props: { fileName: 'a.txt', localPath: path }, global, attachTo: overlay })
    await wrapper.get('[data-testid="chat-attachment"]').trigger('click')
    expect(useArtifactPanelStore().isOpen).toBe(false)
    expect(wrapper.findComponent(Menu).props('modelValue')).toBe(true)
    wrapper.unmount()
    overlay.remove()
  })
})

describe('artifact view of a message file', () => {
  const artifact = artifactOfMessageFile('Hop dong.docx', path)!

  it('frames a Word file with no script and nothing from outside', async () => {
    mocks.get.mockResolvedValueOnce({ data: { kind: 'docx', name: artifact.name, content_type: '', size: 9 } })
      .mockResolvedValueOnce({ data: new Blob(['docx']) })
    mocks.docxHTML.mockResolvedValue('<p>Hợp đồng</p>')
    const wrapper = mount(ArtifactView, { props: { artifact }, global })
    await vi.waitFor(() => expect(wrapper.find('[data-testid="artifact-docx"]').exists()).toBe(true))
    const frame = wrapper.get('[data-testid="artifact-docx"]')
    expect(frame.attributes('sandbox')).toBe('allow-popups')
    expect(frame.attributes('srcdoc')).toContain("default-src 'none'")
    expect(frame.attributes('srcdoc')).toContain('Hợp đồng')
    expect(mocks.get.mock.calls.map(c => c[0])).toEqual(Array(2).fill('/tenants/tenant-1/message-files/conv-1/personal-zalo/ab%20%231.bin'))
    wrapper.unmount()
  })

  it('hands a pdf to the page renderer, and does not fetch a file that is too large', async () => {
    mocks.get.mockResolvedValueOnce({ data: { kind: 'pdf', name: 'a.pdf', content_type: '', size: 4 } }).mockResolvedValueOnce({ data: new Blob(['%PDF']) })
    const wrapper = mount(ArtifactView, { props: { artifact }, global })
    await vi.waitFor(() => expect(wrapper.find('[data-testid="pdf"]').text()).toBe('4'))
    wrapper.unmount()

    mocks.get.mockReset()
    mocks.get.mockResolvedValue({ data: { kind: 'binary', name: 'a.pdf', content_type: '', size: 99999999, too_large: true } })
    const large = mount(ArtifactView, { props: { artifact }, global })
    await flushPromises()
    expect(large.get('[data-testid="artifact-binary"]').text()).toContain('art_too_large')
    expect(mocks.get).toHaveBeenCalledTimes(1)
    large.unmount()
  })
})
