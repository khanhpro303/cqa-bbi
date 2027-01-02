// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AIAgents from '../views/AIAgents.vue'
import TeamEditorDialog from '../components/ai-agents/TeamEditorDialog.vue'
import NativeMoveCard from '../components/ai-agents/NativeMoveCard.vue'
import AgentSwitchCard from '../components/ai-agents/AgentSwitchCard.vue'
import ChatIntakeCard from '../components/ai-agents/ChatIntakeCard.vue'
import AgentSwitchDialog from '../components/ai-agents/AgentSwitchDialog.vue'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import SePayConnectionCard from '../components/settings/SePayConnectionCard.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ChannelLabel from '../components/channels/ChannelLabel.vue'
import AIEngines from '../views/AIEngines.vue'
import { useAuthStore } from '../stores/auth'
import { useChatbotStore } from '../stores/chatbot'
import type { ToolInfo } from '../components/ai-agents/types'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn(), put: vi.fn(), post: vi.fn(), delete: vi.fn(), replace: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: {}, path: '/tenant-1/ai-agents' }),
  useRouter: () => ({ replace: mocks.replace }),
  createRouter: vi.fn(),
  createWebHistory: vi.fn(),
}))
vi.mock('vuetify', () => ({ useTheme: () => ({ global: { current: { value: { dark: false } } } }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key.startsWith('ag_tool_') || key.startsWith('ag_group_'),
  }),
}))

const both: Array<'public' | 'private'> = ['public', 'private']
const tools: ToolInfo[] = [
  { name: 'search_product_by_image', group: 'products', tiers: both, writes: false },
  { name: 'lookup_debt', group: 'debt', tiers: both, writes: false },
  { name: 'find_customer', group: 'customers', tiers: both, writes: false },
  { name: 'complaint_record', group: 'complaints', tiers: both, writes: true },
  { name: 'draft_order_create', group: 'orders', tiers: both, writes: true, hidden: true },
]
const customerAgent = { id: 'a1', key: 'tro-ly-khach-hang', name: 'Trợ lý khách hàng', description: '', audience: 'customer', runtime: 'langflow', langflow_flow_id: '', provider: '', model: '', tools: ['lookup_debt'], knowledge_tags: [], options: {}, is_active: true }
const staffAgent = { ...customerAgent, id: 'a2', key: 'tro-ly-noi-bo', name: 'Trợ lý nội bộ', audience: 'staff', options: {} }
const debtAgent = { ...customerAgent, id: 'a3', key: 'cong-no', name: 'Bot công nợ', options: {} }
const defaultTeam = {
  id: 't1', name: 'Mặc định', persona_prompt: '', router_prompt: '', default_agent_id: 'a1', is_default: true, is_active: true, options: {},
  members: [customerAgent, staffAgent],
  memberships: [{ team_id: 't1', agent_id: 'a1', position: 0, enabled: true }, { team_id: 't1', agent_id: 'a2', position: 1, enabled: true }],
  channels: [{ id: 'oa', name: 'OA BBI', channel_type: 'zalo_oa', ai_team_id: '' }],
  silent: [],
}
const debtTeam = {
  id: 't2', name: 'Công nợ', persona_prompt: 'Xưng em.', router_prompt: '', default_agent_id: 'a3', is_default: false, is_active: true, options: { sticky_minutes: 30 },
  members: [debtAgent],
  memberships: [{ team_id: 't2', agent_id: 'a3', position: 0, enabled: true }],
  channels: [{ id: 'pz', name: 'Zalo Lan', channel_type: 'personal_zalo_import', ai_team_id: 't2', avatar_url: 'https://cdn.example.com/lan.jpg' }],
  silent: ['staff'],
}

function routeGet(overrides: Record<string, unknown> = {}) {
  return async (url: string) => {
    const table: Record<string, unknown> = {
      '/tenants/tenant-1/settings/ai-agents': { enabled: true, has_agents: true },
      '/tenants/tenant-1/chatbot/status': { active: true, channels: [] },
      '/tenants/tenant-1/ai-agent-tools': { tools, runtimes: ['langflow'] },
      '/tenants/tenant-1/ai-agents': { agents: [customerAgent, staffAgent, debtAgent] },
      '/tenants/tenant-1/ai-teams': { teams: [defaultTeam, debtTeam] },
      '/tenants/tenant-1/users': [{ user_id: 'u1', name: 'Lan' }],
      '/tenants/tenant-1/sales-templates': { templates: [] },
      ...overrides,
    }
    if (!(url in table)) throw new Error(`unexpected GET ${url}`)
    return { data: table[url] }
  }
}

// The agent list and the team cards are their own components; render them so rows are visible.
const stubs = { global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true, stubs: { AgentDirectory: false, TeamBoard: false } } }

function setRole(role: string) {
  setActivePinia(createPinia())
  useAuthStore().tenantPerms = { role, permissions: {} }
}

beforeEach(() => {
  const values = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
    removeItem: (key: string) => values.delete(key),
  })
  vi.stubGlobal('sessionStorage', {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => values.set(key, value),
    removeItem: (key: string) => values.delete(key),
  })
  setRole('owner')
  mocks.get.mockReset().mockImplementation(routeGet())
  mocks.put.mockReset().mockResolvedValue({ data: {} })
  mocks.post.mockReset().mockResolvedValue({ data: {} })
  mocks.delete.mockReset().mockResolvedValue({ data: {} })
  mocks.replace.mockReset()
})

describe('Agents AI page', () => {
  it('keeps workspace connection management off the Agents AI page', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    expect(wrapper.find('[data-testid="panel-agents"]').exists()).toBe(true)
    expect(wrapper.findComponent(SePayConnectionCard).exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows SePay as a configured capability for an agent with no ERP tools', async () => {
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/ai-agents': { agents: [{ ...staffAgent, runtime: 'native', tools: [], options: { sepay_lookup: true } }] },
    }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const agent = wrapper.get('[data-testid="agent-row-tro-ly-noi-bo"]')
    expect(agent.text()).toContain('SePay')
    expect(agent.text()).not.toContain('ag_no_tools')
    wrapper.unmount()
  })

  it('offers to move agents off Langflow until the last one is moved', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const card = wrapper.getComponent(NativeMoveCard)
    expect(card.props()).toMatchObject({ tenantId: 'tenant-1', count: 3 })
    const native = [customerAgent, staffAgent, debtAgent].map(agent => ({ ...agent, runtime: 'native' }))
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/ai-agents': { agents: native } }))
    card.vm.$emit('moved')
    await flushPromises()
    expect(wrapper.findComponent(NativeMoveCard).exists()).toBe(false)
    wrapper.unmount()
  })

  it('offers no move to someone who may only look', async () => {
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agent_management: 'r' } }
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    expect(wrapper.find('[data-testid="panel-agents"]').exists()).toBe(true)
    expect(wrapper.findComponent(NativeMoveCard).exists()).toBe(false)
    wrapper.unmount()
  })

  it('lists agents, teams and every chat channel with who answers', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.agents).toHaveLength(3)
    expect(wrapper.find('[data-testid="agent-row-cong-no"]').exists()).toBe(true)

    const rows = vm.channelRows
    expect(rows.map((r: any) => r.channel.id)).toEqual(['oa', 'pz'])
    const oa = rows.find((r: any) => r.channel.id === 'oa')
    expect(oa.selectValue).toBe('')
    expect(oa.picks.customer.key).toBe('tro-ly-khach-hang')
    expect(oa.picks.staff.key).toBe('tro-ly-noi-bo')
    const pz = rows.find((r: any) => r.channel.id === 'pz')
    expect(pz.selectValue).toBe('t2')
    expect(pz.picks.customer.key).toBe('cong-no')
    expect(pz.picks.staff).toBeNull()
    expect(vm.teamItems.map((i: any) => i.value)).toEqual(['', 't2'])

    vm.tab = 'teams'
    await flushPromises()
    expect(wrapper.find('[data-testid="team-silent-alert-t2"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="team-silent-alert-t1"]').exists()).toBe(false)
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'teams' } })
  })

  it('has how the bot takes messages above the channels, for admins to change', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    expect(wrapper.findComponent(ChatIntakeCard).exists()).toBe(false)
    ;(wrapper.vm as any).tab = 'channels'
    await flushPromises()
    expect(wrapper.getComponent(ChatIntakeCard).props()).toEqual({ tenantId: 'tenant-1', canEdit: true })
    wrapper.unmount()
    useAuthStore().tenantPerms = { role: 'member', permissions: { ai_agent_management: 'rw', ai_engines: 'rw' } }
    const member = shallowMount(AIAgents, stubs)
    await flushPromises()
    ;(member.vm as any).tab = 'channels'
    await flushPromises()
    expect(member.getComponent(ChatIntakeCard).props('canEdit')).toBe(false)
    member.unmount()
  })

  it('shows the task models tab while the agent switch is off', async () => {
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/settings/ai-agents': { enabled: false, has_agents: false } }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const vm = wrapper.vm as any
    expect(wrapper.find('[data-testid="tab-models"]').exists()).toBe(true)
    vm.tab = 'models'
    await flushPromises()
    const panel = wrapper.findComponent(TaskModelsPanel)
    expect(panel.exists()).toBe(true)
    expect(panel.props('agents')).toHaveLength(3)
    expect(mocks.replace).toHaveBeenCalledWith({ query: { tab: 'models' } })
  })

  it('moves a channel back to the default team', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    await (wrapper.vm as any).setChannelTeam('pz', '')
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/channels/pz/ai-team', { team_id: '' })
    expect(mocks.get.mock.calls.filter(c => c[0] === '/tenants/tenant-1/ai-teams')).toHaveLength(2)
  })

  it('makes another team the default so the old one can be deleted', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const vm = wrapper.vm as any
    vm.tab = 'teams'
    vm.openTeam(vm.teams[0])
    await flushPromises()
    expect(wrapper.find('[data-testid="team-make-default-t1"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="team-make-default-t2"]').exists()).toBe(true)

    const teamURL = '/tenants/tenant-1/ai-teams'
    const promotedTeams = [
      { ...defaultTeam, is_default: false, channels: [] },
      { ...debtTeam, is_default: true, channels: [...defaultTeam.channels, { ...debtTeam.channels[0]!, ai_team_id: '' }] },
    ]
    let finishOldLoad!: (response: { data: { teams: unknown[] } }) => void
    mocks.get.mockImplementationOnce(() => new Promise(resolve => { finishOldLoad = resolve }))
    const oldReload = vm.$.setupState.loadTeams()
    mocks.get.mockImplementation(routeGet({ [teamURL]: { teams: promotedTeams } }))
    await wrapper.get('[data-testid="team-make-default-t2"]').trigger('click')
    await flushPromises()
    finishOldLoad({ data: { teams: [defaultTeam, debtTeam] } })
    await oldReload
    await flushPromises()

    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-teams/t2/default')
    expect(wrapper.find('[data-testid="team-make-default-t2"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="team-make-default-t1"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-testid^="team-card-"]').map(card => card.attributes('data-testid'))).toEqual(['team-card-t1', 'team-card-t2'])
    expect(wrapper.findComponent(TeamEditorDialog).props('team')).toMatchObject({ id: 't1', is_default: false, channels: [] })
    expect(vm.channelRows.map((row: { selectValue: string }) => row.selectValue)).toEqual(['', ''])
  })

  it('uses channel avatars on coordinator cards and in the channel list', async () => {
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    for (const tab of ['teams', 'channels']) {
      ;(wrapper.vm as any).tab = tab
      await flushPromises()
      const avatars = wrapper.findAllComponents(ChannelAvatar).map(avatar => avatar.props())
      expect(avatars).toEqual([
        expect.objectContaining({ channelType: 'zalo_oa', channelId: 'oa' }),
        expect.objectContaining({ channelType: 'personal_zalo_import', channelId: 'pz', avatarUrl: 'https://cdn.example.com/lan.jpg' }),
      ])
    }
  })

  it('distinguishes same-named badges and refreshes their channel avatars in the agent list', async () => {
    const channel = debtTeam.channels[0]!
    const sameNameTeam = { ...debtTeam, name: defaultTeam.name, members: [customerAgent], memberships: [] }
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/ai-teams': { teams: [defaultTeam, sameNameTeam] } }))
    const wrapper = shallowMount(AIAgents, stubs)
    try {
      await flushPromises()
      const badges = wrapper.get('[data-testid="agent-row-tro-ly-khach-hang"]').findAll('.team-chip')
      expect(badges.map(badge => badge.text())).toEqual(['Mặc định', 'Mặc định'])
      expect(badges[0]!.getComponent(ChannelAvatar).props('channelId')).toBe('oa')
      expect(badges[1]!.getComponent(ChannelAvatar).props('avatarUrl')).toBe(channel.avatar_url)
      expect(badges[1]!.get('[role="img"]').attributes('aria-label')).toBe(channel.name)

      const avatarUrl = 'https://cdn.example.com/lan-updated.jpg'
      mocks.get.mockImplementation(routeGet({
        '/tenants/tenant-1/ai-teams': { teams: [defaultTeam, { ...sameNameTeam, channels: [{ ...channel, avatar_url: avatarUrl }] }] },
      }))
      document.dispatchEvent(new Event('visibilitychange'))
      await flushPromises()
      expect(badges[1]!.getComponent(ChannelAvatar).props('avatarUrl')).toBe(avatarUrl)
    } finally {
      wrapper.unmount()
      hidden.mockRestore()
    }
  })

  it('tells same-named teams apart and warns when a channel points at an empty one', async () => {
    const leftover = { ...debtTeam, id: 't9', name: 'Mặc định', default_agent_id: '', members: [], memberships: [],
      channels: [{ id: 'oa', name: 'OA BBI', channel_type: 'zalo_oa', ai_team_id: 't9' }], silent: ['customer', 'staff'] }
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/ai-teams': { teams: [{ ...defaultTeam, channels: [] }, leftover] } }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const vm = wrapper.vm as any
    const titles = vm.teamItems.map((i: any) => i.title)
    expect(titles[0]).toContain('ag_channel_follow_default')
    expect(vm.teamLabel(defaultTeam)).toBe('Mặc định · ag_team_n_agents:{"n":2}')
    expect(vm.teamLabel(leftover)).toBe('Mặc định · ag_team_empty_short')
    const oa = vm.channelRows.find((r: any) => r.channel.id === 'oa')
    expect(oa.selectValue).toBe('t9')
    expect(oa.silentTeam).toBe('Mặc định')
    vm.tab = 'channels'
    await flushPromises()
    expect(wrapper.find('[data-testid="channel-silent-oa"]').exists()).toBe(true)
  })

  it('gives otherwise identical explicit teams distinct labels', async () => {
    const duplicate = { ...debtTeam, id: 't3', channels: [] }
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/ai-teams': { teams: [defaultTeam, debtTeam, duplicate] } }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.teamItems.slice(1)).toEqual([
      { value: 't2', title: 'Công nợ · ag_team_n_agents:{"n":1} · t2' },
      { value: 't3', title: 'Công nợ · ag_team_n_agents:{"n":1} · t3' },
    ])
    wrapper.unmount()
  })

  it('shows a legacy assignment to the current default as following the default', async () => {
    const team = { ...defaultTeam, channels: [
      ...defaultTeam.channels,
      { id: 'pinned', name: 'OA ghim bộ', channel_type: 'zalo_oa', ai_team_id: defaultTeam.id },
    ] }
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/ai-teams': { teams: [team, debtTeam] } }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.channelRows.find((row: any) => row.channel.id === 'oa').selectValue).toBe('')
    expect(vm.channelRows.find((row: any) => row.channel.id === 'pinned').selectValue).toBe('')
    expect(vm.teamItems.map((item: any) => item.value)).toEqual(['', 't2'])
    expect(vm.teamItems[0].title).not.toBe(vm.teamItems[1].title)
    wrapper.unmount()
  })

  it('hides the empty-team warning while Agents AI is off', async () => {
    const emptyDefault = { ...defaultTeam, default_agent_id: '', members: [], memberships: [] }
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/settings/ai-agents': { enabled: false },
      '/tenants/tenant-1/ai-teams': { teams: [emptyDefault] },
    }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    ;(wrapper.vm as any).tab = 'channels'
    await flushPromises()
    expect(wrapper.find('[data-testid="channel-row-oa"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="channel-silent-oa"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('falls back to the default team when a channel points at a team that is off', async () => {
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/ai-teams': { teams: [defaultTeam, { ...debtTeam, is_active: false }] } }))
    const wrapper = shallowMount(AIAgents, stubs)
    await flushPromises()
    const pz = (wrapper.vm as any).channelRows.find((r: any) => r.channel.id === 'pz')
    expect(pz.ownInactive).toBe(true)
    expect(pz.picks.customer.key).toBe('tro-ly-khach-hang')
  })
})

describe('Team editor', () => {
  const agents = [customerAgent, staffAgent, debtAgent] as any[]

  it('saves members in their new order and warns about silent audiences', async () => {
    mocks.put.mockResolvedValue({ data: { ...debtTeam } })
    const wrapper = shallowMount(TeamEditorDialog, { props: { modelValue: true, tenantId: 'tenant-1', team: debtTeam as any, agents }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.silent).toEqual(['staff'])
    expect(wrapper.find('[data-testid="team-silent-staff"]').exists()).toBe(true)
    vm.addMember('a2')
    expect(vm.silent).toEqual([])
    expect(vm.picks.staff.key).toBe('tro-ly-noi-bo')
    vm.move(1, 0)
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/ai-teams/t2', {
      name: 'Công nợ', persona_prompt: 'Xưng em.', router_prompt: '', default_agent_id: 'a3', is_active: true,
      options: { sticky_minutes: 30 },
      members: [{ agent_id: 'a2', position: 0, enabled: true }, { agent_id: 'a3', position: 1, enabled: true }],
    })
  })

  it('clears the default agent when it leaves the team and blocks deleting teams in use', async () => {
    const wrapper = shallowMount(TeamEditorDialog, { props: { modelValue: true, tenantId: 'tenant-1', team: debtTeam as any, agents }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.deleteBlockedReason).toContain('Zalo Lan')
    expect(wrapper.getComponent(ChannelLabel).props()).toMatchObject({ channelType: 'personal_zalo_import', avatarUrl: 'https://cdn.example.com/lan.jpg' })
    vm.removeMember(0)
    expect(vm.draft.default_agent_id).toBe('')
    expect(vm.silent).toEqual(['customer', 'staff'])

    const def = shallowMount(TeamEditorDialog, { props: { modelValue: true, tenantId: 'tenant-1', team: defaultTeam as any, agents }, ...stubs })
    await flushPromises()
    expect((def.vm as any).deleteBlockedReason).toBe('ag_team_delete_default')
  })

  it('creates a team', async () => {
    mocks.post.mockResolvedValue({ data: { id: 't3', name: 'Marketing' } })
    const wrapper = shallowMount(TeamEditorDialog, { props: { modelValue: true, tenantId: 'tenant-1', team: null, agents }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.save()
    expect(vm.errors.name).toBe('ag_err_name')
    vm.draft.name = 'Marketing'
    vm.addMember('a1')
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-teams', expect.objectContaining({
      name: 'Marketing', options: {}, members: [{ agent_id: 'a1', position: 0, enabled: true }],
    }))
  })
})

describe('Agent switch', () => {
  const props = { tenantId: 'tenant-1', canSwitch: true, teams: [defaultTeam, debtTeam] as any[] }

  it('turns agents on after confirming and warns about silent teams', async () => {
    mocks.put.mockResolvedValue({ data: { enabled: true, has_agents: true } })
    const wrapper = shallowMount(AgentSwitchCard, { props: { ...props, settings: { enabled: false, has_agents: true } }, ...stubs })
    const vm = wrapper.vm as any
    vm.askSwitch(true)
    expect(vm.confirmSwitch).toBe(true)
    expect(vm.silentTeams).toEqual(['Công nợ (ag_audience_staff)'])
    expect(mocks.put).not.toHaveBeenCalled()
    await vm.applySwitch()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-agents', { enabled: true })
    expect(wrapper.emitted('update:settings')?.[0]).toEqual([{ enabled: true, has_agents: true }])
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('names the channels that stop, then shares the new state with the other pages', async () => {
    const bots = [{ id: 'c1', name: 'OA BBI', channel_type: 'zalo_oa', bot: 'chatbot' }, { id: 'c2', name: 'Zalo Lan', channel_type: 'personal_zalo_import', bot: 'internbot' }]
    mocks.get.mockImplementation(routeGet({ '/tenants/tenant-1/chatbot/status': { active: true, channels: bots } }))
    mocks.put.mockResolvedValue({ data: { enabled: false, has_agents: true } })
    const wrapper = shallowMount(AgentSwitchCard, { props: { ...props, settings: { enabled: true, has_agents: true } }, ...stubs })
    const vm = wrapper.vm as any
    vm.askSwitch(false)
    await flushPromises()
    const dialog = wrapper.getComponent(AgentSwitchDialog)
    expect(dialog.props()).toMatchObject({ modelValue: true, turnOn: false })
    const opened = shallowMount(AgentSwitchDialog, { props: { modelValue: true, tenantId: 'tenant-1', turnOn: false }, ...stubs })
    await flushPromises()
    const channels = opened.get('[data-testid="agent-switch-channels"]').text()
    expect(channels).toContain('ag_switch_channels_off')
    expect(channels).toContain('OA BBI')
    expect(channels).toContain('Zalo Lan (Internbot)')
    dialog.vm.$emit('confirm')
    await flushPromises()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-agents', { enabled: false })
    expect(useChatbotStore().isActive('tenant-1')).toBe(false)
    expect(useChatbotStore().isLoaded('tenant-1')).toBe(true)
  })

  it('offers making the first agents before the first switch, to owners and admins only', async () => {
    const off = { enabled: false, has_agents: false }
    const owner = shallowMount(AgentSwitchCard, { props: { ...props, settings: off }, ...stubs })
    expect(owner.find('[data-testid="agent-migrate"]').exists()).toBe(true)
    const viewer = shallowMount(AgentSwitchCard, { props: { ...props, canSwitch: false, settings: off }, ...stubs })
    expect(viewer.find('[data-testid="agent-migrate"]').exists()).toBe(false)
    expect(viewer.get('[data-testid="agent-switch"]').attributes('disabled')).toBe('true')
  })

  it('says why the first agents cannot be made, in the words of the server', async () => {
    const message = 'Chưa lưu API key của nhà cung cấp này.'
    const refusal = { response: { status: 400, data: { error: 'invalid_agent', field: 'provider', message } } }
    mocks.put.mockRejectedValueOnce(refusal).mockRejectedValueOnce(new Error('offline'))
    mocks.post.mockRejectedValueOnce(refusal)
    const wrapper = shallowMount(AgentSwitchCard, { props: { ...props, settings: { enabled: false, has_agents: false } }, ...stubs })
    const vm = wrapper.vm as any
    vm.askSwitch(true)
    await vm.applySwitch()
    await vm.migrate()
    await vm.applySwitch()
    expect(wrapper.emitted('notify')).toEqual([[message, 'error'], [message, 'error'], ['ag_switch_failed', 'error']])
    expect(vm.confirmSwitch).toBe(true)
    expect(wrapper.emitted('update:settings')).toBeUndefined()
  })
})

describe('AI Engines page', () => {
  it.each(['owner', 'admin'])('shows the workspace SePay connection to %s', (role) => {
    setRole(role)
    const wrapper = shallowMount(AIEngines, stubs)
    expect(wrapper.getComponent(SePayConnectionCard).props('tenantId')).toBe('tenant-1')
    wrapper.unmount()
  })

  it('hides the SePay connection from members with settings access', () => {
    setRole('member')
    useAuthStore().tenantPerms.permissions = { settings: 'r' }
    const wrapper = shallowMount(AIEngines, stubs)
    expect(wrapper.findComponent(SePayConnectionCard).exists()).toBe(false)
    wrapper.unmount()
  })

  it('has no bot prompt left to edit: only the CRM prompts', async () => {
    mocks.get.mockImplementation(async (url: string) => ({
      data: url.endsWith('/settings') ? { settings: {
        ai_engine_system_prompt: 'public prompt',
        ai_engine_system_prompt_internal: 'internal prompt',
        ai_engine_system_prompt_crm_analysis: 'Zalo prompt',
      } } : [],
    }))
    const wrapper = shallowMount(AIEngines, { ...stubs, global: { ...stubs.global, stubs: { RouterLink: true } } })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.enginePrompts.map((p: { key: string }) => p.key)).toEqual(['crm_analysis', 'messenger_insights'])
    vm.openPromptModal('crm_analysis')
    vm.promptModalText = 'new crm'
    await vm.savePromptModal()
    expect(mocks.patch).toHaveBeenCalledWith('/tenants/tenant-1/settings/ai-engines', {
      system_prompt_crm_analysis: 'new crm',
    })
    expect(vm.crmPrompts.crmAnalysis).toBe('new crm')
  })
})
