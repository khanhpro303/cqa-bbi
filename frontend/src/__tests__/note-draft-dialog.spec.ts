// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { inject } from 'vue'
import NoteDraftDialog from '../components/app-chat/NoteDraftDialog.vue'
import { CHAT_HERE } from '../stores/appChat'
import { useAuthStore } from '../stores/auth'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), defaults: { headers: { common: {} } } }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, values?: Record<string, string>) => values ? `${key} ${Object.values(values).join(' ')}` : key, te: (key: string) => key === 'apc_err_ai_agents_off' }),
}))
vi.mock('vuetify', () => ({ useDisplay: () => ({ smAndDown: { value: true } }) }))

let card: any
const slot = { template: '<div><slot /></div>' }
const stubs = {
  VDialog: slot, VCard: slot, VCardTitle: slot, VCardText: slot, VCardActions: slot, VAlert: slot, VSpacer: true, VProgressCircular: true,
  VBtn: { template: '<button><slot /></button>' },
  ChatAction: {
    name: 'ChatAction', props: ['action'], template: '<i class="card">{{ action.status }}</i>',
    setup() { card = inject(CHAT_HERE as never) },
  },
}
const pending = { id: 'd1', tool: 'second_brain_draft', status: 'pending', expires_at: new Date(Date.now() + 60_000).toISOString(), card: { subject: 'a.md' } }
const fails = (status: number, data = {}) => Promise.reject({ response: { status, data } })

async function open() {
  const wrapper = mount(NoteDraftDialog, { props: { tenantId: 'c1', draftId: 'd1' }, global: { stubs, mocks: { $t: (key: string) => key } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  setActivePinia(createPinia())
  useAuthStore().user = { id: 'u1', email: 'lan@example.test', name: 'Lan' } as never
  api.get.mockReset().mockResolvedValue({ data: { action: pending } })
  api.post.mockReset()
})

describe('a note that was drafted on Zalo', () => {
  it('is read, saved with a press, and says to go back', async () => {
    const wrapper = await open()
    expect(api.get).toHaveBeenCalledWith('/tenants/c1/second-brain/drafts/d1')
    expect(wrapper.text()).toContain('apc_note_ask')
    api.post.mockResolvedValue({ data: { action: { ...pending, status: 'done' } } })
    expect(await card.confirm('d1')).toBe('')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/tenants/c1/second-brain/drafts/d1/confirm')
    expect(wrapper.find('.card').text()).toBe('done')
    expect(wrapper.text()).toContain('apc_note_back')
    await wrapper.find('[data-testid=note-draft-close]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('asks the server again when a press got no answer', async () => {
    const wrapper = await open()
    api.post.mockRejectedValue(new Error('network'))
    api.get.mockResolvedValue({ data: { action: { ...pending, status: 'done' } } })
    expect(await card.confirm('d1')).toBe('try_again')
    await flushPromises()
    expect(wrapper.find('.card').text()).toBe('done')
  })

  it.each([
    [404, { error: 'note_draft_not_found' }, 'apc_note_not_found lan@example.test'],
    [403, { error: 'permission_denied' }, 'apc_note_not_found lan@example.test'],
    [409, { error: 'ai_agents_off' }, 'apc_err_ai_agents_off'],
    [409, { error: 'rights_changed', message: 'Thẻ quyền đã đổi.' }, 'Thẻ quyền đã đổi.'],
    [500, {}, 'apc_note_failed'],
  ])('says why it does not open: %d %o', async (status, data, text) => {
    api.get.mockImplementation(() => fails(status, data))
    const wrapper = await open()
    expect(wrapper.find('[data-testid=note-draft-error]').text()).toBe(text)
    expect(wrapper.find('.card').exists()).toBe(false)
  })
})
