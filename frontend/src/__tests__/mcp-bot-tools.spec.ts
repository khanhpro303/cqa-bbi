// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h, type PropType } from 'vue'
import { createI18n } from 'vue-i18n'
import MCPConnections from '../views/MCPConnections.vue'
import viMessages from '../i18n/vi'

const { get, put, auth, route } = vi.hoisted(() => ({
  get: vi.fn(),
  put: vi.fn(),
  auth: { tenantPerms: { role: 'admin' } },
  route: { params: { tenantId: 'tenant-a' } },
}))
vi.mock('../api', () => ({ default: { get, put } }))
vi.mock('../stores/auth', () => ({ useAuthStore: () => ({
  ...auth,
  canView: (key: string) => key === 'settings' || (key === 'ai_agent_management' && auth.tenantPerms.role === 'admin'),
  canEdit: (key: string) => key === 'ai_agent_management' && auth.tenantPerms.role === 'admin',
}) }))
vi.mock('vue-router', () => ({ useRoute: () => route }))

const stubs = {
  VAlert: defineComponent({ setup: (_, { slots }) => () => h('div', [slots.default?.(), slots.append?.()]) }),
  VBtn: defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) }),
  VCard: true, VChip: true, VIcon: true, VProgressLinear: true, VSheet: true, VSnackbar: true, VTable: true,
  VDialog: defineComponent({ setup: () => () => null }),
  VTabs: defineComponent({
    emits: ['update:modelValue'],
    setup: (_, { emit, slots }) => () => h('div', {
      onClick: (event: MouseEvent) => {
        const value = (event.target as HTMLElement).closest('button')?.value
        if (value) emit('update:modelValue', value)
      },
    }, slots.default?.()),
  }),
  VTab: defineComponent({ setup: (_, { slots }) => () => h('button', slots.default?.()) }),
  VSelect: defineComponent({
    props: { modelValue: String, items: Array as PropType<{ title: string; value: string }[]> },
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('select', {
      value: props.modelValue,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
    }, props.items?.map(item => h('option', { value: item.value }, item.title))),
  }),
  VSwitch: defineComponent({
    props: { modelValue: Boolean, label: String, disabled: Boolean },
    emits: ['update:modelValue'],
    setup: (props, { emit }) => () => h('input', {
      type: 'checkbox',
      checked: props.modelValue,
      disabled: props.disabled,
      'aria-label': props.label,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).checked),
    }),
  }),
}

const endpoint = '/tenants/tenant-a/mcp/bot-tools'
const toolName = 'lookup_b2b_promotions'
const imageToolName = 'search_product_by_image'
const tools = (enabled: boolean) => [
  { name: toolName, enabled },
  { name: imageToolName, enabled: false },
]
const toolResponse = (enabled = true) => ({ data: { bots: [
  { mode: 'zalo_oa', tools: tools(true) },
  { mode: 'personal_zalo', tools: tools(enabled) },
  { mode: 'internbot', tools: tools(true) },
] } })

let wrapper: VueWrapper
const toolsTab = () => wrapper.get('[data-testid="mcp-bot-tools-tab"]')
const selector = () => wrapper.get<HTMLSelectElement>('[data-testid="mcp-bot-select"]')
const promotionSwitch = () => wrapper.get<HTMLInputElement>('[data-testid="mcp-bot-tool-lookup_b2b_promotions"]')
const imageSearchSwitch = () => wrapper.get<HTMLInputElement>('[data-testid="mcp-bot-tool-search_product_by_image"]')

beforeEach(() => {
  vi.resetAllMocks()
  auth.tenantPerms.role = 'admin'
  get.mockImplementation(async (path: string) => path === endpoint ? toolResponse() : { data: [] })
})
afterEach(() => wrapper?.unmount())

async function render() {
  wrapper = mount(MCPConnections, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'vi', messages: { vi: viMessages } })],
      renderStubDefaultSlot: true,
      stubs,
    },
  })
  await flushPromises()
}

it('keeps independent tool updates when switching between personal Zalo and Internbot', async () => {
  let finishPersonalSave!: (response: { data: { enabled: boolean } }) => void
  put.mockReturnValueOnce(new Promise(resolve => { finishPersonalSave = resolve }))
    .mockRejectedValueOnce(new Error('network'))
    .mockResolvedValueOnce({ data: { enabled: false } })

  await render()
  expect(wrapper.get('#mcp-bot-tools-panel').attributes('hidden')).toBeDefined()
  await toolsTab().trigger('click')
  expect(wrapper.get('#mcp-bot-tools-panel').attributes('hidden')).toBeUndefined()
  expect(get).toHaveBeenCalledWith(endpoint)
  expect(selector().findAll('option').map(option => option.text()))
    .toEqual(['Zalo OA', 'Chatbot Zalo cá nhân', 'Internbot'])

  await selector().setValue('personal_zalo')
  await promotionSwitch().setValue(false)
  expect(promotionSwitch().element.disabled).toBe(true)
  expect(put).toHaveBeenNthCalledWith(1, `${endpoint}/personal_zalo/${toolName}`, { enabled: false })

  await selector().setValue('internbot')
  expect(promotionSwitch().element.checked).toBe(true)
  expect(promotionSwitch().element.disabled).toBe(false)
  await promotionSwitch().setValue(false)
  await flushPromises()
  expect(put).toHaveBeenNthCalledWith(2, `${endpoint}/internbot/${toolName}`, { enabled: false })
  expect(promotionSwitch().element.checked).toBe(true)
  expect(wrapper.text()).toContain('Chưa lưu được thay đổi')

  finishPersonalSave({ data: { enabled: false } })
  await selector().setValue('personal_zalo')
  await flushPromises()
  expect(promotionSwitch().element.checked).toBe(false)
  expect(wrapper.text()).not.toContain('Chưa lưu được thay đổi')

  await selector().setValue('zalo_oa')
  expect(promotionSwitch().element.checked).toBe(true)
  await promotionSwitch().setValue(false)
  await flushPromises()
  expect(put).toHaveBeenNthCalledWith(3, `${endpoint}/zalo_oa/${toolName}`, { enabled: false })
})

it('keeps the connection list available for members without exposing bot policy', async () => {
  auth.tenantPerms.role = 'member'
  await render()
  expect(wrapper.find('[data-testid="mcp-bot-tools-tab"]').exists()).toBe(false)
  expect(get).toHaveBeenCalledExactlyOnceWith('/mcp/clients')
})

it('shows image catalog search as an opt-in tool and saves it for the selected bot', async () => {
  put.mockResolvedValueOnce({ data: { name: imageToolName, enabled: true } })
  await render()
  await toolsTab().trigger('click')
  await selector().setValue('internbot')

  expect(imageSearchSwitch().element.checked).toBe(false)
  expect(imageSearchSwitch().attributes('aria-label')).toBe('Tìm sản phẩm bằng ảnh')
  expect(wrapper.text()).toContain('Công cụ này là tùy chọn')

  await imageSearchSwitch().setValue(true)
  await flushPromises()
  expect(put).toHaveBeenCalledWith(`${endpoint}/internbot/${imageToolName}`, { enabled: true })
  expect(imageSearchSwitch().element.checked).toBe(true)
})

it('shows the policy error and retries the load without displaying guessed values', async () => {
  get.mockImplementationOnce(async (path: string) => {
    expect(path).toBe(endpoint)
    throw new Error('network')
  })
  get.mockImplementation(async (path: string) => path === endpoint ? toolResponse(false) : { data: [] })
  await render()
  await toolsTab().trigger('click')
  expect(wrapper.text()).toContain('Không thể tải cấu hình công cụ MCP')
  expect(wrapper.find('[data-testid="mcp-bot-select"]').exists()).toBe(false)

  const retry = wrapper.findAll('button').find(button => button.text() === viMessages.retry)
  expect(retry).toBeDefined()
  await retry!.trigger('click')
  await flushPromises()
  await selector().setValue('personal_zalo')
  expect(promotionSwitch().element.checked).toBe(false)
})
