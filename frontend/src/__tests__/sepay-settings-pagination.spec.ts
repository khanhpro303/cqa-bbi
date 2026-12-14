// @vitest-environment happy-dom
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia } from 'pinia'
import { defineComponent, h } from 'vue'
import SePaySettings from '../components/settings/SePaySettings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const Container = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})
const Table = defineComponent({
  setup: (_, { slots, attrs }) => () => h('table', attrs, slots.default?.()),
})
const Pagination = defineComponent({
  name: 'VPagination',
  props: ['modelValue', 'length', 'totalVisible', 'density', 'ariaLabel'],
  emits: ['update:modelValue'],
  setup: (_, { slots, attrs }) => () => h('nav', attrs, slots.default?.()),
})
const stubs = {
  VAlert: Container,
  VBtn: Container,
  VCard: Container,
  VIcon: Container,
  VPagination: Pagination,
  VProgressLinear: Container,
  VRadio: Container,
  VRadioGroup: Container,
  VSnackbar: Container,
  VTable: Table,
  VTextField: Container,
}

interface Deferred<T> {
  promise: Promise<T>
  resolve: (value: T) => void
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

function settings(account: string, page: number, total = 11) {
  return {
    webhook_path: '/webhook',
    webhook_url: 'https://cqa.test/webhook',
    status: { auth_type: 'hmac', has_secret: true, secret_hint: '1234' },
    last_received_at: '2026-12-14T02:00:00Z',
    accounts: [{ gateway: 'VCB', account_number: account, count: 2, last_at: '2026-12-14T02:00:00Z' }],
    accounts_total: total,
    accounts_page: page,
    active_jobs: 1,
  }
}

const wrappers: VueWrapper[] = []

function render(tenantId = 'tenant-a') {
  const wrapper = mount(SePaySettings, {
    props: { tenantId },
    global: { plugins: [createPinia()], stubs, renderStubDefaultSlot: true },
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('SePay settings account pagination', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    vi.stubGlobal('localStorage', {
      getItem: vi.fn(() => null),
      setItem: vi.fn(),
      removeItem: vi.fn(),
    })
  })

  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
    vi.unstubAllGlobals()
  })

  it('requests ten-account pages and shows a compact accessible paginator', async () => {
    api.get
      .mockResolvedValueOnce({ data: settings('111111', 1) })
      .mockResolvedValueOnce({ data: settings('222222', 2) })

    const wrapper = render()
    await flushPromises()

    expect(api.get).toHaveBeenNthCalledWith(1, '/tenants/tenant-a/settings/sepay', { params: { page: 1 } })
    expect(wrapper.text()).toContain('111111')
    expect(wrapper.text()).toContain('1–10 trong 11 tài khoản')
    const pagination = wrapper.getComponent(Pagination)
    expect(pagination.props()).toMatchObject({ length: 2, totalVisible: 5, ariaLabel: 'Chuyển trang tài khoản SePay' })

    pagination.vm.$emit('update:modelValue', 2)
    await flushPromises()

    expect(api.get).toHaveBeenNthCalledWith(2, '/tenants/tenant-a/settings/sepay', { params: { page: 2 } })
    expect(wrapper.text()).toContain('222222')
    expect(wrapper.text()).toContain('11–11 trong 11 tài khoản')
  })

  it('does not render a stale account page after the tenant changes', async () => {
    const oldTenant = deferred<{ data: ReturnType<typeof settings> }>()
    api.get.mockImplementation((url: string) => {
      if (url.includes('tenant-a')) return oldTenant.promise
      return Promise.resolve({ data: settings('TENANT-B', 1, 1) })
    })

    const wrapper = render()
    await wrapper.setProps({ tenantId: 'tenant-b' })
    await flushPromises()
    oldTenant.resolve({ data: settings('TENANT-A', 1, 1) })
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/tenants/tenant-b/settings/sepay', { params: { page: 1 } })
    expect(wrapper.text()).toContain('TENANT-B')
    expect(wrapper.text()).not.toContain('TENANT-A')
  })

  it('keeps the loaded page selected after an error so the same page can be retried', async () => {
    api.get
      .mockResolvedValueOnce({ data: settings('PAGE-ONE', 1) })
      .mockRejectedValueOnce({ response: { data: { error: 'Không tải được trang.' } } })
      .mockResolvedValueOnce({ data: settings('PAGE-TWO', 2) })

    const wrapper = render()
    await flushPromises()
    const pagination = wrapper.getComponent(Pagination)

    pagination.vm.$emit('update:modelValue', 2)
    await flushPromises()

    expect(pagination.props('modelValue')).toBe(1)
    expect(wrapper.text()).toContain('PAGE-ONE')
    expect(wrapper.text()).toContain('Không tải được trang.')

    pagination.vm.$emit('update:modelValue', 2)
    await flushPromises()

    expect(api.get).toHaveBeenCalledTimes(3)
    expect(pagination.props('modelValue')).toBe(2)
    expect(wrapper.text()).toContain('PAGE-TWO')
  })

  it('preserves unsaved authentication choices and the current status while paging accounts', async () => {
    const nextPage = settings('PAGE-TWO', 2)
    nextPage.status = { auth_type: 'hmac', has_secret: false, secret_hint: 'changed' }
    api.get
      .mockResolvedValueOnce({ data: settings('PAGE-ONE', 1) })
      .mockResolvedValueOnce({ data: nextPage })

    const wrapper = render()
    await flushPromises()
    ;(wrapper.vm as any).authType = 'apikey'
    await flushPromises()

    wrapper.getComponent(Pagination).vm.$emit('update:modelValue', 2)
    await flushPromises()

    expect((wrapper.vm as any).authType).toBe('apikey')
    expect(wrapper.text()).toContain('kết thúc bằng …1234')
    expect(wrapper.text()).not.toContain('Chưa kết nối')
    expect(wrapper.text()).toContain('PAGE-TWO')
  })
})
