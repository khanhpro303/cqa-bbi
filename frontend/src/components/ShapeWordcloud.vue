<template>
  <div>
    <v-select
      v-model="shape"
      :items="shapes"
      :label="t('qualityInsight.shapeLabel')"
      density="compact"
      variant="outlined"
      hide-details
      class="shape-select mt-3"
    />
    <div class="cloud-frame">
      <div
        ref="host"
        class="wordcloud"
        role="group"
        :aria-label="t('qualityInsight.cloudTitle', { title })"
        @wordclouddrawn="decorateWord"
        @wordcloudstop="finishRender"
        @click="selectWord"
        @keydown="activateWord"
      />
    </div>
    <p v-if="renderError" class="text-caption text-medium-emphasis">{{ t('qualityInsight.renderError') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import WordCloud from 'wordcloud'
import type { AggregateItem } from '../utils/service-quality'

const props = defineProps<{ items: AggregateItem[]; title: string }>()
const emit = defineEmits<{ select: [key: string] }>()
const { t, locale } = useI18n()
const shapes = computed(() => [
  { title: t('qualityInsight.circle'), value: 'circle' },
  { title: t('qualityInsight.diamond'), value: 'diamond' },
  { title: t('qualityInsight.star'), value: 'star' },
])
const shape = ref('circle')
const host = ref<HTMLDivElement | null>(null)
const renderError = ref(false)
let observer: ResizeObserver | undefined
let frame = 0
let disposed = false
let maskedRender = true

const GRID_SIZE = 4
const FONT_WEIGHT = '600'
// Fallback glyph width for a 600-weight UI font when canvas text metrics are unavailable.
const FALLBACK_WIDTH_EM = .58
// Vietnamese stacked diacritics make glyphs taller than one em.
const LINE_HEIGHT_EM = 1.1
// Share of the shape that packed words can cover; the spiral leaves gaps.
const FILL_RATIO = .65
const MIN_FONT = 11
const MAX_FONT = 96
// Keep a visible size gap between frequent and rare keywords in crowded clouds;
// shrinkToFit still reduces words that cannot be placed.
const MIN_TOP_FONT = 36
const MEASURE_FONT = 100

interface SizedLabel { widthEm: number; rank: number }
interface ShapeRadii { rx: number; ry: number }

let measureContext: CanvasRenderingContext2D | null | undefined

// Shapes stretch to the host box so the rendered area is used in both directions.
function shapeRadii(width: number, height: number): ShapeRadii {
  return { rx: Math.max(width / 2 - 6, 1), ry: Math.max(height / 2 - 6, 1) }
}

function shapeArea({ rx, ry }: ShapeRadii) {
  if (shape.value === 'circle') return Math.PI * rx * ry
  if (shape.value === 'diamond') return 2 * rx * ry
  // Five-point star whose inner radius is half of the outer radius.
  return 5 * rx * (ry * .5) * Math.sin(Math.PI / 5)
}

// Widest horizontal run near the shape centre that one word can occupy.
function shapeSpan({ rx }: ShapeRadii) {
  if (shape.value === 'circle') return 1.9 * rx
  if (shape.value === 'diamond') return 1.5 * rx
  return rx
}

function textWidthEm(label: string, fontFamily: string) {
  if (measureContext === undefined) measureContext = document.createElement('canvas').getContext('2d')
  if (typeof measureContext?.measureText === 'function') {
    measureContext.font = `${FONT_WEIGHT} ${MEASURE_FONT}px ${fontFamily}`
    const width = measureContext.measureText(label).width
    if (width > 0) return width / MEASURE_FONT
  }
  return Math.max([...label.normalize('NFC')].length, 1) * FALLBACK_WIDTH_EM
}

function fontSize(top: number, label: SizedLabel, span: number) {
  // Fit long labels independently; one rare phrase must not flatten the size
  // scale of every other keyword. shrinkToFit handles any remaining overflow.
  return Math.max(MIN_FONT, Math.min(
    MIN_FONT + (top - MIN_FONT) * label.rank,
    span / label.widthEm,
  ))
}

/**
 * Largest top font size whose estimated text area fits inside the shape. It
 * grows when there are few or short keywords and shrinks as the cloud fills.
 */
function fitTopFont(labels: SizedLabel[], radii: ShapeRadii) {
  const budget = FILL_RATIO * shapeArea(radii)
  const span = shapeSpan(radii)
  const fits = (top: number) => {
    let area = 0
    for (const label of labels) {
      const size = fontSize(top, label, span)
      const width = size * label.widthEm
      area += (width + GRID_SIZE) * (size * LINE_HEIGHT_EM + GRID_SIZE)
    }
    return area <= budget
  }
  let low = MIN_FONT
  const ceiling = Math.max(MIN_FONT, Math.min(MAX_FONT, Math.min(radii.rx, radii.ry) * .6))
  let high = ceiling
  if (fits(high)) return high
  for (let step = 0; step < 20; step++) {
    const middle = (low + high) / 2
    if (fits(middle)) low = middle
    else high = middle
  }
  return Math.max(low, Math.min(MIN_TOP_FONT, ceiling))
}

function renderCloud(useMask: boolean | number = true) {
  const element = host.value
  if (!element || disposed || !element.clientWidth) return
  renderError.value = !WordCloud.isSupported
  if (renderError.value) return
  maskedRender = useMask !== false
  const mask = createShapeMask(element.clientWidth, element.clientHeight)
  if (!mask) {
    renderError.value = true
    return
  }
  const fontFamily = getComputedStyle(element).fontFamily
  const radii = shapeRadii(element.clientWidth, element.clientHeight)
  const counts = props.items.map(item => item.count)
  const max = Math.max(...counts, 1)
  const min = Math.min(...counts, 1)
  const labels: SizedLabel[] = props.items.map(item => ({
    widthEm: textWidthEm(item.label, fontFamily),
    // Preserve count differences instead of compressing dominant keywords
    // toward the long tail with a square-root scale.
    rank: max === min ? 1 : (item.count - min) / (max - min),
  }))
  const top = fitTopFont(labels, radii)
  // Layout weights can be mutated by shrinkToFit; keep source counts untouched.
  const list: WordCloud.ListEntry[] = props.items.map((item, index) => [
    item.label,
    fontSize(top, labels[index]!, shapeSpan(radii)),
    item.key,
  ])
  let colorIndex = 0
  element.dispatchEvent(new CustomEvent('wordcloudstart'))
  element.style.transform = ''
  element.replaceChildren()
  WordCloud(maskedRender ? [mask, element] : element, {
    list,
    clearCanvas: !maskedRender,
    shape: shape.value,
    // Spiral outward in the box's aspect ratio so words reach the stretched edges.
    ellipticity: radii.ry / radii.rx,
    gridSize: GRID_SIZE,
    fontFamily,
    fontWeight: FONT_WEIGHT,
    weightFactor: 1,
    minSize: 10,
    shrinkToFit: true,
    drawOutOfBound: false,
    rotateRatio: 0,
    minRotation: -Math.PI / 2,
    maxRotation: Math.PI / 2,
    rotationSteps: 2,
    shuffle: false,
    backgroundColor: 'transparent',
    color: () => `var(--cloud-${colorIndex++ % 5 + 1})`,
    classes: 'cloud-word',
    abortThreshold: 500,
    wait: 1,
  })
}

// Fit the packed words as a group so wider panels keep the same labels and hit targets.
function fitCloud(element: HTMLElement) {
  const box = element.getBoundingClientRect()
  if (box.width <= 240) return
  const range = document.createRange()
  range.selectNodeContents(element)
  const words = range.getBoundingClientRect()
  if (!words.width || !words.height) return
  // Reserve room for focus outlines and avoid magnifying a lone short word too far.
  const scale = Math.min(1.4, (box.width - 16) / words.width, (box.height - 16) / words.height)
  if (scale <= 1) return
  const x = box.width / 2 - (words.left - box.left + words.width / 2) * scale
  const y = box.height / 2 - (words.top - box.top + words.height / 2) * scale
  element.style.transform = `translate(${x}px, ${y}px) scale(${scale})`
}

function finishRender() {
  const element = host.value
  if (!element || disposed || !props.items.length) return
  if (element.children.length) return fitCloud(element)
  if (maskedRender) {
    // Some browsers alter canvas pixels. The mask can then reserve every grid
    // cell; retry using the library's shape placement without pixel comparison.
    maskedRender = false
    cancelAnimationFrame(frame)
    frame = requestAnimationFrame(() => renderCloud(false))
  } else {
    renderError.value = true
  }
}

function createShapeMask(width: number, height: number): HTMLCanvasElement | null {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const context = canvas.getContext('2d')
  if (!context) return null
  // Opaque pixels reserve the area outside the shape in the library's grid.
  context.fillStyle = '#000'
  context.fillRect(0, 0, width, height)
  context.globalCompositeOperation = 'destination-out'
  context.beginPath()
  const { rx, ry } = shapeRadii(width, height)
  const x = width / 2
  const y = height / 2
  if (shape.value === 'circle') {
    context.ellipse(x, y, rx, ry, 0, 0, 2 * Math.PI)
  } else {
    const points = shape.value === 'star' ? 10 : 4
    for (let index = 0; index < points; index++) {
      const angle = -Math.PI / 2 + index * 2 * Math.PI / points
      const distance = shape.value === 'star' && index % 2 ? .5 : 1
      const px = x + Math.cos(angle) * rx * distance
      const py = y + Math.sin(angle) * ry * distance
      if (index === 0) context.moveTo(px, py)
      else context.lineTo(px, py)
    }
    context.closePath()
  }
  context.fill()
  return canvas
}

function scheduleRender() {
  if (disposed) return
  cancelAnimationFrame(frame)
  frame = requestAnimationFrame(renderCloud)
}

function decorateWord(event: Event) {
  const { item, drawn } = (event as CustomEvent<{ item: WordCloud.ListEntry; drawn: boolean }>).detail
  if (!drawn) return
  const source = props.items.find(source => source.key === item[2])
  const span = host.value?.lastElementChild
  if (!source || !(span instanceof HTMLElement)) return
  span.dataset.keyword = source.key
  span.tabIndex = 0
  span.setAttribute('role', 'button')
  span.setAttribute('aria-label', t('qualityInsight.wordSource', { label: source.label, count: source.count }))
  span.title = t('qualityInsight.wordCount', { label: source.label, count: source.count })
}

function selectWord(event: Event) {
  const target = (event.target as HTMLElement).closest<HTMLElement>('[data-keyword]')
  const key = target?.dataset.keyword
  if (key && host.value?.contains(target)) emit('select', key)
}

function activateWord(event: KeyboardEvent) {
  if (event.key !== 'Enter' && event.key !== ' ') return
  event.preventDefault()
  selectWord(event)
}

watch([() => props.items, shape, locale], scheduleRender, { deep: true })
onMounted(() => {
  observer = new ResizeObserver(scheduleRender)
  if (host.value) observer.observe(host.value)
  scheduleRender()
  // Re-measure after the application font has loaded.
  document.fonts?.ready.then(scheduleRender)
})
onBeforeUnmount(() => {
  disposed = true
  cancelAnimationFrame(frame)
  observer?.disconnect()
  // Stop this host's layout and listeners without stopping other segments.
  host.value?.dispatchEvent(new CustomEvent('wordcloudstart'))
})
</script>

<style scoped>
.shape-select { max-width: 200px; }
.cloud-frame {
  width: 100%;
  aspect-ratio: 4 / 3;
  min-height: 280px;
  max-height: 380px;
  overflow: clip;
  margin-top: 8px;
}
.wordcloud { position: relative; height: 100%; transform-origin: top left; }
.wordcloud :deep(.cloud-word) { cursor: pointer; }
.wordcloud :deep(.cloud-word:hover) { text-decoration: underline; }
.wordcloud :deep(.cloud-word:focus-visible) { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
</style>
