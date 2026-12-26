<!-- `.cqa-pill` (a state in words) for any color of the Service Quality page. -->
<template>
  <span class="cqa-pill tone-pill" :class="{ 'is-quiet': color === 'grey', 'is-solid': solid, 'is-live': live }" :style="{ '--tone': toneOf(color) }">
    <v-icon v-if="icon" size="14" aria-hidden="true">{{ icon }}</v-icon>
    <slot />
  </span>
</template>

<script setup lang="ts">
import { toneOf } from './tones'

defineProps<{
  color: string
  icon?: string
  /** Filled: the one state of a row that should be seen first. */
  solid?: boolean
  /** Running right now: a beating dot. */
  live?: boolean
}>()
</script>

<style scoped>
.tone-pill { flex: none; white-space: nowrap; letter-spacing: normal; }
.tone-pill.is-solid { background: rgb(var(--tone)); color: #fff; }
</style>
