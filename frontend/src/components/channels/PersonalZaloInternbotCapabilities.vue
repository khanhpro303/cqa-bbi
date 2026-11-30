<template>
  <v-expansion-panels v-model="openPanel" variant="accordion" class="internbot-caps mb-3">
    <v-expansion-panel value="caps" data-testid="internbot-capabilities">
      <v-expansion-panel-title class="internbot-caps-title">
        <v-icon size="18" color="primary" class="mr-2">mdi-robot-outline</v-icon>
        {{ $t('internbot_caps_title') }}
      </v-expansion-panel-title>
      <v-expansion-panel-text>
        <p class="text-body-2 mb-3">{{ $t('internbot_caps_intro') }}</p>

        <div v-if="loading" class="text-caption text-medium-emphasis" role="status">{{ $t('loading') }}</div>
        <v-alert v-else-if="failed" type="warning" variant="tonal" density="compact">
          {{ $t('internbot_caps_unavailable') }}
          <template #append>
            <v-btn size="small" variant="text" @click="load">{{ $t('internbot_caps_retry') }}</v-btn>
          </template>
        </v-alert>

        <template v-else-if="caps">
          <div v-if="caps.agents_enabled" class="text-caption text-medium-emphasis mb-3">
            <v-icon size="14" class="mr-1">mdi-account-group-outline</v-icon>{{ $t('internbot_caps_agents_on') }}
          </div>

          <section
            v-for="section in audiences"
            :key="section.key"
            class="internbot-caps-section"
            :data-testid="`internbot-caps-${section.key}`"
          >
            <div class="text-subtitle-2">{{ $t(section.title) }}</div>
            <div class="text-caption text-medium-emphasis mb-2">{{ $t(section.hint) }}</div>
            <div v-if="section.audience.status !== 'ready'" class="text-caption text-warning mb-2" data-testid="internbot-caps-status">
              {{ $t(`internbot_caps_status_${section.audience.status}`) }}
            </div>
            <div v-if="section.audience.tools.length" class="internbot-caps-tools">
              <span v-for="name in section.audience.tools" :key="name" class="internbot-caps-tool" :data-testid="`internbot-cap-${section.key}-${name}`">
                <v-icon size="14" color="success" class="mr-1">mdi-check</v-icon>{{ toolLabel(name) }}<ToolHelp :name="name" />
              </span>
            </div>
            <div v-if="section.audience.agents.length" class="text-caption text-medium-emphasis mt-1">
              {{ $t('internbot_caps_agents', { agents: section.audience.agents.join(', ') }) }}
            </div>
          </section>

          <section v-if="caps.simulated?.length" class="internbot-caps-section" data-testid="internbot-caps-simulated">
            <div class="text-subtitle-2">{{ $t('internbot_caps_simulated_title') }}</div>
            <div class="text-caption text-medium-emphasis mb-2">{{ $t('internbot_caps_simulated_hint') }}</div>
            <div class="internbot-caps-tools">
              <span v-for="name in caps.simulated" :key="name" class="internbot-caps-tool internbot-caps-tool--sim" :data-testid="`internbot-cap-simulated-${name}`">
                <v-icon size="14" color="info" class="mr-1">mdi-flask-outline</v-icon>{{ toolLabel(name) }}<ToolHelp :name="name" />
              </span>
            </div>
          </section>

          <section v-if="caps.blocked.length" class="internbot-caps-section" data-testid="internbot-caps-blocked">
            <div class="text-subtitle-2">{{ $t('internbot_caps_blocked_title') }}</div>
            <div v-for="group in blockedGroups" :key="group.reason" class="mt-1">
              <div class="text-caption text-medium-emphasis mb-1">{{ $t(`internbot_caps_blocked_${group.reason}`) }}</div>
              <div class="internbot-caps-tools">
                <span v-for="name in group.names" :key="name" class="internbot-caps-tool internbot-caps-tool--off" :data-testid="`internbot-cap-blocked-${name}`">
                  <v-icon size="14" class="mr-1">mdi-close</v-icon>{{ toolLabel(name) }}<ToolHelp :name="name" />
                </span>
              </div>
            </div>
          </section>

          <section class="internbot-caps-section">
            <div class="text-subtitle-2">{{ $t('internbot_caps_vs_chatbot_title') }}</div>
            <ul class="internbot-caps-list text-body-2">
              <li>{{ $t('internbot_caps_vs_chatbot_draft') }}</li>
              <li>{{ $t('internbot_caps_vs_chatbot_staff') }}</li>
              <li>{{ $t('internbot_caps_vs_chatbot_crm_group') }}</li>
              <li>{{ $t(caps.simulated?.length ? 'internbot_caps_vs_chatbot_simulated' : 'internbot_caps_vs_chatbot_handover') }}</li>
            </ul>
          </section>
        </template>
      </v-expansion-panel-text>
    </v-expansion-panel>
  </v-expansion-panels>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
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
const openPanel = ref<string>()
const caps = ref<InternbotCapabilities>()
const loading = ref(true)
const failed = ref(false)

const audiences = computed(() => caps.value ? [
  { key: 'guest', title: 'internbot_caps_guest_title', hint: 'internbot_caps_guest_hint', audience: caps.value.guest },
  { key: 'crm_group', title: 'internbot_caps_crm_group_title', hint: 'internbot_caps_crm_group_hint', audience: caps.value.crm_group },
  { key: 'verified', title: 'internbot_caps_verified_title', hint: 'internbot_caps_verified_hint', audience: caps.value.verified },
].filter(section => section.audience) : [])

const blockedGroups = computed(() => {
  const groups: { reason: string; names: string[] }[] = []
  for (const item of caps.value?.blocked ?? []) {
    let group = groups.find(g => g.reason === item.reason)
    if (!group) groups.push(group = { reason: item.reason, names: [] })
    group.names.push(item.name)
  }
  return groups
})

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
.internbot-caps-title {
  font-size: 0.875rem;
  font-weight: 600;
  min-height: 44px !important;
}
.internbot-caps-section + .internbot-caps-section {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.internbot-caps-tools {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.internbot-caps-tool {
  display: inline-flex;
  align-items: center;
  padding: 1px 2px 1px 8px;
  border-radius: 999px;
  font-size: 0.8125rem;
  background: rgba(var(--v-theme-success), 0.08);
}
.internbot-caps-tool--sim {
  background: rgba(var(--v-theme-info), 0.1);
}
.internbot-caps-tool--off {
  background: rgba(var(--v-theme-on-surface), 0.05);
  color: rgba(var(--v-theme-on-surface), 0.62);
}
.internbot-caps-list {
  margin: 4px 0 0;
  padding-left: 18px;
}
</style>
