<template>
  <!-- An AI agent: a soft tile in the agent's own color, with its letters. A light
       runs around it while it works; it calls a few times when it waits for a person. -->
  <span class="agent-tile" :class="motion && `is-${motion}`" :style="{ '--tile-tone': tone, '--tile-size': `${size}px`, '--tile-letter': letters.length > 1 ? .37 : .52 }" aria-hidden="true">
    <span v-if="motion === 'working'" class="agent-tile__light" />
    <span class="agent-tile__face"><template v-if="letters">{{ letters }}</template><v-icon v-else :size="Math.round(size * 0.56)">mdi-robot-outline</v-icon></span>
    <span v-if="badge" class="agent-tile__badge" :style="{ '--badge-tone': `var(--v-theme-${badge.color})` }"><v-icon size="10">{{ badge.icon }}</v-icon></span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { avatarInitials, avatarTone } from '../../utils/avatar'
import { statusMotion } from './types'

const props = withDefaults(defineProps<{
  name?: string
  size?: number
  // What its work is at (a TaskStatus), or 'off' for one that takes no work.
  status?: string
}>(), { name: '', size: 34, status: '' })

const letters = computed(() => avatarInitials(props.name, props.size < 26 ? 1 : 2))
const tone = computed(() => (props.status === 'off' ? 'rgb(var(--v-theme-on-surface))' : avatarTone(props.name)))
const motion = computed(() => (props.status === 'off' ? 'off' : statusMotion(props.status)))
const badge = computed(() => ({
  succeeded: { color: 'success', icon: 'mdi-check-bold' },
  failed: { color: 'error', icon: 'mdi-exclamation-thick' },
}[props.status]))
</script>

<style scoped>
.agent-tile { position: relative; display: inline-grid; flex: none; width: var(--tile-size); height: var(--tile-size); border-radius: 30%; }
.agent-tile__face {
  position: relative;
  display: grid;
  place-items: center;
  border-radius: inherit;
  background: color-mix(in srgb, var(--tile-tone) 15%, rgb(var(--v-theme-surface)));
  color: color-mix(in srgb, var(--tile-tone) 72%, rgb(var(--v-theme-on-surface)));
  font-size: calc(var(--tile-size) * var(--tile-letter));
  font-weight: 700;
  line-height: 1;
}
.is-working > .agent-tile__face, .is-waiting > .agent-tile__face { box-shadow: 0 0 0 1px rgb(var(--v-theme-surface)); }
.agent-tile__light { position: absolute; inset: -2.5px; border-radius: 32%; overflow: hidden; background: rgba(var(--v-theme-info), .16); }
.agent-tile__light::before {
  content: '';
  position: absolute;
  inset: -25%;
  background: conic-gradient(transparent 45%, rgb(var(--v-theme-info)) 88%, transparent);
  animation: tile-turn 1.8s linear infinite;
}
.is-waiting::before {
  content: '';
  position: absolute;
  inset: -2.5px;
  border-radius: 32%;
  background: rgb(var(--v-theme-warning));
  animation: tile-call 2s ease-out 3;
}
.is-off { opacity: .5; }
.agent-tile__badge {
  position: absolute;
  right: -4px;
  bottom: -4px;
  display: grid;
  place-items: center;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  border: 2px solid rgb(var(--v-theme-surface));
  color: #fff;
  background: rgb(var(--badge-tone));
}
@keyframes tile-turn { to { transform: rotate(1turn); } }
@keyframes tile-call {
  from { box-shadow: 0 0 0 0 rgba(var(--v-theme-warning), .5); }
  70%, to { box-shadow: 0 0 0 7px rgba(var(--v-theme-warning), 0); }
}
@media (prefers-reduced-motion: reduce) { .agent-tile__light::before, .is-waiting::before { animation: none; } }
</style>
