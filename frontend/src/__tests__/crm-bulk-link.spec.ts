// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import PersonalZaloBulkLinkDialog from '../components/crm/PersonalZaloBulkLinkDialog.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('../api', () => ({ default: api }))

const passthrough = { template: '<div><slot /></div>' }
const stubs = {
  VDialog: passthrough,
  VCard: { template: '<div v-bind="$attrs"><slot /></div>' },
  VCardTitle: passthrough,
  VCardSubtitle: passthrough,
  VCardText: passthrough,
  VCardActions: passthrough,
  VDivider: true,
  VSpacer: true,
  VTable: { template: '<table><slot /></table>' },
  VTextField: true,
  VBtnToggle: passthrough,
  VAlert: { template: '<div role="alert"><slot /></div>' },
  VChip: {
    props: ['closable', 'disabled', 'closeLabel', 'text'],
    emits: ['click:close'],
    template: '<span v-bind="$attrs"><slot>{{ text }}</slot><button v-if="closable" type="button" :disabled="disabled" :aria-label="closeLabel" @click="$emit(\'click:close\')" /></span>',
  },
  VBtn: { props: ['disabled', 'loading'], emits: ['click'], template: '<button v-bind="$attrs" :disabled="disabled" @click="$emit(\'click\')"><slot /></button>' },
  VCheckboxBtn: { props: ['modelValue', 'disabled'], emits: ['update:modelValue'], template: '<input type="checkbox" :checked="modelValue" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.checked)" />' },
  VSelect: { name: 'VSelect', props: ['modelValue', 'items'], emits: ['update:modelValue'], template: '<div v-bind="$attrs" />' },
  VAutocomplete: {
    props: ['modelValue'],
    emits: ['update:modelValue'],
    template: '<div v-bind="$attrs" class="codes"><slot v-if="modelValue?.length" name="chip" :index="0" /></div>',
  },
}

const bot = (id: string, name: string, number: string, more = {}) => ({
  channel_id: id, channel_name: name, zalo_group_id: number, mode: 'chatbot', status: 'ready', can_serve: true, ...more,
})

const items = [
  { key: 'c:1', name: 'S062 - LS22 Q7', bots: [bot('ch', 'Zalo A', '9001')],
    suggestion: { customers: [{ code: 'S062', name: 'Cửa hàng Minh Phát' }], source: 'rule_code', confidence: 'high' } },
  { key: 'c:2', name: 'Anh Long Biên Hòa', bots: [bot('ch', 'Zalo A', '9002')] },
  { key: 'r:ch:9003', name: 'Nhóm bạn bè', bots: [bot('ch', 'Zalo A', '9003')] },
]

function mountDialog() {
  return mount(PersonalZaloBulkLinkDialog, {
    props: { modelValue: true, tenantId: 't1', customerCodes: ['S062', 'S063'] },
    global: { stubs },
  })
}

describe('Gắn mã KH hàng loạt', () => {
  it('pre-fills rule matches, asks the AI only for the rest, and links what staff approve', async () => {
    api.get.mockResolvedValueOnce({ data: { items, customer_count: 3, ai_available: true, limited: false } })
    const wrapper = mountDialog()
    await flushPromises()

    expect(api.get).toHaveBeenCalledWith('/tenants/t1/crm/groups/personal-zalo-link-suggestions')
    const first = wrapper.get('[data-testid="crm-bulk-row-c:1"]')
    expect(first.get('.crm-code-selection__text').text()).toBe('S062')
    expect(first.text()).toContain('Mã có trong tên nhóm')
    expect((first.get('input').element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.get('[data-testid="crm-bulk-ai"]').text()).toContain('2 nhóm')

    api.post.mockResolvedValueOnce({ data: { failed_calls: 0, suggestions: {
      'c:2': { customers: [{ code: 'S063', name: 'Đại lý Hoàng Long' }], source: 'ai', confidence: 'medium', reason: 'Long gần Hoàng Long' },
      'r:ch:9003': { customers: [], source: 'ai', confidence: 'low', reason: 'Không giống khách nào' },
    } } })
    await wrapper.get('[data-testid="crm-bulk-ai"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/tenants/t1/crm/groups/personal-zalo-link-suggestions/ai', {
      groups: [{ key: 'c:2', name: 'Anh Long Biên Hòa' }, { key: 'r:ch:9003', name: 'Nhóm bạn bè' }],
    })
    const second = wrapper.get('[data-testid="crm-bulk-row-c:2"]')
    expect(second.get('.crm-code-selection__text').text()).toBe('S063')
    expect(second.text()).toContain('AI: cần xem lại')
    expect(second.text()).toContain('Long gần Hoàng Long')
    // An unsure AI guess waits for staff to tick it.
    expect((second.get('input').element as HTMLInputElement).checked).toBe(false)
    expect(wrapper.get('[data-testid="crm-bulk-submit"]').text()).toContain('1 nhóm')

    await second.get('input').setValue(true)
    api.post.mockResolvedValueOnce({ data: { linked: 1, results: [
      { key: 'c:1', ok: true, group_id: 'g1' },
      { key: 'c:2', ok: false, error: 'crm_group_already_linked', details: 'Nhóm Zalo này đã thuộc nhóm CRM "X".' },
    ] } })
    await wrapper.get('[data-testid="crm-bulk-submit"]').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/tenants/t1/crm/groups/personal-zalo-bulk-link', {
      items: [
        { key: 'c:1', name: 'S062 - LS22 Q7', codes: ['S062'], channel_id: 'ch', zalo_group_id: '9001' },
        { key: 'c:2', name: 'Anh Long Biên Hòa', codes: ['S063'], channel_id: 'ch', zalo_group_id: '9002' },
      ],
    })
    expect(wrapper.find('[data-testid="crm-bulk-row-c:1"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="crm-bulk-row-c:2"]').text()).toContain('đã thuộc nhóm CRM')
    expect(wrapper.emitted('linked')?.[0]).toEqual([1])
  })

  it('links more than 100 approved groups in separate requests', async () => {
    const many = Array.from({ length: 101 }, (_, i) => ({ ...items[0], key: `c:batch-${i}` }))
    api.get.mockResolvedValueOnce({ data: { items: many, customer_count: 3, ai_available: false, limited: false } })
    api.post.mockResolvedValueOnce({ data: {
      linked: 100, results: many.slice(0, 100).map(row => ({ key: row.key, ok: true })),
    } })
    api.post.mockResolvedValueOnce({ data: { linked: 1, results: [{ key: many[100]!.key, ok: true }] } })

    const wrapper = mountDialog()
    await flushPromises()
    const callCount = api.post.mock.calls.length
    await wrapper.get('[data-testid="crm-bulk-submit"]').trigger('click')
    await flushPromises()

    expect(api.post.mock.calls.slice(callCount).map(([, body]) => body.items.length)).toEqual([100, 1])
    expect(wrapper.emitted('linked')).toEqual([[101]])
    expect(wrapper.get('[data-testid="crm-bulk-summary"]').text()).toContain('đã gắn 101 nhóm')
    wrapper.unmount()
  })

  it('waits for staff to say which bot is in charge when a group has several', async () => {
    const both = [bot('ch', 'Zalo A', '9001'), bot('ch2', 'Zalo B', '7001', { mode: 'internbot' })]
    api.get.mockResolvedValueOnce({ data: { customer_count: 3, ai_available: false, limited: false, items: [
      { ...items[0], key: 'g:1', bots: both },
      { ...items[0], key: 'g:2', bots: [bot('ch', 'Zalo A', '9002'), bot('ch2', 'Zalo B', '7002')] },
      // The second account cannot serve this one, so there is no choice to make.
      { ...items[0], key: 'g:3', bots: [bot('ch', 'Zalo A', '9003'), bot('ch2', 'Zalo B', '7003', { status: 'needs_approval', can_serve: false })] },
    ] } })
    const wrapper = mountDialog()
    await flushPromises()
    const submit = wrapper.get('[data-testid="crm-bulk-submit"]')
    expect(submit.text()).toContain('1 nhóm')
    expect((wrapper.get('[data-testid="crm-bulk-row-g:1"] input').element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.find('[data-testid="crm-bulk-bot-g:3"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="crm-bulk-summary"]').text()).toContain('2 nhóm chưa chọn bot')

    // One group gets its own choice, the shortcut fills in only what is left.
    const choose = (testId: string, channelId: string) => wrapper.findAllComponents({ name: 'VSelect' })
      .find(select => select.attributes('data-testid') === testId)!.vm.$emit('update:modelValue', channelId)
    choose('crm-bulk-bot-g:1', 'ch2')
    await flushPromises()
    choose('crm-bulk-assign-all', 'ch')
    await flushPromises()
    expect(wrapper.find('[data-testid="crm-bulk-shared"]').exists()).toBe(false)

    api.post.mockResolvedValueOnce({ data: { linked: 3, results: ['g:1', 'g:2', 'g:3'].map(key => ({ key, ok: true })) } })
    await submit.trigger('click')
    await flushPromises()
    expect(api.post.mock.lastCall?.[1].items.map((item: any) => [item.key, item.channel_id, item.zalo_group_id]))
      .toEqual([['g:1', 'ch2', '7001'], ['g:2', 'ch', '9002'], ['g:3', 'ch', '9003']])
    wrapper.unmount()
  })

  it('explains when AI suggestions are not set up', async () => {
    api.get.mockResolvedValueOnce({ data: { items, customer_count: 3, ai_available: false, limited: false } })
    const wrapper = mountDialog()
    await flushPromises()
    expect(wrapper.get('[data-testid="crm-bulk-ai"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Model tác vụ')
  })

  it('pre-fills broad code matches but leaves medium-confidence rows for staff approval', async () => {
    api.get.mockResolvedValueOnce({ data: {
      items: [{
        ...items[0],
        suggestion: {
          customers: [
            { code: 'S062', name: 'Cửa hàng chính' },
            { code: 'S062_1', name: 'Chi nhánh 1' },
            { code: 'S062_2', name: 'Chi nhánh 2' },
          ],
          source: 'rule_code',
          confidence: 'medium',
        },
      }],
      customer_count: 3,
      ai_available: false,
      limited: false,
    } })

    const wrapper = mountDialog()
    await flushPromises()

    const row = wrapper.get('[data-testid="crm-bulk-row-c:1"]')
    expect(row.findAll('.crm-code-selection__text').map(item => item.text())).toEqual(['S062', 'S062_1', 'S062_2'])
    expect(row.text()).toContain('Mã trong tên · cần xem lại')
    expect((row.get('input').element as HTMLInputElement).checked).toBe(false)
    wrapper.unmount()
  })

  it('keeps selected codes on one line and replaces codes that do not fit with +N', async () => {
    const originalRect = HTMLElement.prototype.getBoundingClientRect
    HTMLElement.prototype.getBoundingClientRect = function () {
      const width = this.hasAttribute('data-measure-code')
        ? 62
        : this.hasAttribute('data-measure-overflow')
          ? 36
          : this.getAttribute('data-testid')?.startsWith('crm-bulk-code-selection-')
            ? 110
            : 0
      return { width, height: 24, top: 0, right: width, bottom: 24, left: 0, x: 0, y: 0, toJSON: () => ({}) }
    }

    try {
      api.get.mockResolvedValueOnce({ data: {
        items: [{
          ...items[0],
          suggestion: {
            customers: [
              { code: 'S062', name: 'Cửa hàng Minh Phát' },
              { code: 'S062_1', name: 'Chi nhánh 1' },
              { code: 'LS22', name: 'Đại lý LS22' },
            ],
            source: 'rule_code',
            confidence: 'high',
          },
        }],
        customer_count: 3,
        ai_available: false,
        limited: false,
      } })

      const wrapper = mountDialog()
      await flushPromises()

      const selection = wrapper.get('[data-testid="crm-bulk-code-selection-c:1"]')
      expect(selection.classes()).toContain('crm-code-selection')
      expect(selection.get('.crm-code-selection__text').text()).toBe('S062')
      expect(selection.get('.crm-code-selection__overflow').text()).toBe('+2')
      expect(selection.get('[aria-label^="Còn 2 mã đã chọn"]')).toBeTruthy()
      await selection.get('[aria-label="Bỏ mã khách hàng S062"]').trigger('click')
      await flushPromises()
      expect(selection.get('.crm-code-selection__text').text()).toBe('S062_1')
      expect(selection.get('.crm-code-selection__overflow').text()).toBe('+1')
      wrapper.unmount()
    } finally {
      HTMLElement.prototype.getBoundingClientRect = originalRect
    }
  })
})
