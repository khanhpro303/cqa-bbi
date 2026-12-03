// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import JobList from '../views/Jobs/JobList.vue'
import messages from '../i18n/vi'

const mocks = vi.hoisted(() => ({
  auth: {
    tenantPerms: { role: 'admin', permissions: { jobs: 'rwd' } },
    canEdit: vi.fn(() => true),
    canView: vi.fn(() => true),
  },
  jobs: {
    jobs: [] as any[],
    fetchJobs: vi.fn(),
    deleteJob: vi.fn(),
  },
  post: vi.fn(),
  route: { params: { tenantId: 'tenant-a' } },
}))

vi.mock('../stores/auth', () => ({ useAuthStore: () => mocks.auth }))
vi.mock('../stores/jobs', () => ({ useJobStore: () => mocks.jobs }))
vi.mock('../api', () => ({ default: { post: mocks.post } }))
vi.mock('vue-router', () => ({ useRoute: () => mocks.route }))

const Container = defineComponent({ setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()) })
const Table = defineComponent({ setup: (_, { slots, attrs }) => () => h('table', attrs, slots.default?.()) })
const Button = defineComponent({
  props: ['disabled', 'icon', 'to', 'loading'],
  setup: (props, { slots, attrs }) => () =>
    h('button', { ...attrs, disabled: props.disabled, 'data-icon': props.icon, 'data-to': props.to }, slots.default?.()),
})
const RouterLink = defineComponent({
  props: ['to'],
  setup: (props, { slots, attrs }) => () => h('a', { ...attrs, href: String(props.to || '') }, slots.default?.()),
})

const wrappers: VueWrapper[] = []

function renderJobList() {
  const wrapper = mount(JobList, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: messages } })],
      stubs: {
        VAlert: Container,
        VBtn: Button,
        VCard: Container,
        VChip: Container,
        VIcon: Container,
        VTable: Table,
        RouterLink,
      },
    },
  })
  wrappers.push(wrapper)
  return wrapper
}

beforeEach(() => {
  mocks.auth.tenantPerms.role = 'admin'
  mocks.auth.canEdit.mockReturnValue(true)
  mocks.auth.canView.mockReturnValue(true)
  mocks.jobs.jobs = reactive([])
  mocks.jobs.fetchJobs.mockReset().mockResolvedValue(undefined)
  mocks.jobs.deleteJob.mockReset().mockResolvedValue(undefined)
  mocks.post.mockReset().mockResolvedValue({ data: { job_id: 'rec-job' } })
})

afterEach(() => {
  wrappers.splice(0).forEach(w => w.unmount())
})

describe('JobList single-line table and recommendation task creation', () => {
  it('renders single-line job rows with separate description, status, last run, and horizontal actions', async () => {
    mocks.jobs.jobs.push(
      {
        id: 'rec-job',
        tenant_id: 'tenant-a',
        name: 'Gợi ý sản phẩm: làm mới hằng đêm',
        description: 'Mỗi lần chạy đọc lại lịch sử nhập hàng của khách để tính gợi ý sản phẩm.',
        job_type: 'product_recommendations',
        is_active: false,
        last_run_at: null,
        last_run_status: '',
      },
      {
        id: 'cache-job',
        tenant_id: 'tenant-a',
        name: 'Cache khách hàng BBI',
        description: '',
        job_type: 'erp_customer_cache',
        is_active: true,
        last_run_at: '2026-11-30T00:05:07Z',
        last_run_status: 'success',
      },
      {
        id: 'dealer-promo-job',
        tenant_id: 'tenant-a',
        name: 'Đồng bộ khuyến mãi Web Dealer',
        description: 'Đọc thể lệ từ WordPress.',
        job_type: 'web_dealer_promotion_sync',
        is_active: true,
        last_run_at: null,
        last_run_status: '',
      },
    )

    const wrapper = renderJobList()
    await flushPromises()

    const headers = wrapper.findAll('thead th').map(th => th.text())
    expect(headers).toEqual(['Tên công việc', 'Mô tả', 'Trạng thái', 'Chạy lần cuối', 'Thao tác'])

    const rows = wrapper.findAll('tbody tr.job-row')
    expect(rows).toHaveLength(3)

    // First row: description sits in its own truncated single-line element, not stacked under the title
    const firstCells = rows[0]!.findAll('td')
    expect(firstCells[0]!.get('a.job-name-link').text()).toBe('Gợi ý sản phẩm: làm mới hằng đêm')
    expect(firstCells[1]!.get('.job-desc-text').text()).toContain('Mỗi lần chạy đọc lại lịch sử')
    expect(firstCells[1]!.get('.job-desc-text').attributes('title')).toBe('Mỗi lần chạy đọc lại lịch sử nhập hàng của khách để tính gợi ý sản phẩm.')
    expect(firstCells[3]!.text()).toBe('—')
    expect(firstCells[4]!.find('.text-no-wrap').findAll('button')).toHaveLength(2)

    // Second row: empty description falls back to '—' and last_run_at + status stay inline in one non-wrapping container
    const secondCells = rows[1]!.findAll('td')
    expect(secondCells[1]!.text()).toBe('—')
    expect(secondCells[3]!.get('.text-no-wrap').text()).toContain('success')

    expect(rows[2]!.findAll('td')[4]!.findAll('button')).toHaveLength(0)
  })

  it('allows admin to add the product recommendation job when missing and hides button when present', async () => {
    const wrapper = renderJobList()
    await flushPromises()

    const addBtn = wrapper.findAll('button').find(b => b.text() === 'Thêm tác vụ gợi ý sản phẩm')
    expect(addBtn).toBeDefined()
    await addBtn!.trigger('click')
    await flushPromises()

    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-a/recommendations/job')
    expect(mocks.jobs.fetchJobs).toHaveBeenCalledTimes(2)

    mocks.jobs.jobs.push({
      id: 'rec-job',
      tenant_id: 'tenant-a',
      name: 'Gợi ý sản phẩm: làm mới hằng đêm',
      description: '',
      job_type: 'product_recommendations',
      is_active: false,
      last_run_at: null,
      last_run_status: '',
    })
    await flushPromises()
    expect(wrapper.findAll('button').find(b => b.text() === 'Thêm tác vụ gợi ý sản phẩm')).toBeUndefined()
  })
})
