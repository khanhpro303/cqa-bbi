// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import LocationPicker from '../components/dropship/LocationPicker.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

afterEach(() => {
  vi.clearAllMocks()
})

it('matches a typed province only against the current source list', async () => {
  // The first source answers late, after the form moved to the second one.
  let answerFirst: (value: unknown) => void = () => undefined
  mocks.get.mockImplementation((url: string) => {
    if (url.endsWith('/locations/first')) return new Promise(resolve => { answerFirst = resolve })
    return Promise.resolve({ data: { locations: [{ code: 'B-79', name: 'TP. Hồ Chí Minh' }] } })
  })
  const address = { province: 'Hồ Chí Minh', province_code: '', ward: '', ward_code: '' }
  const wrapper = shallowMount(LocationPicker, { props: { baseUrl: '/x', provider: 'first', sandbox: false, address } })
  await flushPromises()
  await wrapper.setProps({ provider: 'second' })
  await flushPromises()
  answerFirst({ data: { locations: [{ code: 'A-79', name: 'TP. Hồ Chí Minh' }] } })
  await flushPromises()

  const codes = (wrapper.emitted('change') || []).map(([value]) => (value as { province_code?: string }).province_code)
  expect(codes).toContain('B-79')
  expect(codes).not.toContain('A-79')
})
