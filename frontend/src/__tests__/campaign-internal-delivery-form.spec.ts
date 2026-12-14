// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import CampaignFormDialog from '../components/crm-campaigns/CampaignFormDialog.vue'
import CampaignFollowUpFields from '../components/crm-campaigns/CampaignFollowUpFields.vue'
import type { Campaign, CampaignInternalDeliveryOptions } from '../components/crm-campaigns/types'
import viMessages from '../i18n/vi'

const api = vi.hoisted(() => ({
  getCampaignInternalDeliveryOptions: vi.fn(),
  saveCampaign: vi.fn(),
  setCampaignStatus: vi.fn(),
}))
vi.mock('../components/crm-campaigns/campaignsApi', () => api)

const Container = defineComponent({
  setup: (_, { slots }) => () => h('div', slots.default?.()),
})
const Stepper = defineComponent({
  setup: (_, { slots }) => () => h('div', ['item.1', 'item.2', 'item.3'].map((slot) => slots[slot]?.())),
})
const Field = defineComponent({
  props: ['modelValue', 'items', 'label'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', {
    'data-field-label': props.label,
    'data-items': JSON.stringify(props.items ?? []),
    'data-model': props.modelValue == null ? '' : String(props.modelValue),
    onInput: (event: Event) => {
      const value = (event.target as HTMLInputElement).value
      emit('update:modelValue', value === 'true' ? true : value)
    },
  }),
})
const Form = defineComponent({
  setup(_, { expose, slots }) {
    expose({ validate: async () => ({ valid: true }) })
    return () => h('div', slots.default?.())
  },
})
const Composer = defineComponent({
  setup(_, { expose }) {
    expose({ commit: async () => {} })
    return () => h('div')
  },
})
const Button = defineComponent({
  setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()),
})

const options: CampaignInternalDeliveryOptions = {
  channels: [{
    id: 'staff',
    name: 'Zalo nhân viên',
    channelType: 'personal_zalo_import',
    groups: [
      { id: '10', name: 'Kho vận' },
      { id: '11', name: 'Kế toán' },
    ],
  }],
}
const channels = [
  { id: 'customer', name: 'OA khách hàng', channelType: 'zalo_oa' as const },
  ...options.channels,
]
const editing: Campaign = {
  id: 'draft',
  name: 'Báo bảng kê',
  channelId: 'staff',
  status: 'draft',
  message: { text: 'Có bảng kê {so_bang_ke}' },
  followUp: { trigger: 'delivery_created', days: 0, time: '', internalGroupId: '10', internalGroupConfirmed: true },
  segments: [],
  sentThisMonth: 0,
  createdAt: '2026-12-14T00:00:00Z',
}

async function mountDialog(campaign?: Campaign) {
  const wrapper = mount(CampaignFormDialog, {
    props: { modelValue: false, groups: [], channels, editing: campaign },
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
      stubs: {
        VDialog: Container, VCard: Container, VCardTitle: Container, VCardText: Container,
        VCardActions: Container, VStepper: Stepper, VForm: Form, VBtn: Button,
        VAlert: Container, VSelect: Field, VAutocomplete: Field, VTextField: Field,
        VCheckbox: Field, VIcon: true, VDivider: true, VSpacer: true,
        CampaignFollowUpFields: true, MessageComposer: Composer, SegmentScheduleRow: true,
      },
    },
  })
  await wrapper.setProps({ modelValue: true })
  const field = (label: string) => wrapper.findAll<HTMLInputElement>('[data-field-label]').find((item) => item.attributes('data-field-label')?.includes(label))
  const button = (label: string) => wrapper.findAll('button').find((item) => item.text() === label)!
  async function stepThree() {
    await button(viMessages.next).trigger('click')
    await flushPromises()
    await button(viMessages.next).trigger('click')
    await flushPromises()
  }
  return { wrapper, field, button, stepThree }
}

describe('CRM internal delivery campaign form', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    api.getCampaignInternalDeliveryOptions.mockResolvedValue(options)
    api.saveCampaign.mockResolvedValue(editing)
  })

  it('replaces the customer audience, filters to eligible channels and saves an explicitly confirmed group', async () => {
    const { wrapper, field, button, stepThree } = await mountDialog()
    await field(viMessages.campaign_kind)!.setValue('follow_up')
    await flushPromises()
    await stepThree()
    wrapper.getComponent(CampaignFollowUpFields).vm.$emit('update:modelValue', {
      trigger: 'delivery_created', days: 0, time: '',
    })
    await flushPromises()

    expect(field(viMessages.campaign_channel)?.attributes('data-items')).toBe(JSON.stringify(options.channels))
    expect(field(viMessages.campaign_follow_up_audience)).toBeUndefined()
    const target = field(viMessages.campaign_follow_up_personal_group)!
    expect(target.attributes('data-items')).toBe(JSON.stringify(options.channels[0]?.groups))
    await target.setValue('10')
    await flushPromises()

    await button(viMessages.campaign_save_draft).trigger('click')
    await flushPromises()
    expect(api.saveCampaign).not.toHaveBeenCalled()

    await field(viMessages.campaign_follow_up_internal_group_confirm)!.setValue('true')
    await button(viMessages.campaign_save_draft).trigger('click')
    await flushPromises()
    expect(api.saveCampaign).toHaveBeenCalledWith(expect.objectContaining({
      channelId: 'staff',
      message: { text: expect.stringContaining('{so_bang_ke}') },
      followUp: { trigger: 'delivery_created', days: 0, time: '', internalGroupId: '10', internalGroupConfirmed: true },
      segments: [],
    }))
  })

  it('keeps a saved confirmation for the same group and clears it on selecting a different group', async () => {
    const { field, button, stepThree } = await mountDialog(editing)
    await flushPromises()
    await stepThree()

    expect(field(viMessages.campaign_follow_up_internal_group_confirm)?.attributes('data-model')).toBe('true')
    await field(viMessages.campaign_follow_up_personal_group)!.setValue('11')
    await flushPromises()
    expect(field(viMessages.campaign_follow_up_internal_group_confirm)?.attributes('data-model')).toBe('false')

    await button(viMessages.campaign_save_draft).trigger('click')
    await flushPromises()
    expect(api.saveCampaign).not.toHaveBeenCalled()
  })

  it('keeps the customer channel if the new-delivery options arrive after switching back', async () => {
    let resolveOptions!: (value: CampaignInternalDeliveryOptions) => void
    api.getCampaignInternalDeliveryOptions.mockImplementation(() => new Promise((resolve) => { resolveOptions = resolve }))
    const { wrapper, field } = await mountDialog()
    await field(viMessages.campaign_kind)!.setValue('follow_up')
    await flushPromises()
    const followUp = wrapper.getComponent(CampaignFollowUpFields)
    followUp.vm.$emit('update:modelValue', { trigger: 'delivery_created', days: 0, time: '' })
    await flushPromises()
    followUp.vm.$emit('update:modelValue', { trigger: 'delivery_completed', days: 2, time: '09:00' })
    await flushPromises()
    resolveOptions(options)
    await flushPromises()

    expect(field(viMessages.campaign_channel)?.attributes('data-model')).toBe('customer')
    expect(field(viMessages.campaign_follow_up_audience)).toBeDefined()
  })
})
