// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import NoticeBar from '../components/NoticeBar.vue'

it('is read out, keeps the ways beside the words, and gives several a line of their own', async () => {
  const wrapper = mount(NoticeBar, { props: { text: 'Có 3 yêu cầu', count: 3 }, slots: { default: '<a href="/x">Duyệt</a>' }, global: { stubs: { VIcon: { template: '<i class="bell"><slot /></i>' } } } })
  expect(wrapper.attributes('role')).toBe('alert')
  expect(wrapper.get('.cqa-notice__words').text()).toBe('Có 3 yêu cầu')
  expect(wrapper.get('.cqa-notice__ways a').attributes('href')).toBe('/x')
  expect(wrapper.classes()).not.toContain('has-many')
  // The bell is drawn anew, and so rings again, when the number changes.
  const bell = wrapper.get('.bell').element
  await wrapper.setProps({ text: 'Có 4 yêu cầu', count: 4, many: true })
  expect(wrapper.get('.bell').element).not.toBe(bell)
  expect(wrapper.classes()).toContain('has-many')
})
