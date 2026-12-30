// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import TeamBoard from '../components/ai-agents/TeamBoard.vue'
import TeamEditorDialog from '../components/ai-agents/TeamEditorDialog.vue'
import TeamMembers from '../components/ai-agents/TeamMembers.vue'
import TeamRoutes from '../components/ai-agents/TeamRoutes.vue'
import AgentTile from '../components/agent-tasks/AgentTile.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import type { Agent, Audience, Team } from '../components/ai-agents/types'

const mocks = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
const say = (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }),
}))

const agent = (id: string, audience: Audience = 'customer', extra: Partial<Agent> = {}): Agent => ({
  id, key: `key-${id}`, name: `Agent ${id}`, description: '', audience, runtime: 'native', langflow_flow_id: '', provider: '', model: '',
  tools: [], knowledge_tags: [], options: {}, is_active: true, ...extra,
})
const team = (extra: Partial<Team> = {}): Team => {
  const members = extra.members ?? [agent('a'), agent('b'), agent('c', 'staff')]
  return {
    id: 't1', name: 'Mặc định', persona_prompt: '', router_prompt: '', default_agent_id: 'b', is_default: false, is_active: true, options: {},
    memberships: members.map((m, position) => ({ team_id: 't1', agent_id: m.id, position, enabled: true })),
    channels: [{ id: 'oa', name: 'OA BBI', channel_type: 'zalo_oa', ai_team_id: '' }], silent: [], ...extra, members,
  }
}
const membersOf = (t: Team) => t.members.map(a => ({ agent: a, enabled: t.memberships.find(m => m.agent_id === a.id)?.enabled ?? true }))
const global = { mocks: { $t: say }, renderStubDefaultSlot: true }

beforeEach(() => {
  mocks.get.mockReset().mockResolvedValue({ data: {} })
  mocks.put.mockReset().mockResolvedValue({ data: { name: 'x' } })
  mocks.post.mockReset()
})

describe('who answers through a team', () => {
  const routes = (members: ReturnType<typeof membersOf>, off = false) => mount(TeamRoutes, {
    props: { members, defaultAgentId: 'b', off }, global: { mocks: { $t: say }, stubs: { VIcon: true } },
  })

  it('leads straight to the only agent of a sender', () => {
    const lane = routes(membersOf(team())).get('[data-testid="lane-staff"]')
    expect(lane.get('strong').text()).toBe('Agent c')
    expect(lane.find('small').exists()).toBe(false)
  })

  it('says that the coordinator picks when several agents serve a sender', () => {
    const lane = routes(membersOf(team())).get('[data-testid="lane-customer"]')
    expect(lane.get('strong').text()).toBe('ag_route_choice:{"n":2}')
    expect(lane.get('small').text()).toBe('ag_route_unclear:{"name":"Agent b"}')
    // The default agent stands first.
    expect(lane.findAllComponents(AgentTile).map((tile: any) => tile.props('name'))).toEqual(['Agent b', 'Agent a'])
  })

  it('shows silence for a sender nobody serves, counting only agents that are on', () => {
    const members = [{ agent: agent('a'), enabled: false }, { agent: agent('c', 'staff', { is_active: false }), enabled: true }]
    const wrapper = routes(members)
    for (const sender of ['customer', 'staff']) {
      const lane = wrapper.get(`[data-testid="lane-${sender}"]`)
      expect(lane.classes()).toContain('is-silent')
      expect(lane.text()).toContain('ag_silent')
    }
  })
})

describe('the team cards', () => {
  const board = (teams: Team[], props: Record<string, unknown> = {}) => shallowMount(TeamBoard, {
    props: {
      teams, loading: false, loaded: true, agentsOff: false, hasAgents: true, canCreate: true, settingDefault: '',
      canEdit: () => true, canTest: () => true, membersOf, channelAvatarUrl: () => '', ...props,
    },
    global,
  })

  it('warns about silence only while the team answers for its channels', () => {
    const silent = { silent: ['staff'] }
    expect(board([team(silent)]).find('[data-testid="team-silent-alert-t1"]').exists()).toBe(true)
    expect(board([team({ ...silent, channels: [] })]).find('[data-testid="team-silent-alert-t1"]').exists()).toBe(false)
    const off = board([team({ ...silent, is_active: false })])
    expect(off.find('[data-testid="team-silent-alert-t1"]').exists()).toBe(false)
    expect(off.find('[data-testid="team-off-note-t1"]').exists()).toBe(true)
    expect(off.getComponent(TeamRoutes).props('off')).toBe(true)
  })

  it('draws no lines for the sales coordinator, which has no channels', () => {
    const wrapper = board([team({ kind: 'sales', channels: [], silent: ['staff'] })])
    expect(wrapper.findComponent(TeamRoutes).exists()).toBe(false)
    expect(wrapper.text()).toContain('ag_team_sales_note')
    expect(wrapper.find('[data-testid="team-make-default-t1"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="team-sales-test-t1"]').exists()).toBe(true)
  })

  it('offers a person who may only look nothing but the way in', () => {
    const wrapper = board([team()], { canCreate: false, canEdit: () => false, canTest: () => false })
    expect(wrapper.find('[data-testid="team-create"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="team-test-t1"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="team-make-default-t1"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="team-open-t1"]').text()).toBe('ag_view')
  })

  it('opens a team from its name and keeps the other buttons apart', async () => {
    const wrapper = board([team()])
    await wrapper.get('button.open').trigger('click')
    expect(wrapper.emitted('open')).toHaveLength(1)
    await wrapper.get('[data-testid="team-test-t1"]').trigger('click')
    await wrapper.get('[data-testid="team-make-default-t1"]').trigger('click')
    expect(wrapper.emitted('open')).toHaveLength(1)
    expect(wrapper.emitted('test')).toHaveLength(1)
    expect(wrapper.emitted('makeDefault')).toHaveLength(1)
  })

  it('says how many channels it does not name', () => {
    const channels = Array.from({ length: 9 }, (_, i) => ({ id: `c${i}`, name: `Kênh ${i}`, channel_type: 'zalo_oa', ai_team_id: '' }))
    const wrapper = board([team({ channels })])
    expect(wrapper.findAllComponents(ChannelAvatar)).toHaveLength(6)
    expect(wrapper.text()).toContain('ag_team_more_channels:{"n":3}')
  })

  it('shows placeholders while the teams load, and never the empty words', () => {
    const wrapper = board([], { loading: true, loaded: false })
    expect(wrapper.find('[data-testid="teams-loading"]').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('ag_teams_empty')
    expect(board([]).text()).toContain('ag_teams_empty')
    // A list that failed to load is not an empty one.
    expect(board([], { loaded: false }).text()).not.toContain('ag_teams_empty')
  })
})

describe('the members of a team', () => {
  const props = { members: [{ agent_id: 'a', position: 0, enabled: true }, { agent_id: 'gone', position: 1, enabled: true }], agentOf: (id: string) => (id === 'a' ? agent('a') : undefined), defaultAgentId: 'a' }

  it('keeps a member whose agent is gone in sight, with a way to remove it', async () => {
    const wrapper = shallowMount(TeamMembers, { props, global })
    const row = wrapper.get('[data-testid="member-gone"]')
    expect(row.text()).toContain('ag_team_member_missing')
    await row.get('[aria-label="ag_team_remove_member"]').trigger('click')
    expect(wrapper.emitted('remove')).toEqual([[1]])
  })

  it('takes the star back when it is pressed again', async () => {
    const wrapper = shallowMount(TeamMembers, { props, global })
    await wrapper.get('[data-testid="member-key-a"] .star').trigger('click')
    await wrapper.get('[data-testid="member-gone"] .star').trigger('click')
    expect(wrapper.emitted('default')).toEqual([[''], ['gone']])
  })

  it('has no buttons for a person who may only look', () => {
    const wrapper = shallowMount(TeamMembers, { props: { ...props, readonly: true }, global })
    expect(wrapper.find('.acts').exists()).toBe(false)
    expect(wrapper.find('.grip').exists()).toBe(false)
  })
})

describe('the sections of the team editor', () => {
  async function editor(t: Team | null, extra: Record<string, unknown> = {}) {
    const wrapper = shallowMount(TeamEditorDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', team: t, agents: [agent('a'), agent('b'), agent('c', 'staff')], ...extra }, global,
    })
    await flushPromises()
    return { wrapper, vm: wrapper.vm as any }
  }
  const refuse = (field: string) => mocks.put.mockRejectedValue({ response: { status: 400, data: { error: 'invalid_agent', field, message: 'sai' } } })

  it.each([
    ['name', 'general'], ['is_active', 'general'], ['persona_prompt', 'general'],
    ['members', 'members'], ['default_agent_id', 'members'], ['options.sticky_minutes', 'routing'],
  ])('opens the section of a refused %s', async (field, section) => {
    refuse(field)
    const { vm } = await editor(team())
    vm.section = section === 'members' ? 'general' : 'members'
    await vm.save()
    await flushPromises()
    expect(vm.section).toBe(section)
    expect(vm.errors).toEqual({ [field]: 'sai' })
    expect(vm.sections.find((s: any) => s.key === section).marks[0].tone).toBe('error')
  })

  it('opens the sales section of a refused number of hours', async () => {
    refuse('options.sales.question_hours')
    const { vm } = await editor(team({ kind: 'sales', channels: [] }))
    expect(vm.sections.map((s: any) => s.key)).toEqual(['general', 'members', 'manager', 'context'])
    await vm.save()
    await flushPromises()
    expect(vm.section).toBe('manager')
  })

  it('finds which prompt is too long, as the server names one field for both', async () => {
    refuse('persona_prompt')
    const { vm } = await editor(team({ router_prompt: 'x'.repeat(120_001) }))
    await vm.save()
    await flushPromises()
    expect(vm.errors).toEqual({ router_prompt: 'sai' })
    expect(vm.section).toBe('routing')
  })

  it('never swallows an error about a field it does not know', async () => {
    refuse('something_new')
    const { wrapper, vm } = await editor(team())
    await vm.save()
    await flushPromises()
    expect(wrapper.get('[data-testid="team-error"]').text()).toBe('sai')
  })

  it('names the sections that hold a draft, and none after a change is taken back', async () => {
    const { wrapper, vm } = await editor(team())
    expect(wrapper.find('[data-testid="team-unsaved"]').exists()).toBe(false)
    vm.draft.persona_prompt = 'Xưng em'
    vm.move(0, 1)
    vm.draft.options.disable_handoff = true
    await flushPromises()
    expect(wrapper.get('[data-testid="team-unsaved"]').text()).toBe('ag_team_unsaved:{"sections":"ag_team_part_general, ag_team_part_members, ag_team_part_routing"}')
    vm.draft.persona_prompt = ''
    vm.move(1, 0)
    vm.draft.options.disable_handoff = false
    await flushPromises()
    expect(vm.dirty).toBe(false)
    expect(wrapper.find('[data-testid="team-unsaved"]').exists()).toBe(false)
  })

  it('points at the agents from outside when somebody gets no answer', async () => {
    const { vm } = await editor(team({ members: [agent('a')] }))
    expect(vm.sections[1].marks).toEqual([{ tone: 'warning', label: 'ag_silent: ag_sender_staff' }])
  })

  it('starts each team at the first section', async () => {
    const { wrapper, vm } = await editor(team())
    vm.section = 'routing'
    await wrapper.setProps({ modelValue: false })
    await wrapper.setProps({ modelValue: true })
    expect(vm.section).toBe('general')
  })
})
