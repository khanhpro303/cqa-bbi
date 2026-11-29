export type AIProviderBrandKind = 'claude' | 'gemini' | 'openai' | 'openrouter' | '9router' | 'other'

export const CLAUDE_LOGO_URL = '/assets/brand/claude-logo.svg'
export const GEMINI_LOGO_URL = '/assets/brand/gemini-logo.svg'
export const OPENAI_LOGO_URL = '/assets/brand/openai-logo.svg'
export const OPENROUTER_LOGO_URL = '/assets/brand/openrouter-logo.svg'
export const NINE_ROUTER_LOGO_URL = '/assets/brand/9router-logo.svg'

export interface AIProviderBrandMeta {
  kind: AIProviderBrandKind
  label: string
  color: string
  logoUrl?: string
  icon?: string
  shape: 'rounded' | 'mark'
  framed?: boolean
}

const BRAND_META: Record<AIProviderBrandKind, AIProviderBrandMeta> = {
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
  other: {
    kind: 'other',
    label: 'AI',
    color: 'grey',
    icon: 'mdi-robot-outline',
    shape: 'mark',
  },
}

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
