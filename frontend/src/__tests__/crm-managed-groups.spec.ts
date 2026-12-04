// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import api from '../api'
import ManagedGroupsDialog from '../components/crm/ManagedGroupsDialog.vue'

vi.mock('../api', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const container = defineComponent({
  setup: (_, { slots }) => () => h('div', slots.default?.()),
})
const button = defineComponent({
  setup: (_, { attrs, slots }) => () => h('button', attrs, slots.default?.()),
})
const autocomplete = defineComponent({
  props: ['modelValue', 'items'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('button', {
    'data-testid': 'group-picker',
    'data-items': props.items.length,
    onClick: () => emit('update:modelValue', [props.items[0]?.id]),
  }, 'pick'),
})
const global = {
  stubs: {
    VCard: container, VCardTitle: container, VCardSubtitle: container, VCardText: container,
    VCardActions: container, VAlert: container, VBtnToggle: container, VListItem: container,
    VBtn: button, VDialog: container, VAutocomplete: autocomplete,
    VIcon: true, VSpacer: true,
  },
}

afterEach(() => vi.resetAllMocks())

it('assigns a linked CRM group even when it has no verified customers', async () => {
  vi.mocked(api.post).mockResolvedValue({ data: { updated: 1, pending_roster: 4 } })
  const wrapper = mount(ManagedGroupsDialog, {
    props: {
      modelValue: true,
      tenantId: 'tenant',
      groups: [
        { id: 'linked-empty', name: 'Empty linked group', zalo_group_id: 'zalo-1', customers: [] },
        { id: 'not-linked', name: 'Not linked', customers: [] },
      ],
    },
    global,
  })
  try {
    const picker = wrapper.get('[data-testid="managed-groups-select"]')
    expect(picker.attributes('data-items')).toBe('1')
    await picker.trigger('click')
    await wrapper.get('[data-testid="managed-groups-save"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups/management', {
      group_ids: ['linked-empty'], needs_management: true,
    })
    expect(wrapper.emitted('saved')?.[0]).toEqual([{ updated: 1, pending_roster: 4 }])
  } finally {
    wrapper.unmount()
  }
})

it('disables quick confirmation if the selected group disappears', async () => {
  const wrapper = mount(ManagedGroupsDialog, {
    props: {
      modelValue: true,
      tenantId: 'tenant',
      groupId: 'selected',
      groups: [{ id: 'selected', name: 'Selected group', zalo_group_id: 'zalo-1' }],
    },
    global,
  })
  try {
    expect(wrapper.get('[data-testid="managed-groups-save"]').attributes('disabled')).toBeUndefined()
    await wrapper.setProps({ groups: [{ id: 'other', name: 'Other group', zalo_group_id: 'zalo-2' }] })
    const confirm = wrapper.get('[data-testid="managed-groups-save"]')
    expect(confirm.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="group-picker"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('crm_managed_groups_unavailable_group')
    await confirm.trigger('click')
    expect(api.post).not.toHaveBeenCalled()
  } finally {
    wrapper.unmount()
  }
})
