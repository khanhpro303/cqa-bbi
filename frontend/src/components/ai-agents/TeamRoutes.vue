<template>
  <!-- Who answers whom through a team: one line from each kind of sender to its agent.
       With several agents for a sender the line passes the coordinator, which picks one
       by the message, so all of them stand at its end. -->
  <ul class="team-routes" :class="{ 'is-off': off }">
    <li v-for="lane in lanes" :key="lane.sender" class="lane" :class="{ 'is-silent': !lane.pick }" :data-testid="`lane-${lane.sender}`">
      <span class="sender">
        <v-icon size="18" aria-hidden="true">{{ lane.icon }}</v-icon>{{ $t(`ag_sender_${lane.sender}`) }}
      </span>
      <span :key="lane.state" class="line" aria-hidden="true">
        <v-icon v-if="lane.agents.length > 1" class="fork" size="14">mdi-call-split</v-icon>
      </span>
      <Transition name="target" mode="out-in">
        <span :key="lane.state" class="target">
          <template v-if="lane.pick">
            <span class="tiles">
              <AgentTile v-for="agent in lane.agents.slice(0, SHOWN)" :key="agent.id" :name="agent.name" :size="24" />
            </span>
            <span class="min-w-0">
              <strong>{{ lane.agents.length > 1 ? $t('ag_route_choice', { n: lane.agents.length }) : lane.pick.name }}</strong>
              <small v-if="lane.agents.length > 1">{{ $t('ag_route_unclear', { name: lane.pick.name }) }}</small>
            </span>
          </template>
          <span v-else class="cqa-pill is-warning"><v-icon size="14" aria-hidden="true">mdi-volume-off</v-icon>{{ $t('ag_silent') }}</span>
        </span>
      </Transition>
    </li>
  </ul>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import { answering, pickAgent, type MemberPick } from './agentRules'
import type { Agent } from './types'

const props = defineProps<{
  members: MemberPick<Agent>[]
  defaultAgentId: string
  /** A team that is off answers nobody: its channels go through the default team. */
  off?: boolean
}>()

/** Tiles at the end of one line; the words next to them give the whole number. */
const SHOWN = 4
const senders = [
  { sender: 'customer', icon: 'mdi-account-group-outline' },
  { sender: 'staff', icon: 'mdi-shield-account-outline' },
] as const

const lanes = computed(() => senders.map(({ sender, icon }) => {
  const pick = pickAgent(props.members, props.defaultAgentId, sender)
  // The one that answers when the message does not settle it stands first.
  const agents = answering(props.members, sender).sort((a, b) => Number(b.id === pick?.id) - Number(a.id === pick?.id))
  return { sender, icon, pick, agents, state: agents.map(agent => agent.id).join() || 'silent' }
}))
</script>

<style scoped>
.team-routes { display: grid; gap: 10px; margin: 0; padding: 0; list-style: none; letter-spacing: normal; container: team-routes / inline-size; }
.lane { display: grid; grid-template-columns: max-content minmax(36px, 1fr) minmax(0, 56%); align-items: center; gap: 10px; min-height: 36px; }
.sender { display: flex; align-items: center; gap: 8px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.35; }
.sender .v-icon { flex: none; }

.line { position: relative; height: 2px; border-radius: 1px; background: rgba(var(--v-theme-on-surface), 0.14); }
/* One light goes along the line when it is drawn, and again under the pointer. */
.line::before {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  background: linear-gradient(90deg, transparent, rgb(var(--v-theme-primary)), transparent) no-repeat -90% 0 / 45% 100%;
  animation: cqa-lane 0.9s ease-out;
}
.line::after {
  content: '';
  position: absolute;
  inset-block-start: 50%;
  inset-inline-end: 0;
  width: 7px;
  height: 7px;
  border: solid rgba(var(--v-theme-on-surface), 0.34);
  border-width: 2px 2px 0 0;
  transform: translateY(-50%) rotate(45deg);
}
.fork {
  position: absolute;
  inset-block-start: 50%;
  inset-inline-start: 50%;
  box-sizing: content-box;
  padding: 3px;
  border: 1px solid var(--cqa-line);
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-primary));
  transform: translate(-50%, -50%) rotate(90deg);
}
.is-silent > .line { background: repeating-linear-gradient(90deg, rgba(var(--v-theme-warning), 0.7) 0 5px, transparent 5px 10px); }
.is-silent > .line::before, .is-silent > .line::after { display: none; }

.target { display: flex; align-items: center; gap: 10px; min-width: 0; }
.target strong { display: block; text-wrap: balance; font-size: 0.875rem; font-weight: 600; line-height: 1.35; overflow-wrap: anywhere; }
.target small { display: block; color: var(--cqa-muted); font-size: 0.75rem; line-height: 1.4; overflow-wrap: anywhere; }
.tiles { display: flex; flex: none; gap: 3px; }

.is-off .line, .is-off .tiles { opacity: 0.45; }
.is-off .line::before { display: none; }

.target-enter-active, .target-leave-active { transition: opacity 0.14s ease, translate 0.14s ease; }
.target-enter-from { opacity: 0; translate: 6px 0; }
.target-leave-to { opacity: 0; translate: -4px 0; }

/* Too narrow for a line between them: the agent hangs under its sender. */
@container team-routes (max-width: 440px) {
  .lane { grid-template-columns: 18px minmax(0, 1fr); gap: 6px 8px; }
  .sender { grid-column: 1 / -1; }
  .line { justify-self: end; align-self: start; width: 9px; height: 16px; border-radius: 0 0 0 6px; border: solid rgba(var(--v-theme-on-surface), 0.2); border-width: 0 0 2px 2px; background: none; }
  .line::before, .line::after, .fork { display: none; }
  .is-silent > .line { border-color: rgba(var(--v-theme-warning), 0.7); border-style: dashed; background: none; }
}
@media (prefers-reduced-motion: reduce) {
  .line::before { animation: none; }
  .target-enter-active, .target-leave-active { transition: none; }
}
</style>

<!-- Not scoped: the card around the lines sends the light along them once more (TeamBoard.vue). -->
<style>
@keyframes cqa-lane { from { background-position: -90% 0; } to { background-position: 190% 0; } }
@keyframes cqa-lane-again { from { background-position: -90% 0; } to { background-position: 190% 0; } }
</style>
