<template>
  <!-- An AI agent: a soft tile in the agent's own color. A light runs around it
       while it works, and it glows while it waits for a person. -->
  <span class="agent-tile" :class="motion && `is-${motion}`" :style="{ '--tile-tone': tone, '--tile-size': `${size}px` }" aria-hidden="true">
    <v-icon :size="Math.round(size * 0.56)">mdi-robot-outline</v-icon>
    <span v-if="badge" class="agent-tile__badge" :style="{ '--badge-tone': `var(--v-theme-${badge.color})` }"><v-icon size="10">{{ badge.icon }}</v-icon></span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { avatarTone } from '../../utils/avatar'
import { statusMotion } from './types'

const props = withDefaults(defineProps<{
  name?: string
  size?: number
  // What its work is at (a TaskStatus), or 'off' for one that takes no work.
  status?: string
}>(), { name: '', size: 34, status: '' })

const tone = computed(() => (props.status === 'off' ? 'rgb(var(--v-theme-on-surface))' : avatarTone(props.name)))
const motion = computed(() => (props.status === 'off' ? 'off' : statusMotion(props.status)))
const badge = computed(() => ({
  succeeded: { color: 'success', icon: 'mdi-check-bold' },
  failed: { color: 'error', icon: 'mdi-exclamation-thick' },
}[props.status]))
</script>

<style scoped>
/* The angle of the light around a tile at work; without support it stands still. */
@property --tile-turn { syntax: '<angle>'; inherits: false; initial-value: 0deg; }
.agent-tile {
  position: relative;
  isolation: isolate;
  display: inline-grid;
  place-items: center;
  flex: none;
  width: var(--tile-size);
  height: var(--tile-size);
  border-radius: 30%;
  color: color-mix(in srgb, var(--tile-tone) 72%, rgb(var(--v-theme-on-surface)));
}
.agent-tile::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: -1;
  border-radius: inherit;
  background: color-mix(in srgb, var(--tile-tone) 15%, rgb(var(--v-theme-surface)));
}
.is-working::before, .is-waiting::before {
  content: '';
  position: absolute;
  inset: -2.5px;
  z-index: -2;
  border-radius: 32%;
}
.is-working::before {
  background: conic-gradient(from var(--tile-turn), rgba(var(--v-theme-info), .12) 0 45%, rgb(var(--v-theme-info)) 88%, rgba(var(--v-theme-info), .12));
  animation: tile-turn 1.8s linear infinite;
}
.is-working::after, .is-waiting::after { box-shadow: 0 0 0 1px rgb(var(--v-theme-surface)); }
.is-waiting::before {
  background: rgb(var(--v-theme-warning));
  animation: tile-call 2s ease-out infinite;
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
@keyframes tile-turn { to { --tile-turn: 360deg; } }
@keyframes tile-call {
  from { box-shadow: 0 0 0 0 rgba(var(--v-theme-warning), .5); }
  70%, to { box-shadow: 0 0 0 7px rgba(var(--v-theme-warning), 0); }
}
@media (prefers-reduced-motion: reduce) { .is-working::before, .is-waiting::before { animation: none; } }
</style>
