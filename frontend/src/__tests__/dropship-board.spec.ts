// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import Dropship from '../views/Dropship.vue'
import { catalogFixture } from './dropship-catalog.fixture'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get, patch: mocks.patch, post: mocks.post, put: mocks.put } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canEdit: () => true, tenantPerms: { role: 'owner' } }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ params: { tenantId: 'tenant-fixture' } }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, unknown>) => values ? `${key}:${JSON.stringify(values)}` : key, locale: { value: 'vi' } }),
}))

const FieldStub = defineComponent({
  props: { modelValue: [String, Number], label: String, placeholder: String },
  emits: ['update:modelValue'],
  template: '<input :aria-label="label" :placeholder="placeholder" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)">',
})

const address = '/tenants/tenant-fixture/dropship'
const delivering = {
  id: 'ship-1', provider: 'goship', origin: 'carrier', assigned_at: '2026-12-16T01:00:00Z', customer_code: 'S200',
  carrier_code: 'GS6ZE234V6', display_code: 'GAPBLXAE', carrier_key: 'ghn', carrier_name: 'Giao Hàng Nhanh', source_name: 'Goship',
  phase: 'delivering', status_label: 'Đang giao hàng', status_at: '2026-12-16T03:00:00Z', state: 'created', debt_state: 'tracking_only',
  tracking_url: 'https://donhang.ghn.vn/?order_code=GAPBLXAE',
  details: { recipient_name: 'Trần Văn B', weight: 2360, cod: 0, warehouse_hint: 'kệ 3' },
}
const failed = {
  id: 'ship-2', provider: 'goship', origin: 'carrier', carrier_code: 'GS2', display_code: 'SPXVN01', carrier_key: 'spx',
  carrier_name: 'SPX Express', source_name: 'Goship', phase: 'delivery_failed', status_label: 'Giao thất bại', state: 'created',
  debt_state: 'awaiting_identity',
}

function mountPage() {
  return shallowMount(Dropship, {
    global: {
      config: {
        warnHandler: (message) => {
          if (!message.startsWith('Failed to resolve component: v-')) throw new Error(message)
        },
      },
      renderStubDefaultSlot: true,
      stubs: {
        ShipmentCard: false,
        ShipmentDetail: false,
        ShipmentTrack: false,
        ConnectionCard: false,
        VTextField: FieldStub,
        VBtn: defineComponent({ props: { disabled: Boolean, href: String }, template: '<button :disabled="disabled" :data-href="href"><slot /></button>' }),
      },
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

it('shows shipments as tracker cards, problems first, and opens the journey', async () => {
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/shipments') return { data: { shipments: [delivering, failed] } }
    if (url === address + '/shipments/ship-1/events') {
      return { data: { events: [
        { id: 'e2', code: '904', label: 'Đang giao hàng', description: 'Shipper đang giao', phase: 'delivering', at: '2026-12-16T03:00:00Z', source: 'webhook' },
        { id: 'e1', code: '903', label: 'Đã lấy hàng', phase: 'in_transit', at: '2026-12-16T01:00:00Z', source: 'webhook' },
      ] } }
    }
    return { data: {} }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    const cards = wrapper.findAll('.shipment-card')
    expect(cards.map(card => card.find('.shipment-card__code').text())).toEqual(['SPXVN01', 'GAPBLXAE'])
    expect(cards[1].text()).toContain('Đang giao')
    expect(cards[1].text()).toContain('dropship_via_source:{"source":"Goship"}')
    expect(cards[1].findAll('.shipment-track__step.is-done')).toHaveLength(4)
    expect(cards[0].text()).toContain('dropship_status_awaiting_identity')
    expect(wrapper.text()).toContain('dropship_filter_problem')
    expect(wrapper.findAll('button.board-filter .board-filter__count').map(count => count.text())).toEqual(['2', '1', '1', '1', '0', '0'])

    await cards[1].trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith(address + '/shipments/ship-1/events')
    const detail = wrapper.get('.shipment-detail')
    expect(detail.text()).toContain('Shipper đang giao')
    expect(detail.text()).toContain('Trần Văn B')
    expect(detail.text()).toContain('2,36 kg')
    expect(detail.text()).toContain('kệ 3')
    expect(detail.find('[data-href="https://donhang.ghn.vn/?order_code=GAPBLXAE"]').exists()).toBe(true)
    expect(detail.findAll('.shipment-journey__item')).toHaveLength(2)
  } finally {
    wrapper.unmount()
  }
})

it('connects Goship from its catalog profile and runs its webhook actions', async () => {
  let connection = { provider: 'goship', available: true, configured: false, enabled: false, sandbox: false, sandbox_only: false, shop_id: '' }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') return { data: { connections: [connection] } }
    return { data: {} }
  })
  mocks.put.mockImplementation(async () => {
    connection = { ...connection, configured: true, enabled: true, webhook_configured: true, webhook_url: 'https://cqa.example/api/v1/dropship/webhook/c1' } as typeof connection
    return { data: { success: true } }
  })
  mocks.post.mockImplementation(async (url: string) => {
    if (url.endsWith('/actions/register_webhook')) {
      connection = { ...connection, webhook_registered: true } as typeof connection
      return { data: { result: { ok: true, registered: true, message: 'Đã đăng ký webhook', webhooks: [{ id: '12', event: 'Tất cả', endpoint: 'https://cqa.example/api/v1/dropship/webhook/c1', ours: true }] } } }
    }
    return { data: { result: { ok: true, registered: true, message: 'ok' } } }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    const cards = wrapper.findAll('.connection-card')
    expect(cards.map(card => card.text().includes('Goship'))).toEqual([true, false])
    const goship = cards[0]
    expect(goship.text()).toContain('dropship_recommended')
    expect(goship.find('input[aria-label="Shop ID"]').exists()).toBe(false)
    // Goship books nothing, so it has no "allow booking" switch.
    expect(goship.text()).not.toContain('dropship_enabled')

    await goship.get('input[aria-label="Token API"]').setValue('goship-access-token')
    await goship.get('input[aria-label="Client Secret (ký webhook)"]').setValue('goship-client-secret-0123456789')
    await goship.findAll('button').find(button => button.text() === 'dropship_save_connection')!.trigger('click')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledExactlyOnceWith(address + '/connections/goship', {
      enabled: true, sandbox: false, token: 'goship-access-token', webhook_secret: 'goship-client-secret-0123456789',
    })

    const saved = wrapper.findAll('.connection-card')[0]
    expect(saved.text()).toContain('https://cqa.example/api/v1/dropship/webhook/c1')
    expect(saved.get<HTMLInputElement>('input[aria-label="Token API"]').element.value).toBe('')
    expect(saved.get('input[aria-label="Token API"]').attributes('placeholder')).toBe('dropship_secret_saved')
    await saved.findAll('button').find(button => button.text() === 'dropship_action_register_webhook')!.trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith(address + '/connections/goship/actions/register_webhook', { sandbox: false })
    const registered = wrapper.findAll('.connection-card')[0]
    expect(registered.text()).toContain('Đã đăng ký webhook')
    expect(registered.text()).toContain('dropship_webhook_ours')
    expect(registered.text()).toContain('dropship_action_unregister_webhook')
    // Test webhooks need the sandbox connection.
    expect(registered.findAll('button').find(button => button.text() === 'dropship_action_simulate_webhook')!.attributes('disabled')).toBeDefined()
    // Environment, webhook upkeep and test tools stay folded in the technical details.
    const details = registered.get('.connection-card__details')
    expect(details.text()).toContain('dropship_action_unregister_webhook')
    expect(details.text()).toContain('dropship_action_simulate_webhook')
    expect(details.text()).toContain('https://cqa.example/api/v1/dropship/webhook/c1')
    expect(registered.get('.connection-card__actions').text()).not.toContain('dropship_action_unregister_webhook')
    const toggle = registered.get('[data-testid="connection-details-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(toggle.attributes('aria-controls')).toBe(details.attributes('id'))
    expect(toggle.text()).toContain('dropship_connection_on_live · dropship_webhook_on')
    await toggle.trigger('click')
    expect(wrapper.get('[data-testid="connection-details-toggle"]').attributes('aria-expanded')).toBe('true')
  } finally {
    wrapper.unmount()
  }
})

it('keeps "Remove webhook" for a registration whose webhook secret is gone', async () => {
  // Registered at Goship, but no secret saved, so the server sends no webhook URL.
  const connection = { provider: 'goship', available: true, configured: true, enabled: true, sandbox: false, sandbox_only: false, shop_id: '', webhook_registered: true }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') return { data: { connections: [connection] } }
    return { data: {} }
  })
  mocks.post.mockImplementation(async () => ({ data: { result: { ok: true, message: 'ok' } } }))
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    // A registration CQA made counts as receiving webhooks.
    expect(wrapper.findAll('[data-testid="connection-overview"] .board-filter__count')[2].text()).toBe('1')
    const details = wrapper.findAll('.connection-card')[0].get('.connection-card__details')
    expect(details.find('.webhook-box').exists()).toBe(false)
    await details.findAll('button').find(button => button.text() === 'dropship_action_unregister_webhook')!.trigger('click')
    await flushPromises()
    expect(mocks.post).toHaveBeenCalledWith(address + '/connections/goship/actions/unregister_webhook', { sandbox: false })
  } finally {
    wrapper.unmount()
  }
})

it('counts a source as receiving webhooks only while CQA is registered there', async () => {
  // Goship was registered once, then removed: an old webhook time stays.
  const connection = { provider: 'goship', available: true, configured: true, enabled: true, sandbox: false, sandbox_only: false, shop_id: '',
    webhook_configured: true, webhook_url: 'https://cqa.example/api/v1/dropship/webhook/c1', last_webhook_at: '2026-12-20T03:00:00Z' }
  mocks.get.mockImplementation(async (url: string) => {
    if (url === address + '/catalog') return { data: catalogFixture }
    if (url === address + '/connections') return { data: { connections: [connection] } }
    return { data: {} }
  })
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  const wrapper = mountPage()
  try {
    await flushPromises()
    expect(wrapper.findAll('[data-testid="connection-overview"] .board-filter__count')[2].text()).toBe('0')
    expect(wrapper.findAll('.connection-card')[0].findAll('button').some(button => button.text() === 'dropship_action_register_webhook')).toBe(true)
  } finally {
    wrapper.unmount()
  }
})
