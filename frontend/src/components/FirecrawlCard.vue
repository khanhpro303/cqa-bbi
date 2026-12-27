<template>
  <v-card class="pa-6 mb-6" data-testid="firecrawl-card">
    <div class="text-subtitle-1 font-weight-bold mb-1">
      <v-icon start size="small">mdi-web</v-icon>
      {{ t('firecrawl_title') }}
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">{{ t('firecrawl_desc') }}</div>

    <v-alert v-if="state" :type="state.enabled ? 'success' : 'info'" variant="tonal" density="compact" class="mb-4">
      {{ t(state.enabled ? 'firecrawl_on' : 'firecrawl_off') }}
    </v-alert>
    <v-progress-linear v-if="operation === 'load'" indeterminate :aria-label="t('firecrawl_title')" />
    <v-alert v-else-if="!state" type="error" variant="tonal" density="compact" role="alert" data-testid="firecrawl-load-error">
      {{ t('firecrawl_load_failed') }}
      <v-btn type="button" variant="text" size="small" @click="load">{{ t('retry') }}</v-btn>
    </v-alert>

    <form v-if="state" @submit.prevent="save(false)">
      <v-text-field
        v-model="apiKey"
        :readonly="readonly"
        :label="t('dp_key')"
        :placeholder="state.has_key ? '••••••••' : ''"
        :hint="state.has_key ? t('dp_key_saved') : ''"
        :disabled="!!operation"
        persistent-hint
        type="password"
        autocomplete="new-password"
        density="compact"
        data-testid="firecrawl-key"
      />

      <ConnectionNotice :notice="notice" name="Firecrawl" :save-label="t('save')" class="mt-3" />

      <div v-if="!readonly" class="d-flex flex-wrap align-center ga-2 mt-4">
        <v-btn v-if="state.has_key" type="button" variant="text" color="error" :disabled="!!operation" :loading="operation === 'clear'" data-testid="firecrawl-clear" @click="save(true)">{{ t('dp_clear_key') }}</v-btn>
        <v-spacer />
        <span v-if="state.enabled && dirty" class="text-caption text-medium-emphasis" role="status" data-testid="firecrawl-save-first">{{ t('conn_save_before_test') }}</span>
        <v-btn type="button" variant="outlined" :loading="operation === 'test'" :disabled="!state.enabled || !!operation || dirty" data-testid="firecrawl-test" @click="test">{{ t('dp_test') }}</v-btn>
        <v-btn type="submit" color="primary" :loading="operation === 'save'" :disabled="!apiKey.trim() || !!operation">{{ t('save') }}</v-btn>
      </div>
    </form>

    <template v-if="state">
      <v-divider class="my-4" />
      <v-switch
        :model-value="state.assistants"
        :label="t('firecrawl_assistants')"
        :hint="t(state.enabled ? 'firecrawl_assistants_hint' : 'firecrawl_assistants_needs_key')"
        :disabled="readonly || !state.enabled || !!operation"
        :loading="operation === 'assistants'"
        persistent-hint
        color="primary"
        density="compact"
        data-testid="firecrawl-assistants"
        @update:model-value="letUse('assistants', !!$event)"
      />
      <v-switch
        class="mt-3"
        :model-value="state.app_chat"
        :label="t('firecrawl_app_chat')"
        :hint="t(state.enabled ? 'firecrawl_app_chat_hint' : 'firecrawl_assistants_needs_key')"
        :disabled="readonly || !state.enabled || !!operation"
        :loading="operation === 'app_chat'"
        persistent-hint
        color="primary"
        density="compact"
        data-testid="firecrawl-app-chat"
        @update:model-value="letUse('app_chat', !!$event)"
      />
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useConnectionNotice } from '../composables/connectionNotice'
import ConnectionNotice from './ConnectionNotice.vue'

interface FirecrawlState {
  has_key: boolean
  enabled: boolean
  /** Personal assistants may search the web with the key. */
  assistants: boolean
  /** So may the in-app chat. */
  app_chat: boolean
}

const props = defineProps<{ tenantId: string; readonly?: boolean }>()
const { t } = useI18n()
const endpoint = computed(() => `/tenants/${props.tenantId}/knowledge/firecrawl`)
const state = ref<FirecrawlState | null>(null)
const apiKey = ref('')
const operation = ref<'load' | 'save' | 'clear' | 'test' | 'assistants' | 'app_chat' | null>(null)
const { notice, dirty, markSaved, start: startRequest } = useConnectionNotice(() => [apiKey.value])
let version = 0

function apply(data: FirecrawlState) {
  state.value = data
  apiKey.value = ''
  markSaved(data.enabled)
}

async function load() {
  const request = ++version
  state.value = null
  apiKey.value = ''
  startRequest()
  operation.value = 'load'
  try {
    const { data } = await api.get<FirecrawlState>(endpoint.value)
    if (request === version) apply(data)
  } catch {
    // The card offers a retry while there is no state.
  } finally {
    if (request === version) operation.value = null
  }
}

async function save(clearKey: boolean) {
  if (props.readonly) return
  const key = apiKey.value.trim()
  if (operation.value || !state.value || (!clearKey && !key)) return
  const request = version
  operation.value = clearKey ? 'clear' : 'save'
  const saving = startRequest()
  try {
    const { data } = await api.put<FirecrawlState>(endpoint.value, clearKey ? { clear_key: true } : { api_key: key })
    if (request !== version) return
    apply(data)
    startRequest().saved()
  } catch {
    if (request === version) saving.saveFailed()
  } finally {
    if (request === version) operation.value = null
  }
}

async function letUse(who: 'assistants' | 'app_chat', on: boolean) {
  if (props.readonly || operation.value || !state.value?.enabled) return
  const request = version
  operation.value = who
  const saving = startRequest()
  try {
    const { data } = await api.put<FirecrawlState>(endpoint.value, { [who]: on })
    if (request !== version) return
    state.value = data
    startRequest().saved()
  } catch {
    if (request === version) saving.saveFailed()
  } finally {
    if (request === version) operation.value = null
  }
}

async function test() {
  if (props.readonly) return
  if (operation.value || !state.value?.enabled || dirty.value) return
  const request = version
  operation.value = 'test'
  const testing = startRequest()
  try {
    const { data } = await api.post<{ ok: boolean; message?: string }>(`${endpoint.value}/test`)
    if (request !== version) return
    if (data.ok) testing.passed()
    else testing.testFailed(data.message)
  } catch {
    if (request === version) testing.testFailed()
  } finally {
    if (request === version) operation.value = null
  }
}

watch(endpoint, load, { immediate: true })
</script>
