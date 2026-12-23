// @vitest-environment happy-dom
import { describe, expect, it } from 'vitest'
import { shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import CloudifyErpCard from '../components/ai-engines/CloudifyErpCard.vue'

const erp = {
  url: 'https://erp.example.test', dbName: 'bbi', username: 'owner', password: 'secret',
  publicAgentToken: 'public-token', privateAgentToken: 'private-token',
}
const endpoints = [
  { resource: 'products', is_enabled: true, scope_type: 'all', product_groups_arr: ['Skin'], brands_arr: ['BBI'], all_brands: false },
  { resource: 'orders', is_enabled: false, scope_type: 'own', product_groups_arr: [], brands_arr: [], all_brands: true },
]

function render() {
  return shallowMount(CloudifyErpCard, {
    props: {
      erp,
      privateEndpoints: endpoints,
      listTenNhomVthh: ['Skin', 'Hair'],
      listNhanHieu: ['BBI', 'BB Nature'],
      gatewayUrl: 'https://cqa.example.test/api/erp',
      isOwner: true,
      canEdit: true,
      saving: false,
      testing: false,
      notice: null,
      resourceLabels: { products: 'Sản phẩm', orders: 'Đơn hàng' },
      scopeOptions: [{ title: 'Tất cả', value: 'all' }, { title: 'Của họ', value: 'own' }],
    },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: {} } })],
      stubs: {
        VCard: { template: '<section><slot /></section>' },
        VBtn: { emits: ['click'], template: '<button @click="$emit(\'click\')"><slot /></button>' },
        VIcon: true, VChip: true, VDivider: true, VRow: true, VCol: true,
        VTextField: true, VSelect: true, VSwitch: true, VCheckbox: true, VAlert: true,
      },
      renderStubDefaultSlot: true,
    },
  })
}

describe('CloudifyErpCard', () => {
  it('presents connection settings and endpoint permissions without a horizontal table', async () => {
    const wrapper = render()
    expect(wrapper.find('#erp-advanced-settings').exists()).toBe(false)
    await wrapper.get('[data-testid="erp-advanced-toggle"]').trigger('click')
    expect(wrapper.get('#erp-advanced-settings').isVisible()).toBe(true)
    expect(wrapper.find('[data-testid="cloudify-erp-card"]').exists()).toBe(true)
    expect(wrapper.find('v-table-stub').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid^="erp-resource-"]')).toHaveLength(2)
    expect(wrapper.text()).toContain('Sản phẩm')
    expect(wrapper.text()).toContain('Đơn hàng')
  })

  it('uses an accessible advanced toggle and delegates parent-owned actions', async () => {
    const wrapper = render()
    const toggle = wrapper.get('[data-testid="erp-advanced-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')

    await wrapper.get('[data-testid="erp-test"]').trigger('click')
    await wrapper.get('[data-testid="erp-save"]').trigger('click')
    expect(wrapper.emitted('test')).toHaveLength(1)
    expect(wrapper.emitted('save')).toHaveLength(1)
  })

  it('does not test stored credentials after the owner clears the password', async () => {
    const wrapper = render()
    expect(wrapper.get('[data-testid="erp-test"]').attributes('disabled')).toBeUndefined()
    await wrapper.setProps({ erp: { ...erp, password: '' } })
    expect(wrapper.get('[data-testid="erp-test"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Chưa đủ thông tin')
  })

  it('clears selected brands when all brands is chosen', () => {
    const wrapper = render()
    ;(wrapper.vm as any).selectAllBrands(endpoints[0], true)
    expect(endpoints[0].all_brands).toBe(true)
    expect(endpoints[0].brands_arr).toEqual([])
  })
})
