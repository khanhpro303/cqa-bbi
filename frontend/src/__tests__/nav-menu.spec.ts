// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import NavMenu, { type NavItem } from '../components/NavMenu.vue'
import i18n from '../i18n'

const item = (label: string, route: string, section: NavItem['section']): NavItem => ({ icon: 'mdi-x', label, route, exact: route === '/t', section })
const items = [
  item('nav_home', '/t', ''), item('nav_channels', '/t/channels', 'customers'), item('nav_messages', '/t/messages', 'customers'),
  item('nav_agent_memory', '/t/agent-memory', 'ai'), item('nav_ops_reports', '/t/ops-reports', 'records'), item('nav_jobs', '/t/jobs', 'ai'),
  item('cost_logs', '/t/cost-logs', 'records'), item('nav_crm', '/t/crm', 'customers'), item('nav_users', '/t/users', 'system'), item('nav_settings', '/t/settings', 'system'),
]
function menu(props: object) {
  i18n.global.locale.value = 'vi'
  const wrapper = mount(NavMenu, {
    props: { items, path: '/t/jobs', phone: true, shown: true, ...props },
    global: { plugins: [i18n], stubs: { VIcon: true, VTooltip: true, VList: { template: '<nav><slot /></nav>' }, VListItem: { props: ['to', 'active'], template: '<a :href="to" :class="{ on: active }"><slot /></a>' } } },
  })
  return { wrapper, lines: () => wrapper.findAll('a').map(a => a.attributes('href')), section: (key: string) => wrapper.get(`[data-testid="nav-section-${key}"]`) }
}

it('stays one list in its own order on a wide screen, and on a phone with few pages', () => {
  const wide = menu({ phone: false })
  expect(wide.lines()).toEqual(items.map(({ route }) => route))
  expect(wide.wrapper.find('.nav-section').exists()).toBe(false)
  expect(menu({ items: items.slice(0, 9) }).lines()).toHaveLength(9)
})

it('folds on a phone, open where the person is, one kind of work at a time', async () => {
  const { wrapper, lines, section } = menu({})
  expect(lines()).toEqual(['/t', '/t/agent-memory', '/t/jobs'])
  expect(wrapper.get('a.on').attributes('href')).toBe('/t/jobs')
  expect(section('ai').attributes('aria-expanded')).toBe('true')
  await section('customers').trigger('click')
  expect(lines()).toEqual(['/t', '/t/channels', '/t/messages', '/t/crm'])
  expect(section('ai').attributes('aria-expanded')).toBe('false')
  // Closed and opened again, it is back at the current page.
  await wrapper.setProps({ shown: false })
  await wrapper.setProps({ shown: true })
  expect(lines()).toContain('/t/jobs')
  await wrapper.get('a.on').trigger('click')
  expect(wrapper.emitted('pick')).toHaveLength(1)
})

it('shows every page the person may open in exactly one section', async () => {
  const { lines, section } = menu({ path: '/t' })
  const seen = new Set<string | undefined>()
  for (const key of ['customers', 'ai', 'records', 'system']) {
    if (section(key).attributes('aria-expanded') !== 'true') await section(key).trigger('click')
    lines().forEach(route => seen.add(route))
  }
  expect([...seen].sort()).toEqual(items.map(({ route }) => route).sort())
})
