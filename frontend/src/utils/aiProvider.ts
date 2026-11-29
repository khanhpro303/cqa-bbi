export type AIProviderBrandKind = 'claude' | 'gemini' | 'openai' | 'openrouter' | '9router' | 'other'
export type AIModelBrandKind =
  | AIProviderBrandKind
  | 'meta'
  | 'deepseek'
  | 'qwen'
  | 'mistral'
  | 'grok'
  | 'glm'

export const CLAUDE_LOGO_URL = '/assets/brand/claude-logo.svg'
export const GEMINI_LOGO_URL = '/assets/brand/gemini-logo.svg'
export const OPENAI_LOGO_URL = '/assets/brand/openai-logo.svg'
export const OPENROUTER_LOGO_URL = '/assets/brand/openrouter-logo.svg'
export const NINE_ROUTER_LOGO_URL = '/assets/brand/9router-logo.svg'
export const META_LOGO_URL = '/assets/brand/meta-mark.svg'
export const DEEPSEEK_LOGO_URL = '/assets/brand/deepseek-logo.svg'
export const QWEN_LOGO_URL = '/assets/brand/qwen-logo.svg'
export const MISTRAL_LOGO_URL = '/assets/brand/mistral-logo.svg'
export const GROK_LOGO_URL = '/assets/brand/grok-logo.svg'
export const ZHIPU_LOGO_URL = '/assets/brand/zhipu-logo.svg'

export interface AIProviderBrandMeta {
  kind: AIModelBrandKind
  label: string
  color: string
  logoUrl?: string
  icon?: string
  shape: 'rounded' | 'mark'
  framed?: boolean
}

const BRAND_META: Record<AIModelBrandKind, AIProviderBrandMeta> = {
  claude: {
    kind: 'claude',
    label: 'Claude',
    color: 'deep-orange',
    logoUrl: CLAUDE_LOGO_URL,
    shape: 'mark',
  },
  gemini: {
    kind: 'gemini',
    label: 'Gemini',
    color: 'blue',
    logoUrl: GEMINI_LOGO_URL,
    shape: 'mark',
  },
  openai: {
    kind: 'openai',
    label: 'OpenAI',
    color: 'green',
    logoUrl: OPENAI_LOGO_URL,
    shape: 'rounded',
    framed: true,
  },
  openrouter: {
    kind: 'openrouter',
    label: 'OpenRouter',
    color: 'deep-purple',
    logoUrl: OPENROUTER_LOGO_URL,
    shape: 'mark',
  },
  '9router': {
    kind: '9router',
    label: '9router',
    color: 'orange',
    logoUrl: NINE_ROUTER_LOGO_URL,
    shape: 'rounded',
  },
  meta: {
    kind: 'meta',
    label: 'Meta',
    color: 'blue',
    logoUrl: META_LOGO_URL,
    shape: 'mark',
  },
  deepseek: {
    kind: 'deepseek',
    label: 'DeepSeek',
    color: 'indigo',
    logoUrl: DEEPSEEK_LOGO_URL,
    shape: 'mark',
  },
  qwen: {
    kind: 'qwen',
    label: 'Qwen',
    color: 'deep-purple',
    logoUrl: QWEN_LOGO_URL,
    shape: 'mark',
  },
  mistral: {
    kind: 'mistral',
    label: 'Mistral',
    color: 'orange',
    logoUrl: MISTRAL_LOGO_URL,
    shape: 'mark',
  },
  grok: {
    kind: 'grok',
    label: 'Grok',
    color: 'grey-darken-3',
    logoUrl: GROK_LOGO_URL,
    shape: 'rounded',
    framed: true,
  },
  glm: {
    kind: 'glm',
    label: 'GLM',
    color: 'indigo',
    logoUrl: ZHIPU_LOGO_URL,
    shape: 'mark',
  },
  other: {
    kind: 'other',
    label: 'AI',
    color: 'grey',
    icon: 'mdi-robot-outline',
    shape: 'mark',
  },
}

const MODEL_BRAND_MATCHERS: Array<{ kind: AIModelBrandKind; pattern: RegExp }> = [
  { kind: 'claude', pattern: /^(?:[^/]+\/)?claude(?:[-_./\s]|$)|^anthropic\// },
  { kind: 'gemini', pattern: /^(?:[^/]+\/)?(?:gemini|gemma)(?:[-_./\s]|$)|^google\/|^ag\/.*(?:gemini|gemma)/ },
  { kind: 'openai', pattern: /^(?:cx|codex|openai)\/|^(?:[^/]+\/)?(?:gpt|chatgpt|codex)(?:[-_./\s]|$)|^(?:[^/]+\/)?o[134](?:[-_./]|$)/ },
  { kind: 'meta', pattern: /^(?:meta|meta-llama)\/|^(?:[^/]+\/)?llama(?:[-_./0-9\s]|$)/ },
  { kind: 'deepseek', pattern: /^deepseek\/|^(?:[^/]+\/)?deepseek(?:[-_./\s]|$)/ },
  { kind: 'qwen', pattern: /^qwen\/|^(?:[^/]+\/)?(?:qwen|qwq)(?:[-_./0-9\s]|$)/ },
  { kind: 'mistral', pattern: /^mistralai\/|^(?:[^/]+\/)?(?:mistral|mixtral|codestral|pixtral|ministral)(?:[-_./\s]|$)/ },
  { kind: 'grok', pattern: /^x-ai\/|^(?:[^/]+\/)?grok(?:[-_./\s]|$)/ },
  { kind: 'glm', pattern: /^(?:z-ai|thudm|zai)\/|^(?:[^/]+\/)?glm(?:[-_./\s]|$)/ },
  { kind: 'openrouter', pattern: /^openrouter\// },
]

/** Normalize a provider identifier or display name into a known AI brand key. */
export function normalizeAIProvider(value?: string | null): AIProviderBrandKind {
  const normalized = (value || '').trim().toLowerCase()
  if (!normalized) return 'other'

  if (normalized === 'claude' || normalized === 'anthropic' || normalized.startsWith('claude')) {
    return 'claude'
  }
  if (
    normalized === 'gemini' ||
    normalized === 'google' ||
    normalized === 'google generative ai' ||
    normalized === 'google genai' ||
    normalized === 'vertex' ||
    normalized === 'vertexai' ||
    normalized === 'vertex_ai' ||
    normalized.startsWith('gemini')
  ) {
    return 'gemini'
  }
  if (
    normalized === 'openai' ||
    normalized === 'openai api' ||
    normalized === 'codex' ||
    normalized === 'azure openai' ||
    normalized === 'chatgpt' ||
    normalized.startsWith('openai')
  ) {
    return 'openai'
  }
  if (normalized === 'openrouter' || normalized.startsWith('openrouter')) {
    return 'openrouter'
  }
  if (normalized === '9router' || normalized === 'ninerouter' || normalized === '9-router') {
    return '9router'
  }
  return 'other'
}

/** Return visual metadata (logo/icon, label, color) for an AI provider string. */
export function aiProviderMeta(value?: string | null): AIProviderBrandMeta {
  const kind = normalizeAIProvider(value)
  if (kind !== 'other') {
    return BRAND_META[kind]
  }
  const raw = (value || '').trim()
  return {
    ...BRAND_META.other,
    label: raw || '—',
  }
}

/** Infer the model family brand from a model ID, falling back to single-vendor providers when needed. */
export function normalizeAIModelBrand(model?: string | null, provider?: string | null): AIModelBrandKind {
  const normalized = (model || '').trim().toLowerCase()
  if (normalized) {
    const matched = MODEL_BRAND_MATCHERS.find(entry => entry.pattern.test(normalized))
    if (matched) return matched.kind
  }
  const providerKind = normalizeAIProvider(provider)
  if (providerKind === 'claude' || providerKind === 'gemini' || providerKind === 'openai') {
    return providerKind
  }
  return 'other'
}

/** Return visual metadata (logo/icon, label, color) for an AI model ID. */
export function aiModelMeta(model?: string | null, provider?: string | null): AIProviderBrandMeta {
  const kind = normalizeAIModelBrand(model, provider)
  if (kind !== 'other') {
    return BRAND_META[kind]
  }
  const raw = (model || '').trim()
  return {
    ...BRAND_META.other,
    icon: 'mdi-creation-outline',
    label: raw || '—',
  }
}
