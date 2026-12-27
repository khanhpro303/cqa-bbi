<template>
  <v-dialog :model-value="modelValue" max-width="760" persistent scrollable @update:model-value="(open: boolean) => $emit('update:modelValue', open)">
    <v-card data-testid="session-review-dialog">
      <v-card-title class="d-flex align-center ga-2">
        <span class="text-h6">{{ $t('as_review_title', { n: sessions.length }) }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('as_close')" data-testid="session-review-close" @click="$emit('update:modelValue', false)" />
      </v-card-title>
      <v-card-text>
        <div v-if="loading" class="py-6 text-center text-medium-emphasis" role="status" data-testid="session-review-loading">
          <BotWaiting large>{{ $t('as_review_running') }}</BotWaiting>
        </div>
        <v-alert v-else-if="error" type="error" variant="tonal" density="compact" data-testid="session-review-error">
          {{ error }}
          <template #append><v-btn size="small" variant="text" @click="review">{{ $t('retry') }}</v-btn></template>
        </v-alert>
        <template v-else-if="report">
          <p v-if="report.summary" v-ascii-reveal="report.summary" class="text-body-1 mt-0 mb-4" data-testid="session-review-summary">{{ report.summary }}</p>
          <v-alert v-if="!report.findings.length" type="success" variant="tonal" density="compact" data-testid="session-review-none">{{ $t('as_review_none') }}</v-alert>
          <section v-for="(finding, index) in report.findings" :key="index" v-ascii-reveal class="sr-finding" :data-testid="`session-review-finding-${index}`">
            <div class="d-flex align-center flex-wrap ga-2 mb-1">
              <v-chip size="small" variant="tonal" color="primary">{{ causeLabel(finding.cause) }}</v-chip>
              <h4 class="sr-title">{{ finding.title }}</h4>
            </div>
            <p v-if="finding.detail" class="text-body-2 mt-0 mb-2">{{ finding.detail }}</p>
            <p v-if="finding.fix" class="text-body-2 mt-0 mb-2"><strong>{{ $t('as_review_fix') }}</strong> {{ finding.fix }}</p>
            <div v-if="finding.rule" class="sr-rule mb-2" :data-testid="`session-review-rule-${index}`">
              <div class="d-flex align-center ga-2">
                <strong class="flex-grow-1">{{ finding.rule.title }}</strong>
                <v-btn size="small" variant="text" prepend-icon="mdi-content-copy" :data-testid="`session-review-copy-${index}`" @click="copy(finding.rule)">{{ $t('as_review_copy') }}</v-btn>
              </div>
              <div class="sr-rule-text">{{ finding.rule.text }}</div>
            </div>
            <div class="d-flex flex-wrap ga-1">
              <v-chip v-for="id in finding.runs" :key="id" size="small" variant="outlined" prepend-icon="mdi-text-box-search-outline" @click="open(id)">
                <span class="sr-run">{{ titleOf(id) }}</span>
              </v-chip>
            </div>
          </section>
          <div class="text-caption text-medium-emphasis mt-4">
            {{ $t('as_review_note') }}
            <router-link v-if="canEditRules && hasRule" :to="`/${tenantId}/ai-engines?section=prompts`" data-testid="session-review-rules-link">{{ $t('as_review_open_rules') }}</router-link>
          </div>
        </template>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import BotWaiting from '../BotWaiting.vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { AgentSession, ReviewReport, ReviewRule } from './types'
import { vAsciiReveal } from '../../utils/asciiReveal'

// Has the workspace's AI read the picked sessions and shows what it found.
// Nothing is saved: a manager copies a suggested rule into the rule editor.
const props = defineProps<{
  modelValue: boolean
  tenantId: string
  sessions: Pick<AgentSession, 'id' | 'title'>[]
  canEditRules?: boolean
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', open: boolean): void
  (event: 'open', id: string): void
  (event: 'notify', text: string, color?: string): void
}>()
const { t, te } = useI18n()

// Longer than the server's own limit (agentreview.Timeout), under the proxy's.
const REVIEW_TIMEOUT_MS = 270_000

const loading = ref(false)
const error = ref('')
const report = ref<ReviewReport | null>(null)
let request: AbortController | undefined

const hasRule = computed(() => !!report.value?.findings.some(finding => finding.rule))

async function review() {
  request?.abort()
  const current = new AbortController()
  request = current
  loading.value = true
  error.value = ''
  report.value = null
  try {
    const { data } = await api.post<ReviewReport>(`/tenants/${props.tenantId}/agent-sessions/review`,
      { ids: props.sessions.map(session => session.id) }, { signal: current.signal, timeout: REVIEW_TIMEOUT_MS })
    if (current !== request) return
    report.value = { summary: data?.summary || '', findings: Array.isArray(data?.findings) ? data.findings : [] }
  } catch (cause) {
    if (current !== request) return
    const code = (cause as { response?: { data?: { error?: string } } })?.response?.data?.error || ''
    const key = `as_review_err_${code}`
    error.value = code && te(key) ? t(key) : t('as_review_failed')
  } finally {
    if (current === request) loading.value = false
  }
}

function stop() {
  request?.abort()
  request = undefined
}

function causeLabel(cause: string): string {
  const key = `as_review_cause_${cause}`
  return te(key) ? t(key) : t('as_review_cause_other')
}

function titleOf(id: string): string {
  return props.sessions.find(session => session.id === id)?.title || id
}

function open(id: string) {
  emit('open', id)
  emit('update:modelValue', false)
}

async function copy(rule: ReviewRule) {
  try {
    await navigator.clipboard.writeText(`${rule.title}\n${rule.text}`)
    emit('notify', t('as_review_copied'), 'success')
  } catch {
    emit('notify', t('as_review_copy_failed'), 'error')
  }
}

watch(() => props.modelValue, opened => { if (opened) void review(); else stop() }, { immediate: true })
onBeforeUnmount(stop)

defineExpose({ loading, error, report, review, copy, open })
</script>

<style scoped>
.sr-finding { padding: 14px 0; border-top: 1px solid rgba(var(--v-theme-on-surface), 0.12); }
.sr-title { margin: 0; font-size: 15px; font-weight: 600; line-height: 1.4; }
.sr-rule { padding: 8px 12px; border-radius: 8px; background: rgba(var(--v-theme-on-surface), 0.05); font-size: 14px; }
.sr-rule-text { white-space: pre-wrap; overflow-wrap: anywhere; }
.sr-run { max-width: 280px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
