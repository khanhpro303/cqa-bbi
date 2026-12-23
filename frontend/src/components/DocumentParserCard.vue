<template>
  <v-card class="pa-6 mb-6" data-testid="document-parser">
    <div class="text-subtitle-1 font-weight-bold mb-1">
      <v-icon start size="small">mdi-file-search-outline</v-icon>
      {{ t('dp_title') }}
    </div>
    <div class="text-body-2 text-medium-emphasis mb-4">{{ t('dp_desc') }}</div>

    <v-progress-linear v-if="operation === 'load'" indeterminate :aria-label="t('dp_title')" />
    <v-alert v-else-if="!state" type="error" variant="tonal" density="compact" role="alert" data-testid="dp-load-error">
      {{ t('dp_load_failed') }}
      <v-btn variant="text" size="small" @click="load">{{ t('retry') }}</v-btn>
    </v-alert>

    <template v-if="state">
      <v-alert :type="state.enabled ? 'success' : 'info'" variant="tonal" density="compact" class="mb-4" data-testid="dp-state">
        {{ state.enabled ? t('dp_on') : t('dp_off') }}
        <span v-if="state.env_configured"> {{ t('dp_env') }}</span>
      </v-alert>

      <v-row dense>
        <v-col cols="12" md="7">
          <v-text-field :readonly="readonly" :disabled="!!operation" v-model="form.api_url" :label="t('dp_url')" :placeholder="state.default_api_url" :hint="t('dp_url_hint')" persistent-hint density="compact" />
        </v-col>
        <v-col cols="12" md="5">
          <v-text-field
            :readonly="readonly" :disabled="!!operation" v-model="form.api_key"
            :label="t('dp_key')"
            :placeholder="state.has_key ? '••••••••' : ''"
            :hint="state.has_key ? t('dp_key_saved') : ''"
            persistent-hint
            type="password"
            autocomplete="new-password"
            density="compact"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-select :readonly="readonly" :disabled="!!operation" v-model="form.strategy" :items="strategies" :label="t('dp_strategy')" density="compact" :hint="t('dp_strategy_hint')" persistent-hint />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field :readonly="readonly" :disabled="!!operation" v-model="form.languages" :label="t('dp_languages')" placeholder="vie,eng" density="compact" :hint="t('dp_languages_hint')" persistent-hint />
        </v-col>
      </v-row>

      <ConnectionNotice :notice="notice" name="Unstructured" :save-label="t('save')" class="mt-3" />

      <div v-if="!readonly" class="d-flex flex-wrap align-center ga-2 mt-4">
        <v-btn v-if="state.has_key" variant="text" color="error" :loading="operation === 'clear'" :disabled="!!operation" @click="save(true)">{{ t('dp_clear_key') }}</v-btn>
        <v-spacer />
        <span v-if="dirty && state.enabled" class="text-caption text-medium-emphasis" role="status" data-testid="dp-save-first">{{ t('conn_save_before_test') }}</span>
        <v-btn variant="outlined" :loading="operation === 'test'" :disabled="!state.enabled || dirty || !!operation" data-testid="dp-test" @click="test">{{ t('dp_test') }}</v-btn>
        <v-btn color="primary" :loading="operation === 'save'" :disabled="!!operation" @click="save(false)">{{ t('save') }}</v-btn>
      </div>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useConnectionNotice } from '../composables/connectionNotice'
import ConnectionNotice from './ConnectionNotice.vue'

const props = defineProps<{ tenantId: string; readonly?: boolean }>()
const { t } = useI18n()

interface ParserState {
  api_url: string
  default_api_url: string
  strategy: string
  languages: string
  has_key: boolean
  env_configured: boolean
  enabled: boolean
}

const state = ref<ParserState | null>(null)
const form = ref({ api_url: '', api_key: '', strategy: 'auto', languages: 'vie,eng' })
const strategies = [
  { title: 'auto', value: 'auto' },
  { title: 'hi_res', value: 'hi_res' },
  { title: 'fast', value: 'fast' },
  { title: 'ocr_only', value: 'ocr_only' },
]
const operation = ref<'load' | 'save' | 'clear' | 'test' | null>(null)
const { notice, dirty, markSaved, start: startRequest } = useConnectionNotice(() => Object.values(form.value))

function apply(data: ParserState) {
  state.value = data
  form.value = { api_url: data.api_url || '', api_key: '', strategy: data.strategy || 'auto', languages: data.languages || 'vie,eng' }
  markSaved(data.enabled)
}

async function load() {
  operation.value = 'load'
  try {
    const { data } = await api.get<ParserState>(`/tenants/${props.tenantId}/knowledge/parser`)
    apply(data)
  } catch {
    state.value = null
  } finally {
    operation.value = null
  }
}

async function save(clearKey: boolean) {
  if (props.readonly || operation.value) return
  operation.value = clearKey ? 'clear' : 'save'
  const request = startRequest()
  try {
    const { data } = await api.put<ParserState>(`/tenants/${props.tenantId}/knowledge/parser`, { ...form.value, clear_key: clearKey })
    apply(data)
    startRequest().saved()
  } catch (e: any) {
    request.saveFailed(e?.response?.data?.message)
  } finally {
    operation.value = null
  }
}

// The server tests the saved connection, so edits have to be saved first.
async function test() {
  if (props.readonly || operation.value || dirty.value) return
  operation.value = 'test'
  const request = startRequest()
  try {
    const { data } = await api.post<{ ok: boolean; message?: string }>(`/tenants/${props.tenantId}/knowledge/parser/test`)
    if (data.ok) request.passed()
    else request.testFailed(data.message)
  } catch (e: any) {
    request.testFailed(e?.response?.data?.message)
  } finally {
    operation.value = null
  }
}

onMounted(load)
defineExpose({ load, save, test, form, state, notice })
</script>
