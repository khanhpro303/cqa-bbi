<template>
  <!-- Whose run it is at a glance: the group it was asked in, else the person,
       else the agent that worked by itself; the corner says on which channel. -->
  <span class="sf" :style="{ '--sf-size': `${size}px` }" aria-hidden="true">
    <span v-if="session.in_group && !groupPhoto" class="sf-group" data-testid="face-group"><v-icon :size="Math.round(size * 0.5)">mdi-account-group</v-icon></span>
    <IdentityAvatar v-else-if="session.in_group" :name="session.group?.name" :src="groupPhoto" :size="size" />
    <IdentityAvatar v-else-if="who" :name="who" :src="session.requester?.avatar || photo" :size="size" />
    <AgentTile v-else :name="agentName(session)" :size="size" :status="tileStatus(session.status)" />
    <ChannelAvatar
      v-if="session.channel?.type"
      class="sf-corner"
      :channel-type="session.channel.type"
      :channel-id="session.channel.id"
      :name="session.channel.name"
      :size="corner"
      variant="badge"
      data-testid="face-channel"
    />
    <span v-else class="sf-corner sf-source" data-testid="face-source"><v-icon :size="Math.round(corner * 0.64)">{{ sourceMeta(session.source, tr).icon }}</v-icon></span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import type { AgentSession } from './types'
import { agentName, personName, sourceMeta, tileStatus, type Translator } from './sessionFormat'

const props = withDefaults(defineProps<{
  session: AgentSession
  tr: Translator
  /** Of who asked. A CQA user's own comes with the run. */
  photo?: string
  groupPhoto?: string
  size?: number
}>(), { photo: '', groupPhoto: '', size: 40 })

const who = computed(() => personName(props.session.requester))
const corner = computed(() => Math.max(16, Math.round(props.size * 0.45)))
</script>

<style scoped>
.sf { position: relative; display: inline-grid; flex: none; inline-size: var(--sf-size); block-size: var(--sf-size); }
.sf-group {
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 13%, rgb(var(--v-theme-surface)));
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 72%, rgb(var(--v-theme-on-surface)));
}
.sf-corner { position: absolute; inset-block-end: -3px; inset-inline-end: -4px; box-shadow: 0 0 0 2px rgb(var(--v-theme-surface)); border-radius: 50%; }
.sf-source {
  display: grid;
  place-items: center;
  inline-size: max(16px, calc(var(--sf-size) * 0.45));
  aspect-ratio: 1;
  background: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 12%, rgb(var(--v-theme-surface)));
  color: var(--cqa-muted);
}
</style>
