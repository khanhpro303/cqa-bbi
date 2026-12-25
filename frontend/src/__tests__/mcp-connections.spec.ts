// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import MCPConnections from '../views/MCPConnections.vue'

const mocks = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const Box = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.actions?.(), slots.default?.()]) })
const Field = defineComponent({
  props: ['modelValue', 'type'],
  emits: ['update:modelValue'],
  setup: (props, { emit }) => () => h('input', { type: props.type, value: props.modelValue, onInput: (e: Event) => emit('update:modelValue', (e.target as HTMLInputElement).value) }),
})
const Choice = defineComponent({ emits: ['update:modelValue'], setup: () => () => h('div') })
const stubs = {
  ModuleHero: Box, VCard: Box, VCardTitle: Box, VCardText: Box, VCardActions: Box, VTable: Box, VAlert: Box, VDialog: Box, VChip: Box, VRadio: true,
  VRadioGroup: Choice, VCombobox: true, VTextField: Field, VSpacer: true, VIcon: true,
  VBtn: defineComponent({ props: ['disabled'], setup: (props, { slots }) => () => h('button', { disabled: props.disabled }, slots.default?.()) }),
}

let wrapper: VueWrapper<any>
async function open() {
  wrapper = mount(MCPConnections, { global: { stubs, mocks: { $t: (key: string) => key } } })
  await flushPromises()
}
async function create(kind: string, name: string, password = '') {
  await wrapper.get('button').trigger('click')
  wrapper.findComponent(Choice).vm.$emit('update:modelValue', kind)
  await flushPromises()
  await wrapper.get('input').setValue(name)
  if (password) await wrapper.get('input[type="password"]').setValue(password)
  await wrapper.get('[data-testid="mcp-create"]').trigger('click')
  await flushPromises()
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.get.mockResolvedValue({ data: [] })
})
afterEach(() => wrapper.unmount())

describe('MCP connections', () => {
  it('tells which connections still work', async () => {
    const row = { client_id: 'cqa_x', name: 'n', created_at: '2026-01-01T00:00:00Z', expires_at: null }
    mocks.get.mockResolvedValue({ data: [
      { ...row, id: '1', kind: 'oauth', connected: true },
      { ...row, id: '2', kind: 'oauth', connected: false },
      { ...row, id: '3', kind: 'token', connected: true, expires_at: '2026-03-01T00:00:00Z' },
      { ...row, id: '4', kind: 'token', connected: false },
    ] })
    await open()
    expect(wrapper.findAll('[data-testid="mcp-row"] td:nth-child(3)').map(chip => chip.text())).toEqual(['mcp_connected', 'mcp_waiting', 'mcp_valid_until', 'mcp_expired'])
  })

  it('says when the list could not be read, instead of showing none', async () => {
    mocks.get.mockRejectedValue(new Error('down'))
    await open()
    expect(wrapper.get('[data-testid="mcp-error"]').text()).toContain('mcp_load_error')
    expect(wrapper.text()).not.toContain('mcp_empty_desc')
  })

  it('creates a sign-in connection for Claude and ChatGPT', async () => {
    mocks.post.mockResolvedValue({ data: { name: 'Claude', client_id: 'cqa_x', client_secret: 'sk_y' } })
    await open()
    await create('oauth', 'Claude')
    expect(mocks.post).toHaveBeenCalledWith('/mcp/clients', { name: 'Claude', kind: 'oauth',
      redirect_uris: ['https://claude.ai/api/mcp/auth_callback', 'https://chatgpt.com/connector_platform_oauth_redirect'] })
    expect(wrapper.get('[data-testid="mcp-created"]').text()).toContain('sk_y')
  })

  it('asks for the password before giving an access token', async () => {
    mocks.post.mockRejectedValueOnce({ response: { data: { error: 'wrong_current_password' } } })
    await open()
    await create('token', 'Codex', 'secret')
    expect(mocks.post).toHaveBeenCalledWith('/mcp/clients', { name: 'Codex', kind: 'token', current_password: 'secret' })
    expect(wrapper.get('[data-testid="mcp-create-error"]').text()).toContain('wrong_password')
    mocks.post.mockResolvedValueOnce({ data: { name: 'Codex', client_id: 'cqa_x', access_token: 'cqa_at_z' } })
    await wrapper.get('[data-testid="mcp-create"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="mcp-created"]').text()).toContain('Authorization: Bearer cqa_at_z')
  })
})
