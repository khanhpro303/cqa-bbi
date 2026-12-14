<template>
  <section
    class="internbot-caps"
    :class="{ 'internbot-caps--open': expanded }"
    data-testid="internbot-capabilities"
  >
    <button
      type="button"
      class="internbot-caps-trigger"
      :aria-expanded="expanded"
      :aria-controls="bodyId"
      data-testid="internbot-caps-toggle"
      @click="toggle"
    >
      <span class="internbot-caps-trigger-icon" aria-hidden="true">
        <v-icon size="17" color="primary">mdi-robot-outline</v-icon>
      </span>
      <span class="internbot-caps-trigger-text">{{ $t('internbot_caps_title') }}</span>
      <v-progress-circular
        v-if="loading"
        indeterminate
        size="14"
        width="2"
        color="primary"
        class="internbot-caps-spinner"
        aria-hidden="true"
      />
      <span class="internbot-caps-chevron-wrap" aria-hidden="true">
        <v-icon size="18" class="internbot-caps-chevron">mdi-chevron-down</v-icon>
      </span>
    </button>

    <div
      :id="bodyId"
      class="internbot-caps-collapse"
      :aria-hidden="!expanded"
      :inert="!expanded"
    >
      <div class="internbot-caps-collapse-inner">
        <div class="internbot-caps-body">
          <div class="internbot-caps-intro">
            <v-icon size="16" color="primary" class="internbot-caps-intro-icon" aria-hidden="true">mdi-shield-check-outline</v-icon>
            <p class="internbot-caps-intro-text">{{ $t('internbot_caps_intro') }}</p>
          </div>

          <div v-if="loading" class="internbot-caps-loading text-caption text-medium-emphasis" role="status">
            <v-progress-circular indeterminate size="14" width="2" color="primary" aria-hidden="true" />
            <span>{{ $t('loading') }}</span>
          </div>

          <v-alert v-else-if="failed" type="warning" variant="tonal" density="compact" rounded="lg">
            {{ $t('internbot_caps_unavailable') }}
            <template #append>
              <v-btn size="small" variant="text" @click="load">{{ $t('internbot_caps_retry') }}</v-btn>
            </template>
          </v-alert>

          <div v-else-if="caps" class="internbot-caps-sections">
            <div v-if="caps.agents_enabled" class="internbot-caps-agents-note">
              <v-icon size="15" color="info" class="flex-shrink-0" aria-hidden="true">mdi-account-group-outline</v-icon>
              <span>{{ $t('internbot_caps_agents_on') }}</span>
            </div>

            <section
              v-for="section in audiences"
              :key="section.key"
              class="internbot-caps-section"
              :data-testid="`internbot-caps-${section.key}`"
            >
              <div class="internbot-caps-section-head">
                <v-icon size="16" :color="section.iconColor" class="internbot-caps-section-icon" aria-hidden="true">{{ section.icon }}</v-icon>
                <div class="internbot-caps-section-meta">
                  <div class="internbot-caps-section-title">{{ $t(section.title) }}</div>
                  <div class="internbot-caps-section-hint">{{ $t(section.hint) }}</div>
                </div>
              </div>

              <div v-if="section.audience.status !== 'ready'" class="internbot-caps-status" data-testid="internbot-caps-status">
                <v-icon size="14" color="warning" class="internbot-caps-status-icon" aria-hidden="true">mdi-alert-circle-outline</v-icon>
                <span>{{ $t(`internbot_caps_status_${section.audience.status}`) }}</span>
              </div>

              <div v-if="section.audience.tools.length" class="internbot-caps-tools">
                <span
                  v-for="name in section.audience.tools"
                  :key="name"
                  class="internbot-caps-tool"
                  :data-testid="`internbot-cap-${section.key}-${name}`"
                >
                  <v-icon size="14" color="success" class="internbot-caps-tool-icon" aria-hidden="true">mdi-check</v-icon>
                  <span class="internbot-caps-tool-label">{{ toolLabel(name) }}</span>
                  <ToolHelp :name="name" />
                </span>
              </div>

              <div v-if="section.audience.agents.length" class="internbot-caps-agents-list">
                {{ $t('internbot_caps_agents', { agents: section.audience.agents.join(', ') }) }}
              </div>
            </section>

            <section v-if="caps.simulated?.length" class="internbot-caps-section" data-testid="internbot-caps-simulated">
              <div class="internbot-caps-section-head">
                <v-icon size="16" color="info" class="internbot-caps-section-icon" aria-hidden="true">mdi-flask-outline</v-icon>
                <div class="internbot-caps-section-meta">
                  <div class="internbot-caps-section-title">{{ $t('internbot_caps_simulated_title') }}</div>
                  <div class="internbot-caps-section-hint">{{ $t('internbot_caps_simulated_hint') }}</div>
                </div>
              </div>
              <div class="internbot-caps-tools">
                <span v-for="name in caps.simulated" :key="name" class="internbot-caps-tool internbot-caps-tool--sim" :data-testid="`internbot-cap-simulated-${name}`">
                  <span class="internbot-caps-tool-label">{{ toolLabel(name) }}</span>
                  <ToolHelp :name="name" />
                </span>
              </div>
            </section>

            <section v-if="caps.blocked.length" class="internbot-caps-section internbot-caps-section--muted" data-testid="internbot-caps-blocked">
              <div class="internbot-caps-section-head">
                <v-icon size="16" color="error" class="internbot-caps-section-icon" aria-hidden="true">mdi-minus-circle-outline</v-icon>
                <div class="internbot-caps-section-meta">
                  <div class="internbot-caps-section-title">{{ $t('internbot_caps_blocked_title') }}</div>
                </div>
              </div>

              <div v-for="group in blockedGroups" :key="group.reason" class="internbot-caps-blocked-group">
                <div class="internbot-caps-section-hint mb-1">{{ $t(`internbot_caps_blocked_${group.reason}`) }}</div>
                <div class="internbot-caps-tools">
                  <span
                    v-for="name in group.names"
                    :key="name"
                    class="internbot-caps-tool internbot-caps-tool--off"
                    :data-testid="`internbot-cap-blocked-${name}`"
                  >
                    <v-icon size="14" class="internbot-caps-tool-icon" aria-hidden="true">mdi-close</v-icon>
                    <span class="internbot-caps-tool-label">{{ toolLabel(name) }}</span>
                    <ToolHelp :name="name" />
                  </span>
                </div>
              </div>
            </section>

            <section class="internbot-caps-section">
              <div class="internbot-caps-section-head">
                <v-icon size="16" color="info" class="internbot-caps-section-icon" aria-hidden="true">mdi-swap-horizontal</v-icon>
                <div class="internbot-caps-section-meta">
                  <div class="internbot-caps-section-title">{{ $t('internbot_caps_vs_chatbot_title') }}</div>
                </div>
              </div>
              <ul class="internbot-caps-list">
                <li>{{ $t('internbot_caps_vs_chatbot_draft') }}</li>
                <li>{{ $t('internbot_caps_vs_chatbot_staff') }}</li>
                <li>{{ $t('internbot_caps_vs_chatbot_crm_group') }}</li>
                <li>{{ $t('internbot_caps_vs_chatbot_memory') }}</li>
                <li>{{ $t(caps.simulated?.length ? 'internbot_caps_vs_chatbot_simulated' : 'internbot_caps_vs_chatbot_handover') }}</li>
              </ul>
            </section>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import ToolHelp from '../ai-agents/ToolHelp.vue'
import { toolLabelKey } from '../ai-agents/agentRules'
import { useChannelStore, type InternbotCapabilities } from '../../stores/channels'

// PersonalZaloInternbotCapabilities tells the owner, in plain words, what
// Internbot can look up on this channel. The lists come from the backend,
// which derives them from the same checks the chat turn uses.
const props = defineProps<{ tenantId: string; channelId: string }>()
const channelStore = useChannelStore()
const { t, te } = useI18n()
const bodyId = useId()
const expanded = ref(false)
const caps = ref<InternbotCapabilities>()
const loading = ref(true)
const failed = ref(false)

const audiences = computed(() => caps.value ? [
  { key: 'guest', title: 'internbot_caps_guest_title', hint: 'internbot_caps_guest_hint', icon: 'mdi-account-outline', iconColor: 'medium-emphasis', audience: caps.value.guest },
  { key: 'crm_group', title: 'internbot_caps_crm_group_title', hint: 'internbot_caps_crm_group_hint', icon: 'mdi-account-group-outline', iconColor: 'info', audience: caps.value.crm_group },
  { key: 'verified', title: 'internbot_caps_verified_title', hint: 'internbot_caps_verified_hint', icon: 'mdi-account-check-outline', iconColor: 'success', audience: caps.value.verified },
].filter(section => section.audience != null) : [])

const blockedGroups = computed(() => {
  const groups: { reason: string; names: string[] }[] = []
  for (const item of caps.value?.blocked ?? []) {
    let group = groups.find(g => g.reason === item.reason)
    if (!group) groups.push(group = { reason: item.reason, names: [] })
    group.names.push(item.name)
  }
  return groups
})

function toggle() {
  expanded.value = !expanded.value
}

function toolLabel(name: string) {
  return te(toolLabelKey(name)) ? t(toolLabelKey(name)) : name
}

async function load() {
  loading.value = true
  failed.value = false
  try {
    caps.value = await channelStore.fetchInternbotCapabilities(props.tenantId, props.channelId)
    failed.value = !caps.value?.guest || !caps.value?.verified
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(() => { void load() })
</script>

<style scoped>
.internbot-caps {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  overflow: hidden;
  transition:
    border-color 0.25s cubic-bezier(0.22, 1, 0.36, 1),
    box-shadow 0.28s cubic-bezier(0.22, 1, 0.36, 1);
}

.internbot-caps:hover:not(.internbot-caps--open) {
  border-color: rgba(var(--v-theme-on-surface), 0.22);
}

.internbot-caps--open {
  border-color: rgba(var(--v-theme-primary), 0.34);
  box-shadow: 0 4px 14px -4px rgba(0, 0, 0, 0.08);
}

:global(.v-theme--dark) .internbot-caps--open {
  box-shadow: 0 6px 18px -4px rgba(0, 0, 0, 0.38);
}

.internbot-caps-trigger {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 46px;
  padding: 9px 12px;
  border: 0;
  background: transparent;
  color: rgb(var(--v-theme-on-surface));
  text-align: left;
  cursor: pointer;
  transition: background-color 0.2s ease;
}

.internbot-caps-trigger:hover {
  background: rgba(var(--v-theme-on-surface), 0.03);
}

.internbot-caps--open .internbot-caps-trigger {
  background: rgba(var(--v-theme-primary), 0.035);
}

.internbot-caps-trigger:focus-visible {
  outline: none;
  box-shadow: inset 0 0 0 2px rgba(var(--v-theme-primary), 0.48);
}

.internbot-caps-trigger-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  flex-shrink: 0;
  background: rgba(var(--v-theme-primary), 0.1);
}

.internbot-caps-trigger-text {
  flex: 1 1 auto;
  min-width: 0;
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.35;
}

.internbot-caps-spinner {
  flex-shrink: 0;
}

.internbot-caps-chevron-wrap {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 999px;
  flex-shrink: 0;
  color: rgba(var(--v-theme-on-surface), 0.65);
  transition: background-color 0.2s ease, color 0.2s ease;
}

.internbot-caps-trigger:hover .internbot-caps-chevron-wrap {
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgb(var(--v-theme-on-surface));
}

.internbot-caps--open .internbot-caps-chevron-wrap {
  background: rgba(var(--v-theme-primary), 0.1);
  color: rgb(var(--v-theme-primary));
}

.internbot-caps-chevron {
  transition: transform 0.3s cubic-bezier(0.22, 1, 0.36, 1);
}

.internbot-caps--open .internbot-caps-chevron {
  transform: rotate(180deg);
}

.internbot-caps-collapse {
  display: grid;
  grid-template-rows: 0fr;
  opacity: 0;
  visibility: hidden;
  transition:
    grid-template-rows 0.32s cubic-bezier(0.22, 1, 0.36, 1),
    opacity 0.22s ease,
    visibility 0s linear 0.32s;
}

.internbot-caps--open .internbot-caps-collapse {
  grid-template-rows: 1fr;
  opacity: 1;
  visibility: visible;
  transition:
    grid-template-rows 0.36s cubic-bezier(0.22, 1, 0.36, 1),
    opacity 0.26s ease 0.05s,
    visibility 0s linear 0s;
}

.internbot-caps-collapse-inner {
  min-height: 0;
  overflow: hidden;
}

.internbot-caps-body {
  padding: 12px 14px 14px;
  border-top: 1px solid rgba(var(--v-border-color), calc(var(--v-border-opacity) * 0.75));
  transform: translateY(-4px);
  transition: transform 0.32s cubic-bezier(0.22, 1, 0.36, 1);
}

.internbot-caps--open .internbot-caps-body {
  transform: translateY(0);
}

.internbot-caps-intro {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 9px 11px;
  margin-bottom: 12px;
  border-radius: 9px;
  background: rgba(var(--v-theme-primary), 0.05);
  border: 1px solid rgba(var(--v-theme-primary), 0.14);
}

.internbot-caps-intro-icon {
  flex-shrink: 0;
  margin-top: 2px;
}

.internbot-caps-intro-text {
  margin: 0;
  font-size: 0.8125rem;
  line-height: 1.5;
  color: rgba(var(--v-theme-on-surface), 0.84);
}

.internbot-caps-loading {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 2px;
}

.internbot-caps-sections {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.internbot-caps-agents-note {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  padding: 7px 10px;
  border-radius: 8px;
  font-size: 0.78125rem;
  line-height: 1.45;
  background: rgba(var(--v-theme-info), 0.07);
  border: 1px solid rgba(var(--v-theme-info), 0.18);
  color: rgba(var(--v-theme-on-surface), 0.8);
}

.internbot-caps-section {
  padding: 10px 12px;
  border-radius: 10px;
  background: rgba(var(--v-theme-on-surface), 0.024);
  border: 1px solid rgba(var(--v-border-color), calc(var(--v-border-opacity) * 0.75));
}

.internbot-caps-section--muted {
  background: rgba(var(--v-theme-on-surface), 0.018);
}

.internbot-caps-section-head {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}

.internbot-caps-section-icon {
  flex-shrink: 0;
  margin-top: 2px;
}

.internbot-caps-section-meta {
  flex: 1 1 auto;
  min-width: 0;
}

.internbot-caps-section-title {
  font-size: 0.84375rem;
  font-weight: 600;
  line-height: 1.35;
  color: rgb(var(--v-theme-on-surface));
}

.internbot-caps-section-hint {
  margin-top: 2px;
  font-size: 0.78125rem;
  line-height: 1.45;
  color: rgba(var(--v-theme-on-surface), 0.66);
}

.internbot-caps-status {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 8px;
  padding: 6px 9px;
  border-radius: 8px;
  font-size: 0.78125rem;
  line-height: 1.45;
  background: rgba(var(--v-theme-warning), 0.1);
  border: 1px solid rgba(var(--v-theme-warning), 0.24);
  color: rgba(var(--v-theme-on-surface), 0.86);
}

.internbot-caps-status-icon {
  flex-shrink: 0;
  margin-top: 2px;
}

.internbot-caps-tools {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 9px;
}

.internbot-caps-tool {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-height: 28px;
  max-width: 100%;
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 0.8125rem;
  font-weight: 500;
  line-height: 1.3;
  background: rgba(var(--v-theme-success), 0.09);
  border: 1px solid rgba(var(--v-theme-success), 0.24);
  color: rgb(var(--v-theme-on-surface));
}

.internbot-caps-tool-icon {
  flex-shrink: 0;
}

.internbot-caps-tool-label {
  min-width: 0;
  overflow-wrap: anywhere;
}

.internbot-caps-tool :deep(.tool-help-trigger) {
  margin: -2px -5px -2px 0;
  width: 22px;
  height: 22px;
  flex-shrink: 0;
}

.internbot-caps-tool--sim {
  background: rgba(var(--v-theme-info), 0.09);
  border-color: rgba(var(--v-theme-info), 0.24);
}

.internbot-caps-tool--off {
  background: rgba(var(--v-theme-on-surface), 0.045);
  border-color: rgba(var(--v-border-color), calc(var(--v-border-opacity) * 0.9));
  color: rgba(var(--v-theme-on-surface), 0.68);
}

.internbot-caps-agents-list {
  margin-top: 8px;
  font-size: 0.78125rem;
  line-height: 1.4;
  color: rgba(var(--v-theme-on-surface), 0.66);
}

.internbot-caps-blocked-group {
  margin-top: 8px;
}

.internbot-caps-blocked-group .internbot-caps-tools {
  margin-top: 4px;
}

.internbot-caps-list {
  margin: 7px 0 0;
  padding-left: 18px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 0.8125rem;
  line-height: 1.5;
  color: rgba(var(--v-theme-on-surface), 0.82);
}

@media (prefers-reduced-motion: reduce) {
  .internbot-caps,
  .internbot-caps-trigger,
  .internbot-caps-chevron-wrap,
  .internbot-caps-chevron,
  .internbot-caps-collapse,
  .internbot-caps-body {
    transition-duration: 0.01ms !important;
    transition-delay: 0s !important;
  }
}
</style>
