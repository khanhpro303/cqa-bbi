// @vitest-environment happy-dom
import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import ChoiceCards from '../components/ChoiceCards.vue'
import SectionDialogBody, { type DialogSectionGroup } from '../components/SectionDialogBody.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const groups: DialogSectionGroup[] = [
  { title: 'Agent', items: [{ key: 'general', title: 'Chung', icon: 'mdi-a' }] },
  { title: 'Năng lực', items: [
    { key: 'tools', title: 'Công cụ', icon: 'mdi-b', note: '5', noteLabel: '5 công cụ' },
    { key: 'guides', title: 'Kiến thức', icon: 'mdi-c', mark: { tone: 'error', label: 'Có lỗi' } },
  ] },
]

describe('SectionDialogBody', () => {
  const open = () => mount(SectionDialogBody, {
    props: { groups, label: 'Các phần', testId: 'agent', modelValue: 'general', 'onUpdate:modelValue': (key: string) => { void wrapper.setProps({ modelValue: key }) } },
    slots: { default: '<p>Nội dung</p>' },
  })
  let wrapper: ReturnType<typeof open>

  it('lists the sections by group and says which one is open', async () => {
    wrapper = open()
    expect(wrapper.get('nav').attributes('aria-label')).toBe('Các phần')
    expect(wrapper.get('[data-testid="agent-section-general"]').attributes('aria-current')).toBeTruthy()
    await wrapper.get('[data-testid="agent-section-tools"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['tools']])
    expect(wrapper.get('[data-testid="agent-section-tools"]').attributes('aria-current')).toBeTruthy()
    expect(wrapper.get('[data-testid="agent-section-general"]').attributes('aria-current')).toBeUndefined()
    expect(wrapper.text()).toContain('Nội dung')
  })

  it('says a count and a mark in words, not by colour alone', () => {
    wrapper = open()
    expect(wrapper.get('[data-testid="agent-section-tools"]').html()).toContain('5 công cụ')
    expect(wrapper.get('[data-testid="agent-section-guides"]').html()).toContain('Có lỗi')
  })

  it('offers the same sections in one select for a narrow dialog', () => {
    wrapper = open()
    expect(wrapper.find('[data-testid="agent-section-select"]').exists()).toBe(true)
  })

  it('starts a section at its top', async () => {
    wrapper = open()
    const pane = wrapper.get<HTMLElement>('.section-dialog-pane').element
    pane.scrollTop = 80
    await wrapper.get('[data-testid="agent-section-tools"]').trigger('click')
    await wrapper.vm.$nextTick()
    expect(pane.scrollTop).toBe(0)
  })
})

describe('ChoiceCards', () => {
  const options = [
    { value: 'langflow', icon: 'mdi-a', title: 'Langflow', hint: 'Một flow', testId: 'pick-langflow' },
    { value: 'native', icon: 'mdi-b', title: 'Gọi thẳng', hint: 'Một model', disabled: true, testId: 'pick-native' },
  ]

  it('is one named group of radios with what each choice means', async () => {
    const wrapper = mount(ChoiceCards, { props: { label: 'Chạy trên', options, modelValue: 'native' } })
    expect(wrapper.text()).toContain('Chạy trên')
    expect(wrapper.text()).toContain('Một flow')
    const radios = wrapper.findAll<HTMLInputElement>('input[type="radio"]')
    expect(new Set(radios.map(radio => radio.element.name)).size).toBe(1)
    expect(radios.map(radio => [radio.element.checked, radio.element.disabled])).toEqual([[false, false], [true, true]])
    await radios[0]!.trigger('change')
    expect(wrapper.emitted('update:modelValue')).toEqual([['langflow']])
  })

  it('can be locked as a whole', () => {
    const wrapper = mount(ChoiceCards, { props: { label: 'Chạy trên', options, modelValue: 'langflow', disabled: true } })
    expect(wrapper.findAll<HTMLInputElement>('input').every(radio => radio.element.matches(':disabled') || radio.element.closest('fieldset[disabled]'))).toBe(true)
  })
})
