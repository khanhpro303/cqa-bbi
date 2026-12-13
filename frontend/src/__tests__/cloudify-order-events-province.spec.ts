// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import CloudifyOrderWatchEvents, { type CloudifyWatchEvent } from '../components/CloudifyOrderWatchEvents.vue'

const passthrough = (tag: string) => defineComponent({ setup: (_, { slots }) => () => h(tag, slots.default?.()) })
const stubs = {
  'v-table': passthrough('table'),
  'v-chip': passthrough('span'),
  'v-tooltip': defineComponent({
    setup: (_, { slots }) => () => h('span', [slots.activator?.({ props: {} }), h('em', { class: 'tip' }, slots.default?.())]),
  }),
}

function approval(id: string, source?: string, code?: string): CloudifyWatchEvent {
  return {
    ID: id, Kind: 'order_approved', OrderCode: `DH${id}`, CustomerCode: 'KH1', PrevStatus: '', Status: '1',
    DeliveryStatus: 'pending', DeliveryNote: '', CreatedAt: '2026-12-13T03:00:00Z',
    DeliveryProvinceSource: source, DeliveryProvinceCode: code,
  }
}

describe('Cloudify order events: delivery province', () => {
  it('shows where an approval took its province from', () => {
    const wrapper = mount(CloudifyOrderWatchEvents, {
      props: {
        events: [approval('1', 'order', '48'), approval('2', 'customer', '01'), approval('3', 'unknown'), approval('4')],
        provinces: { '48': 'Đà Nẵng', '01': 'Hà Nội' },
        unknownExtraDays: 7,
      },
      global: { stubs },
    })
    const lines = wrapper.findAll('[data-testid="event-province"]')
    expect(lines.map(line => line.text())).toEqual(['Đà Nẵng · từ đơn', 'Hà Nội · từ khách', 'Chưa rõ tỉnh · +7 ngày'])
    expect(lines[2]!.classes()).toContain('text-warning')
    expect(wrapper.text()).toContain('cộng 7 ngày (vùng xa nhất)')
  })
})
