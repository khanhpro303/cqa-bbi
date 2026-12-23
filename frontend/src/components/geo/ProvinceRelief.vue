<template>
  <!-- Vietnam as blocks: the taller a province, the larger its value. Pointing
       lifts one, clicking picks it, dragging turns the map. It knows nothing
       about what is counted. Screen readers get the label only, so put the same
       numbers in a list beside it. -->
  <div ref="stage" class="province-relief" :class="{ 'is-dragging': dragging, 'can-pick': !!values[active] }">
    <canvas ref="shade" class="shade" aria-hidden="true" />
    <canvas ref="canvas" class="map" role="img" :aria-label="label" data-testid="province-relief"
      @pointerdown="press" @pointermove="move" @pointerup="release" @pointercancel="cancel" @pointerleave="leave" />
    <p v-if="failed" class="failed" role="status">
      <v-icon size="28" aria-hidden="true">mdi-map-marker-off-outline</v-icon>
      <slot name="failed" />
    </p>
    <Transition name="card">
      <div v-if="cardCode && $slots.card" ref="card" class="card">
        <slot name="card" :code="cardCode" :label="provinceNames.get(cardCode) || ''" />
      </div>
    </Transition>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useTheme } from 'vuetify'
import { buildRelief, fitView, paintOrder, project, raise, spring, stepSpring, type Block, type Relief, type ReliefProvince, type Spring, type View } from './provinceRelief'
import { loadVietnamProvinces } from './vietnamMap'

const props = withDefaults(defineProps<{
  /** What each province counts, by national two-digit code. */
  values: Record<string, number>
  label: string
  /** The picked province: it stays up and the others step back. */
  selected?: string
  /** The province pointed at, here or in a list beside the map (v-model:active). */
  active?: string
}>(), { selected: '', active: '' })
const emit = defineEmits<{ 'update:active': [code: string]; select: [code: string] }>()

const PITCH = 0.84
// Heights, in degrees of latitude like the map itself.
const PLATE = 0.12
const LOWEST = 0.28
const HIGHEST = 1.25
const LIFT = 0.4
const MAX_YAW = 0.5
const DRAG_START = 5
const CARD_GAP = 30

/** A province as last drawn, reused until the view or its height changes. */
interface Solid { view: View; height: number; blocks: Block[]; walls: Record<'all' | 'left' | 'right', Path2D>; top: Path2D; body: Path2D }
interface Mover { province: ReliefProvince; height: Spring; lift: Spring; fade: Spring; wait: number; solid?: Solid; reach?: Path2D }

const stage = ref<HTMLElement>()
const canvas = ref<HTMLCanvasElement>()
const shade = ref<HTMLCanvasElement>()
const card = ref<HTMLElement>()
const failed = ref(false)
const dragging = ref(false)
const relief = shallowRef<Relief>()
const theme = useTheme()
const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
const provinceNames = computed(() => new Map(relief.value?.provinces.map(({ code, name }) => [code, name])))

let context: CanvasRenderingContext2D | null = null
let size = { width: 0, height: 0, ratio: 1 }
let movers: Mover[] = []
let order: number[] = []
let orderYaw = NaN
const pitch = spring(still ? PITCH : 0.15)
const yaw = spring(0)

// ---------- Motion: frames run only while something moves ----------

// Slower than about 40 frames a second counts as slow.
const SLOW = 26
let frame = 0
let last = 0
let slowFrames = 0
function wake() {
  if (frame || !context || !relief.value) return
  last = 0
  frame = requestAnimationFrame(tick)
}

function tick(now: number) {
  const elapsed = last ? Math.min(0.1, (now - last) / 1000) : 1 / 60
  if (last) slowFrames = Math.max(0, slowFrames + (now - last > SLOW ? 1 : -1))
  last = now
  let moving = false
  for (let left = elapsed; left > 0.0005; left -= 1 / 60) moving = advance(Math.min(left, 1 / 60))
  // A weak machine draws fewer pixels while things move, and all of them at rest.
  sharpen(moving && slowFrames > 2 ? 1 : fullRatio())
  paint()
  frame = moving ? requestAnimationFrame(tick) : 0
}

function advance(seconds: number) {
  const springs: [Spring, number?, number?][] = [[pitch, 26, 9.5], dragging.value ? [yaw, 420, 40] : [yaw, 70, 12]]
  if (cardCode.value) springs.push([cardAt.x, 210, 26], [cardAt.y, 210, 26])
  let moving = false
  for (const mover of movers) {
    springs.push([mover.lift, 260, 20], [mover.fade, 120, 22])
    if (mover.wait > 0 && !still) {
      mover.wait -= seconds
      moving = true
    } else springs.push([mover.height, 90, 13])
  }
  for (const [item, stiffness, damping] of springs) {
    if (still) Object.assign(item, { value: item.target, speed: 0 })
    else if (stepSpring(item, seconds, stiffness, damping)) moving = true
  }
  return moving
}

/** Points every spring at what the props ask for. */
function aim() {
  const most = Math.max(1, ...Object.values(props.values))
  for (const mover of movers) {
    const { code } = mover.province
    const value = props.values[code] || 0
    // The square root keeps a province with one customer in sight of one with hundreds.
    mover.height.target = value ? LOWEST + (HIGHEST - LOWEST) * Math.sqrt(value / most) : PLATE
    mover.lift.target = code === props.active || code === props.selected ? 1 : 0
    mover.fade.target = props.selected && code !== props.selected && code !== props.active ? 1 : 0
  }
  wake()
}

// ---------- Painting ----------

interface Look { land: [number, number]; empty: [number, number]; ink: string; surface: string; font: string; dark: boolean }
let look: Look
function readLook() {
  const style = getComputedStyle(stage.value!)
  const pair = (name: string) => style.getPropertyValue(name).trim().split(/\s+/).map(Number) as [number, number]
  look = {
    land: pair('--cqa-land'), empty: pair('--cqa-land-empty'), font: style.fontFamily, dark: theme.current.value.dark,
    ink: style.getPropertyValue('--v-theme-on-surface'), surface: style.getPropertyValue('--v-theme-surface'),
  }
}

/** A province's color: its own, stronger with height, gray while it is flat. */
function colorOf({ province, height, lift, fade }: Mover) {
  const rise = Math.min(1, Math.max(0, (height.value - PLATE) / (LOWEST - PLATE)))
  const share = Math.max(0, (height.value - LOWEST) / (HIGHEST - LOWEST))
  const own = rise * (0.55 + 0.35 * share) * (1 - 0.72 * Math.max(0, fade.value))
  const light = look.empty[0] + (look.land[0] - look.empty[0]) * own + 0.035 * lift.value
  const chroma = look.empty[1] + (look.land[1] - look.empty[1]) * own
  return (shade: number) => `oklch(${(light * shade).toFixed(3)} ${chroma.toFixed(3)} ${province.hue})`
}

function trace(path: Path2D, ring: Float64Array) {
  path.moveTo(ring[0]!, ring[1]!)
  for (let i = 2; i < ring.length; i += 2) path.lineTo(ring[i]!, ring[i + 1]!)
  path.closePath()
}

/** The walls that face the camera: all of them, then the ones turned left and right. */
function wallsOf(blocks: Block[]) {
  const all = new Path2D()
  const left = new Path2D()
  const right = new Path2D()
  for (const { foot, top } of blocks) {
    for (let i = 0; i < foot.length; i += 2) {
      const next = (i + 2) % foot.length
      const dx = foot[next]! - foot[i]!
      if (dx >= 0) continue
      const dy = foot[next + 1]! - foot[i + 1]!
      const side = dy / Math.hypot(dx, dy)
      for (const path of side > 0.45 ? [all, right] : side < -0.45 ? [all, left] : [all]) {
        path.moveTo(foot[i]!, foot[i + 1]!)
        path.lineTo(foot[next]!, foot[next + 1]!)
        path.lineTo(top[next]!, top[next + 1]!)
        path.lineTo(top[i]!, top[i + 1]!)
        path.closePath()
      }
    }
  }
  return { all, left, right }
}

function solidOf(mover: Mover, view: View): Solid {
  const height = Math.max(0.02, mover.height.value + LIFT * mover.lift.value)
  const { solid } = mover
  if (solid?.view === view && solid.height === height) return solid
  // Only the mainland of a province is a block; its islands stay near the sea.
  const islands = Math.min(height, PLATE + LIFT / 2 * mover.lift.value)
  const blocks = mover.province.rings.map((ring, index) => raise(view, ring, index ? islands : height))
  const walls = wallsOf(blocks)
  const top = new Path2D()
  for (const block of blocks) trace(top, block.top)
  const body = new Path2D(top)
  body.addPath(walls.all)
  return { view, height, blocks, walls, top, body }
}

const SHADE_SHRINK = 7
/** The soft shadow on the sea: a tiny picture that the browser stretches behind the map. */
function paintShade(view: View) {
  const picture = shade.value!
  picture.width = Math.ceil(size.width / SHADE_SHRINK)
  picture.height = Math.ceil(size.height / SHADE_SHRINK)
  picture.style.transform = `translate(${(view.scale * 0.16).toFixed(1)}px, ${(view.scale * 0.3).toFixed(1)}px)`
  const small = picture.getContext('2d')
  if (!small) return
  small.scale(1 / SHADE_SHRINK, 1 / SHADE_SHRINK)
  const land = new Path2D()
  for (const { solid } of movers) for (const { foot } of solid!.blocks) trace(land, foot)
  small.fill(land)
}

function paintSea(ctx: CanvasRenderingContext2D, view: View, map: Relief) {
  const open = { ...view, fold: 1 }
  ctx.beginPath()
  for (let line = -12; line <= 12; line += 1.5) {
    const [x, y] = [view.center[0], view.center[1]]
    ctx.moveTo(...project(open, x + line, y - 12, 0))
    ctx.lineTo(...project(open, x + line, y + 12, 0))
    ctx.moveTo(...project(open, x - 12, y + line, 0))
    ctx.lineTo(...project(open, x + 12, y + line, 0))
  }
  ctx.strokeStyle = `rgba(${look.ink}, .045)`
  ctx.lineWidth = 1
  ctx.stroke()
  ctx.fillStyle = `rgba(${look.ink}, .55)`
  ctx.font = `italic 500 11.5px ${look.font}`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  for (const { name, at } of map.names) ctx.fillText(name, ...project(view, at[0], at[1], 0))
}

function paintProvince(ctx: CanvasRenderingContext2D, mover: Mover) {
  const color = colorOf(mover)
  const { walls, top } = mover.solid!
  ctx.fillStyle = color(0.86)
  ctx.fill(walls.all)
  ctx.fillStyle = color(0.92)
  ctx.fill(walls.left)
  ctx.fillStyle = color(0.78)
  ctx.fill(walls.right)
  ctx.fillStyle = color(1)
  ctx.fill(top)
  const up = Math.max(0, Math.min(1, mover.lift.value))
  ctx.lineWidth = 0.75 + up
  ctx.strokeStyle = `rgba(${look.dark ? look.ink : look.surface}, ${(look.dark ? 0.22 : 0.75) + (look.dark ? 0.6 : 0.25) * up})`
  ctx.stroke(top)
}

function paintIslets(ctx: CanvasRenderingContext2D, mover: Mover, view: View) {
  const dots = new Path2D()
  mover.reach = new Path2D()
  for (const [x, y] of mover.province.islets) {
    const [sx, sy] = project(view, x, y, 0)
    const radius = 1.4 + 0.9 * Math.max(0, mover.lift.value)
    dots.moveTo(sx + radius, sy)
    dots.arc(sx, sy, radius, 0, 7)
    mover.reach.moveTo(sx + 8, sy)
    mover.reach.arc(sx, sy, 8, 0, 7)
  }
  ctx.fillStyle = colorOf(mover)(0.9)
  ctx.fill(dots)
}

/** The numbers, largest first; one that would cover another waits for its card. */
function paintCounts(ctx: CanvasRenderingContext2D, view: View) {
  const taken: { x: number; y: number; half: number }[] = []
  const lifted = (mover: Mover) => Number(mover.province.code === props.active || mover.province.code === props.selected)
  const counted = movers.filter(mover => props.values[mover.province.code])
    .sort((a, b) => lifted(b) - lifted(a) || props.values[b.province.code]! - props.values[a.province.code]!)
  ctx.font = `650 11.5px ${look.font}`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  for (const mover of counted) {
    const text = props.values[mover.province.code]!.toLocaleString('vi')
    const [x, y] = project(view, ...mover.province.label, mover.solid!.height)
    const half = Math.max(10, ctx.measureText(text).width / 2 + 6)
    if (taken.some(other => Math.abs(other.y - y) < 19 && Math.abs(other.x - x) < other.half + half)) continue
    taken.push({ x, y, half })
    const shown = Math.min(1, Math.max(0, (mover.height.value - PLATE) / (mover.height.target - PLATE)))
    ctx.globalAlpha = shown * (1 - 0.45 * Math.max(0, mover.fade.value))
    ctx.fillStyle = `rgba(${look.surface}, .94)`
    ctx.beginPath()
    ctx.roundRect(x - half, y - 9, half * 2, 18, 9)
    ctx.fill()
    ctx.fillStyle = `rgb(${look.ink})`
    ctx.fillText(text, x, y + 0.5)
  }
  ctx.globalAlpha = 1
}

/** The card travels with the frames, and a line ties it to its province. */
function paintCard(ctx: CanvasRenderingContext2D, view: View) {
  const mover = movers.find(({ province }) => province.code === cardCode.value)
  if (!mover || !card.value) return
  const [x, y] = [cardAt.x.value, cardAt.y.value]
  card.value.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px)`
  const from = project(view, ...mover.province.label, mover.solid!.height)
  if (from[0] > x) return
  const to = Math.max(y + 16, Math.min(y + cardAt.height - 16, from[1]))
  ctx.strokeStyle = ctx.fillStyle = `rgba(${look.ink}, .55)`
  ctx.lineWidth = 1.25
  ctx.beginPath()
  ctx.moveTo(...from)
  ctx.lineTo(x, to)
  ctx.stroke()
}

let view: View | undefined
function paint() {
  const map = relief.value
  if (!context || !map || !size.width) return
  const turned = !view || view.pitch !== pitch.value || view.yaw !== yaw.value
  if (!view || turned) {
    view = { ...fitView(map, size.width, size.height, pitch.value, HIGHEST), yaw: yaw.value }
  }
  for (const mover of movers) mover.solid = solidOf(mover, view)
  if (turned) paintShade(view)
  // Who stands before whom changes with the turn, not with the tilt or a height.
  if (!(Math.abs(orderYaw - yaw.value) < 0.02)) {
    order = paintOrder(movers.map(({ solid }) => solid!.blocks.map(({ foot }) => foot)))
    orderYaw = yaw.value
  }
  context.setTransform(size.ratio, 0, 0, size.ratio, 0, 0)
  context.clearRect(0, 0, size.width, size.height)
  context.lineJoin = 'round'
  paintSea(context, view, map)
  for (const mover of movers) paintIslets(context, mover, view)
  for (const index of order) paintProvince(context, movers[index]!)
  paintCard(context, view)
  paintCounts(context, view)
}

// ---------- Pointer ----------

/** The province under the pointer, the nearest to the camera first. */
function pick(event: PointerEvent) {
  const box = canvas.value!.getBoundingClientRect()
  const [x, y] = [(event.clientX - box.left) * size.ratio, (event.clientY - box.top) * size.ratio]
  const hit = [...order].reverse().map(index => movers[index]!).find(({ solid }) => solid && context!.isPointInPath(solid.body, x, y))
    || movers.find(({ reach }) => reach && context!.isPointInPath(reach, x, y))
  return hit?.province.code || ''
}

let pressed: { id: number; x: number } | null = null
function press(event: PointerEvent) {
  if (event.button === 0) pressed = { id: event.pointerId, x: event.clientX }
}

function move(event: PointerEvent) {
  if (!context) return
  const turn = pressed ? event.clientX - pressed.x : 0
  if (pressed && !dragging.value && Math.abs(turn) > DRAG_START) {
    dragging.value = true
    canvas.value!.setPointerCapture(pressed.id)
    point('')
  }
  if (dragging.value) {
    yaw.target = Math.max(-MAX_YAW, Math.min(MAX_YAW, -turn * 0.005))
    wake()
  } else if (event.pointerType === 'mouse') point(pick(event))
}

function release(event: PointerEvent) {
  const tapped = pressed && !dragging.value
  cancel()
  if (!tapped || !context) return
  const code = pick(event)
  point(code)
  if (props.values[code]) emit('select', code)
}

/** Let go: the map swings back to face north. */
function cancel() {
  pressed = null
  dragging.value = false
  yaw.target = 0
  wake()
}

function leave(event: PointerEvent) {
  if (event.pointerType === 'mouse' && !dragging.value) {
    pressed = null
    point('')
  }
}

function point(code: string) {
  if (code !== props.active) emit('update:active', code)
}

// ---------- Card ----------

// The picked province is already told beside the map.
const cardCode = computed(() => provinceNames.value.has(props.active) && props.active !== props.selected && !dragging.value ? props.active : '')
const cardAt = { x: spring(0), y: spring(0), height: 0 }
/** Out on the open sea, level with its province: it hides no neighbour. */
async function placeCard(first: boolean) {
  await nextTick()
  const mover = movers.find(({ province }) => province.code === cardCode.value)
  if (!mover || !card.value || !relief.value) return
  const { offsetWidth: width, offsetHeight: height } = card.value
  const resting = fitView(relief.value, size.width, size.height, PITCH, HIGHEST)
  const [x, y] = project(resting, ...mover.province.label, mover.height.target + LIFT)
  const [coast] = project(resting, relief.value.land.x1, mover.province.label[1], 0)
  // A narrow stage has less sea: as far out as fits, or west of the province.
  const east = Math.min(coast + CARD_GAP, size.width - 8 - width)
  const west = x - CARD_GAP - width
  const left = east < x + CARD_GAP && west >= 8 ? west : east
  const within = (value: number, room: number) => Math.round(Math.max(8, Math.min(room - 8, value)))
  cardAt.height = height
  cardAt.x.target = within(left, size.width - width)
  cardAt.y.target = within(y - height / 2, size.height - height)
  if (first) for (const item of [cardAt.x, cardAt.y]) Object.assign(item, { value: item.target, speed: 0 })
  wake()
}

// ---------- Life ----------

let observer: ResizeObserver | undefined
let gone = false
onMounted(async () => {
  context = canvas.value!.getContext('2d')
  readLook()
  observer = new ResizeObserver(resize)
  observer.observe(stage.value!)
  try {
    const map = buildRelief(await loadVietnamProvinces())
    if (gone) return
    // The blocks rise from north to south, one wave down the country.
    const span = map.all.y1 - map.all.y0
    movers = map.provinces.map(province => ({
      province, height: spring(0), lift: spring(0), fade: spring(0), wait: 0.15 + 0.6 * (province.label[1] - map.all.y0) / span,
    }))
    relief.value = map
    pitch.target = PITCH
    aim()
  } catch {
    failed.value = true
  }
})
onBeforeUnmount(() => {
  gone = true
  observer?.disconnect()
  cancelAnimationFrame(frame)
})

const fullRatio = () => Math.min(2, window.devicePixelRatio || 1)
/** Canvas pixels per screen pixel. */
function sharpen(ratio: number) {
  if (ratio === size.ratio) return
  size.ratio = ratio
  Object.assign(canvas.value!, { width: Math.round(size.width * ratio), height: Math.round(size.height * ratio) })
}

function resize() {
  const { clientWidth: width, clientHeight: height } = stage.value!
  size = { width, height, ratio: 0 }
  sharpen(fullRatio())
  view = undefined
  // Resizing wipes a canvas: paint before the next frame shows it empty.
  if (relief.value) paint()
}

watch(() => [props.values, props.active, props.selected], aim, { deep: true })
watch(cardCode, (code, before) => { if (code) void placeCard(!before) })
watch(() => theme.global.name.value, async () => {
  await nextTick()
  readLook()
  wake()
})
</script>

<style scoped>
.province-relief { position: relative; min-width: 0; overflow: hidden; font-family: var(--cqa-font); }
/* Up and down still scrolls the page on a phone; sideways turns the map. */
canvas { position: absolute; inset: 0; width: 100%; height: 100%; }
.map { cursor: grab; touch-action: pan-y; user-select: none; }
.can-pick .map { cursor: pointer; }
.is-dragging .map { cursor: grabbing; }
.shade { opacity: .2; pointer-events: none; }
.v-theme--dark .shade { opacity: .55; }
.failed { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 8px; margin: 0; color: var(--cqa-muted); font-size: .875rem; }
.card {
  position: absolute; inset: 0 auto auto 0; width: 236px; padding: 12px 14px; pointer-events: none;
  border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); box-shadow: var(--cqa-shadow-float);
  background: color-mix(in srgb, rgb(var(--v-theme-surface)) 88%, transparent); backdrop-filter: blur(10px);
  transition: opacity .18s ease;
}
.card-enter-from, .card-leave-to { opacity: 0; }
@media (prefers-reduced-motion: reduce) { .card { transition: none; } }
</style>
