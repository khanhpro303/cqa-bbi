<!--
  The red thread: from the message of the customer that work began at, along the edge of
  the conversation, to the thread that does it. It follows both while they scroll, light
  runs along it while the agent works, and it turns amber when the agent waits for the
  person. Decoration: the chip and the quote at its two ends say the same in words.
-->
<template>
  <svg ref="svg" class="red-thread" :class="`is-${state}`" aria-hidden="true">
    <path ref="line" class="red-thread__line" pathLength="1" />
    <path ref="light" class="red-thread__light" pathLength="1" />
    <circle ref="knot" r="3.5" />
    <circle ref="end" r="3.5" />
  </svg>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'
import type { WorkState } from '../../stores/conversations'
import { EASE, still } from './motion'

const props = defineProps<{
  /** The card that holds the conversation and the lane. */
  desk: HTMLElement | null
  scroller: () => HTMLElement | null
  messageId: string
  /** The open thread: another one is drawn anew. */
  threadId: string
  state: WorkState
}>()
const svg = useTemplateRef('svg')
const line = useTemplateRef('line')
const light = useTemplateRef('light')
const knot = useTemplateRef('knot')
const end = useTemplateRef('end')

/** From the border of the lane to where the thread runs down. */
const GUTTER = 22
const ROUND = 16
/** How long everything around it moves after something opens. */
const MOVING = 760
let frame = 0
let until = 0

function draw() {
  const { desk } = props, box = props.scroller(), quote = desk?.querySelector<HTMLElement>('[data-thread-end]')
  const lane = quote?.closest<HTMLElement>('.lane')
  if (!svg.value || !desk || !box || !quote || !lane) { if (svg.value) svg.value.style.opacity = '0'; return }
  const frameBox = desk.getBoundingClientRect(), view = box.getBoundingClientRect(), to = quote.getBoundingClientRect(), side = lane.getBoundingClientRect()
  const chip = desk.querySelector<HTMLElement>(`[data-work-anchor="${CSS.escape(props.messageId)}"]`)?.getBoundingClientRect()
  const x = (value: number) => Math.round((value - frameBox.left) * 2) / 2, y = (value: number) => Math.round((value - frameBox.top) * 2) / 2
  const gx = x(Math.min(view.right, side.left)) - GUTTER
  const ex = x(to.left), ey = y(Math.min(Math.max(to.top + 22, side.top + 70), side.bottom - 70))
  // Scrolled out of sight, or not loaded: the thread comes from beyond that edge.
  const seen = !!chip && chip.top + chip.height / 2 > view.top + 4 && chip.top + chip.height / 2 < view.bottom - 4 && x(chip.right) < gx
  const sy = seen ? y(chip.top + chip.height / 2) : chip && chip.top > view.top ? y(view.bottom) : y(view.top)
  const sx = seen ? x(chip.right) : gx
  const down = ey >= sy ? 1 : -1, r = Math.min(ROUND, Math.abs(ey - sy) / 2, Math.max(0, gx - sx) || ROUND)
  const d = seen
    ? `M${sx} ${sy}H${gx - r}Q${gx} ${sy} ${gx} ${sy + r * down}V${ey - r * down}Q${gx} ${ey} ${gx + r} ${ey}H${ex}`
    : `M${gx} ${sy}V${ey - r * down}Q${gx} ${ey} ${gx + r} ${ey}H${ex}`
  svg.value.style.opacity = ex > gx ? '' : '0'
  line.value?.setAttribute('d', d)
  light.value?.setAttribute('d', d)
  knot.value?.setAttribute('cx', String(sx))
  knot.value?.setAttribute('cy', String(sy))
  knot.value?.setAttribute('visibility', seen ? 'visible' : 'hidden')
  end.value?.setAttribute('cx', String(ex))
  end.value?.setAttribute('cy', String(ey))
}
function follow() {
  cancelAnimationFrame(frame)
  frame = requestAnimationFrame(now => {
    draw()
    if (now < until) follow()
  })
}
/** Something opens or closes: draws along until it is done. */
function settle() { until = performance.now() + MOVING; follow() }

/** Spins it out from the message to the thread. */
function spin() {
  settle()
  if (still()) return
  line.value?.animate?.([{ strokeDashoffset: 1 }, { strokeDashoffset: 0 }], { duration: 680, easing: EASE, fill: 'backwards' })
  end.value?.animate?.([{ opacity: 0, r: 0 }, { opacity: 1, r: 3.5 }], { duration: 260, delay: 520, easing: EASE, fill: 'backwards' })
}

const sizes = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => settle())
onMounted(() => {
  spin()
  props.desk?.addEventListener('scroll', follow, { passive: true, capture: true })
  if (props.desk) sizes?.observe(props.desk)
  const box = props.scroller()
  if (box) { sizes?.observe(box); if (box.firstElementChild) sizes?.observe(box.firstElementChild) }
})
onBeforeUnmount(() => {
  cancelAnimationFrame(frame)
  props.desk?.removeEventListener('scroll', follow, { capture: true })
  sizes?.disconnect()
})
// A new thread gets its id with the first answer: that is still the same one.
watch(() => [props.threadId, props.messageId] as const, ([id, message], [idBefore, messageBefore]) => { if (message !== messageBefore || idBefore !== 'new') { if (id) spin() } else settle() }, { flush: 'post' })
watch(() => props.state, (state, before) => {
  settle()
  // Done: the answer runs back along it to the message.
  if (state === 'done' && before !== 'done' && !still()) light.value?.animate?.([{ strokeDashoffset: -1, opacity: 1 }, { strokeDashoffset: 0.12, opacity: 1 }], { duration: 900, easing: 'ease-in-out' })
}, { flush: 'post' })
defineExpose({ settle })
</script>

<style scoped>
.red-thread { --thread-tone: var(--v-theme-primary); position: absolute; inset: 0; z-index: 2; inline-size: 100%; block-size: 100%; overflow: hidden; pointer-events: none; transition: opacity 0.2s ease; }
.red-thread.is-waiting { --thread-tone: var(--v-theme-warning); }
path { fill: none; stroke-linecap: round; stroke-linejoin: round; }
.red-thread__line { stroke: rgb(var(--thread-tone)); stroke-width: 1.75; stroke-dasharray: 1; transition: stroke 0.4s ease; }
.red-thread__light { stroke: color-mix(in srgb, rgb(var(--thread-tone)) 45%, #fff); stroke-width: 3; stroke-dasharray: 0.09 1.2; opacity: 0; }
circle { fill: rgb(var(--thread-tone)); stroke: rgb(var(--v-theme-surface)); stroke-width: 1.5; transition: fill 0.4s ease; }
.is-answering .red-thread__light, .is-working .red-thread__light { opacity: 1; animation: thread-light 1.9s cubic-bezier(0.5, 0.1, 0.4, 1) infinite; }
@keyframes thread-light { from { stroke-dashoffset: 0.09; } to { stroke-dashoffset: -1.05; } }
@media (prefers-reduced-motion: reduce) { .is-answering .red-thread__light, .is-working .red-thread__light { opacity: 0; animation: none; } }
</style>
