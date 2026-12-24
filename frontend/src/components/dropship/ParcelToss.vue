<template>
  <div v-if="flying" ref="box" class="parcel-toss" aria-hidden="true">
    <ParcelCube icon="mdi-package-variant-closed" tone="success" :size="SIZE" still />
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, useTemplateRef } from 'vue'
import type { HeroGoal } from '../module-hero/goal'
import ParcelCube from './ParcelCube.vue'

// The parcel of a booking that just went through, thrown from the summary to
// the scene at the top of the page. Decoration only: it waits for nothing,
// nothing waits for it, and it stays away where the scene cannot catch it.
const SIZE = 44
/** Longest wait for the page to scroll back up to the scene. */
const PATIENCE = 1400
const WIND_UP = 260
const FLIGHT = 850

const flying = ref(false)
const box = useTemplateRef<HTMLElement>('box')
let frame = 0
let source: HTMLElement | null = null

function stop() {
  cancelAnimationFrame(frame)
  if (source) source.style.visibility = ''
  source = null
  flying.value = false
}

async function toss(from: HTMLElement | null | undefined, goal: HeroGoal | null | undefined) {
  const start = from?.getBoundingClientRect()
  if (!from || !start?.width || flying.value || !goal?.place?.()) return
  const clamp = (v: number, hi: number) => Math.min(hi - SIZE, Math.max(SIZE, v))
  const x0 = clamp(start.left + start.width / 2, window.innerWidth)
  const y0 = clamp(start.top + start.height / 2, window.innerHeight)
  flying.value = true
  source = from
  from.style.visibility = 'hidden'
  if (window.scrollY > 0) window.scrollTo({ top: 0, behavior: 'smooth' })
  await nextTick()

  const began = performance.now()
  let thrown = 0
  const step = (now: number) => {
    const to = goal.place()
    const element = box.value
    if (!to || !element) return stop()
    const waited = now - began
    if (!thrown && waited > WIND_UP && (to.y > 0 || waited > PATIENCE)) {
      thrown = now
      goal.receive('reach')
    }
    const p = thrown ? Math.min(1, (now - thrown) / FLIGHT) : 0
    if (p === 1) {
      goal.receive('land')
      return stop()
    }
    // Lifted a little first, then up in an arc and down into the scene.
    const lift = Math.min(1, waited / WIND_UP)
    const y1 = y0 - 16 * lift * (2 - lift)
    const top = Math.max(SIZE / 2, Math.min(y1, to.y) - 90)
    const x = x0 + (to.x - x0) * p
    const y = (1 - p) ** 2 * y1 + 2 * p * (1 - p) * top + p * p * to.y
    const scale = (1 + 0.18 * lift) * (1 - p) + (to.size / SIZE) * p
    element.style.transform = `translate(${x}px, ${y}px) translate(-50%, -50%) rotate(${p * p * (3 - 2 * p) * 360}deg) scale(${scale})`
    frame = requestAnimationFrame(step)
  }
  step(began)
}

onBeforeUnmount(stop)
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
