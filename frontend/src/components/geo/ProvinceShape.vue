<template>
  <!-- The one picture of a province: its border in a color of its own. Always
       put the name beside it; the picture alone says nothing to a screen reader. -->
  <span class="province-shape" :class="{ 'province-shape--unknown': !shape }" :style="style" aria-hidden="true">
    <svg v-if="shape" :viewBox="`0 0 ${SHAPE_SIZE} ${SHAPE_SIZE}`" focusable="false">
      <path class="land" :d="shape.land" />
      <path v-if="shape.islets" class="islets" :d="shape.islets" :stroke-width="ISLET_SIZE" />
    </svg>
    <v-icon v-else size="1.375em">{{ code || name ? 'mdi-map-marker-outline' : 'mdi-map-marker-question-outline' }}</v-icon>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { foldSearchText } from '../chat-memory/labels'
import { ISLET_SIZE, SHAPE_SIZE, useProvinceShapes } from './provinceShapes'

const props = withDefaults(defineProps<{
  /** National two-digit code ("79"). */
  code?: string | null
  /** Used when there is no code; marks and case do not matter. */
  name?: string | null
  /** Pixels. Leave out to size with the `--shape-size` CSS variable (48px by default). */
  size?: number | string
}>(), { code: '', name: '', size: undefined })

const shapes = useProvinceShapes()
const shape = computed(() => shapes.value.get(props.code || '') || shapes.value.get(foldSearchText(props.name)))
const style = computed(() => ({
  ...(shape.value ? { '--province-hue': String(shape.value.hue) } : {}),
  ...(Number(props.size) ? { '--shape-size': `${Number(props.size)}px` } : {}),
}))
</script>

<style scoped>
.province-shape {
  --land: oklch(0.63 0.145 var(--province-hue));
  display: inline-grid;
  place-items: center;
  flex: none;
  width: var(--shape-size, 48px);
  aspect-ratio: 1;
  border-radius: 27%;
  color: var(--land);
  background: color-mix(in oklab, var(--land) 13%, rgb(var(--v-theme-surface)));
  font-size: calc(var(--shape-size, 48px) * 0.36);
  line-height: 1;
}
.v-theme--dark .province-shape { --land: oklch(0.74 0.125 var(--province-hue)); }
.province-shape--unknown, .v-theme--dark .province-shape--unknown {
  --land: rgb(var(--v-theme-on-surface));
  color: var(--cqa-muted);
  background: rgba(var(--v-theme-on-surface), 0.06);
}
svg { display: block; width: 84%; height: 84%; overflow: visible; }
.land {
  fill: color-mix(in oklab, currentColor 82%, rgb(var(--v-theme-surface)));
  stroke: color-mix(in oklab, currentColor 82%, rgb(var(--v-theme-on-surface)));
  stroke-width: 1.5;
  stroke-linejoin: round;
  vector-effect: none;
}
.islets { fill: none; stroke: currentColor; stroke-linecap: round; }
</style>
