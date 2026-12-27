<!--
  A bot is at work: a small field of dots with light running through it, beside
  the words in the slot. Every few seconds the light changes its figure: a wave,
  a comet that winds through the rows, a ripple, two strands around each other.
  What the bot then says comes in with `v-ascii-reveal`.
-->
<template>
  <span class="bot-waiting" :class="{ 'is-large': large }" data-testid="bot-waiting">
    <canvas ref="canvas" class="bot-waiting__dots" :style="{ width: `${width}px`, height: `${height}px` }" aria-hidden="true" />
    <span v-if="$slots.default" class="bot-waiting__words"><slot /></span>
  </span>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, useTemplateRef } from 'vue'
import { light } from './botWaiting'

const props = defineProps<{ /** Alone in the middle of a dialog. */ large?: boolean }>()
const field = computed(() => (props.large ? { columns: 19, rows: 6, gap: 8, dot: 2.6 } : { columns: 11, rows: 4, gap: 5.5, dot: 1.9 }))
const width = computed(() => field.value.columns * field.value.gap)
const height = computed(() => field.value.rows * field.value.gap)

const canvas = useTemplateRef('canvas')
let frame = 0
let drawn = -Infinity
onMounted(() => {
  const el = canvas.value
  const pen = el?.getContext?.('2d')
  if (!el || !pen) return
  const still = !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
  const sharp = Math.min(window.devicePixelRatio || 1, 2)
  const { columns, rows, gap, dot } = field.value
  el.width = Math.round(width.value * sharp)
  el.height = Math.round(height.value * sharp)
  const began = performance.now()

  function draw(now: number) {
    if (!still) frame = requestAnimationFrame(draw)
    if (now - drawn < 30) return // 30 pictures a second are enough for dots
    drawn = now
    pen!.setTransform(sharp, 0, 0, sharp, 0, 0)
    pen!.clearRect(0, 0, width.value, height.value)
    pen!.fillStyle = getComputedStyle(el!).color // the theme may change meanwhile
    for (let y = 0; y < rows; y++) for (let x = 0; x < columns; x++) {
      const lit = light(still ? 0 : (now - began) / 1000, x, y, columns, rows)
      pen!.globalAlpha = 0.16 + 0.84 * lit
      pen!.beginPath()
      pen!.arc((x + 0.5) * gap, (y + 0.5) * gap, dot * (0.45 + 0.55 * lit), 0, Math.PI * 2)
      pen!.fill()
    }
  }
  draw(began)
})
onBeforeUnmount(() => cancelAnimationFrame(frame))
</script>

<style scoped>
.bot-waiting { display: inline-flex; align-items: center; gap: 10px; max-width: 100%; vertical-align: middle; }
.bot-waiting.is-large { display: flex; flex-direction: column; justify-content: center; gap: 16px; }
.bot-waiting__dots { flex: none; color: rgb(var(--v-theme-primary)); }
.bot-waiting__words { min-width: 0; }
</style>
