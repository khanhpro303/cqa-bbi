<!-- What the assistant looked up on the way to an answer. -->
<template>
  <details v-if="steps.length" class="chat-steps" :open="live">
    <summary v-show="!live">{{ t('apc_steps', { n: steps.length }) }}<v-icon size="16" aria-hidden="true">mdi-chevron-down</v-icon></summary>
    <ol>
      <li v-for="(step, i) in steps" :key="i" :class="`is-${step.status}`">
        <v-icon size="16" aria-hidden="true">{{ icons[step.status] }}</v-icon>
        <v-icon v-if="chatToolLogo(step.tool)" class="step-logo" size="15" aria-hidden="true">{{ chatToolLogo(step.tool) }}</v-icon>
        <span>{{ chatToolLabel(step.tool, { t, te }) }}</span>
        <small>{{ t(`apc_step_${step.status}`) }}</small>
      </li>
    </ol>
  </details>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ChatStep } from './types'
import { chatToolLabel, chatToolLogo } from './words'

defineProps<{ steps: ChatStep[]; live?: boolean }>()
const { t, te } = useI18n()
const icons = { running: 'mdi-circle-slice-3', done: 'mdi-check-circle-outline', error: 'mdi-alert-circle-outline', waiting: 'mdi-hand-back-right-outline' }
</script>

<style scoped>
.chat-steps { font-size: 0.8125rem; color: var(--cqa-muted); }
summary { display: inline-flex; align-items: center; gap: 4px; min-height: 28px; border-radius: 8px; cursor: pointer; list-style: none; }
summary::-webkit-details-marker { display: none; }
summary:hover { color: rgb(var(--v-theme-on-surface)); }
summary:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
summary .v-icon { transition: transform 0.2s; }
[open] > summary .v-icon { transform: rotate(180deg); }
ol { display: grid; gap: 6px; margin: 2px 0 6px; padding: 0 0 0 10px; border-left: 2px solid var(--cqa-line); list-style: none; }
li { display: flex; align-items: center; gap: 7px; min-width: 0; animation: step-in 0.28s ease; }
li span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
li small { flex: none; opacity: 0.8; }
li .step-logo { flex: none; }
.is-done .v-icon:first-child { color: rgb(var(--v-theme-success)); }
.is-error .v-icon:first-child { color: rgb(var(--v-theme-error)); }
.is-waiting .v-icon:first-child { color: rgb(var(--v-theme-warning)); }
.is-running .v-icon:first-child { color: rgb(var(--v-theme-info)); animation: step-turn 1.1s linear infinite; }
@keyframes step-turn { to { transform: rotate(360deg); } }
@keyframes step-in { from { opacity: 0; transform: translateY(4px); } }
@media (pointer: coarse) { summary { min-height: 40px; } }
@media (prefers-reduced-motion: reduce) { li, .is-running .v-icon:first-child { animation: none; } }
</style>
