<!-- How the team handled the last message: who was chosen and why, what it cost and which tools ran. -->
<template>
  <div class="team-turn" data-testid="test-result">
    <div class="d-flex flex-wrap align-center ga-2">
      <span class="text-body-2 text-medium-emphasis">{{ $t('ag_test_answered_by') }}</span>
      <v-chip color="primary" variant="flat" size="small" data-testid="test-agent">{{ result.agent?.name }}</v-chip>
      <span class="field-hint">{{ reasonText(result.reason) }}</span>
    </div>
    <div v-if="result.router_reason" v-ascii-reveal.chat="result" class="router-reason text-body-2 mt-3" data-testid="test-router-reason">“{{ result.router_reason }}”</div>
    <div class="field-hint mt-2">
      {{ $t('ag_test_candidates') }}: {{ (result.candidates || []).map(c => c.name).join(', ') }}
    </div>
    <template v-if="result.reply !== undefined">
      <div v-if="result.usage" class="d-flex align-center flex-wrap ga-1 field-hint tabular mt-2">
        <span v-if="result.usage.provider" class="d-inline-flex align-center ga-1">
          <AIProviderIcon :provider="result.usage.provider" :size="14" variant="mark" />
          <span>{{ result.usage.provider }}</span>
        </span>
        <span v-if="result.usage.provider && (result.usage.model || result.runtime)">{{ ' / ' }}</span>
        <span class="d-inline-flex align-center ga-1">
          <AIModelIcon v-if="result.usage.model" :model="result.usage.model" :provider="result.usage.provider" :size="14" />
          <span>{{ result.usage.model || result.runtime }}</span>
        </span>
        <span>{{ ' · ' }}{{ result.usage.input_tokens + result.usage.output_tokens }} tokens{{ result.usage.estimated ? ` (${$t('ag_test_estimated')})` : '' }}</span>
        <span v-if="result.usage.cost_source === 'unavailable'" data-testid="test-cost-unavailable">· {{ $t('ag_test_cost_unavailable') }}</span>
        <span v-else>· ${{ result.usage.cost_usd.toFixed(4) }}{{ result.usage.cost_source === 'estimated' ? ` (${$t('ag_test_estimated')})` : '' }}</span>
      </div>
      <div v-if="result.meter" class="field-hint tabular mt-2" data-testid="test-meter">
        <div>{{ $t(result.meter.feedback ? 'ag_test_meter_feedback' : 'ag_test_meter_baseline', {
          seconds: (result.meter.elapsed_ms / 1000).toFixed(2),
          rounds: result.meter.model_rounds,
          calls: result.meter.tool_calls,
          limit: result.meter.tool_call_limit,
        }) }}</div>
        <span v-if="result.meter.last_input_tokens">
          {{ $t('ag_test_meter_last_input', { tokens: result.meter.last_input_tokens }) }}
        </span>
        <span v-if="result.meter.usage_rounds > 0 && result.meter.usage_rounds < result.meter.model_rounds" class="d-block">
          {{ $t('ag_test_meter_partial_usage') }}
        </span>
      </div>
    </template>
    <div v-if="result.tool_calls" class="test-trace mt-3" data-testid="test-tool-calls">
      <v-divider class="mb-3" />
      <div class="text-body-2 font-weight-medium">{{ $t('ag_test_tool_calls') }}</div>
      <div v-if="!result.tool_calls.length" class="field-hint mt-1">{{ $t('ag_test_tool_calls_empty') }}</div>
      <ul v-else class="tool-call-list mt-1">
        <li v-for="(call, index) in result.tool_calls" :key="index" class="py-1">
          <code class="text-body-2">{{ call.name }}</code>
          <span class="field-hint ms-2">{{ $t(`ag_test_tool_${call.status}`) }}</span>
          <div v-if="call.skus?.length" class="field-hint">{{ $t('ag_test_tool_skus', { skus: call.skus.join(', ') }) }}</div>
        </li>
      </ul>
    </div>
  </div>
</template>

<script setup lang="ts">
import AIModelIcon from '../AIModelIcon.vue'
import AIProviderIcon from '../AIProviderIcon.vue'
import { vAsciiReveal } from '../../utils/asciiReveal'
import type { ConsoleResult } from './teamResult'

defineProps<{ result: ConsoleResult, reasonText: (reason?: string) => string }>()
</script>

<style scoped>
.team-turn { overflow-wrap: anywhere; }
.field-hint { font-size: 0.75rem; line-height: 1.45; color: rgba(var(--v-theme-on-surface), 0.62); }
.router-reason { border-left: 3px solid rgba(var(--v-theme-primary), 0.4); padding-left: 10px; color: rgba(var(--v-theme-on-surface), 0.82); }
.tabular { font-variant-numeric: tabular-nums; }
.tool-call-list { list-style: none; padding: 0; }
</style>
