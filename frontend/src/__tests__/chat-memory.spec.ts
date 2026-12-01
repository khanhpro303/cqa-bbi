// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import ChatMemory from '../views/ChatMemory.vue'
import { customerCodes, highestSeverity, issueTypeLabelKey, parseIssues } from '../components/chat-memory/labels'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  delete: vi.fn(),
  push: vi.fn(),
  role: 'member',
  query: {} as Record<string, string>,
  perms: { cases: true, messages: true } as Record<string, boolean>,
}))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({
    tenantPerms: { role: mocks.role, permissions: {} },
    canView: (resource: string) => mocks.role === 'owner' || mocks.role === 'admin' || !!mocks.perms[resource],
  }),
}))
const routeParams = reactive({ tenantId: 'tenant-1' })
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: routeParams, query: mocks.query }),
  useRouter: () => ({ push: mocks.push }),
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('ChatMemory page', () => {
  beforeEach(() => {
    routeParams.tenantId = 'tenant-1'
    mocks.role = 'member'
    mocks.query = {}
    mocks.perms = { cases: true, messages: true }
    mocks.push.mockReset()
    mocks.get.mockReset().mockImplementation(async (url: string) => {
      if (url.endsWith('/profiles')) {
        return { data: { data: [{ id: 'p1', subject_type: 'user', subject_id: 'u1', customer_name: 'Anh Bình', profile: '{"address_form":"anh","interests":["E-24","FF818"],"custom":"x"}', card: 'Xưng anh', sessions_count: 2 }], total: 1 } }
      }
      return { data: { data: [], total: 0 } }
    })
  })

  it('opens on the complaints tab', async () => {
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect((wrapper.vm as any).tab).toBe('cases')
    expect(mocks.get).not.toHaveBeenCalledWith('/tenants/tenant-1/chat-memory/profiles', expect.anything())
  })

  it('opens on profiles for a member who cannot see complaint cases', async () => {
    mocks.perms = { cases: false, messages: true }
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect((wrapper.vm as any).tab).toBe('profiles')
    expect(wrapper.find('[data-testid="tab-cases"]').exists()).toBe(false)
  })

  it('loads profiles and renders the profile fields with labels', async () => {
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    ;(wrapper.vm as any).tab = 'profiles'
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/chat-memory/profiles', expect.anything())
    const vm = wrapper.vm as any
    expect(vm.profiles).toHaveLength(1)
    const rows = vm.profileRows(vm.profiles[0].profile)
    expect(rows.map((r: any) => r.label)).toEqual(['cm_profile_address_form', 'cm_profile_interests', 'custom'])
    expect(rows[1].value).toBe('E-24, FF818')
  })

  it('filters sessions by high-severity issues', async () => {
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.issueFilter = 'high'
    await vm.loadSessions(1)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/chat-memory/sessions', { params: expect.objectContaining({ issues: 'high', page: 1 }) })
  })

  it('searches sessions by group name or customer code', async () => {
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    const vm = wrapper.vm as any
    vm.sessionQuery = 'S062'
    await vm.loadSessions(1)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/chat-memory/sessions', {
      params: expect.objectContaining({ q: 'S062', page: 1 }),
    })
  })

  it('labels each row with its channel and filters by channel', async () => {
    mocks.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/sessions')) {
        return { data: { data: [{ id: 's1', channel_id: 'pz-1', subject_type: 'user', subject_id: 'u1', status: 'summarized', issues: '[]', channel_name: 'Zalo Lan', channel_kind: 'internbot' }], total: 1,
          channels: [{ id: 'oa-1', name: 'BBI OA', kind: 'zalo_oa' }, { id: 'pz-1', name: 'Zalo Lan', kind: 'internbot' }] } }
      }
      return { data: { data: [], total: 0 } }
    })
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.loadSessions(1)
    expect(vm.channelOptions.map((o: any) => o.title)).toEqual(['all', 'BBI OA · cm_kind_zalo_oa', 'Zalo Lan · cm_kind_internbot'])
    vm.sessionChannel = 'pz-1'
    await vm.loadSessions(1)
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/chat-memory/sessions', { params: expect.objectContaining({ channel_id: 'pz-1' }) })
    await vm.openProfile({ id: 'p1', channel_id: 'pz-1', subject_type: 'user', subject_id: 'u1' })
    expect(mocks.get).toHaveBeenLastCalledWith('/tenants/tenant-1/chat-memory/sessions', { params: expect.objectContaining({ channel_id: 'pz-1', subject_id: 'u1' }) })
  })

  it.each([
    ['profileChannel', 'loadProfiles', 'profiles'],
    ['sessionChannel', 'loadSessions', 'sessions'],
  ])('keeps the latest result when changing %s', async (filter, load, rows) => {
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    const vm = wrapper.vm as any
    type Response = { data: { data: { id: string }[]; total: number } }
    let resolveOlder!: (response: Response) => void
    const older = new Promise<Response>(resolve => {
      resolveOlder = resolve
    })
    mocks.get.mockReturnValueOnce(older)
    mocks.get.mockResolvedValueOnce({ data: { data: [{ id: 'latest' }], total: 1 } })

    vm[filter] = 'oa-1'
    const first = vm[load](1)
    vm[filter] = 'pz-1'
    await vm[load](1)
    resolveOlder({ data: { data: [{ id: 'stale' }], total: 1 } })
    await first

    expect(vm[rows].map((row: { id: string }) => row.id)).toEqual(['latest'])
  })

  it('opens the source conversation in Messages', async () => {
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    ;(wrapper.vm as any).openConversation({ conversation_id: 'conv-1', channel_id: 'personal-1' })
    expect(mocks.push).toHaveBeenCalledWith({
      name: 'messages', params: { tenantId: 'tenant-1' },
      query: { conv: 'conv-1', channel_id: 'personal-1', tab: 'messages' },
    })
  })

  it('shows the recommendation insights tab only for owner/admin and opens it via query or profile link', async () => {
    const memberWrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(memberWrapper.find('[data-testid="tab-recommendations"]').exists()).toBe(false)

    mocks.role = 'owner'
    mocks.query = { tab: 'recommendations' }
    const ownerWrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    await flushPromises()
    expect(ownerWrapper.find('[data-testid="tab-recommendations"]').exists()).toBe(true)
    expect((ownerWrapper.vm as any).tab).toBe('recommendations')

    ;(ownerWrapper.vm as any).tab = 'profiles'
    ;(ownerWrapper.vm as any).openCustomerRecommendations({ customer_code: 'S096', customer_name: 'Trần Minh Sáng' })
    await flushPromises()
    expect((ownerWrapper.vm as any).tab).toBe('recommendations')
  })
  it('clears the active recommendation customer when switching companies', async () => {
    mocks.role = 'owner'
    mocks.query = { tab: 'recommendations' }
    const wrapper = shallowMount(ChatMemory, { global: { mocks: { $t: (k: string) => k }, renderStubDefaultSlot: true } })
    ;(wrapper.vm as any).openCustomerRecommendations({ customer_code: 'S096', customer_name: 'Trần Minh Sáng' })
    await flushPromises()
    const firstPanel = wrapper.findComponent({ name: 'RecommendationInsightsPanel' })
    expect(firstPanel.props('customerRequest')).toMatchObject({ code: 'S096' })
    const oldPanel = firstPanel.vm

    routeParams.tenantId = 'tenant-2'
    await flushPromises()
    const nextPanel = wrapper.findComponent({ name: 'RecommendationInsightsPanel' })
    expect(nextPanel.vm).not.toBe(oldPanel)
    expect(nextPanel.props('tenantId')).toBe('tenant-2')
    expect(nextPanel.props('customerRequest')).toBeNull()
    wrapper.unmount()
  })
})

describe('chat memory labels', () => {
  it('parses issues and picks the highest severity', () => {
    const issues = parseIssues('[{"type":"delivery","severity":"medium","detail":"a"},{"type":"x","severity":"high","detail":"b"},{"bad":1}]')
    expect(issues).toHaveLength(2)
    expect(highestSeverity(issues)).toBe('high')
    expect(issueTypeLabelKey('delivery')).toBe('cm_issue_type_delivery')
    expect(issueTypeLabelKey('x')).toBe('cm_issue_type_other')
    expect(parseIssues('not json')).toEqual([])
  })

  it('shows every shared customer code and keeps single-code compatibility', () => {
    expect(customerCodes({ customer_code: '', customer_codes: ['S062', 'S063', 'S062'] })).toEqual(['S062', 'S063'])
    expect(customerCodes({ customer_code: 'S084' })).toEqual(['S084'])
  })
})
