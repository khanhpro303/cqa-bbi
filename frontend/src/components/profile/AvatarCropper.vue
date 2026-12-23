<template>
  <div>
    <div
      class="cropper"
      tabindex="0"
      role="group"
      :aria-label="$t('avatar_crop_area')"
      @pointerdown="grab"
      @pointermove="drag"
      @pointerup="release"
      @pointercancel="release"
      @wheel.prevent="onWheel"
      @keydown="onKey"
    >
      <div ref="frame" class="cropper__frame">
        <canvas ref="view" class="cropper__photo" :style="placement" aria-hidden="true" />
        <span class="cropper__ring" />
      </div>
    </div>

    <div class="d-flex align-center ga-1 mt-2">
      <v-btn icon="mdi-minus" size="small" variant="text" :disabled="zoom <= 1" :aria-label="$t('avatar_zoom_out')" @click="zoomBy(1 / STEP)" />
      <!-- Log scale: every step feels the same, near or far. -->
      <v-slider
        :model-value="Math.log2(zoom)"
        :min="0"
        :max="Math.log2(highest)"
        :step="0.01"
        :disabled="highest === 1"
        :aria-label="$t('avatar_zoom')"
        color="primary"
        density="compact"
        hide-details
        @update:model-value="zoomBy(2 ** $event / zoom)"
      />
      <v-btn icon="mdi-plus" size="small" variant="text" :disabled="zoom >= highest" :aria-label="$t('avatar_zoom_in')" @click="zoomBy(STEP)" />
      <v-btn icon="mdi-rotate-right" size="small" variant="text" :aria-label="$t('avatar_rotate')" :title="$t('avatar_rotate')" data-testid="avatar-rotate" @click="rotate" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { centerCrop, maxZoom, moveCrop, rotateCrop, zoomOf, type Grip } from '../../utils/avatarCrop'
import { canvasToJpeg, paint } from '../../utils/photo'

const props = defineProps<{
  /** The upright photo; see photoToCanvas. */
  photo: HTMLCanvasElement
}>()

const STEP = 1.25
// The server scales down to the size it keeps; this only bounds the upload.
const OUTPUT_SIDE = 1024
const CENTER = { x: 0.5, y: 0.5 }

const frame = ref<HTMLElement>()
const view = ref<HTMLCanvasElement>()
const photo = shallowRef(props.photo)
const crop = ref(centerCrop(props.photo))
const zoom = computed(() => zoomOf(photo.value, crop.value))
const highest = computed(() => maxZoom(photo.value))

// Percentages of the frame, so the picture follows the dialog's size by itself.
const placement = computed(() => {
  const { x, y, size } = crop.value
  const percent = (pixels: number) => `${(pixels / size) * 100}%`
  return { left: percent(-x), top: percent(-y), width: percent(photo.value.width), height: percent(photo.value.height) }
})

function show() {
  const canvas = view.value
  if (!canvas) return
  canvas.width = photo.value.width
  canvas.height = photo.value.height
  canvas.getContext('2d')?.drawImage(photo.value, 0, 0)
}
onMounted(show)
watch(photo, show)
watch(() => props.photo, next => {
  photo.value = next
  crop.value = centerCrop(next)
})

function move(from: Grip, to: Grip) {
  crop.value = moveCrop(photo.value, crop.value, from, to)
}
const zoomBy = (factor: number, at = CENTER) => move({ ...at, spread: 1 }, { ...at, spread: factor })

function pointIn(event: MouseEvent) {
  const box = frame.value!.getBoundingClientRect()
  return { x: (event.clientX - box.left) / box.width, y: (event.clientY - box.top) / box.height }
}

const pointers = new Map<number, { x: number; y: number }>()
function grip(): Grip {
  const [a, b] = [...pointers.values()]
  if (!b) return { ...a!, spread: 1 }
  return { x: (a!.x + b.x) / 2, y: (a!.y + b.y) / 2, spread: Math.max(0.05, Math.hypot(a!.x - b.x, a!.y - b.y)) }
}

function grab(event: PointerEvent) {
  if (event.button || pointers.size === 2) return
  ;(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId)
  pointers.set(event.pointerId, pointIn(event))
}
function drag(event: PointerEvent) {
  if (!pointers.has(event.pointerId)) return
  const from = grip()
  pointers.set(event.pointerId, pointIn(event))
  move(from, grip())
}
function release(event: PointerEvent) {
  pointers.delete(event.pointerId)
}

function onWheel(event: WheelEvent) {
  // Some mice report lines instead of pixels.
  const pixels = event.deltaMode ? event.deltaY * 30 : event.deltaY
  zoomBy(Math.exp(-pixels * 0.002), pointIn(event))
}

const NUDGE: Record<string, [number, number]> = {
  ArrowLeft: [-0.02, 0], ArrowRight: [0.02, 0], ArrowUp: [0, -0.02], ArrowDown: [0, 0.02],
}
function onKey(event: KeyboardEvent) {
  const nudge = NUDGE[event.key]
  if (nudge) move({ ...CENTER, spread: 1 }, { x: 0.5 + nudge[0], y: 0.5 + nudge[1], spread: 1 })
  else if (event.key === '+' || event.key === '=') zoomBy(STEP)
  else if (event.key === '-') zoomBy(1 / STEP)
  else return
  event.preventDefault()
}

function rotate() {
  const before = photo.value
  const turned = rotateCrop(before, crop.value)
  photo.value = paint(before.height, before.width, context => {
    context.translate(before.height, 0)
    context.rotate(Math.PI / 2)
    context.drawImage(before, 0, 0)
  })
  crop.value = turned
}

/** The square inside the frame, as a JPEG. */
function result(): Promise<Blob> {
  const { x, y, size } = crop.value
  const side = Math.min(OUTPUT_SIDE, Math.round(size))
  return canvasToJpeg(paint(side, side, context => context.drawImage(photo.value, x, y, size, size, 0, 0, side, side)))
}
defineExpose({ result })
</script>

<style scoped>
.cropper {
  display: grid;
  place-items: center;
  height: 300px;
  overflow: hidden;
  border-radius: 12px;
  background: #16181d;
  cursor: grab;
  /* The page must not scroll or zoom while someone moves the photo. */
  touch-action: none;
  user-select: none;
}
.cropper:active { cursor: grabbing; }
.cropper:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.cropper__frame { position: relative; height: 256px; aspect-ratio: 1; }
.cropper__photo { position: absolute; max-width: none; pointer-events: none; }
.cropper__ring {
  position: absolute;
  inset: 0;
  border-radius: 50%;
  outline: 2px solid #fff;
  /* Dims what will be cut off, but keeps it visible. */
  box-shadow: 0 0 0 1000px rgba(12, 14, 18, 0.62);
  pointer-events: none;
}
</style>
