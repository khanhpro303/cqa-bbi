<template>
  <!-- The user's request: a prompt bubble, like a terminal agent's input line -->
  <div v-if="event.kind === 'request'" class="ev ev-request" data-testid="ev-request">
    <span class="ev-prompt">›</span>
    <div class="ev-request-body">
      <div class="ev-text">{{ event.text }}</div>
      <a v-if="entryURL" :href="entryURL" target="_blank" rel="noopener noreferrer" class="ev-link text-caption">
        <v-icon size="12">mdi-web</v-icon> {{ entryURL }}
      </a>
    </div>
  </div>

  <div v-else class="ev" :class="[`ev-${event.kind}`, { 'ev-nested': nested }]" :data-testid="`ev-${event.kind}`">
    <span class="ev-dot" :class="dotClass">{{ event.kind === 'thinking' ? '✻' : '⏺' }}</span>
    <div class="ev-body">
      <!-- Tool call: label, call signature, duration; result folded under ⎿ -->
      <template v-if="event.kind === 'tool'">
        <button type="button" class="ev-head" :aria-expanded="open" @click="toggle">
          <span class="ev-title">{{ toolLabel(event.tool, tr) }}</span>
          <code class="ev-call">{{ event.tool }}<template v-if="args">({{ args }})</template></code>
          <span v-if="event.status && event.status !== 'ok'" class="ev-state" :class="`text-${color}`">{{ toolStatus }}</span>
          <span class="ev-meta">{{ formatDuration(event.duration_ms) }}</span>
          <v-icon v-if="expandable" size="14" class="ev-chevron">{{ open ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
        </button>
        <div v-if="resultPreview && !open" class="ev-result"><span class="ev-elbow">⎿</span><span class="ev-preview">{{ resultPreview }}</span></div>
      </template>

      <!-- Approval request or decision -->
      <template v-else-if="event.kind === 'approval'">
        <button type="button" class="ev-head" :aria-expanded="open" @click="toggle">
          <span class="ev-title">{{ eventTitle(event, tr) }}</span>
          <span v-if="event.tool" class="ev-subtitle">{{ toolLabel(event.tool, tr) }}</span>
          <code v-if="event.tool" class="ev-call">{{ event.tool }}</code>
          <v-icon v-if="expandable" size="14" class="ev-chevron">{{ open ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
        </button>
        <div v-if="event.output" class="ev-result"><span class="ev-elbow">⎿</span><span>{{ $t(event.tool === 'browser_navigate' ? 'as_approval_website' : 'as_approval_target') }}: <strong>{{ event.output }}</strong></span></div>
      </template>

      <!-- Thinking: the model's reasoning text, folded after a few lines -->
      <template v-else-if="event.kind === 'thinking'">
        <div class="ev-text ev-muted" :class="{ 'ev-clamp': !open && long }">{{ event.text }}</div>
        <button v-if="long" type="button" class="ev-more" @click="toggle">{{ open ? $t('as_show_less') : $t('as_show_more') }}</button>
      </template>

      <!-- Artifact: what the agent made, opened in the side panel -->
      <template v-else-if="event.kind === 'artifact'">
        <button
          v-if="artifact"
          type="button"
          class="ev-art"
          :class="{ 'ev-art--open': isOpenArtifact }"
          :aria-label="$t('art_open_named', { name: artifact.name })"
          :data-testid="`ev-artifact-${artifact.id}`"
          @click="openArtifact"
        >
          <v-icon size="20" color="primary">{{ artifactIcon(artifact) }}</v-icon>
          <span class="ev-art-body">
            <span class="ev-art-name">{{ artifact.name }}</span>
            <span class="ev-art-meta">{{ $t(kindKey(artifact)) }}<template v-if="artifact.size"> · {{ formatSize(artifact.size) }}</template></span>
          </span>
          <span class="ev-art-open">{{ $t('art_open') }}<v-icon size="14">mdi-arrow-expand-right</v-icon></span>
        </button>
        <div v-else class="ev-text ev-muted">{{ event.name }}</div>
      </template>

      <!-- Final answer -->
      <template v-else-if="event.kind === 'answer'">
        <div v-ascii-reveal class="ev-text ev-answer-text">{{ event.text }}</div>
      </template>

      <!-- Everything else: plan, check, status, error -->
      <template v-else>
        <button type="button" class="ev-head" :class="{ 'ev-static': !expandable }" :aria-expanded="open" @click="toggle">
          <span class="ev-title">{{ eventTitle(event, tr) }}</span>
          <span v-if="checkSource" class="ev-subtitle">{{ checkSource }}</span>
          <v-icon v-if="expandable" size="14" class="ev-chevron">{{ open ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
        </button>
        <div v-if="lineText" class="ev-result"><span class="ev-elbow">⎿</span><span class="ev-preview">{{ lineText }}</span></div>
      </template>

      <div v-if="open && expandable" class="ev-detail">
        <template v-if="event.kind === 'plan' && planGoals.length">
          <ol class="ev-plan-list">
            <li v-for="(goal, i) in planGoals" :key="i">{{ goal }}</li>
          </ol>
        </template>
        <template v-else>
          <div v-if="event.kind === 'approval' && event.text" class="ev-detail-label">{{ $t('as_approval_at') }}
            <a :href="event.text" target="_blank" rel="noopener noreferrer" class="ev-link">{{ event.text }}</a>
          </div>
          <template v-if="inputText">
            <div class="ev-detail-label">{{ $t('as_input') }}</div>
            <pre class="ev-pre">{{ inputText }}</pre>
          </template>
          <template v-if="outputText">
            <div class="ev-detail-label">{{ $t('as_output') }}</div>
            <pre class="ev-pre">{{ outputText }}</pre>
          </template>
        </template>
      </div>
    </div>
    <span class="ev-time">{{ clockTime(event.at, locale) }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type { SessionEvent } from './types'
import { useArtifactPanelStore, type ArtifactRef } from '../../stores/artifactPanel'
import { artifactIcon, artifactOfEvent, formatSize, kindKey } from '../artifacts/artifactKinds'
import {
  argsPreview, clockTime, errorLabel, eventColor, eventTitle, formatDuration, isLong, pretty, previewText, toolLabel,
  type Translator,
} from './sessionFormat'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{
  event: SessionEvent
  tr: Translator
  locale: string
  nested?: boolean
  tenantId?: string
  artifacts?: ArtifactRef[]
}>()

const open = ref(false)
const event = computed(() => props.event)
const color = computed(() => eventColor(props.event))
const dotClass = computed(() => color.value === 'on-surface' ? '' : `text-${color.value}`)
const args = computed(() => argsPreview(props.event.input))
const inputText = computed(() => props.event.kind === 'plan' ? '' : pretty(props.event.input))
const outputText = computed(() => pretty(props.event.output))
const resultPreview = computed(() => props.event.output ? previewText(props.event.output) : '')
const long = computed(() => isLong(props.event.text || '', 3, 360))
const planGoals = computed(() => Array.isArray(props.event.input)
  ? (props.event.input as Array<{ goal?: string }>).map(row => row?.goal || '').filter(Boolean)
  : [])
const toolStatus = computed(() => {
  const key = `as_ev_tool_status_${props.event.status}`
  return props.tr.te(key) ? props.tr.t(key) : props.event.status || ''
})
const entryURL = computed(() => {
  const input = props.event.input as { entry_url?: string } | undefined
  return typeof input?.entry_url === 'string' ? input.entry_url : ''
})
const checkSource = computed(() => {
  if (props.event.kind !== 'check' || !props.event.name?.startsWith('verified_')) return ''
  const key = `as_ev_${props.event.name}`
  return props.tr.te(key) ? props.tr.t(key) : ''
})
// The ⎿ line for plan/check/status/error rows.
const lineText = computed(() => {
  const e = props.event
  if (e.kind === 'error') return e.text || ''
  if (e.kind === 'status' && (e.name === 'failed' || e.name === 'needs_review')) return errorLabel(e.text, props.tr)
  if (e.kind === 'check' && !props.nested) return e.text || ''
  if (e.kind === 'status') return e.text || ''
  return ''
})
const expandable = computed(() => {
  const e = props.event
  if (e.kind === 'plan') return planGoals.value.length > 0
  if (e.kind === 'thinking' || e.kind === 'answer' || e.kind === 'artifact') return false
  if (e.kind === 'approval') return !!(inputText.value || e.text)
  return !!(inputText.value || outputText.value)
})

const artifact = computed(() => props.tenantId ? artifactOfEvent(props.event, props.tenantId) : null)
// The store is reached on use, so a row renders without the app's stores.
const panel = computed(() => artifact.value ? useArtifactPanelStore() : null)
const isOpenArtifact = computed(() => !!artifact.value && panel.value?.activeId === artifact.value.id)

function openArtifact() {
  if (artifact.value && panel.value) panel.value.open(artifact.value, props.artifacts || [])
}

function toggle() {
  if (expandable.value || props.event.kind === 'thinking') open.value = !open.value
}
</script>

<style scoped>
.ev {
  display: grid;
  grid-template-columns: 16px minmax(0, 1fr) auto;
  column-gap: 8px;
  align-items: start;
  padding: 3px 0;
  font-size: 13.5px;
  line-height: 1.55;
}
.ev-dot {
  font-size: 11px;
  line-height: 21px;
  text-align: center;
  user-select: none;
}
.ev-body { min-width: 0; }
.ev-head {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 2px 8px;
  width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.ev-static { cursor: default; }
.ev-title { font-weight: 600; }
.ev-subtitle { color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.ev-call {
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12.5px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  overflow-wrap: anywhere;
}
.ev-state { font-size: 12px; font-weight: 600; }
.ev-meta, .ev-time {
  font-size: 11.5px;
  color: rgba(var(--v-theme-on-surface), var(--v-disabled-opacity));
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.ev-meta { margin-left: auto; }
.ev-time { line-height: 21px; }
.ev-chevron { align-self: center; opacity: .6; }
.ev-result {
  display: flex;
  gap: 6px;
  margin-top: 1px;
  font-size: 12.5px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}
.ev-elbow { flex: none; opacity: .7; font-family: ui-monospace, Menlo, Consolas, monospace; }
.ev-preview {
  min-width: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
}
.ev-text { white-space: pre-wrap; overflow-wrap: anywhere; }
.ev-muted { font-style: italic; color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); }
.ev-clamp {
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
}
.ev-more {
  padding: 0;
  border: 0;
  background: none;
  font: inherit;
  font-size: 12px;
  color: rgb(var(--v-theme-primary));
  cursor: pointer;
}
.ev-answer-text { font-size: 14px; }
.ev-art {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  max-width: 460px;
  margin: 2px 0;
  padding: 8px 12px;
  border-radius: 10px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
  background: rgb(var(--v-theme-surface));
  text-align: left;
  cursor: pointer;
  transition: border-color .15s, background-color .15s;
}
.ev-art:hover, .ev-art:focus-visible { border-color: rgba(var(--v-theme-primary), 0.6); background: rgba(var(--v-theme-primary), 0.03); }
.ev-art--open { border-color: rgb(var(--v-theme-primary)); }
.ev-art-body { display: flex; flex-direction: column; min-width: 0; flex: 1; }
.ev-art-name { font-weight: 600; font-size: 13.5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.ev-art-meta { font-size: 12px; color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity)); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.ev-art-open {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  font-size: 12px;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
  white-space: nowrap;
}
.ev-request {
  display: flex;
  gap: 8px;
  margin: 2px 0 8px;
  padding: 10px 12px;
  border-radius: 10px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
  font-size: 14px;
}
.ev-request-body { min-width: 0; display: flex; flex-direction: column; gap: 4px; }
.ev-prompt {
  font-family: ui-monospace, Menlo, Consolas, monospace;
  font-weight: 700;
  color: rgb(var(--v-theme-primary));
}
.ev-link { color: rgb(var(--v-theme-primary)); text-decoration: none; overflow-wrap: anywhere; }
.ev-link:hover { text-decoration: underline; }
.ev-answer { margin-top: 6px; }
.ev-error .ev-title { color: rgb(var(--v-theme-error)); }
.ev-status .ev-title, .ev-plan .ev-title { font-weight: 500; }
.ev-detail {
  margin: 6px 0 4px;
  padding: 8px 10px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.04);
  border: 1px solid rgba(var(--v-theme-on-surface), 0.07);
}
.ev-detail-label {
  font-size: 11px;
  font-weight: 600;
  letter-spacing: .02em;
  text-transform: uppercase;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  margin: 4px 0 2px;
}
.ev-pre {
  max-height: 260px;
  overflow: auto;
  margin: 0;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.ev-plan-list { margin: 0; padding-left: 20px; }
</style>
