// @vitest-environment happy-dom
import { resolve } from 'node:path'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import AgentMemoryList from '../components/agent-memory/AgentMemoryList.vue'
import AgentGuardDecisions from '../components/agent-memory/AgentGuardDecisions.vue'
import { memoryErrorKey } from '../components/agent-memory/api'
import vi_ from '../i18n/agent-memory-vi'
import en from '../i18n/agent-memory-en'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key,
    te: (key: string) => key.startsWith('amem_guard_kind_campaign'),
  }),
}))

const global = { mocks: { $t: (key: string, params?: Record<string, unknown>) => params ? `${key}:${JSON.stringify(params)}` : key }, renderStubDefaultSlot: true }

const memory = (over: Record<string, unknown> = {}) => ({
  id: 'aaaaaaaa-1111', short_id: 'aaaaaaaa', scope: 'personal', content: 'Chị Thuần không thích bị đòi nợ lúc 09:00',
  source_text: 'Em ơi, nhớ giúp anh là chị Thuần S084 không thích đòi nợ vào lúc 09:00 sáng nha em',
  customer_codes: ['S084'], topics: ['cong-no'], guards_actions: true, origin: 'ai', channel: 'zalo',
  author_name: 'Nam', owner_name: 'Nam', mine: true, can_edit: true, created_at: '2026-12-18T02:00:00Z', updated_at: '2026-12-18T02:00:00Z',
  ...over,
})

describe('AgentMemoryList', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    mocks.post.mockReset()
    mocks.put.mockReset()
    mocks.delete.mockReset()
  })

  it('marks what the AI wrote itself like a bookmark, and not what a person wrote', async () => {
    mocks.get.mockResolvedValue({ data: { data: [memory(), memory({ id: 'bbbbbbbb-2', short_id: 'bbbbbbbb', origin: 'manual', scope: 'company', mine: false, guards_actions: false })], total: 2, manager: true } })
    const wrapper = shallowMount(AgentMemoryList, { props: { tenantId: 't1' }, global })
    await flushPromises()
    const ai = wrapper.find('[data-testid="agent-memory-aaaaaaaa"]')
    const manual = wrapper.find('[data-testid="agent-memory-bbbbbbbb"]')
    expect(ai.classes()).toContain('amem-item--ai')
    expect(ai.find('.amem-bookmark').exists()).toBe(true)
    expect(ai.find('[data-testid="agent-memory-ai"]').exists()).toBe(true)
    expect(ai.find('.amem-source').text()).toContain('nhớ giúp anh')
    expect(manual.classes()).not.toContain('amem-item--ai')
    expect(manual.find('.amem-bookmark').exists()).toBe(false)
    expect(manual.text()).toContain('amem_scope_company')
    // A manager may list every staff member's memories.
    expect(wrapper.find('[data-testid="agent-memory-all"]').exists()).toBe(true)
  })

  it('lets a manager archive, but not rewrite, someone else\'s personal memory', async () => {
    mocks.get.mockResolvedValue({ data: { data: [memory({ mine: false, can_edit: false, can_archive: true })], total: 1, manager: true } })
    const wrapper = shallowMount(AgentMemoryList, { props: { tenantId: 't1' }, global })
    await flushPromises()
    expect(wrapper.find('[data-testid="agent-memory-edit-aaaaaaaa"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="agent-memory-archive-aaaaaaaa"]').exists()).toBe(true)
  })

  it('lists the memories of any of a profile\'s customer codes', async () => {
    mocks.get.mockResolvedValue({ data: { data: [], total: 0, manager: false } })
    const wrapper = shallowMount(AgentMemoryList, { props: { tenantId: 't1', customerCodes: ['S084', 'S085'], compact: true, limit: 20 }, global })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/agent-memories', {
      params: { customer_code: ['S084', 'S085'], limit: 20 }, paramsSerializer: { indexes: null },
    })
    expect(wrapper.find('[data-testid="agent-memory-empty"]').text()).toBe('amem_empty_customer')
    expect(wrapper.find('[data-testid="agent-memory-all"]').exists()).toBe(false)
  })

  it('prefills a new memory with the topic, saves it and reloads', async () => {
    mocks.get.mockImplementation((url: string) => Promise.resolve({
      data: url.endsWith('/topics') ? { data: [{ key: 'cong-no', description: 'Công nợ' }] } : { data: [], total: 0, manager: false },
    }))
    mocks.post.mockResolvedValue({ data: { data: memory({ origin: 'manual' }), existing: false } })
    const wrapper = shallowMount(AgentMemoryList, { props: { tenantId: 't1', topic: 'cong-no', compact: true }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.openEditor()
    expect(vm.editor.form).toMatchObject({ topics: ['cong-no'], scope: 'personal', customer_codes: [] })
    expect(vm.normalizeCodes([' s084 ', 'S084', '', 'S084 - Chợ Bảo Hộ', 's062_1 - Tài Đạt'])).toEqual(['S084', 'S062_1'])
    vm.editor.form.content = '  Không nhắc nợ trước 10 giờ  '
    await vm.save()
    expect(mocks.post).toHaveBeenCalledWith('/tenants/t1/agent-memories', {
      content: 'Không nhắc nợ trước 10 giờ', customer_codes: [], topics: ['cong-no'], scope: 'personal', guards_actions: false,
    })
    expect(vm.editor.open).toBe(false)
    expect(mocks.get.mock.calls.filter(([url]) => url === '/tenants/t1/agent-memories')).toHaveLength(2)
  })

  it('says at once when a saved memory will not hold automatic messages', async () => {
    mocks.get.mockResolvedValue({ data: { data: [], total: 0, manager: false } })
    mocks.post.mockResolvedValue({ data: { data: memory(), ignored_codes: ['chị Thuần'], guard_gap: true, guard_gap_codes: ['S085'] } })
    const wrapper = shallowMount(AgentMemoryList, { props: { tenantId: 't1' }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.openEditor()
    vm.editor.form.content = 'Không nhắc nợ trước 9h'
    await vm.save()
    expect(vm.snack).toMatchObject({ color: 'warning', show: true })
    expect(vm.snack.text).toContain('amem_ignored_codes:{"codes":"chị Thuần"}')
    expect(vm.snack.text).toContain('amem_guard_gap_codes:{"codes":"S085"}')
  })

  it('shows why a save was refused', async () => {
    mocks.get.mockResolvedValue({ data: { data: [], total: 0, manager: false } })
    mocks.post.mockRejectedValue({ response: { data: { error: 'company_scope_requires_admin' } } })
    const wrapper = shallowMount(AgentMemoryList, { props: { tenantId: 't1' }, global })
    await flushPromises()
    const vm = wrapper.vm as any
    await vm.openEditor()
    vm.editor.form.content = 'Toàn công ty nghỉ Tết từ 25/1'
    vm.editor.form.scope = 'company'
    await vm.save()
    expect(vm.editor.error).toBe('amem_err_company_scope_requires_admin')
    expect(memoryErrorKey(new Error('network'))).toBe('amem_err_generic')
  })
})

describe('AgentGuardDecisions', () => {
  it('lists held jobs with the reason and the memories behind them', async () => {
    mocks.get.mockReset().mockResolvedValue({ data: { data: [{
      id: 'd1', kind: 'campaign_debt', label: 'Nhắc nợ sáng', customer_codes: ['S084'], decision: 'hold',
      reason: 'Chị Thuần không muốn bị nhắc nợ lúc 9h', advice: 'Gửi sau 10:00', memory_ids: ['aaaaaaaa-1111'], notified: true, created_at: '2026-12-18T02:00:00Z',
    }] } })
    const wrapper = shallowMount(AgentGuardDecisions, { props: { tenantId: 't1' }, global })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/agent-guard-decisions', { params: { decision: 'hold' } })
    const row = wrapper.find('[data-testid="agent-guard-d1"]')
    expect(row.classes()).toContain('guard-item--hold')
    expect(row.text()).toContain('amem_guard_kind_campaign_debt')
    expect(row.text()).toContain('Gửi sau 10:00')
    expect(row.text()).toContain('aaaaaaaa')
  })
})

describe('agent memory strings', () => {
  // The warning on Zalo names an automatic message as the page does. After
  // changing one: npx vitest run src/__tests__/agent-memory.spec.ts -u
  it('names the automatic messages for the warning too', async () => {
    const names = Object.fromEntries(Object.entries(vi_).filter(([key]) => key.startsWith('amem_guard_kind_')).sort(([a], [b]) => (a < b ? -1 : 1)))
    await expect(`${JSON.stringify(names, null, 2)}\n`).toMatchFileSnapshot(resolve(__dirname, '../../../backend/engine/action_guard_words.json'))
  })

  it('has every key in both languages', () => {
    expect(Object.keys(en).sort()).toEqual(Object.keys(vi_).sort())
  })
})
