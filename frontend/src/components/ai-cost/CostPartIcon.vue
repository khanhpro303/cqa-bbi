<!-- What a part of the spend looks like: the kind of work, a person, an agent, a channel, or the logo of a model's maker. -->
<template>
  <span v-if="by === 'channel' && hint" class="cost-channel">
    <ChannelAvatar :channel-type="hint" :channel-id="partKey" :avatar-url="channelPhoto" :name="label" :size="size" />
    <!-- The photo of a channel does not say which app it is on. -->
    <ChannelAvatar v-if="channelPhoto && !isZaloOaChannel(hint)" class="cost-channel__app" :channel-type="hint" :size="Math.round(size * 0.55)" />
  </span>
  <AgentTile v-else-if="by === 'agent' && partKey" :name="label" :size="size" />
  <IdentityAvatar v-else-if="by === 'employee' && partKey" :name="label" :src="avatar" :size="size" />
  <span v-else-if="by === 'model' && partKey" class="cost-icon" :style="{ '--icon-size': `${size}px` }"><AIModelIcon :model="partKey" :provider="hint" :size="Math.round(size * 0.8)" /></span>
  <span v-else class="cost-icon is-tile" :style="{ '--icon-size': `${size}px` }" aria-hidden="true"><v-icon :size="Math.round(size * 0.62)">{{ icon }}</v-icon></span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useChannelDirectory } from '../../composables/useChannelDirectory'
import { isSupportedAvatarUrl, isZaloOaChannel } from '../../utils/channel'
import AIModelIcon from '../AIModelIcon.vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import type { Split } from './slice'

const props = withDefaults(defineProps<{ by: Split; partKey: string; label?: string; hint?: string; avatar?: string; size?: number }>(), { label: '', hint: '', avatar: '', size: 22 })

const { describeChannel } = useChannelDirectory()
const channelPhoto = computed(() => {
  const url = props.by === 'channel' ? describeChannel({ id: props.partKey }).avatarUrl ?? '' : ''
  return isSupportedAvatarUrl(url) ? url : ''
})

/** The kinds of work the server names (aiCostAreas in ai_cost_purpose.go). */
const AREAS: Record<string, string> = {
  reply: 'mdi-robot-outline', conversation: 'mdi-message-text-outline', assistant: 'mdi-creation-outline', analysis: 'mdi-chart-box-outline',
  complaint: 'mdi-alert-circle-outline', internal_work: 'mdi-clipboard-check-outline', sales: 'mdi-storefront-outline', crm: 'mdi-account-group-outline',
  erp: 'mdi-package-variant-closed', reconciliation: 'mdi-scale-balance', knowledge: 'mdi-book-open-variant', report: 'mdi-file-chart-outline',
}
const icon = computed(() => ({
  area: AREAS[props.hint], task: AREAS[props.hint], channel: props.partKey ? 'mdi-forum-outline' : 'mdi-cog-outline',
  employee: 'mdi-cog-outline', agent: 'mdi-robot-off-outline', model: undefined,
}[props.by] ?? 'mdi-dots-horizontal'))
</script>

<style scoped>
.cost-icon { display: inline-grid; place-items: center; flex: none; width: var(--icon-size); height: var(--icon-size); }
.is-tile { border-radius: 30%; background: rgba(var(--v-theme-on-surface), 0.06); color: var(--cqa-muted); }
.cost-channel { position: relative; display: inline-grid; flex: none; }
.cost-channel__app { position: absolute; right: -4px; bottom: -3px; box-shadow: 0 0 0 1.5px rgb(var(--v-theme-surface)); }
</style>
