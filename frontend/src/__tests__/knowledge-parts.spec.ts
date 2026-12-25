// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount, shallowMount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import KnowledgeAudience from '../components/KnowledgeAudience.vue'
import KnowledgeFileDrop from '../components/KnowledgeFileDrop.vue'
import KnowledgeSheets from '../components/KnowledgeSheets.vue'
import KnowledgeTagsInput, { MAX_DOCUMENT_TAGS, tagsProblem } from '../components/KnowledgeTagsInput.vue'
import { fileKind } from '../components/knowledgeFiles'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, values?: { name?: string }) => values?.name ? `${key}:${values.name}` : key, locale: { value: 'vi' } }) }))
enableAutoUnmount(afterEach)
const global = { mocks: { $t: (key: string) => key } }
const file = (name: string, size = 10) => {
  const one = new File(['x'], name, { lastModified: 1 })
  Object.defineProperty(one, 'size', { value: size })
  return one
}

describe('file drop', () => {
  const drop = (wrapper: ReturnType<typeof mountDrop>, files: File[]) => wrapper.get('[data-testid="kb-file-drop"]').trigger('drop', { dataTransfer: { files, types: ['Files'] } })
  const mountDrop = (props: object = {}) => shallowMount(KnowledgeFileDrop, { props: { modelValue: [] as File[], accept: ['.pdf', '.xlsx'], maxMb: 1, ...props }, global })

  it('adds files once and says which ones it refuses', async () => {
    const first = file('a.PDF')
    const wrapper = mountDrop({ modelValue: [first] })
    await drop(wrapper, [file('a.PDF'), file('b.xlsx'), file('c.exe'), file('d.pdf', 1024 ** 2 + 1)])
    const [next] = wrapper.emitted('update:modelValue')![0] as [File[]]
    expect(next.map((one) => one.name)).toEqual(['a.PDF', 'b.xlsx'])
    expect(wrapper.get('[role="alert"]').text()).toBe('kb_file_type:c.exekb_file_size:d.pdf')
  })

  it('takes one file where one is asked for, and keeps it when the next is refused', async () => {
    const wrapper = mountDrop({ modelValue: [file('old.xlsx')], multiple: false })
    await drop(wrapper, [file('bad.exe')])
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    await drop(wrapper, [file('new.xlsx'), file('other.xlsx')])
    expect((wrapper.emitted('update:modelValue')![0] as [File[]])[0].map((one) => one.name)).toEqual(['new.xlsx'])
  })

  it('takes nothing while it is off, and never lets a file open in the page', async () => {
    const wrapper = mountDrop({ disabled: true })
    await drop(wrapper, [file('a.pdf')])
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    const beside = Object.assign(new Event('drop', { cancelable: true }), { dataTransfer: { types: ['Files'] } })
    window.dispatchEvent(beside)
    expect(beside.defaultPrevented).toBe(true)
    wrapper.unmount()
    const after = Object.assign(new Event('drop', { cancelable: true }), { dataTransfer: { types: ['Files'] } })
    window.dispatchEvent(after)
    expect(after.defaultPrevented).toBe(false)
  })

  it('shows why a file failed', () => {
    const bad = file('a.pdf')
    const wrapper = mountDrop({ modelValue: [bad], states: new Map([[bad, { state: 'failed', error: 'why' }]]) })
    expect(wrapper.get('[data-testid="kb-file"]').text()).toContain('why')
  })
})

describe('topic tags', () => {
  const mountTags = (props: object) => shallowMount(KnowledgeTagsInput, { props: { modelValue: [] as string[], ...props }, global })

  it('turns the often used tags on and off, and drops what was half typed', async () => {
    const wrapper = mountTags({ modelValue: ['công nợ'], picks: ['công nợ', 'bảo hành'] })
    const picks = wrapper.findAll('[data-testid="kb-tags-pick"]')
    expect(picks.map((one) => [one.text(), one.attributes('aria-pressed')])).toEqual([['công nợ', 'true'], ['bảo hành', 'false']])
    ;(wrapper.vm as any).typed = 'bao'
    await picks[1]!.trigger('click')
    await picks[0]!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[['công nợ', 'bảo hành']], [[]]])
    expect((wrapper.vm as any).typed).toBe('')
  })

  it('points out a lookalike while it is still being typed', async () => {
    const wrapper = mountTags({ known: ['bảo hành'], limit: 20 })
    ;(wrapper.vm as any).typed = 'Bao  Hanh'
    await flushPromises()
    await wrapper.get('[data-testid="kb-tags-lookalike"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[['bảo hành']]])
    expect(wrapper.find('[data-testid="kb-tags-lookalike"]').exists()).toBe(false)
  })

  it('points out a tag that only differs in its accents', async () => {
    const wrapper = mountTags({ modelValue: ['bao hanh', 'giá sỉ'], known: ['bảo hành', 'giá sỉ'], limit: 20 })
    const [only, ...more] = wrapper.findAll('[data-testid="kb-tags-lookalike"]')
    expect(more).toEqual([])
    await only!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[['bảo hành', 'giá sỉ']]])
  })

  it('stays a plain field where no limit is given', () => {
    const wrapper = mountTags({ modelValue: ['bao hanh', '/'], known: ['bảo hành'] })
    expect(wrapper.find('[data-testid="kb-tags-lookalike"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="kb-tags-input"]').attributes('error-messages')).toBeUndefined()
  })

  it('refuses what the server refuses', () => {
    expect(tagsProblem(['công nợ', 'a.b-c_1'])).toBe('')
    for (const tag of ['a/b', '-a', 'x'.repeat(49)]) expect(tagsProblem([tag])).toBe('kb_tags_invalid')
    expect(tagsProblem(Array.from({ length: MAX_DOCUMENT_TAGS + 1 }, (_, i) => `t${i}`))).toBe('kb_tags_too_many')
  })
})

it('chooses who a document answers', async () => {
  const wrapper = mount(KnowledgeAudience, { props: { modelValue: 'public' }, global: { ...global, stubs: { VIcon: true } } })
  const [open, closed] = wrapper.findAll<HTMLInputElement>('input')
  expect([open!.element.checked, closed!.element.checked]).toEqual([true, false])
  await closed!.trigger('change')
  expect(wrapper.emitted('update:modelValue')).toEqual([['internal']])
})

it('knows a file by its ending, and a page or a note by its source', () => {
  expect(fileKind('Bảng giá.XLSX')).toEqual(fileKind('a.csv'))
  expect(fileKind('a.pdf', 'url').icon).toBe('mdi-web')
  expect(fileKind('unknown').icon).toBe('mdi-text-box-outline')
})

describe('flying sheets', () => {
  const from = new DOMRect(400, 300, 600, 500)
  const kinds = (count: number) => Array.from({ length: count }, () => fileKind('a.pdf'))
  const run = (ms: number) => vi.advanceTimersByTimeAsync(ms)
  beforeEach(() => {
    vi.useFakeTimers()
    vi.stubGlobal('scrollTo', vi.fn())
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('throws a sheet per document into the scene, never more than a handful', async () => {
    const wrapper = shallowMount(KnowledgeSheets)
    const goal = { place: () => ({ x: 900, y: 80, size: 20 }), receive: vi.fn() }
    void wrapper.vm.toss(from, goal, kinds(30))
    await run(100)
    expect(wrapper.findAll('.knowledge-sheet')).toHaveLength(5)
    await run(4000)
    expect(goal.receive.mock.calls.map(([what]) => what)).toEqual(['reach', 'land', 'land', 'land', 'land', 'land'])
    expect(wrapper.find('.knowledge-sheet').exists()).toBe(false)
  })

  it('does nothing where there is no scene, no dialog or no document', async () => {
    const wrapper = shallowMount(KnowledgeSheets)
    const goal = { place: () => null, receive: vi.fn() }
    const open = { ...goal, place: () => ({ x: 1, y: 1, size: 1 }) }
    await wrapper.vm.toss(from, goal, kinds(1))
    await wrapper.vm.toss(from, null, kinds(1))
    await wrapper.vm.toss(undefined, open, kinds(1))
    await wrapper.vm.toss(from, open, [])
    await run(2000)
    expect(wrapper.find('.knowledge-sheet').exists()).toBe(false)
    expect(goal.receive).not.toHaveBeenCalled()
  })

  it('stops when the page is left halfway', async () => {
    const wrapper = shallowMount(KnowledgeSheets)
    const goal = { place: () => ({ x: 900, y: 80, size: 20 }), receive: vi.fn() }
    void wrapper.vm.toss(from, goal, kinds(2))
    await run(100)
    wrapper.unmount()
    await run(4000)
    await flushPromises()
    expect(goal.receive).not.toHaveBeenCalledWith('land')
  })
})
