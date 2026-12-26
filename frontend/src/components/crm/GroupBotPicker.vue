<script setup lang="ts">
// Chooses which of the workspace's Zalo accounts serves a group, and says in
// words what the choice means for the group.
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import ChannelLabel from '../channels/ChannelLabel.vue'
import { useAuthStore } from '../../stores/auth'
import { botNames, silentBots, type GroupBot } from './groupBots'

const props = withDefaults(defineProps<{
  bots: GroupBot[]
  tenantId: string
  // The account that is in charge now, when changing it.
  current?: string
  // Staff tried to go on without a choice.
  missing?: boolean
}>(), { current: '', missing: false })
const chosen = defineModel<string>({ required: true })

const { t } = useI18n()
const name = useId()
const authStore = useAuthStore()
const canApprove = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms?.role ?? ''))
const bot = computed(() => props.bots.find(candidate => candidate.channel_id === chosen.value))
const silent = computed(() => bot.value ? silentBots(props.bots, chosen.value) : [])

function obstacle(candidate: GroupBot) {
  if (candidate.status === 'ready' || (candidate.channel_id === props.current && candidate.can_serve)) return ''
  const reason = t(`crm_bot_${candidate.status}`)
  return candidate.status === 'needs_approval' && !canApprove.value ? `${reason} ${t('crm_bot_ask_approval')}` : reason
}
</script>

<template>
  <fieldset class="bot-picker" :class="{ missing: missing && !bot }" data-testid="crm-bot-picker">
    <legend>{{ t('crm_bot_question') }}</legend>
    <div v-for="candidate in bots" :key="candidate.channel_id" class="bot"
      :class="{ chosen: candidate.channel_id === chosen, off: !candidate.can_serve || candidate.channel_id === current }">
      <label>
        <input v-model="chosen" type="radio" :name="name" :value="candidate.channel_id"
          :disabled="!candidate.can_serve || candidate.channel_id === current"
          :data-testid="`crm-bot-${candidate.channel_id}`" />
        <span class="body">
          <span class="who">
            <ChannelLabel :channel-id="candidate.channel_id" channel-type="personal_zalo_import" :name="candidate.channel_name" size="22" />
            <span v-if="candidate.channel_id === current" class="cqa-pill is-info">{{ t('crm_bot_in_charge') }}</span>
          </span>
          <span class="mode">{{ t(`crm_bot_mode_${candidate.mode}`) }}</span>
          <span v-if="obstacle(candidate)" class="obstacle">{{ obstacle(candidate) }}</span>
        </span>
      </label>
      <router-link v-if="candidate.status === 'needs_approval' && canApprove" class="approve"
        :to="{ name: 'channel-detail', params: { tenantId, channelId: candidate.channel_id }, hash: '#personal-zalo-approvals' }">
        {{ t('crm_bot_open_approval') }}
      </router-link>
    </div>
    <p v-if="bot" class="result" :class="{ warn: bot.mode === 'off' }" role="status" data-testid="crm-bot-result">
      <v-icon size="18">{{ bot.mode === 'off' ? 'mdi-alert-outline' : 'mdi-check-circle-outline' }}</v-icon>
      <span>
        {{ t(`crm_bot_result_${bot.mode}`, { bot: bot.channel_name }) }}
        <template v-if="silent.length">{{ t('crm_bot_result_silent', { bots: botNames(silent) }) }}</template>
      </span>
    </p>
    <p v-else-if="missing" class="result error" role="alert">
      <v-icon size="18">mdi-alert-circle-outline</v-icon>
      <span>{{ t('crm_bot_required') }}</span>
    </p>
  </fieldset>
</template>

<style scoped>
.bot-picker { border: 0; padding: 0; margin-inline: 0; min-width: 0; }
legend { padding: 0; margin-bottom: 8px; font-weight: 600; }
.bot {
  border: 1px solid rgba(var(--v-border-color), 0.2);
  border-radius: var(--cqa-radius-inner);
  transition: border-color 0.15s, background-color 0.15s;
}
.bot + .bot { margin-top: 8px; }
.bot:not(.off):hover { border-color: rgba(var(--v-theme-primary), 0.6); }
.bot.chosen { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), 0.06); }
.bot:has(input:focus-visible) { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.missing .bot:not(.off) { border-color: rgb(var(--v-theme-error)); }
label { display: flex; gap: 12px; padding: 12px 14px; cursor: pointer; }
.off label { cursor: default; }
input { flex: none; width: 18px; height: 18px; margin: 2px 0 0; accent-color: rgb(var(--v-theme-primary)); }
.body { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.who { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; font-weight: 600; min-width: 0; }
.mode, .obstacle { font-size: 0.8125rem; line-height: 1.45; color: var(--cqa-muted); }
.off .who :deep(.channel-label) { opacity: 0.7; }
.approve { display: inline-block; margin: -6px 14px 12px 44px; font-size: 0.8125rem; font-weight: 600; color: rgb(var(--v-theme-primary)); }
.result { display: flex; gap: 8px; margin: 12px 0 0; font-size: 0.875rem; line-height: 1.5; }
.result .v-icon { flex: none; margin-top: 1px; color: rgb(var(--v-theme-success)); }
.result.warn .v-icon { color: rgb(var(--v-theme-warning)); }
.result.error, .result.error .v-icon { color: rgb(var(--v-theme-error)); }
</style>
