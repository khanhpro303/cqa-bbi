// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, inject, provide } from 'vue'
import api from '../api'
import ManagedGroupsDialog from '../components/crm/ManagedGroupsDialog.vue'

vi.mock('../api', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const toggleKey = Symbol('btn-toggle')
const container = defineComponent({
  setup: (_, { slots }) => () => h('div', slots.default?.()),
})
const btnToggle = defineComponent({
  emits: ['update:modelValue'],
  setup: (_, { emit, slots }) => {
    provide(toggleKey, (value: string) => emit('update:modelValue', value))
    return () => h('div', slots.default?.())
  },
})
const button = defineComponent({
  props: ['value'],
  setup: (props, { attrs, slots }) => {
    const select = inject<((value: string) => void) | undefined>(toggleKey, undefined)
    return () => h('button', {
      ...attrs,
      onClick: (event: MouseEvent) => {
        if (props.value && select) select(String(props.value))
        ;(attrs.onClick as ((event: MouseEvent) => void) | undefined)?.(event)
      },
    }, slots.default?.())
  },
})
const autocomplete = defineComponent({
  props: ['modelValue', 'items'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('button', {
    'data-testid': 'group-picker',
    'data-items': props.items.length,
    onClick: () => emit('update:modelValue', props.items.map((item: { id: string }) => item.id)),
  }, 'pick'),
})
const global = {
  stubs: {
    VCard: container, VCardTitle: container, VCardSubtitle: container, VCardText: container,
    VCardActions: container, VAlert: container, VBtnToggle: btnToggle, VListItem: container,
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

it('unassigns Needs management in bulk remove mode for explicitly labelled groups', async () => {
  vi.mocked(api.post).mockResolvedValue({ data: { updated: 2, pending_roster: 0 } })
  const wrapper = mount(ManagedGroupsDialog, {
    props: {
      modelValue: true,
      tenantId: 'tenant',
      groups: [
        { id: 'explicit-linked', name: 'Explicit linked', zalo_group_id: 'zalo-1', needs_management: true, needs_management_explicit: true },
        { id: 'explicit-unlinked', name: 'Explicit unlinked', needs_management: true, needs_management_explicit: true },
        { id: 'inherited-only', name: 'Inherited only', zalo_group_id: 'zalo-2', needs_management: true, needs_management_explicit: false },
        { id: 'not-labelled', name: 'Not labelled', zalo_group_id: 'zalo-3' },
      ],
    },
    global,
  })
  try {
    await wrapper.findAll('button').find(btn => btn.text() === 'crm_managed_groups_remove')!.trigger('click')
    const picker = wrapper.get('[data-testid="managed-groups-select"]')
    expect(picker.attributes('data-items')).toBe('2')
    expect(wrapper.text()).toContain('crm_managed_groups_remove_subtitle')
    expect(wrapper.text()).toContain('crm_managed_groups_remove_note')
    expect(wrapper.get('[data-testid="managed-groups-save"]').text()).toBe('crm_managed_groups_remove_apply')

    await picker.trigger('click')
    await wrapper.get('[data-testid="managed-groups-save"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups/management', {
      group_ids: ['explicit-linked', 'explicit-unlinked'], needs_management: false,
    })
    expect(wrapper.emitted('saved')?.[0]).toEqual([{ updated: 2, pending_roster: 0 }])
  } finally {
    wrapper.unmount()
  }
})

it('confirms quick unassign when the selected group has an explicit label', async () => {
  vi.mocked(api.post).mockResolvedValue({ data: { updated: 1, pending_roster: 0 } })
  const wrapper = mount(ManagedGroupsDialog, {
    props: {
      modelValue: true,
      tenantId: 'tenant',
      groupId: 'assigned',
      groups: [
        { id: 'assigned', name: 'Assigned group', zalo_group_id: 'zalo-1', needs_management: true, needs_management_explicit: true },
      ],
    },
    global,
  })
  try {
    expect(wrapper.text()).toContain('crm_managed_group_quick_remove_title')
    expect(wrapper.text()).toContain('crm_managed_groups_remove_note')
    expect(wrapper.get('[data-testid="managed-groups-save"]').text()).toBe('crm_managed_groups_remove_apply')

    // A background refresh clearing needs_management_explicit must not flip the open confirmation to assign.
    await wrapper.setProps({
      groups: [
        { id: 'assigned', name: 'Assigned group', zalo_group_id: 'zalo-1', needs_management: false, needs_management_explicit: false },
      ],
    })
    expect(wrapper.get('[data-testid="managed-groups-save"]').text()).toBe('crm_managed_groups_remove_apply')

    await wrapper.get('[data-testid="managed-groups-save"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/tenants/tenant/crm/groups/management', {
      group_ids: ['assigned'], needs_management: false,
    })
    expect(wrapper.emitted('saved')?.[0]).toEqual([{ updated: 1, pending_roster: 0 }])
  } finally {
    wrapper.unmount()
  }
})
