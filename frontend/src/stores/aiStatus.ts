import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import api from '../api'
import { useAuthStore } from './auth'

export type AIFailureKind = '' | 'refused' | 'quota' | 'busy' | 'model' | 'no_key' | 'timeout' | 'down' | 'network'
export interface AIModelStatus {
  provider: string
  model: string
  failures: number
  kind: AIFailureKind
  code: string
  task_label: string
  failing_since?: string | null
  last_error_at?: string | null
  last_ok_at?: string | null
  failing: boolean
  needs_person: boolean
}
export interface AIProviderStatus {
  provider: string
  state: 'error' | 'ok' | 'unknown' | 'no_key'
  models: AIModelStatus[]
}

/** How the last calls to each AI provider ended. Only for people who may see the AI configuration. */
export const useAIStatusStore = defineStore('aiStatus', () => {
  const auth = useAuthStore()
  const canView = computed(() => auth.canView('ai_configuration'))
  const tenantId = ref('')
  const providers = ref<AIProviderStatus[]>([])
  const failed = ref(false)
  const loaded = ref(false)
  const failing = computed(() => canView.value ? providers.value.filter(item => item.state === 'error') : [])
  let request = 0

  function clear(id = '') {
    request++
    tenantId.value = id
    providers.value = []
    failed.value = false
    loaded.value = false
  }

  async function refresh(id: string) {
    if (!id || !canView.value) return clear()
    if (id !== tenantId.value) clear(id)
    const attempt = ++request
    try {
      const { data } = await api.get<{ providers: AIProviderStatus[] }>(`/tenants/${id}/settings/ai/status`)
      if (attempt !== request) return
      providers.value = data?.providers ?? []
      failed.value = false
    } catch {
      // What was known stays on show: a failed poll says nothing about the providers.
      if (attempt !== request) return
      failed.value = true
    }
    loaded.value = true
  }

  return { canView, tenantId, providers, failing, failed, loaded, refresh, clear }
})

/** The failure that matters most of a provider: one a person must fix first. */
export function worstModel(item: AIProviderStatus): AIModelStatus | undefined {
  const models = item.models.filter(model => model.failing)
  return models.find(model => model.needs_person) ?? models[0]
}

export function causeKey(kind: string) {
  return `ais_cause_${kind || 'unknown'}`
}

export function fixKey(model: AIModelStatus) {
  return model.needs_person && model.kind ? `ais_fix_${model.kind}` : 'ais_fix_wait'
}
