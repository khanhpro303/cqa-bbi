// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import CaseDialog from '../components/chat-memory/CaseDialog.vue'
import CasesPanel from '../components/chat-memory/CasesPanel.vue'
import InternalWorkBoardCard from '../components/chat-memory/InternalWorkBoardCard.vue'
import RelatedWorkLink from '../components/chat-memory/RelatedWorkLink.vue'
import { splitRelatedWork } from '../components/chat-memory/related-work'

const mocks = vi.hoisted(() => ({ get: vi.fn(), patch: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const other = { id: 'w2', work_ref: 'T277', status: 'open', title: 'Cập nhật trạng thái ký', detail: 'Gọi khách', assignee_name: 'BB', created_at: '2026-12-31T05:57:00Z' }
const decoy = { id: 'w3', work_ref: 'T999', status: 'open', title: 'Nhắc lại T277', created_at: '2026-12-31T05:57:00Z' }
const work = {
  id: 'w1', case_kind: 'internal_work', work_ref: 'T562', status: 'open', title: 'Kiểm tra file', assignee_name: '', assignee_id: '',
  detail: 'Có thể trùng với #T277: Cập nhật trạng thái ký.\nKiểm tra lại file.', evidence: '@Bbi Mia check lại file',
  severity: 'medium', type: 'other', customer_update: '', resolution: '', images: '[]', created_at: '2026-12-31T05:57:00Z',
}

// Draws the preview only while it is open, as the real menu does.
const menu = defineComponent({
  name: 'VMenu', props: ['modelValue', 'openOnHover'], emits: ['update:modelValue'],
  setup: (props, { slots }) => () => h('div', [slots.activator?.({ props: {} }), props.modelValue ? slots.default?.() : null]),
})
const pass = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.()) })
const button = defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) })
const stubs = { VMenu: menu, VCard: pass, VChip: pass, VBtn: button, VIcon: true, VProgressCircular: true }

function screen(hover: boolean) {
  vi.stubGlobal('matchMedia', () => ({ matches: hover, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
}
const mountLink = () => mount(RelatedWorkLink, { props: { tenantId: 't1', related: { ref: 'T277', title: '' } }, global: { stubs } })

describe('the work a new one may repeat', () => {
  beforeEach(() => {
    screen(true)
    mocks.get.mockReset().mockResolvedValue({ data: { data: [decoy, other] } })
  })

  it('reads the line the bot wrote and leaves other words alone', () => {
    expect(splitRelatedWork(work.detail)).toEqual({ related: { ref: 'T277', title: 'Cập nhật trạng thái ký' }, rest: 'Kiểm tra lại file.' })
    expect(splitRelatedWork('Có thể trùng với #8231461891e0.')).toEqual({ related: { ref: '8231461891e0', title: '' }, rest: '' })
    expect(splitRelatedWork('Đơn này có thể trùng với #T277')).toEqual({ related: null, rest: 'Đơn này có thể trùng với #T277' })
    expect(splitRelatedWork(undefined)).toEqual({ related: null, rest: '' })
  })

  it('previews the work with that exact code on hover and opens it when pressed', async () => {
    const wrapper = mountLink()
    expect(mocks.get).not.toHaveBeenCalled()
    wrapper.getComponent(menu).vm.$emit('update:modelValue', true)
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/t1/internal-work', { params: { q: 'T277', status: 'all', per_page: 20 } })
    expect(wrapper.get('[data-testid="related-work-peek"]').text()).toContain('Cập nhật trạng thái ký')
    await wrapper.get('[data-testid="related-work-link"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('open')).toEqual([[other]])
    expect(wrapper.find('[data-testid="related-work-peek"]').exists()).toBe(false)
  })

  it('shows the preview first on a touch screen', async () => {
    screen(false)
    const wrapper = mountLink()
    await wrapper.get('[data-testid="related-work-link"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('open')).toBeUndefined()
    await wrapper.get('[data-testid="related-work-open"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('open')).toEqual([[other]])
  })

  it.each([
    ['iw_related_missing', () => Promise.resolve({ data: { data: [decoy] } })],
    ['iw_related_failed', () => Promise.reject(new Error('offline'))],
  ])('says %s once when a hover and a press wait for the same answer', async (message, answer) => {
    mocks.get.mockImplementation(answer)
    const wrapper = mountLink()
    wrapper.getComponent(menu).vm.$emit('update:modelValue', true)
    await wrapper.get('[data-testid="related-work-link"]').trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('failed')).toEqual([[message]])
    expect(wrapper.emitted('open')).toBeUndefined()
    expect(wrapper.find('[data-testid="related-work-peek"]').exists()).toBe(false)
  })

  it('links from a board card without opening the card, and not from a complaint', async () => {
    const card = { item: work, lists: [], listId: 'l', listName: 'Mới', overdue: false, canMoveUp: false, canMoveDown: false }
    const wrapper = mount(InternalWorkBoardCard, { props: { ...card, tenantId: 't1' }, global: { stubs: { ...stubs, IdentityAvatar: true } } })
    expect(wrapper.get('.work-card-detail').text()).toBe('Kiểm tra lại file.')
    await wrapper.get('[data-testid="related-work-link"]').trigger('click')
    await flushPromises()
    expect(wrapper.emitted('open')).toBeUndefined()
    expect(wrapper.emitted('open-related')).toEqual([[other]])

    const complaint = mount(InternalWorkBoardCard, { props: card, global: { stubs: { ...stubs, IdentityAvatar: true } } })
    expect(complaint.find('[data-testid="related-work-link"]').exists()).toBe(false)
  })

  describe('in the dialog', () => {
    const mia = { tag: '@Bbi Mia', name: 'Mia Mỹ Anh', avatar_url: 'https://img.example/mia.jpg' }
    async function mountDialog() {
      mocks.get.mockImplementation(async (url: string) => url.endsWith('/internal-work/w1')
        ? { data: { case: work, events: [{ id: 'e1', kind: 'followup', actor: 'bot', text: '@Bbi Mia xong chưa', created_at: work.created_at }], mentions: { evidence: [mia], e1: [mia] } } }
        : { data: { data: [] } })
      const wrapper = shallowMount(CaseDialog, {
        props: { modelValue: true, tenantId: 't1', caseId: 'w1', caseKind: 'internal_work' },
        global: { mocks: { $t: (key: string) => key }, renderStubDefaultSlot: true, stubs: { MessageText: false, IdentityAvatar: false } },
      })
      await flushPromises()
      return wrapper
    }

    it('takes the line out of the words and shows tagged people as badges', async () => {
      const wrapper = await mountDialog()
      expect(wrapper.getComponent(RelatedWorkLink).props('related')).toEqual({ ref: 'T277', title: 'Cập nhật trạng thái ký' })
      expect(wrapper.get('.case-detail-body').text()).toBe('Kiểm tra lại file.')
      expect(wrapper.get('.case-quote-card .mention-badge').text()).toContain('Mia Mỹ Anh (Bbi Mia)')
      expect(wrapper.get('.case-event-text .mention-badge img').attributes('src')).toBe(mia.avatar_url)
    })

    it('keeps a note being typed instead of turning to the other work', async () => {
      const wrapper = await mountDialog()
      const vm = wrapper.vm as any
      vm.form.note = 'đang gõ'
      wrapper.getComponent(RelatedWorkLink).vm.$emit('open', other)
      expect(wrapper.emitted('open-related')).toBeUndefined()
      vm.form.note = ''
      wrapper.getComponent(RelatedWorkLink).vm.$emit('open', other)
      expect(wrapper.emitted('open-related')).toEqual([[other]])
    })

    it('turns the list\'s dialog to that work', async () => {
      const wrapper = shallowMount(CasesPanel, { props: { tenantId: 't1', caseKind: 'internal_work' }, global: { mocks: { $t: (key: string) => key } } })
      await flushPromises()
      wrapper.getComponent(CaseDialog).vm.$emit('open-related', other)
      await flushPromises()
      expect(wrapper.getComponent(CaseDialog).props()).toMatchObject({ modelValue: true, caseId: 'w2' })
    })
  })
})
