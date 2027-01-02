// @vitest-environment happy-dom
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import AIProviderNotice from '../components/AIProviderNotice.vue'
import AIProviderStatusCard from '../components/AIProviderStatusCard.vue'
import i18n from '../i18n'
import { useAIStatusStore } from '../stores/aiStatus'

const mocks = vi.hoisted(() => ({ get: vi.fn(), canView: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({ canView: mocks.canView }) }))
enableAutoUnmount(afterEach)

const failing = {
  provider: 'openai', model: 'gpt-5.4', failures: 41, kind: 'quota', code: 'HTTP 429 billing_not_active', task_label: 'Agent trả lời',
  failing_since: '2027-01-01T13:03:00Z', last_error_at: '2027-01-02T11:16:00Z', last_ok_at: null, failing: true, needs_person: true,
}
const answer = (openai = true) => ({ data: { providers: [
  { provider: 'claude', state: 'no_key', models: [] },
  { provider: 'gemini', state: 'ok', models: [{ ...failing, provider: 'gemini', model: 'gemini-3', kind: '', failures: 0, failing: false, last_ok_at: '2027-01-02T11:16:00Z' }] },
  ...(openai ? [{ provider: 'openai', state: 'error', models: [failing] }] : []),
] } })

const slot = { template: '<div><slot /></div>' }
const global = { plugins: [i18n], stubs: {
  VCard: slot, VChip: slot, VAlert: slot, VIcon: true, VBadge: { props: ['content'], template: '<span><b>{{ content }}</b><slot /></span>' },
  VBtn: { props: ['to'], template: '<button :data-to="JSON.stringify(to)"><slot /></button>' },
} }

beforeEach(() => {
  setActivePinia(createPinia())
  mocks.get.mockReset().mockResolvedValue(answer())
  mocks.canView.mockReset().mockReturnValue(true)
})

it('says which provider fails, why, and what to do', async () => {
  const card = mount(AIProviderStatusCard, { props: { tenantId: 't1' }, global })
  await flushPromises()
  const text = card.get('[data-testid=ai-status-openai]').text()
  for (const words of ['OpenAI', 'Đang lỗi', 'gpt-5.4', 'chưa kích hoạt thanh toán', 'trang thanh toán của OpenAI', '41 lần lỗi', 'Agent trả lời', 'billing_not_active']) expect(text).toContain(words)
  expect(card.get('[data-testid=ai-status-gemini]').text()).toContain('Chạy tốt')
  expect(card.find('[data-testid=ai-status-claude]').exists()).toBe(false)
  expect(card.text()).not.toContain('ais_')
})

it.each([false, true])('warns on every page with the way to the settings, phone=%s', async (bell) => {
  await useAIStatusStore().refresh('t1')
  const notice = mount(AIProviderNotice, { props: { tenantId: 't1', bell }, global })
  const way = notice.get(bell ? '[data-testid=ai-status-bell]' : '[data-testid=ai-status-notice] button')
  expect(JSON.parse(way.attributes('data-to')!)).toEqual({ path: '/t1/settings', query: { tab: 'ai' } })
  if (!bell) expect(notice.text()).toContain('OpenAI đang lỗi: hết hạn mức')
  mocks.get.mockResolvedValue(answer(false))
  await useAIStatusStore().refresh('t1')
  await flushPromises()
  expect(notice.text()).toBe('')
})

it('asks nothing for people without the AI configuration permission', async () => {
  const store = useAIStatusStore()
  await store.refresh('t1')
  mocks.get.mockClear()
  mocks.canView.mockReturnValue(false)
  setActivePinia(createPinia())
  await useAIStatusStore().refresh('t1')
  expect(mocks.get).not.toHaveBeenCalled()
  expect(useAIStatusStore().failing).toEqual([])
})

it('keeps what it knew when a poll fails, and shows nothing of another company', async () => {
  const store = useAIStatusStore()
  await store.refresh('t1')
  mocks.get.mockRejectedValue(new Error('offline'))
  await store.refresh('t1')
  expect(store.failing).toHaveLength(1)
  await store.refresh('t2')
  expect(store.failing).toEqual([])
})
