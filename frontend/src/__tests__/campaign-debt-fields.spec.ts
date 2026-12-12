// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import CampaignDebtFields from '../components/crm-campaigns/CampaignDebtFields.vue'
import type { CampaignDebt } from '../components/crm-campaigns/types'
import viMessages from '../i18n/vi'

const detailedTemplate = 'QUÁ HẠN THANH TOÁN\n{{overdue_orders}}'
vi.mock('../components/crm-campaigns/campaignsApi', () => ({
  getCampaignDebtDefaults: async () => ({
    templates: { upcoming: 'Sắp đến hạn', due: 'Đến hạn', overdue: 'Tổng hợp quá hạn' },
    overdueDetailedTemplate: detailedTemplate,
    variables: ['overdue_orders'],
  }),
}))

const Button = defineComponent({
  setup: (_, { slots }) => () => h('button', slots.default?.()),
})

describe('CRM debt reminder presets', () => {
  it('keeps the summary default and lets a campaign select and clear the detailed template', async () => {
    const summary: CampaignDebt = {
      upcomingEnabled: false,
      upcomingDays: 3,
      dueEnabled: false,
      overdueEnabled: true,
      overdueMaxReminders: 3,
      overdueWindowDays: 7,
      upcomingTemplate: '',
      dueTemplate: '',
      overdueTemplate: '',
    }
    const detailedCampaign = { ...summary }
    const wrapper = mount(CampaignDebtFields, {
      props: { modelValue: detailedCampaign },
      global: {
        plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
        stubs: {
          VAlert: true,
          VBtn: Button,
          VCard: true,
          VCol: true,
          VInput: true,
          VRow: true,
          VSwitch: true,
          VTextField: true,
          VTextarea: true,
        },
        renderStubDefaultSlot: true,
      },
    })
    await flushPromises()

    const [summaryButton, detailsButton] = wrapper.findAll('button')
    expect(summaryButton?.text()).toBe('Dùng mẫu tổng hợp')
    expect(summaryButton?.attributes()).toHaveProperty('disabled')
    expect(detailsButton?.text()).toBe('Dùng mẫu chi tiết theo đơn')
    expect(detailsButton?.attributes('type')).toBe('button')
    await detailsButton?.trigger('click')
    expect(detailedCampaign).toEqual({ ...summary, overdueTemplate: detailedTemplate })
    expect(summary.overdueTemplate).toBe('')
    await summaryButton?.trigger('click')
    expect(detailedCampaign).toEqual(summary)
  })
})
