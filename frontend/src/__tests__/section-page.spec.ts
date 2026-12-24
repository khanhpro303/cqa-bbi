// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import SectionPage from '../components/SectionPage.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const groups = [
  { title: 'AI', items: [{ key: 'ai', title: 'Cấu hình AI', icon: 'mdi-robot-outline' }] },
  { title: 'Không có quyền', items: [] },
  { title: 'Công ty', items: [
    { key: 'calendar', title: 'Lịch làm việc', icon: 'mdi-calendar-week' },
    { key: 'general', title: 'Chung', icon: 'mdi-cog-outline' },
  ] },
]

async function mountPage(url = '/t1/settings?tab=ai&source=crm#top') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:tenantId/settings', component: { template: '<i />' } }] })
  await router.push(url)
  const wrapper = mount({
    components: { SectionPage },
    data: () => ({ groups }),
    template: '<SectionPage scene="settings" title="Cài đặt" description="Mô tả" :groups="groups" :active="$route.query.tab" param="tab"><p>Nội dung</p></SectionPage>',
  }, {
    global: {
      plugins: [router],
      stubs: {
        VCard: { props: ['tag'], template: '<component :is="tag"><slot /></component>' },
        VList: { template: '<div><slot /></div>' },
        VListSubheader: { template: '<h2><slot /></h2>' },
        VListItem: { props: ['to', 'title', 'replace'], template: '<RouterLink :to="to" :replace="replace !== undefined">{{ title }}</RouterLink>' },
        VSelect: { name: 'VSelect', props: ['modelValue', 'items', 'prependInnerIcon'], emits: ['update:modelValue'], template: '<div />' },
      },
    },
  })
  return { router, wrapper }
}

describe('SectionPage', () => {
  it('groups the menu, hides empty groups and marks the open section', async () => {
    const { wrapper } = await mountPage()
    const nav = wrapper.get('nav')
    expect(nav.attributes('aria-label')).toBe('Cài đặt')
    expect(nav.findAll('h2').map(title => title.text())).toEqual(['AI', 'Công ty'])
    expect(nav.findAll('[aria-current="page"]').map(item => item.text())).toEqual(['Cấu hình AI'])
    expect(wrapper.text()).toContain('Nội dung')
    wrapper.unmount()
  })

  it('makes each item a link that keeps the rest of the URL', async () => {
    const { router, wrapper } = await mountPage()
    const item = wrapper.get('[data-testid="section-nav-general"]')
    expect(item.attributes('href')).toBe('/t1/settings?tab=general&source=crm#top')
    await item.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ tab: 'general', source: 'crm' })
    expect(wrapper.get('[aria-current="page"]').text()).toBe('Chung')
    wrapper.unmount()
  })

  it('offers the same sections in the narrow-screen select', async () => {
    const { router, wrapper } = await mountPage()
    const select = wrapper.getComponent({ name: 'VSelect' })
    expect(select.props('items').map((item: { type?: string; title: string; heading?: string }) => [item.type, item.title || item.heading])).toEqual([
      ['subheader', 'AI'], [undefined, 'Cấu hình AI'],
      ['subheader', 'Công ty'], [undefined, 'Lịch làm việc'], [undefined, 'Chung'],
    ])
    // v-select matches typed letters against titles: a heading must not match.
    expect(select.props('items').filter((item: { type?: string }) => item.type).every((item: { title: string }) => !item.title)).toBe(true)
    expect(select.props('prependInnerIcon')).toBe('mdi-robot-outline')
    select.vm.$emit('update:modelValue', 'calendar')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/t1/settings?tab=calendar&source=crm#top')
    expect(select.props('prependInnerIcon')).toBe('mdi-calendar-week')
    wrapper.unmount()
  })
})
