// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AIProviderIcon from '../components/AIProviderIcon.vue'
import AIModelIcon from '../components/AIModelIcon.vue'
import AgentEditorDialog from '../components/ai-agents/AgentEditorDialog.vue'
import TaskModelsPanel from '../components/ai-agents/TaskModelsPanel.vue'
import TeamTestDialog from '../components/ai-agents/TeamTestDialog.vue'
import ProductGroupingJob from '../components/ProductGroupingJob.vue'
import { resetAIModelCatalog } from '../composables/aiModelCatalog'
import { useAuthStore } from '../stores/auth'
import { aiModelMeta, aiProviderMeta, normalizeAIModelBrand, normalizeAIProvider } from '../utils/aiProvider'
import AIAgents from '../views/AIAgents.vue'
import CostLogs from '../views/CostLogs.vue'
import Settings from '../views/Settings.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('../api', () => ({ default: api }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key, te: () => false, locale: ref('vi') }),
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { tenantId: 'tenant-1' }, query: {}, path: '/tenant-1' }),
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
}))
vi.mock('vuetify', () => ({
  useTheme: () => ({ global: { current: { value: { dark: false } } } }),
  useDisplay: () => ({ mdAndUp: ref(true) }),
}))

const PassThrough = defineComponent({
  setup: (_, { slots, attrs }) => () => h('div', attrs, slots.default?.()),
})
const VIconStub = defineComponent({
  name: 'VIcon',
  props: ['size', 'color'],
  setup: (_, { slots }) => () => h('span', { class: 'v-icon-stub' }, slots.default?.()),
})
const VAvatarStub = defineComponent({
  name: 'VAvatar',
  props: ['size', 'color', 'variant', 'rounded'],
  setup: (_, { slots }) => () => h('div', { class: 'v-avatar-stub' }, slots.default?.()),
})
const VChipStub = defineComponent({
  name: 'VChip',
  props: ['size', 'color', 'variant'],
  setup: (_, { slots }) => () => h('span', { class: 'v-chip-stub' }, slots.default?.()),
})
const VListItemStub = defineComponent({
  name: 'VListItem',
  props: ['title'],
  setup: (_, { slots }) => () => h('div', { class: 'v-list-item-stub' }, [
    slots.prepend?.(),
    slots.default?.(),
  ]),
})
const VTextFieldStub = defineComponent({
  name: 'VTextField',
  props: ['modelValue', 'label'],
  setup: (_, { slots, attrs }) => () => h('div', { ...attrs, class: 'v-text-field-stub' }, [
    slots['prepend-inner'] ? h('div', { class: 'v-text-field-prepend' }, slots['prepend-inner']()) : null,
    slots.default?.(),
  ]),
})
const VSelectStub = defineComponent({
  name: 'VSelect',
  props: ['modelValue', 'items', 'label', 'disabled', 'readonly'],
  setup: (props, { slots, attrs }) => () => {
    const items = (props.items || []).map((raw: any) => (
      typeof raw === 'string' ? { title: raw, value: raw } : raw
    ))
    const hasValue = props.modelValue !== null && props.modelValue !== undefined
    const selected = hasValue
      ? (items.find((item: any) => item.value === props.modelValue) ?? { title: String(props.modelValue), value: props.modelValue })
      : null
    return h('div', { ...attrs, class: 'v-select-stub' }, [
      selected && slots.selection ? h('div', { class: 'v-select-selection' }, slots.selection({ item: selected })) : null,
      h('div', { class: 'v-select-items' }, items.map((item: any) => (
        slots.item ? slots.item({ item, props: {} }) : h('div', item.title)
      ))),
    ])
  },
})
const VAutocompleteStub = defineComponent({
  name: 'VAutocomplete',
  props: ['modelValue', 'items', 'label'],
  setup: (props, { slots, attrs }) => () => h('div', { ...attrs, class: 'v-autocomplete-stub' }, [
    slots['prepend-inner'] ? h('div', { class: 'v-autocomplete-prepend' }, slots['prepend-inner']()) : null,
    h('div', { class: 'v-autocomplete-items' }, (props.items || []).map((item: any) => (
      slots.item ? slots.item({ item, props: {} }) : h('div', item.title)
    ))),
  ]),
})
const VComboboxStub = defineComponent({
  name: 'VCombobox',
  props: ['modelValue', 'items', 'label'],
  setup: (props, { slots, attrs }) => () => h('div', { ...attrs, class: 'v-combobox-stub' }, [
    slots['prepend-inner'] ? h('div', { class: 'v-combobox-prepend' }, slots['prepend-inner']()) : null,
    h('div', { class: 'v-combobox-items' }, (props.items || []).map((item: any) => {
      if (item.type === 'subheader' && slots.subheader) {
        return h('div', { class: 'v-combobox-subheader' }, slots.subheader({ props: item }))
      }
      if (slots.item) {
        return h('div', { class: 'v-combobox-item' }, slots.item({ item, props: {} }))
      }
      return h('div', { class: 'v-combobox-item' }, item.title)
    })),
  ]),
})

const commonStubs = {
  RouterLink: PassThrough,
  VAlert: PassThrough,
  VAvatar: VAvatarStub,
  VBtn: PassThrough,
  VCard: PassThrough,
  VCardActions: PassThrough,
  VCardText: PassThrough,
  VCardTitle: PassThrough,
  VCheckbox: PassThrough,
  VChip: VChipStub,
  VCol: PassThrough,
  VDialog: PassThrough,
  VDivider: PassThrough,
  VExpansionPanel: PassThrough,
  VExpansionPanels: PassThrough,
  VExpansionPanelText: PassThrough,
  VExpansionPanelTitle: PassThrough,
  VIcon: VIconStub,
  VList: PassThrough,
  VListItem: VListItemStub,
  VListItemSubtitle: PassThrough,
  VListItemTitle: PassThrough,
  VListSubheader: PassThrough,
  VPagination: PassThrough,
  VProgressCircular: PassThrough,
  VProgressLinear: PassThrough,
  VRow: PassThrough,
  VSelect: VSelectStub,
  VSnackbar: PassThrough,
  VSpacer: PassThrough,
  VSwitch: PassThrough,
  VTab: PassThrough,
  VTable: { template: '<table><slot /></table>' },
  VTabs: PassThrough,
  VTextarea: PassThrough,
  VTextField: VTextFieldStub,
  VTooltip: PassThrough,
}

const storageMock = {
  getItem: vi.fn(() => null),
  setItem: vi.fn(),
  removeItem: vi.fn(),
  clear: vi.fn(),
}

describe('AI provider brand logos', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', storageMock)
    resetAIModelCatalog()
    api.get.mockReset()
    api.post.mockReset()
    api.put.mockReset()
    api.delete.mockReset()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('normalizes provider aliases and renders official SVG logos with fallback', () => {
    expect(normalizeAIProvider('anthropic')).toBe('claude')
    expect(normalizeAIProvider('Google Generative AI')).toBe('gemini')
    expect(normalizeAIProvider('Codex')).toBe('openai')
    expect(normalizeAIProvider('OpenRouter')).toBe('openrouter')
    expect(normalizeAIProvider('9router')).toBe('9router')
    expect(normalizeAIProvider('custom-llm')).toBe('other')
    expect(aiProviderMeta('custom-llm').label).toBe('custom-llm')

    const expected: Record<string, string> = {
      claude: '/assets/brand/claude-logo.svg',
      gemini: '/assets/brand/gemini-logo.svg',
      openai: '/assets/brand/openai-logo.svg',
      openrouter: '/assets/brand/openrouter-logo.svg',
      '9router': '/assets/brand/9router-logo.svg',
    }
    for (const [provider, src] of Object.entries(expected)) {
      const wrapper = mount(AIProviderIcon, {
        props: { provider, size: 20, variant: 'mark' },
        global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
      })
      expect(wrapper.get('img').attributes('src')).toBe(src)
    }

    const badge = mount(AIProviderIcon, {
      props: { provider: 'claude', size: 24, variant: 'badge' },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(badge.find('.ai-provider-badge').exists()).toBe(true)
    expect(badge.get('img').attributes('src')).toBe('/assets/brand/claude-logo.svg')

    const fallback = mount(AIProviderIcon, {
      props: { provider: 'langflow', size: 16, variant: 'mark' },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(fallback.find('img').exists()).toBe(false)
    expect(fallback.get('.v-icon-stub').text()).toBe('mdi-robot-outline')
  })

  it('infers model family brands and renders plain AIModelIcon marks without badge wrappers', () => {
    expect(normalizeAIModelBrand('gpt-5.4', 'openai')).toBe('openai')
    expect(normalizeAIModelBrand('cx/gpt-5.6-luna', '9router')).toBe('openai')
    expect(normalizeAIModelBrand('gemini-4-hydrogen', '9router')).toBe('gemini')
    expect(normalizeAIModelBrand('anthropic/claude-sonnet-4-6', 'openrouter')).toBe('claude')
    expect(normalizeAIModelBrand('meta-llama/llama-3.3-70b', 'openrouter')).toBe('meta')
    expect(normalizeAIModelBrand('deepseek/deepseek-chat', 'openrouter')).toBe('deepseek')
    expect(normalizeAIModelBrand('qwen/qwen-2.5-72b', 'openrouter')).toBe('qwen')
    expect(normalizeAIModelBrand('mistralai/mixtral-8x22b', 'openrouter')).toBe('mistral')
    expect(normalizeAIModelBrand('x-ai/grok-3', 'openrouter')).toBe('grok')
    expect(normalizeAIModelBrand('z-ai/glm-4.5', 'openrouter')).toBe('glm')
    expect(normalizeAIModelBrand('custom-model', 'claude')).toBe('claude')
    expect(normalizeAIModelBrand('custom-model', '9router')).toBe('other')
    expect(aiModelMeta('custom-model', '9router').icon).toBe('mdi-creation-outline')

    const expectedModels: Array<[string, string, string]> = [
      ['gpt-5.4', 'openai', '/assets/brand/openai-logo.svg'],
      ['claude-sonnet-4-6', 'claude', '/assets/brand/claude-logo.svg'],
      ['gemini-4-hydrogen', '9router', '/assets/brand/gemini-logo.svg'],
      ['meta/llama:free', 'openrouter', '/assets/brand/meta-mark.svg'],
      ['deepseek/deepseek-r1', 'openrouter', '/assets/brand/deepseek-logo.svg'],
      ['qwen/qwq-32b', 'openrouter', '/assets/brand/qwen-logo.svg'],
      ['mistral/codestral-latest', 'openrouter', '/assets/brand/mistral-logo.svg'],
      ['x-ai/grok-3-mini', 'openrouter', '/assets/brand/grok-logo.svg'],
      ['z-ai/glm-4.5-air', 'openrouter', '/assets/brand/zhipu-logo.svg'],
    ]
    for (const [model, provider, src] of expectedModels) {
      const wrapper = mount(AIModelIcon, {
        props: { model, provider, size: 16 },
        global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
      })
      expect(wrapper.find('.ai-provider-badge').exists()).toBe(false)
      expect(wrapper.get('img').attributes('src')).toBe(src)
    }

    const fallbackModel = mount(AIModelIcon, {
      props: { model: 'unlisted-custom', provider: '9router', size: 16 },
      global: { stubs: { VAvatar: VAvatarStub, VIcon: VIconStub } },
    })
    expect(fallbackModel.find('img').exists()).toBe(false)
    expect(fallbackModel.get('.v-icon-stub').text()).toBe('mdi-creation-outline')
  })

  it('renders provider logos in Settings > AI configuration panels and catalogs table', async () => {
    api.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/settings')) {
        return { data: { settings: { ai_provider: '9router', ai_api_key_9router: '••••', ai_base_url_9router: 'https://r.example.com/v1' } } }
      }
      if (url.endsWith('/openrouter-models')) return { data: { models: [] } }
      if (url.endsWith('/9router-models')) return { data: { models: [] } }
      return { data: {} }
    })

    const pinia = createPinia()
    useAuthStore(pinia).tenantPerms = { role: 'owner', permissions: {} }
    const wrapper = mount(Settings, {
      global: {
        plugins: [pinia],
        mocks: { $t: (key: string) => key },
        stubs: { ...commonStubs, FacebookAccountManager: PassThrough },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="ai-provider-claude"] img').attributes('src')).toBe('/assets/brand/claude-logo.svg')
    expect(wrapper.get('[data-testid="ai-provider-gemini"] img').attributes('src')).toBe('/assets/brand/gemini-logo.svg')
    expect(wrapper.get('[data-testid="ai-provider-openai"] img').attributes('src')).toBe('/assets/brand/openai-logo.svg')
    expect(wrapper.get('[data-testid="ai-provider-openrouter"] img').attributes('src')).toBe('/assets/brand/openrouter-logo.svg')
    expect(wrapper.get('[data-testid="ai-provider-9router"] img').attributes('src')).toBe('/assets/brand/9router-logo.svg')

    const catalogImgs = wrapper.findAll('[data-testid="ai-model-catalogs"] tbody img').map(img => img.attributes('src'))
    expect(catalogImgs).toEqual([
      '/assets/brand/9router-logo.svg',
      '/assets/brand/openrouter-logo.svg',
      '/assets/brand/claude-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/openai-logo.svg',
    ])
  })

  it('renders provider logos in CostLogs filter dropdown and table chips', async () => {
    api.get.mockResolvedValueOnce({
      data: {
        data: [
          { id: 'c1', created_at: '2026-11-29T08:00:00Z', provider: '9router', model: 'cx/gpt-5.6-luna', input_tokens: 100, output_tokens: 50, cost_usd: 0.01 },
          { id: 'c2', created_at: '2026-11-29T08:01:00Z', provider: 'claude', model: 'claude-sonnet-4-6', input_tokens: 200, output_tokens: 80, cost_usd: 0.02 },
          { id: 'c3', created_at: '2026-11-29T08:02:00Z', provider: 'openai', model: 'gpt-5-mini', input_tokens: 150, output_tokens: 40, cost_usd: 0.005 },
          { id: 'c4', created_at: '2026-11-29T08:03:00Z', provider: 'gemini', model: 'gemini-2.5-flash', input_tokens: 120, output_tokens: 30, cost_usd: 0.002 },
          { id: 'c5', created_at: '2026-11-29T08:04:00Z', provider: 'openrouter', model: 'meta/llama:free', input_tokens: 90, output_tokens: 20, cost_usd: 0 },
          { id: 'c6', created_at: '2026-11-29T08:05:00Z', provider: 'custom-provider', model: 'm1', input_tokens: 10, output_tokens: 5, cost_usd: 0 },
        ],
        total: 6,
        exchange_rate: 26000,
      },
    })

    const wrapper = mount(CostLogs, {
      global: {
        mocks: { $t: (key: string) => key },
        stubs: commonStubs,
      },
    })
    await flushPromises()

    const dropdownImgs = wrapper.findAll('.v-select-items img').map(img => img.attributes('src'))
    expect(dropdownImgs).toEqual([
      '/assets/brand/claude-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/openai-logo.svg',
      '/assets/brand/openrouter-logo.svg',
      '/assets/brand/9router-logo.svg',
    ])

    // Unselected filter stays empty (never renders the fallback robot icon).
    expect(wrapper.find('.v-select-selection').exists()).toBe(false)
    expect(wrapper.find('.v-select-stub .v-icon-stub').exists()).toBe(false)

    const rowImgs = wrapper.findAll('tbody .v-chip-stub img').map(img => img.attributes('src'))
    expect(rowImgs).toEqual([
      '/assets/brand/9router-logo.svg',
      '/assets/brand/claude-logo.svg',
      '/assets/brand/openai-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/openrouter-logo.svg',
    ])
    expect(wrapper.find('tbody .v-chip-stub .v-icon-stub').text()).toBe('mdi-robot-outline')

    const modelCellImgs = wrapper.findAll('tbody td:nth-child(3) img').map(img => img.attributes('src'))
    expect(modelCellImgs).toEqual([
      '/assets/brand/openai-logo.svg',
      '/assets/brand/claude-logo.svg',
      '/assets/brand/openai-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/meta-mark.svg',
    ])
    expect(wrapper.findAll('tbody td:nth-child(3) .v-chip-stub')).toHaveLength(0)
    expect(wrapper.find('tbody td:nth-child(3) .v-icon-stub').text()).toBe('mdi-creation-outline')
  })

  it('renders provider logos across TaskModelsPanel dropdowns, flow selectors, subheaders, and native agent rows', async () => {
    api.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/settings')) {
        return {
          data: {
            settings: {
              ai_provider: '9router',
              ai_model: 'cx/gpt-5.6-luna',
              ai_api_key_9router: '••••',
              ai_base_url_9router: 'https://r.example.com/v1',
            },
          },
        }
      }
      if (url.endsWith('/settings/ai/tasks')) {
        return {
          data: {
            default_provider: '9router',
            default_model: 'cx/gpt-5.6-luna',
            tasks: [
              { key: 'intent', label: 'Intent', group: 'Chatbot', capability: 'text', provider: '', model: '' },
              { key: 'qc', label: 'QC', group: 'Analysis', capability: 'text', provider: 'openai', model: 'gpt-5-mini' },
            ],
          },
        }
      }
      if (url.endsWith('/settings/ai/9router-models')) {
        return {
          data: {
            models: [
              { id: 'cx/gpt-5.6-luna', vision: true },
              { id: 'ag/gemini-2.5-flash', vision: true },
              { id: 'ag/claude-sonnet-4-6' },
            ],
          },
        }
      }
      if (url.endsWith('/settings/ai/flows')) {
        return {
          data: {
            flows: {
              internal: {
                role: 'internal',
                flow_id: 'f1',
                name: 'Internal Bot',
                model: 'gpt-5.4',
                provider: 'OpenAI',
                managed: true,
                options: [
                  { name: 'gpt-5.4', provider: 'OpenAI' },
                  { name: 'gemini-4-hydrogen', provider: '9router' },
                ],
              },
            },
          },
        }
      }
      return { data: {} }
    })

    const wrapper = mount(TaskModelsPanel, {
      props: {
        tenantId: 'tenant-1',
        canEdit: true,
        agents: [
          { id: 'a1', key: 'cong-no', name: 'Công nợ', description: '', audience: 'staff', runtime: 'native', langflow_flow_id: '', provider: '9router', model: 'cx/gpt-5.6-luna', tools: [], knowledge_tags: [], options: {}, is_active: true },
        ],
      },
      global: {
        mocks: { $t: (key: string) => key },
        stubs: {
          ...commonStubs,
          VAutocomplete: VAutocompleteStub,
          VCombobox: VComboboxStub,
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="tm-default-provider"] .v-select-selection img').attributes('src')).toBe('/assets/brand/9router-logo.svg')
    expect(wrapper.findAll('[data-testid="tm-default-provider"] .v-select-items img')).toHaveLength(5)
    expect(wrapper.get('[data-testid="tm-default-model"] .v-combobox-prepend img').attributes('src')).toBe('/assets/brand/openai-logo.svg')
    expect(wrapper.findAll('[data-testid="tm-default-model"] .v-combobox-subheader img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/openai-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/claude-logo.svg',
    ])
    expect(wrapper.findAll('[data-testid="tm-default-model"] .v-combobox-item img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/openai-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/claude-logo.svg',
    ])
    expect(wrapper.get('[data-testid="ai-flow-internal"] .v-autocomplete-prepend img').attributes('src')).toBe('/assets/brand/openai-logo.svg')
    expect(wrapper.findAll('[data-testid="ai-flow-internal"] .v-autocomplete-items img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/openai-logo.svg',
      '/assets/brand/openai-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/9router-logo.svg',
    ])
    expect(wrapper.findAll('[data-testid="tm-agent-cong-no"] img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/9router-logo.svg',
      '/assets/brand/openai-logo.svg',
    ])
    expect(wrapper.get('[data-testid="ai-task-qc"] .v-select-selection img').attributes('src')).toBe('/assets/brand/openai-logo.svg')
    expect(wrapper.find('[data-testid="ai-task-intent"] .v-select-selection img').exists()).toBe(false)
  })

  it('renders provider and model icons in AgentEditorDialog, AIAgents, TeamTestDialog, and ProductGroupingJob', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    useAuthStore().tenantPerms = { role: 'owner', permissions: { jobs: 'rwd', messages: 'r', settings: 'r' } }

    const editor = mount(AgentEditorDialog, {
      props: {
        modelValue: true,
        tenantId: 'tenant-1',
        agentId: '',
        catalog: [],
        runtimes: ['langflow', 'native'],
        teamNames: [],
      },
      global: {
        mocks: { $t: (key: string) => key },
        stubs: { ...commonStubs, VBtnToggle: PassThrough, VCombobox: VComboboxStub },
      },
    })
    ;(editor.vm as any).draft.runtime = 'native'
    ;(editor.vm as any).draft.provider = 'claude'
    ;(editor.vm as any).draft.model = 'claude-sonnet-4-6'
    await flushPromises()
    expect(editor.get('.v-select-selection img').attributes('src')).toBe('/assets/brand/claude-logo.svg')
    expect(editor.get('[data-testid="agent-model"] .v-combobox-prepend img').attributes('src')).toBe('/assets/brand/claude-logo.svg')
    expect(editor.findAll('.v-select-items img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/openai-logo.svg',
      '/assets/brand/claude-logo.svg',
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/openrouter-logo.svg',
      '/assets/brand/9router-logo.svg',
    ])

    api.get.mockImplementation(async (url: string) => {
      if (url.endsWith('/settings/ai-agents')) return { data: { enabled: true, has_agents: true, drift: [] } }
      if (url.endsWith('/ai-agent-tools')) return { data: { tools: [], runtimes: ['langflow', 'native'] } }
      if (url.endsWith('/ai-agents')) {
        return { data: { agents: [{ id: 'a1', key: 'nat', name: 'Native Bot', description: '', audience: 'customer', runtime: 'native', langflow_flow_id: '', provider: 'gemini', model: 'gemini-2.5-flash', tools: [], knowledge_tags: [], options: {}, is_active: true }] } }
      }
      if (url.endsWith('/ai-teams')) return { data: { teams: [] } }
      if (url.endsWith('/channels')) return { data: [] }
      if (url.endsWith('/users')) return { data: [] }
      if (url.endsWith('/knowledge/tags')) return { data: { tags: [] } }
      if (url.endsWith('/ai-status')) return { data: { provider: 'openrouter', model: 'meta/llama:free' } }
      if (url.endsWith('/runs')) return { data: [] }
      return {
        data: {
          grouping_ready: false,
          groups: [],
          product_names: [],
          excluded_product_names: [],
          report: { pages: [] },
          scope: { from: '2026-11-01', to: '2026-11-29' },
        },
      }
    })

    const agentsPage = mount(AIAgents, {
      global: {
        plugins: [pinia],
        mocks: { $t: (key: string) => key },
        stubs: {
          ...commonStubs,
          AgentSwitchCard: PassThrough,
          AgentEditorDialog: PassThrough,
          TeamEditorDialog: PassThrough,
          TeamTestDialog: PassThrough,
          TaskModelsPanel: PassThrough,
          ChannelAvatar: PassThrough,
        },
      },
    })
    await flushPromises()
    expect(agentsPage.findAll('[data-testid="agent-row-nat"] img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/gemini-logo.svg',
      '/assets/brand/gemini-logo.svg',
    ])

    const testDialog = mount(TeamTestDialog, {
      props: { modelValue: true, tenantId: 'tenant-1', team: null, canStaff: false },
      global: {
        mocks: { $t: (key: string) => key },
        stubs: { ...commonStubs, VBtnToggle: PassThrough },
      },
    })
    ;(testDialog.vm as any).result = {
      agent: { id: 'a1', key: 'nat', name: 'Native Bot' },
      reason: 'team_default',
      candidates: [],
      reply: 'Xin chào',
      usage: { provider: '9router', model: 'gemini-4-hydrogen', input_tokens: 10, output_tokens: 5, estimated: false, cost_usd: 0.001 },
    }
    await flushPromises()
    expect(testDialog.findAll('[data-testid="test-result"] img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/9router-logo.svg',
      '/assets/brand/gemini-logo.svg',
    ])

    const grouping = mount(ProductGroupingJob, {
      props: {
        tenantId: 'tenant-1',
        job: { id: 'j1', name: 'Grouping', is_active: true, created_at: '2026-11-29T00:00:00Z' },
      },
      global: {
        plugins: [pinia],
        mocks: { $t: (key: string) => key },
        stubs: commonStubs,
      },
    })
    await flushPromises()
    expect(grouping.findAll('img').map(img => img.attributes('src'))).toEqual([
      '/assets/brand/openrouter-logo.svg',
      '/assets/brand/meta-mark.svg',
    ])
  })
})
