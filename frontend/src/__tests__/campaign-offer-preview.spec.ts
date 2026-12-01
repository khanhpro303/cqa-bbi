// @vitest-environment happy-dom
import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import CampaignOfferPreview from '../components/crm-campaigns/CampaignOfferPreview.vue'
import type { CampaignOffer, CampaignOfferPreview as PreviewResult } from '../components/crm-campaigns/types'
import viMessages from '../i18n/vi'

const api = vi.hoisted(() => ({ previewCampaignOffer: vi.fn() }))
vi.mock('../components/crm-campaigns/campaignsApi', () => api)

const offer: CampaignOffer = {
  sku: 'ERP-1',
  historyMonths: 12,
  greetingTemplate: 'Xin chào {{name}},',
  prompt: 'Viết tin tư vấn ngắn gọn.',
  sourceType: 'manual',
  productMarkdown: 'Thông tin SKU ERP-1',
}
const nextGroup = { id: 'gmf-2', name: 'Nhóm GMF 2' }
const personalGroup = { id: 'personal-1', name: 'Nhóm Zalo cá nhân', channelId: 'personal-zalo-1' }
const delayedSample: PreviewResult = {
  eligible: 1,
  skipped: 2,
  customers: [{ name: 'Khách ở nhóm cũ', eligible: true, reason: 'same_category' }],
  draft: 'Tin nhắn thuộc nhóm cũ',
}

const Button = defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) })

function mountPreview() {
  return shallowMount(CampaignOfferPreview, {
    props: { offer, channelId: 'oa-1', link: 'https://example.com/product', groups: [{ id: 'gmf-1', name: 'Nhóm GMF 1' }] },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
      stubs: { VCard: true, VCardText: true, VSelect: true, VBtn: Button, VAlert: true, VList: true, VListItem: true, VIcon: true },
      renderStubDefaultSlot: true,
    },
  })
}

describe('CRM offer preview', () => {
  beforeEach(() => api.previewCampaignOffer.mockReset())

  it('clears a pending preview when the assigned group changes and drops late results', async () => {
    let finish!: (result: PreviewResult) => void
    api.previewCampaignOffer.mockImplementationOnce(() => new Promise<PreviewResult>((resolve) => { finish = resolve }))
    const wrapper = mountPreview()
    try {
      await wrapper.get('button').trigger('click')
      const [input, groupId, channelId, link, signal] = api.previewCampaignOffer.mock.calls[0]!
      expect(input).toMatchObject({ sku: 'ERP-1', historyMonths: 12 })
      expect([groupId, channelId, link]).toEqual(['gmf-1', 'oa-1', 'https://example.com/product'])

      await wrapper.setProps({ groups: [nextGroup] })
      expect(signal.aborted).toBe(true)
      finish(delayedSample)
      await flushPromises()
      expect(wrapper.text()).not.toContain('Tin nhắn thuộc nhóm cũ')

      api.previewCampaignOffer.mockResolvedValueOnce({ eligible: 0, skipped: 0, customers: [] })
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(api.previewCampaignOffer.mock.calls[1]?.[1]).toBe('gmf-2')
      expect(wrapper.text()).toContain('Nhóm chưa có khách hàng liên kết với hồ sơ ERP.')
    } finally {
      wrapper.unmount()
    }
  })

  it('previews a CRM group with no scheduled delivery group', async () => {
    api.previewCampaignOffer.mockResolvedValueOnce({ eligible: 0, skipped: 0, customers: [] })
    const wrapper = mountPreview()
    try {
      await wrapper.setProps({ groups: [personalGroup] })
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(api.previewCampaignOffer.mock.calls[0]?.[1]).toBe(personalGroup.id)
      expect(wrapper.text()).toContain('Thao tác này không gửi tin và không thay đổi nhóm nhận tin.')
    } finally {
      wrapper.unmount()
    }
  })

  it('prefers the scheduled GMF group over the initial option', async () => {
    api.previewCampaignOffer.mockResolvedValueOnce({ eligible: 0, skipped: 0, customers: [] })
    const wrapper = mountPreview()
    try {
      await wrapper.setProps({ groups: [personalGroup, nextGroup], preferredGroupId: nextGroup.id })
      await wrapper.get('button').trigger('click')
      expect(api.previewCampaignOffer.mock.calls[0]?.[1]).toBe(nextGroup.id)
      await flushPromises()
    } finally {
      wrapper.unmount()
    }
  })

  it('shows eligibility results even when the AI sample could not be generated', async () => {
    api.previewCampaignOffer.mockResolvedValueOnce({
      eligible: 3,
      skipped: 4,
      customers: [],
      draftError: 'offer_ai_not_configured',
    })
    const wrapper = mountPreview()
    try {
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('3 khách đủ điều kiện · 4 khách được bỏ qua')
      expect(wrapper.text()).toContain('Chưa có cấu hình AI để soạn tin chào hàng.')
    } finally {
      wrapper.unmount()
    }
  })
})
