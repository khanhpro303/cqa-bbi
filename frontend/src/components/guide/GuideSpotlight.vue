<!--
  Dims the page except for one element and keeps the slotted window beside it.
  One animation loop owns the hole, the ring and the window, so they stay
  together while the page scrolls, loads or changes under them.
-->
<template>
  <div class="guide-spotlight">
    <svg class="guide-scrim" aria-hidden="true"><path ref="scrim" fill-rule="evenodd" /></svg>
    <div ref="ring" class="guide-ring" :class="{ 'guide-ring--on': lit }" aria-hidden="true" />
    <div ref="card" class="guide-card" :class="{ 'guide-card--moving': placed }"><slot /></div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { clippingAncestors, findTarget, holeFor, mixBox, placeWindow, scrimPath, scrollOffset, WINDOW_GAP, WINDOW_MARGIN, type Box } from './geometry'

const props = defineProps<{
  /** data-guide name of the element to light up. */
  target: string
  /** data-guide name to light up when the target is not on the page. */
  fallback?: string
  /** False while the page of the step is still opening. */
  ready: boolean
  phone: boolean
}>()
const emit = defineEmits<{
  /** The element of this step is on screen. */
  lit: []
  /** The person used the lit element itself. */
  touch: []
}>()

const MOVE_MS = 520
const WAIT_MS = 4000
const FALLBACK_WAIT_MS = 1200
// Content that loads above the element may still push it away for a moment.
const SETTLE_MS = 1500
const LOOK_EVERY_MS = 80
const ease = (t: number) => 1 - (1 - t) ** 5
const stillMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)')

const scrim = ref<SVGPathElement | null>(null)
const ring = ref<HTMLElement | null>(null)
const card = ref<HTMLElement | null>(null)
const lit = ref(false)
const placed = ref(false)

let frameHandle = 0
let element: HTMLElement | null = null
let clips: HTMLElement[] = []
let isStandIn = false
let lookingSince = 0
let lookAgainAt = 0
let settleUntil = 0
let drawn: Box = { x: window.innerWidth / 2, y: window.innerHeight / 2, width: 0, height: 0 }
let from: Box = drawn
let rest: Box = drawn
let movingSince = 0
let open = false
let lastPath = ''
let lastPosition = { x: NaN, y: NaN }

function startMove(now: number) {
  from = drawn
  movingSince = now
}

function use(found: HTMLElement, standIn: boolean, now: number) {
  element = found
  isStandIn = standIn
  clips = clippingAncestors(found)
  settleUntil = now + SETTLE_MS
  startMove(now)
  // The tab strips and side menu around the element first, then the page.
  found.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' })
  bringIntoView()
  if (!lit.value) {
    lit.value = true
    emit('lit')
  }
}

function look(now: number) {
  // A screen that got wider or narrower can hide the element and show its twin.
  if (element?.getBoundingClientRect().width && !isStandIn) return
  if (now < lookAgainAt) return
  lookAgainAt = now + LOOK_EVERY_MS
  const found = findTarget(props.target)
  if (found) use(found, false, now)
  else if (element && !element.isConnected) element = null
  else if (!element) {
    const waited = now - lookingSince
    const standIn = (props.fallback && waited > FALLBACK_WAIT_MS && findTarget(props.fallback)) || (waited > WAIT_MS && findTarget('page'))
    if (standIn) use(standIn, true, now)
  }
}

function bringIntoView() {
  if (!element) return
  const bar = document.querySelector('.v-app-bar')?.getBoundingClientRect()
  const cardHeight = card.value?.offsetHeight ?? 0
  const free = {
    top: Math.max(0, bar?.bottom ?? 0) + WINDOW_MARGIN,
    bottom: window.innerHeight - (props.phone ? cardHeight + WINDOW_MARGIN + WINDOW_GAP : 0) - WINDOW_MARGIN,
  }
  const before = element.getBoundingClientRect()
  const offset = Math.round(scrollOffset(before, free))
  if (!offset) return
  const page = window.scrollY
  window.scrollBy({ top: offset, behavior: 'instant' })
  // The menu and the app bar do not move with the page: leave the page as it was.
  if (element.getBoundingClientRect().top === before.top) window.scrollTo({ top: page, behavior: 'instant' })
}

function draw(now: number) {
  const viewport = { width: window.innerWidth, height: window.innerHeight }
  const hole = element?.isConnected ? holeFor(element, clips, viewport) : null
  if (!!hole !== open) {
    open = !!hole
    startMove(now)
    rest = { x: drawn.x + drawn.width / 2, y: drawn.y + drawn.height / 2, width: 0, height: 0 }
  }
  const goal = hole ?? rest
  const passed = stillMotion?.matches ? 1 : Math.min(1, (now - movingSince) / MOVE_MS)
  drawn = passed < 1 ? mixBox(from, goal, ease(passed)) : goal

  const path = scrimPath(viewport, drawn)
  if (path !== lastPath) {
    lastPath = path
    scrim.value?.setAttribute('d', path)
    if (ring.value) {
      ring.value.style.transform = `translate(${drawn.x}px, ${drawn.y}px)`
      ring.value.style.width = `${drawn.width}px`
      ring.value.style.height = `${drawn.height}px`
    }
  }
  placeCard(hole, viewport)
}

function placeCard(hole: Box | null, viewport: { width: number; height: number }) {
  if (!card.value || (!hole && placed.value)) return
  const size = { width: card.value.offsetWidth, height: card.value.offsetHeight }
  if (!size.width) return
  const position = placeWindow(hole, size, viewport, props.phone)
  if (Math.abs(position.x - lastPosition.x) < 1 && Math.abs(position.y - lastPosition.y) < 1) return
  lastPosition = position
  card.value.style.transform = `translate(${Math.round(position.x)}px, ${Math.round(position.y)}px)`
  // From the second position on, the window glides.
  if (!placed.value) requestAnimationFrame(() => { placed.value = true })
}

function frame(now: number) {
  frameHandle = requestAnimationFrame(frame)
  if (props.ready) {
    look(now)
    if (now < settleUntil) bringIntoView()
  }
  draw(now)
}

watch(() => [props.target, props.ready] as const, ([, ready]) => {
  element = null
  isStandIn = false
  lit.value = false
  settleUntil = 0
  if (ready) {
    lookingSince = performance.now()
    lookAgainAt = 0
  }
}, { immediate: true })

const letGo = () => { settleUntil = 0 }

function onClick(event: MouseEvent) {
  const clicked = event.target as Node | null
  // Clicks beside the lit element land on the scrim and do nothing.
  if (!clicked || card.value?.contains(clicked) || clicked === scrim.value) return
  if (element?.contains(clicked)) emit('touch')
}

onMounted(() => {
  frameHandle = requestAnimationFrame(frame)
  window.addEventListener('wheel', letGo, { passive: true })
  window.addEventListener('touchmove', letGo, { passive: true })
  document.addEventListener('click', onClick, true)
})
onBeforeUnmount(() => {
  cancelAnimationFrame(frameHandle)
  window.removeEventListener('wheel', letGo)
  window.removeEventListener('touchmove', letGo)
  document.removeEventListener('click', onClick, true)
})
</script>

<style scoped>
.guide-spotlight {
  --guide-ease: cubic-bezier(0.22, 1, 0.36, 1);
  position: fixed;
  inset: 0;
  z-index: 2400;
  pointer-events: none;
  animation: guide-appear 240ms ease-out;
}
@keyframes guide-appear { from { opacity: 0; } }

.guide-scrim { position: absolute; inset: 0; width: 100%; height: 100%; }
.guide-scrim path { fill: rgba(12, 14, 20, 0.58); pointer-events: fill; }
.v-theme--dark .guide-scrim path { fill: rgba(0, 0, 0, 0.72); }

.guide-ring {
  position: absolute;
  top: 0;
  left: 0;
  border-radius: 14px;
  box-shadow: 0 0 0 2px rgb(var(--v-theme-primary)), 0 0 0 6px rgba(var(--v-theme-primary), 0.24);
  opacity: 0;
  transition: opacity 180ms ease-out;
}
.guide-ring--on { opacity: 1; }
.guide-ring::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  opacity: 0;
}
/* Three pulses, then still: motion that never stops keeps people from reading. */
.guide-ring--on::after { animation: guide-pulse 1.4s ease-out 420ms 3; }
@keyframes guide-pulse {
  from { opacity: 0.55; box-shadow: 0 0 0 2px rgb(var(--v-theme-primary)); }
  to { opacity: 0; box-shadow: 0 0 0 18px rgb(var(--v-theme-primary)); }
}

.guide-card { position: absolute; top: 0; left: 0; max-width: calc(100vw - 16px); pointer-events: auto; will-change: transform; }
.guide-card--moving { transition: transform 520ms var(--guide-ease); }

@media (prefers-reduced-motion: reduce) {
  .guide-spotlight { animation: none; }
  .guide-card--moving { transition: none; }
  .guide-ring--on::after { animation: none; }
}
</style>
