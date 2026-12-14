// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import CampaignFollowUpFields from '../components/crm-campaigns/CampaignFollowUpFields.vue'
import { followUpVariables } from '../components/crm-campaigns/followUpOptions'
import type { CampaignFollowUp } from '../components/crm-campaigns/types'
import viMessages from '../i18n/vi'

const Container = defineComponent({
  setup: (_, { slots }) => () => h('div', slots.default?.()),
})
const Field = defineComponent({
  name: 'FieldStub',
  props: ['modelValue', 'items', 'label', 'rules'],
  emits: ['update:modelValue'],
  setup: () => () => h('div'),
})

function mountFields(followUp: CampaignFollowUp, messageText = 'Anh/chị đã nhận đủ đơn {ma_don} chưa ạ?') {
  return mount(CampaignFollowUpFields, {
    props: {
      modelValue: followUp,
      messageText,
    },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
      stubs: {
        VAlert: Container,
        VRow: Container,
        VCol: Container,
        VSelect: Field,
        VTextField: Field,
      },
      renderStubDefaultSlot: true,
    },
  })
}

describe('CRM Cloudify follow-up fields', () => {
  it('offers every supported Cloudify trigger and previews the order variable', () => {
    const wrapper = mountFields({ trigger: 'delivery_completed', days: 2, time: '09:00' })
    const selects = wrapper.findAllComponents(Field)
    expect(selects[0]?.props('items')).toHaveLength(9)
    expect(selects[0]?.props('items').map((item: { value: string }) => item.value)).toEqual([
      'delivery_created', 'created', 'order_approved', 'order_packed', 'status_changed', 'updated',
      'delivery_started', 'delivery_completed', 'delivery_status',
    ])
    expect(wrapper.text()).toContain('DHWS606343')
    expect(wrapper.text()).toContain('Sau 2 ngày, lúc 09:00')
  })

  it('sends new delivery-list notifications immediately without day or time fields', async () => {
    const wrapper = mountFields({ trigger: 'delivery_created', days: 0, time: '' }, 'Bảng kê {so_bang_ke} lập ngày {ngay}')
    expect(wrapper.text()).toContain('gửi ngay đúng một tin')
    expect(wrapper.text()).toContain('BKGH01212')
    expect(wrapper.text()).not.toContain('Sau 0 ngày')
    expect(wrapper.findAllComponents(Field).some((field) => field.props('label') === 'Gửi sau bao nhiêu ngày *')).toBe(false)
  })

  it('previews a new delivery list with one line per customer', () => {
    const wrapper = mountFields({ trigger: 'delivery_created', days: 0, time: '' },
      'Bảng kê {so_bang_ke}: {so_khach} khách, {so_don} đơn, {tong_gia_tri}\n• {ma_khach}: {so_don_khach} đơn ({ma_don_khach}), {gia_tri_khach}')
    const preview = wrapper.find('.follow-up-preview').text()
    expect(preview).toContain('Bảng kê BKGH01212: 2 khách, 3 đơn, 18.750.000đ')
    expect(preview).toContain('• S062: 2 đơn (DHWS606343, DHWS606350), 12.500.000đ')
    expect(preview).toContain('• K010: 1 đơn (DHWS606361), 6.250.000đ')
  })

  it('offers the delivery list content variables and a default that uses them', () => {
    expect(followUpVariables('delivery_created')).toEqual(expect.arrayContaining(['{so_khach}', '{so_don}', '{tong_gia_tri}', '{ma_khach}', '{so_don_khach}']))
    expect(followUpVariables('created')).not.toContain('{so_khach}')
    const wrapper = mountFields({ trigger: 'delivery_created', days: 0, time: '' }, '')
    const preview = wrapper.find('.follow-up-preview').text()
    expect(preview).toContain('2 khách, 3 đơn, tổng giá trị 18.750.000đ')
    expect(preview).toContain('S062 – Đại lý Minh Phát: 2 đơn')
  })

  it('shows the matching status filters for order and delivery transitions', async () => {
    const wrapper = mountFields({ trigger: 'status_changed', days: 1, time: '10:30' })
    expect(wrapper.findAllComponents(Field)[1]?.props('items')).toHaveLength(6)

    await wrapper.findAllComponents(Field)[0]!.vm.$emit('update:modelValue', 'delivery_status')
    const update = wrapper.emitted<CampaignFollowUp[]>('update:modelValue')?.at(-1)?.[0]
    expect(update?.trigger).toBe('delivery_status')
    await wrapper.setProps({ modelValue: update! })
    await nextTick()
    expect(wrapper.findAllComponents(Field)[1]?.props('items')).toHaveLength(4)
  })

  it('accepts only whole-day intervals from 1 to 365', () => {
    const wrapper = mountFields({ trigger: 'created', days: 1, time: '09:00' })
    const daysField = wrapper.findAllComponents(Field).find((field) => field.props('label') === 'Gửi sau bao nhiêu ngày *')
    const rule = daysField?.props('rules')[0] as (value: number) => true | string
    expect(rule(1)).toBe(true)
    expect(rule(365)).toBe(true)
    expect(rule(0)).toBe('Nhập số ngày nguyên từ 1 đến 365.')
    expect(rule(1.5)).toBe('Nhập số ngày nguyên từ 1 đến 365.')
  })
})
