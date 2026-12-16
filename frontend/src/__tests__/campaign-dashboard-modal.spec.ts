// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import CampaignDashboardModal from '../components/crm-campaigns/CampaignDashboardModal.vue'
import { getStats } from '../components/crm-campaigns/campaignsApi'
import viMessages from '../i18n/vi'

vi.mock('../components/crm-campaigns/campaignsApi', () => ({ getStats: vi.fn() }))

it('shows a rejected debt customer code even when the latest segment succeeded', async () => {
  const lastDebtCustomerCodeError = 'Cloudify báo mã khách hàng không tồn tại: KH-OLD'
  vi.mocked(getStats).mockResolvedValue({
    campaignsThisMonth: 2,
    messagesSentThisMonth: 1,
    successRate: 50,
    upcomingRuns: 0,
    byDay: [],
    recent: [],
    lastRunStatus: 'success',
    lastDebtCustomerCodeError,
  })

  const wrapper = shallowMount(CampaignDashboardModal, {
    props: { modelValue: false, campaign: { id: 'debt', name: 'Nhắc công nợ' } },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
      stubs: {
        VDialog: true,
        VCard: true,
        VCardTitle: true,
        VCardText: true,
        VAlert: true,
      },
      renderStubDefaultSlot: true,
    },
  })
  try {
    await wrapper.setProps({ modelValue: true })
    await flushPromises()
    expect(wrapper.get('v-alert-stub').text()).toBe(lastDebtCustomerCodeError)
  } finally {
    wrapper.unmount()
  }
})
