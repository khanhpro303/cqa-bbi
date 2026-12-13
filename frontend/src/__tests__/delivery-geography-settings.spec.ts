// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ref } from 'vue'
import DeliveryGeographySettings from '../components/settings/DeliveryGeographySettings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ locale: ref('vi'), t: (key: string) => key }) }))
vi.mock('leaflet', () => ({ default: {} }))

const provinces = [
  { code: '01', name: 'Hà Nội' },
  { code: '48', name: 'Đà Nẵng' },
  { code: '79', name: 'TP. Hồ Chí Minh' },
  { code: '92', name: 'Cần Thơ' },
]
const geography = {
  zones: [
    { id: 'north', extra_days: 7, province_codes: ['01'] },
    { id: 'central', extra_days: 5, province_codes: ['48'] },
    { id: 'south', extra_days: 3, province_codes: ['92'] },
    { id: 'hcm', extra_days: 0, province_codes: ['79'] },
  ],
}
const stubs = {
  VAlert: { template: '<div><slot /></div>' },
  VBtn: { props: ['disabled'], emits: ['click'], template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>' },
  VCard: { template: '<div v-bind="$attrs"><slot /></div>' },
  VIcon: true,
  VSkeletonLoader: true,
  VSnackbar: true,
  VTextField: {
    props: ['modelValue', 'label'],
    emits: ['update:modelValue'],
    template: '<input :aria-label="label" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
  },
}

function mountGeography(canEdit = true) {
  return mount(DeliveryGeographySettings, {
    props: { tenantId: 'tenant-1', canEdit },
    global: { stubs, mocks: { $t: (key: string) => key } },
  })
}

function rowNames(wrapper: ReturnType<typeof mountGeography>) {
  return wrapper.findAll('.province-name').map(row => row.text())
}

describe('delivery geography settings', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false }))
    api.get.mockReset().mockResolvedValue({ data: { geography, defaults: geography, provinces } })
    api.put.mockReset().mockImplementation(async (_url: string, body: unknown) => ({ data: body }))
  })
  afterEach(() => vi.unstubAllGlobals())

  it('groups provinces by zone and filters by one zone', async () => {
    const wrapper = mountGeography()
    await flushPromises()

    expect(wrapper.findAll('.group-head strong').map(head => head.text())).toEqual(['Phía Bắc', 'Miền Trung', 'Phía Nam', 'TP. Hồ Chí Minh'])
    expect(wrapper.find('[data-testid="geography-save-bar"]').exists()).toBe(false)

    await wrapper.get('[data-testid="filter-south"]').trigger('click')
    expect(rowNames(wrapper)).toEqual(['Cần Thơ'])
    await wrapper.get('[data-testid="filter-south"]').trigger('click')
    expect(rowNames(wrapper)).toHaveLength(4)
  })

  it('steps zone days, shows the unsaved bar and saves', async () => {
    const wrapper = mountGeography()
    await flushPromises()

    await wrapper.get('[data-testid="zone-north"] button[aria-label^="Thêm 1 ngày"]').trigger('click')
    const bar = wrapper.get('[data-testid="geography-save-bar"]')
    expect(bar.text()).toContain('Có 1 thay đổi chưa lưu')
    expect(wrapper.get('[data-testid="zone-north"] .was').text()).toContain('7')

    await bar.findAll('button').at(-1)!.trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.put.mock.calls[0][1].zones[0]).toMatchObject({ id: 'north', extra_days: 8 })
    expect(wrapper.find('[data-testid="geography-save-bar"]').exists()).toBe(false)
  })

  it('moves a province from its detail row and can discard the change', async () => {
    const wrapper = mountGeography()
    await flushPromises()

    await wrapper.get('[data-code="48"] .province-row').trigger('click')
    expect(wrapper.get('[data-testid="province-detail"]').text()).toContain('Đà Nẵng: ngày theo lịch làm việc + 5 ngày')

    await wrapper.get('[data-testid="move-south"]').trigger('click')
    expect(wrapper.get('[data-testid="province-detail"]').text()).toContain('+ 3 ngày')
    expect(wrapper.find('[data-code="48"] .moved-dot').exists()).toBe(true)
    expect(wrapper.get('[data-testid="geography-save-bar"]').text()).toContain('Có 1 thay đổi chưa lưu')

    await wrapper.get('[data-testid="geography-save-bar"] button').trigger('click')
    expect(wrapper.find('[data-code="48"] .moved-dot').exists()).toBe(false)
    expect(wrapper.find('[data-testid="geography-save-bar"]').exists()).toBe(false)
  })

  it('keeps Ho Chi Minh City fixed and read-only users without edit controls', async () => {
    const wrapper = mountGeography(false)
    await flushPromises()

    expect(wrapper.find('.step-btn').exists()).toBe(false)
    await wrapper.get('[data-code="79"] .province-row').trigger('click')
    expect(wrapper.get('[data-testid="province-detail"]').text()).toContain('TP. Hồ Chí Minh luôn dùng ngày giao gốc')
    expect(wrapper.find('[data-testid="move-south"]').exists()).toBe(false)
  })
})
