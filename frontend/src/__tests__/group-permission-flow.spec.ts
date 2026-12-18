// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { expect, it } from 'vitest'
import GroupPermissionFlow from '../components/erp-permissions/GroupPermissionFlow.vue'
import vi from '../i18n/vi'
import type { PermissionEndpoint } from '../utils/erp-permission-validation'

function preview(endpoints: PermissionEndpoint[]) {
  return mount(GroupPermissionFlow, {
    props: { endpoints, loading: false, label: (key: string) => key },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi } })],
      stubs: { VIcon: true },
    },
  })
}

it('distinguishes lookups from all three chatbot order actions, even with only actions on', async () => {
  const actions = ['order_create', 'order_update', 'order_cancel'].map(resource => ({ resource, is_enabled: true }))
  const wrapper = preview([...actions, { resource: 'orders', is_enabled: true }])
  expect(wrapper.text()).toContain('Tra cứu: 1 · Đơn nháp: 3')
  await wrapper.setProps({ endpoints: actions })
  expect(wrapper.text()).toContain('Tra cứu: 0 · Đơn nháp: 3')
  expect(wrapper.classes()).toContain('active')
  await wrapper.setProps({ endpoints: actions.map(ep => ({ ...ep, is_enabled: false })) })
  expect(wrapper.text()).toContain('Bật 0/3 quyền')
  expect(wrapper.classes()).not.toContain('active')
})

it('previews the editor filters independently and suppresses stale or incomplete previews', async () => {
  const product = { resource: 'products', is_enabled: true, product_groups_arr: ['A', 'B'], all_brands: true }
  const stock = { resource: 'inventory', is_enabled: true, product_groups_arr: ['C'], brands_arr: ['X'] }
  const wrapper = preview([product, stock])
  const filters = wrapper.findAll('.filter')
  expect(filters[0].text()).toContain('2 nhóm SP')
  expect(filters[0].text()).toContain('Tất cả nhãn hiệu')
  expect(filters[1].text()).toContain('1 nhãn hiệu')
  expect(filters[1].find('[title="C"]').exists()).toBe(true)
  await wrapper.setProps({ endpoints: [{ ...product, is_enabled: false }, { ...stock, brands_arr: [] }] })
  expect(wrapper.findAll('.filter')).toHaveLength(1)
  expect(wrapper.get('.missing').text()).toContain('0 nhãn hiệu')
  expect(wrapper.classes()).not.toContain('active')
  await wrapper.setProps({ endpoints: [{ ...product, product_groups_arr: [] }] })
  expect(wrapper.get('.missing').text()).toContain('0 nhóm SP')
  await wrapper.setProps({ loading: true, endpoints: [product] })
  expect(wrapper.find('.filters').exists()).toBe(false)
  expect(wrapper.classes()).not.toContain('active')
})
