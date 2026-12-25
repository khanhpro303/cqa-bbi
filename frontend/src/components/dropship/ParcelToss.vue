<template>
  <div v-if="flying" ref="box" class="parcel-toss" aria-hidden="true">
    <ParcelCube icon="mdi-package-variant-closed" tone="success" :size="SIZE" still />
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useTemplateRef } from 'vue'
import { throwInto } from '../module-hero/flight'
import type { HeroGoal } from '../module-hero/goal'
import ParcelCube from './ParcelCube.vue'

// The parcel of a booking that just went through, thrown from the summary to
// the scene at the top of the page. It stays away where the scene cannot catch it.
const SIZE = 44

const flying = ref(false)
const box = useTemplateRef<HTMLElement>('box')
let stop = () => {}
let left = false

async function toss(source: HTMLElement | null | undefined, goal: HeroGoal | null | undefined) {
  const from = source?.getBoundingClientRect()
  if (!source || !from?.width || flying.value || !goal?.place?.()) return
  const done = () => {
    source.style.visibility = ''
    flying.value = false
  }
  flying.value = true
  source.style.visibility = 'hidden'
  await nextTick()
  if (left) return done()
  stop = throwInto(goal, { things: () => [box.value], from, size: SIZE, done })
}

onBeforeUnmount(() => {
  left = true
  stop()
})
defineExpose({ toss })
</script>

<style scoped>
.parcel-toss {
  position: fixed;
  top: 0;
  left: 0;
  z-index: 2000;
  pointer-events: none;
  will-change: transform;
}
.parcel-toss :deep(.parcel-cube__shadow) { display: none; }
</style>
