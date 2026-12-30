// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import AIAgents from '../views/AIAgents.vue'
import BrowserAgentSettings from '../components/ai-agents/BrowserAgentSettings.vue'
import AgentEditorDialog from '../components/ai-agents/AgentEditorDialog.vue'
import TeamEditorDialog from '../components/ai-agents/TeamEditorDialog.vue'
import AgentSwitchCard from '../components/ai-agents/AgentSwitchCard.vue'
import AgentSwitchDialog from '../components/ai-agents/AgentSwitchDialog.vue'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import ToolHelp from '../components/ai-agents/ToolHelp.vue'
import SePayConnectionCard from '../components/settings/SePayConnectionCard.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ChannelLabel from '../components/channels/ChannelLabel.vue'
import AIEngines from '../views/AIEngines.vue'
import { useAuthStore } from '../stores/auth'
import { useChatbotStore } from '../stores/chatbot'
import type { Agent, ToolInfo } from '../components/ai-agents/types'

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
      '/tenants/tenant-1/sales-missions/options': { contact_channels: [
        { id: 'oa', name: 'OA BBI', channel_type: 'zalo_oa' },
        { id: 'pz', name: 'Zalo Lan', channel_type: 'personal_zalo_import' },
      ] },
      '/tenants/tenant-1/ai-agents/a3': { ...debtAgent, system_prompt: 'Chỉ trả lời công nợ.\nDòng 2' },
      '/tenants/tenant-1/ai-agents/a3/revisions': { revisions: [
        { id: 'r2', agent_id: 'a3', name: 'Bot công nợ', description: '', system_prompt: 'Chỉ trả lời công nợ.\nDòng 2', edited_by: 'u1', created_at: '2026-11-28T03:00:00Z' },
        { id: 'r1', agent_id: 'a3', name: 'Bot nợ', description: 'cũ', system_prompt: 'Bản cũ', edited_by: '', created_at: '2026-11-27T03:00:00Z' },
      ] },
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

describe('Agent editor', () => {
  const base = { tenantId: 'tenant-1', catalog: tools, runtimes: ['langflow'], teamNames: [] as string[] }

  it('offers only Personal Zalo channels as a Sales agent assignment frontier', async () => {
    const wrapper = shallowMount(AgentEditorDialog, {
      props: { ...base, modelValue: true, agentId: '', kinds: ['sales'] },
      ...stubs,
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/sales-missions/options')
    expect(vm.assignmentChannelItems).toEqual([{ title: 'Zalo Lan', value: 'pz', channel_type: 'personal_zalo_import' }])
    expect(wrapper.find('[data-testid="agent-sales-frontier-section"]').exists()).toBe(true)
    vm.draft.options.assignment_channel_id = 'pz'
    expect(vm.draft.options.assignment_channel_id).toBe('pz')
  })

  it('creates an agent with a key made from its name and only the chosen tools', async () => {
    mocks.post.mockResolvedValue({ data: { ...debtAgent, id: 'new' } })
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: '' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.name = 'Bot công nợ'
    ;(wrapper.vm as any).$.setupState.onNameInput('Bot công nợ')
    vm.draft.tools = ['search_product_by_image', 'lookup_debt', 'find_customer']
    vm.draft.system_prompt = 'Chỉ trả lời công nợ.'
    vm.draft.provider = 'openai'
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents', expect.objectContaining({
      key: 'bot-cong-no', name: 'Bot công nợ', audience: 'customer', runtime: 'langflow',
      tools: ['search_product_by_image', 'lookup_debt', 'find_customer'], provider: '', model: '', system_prompt: 'Chỉ trả lời công nợ.',
    }))
    expect(wrapper.emitted('saved')?.[0]?.[0]).toMatchObject({ id: 'new' })
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
  })

  it('puts an info button beside every tool it lists', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: '' }, ...stubs })
    await flushPromises()
    const names = wrapper.findAllComponents(ToolHelp).map(c => c.props('name'))
    // draft_order_create is hidden and not selected, so it is not listed.
    expect(names.sort()).toEqual(['complaint_record', 'find_customer', 'lookup_debt', 'search_product_by_image', 'sepay_lookup'])
  })

  it('shows a backend field error next to the field', async () => {
    mocks.put.mockRejectedValue({ response: { status: 400, data: { error: 'invalid_agent', field: 'langflow_flow_id', message: 'agent phục vụ khách không được chạy trên flow nội bộ' } } })
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.draft.system_prompt).toBe('Chỉ trả lời công nợ.\nDòng 2')
    vm.draft.langflow_flow_id = 'internal-flow'
    await vm.save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents/a3', expect.objectContaining({ langflow_flow_id: 'internal-flow', key: 'cong-no' }))
    expect(vm.errors).toEqual({ langflow_flow_id: 'agent phục vụ khách không được chạy trên flow nội bộ' })
    expect(wrapper.emitted('saved')).toBeUndefined()
  })

  it('keeps a late agent load out of the next editor identity', async () => {
    let finishOld!: (value: { data: unknown }) => void
    const newAgent = {
      ...debtAgent,
      id: 'b1',
      name: 'Agent mới',
      system_prompt: 'Prompt mới',
      options: { playbooks: { service: { description: 'Mới', content: 'Nội dung mới' } } },
    }
    mocks.get.mockImplementation((url: string) => {
      if (url === '/tenants/tenant-1/ai-agents/a3') {
        return new Promise(resolve => { finishOld = resolve })
      }
      if (url === '/tenants/tenant-2/ai-agents/b1') return Promise.resolve({ data: newAgent })
      throw new Error(`unexpected GET ${url}`)
    })
    const wrapper = shallowMount(AgentEditorDialog, {
      props: { ...base, canPreview: true, modelValue: true, agentId: 'a3' },
      ...stubs,
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="agent-prompt-preview"]').exists()).toBe(false)
    await (wrapper.vm as any).save()
    expect(mocks.put).not.toHaveBeenCalled()

    await wrapper.setProps({ tenantId: 'tenant-2', agentId: 'b1' })
    await flushPromises()
    expect((wrapper.vm as any).draft).toMatchObject({ id: 'b1', name: 'Agent mới', system_prompt: 'Prompt mới' })
    expect(wrapper.find('[data-testid="agent-prompt-preview"]').exists()).toBe(true)

    finishOld({ data: {
      ...debtAgent,
      system_prompt: 'PROMPT CŨ KHÔNG ĐƯỢC ÁP DỤNG',
      options: { playbooks: { service: { description: 'Cũ', content: 'Nội dung cũ' } } },
    } })
    await flushPromises()
    expect((wrapper.vm as any).draft).toMatchObject({
      id: 'b1',
      system_prompt: 'Prompt mới',
      options: { playbooks: { service: { description: 'Mới', content: 'Nội dung mới' } } },
    })
    await (wrapper.vm as any).save()
    expect(mocks.put).toHaveBeenCalledWith('/tenants/tenant-2/ai-agents/b1', expect.objectContaining({
      id: 'b1',
      system_prompt: 'Prompt mới',
      options: { playbooks: { service: { description: 'Mới', content: 'Nội dung mới' } } },
    }))
  })

  it('blocks save and prompt preview after an agent load fails', async () => {
    mocks.get.mockRejectedValue(new Error('load failed'))
    const wrapper = shallowMount(AgentEditorDialog, {
      props: { ...base, canPreview: true, modelValue: true, agentId: 'a3' },
      ...stubs,
    })
    await flushPromises()
    expect(wrapper.text()).toContain('ag_load_failed')
    expect(wrapper.find('[data-testid="agent-prompt-preview"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="agent-prompt-preview-footer"]').exists()).toBe(false)
    await (wrapper.vm as any).save()
    expect(mocks.put).not.toHaveBeenCalled()
  })

  it('requires a system prompt for the native runtime', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, runtimes: ['langflow', 'native'], modelValue: true, agentId: '' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.name = 'Bot native'
    vm.draft.key = 'bot-native'
    vm.draft.runtime = 'native'
    vm.draft.provider = '9router'
    vm.draft.model = 'cx/gpt-5'
    await vm.save()
    expect(mocks.post).not.toHaveBeenCalled()
    expect(vm.errors.system_prompt).toBe('ag_field_prompt_native_required')
    vm.draft.system_prompt = 'Trả lời ngắn.'
    mocks.post.mockResolvedValue({ data: { id: 'n1', name: 'Bot native' } })
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents', expect.objectContaining({ runtime: 'native', provider: '9router', model: 'cx/gpt-5' }))
  })

  it('lists tools as accordion panels with SePay under internal finance', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: '' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.audience = 'staff'
    await flushPromises()
    expect(vm.toolGroups.map((g: any) => g.group)).toEqual(['products', 'customers', 'debt', 'internal_finance', 'complaints'])
    expect(vm.panelsModel).toEqual([])

    vm.toggleGroup('internal_finance')
    expect(vm.draft.options.sepay_lookup).toBe(true)
    expect(vm.groupSummary('internal_finance')).toBe('ag_tool_sepay_lookup')
    vm.toggleGroup('internal_finance')
    expect(vm.draft.options.sepay_lookup).toBeUndefined()
    expect(vm.groupSummary('internal_finance')).toBe('ag_tools_group_none')

    vm.selectAllTools()
    expect(vm.selectedTools).toEqual(['search_product_by_image', 'lookup_debt', 'find_customer', 'complaint_record', 'sepay_lookup'])
    vm.clearTools()
    expect(vm.selectedTools).toEqual([])

    // Search narrows the list and opens every panel that still matches.
    vm.toolQuery = 'LOOKUP_DEBT'
    await flushPromises()
    expect(vm.visibleGroups.map((g: any) => g.group)).toEqual(['debt'])
    expect(vm.panelsModel).toEqual(['debt'])
    vm.toolQuery = 'sepay'
    await flushPromises()
    expect(vm.visibleGroups.map((g: any) => g.group)).toEqual(['internal_finance'])
    vm.toolQuery = 'Trình duyệt MCP'
    await flushPromises()
    expect(vm.panelsModel).toEqual(['browser_mcp'])
    expect(wrapper.find('[data-testid="tool-search-empty"]').exists()).toBe(false)
    vm.toolQuery = ''
    vm.toggleAllPanels()
    expect(vm.panelsModel).toHaveLength(6)
    wrapper.unmount()
  })

  it('preserves the SePay option across runtimes for staff-only agents', async () => {
    const wrapper = shallowMount(AgentEditorDialog, {
      props: { ...base, runtimes: ['langflow', 'native'], modelValue: true, agentId: '' },
      global: {
        ...stubs.global,
        stubs: {
          VCheckbox: {
            props: ['modelValue', 'disabled'],
            emits: ['update:modelValue'],
            template: `<input type="checkbox" :disabled="disabled" :checked="modelValue" @change="$emit('update:modelValue', $event.target.checked)" />`,
          },
        },
      },
    })
    await flushPromises()
    const vm = wrapper.vm as any
    const sepay = () => wrapper.get<HTMLInputElement>('[data-testid="tool-sepay_lookup"]')

    // A customer agent sees SePay in "Tài chính nội bộ" but cannot tick it.
    expect(wrapper.find('[data-testid="tool-group-internal_finance"]').exists()).toBe(true)
    expect(sepay().element.disabled).toBe(true)
    vm.draft.audience = 'staff'
    await flushPromises()
    expect(sepay().element.disabled).toBe(false)
    expect(sepay().element.checked).toBe(false)
    await sepay().setValue(true)
    expect(vm.selectedTools).toEqual(['sepay_lookup'])
    expect(vm.groupSelectedCount('internal_finance')).toBe(1)
    vm.draft.runtime = 'native'
    await flushPromises()
    expect(sepay().element.disabled).toBe(false)
    expect(sepay().element.checked).toBe(true)

    vm.draft.name = 'Bot nội bộ'
    vm.draft.key = 'bot-noi-bo'
    vm.draft.provider = '9router'
    vm.draft.model = 'cx/gpt-5'
    vm.draft.system_prompt = 'Trả lời ngắn.'
    vm.draft.options.max_tool_calls = 3
    mocks.post.mockResolvedValue({ data: { id: 'staff-native', name: 'Bot nội bộ' } })
    await vm.save()
    expect(mocks.post.mock.calls[0][1].options).toEqual({ sepay_lookup: true, max_tool_calls: 3 })

    vm.draft.audience = 'all'
    await flushPromises()
    expect(sepay().element.disabled).toBe(true)
    expect(sepay().element.checked).toBe(false)
    await vm.save()
    expect(mocks.post.mock.calls[1][1].options).toEqual({ max_tool_calls: 3 })
    wrapper.unmount()
  })

  it('lets a staff agent on the native runtime hand sub-tasks to agents that take tasks', async () => {
    const teammates = [
      { ...debtAgent, id: 'mate', name: 'Kế toán', runtime: 'native', audience: 'staff', is_active: true },
      { ...debtAgent, id: 'shop', name: 'CSKH', runtime: 'native', audience: 'customer', is_active: true },
      { ...debtAgent, id: 'off', name: 'Đã tắt', runtime: 'native', audience: 'staff', is_active: false },
    ] as Agent[]
    const wrapper = shallowMount(AgentEditorDialog, {
      props: { ...base, runtimes: ['langflow', 'native'], modelValue: true, agentId: '', teammates },
      ...stubs,
    })
    await flushPromises()
    const vm = wrapper.vm as any
    const state = (wrapper.vm as any).$.setupState
    // A customer agent never takes given tasks.
    expect(state.runsTasks).toBe(false)
    expect(wrapper.find('[data-testid="agent-delegates"]').exists()).toBe(false)
    vm.draft.audience = 'staff'
    vm.draft.runtime = 'native'
    await flushPromises()
    expect(state.runsTasks).toBe(true)
    expect(state.delegateItems.map((x: any) => x.value)).toEqual(['mate'])
    state.delegates = ['mate']
    vm.draft.name = 'Trưởng nhóm'
    vm.draft.key = 'truong-nhom'
    vm.draft.provider = 'openai'
    vm.draft.model = 'gpt-5-mini'
    vm.draft.system_prompt = 'Điều phối.'
    mocks.post.mockResolvedValue({ data: { id: 'lead', name: 'Trưởng nhóm' } })
    await vm.save()
    expect(mocks.post.mock.calls.at(-1)?.[1].options).toEqual({ delegates: ['mate'] })
    // Back on Langflow the agent cannot take tasks: delegates are dropped.
    vm.draft.runtime = 'langflow'
    await flushPromises()
    await vm.save()
    expect(mocks.post.mock.calls.at(-1)?.[1].options).toEqual({})
  })

  it('offers the document tags and saves them in their stored form', async () => {
    const wrapper = shallowMount(AgentEditorDialog, {
      props: { ...base, modelValue: true, agentId: 'a3', knowledgeTags: [{ tag: 'công nợ', documents: 3 }] },
      ...stubs,
    })
    await flushPromises()
    const vm = wrapper.vm as any
    expect(wrapper.get('[data-testid="agent-tags"]').attributes('hint')).toBe('ag_field_tags_hint_live')
    vm.draft.knowledge_tags = ['Công Nợ', 'công nợ', ' Bảo hành ']
    mocks.put.mockResolvedValue({ data: { ...debtAgent } })
    await vm.save()
    expect(mocks.put.mock.calls[0][1].knowledge_tags).toEqual(['bảo hành', 'công nợ'])
  })

  it('refuses bad keys and flow ids before calling the API', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: '' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.draft.name = 'X'
    vm.draft.key = 'Bad Key'
    vm.draft.langflow_flow_id = 'a/b'
    await vm.save()
    expect(mocks.post).not.toHaveBeenCalled()
    expect(Object.keys(vm.errors).sort()).toEqual(['key', 'langflow_flow_id'])
  })

  it('compares a revision with the draft and puts it back in the draft', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3', userNames: { u1: 'Lan' } }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.tab = 'revisions'
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/ai-agents/a3/revisions')
    // The previous version is selected, not the one in use.
    expect(vm.selectedRevision.id).toBe('r1')
    expect(wrapper.text()).toContain('Lan')
    // Saved before versions kept the whole setup: the page says so.
    expect(wrapper.find('[data-testid="revision-partial"]').exists()).toBe(true)
    vm.restoreRevision(vm.selectedRevision)
    expect(vm.draft.system_prompt).toBe('Bản cũ')
    expect(vm.draft.name).toBe('Bot nợ')
    expect(vm.tab).toBe('config')
    expect(vm.dirty).toBe(true)
    expect(mocks.put).not.toHaveBeenCalled()
  })

  it('puts a whole version back in the draft', async () => {
    mocks.get.mockImplementation(routeGet({
      '/tenants/tenant-1/ai-agents/a3/revisions': { revisions: [
        { id: 'r9', agent_id: 'a3', name: 'Bot nợ', description: '', system_prompt: 'Bản cũ', edited_by: '', created_at: '2026-12-20T03:00:00Z',
          complete: true, audience: 'staff', runtime: 'native', langflow_flow_id: '', provider: 'openai', model: 'm-1', tools: ['lookup_debt', 'retired_tool'],
          knowledge_tags: ['no'], options: { playbooks: { 'nhac-no': { description: 'Nhắc nợ', content: 'Nhắc nhẹ.' } } } },
      ] },
    }))
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.tab = 'revisions'
    await flushPromises()
    expect(wrapper.find('[data-testid="revision-partial"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="revision-other-fields"]').text()).toContain('ag_revision_field_playbooks')
    vm.restoreRevision(vm.selectedRevision)
    expect(vm.draft).toMatchObject({ audience: 'staff', runtime: 'native', model: 'm-1', knowledge_tags: ['no'], is_active: true })
    expect(vm.draft.options.playbooks['nhac-no'].content).toBe('Nhắc nhẹ.')
    expect(vm.draft.tools).not.toContain('retired_tool')
    expect(mocks.put).not.toHaveBeenCalled()
    // Without the tool catalog every tool would look retired.
    await wrapper.setProps({ catalog: [] })
    vm.tab = 'revisions'
    await flushPromises()
    expect(wrapper.find('[data-testid="revision-restore"]').attributes('disabled')).toBe('true')
  })

  it('drops the versions of an agent that is no longer open', async () => {
    let answer: (value: unknown) => void = () => {}
    const route = routeGet({ '/tenants/tenant-1/ai-agents/a1/revisions': { revisions: [] } })
    mocks.get.mockImplementation((url: string) => url.endsWith('/a3/revisions') ? new Promise(resolve => { answer = resolve }) : route(url))
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.tab = 'revisions'
    await flushPromises()
    await wrapper.setProps({ agentId: 'a1' })
    await flushPromises()
    answer({ data: { revisions: [{ id: 'r9', agent_id: 'a3', name: 'Bot nợ', description: '', system_prompt: 'Của a3', edited_by: '', created_at: '2026-12-20T03:00:00Z' }] } })
    await flushPromises()
    expect(vm.revisions).toEqual([])
    expect(vm.selectedRevision).toBeNull()
  })

  describe('browser access', () => {
    const grantURL = '/tenants/tenant-1/browser-tasks/agents/a3'
    const openEditor = async () => {
      mocks.get.mockImplementation(routeGet({
        [grantURL]: { version: 'v1', runtime: 'langflow', enabled: false, entries: [], tools: [], flow_id: '', sites: [], tenant_enabled: true, open_sites: true },
      }))
      const wrapper = shallowMount(AgentEditorDialog, {
        props: { ...base, modelValue: true, agentId: 'a3' },
        global: { ...stubs.global, stubs: { BrowserAgentSettings: false } },
      })
      await flushPromises()
      return { wrapper, vm: wrapper.vm as any, access: wrapper.getComponent(BrowserAgentSettings).vm as any }
    }

    it('keeps the edits across tabs and protects closing', async () => {
      const { wrapper, vm, access } = await openEditor()
      access.grant.tools = ['browser_click']
      vm.tab = 'revisions'
      await flushPromises()
      vm.tab = 'config'
      await flushPromises()
      expect(wrapper.getComponent(BrowserAgentSettings).vm.grant.tools).toEqual(['browser_click'])
      vm.requestClose()
      expect(vm.confirmDiscard).toBe(true)
      expect(wrapper.emitted('update:modelValue')).toBeUndefined()
      wrapper.unmount()
    })

    it('is saved by the Save button of the agent, without a new version of an unchanged agent', async () => {
      const { wrapper, vm, access } = await openEditor()
      mocks.put.mockResolvedValue({ data: { version: 'v2' } })
      access.grant.tools = ['browser_click']
      await vm.save()
      expect(mocks.put).toHaveBeenCalledExactlyOnceWith(grantURL, expect.objectContaining({ version: 'v1', tools: ['browser_click'] }))
      expect(wrapper.emitted('grant-saved')).toHaveLength(1)
      expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
      wrapper.unmount()
    })

    it('saves the agent first and stays open when only the access fails', async () => {
      const { wrapper, vm, access } = await openEditor()
      mocks.put.mockImplementation(async (url: string) => {
        if (url === grantURL) throw { response: { status: 500, data: { message: 'Không lưu được.' } } }
        return { data: { id: 'a3', name: 'Bot nợ' } }
      })
      vm.draft.system_prompt = 'sửa'
      access.grant.tools = ['browser_click']
      await vm.save()
      expect(mocks.put.mock.calls.map(call => call[0])).toEqual(['/tenants/tenant-1/ai-agents/a3', grantURL])
      expect(wrapper.emitted('saved')).toHaveLength(1)
      expect(wrapper.emitted('update:modelValue')).toBeUndefined()
      expect(wrapper.emitted('notify')?.at(-1)?.[1]).toBe('error')
      expect(vm.dirty).toBe(false)
      expect(access.grantDirty).toBe(true)
      wrapper.unmount()
    })

    it('checks the access before it saves anything', async () => {
      const { wrapper, vm, access } = await openEditor()
      vm.draft.system_prompt = 'sửa'
      access.grant.enabled = true
      await vm.save()
      expect(access.errors.flow_id).toBeTruthy()
      expect(vm.panelsModel).toContain('browser_mcp')
      expect(mocks.put).not.toHaveBeenCalled()
      wrapper.unmount()
    })

    it('can be closed while a connection test runs, but not saved', async () => {
      const { wrapper, vm, access } = await openEditor()
      access.testing = true
      vm.draft.system_prompt = 'sửa'
      await vm.save()
      expect(mocks.put).not.toHaveBeenCalled()
      vm.requestClose()
      expect(vm.confirmDiscard).toBe(true)
      wrapper.unmount()
    })

    it('asks before a new runtime drops the edited access', async () => {
      const { wrapper, vm, access } = await openEditor()
      mocks.put.mockResolvedValue({ data: { id: 'a3', name: 'Bot nợ' } })
      access.grant.tools = ['browser_click']
      vm.draft.runtime = 'native'
      await flushPromises()
      expect(access.runtimeChanged).toBe(true)
      await vm.save()
      expect(vm.confirmDiscard).toBe(true)
      expect(mocks.put).not.toHaveBeenCalled()
      await wrapper.get('[data-testid="agent-discard"]').trigger('click')
      await flushPromises()
      expect(mocks.put).toHaveBeenCalledExactlyOnceWith('/tenants/tenant-1/ai-agents/a3', expect.anything())
      wrapper.unmount()
    })
  })

  it('asks before discarding unsaved edits', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3' }, ...stubs })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.requestClose()
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([false])
    vm.draft.system_prompt = 'sửa'
    vm.requestClose()
    expect(vm.confirmDiscard).toBe(true)
    expect(wrapper.emitted('update:modelValue')).toHaveLength(1)
  })

  it('cannot delete an agent that is in a team', async () => {
    const wrapper = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3', teamNames: ['Công nợ'] }, ...stubs })
    await flushPromises()
    // The delete button sits in the tooltip activator; the tooltip is live
    // only while the agent is in a team.
    expect(wrapper.get('v-tooltip').attributes('disabled')).toBe('false')
    const free = shallowMount(AgentEditorDialog, { props: { ...base, modelValue: true, agentId: 'a3' }, ...stubs })
    await flushPromises()
    expect(free.get('v-tooltip').attributes('disabled')).toBe('true')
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
    expect(vm.langflow.systemPromptCrmAnalysis).toBe('new crm')
  })
})
