// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import DocumentParserCard from '../components/DocumentParserCard.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const saved = { api_url: '', default_api_url: 'https://api.unstructuredapp.io/general/v0/general', strategy: 'hi_res', languages: 'vie', has_key: true, env_configured: false, enabled: true }

describe('DocumentParserCard', () => {
  beforeEach(() => {
    mocks.get.mockReset().mockResolvedValue({ data: saved })
    mocks.put.mockReset().mockResolvedValue({ data: saved })
    mocks.post.mockReset().mockResolvedValue({ data: { ok: true } })
  })

  it('loads the setup without exposing the key and saves edits', async () => {
    const wrapper = shallowMount(DocumentParserCard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/knowledge/parser')
    expect(vm.form).toEqual({ api_url: '', api_key: '', strategy: 'hi_res', languages: 'vie' })
    vm.form.api_key = 'new-key'
    await vm.save(false)
    expect(mocks.put).toHaveBeenCalledWith('/tenants/t1/knowledge/parser', { api_url: '', api_key: 'new-key', strategy: 'hi_res', languages: 'vie', clear_key: false })
    expect(vm.form.api_key).toBe('')
    expect(vm.notice).toEqual({ status: 'saved', detail: undefined })
  })

  it('tests the saved connection only once edits are saved', async () => {
    const wrapper = shallowMount(DocumentParserCard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    await (wrapper.vm as any).test()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/knowledge/parser/test')
    const vm = wrapper.vm as any
    expect(vm.notice.status).toBe('active')

    vm.form.api_url = 'https://parser.example.test'
    await flushPromises()
    expect(vm.notice).toBeNull()
    expect(wrapper.get('[data-testid="dp-save-first"]').text()).toBe('conn_save_before_test')
    await vm.test()
    expect(mocks.post).toHaveBeenCalledTimes(1)
  })

  it('offers a retry when the setup cannot be loaded', async () => {
    mocks.get.mockRejectedValueOnce(new Error('offline'))
    const wrapper = shallowMount(DocumentParserCard, { props: { tenantId: 't1' }, global: { renderStubDefaultSlot: true } })
    await flushPromises()
    expect(wrapper.get('[data-testid="dp-load-error"]').text()).toContain('dp_load_failed')
    await (wrapper.vm as any).load()
    expect(wrapper.find('[data-testid="dp-load-error"]').exists()).toBe(false)
  })
})
