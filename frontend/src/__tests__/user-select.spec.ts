// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { describe, expect, it } from 'vitest'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import UserListItem from '../components/users/UserListItem.vue'
import UserSelect from '../components/users/UserSelect.vue'

const items = [
  { value: 'chau', title: 'Nguyễn Châu', name: 'Nguyễn Châu', avatar: 'mascot:fox', email: 'chau@bbi.vn', role: 'admin' },
  { value: 'mia', title: 'Mỹ Anh', name: 'Mỹ Anh', email: 'mia@bbi.vn' },
]
const Field = defineComponent({
  name: 'VAutocomplete',
  props: { modelValue: null, items: null, customFilter: Function, multiple: Boolean },
  emits: ['update:modelValue'],
  setup: (props, { slots }) => () => h('div', [
    h('div', { class: 'chosen' }, slots['prepend-inner']?.()),
    ...(slots.chip ? items.filter(item => (props.modelValue as string[]).includes(item.value)).map(item => h('div', { class: 'chosen' }, slots.chip!({ props: {}, item }))) : []),
  ]),
})
const Pass = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.prepend?.(), slots.default?.()]) })
const open = (props: object) => mount(UserSelect, { props: { items, ...props }, global: { stubs: { VAutocomplete: Field, VChip: Pass, VListItem: Pass } } })
const faces = (wrapper: ReturnType<typeof open>) => wrapper.findAll('.chosen').flatMap(slot => slot.findAllComponents(IdentityAvatar)).map(face => face.props('name'))

describe('UserSelect', () => {
  it('shows the avatar of the person chosen, and none for nobody or an unknown id', async () => {
    const wrapper = open({ modelValue: 'chau' })
    expect(faces(wrapper)).toEqual(['Nguyễn Châu'])
    expect(wrapper.findComponent(IdentityAvatar).props('src')).toBe('mascot:fox')
    await wrapper.setProps({ modelValue: '' })
    expect(faces(wrapper)).toEqual([])
    await wrapper.setProps({ modelValue: 'left-the-workspace' })
    expect(faces(wrapper)).toEqual([])
  })

  it('shows an avatar on each person when several can be chosen', () => {
    expect(faces(open({ multiple: true, modelValue: ['chau', 'mia'] }))).toEqual(['Nguyễn Châu', 'Mỹ Anh'])
  })

  it('finds people without accents and passes the choice on', () => {
    const wrapper = open({ modelValue: null })
    const field = wrapper.findComponent(Field)
    const finds = field.props('customFilter') as (value: string, query: string, item: object) => boolean
    expect(finds('', 'nguyen chau', { raw: items[0] })).toBe(true)
    expect(finds('', 'mia@', { raw: items[0] })).toBe(false)
    field.vm.$emit('update:modelValue', 'mia')
    expect(wrapper.emitted('update:modelValue')).toEqual([['mia']])
  })

  it('keeps the person when the text is deleted, unless the field can be cleared', () => {
    const kept = open({ modelValue: 'mia' })
    kept.findComponent(Field).vm.$emit('update:modelValue', null)
    expect(kept.emitted('update:modelValue')).toBeUndefined()
    const cleared = open({ modelValue: 'mia', clearable: true })
    cleared.findComponent(Field).vm.$emit('update:modelValue', null)
    expect(cleared.emitted('update:modelValue')).toEqual([[null]])
  })

  it('writes the name once in the menu', () => {
    const wrapper = mount(UserListItem, { props: { user: items[0] }, attrs: { title: 'Nguyễn Châu', id: 'row' }, global: { stubs: { VListItem: Pass, VListItemTitle: Pass, VListItemSubtitle: Pass, VChip: Pass } } })
    expect(wrapper.attributes('id')).toBe('row')
    expect(wrapper.attributes('title')).toBeUndefined()
    expect(wrapper.text()).toContain('chau@bbi.vn')
  })
})
