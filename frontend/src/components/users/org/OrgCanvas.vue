<!--
  Draws a forest of people and moves the cards when it changes. It knows nothing
  about saving: it says which card was picked, dropped on another, or taken out.
  Dragging is for a mouse; the same settings are in the dialog for everyone else.
-->
<template>
  <div class="org" :class="{ 'is-dragging': drag?.moving, 'is-panning': panning }">
    <div ref="view" class="org-view" @pointerdown="startPan" @wheel="wheel" @click="backdrop">
      <div class="org-sheet" :style="{ width: `${plan.width * scale}px`, height: `${plan.height * scale}px` }">
        <div class="org-space" :style="{ width: `${plan.width}px`, height: `${plan.height}px`, transform: `scale(${scale})` }">
          <svg class="org-links" :width="plan.width" :height="plan.height" aria-hidden="true">
            <path v-for="link in lines" :key="link.key" :d="link.d" :style="link.tone ? { '--tone': link.tone } : undefined"
              class="org-link" :class="{ 'is-extra': link.extra, 'is-off': link.off }" />
            <path v-for="line in lights" :key="line.key" :d="line.d" class="org-light" :class="{ 'is-arc': line.arc }" />
          </svg>
          <div v-if="forest.loose.length" class="org-loose" :class="{ 'is-target': over === LOOSE }"
            :style="{ transform: `translateY(${plan.looseTop}px)`, height: `${plan.height - plan.looseTop}px`, paddingInlineStart: `${plan.looseLeft}px` }">
            <span>{{ looseTitle }}</span><b>{{ forest.loose.length }}</b>
          </div>
          <div v-for="card in cards" :key="card.id" class="org-spot" :style="card.style"
            :class="{ 'is-held': held.has(card.id), 'is-lead': drag?.moving && drag.id === card.id, 'is-off': card.off }">
            <button v-if="card.person" type="button" class="org-card cqa-glow" :class="{ 'is-picked': card.id === picked, 'is-target': card.id === over, 'is-draft': card.id === draft, 'is-extra': card.node.extra }"
              :style="{ '--tone': card.tone, cursor: movable ? 'grab' : undefined }" :aria-label="card.label" :aria-pressed="card.id === picked" :data-testid="`org-${card.id}`"
              @click.stop="pick(card.id)" @pointerdown.stop="startDrag($event, card.id)" @pointermove="glow">
              <span class="org-face">
                <IdentityAvatar :name="card.person.name" :src="card.person.avatar" size="36" />
                <v-icon v-if="card.person.role === 'owner' || card.person.role === 'admin'" class="org-rank" size="11">{{ card.person.role === 'owner' ? 'mdi-crown' : 'mdi-shield-star' }}</v-icon>
              </span>
              <span class="org-words">
                <span class="org-name">{{ card.person.name }}</span>
                <span class="org-sub"><i v-if="card.dot" />{{ card.sub }}</span>
              </span>
            </button>
            <button v-else-if="card.node.kind === 'add'" type="button" class="org-card org-add" :data-testid="`org-${card.id}`" @click.stop="emit('add', card.id)">
              <v-icon size="18">mdi-plus</v-icon><span>{{ card.node.label }}</span>
            </button>
            <div v-else class="org-card org-head" :class="[`is-${card.node.kind}`, { 'is-target': card.id === over }]" :style="{ '--tone': card.tone }" :data-testid="`org-${card.id}`">
              <v-icon size="18">{{ card.node.kind === 'company' ? 'mdi-domain' : 'mdi-account-group-outline' }}</v-icon>
              <span class="org-name">{{ card.node.label }}</span><b>{{ card.count }}</b>
            </div>
            <button v-if="card.person && card.node.extra && !readonly" type="button" class="org-out" :aria-label="removeLabel(card.person)" :title="removeLabel(card.person)" @click.stop="emit('remove', card.id)"><v-icon size="13">mdi-close</v-icon></button>
            <button v-if="foldable && card.person && card.node.children.length" type="button" class="org-fold" :aria-expanded="!folded.has(card.id)"
              :aria-label="$t(folded.has(card.id) ? 'uo_unfold' : 'uo_fold', { name: card.person.name })" @click.stop="fold(card.id)">
              <template v-if="folded.has(card.id)">{{ card.count }}</template><v-icon v-else size="13">mdi-chevron-up</v-icon>
            </button>
          </div>
        </div>
      </div>
    </div>
    <div v-if="drag?.moving && says" class="org-says" :class="{ 'is-left': drag.at.x > room - 300 }" :style="{ left: `${drag.at.x}px`, top: `${drag.at.y}px` }">{{ says }}</div>
    <div class="org-zoom" role="group" :aria-label="$t('uo_zoom')">
      <v-btn icon="mdi-minus" size="x-small" variant="text" :disabled="scale <= MIN" :aria-label="$t('uo_zoom_out')" @click="zoom(scale - 0.15)" />
      <button type="button" class="org-fit" :title="$t('uo_fit')" @click="fit">{{ Math.round(scale * 100) }}%</button>
      <v-btn icon="mdi-plus" size="x-small" variant="text" :disabled="scale >= MAX" :aria-label="$t('uo_zoom_in')" @click="zoom(scale + 0.15)" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from '../../channels/IdentityAvatar.vue'
import { useElementWidth } from '../../../composables/useElementWidth'
import { glow } from '../../../utils/glow'
import { arcPath, layout, linkPath, walk, type OrgForest, type OrgNode, type OrgPerson, type Point, type Spot } from './chart'
import { useGlide } from './useGlide'

const LOOSE = 'loose'
const MIN = 0.4, MAX = 1.3
/** Cards are never fitted smaller than this: they have to stay readable. */
const READABLE = 0.72

const props = withDefaults(defineProps<{
  forest: OrgForest
  people: OrgPerson[]
  picked?: string
  /** A card moved but not saved yet. */
  draft?: string
  /** The cards to look at; the others step back. */
  lit?: ReadonlySet<string> | null
  /** Who gives work to whom, as lines of light. */
  flows?: readonly { from: string; to: string }[]
  tone?: (node: OrgNode) => string
  looseTitle?: string
  foldable?: boolean
  movable?: boolean
  /** The people below move along with their manager. */
  carry?: boolean
  /** What dropping a card on another (or on no one: '') means, or '' when it means nothing. */
  meaning?: (id: string, on: string) => string
  readonly?: boolean
}>(), { picked: '', draft: '', lit: null, flows: () => [], tone: () => '', looseTitle: '', meaning: () => '' })
const emit = defineEmits<{ pick: [id: string]; drop: [id: string, on: string]; add: [id: string]; remove: [id: string] }>()
const { t } = useI18n()

const view = ref<HTMLElement | null>(null)
const room = useElementWidth(view)
const scale = ref(1)
const folded = ref<ReadonlySet<string>>(new Set())
const byId = computed(() => new Map(props.people.map(person => [person.user_id, person])))
const compact = computed(() => room.value > 0 && room.value < 560)
const plan = computed(() => layout(props.forest, { width: Math.max(260, room.value / scale.value - 1), compact: compact.value, folded: folded.value }))
const { at, release } = useGlide(() => plan.value.spots)

const nodes = computed(() => {
  const all: { node: OrgNode; parent?: OrgNode }[] = []
  walk(props.forest.roots, (node, parent) => all.push({ node, parent }))
  for (const id of props.forest.loose) all.push({ node: { id, kind: 'person', children: [] } })
  return all.filter(({ node }) => plan.value.spots.has(node.id))
})
function size(node: OrgNode): number { let n = 0; walk(node.children, child => { if (child.kind === 'person') n++ }); return n }

// ---------- Dragging a card ----------
const drag = ref<{ id: string; start: Point; grab: Point; by: Point; at: Point; moving: boolean } | null>(null)
const over = ref('')
const held = computed<ReadonlySet<string>>(() => {
  if (!drag.value?.moving) return new Set()
  const ids = new Set([drag.value.id])
  const lead = props.carry && nodes.value.find(({ node }) => node.id === drag.value?.id)
  if (lead) walk(lead.node.children, node => { ids.add(node.id) })
  return ids
})
const says = computed(() => (drag.value?.moving && over.value ? props.meaning(drag.value.id, over.value === LOOSE ? '' : over.value) : ''))
let justDragged = false, last: PointerEvent | null = null, edge = 0

function startDrag(event: PointerEvent, id: string) {
  if (!props.movable || event.button !== 0 || event.pointerType === 'touch') return
  drag.value = { id, start: { x: event.clientX, y: event.clientY }, grab: onSheet(event), by: { x: 0, y: 0 }, at: { x: 0, y: 0 }, moving: false }
  listen(true)
}
/** The pointer on the sheet, whatever has scrolled or zoomed since. */
function onSheet(event: PointerEvent): Point {
  const box = view.value!.querySelector('.org-sheet')!.getBoundingClientRect()
  return { x: (event.clientX - box.left) / scale.value, y: (event.clientY - box.top) / scale.value }
}
function moveDrag(event: PointerEvent) {
  const now = drag.value, box = view.value?.getBoundingClientRect()
  if (!now || !box || !view.value) return
  last = event
  if (!now.moving && Math.hypot(event.clientX - now.start.x, event.clientY - now.start.y) < 5) return
  const point = onSheet(event), by = { x: point.x - now.grab.x, y: point.y - now.grab.y }
  drag.value = { ...now, moving: true, by, at: { x: event.clientX - box.left, y: event.clientY - box.top } }
  // Letting go outside the chart gives the drag up.
  const inside = event.clientX >= box.left && event.clientX <= box.right && event.clientY >= box.top && event.clientY <= box.bottom
  over.value = inside ? under(point) : ''
  if (!edge) edge = requestAnimationFrame(follow)
}
function under(point: Point): string {
  const id = drag.value!.id
  for (const [other, spot] of plan.value.spots) {
    if (!held.value.has(other) && point.x >= spot.x && point.x <= spot.x + spot.w && point.y >= spot.y - 4 && point.y <= spot.y + spot.h + 4) return props.meaning(id, other) ? other : ''
  }
  return props.forest.loose.length && point.y > plan.value.looseTop && props.meaning(id, '') ? LOOSE : ''
}
/** The sheet scrolls by itself while a card is held near its edge. */
function follow() {
  edge = 0
  const box = view.value?.getBoundingClientRect()
  if (!drag.value?.moving || !last || !box || !view.value) return
  const push = (value: number, low: number, high: number) => (value < low + 44 ? -10 : value > high - 44 ? 10 : 0)
  const x = push(last.clientX, box.left, box.right), y = push(last.clientY, box.top, box.bottom)
  if (!x && !y) return
  // The held card widens what can be scrolled, so the sheet and its padding are the limit.
  const { scrollLeft: left, scrollTop: top, clientWidth, clientHeight } = view.value
  const to = (value: number, now: number, size: number, seen: number) => Math.max(0, Math.min(now + value, Math.max(now, size - seen)))
  view.value.scrollLeft = to(x, left, plan.value.width * scale.value + 48, clientWidth)
  view.value.scrollTop = to(y, top, plan.value.height * scale.value + 88, clientHeight)
  if (left !== view.value.scrollLeft || top !== view.value.scrollTop) moveDrag(last)
}
function endDrag() {
  const now = drag.value, on = over.value, ids = held.value
  listen(false)
  drag.value = null; over.value = ''; last = null
  if (!now?.moving) return
  // The click that ends a drag comes right after; it picks nothing.
  justDragged = true
  setTimeout(() => { justDragged = false })
  release(ids, now.by)
  if (!on) return
  unfold([on], true)
  emit('drop', now.id, on === LOOSE ? '' : on)
}
function cancelDrag(event?: Event) {
  if (event instanceof KeyboardEvent && event.key !== 'Escape') return
  event?.stopPropagation()
  over.value = ''
  endDrag()
}
function listen(on: boolean) {
  const act = on ? window.addEventListener : window.removeEventListener
  act('pointermove', moveDrag as EventListener)
  act('pointerup', endDrag)
  act('pointercancel', cancelDrag)
  act('keydown', cancelDrag, true)
}
onBeforeUnmount(() => { listen(false); cancelAnimationFrame(edge); endPan() })

function pick(id: string) {
  if (!justDragged) emit('pick', id === props.picked ? '' : id)
}

// ---------- Moving and scaling the sheet ----------
const panning = ref(false)
let pan: { x: number; y: number; left: number; top: number } | null = null, panned = false
function startPan(event: PointerEvent) {
  panned = false
  if (event.button !== 0 || event.pointerType !== 'mouse' || !view.value || (event.target as HTMLElement).closest('button')) return
  pan = { x: event.clientX, y: event.clientY, left: view.value.scrollLeft, top: view.value.scrollTop }
  window.addEventListener('pointermove', movePan)
  window.addEventListener('pointerup', endPan)
}
function movePan(event: PointerEvent) {
  if (!pan || !view.value) return
  if (!panning.value && Math.hypot(event.clientX - pan.x, event.clientY - pan.y) < 4) return
  panning.value = panned = true
  view.value.scrollLeft = pan.left - (event.clientX - pan.x)
  view.value.scrollTop = pan.top - (event.clientY - pan.y)
}
function endPan() {
  pan = null; panning.value = false
  window.removeEventListener('pointermove', movePan)
  window.removeEventListener('pointerup', endPan)
}
function backdrop() { if (!panned && props.picked) emit('pick', '') }

function zoom(to: number, around?: Point) {
  const box = view.value
  const next = Math.min(MAX, Math.max(MIN, Math.round(to * 100) / 100))
  if (!box || next === scale.value) return
  const point = around || { x: box.clientWidth / 2, y: box.clientHeight / 2 }
  const x = (box.scrollLeft + point.x) / scale.value, y = (box.scrollTop + point.y) / scale.value
  scale.value = next
  void nextTick(() => { box.scrollLeft = x * next - point.x; box.scrollTop = y * next - point.y })
}
function wheel(event: WheelEvent) {
  if (!event.ctrlKey && !event.metaKey) return
  event.preventDefault()
  const box = view.value!.getBoundingClientRect()
  zoom(scale.value * Math.exp(-event.deltaY / 300), { x: event.clientX - box.left, y: event.clientY - box.top })
}
function fit() {
  const tree = layout(props.forest, { width: 0, compact: compact.value, folded: folded.value }).treeWidth
  scale.value = room.value && tree ? Math.min(1, Math.max(READABLE, Math.floor(room.value / tree * 100) / 100)) : 1
  void nextTick(() => {
    const box = view.value
    if (box) { box.scrollLeft = (box.scrollWidth - box.clientWidth) / 2; box.scrollTop = 0 }
  })
}
function fold(id: string) {
  const next = new Set(folded.value)
  if (!next.delete(id)) next.add(id)
  folded.value = next
}
/** Opens every group these cards are hidden in, and with `self` their own. */
function unfold(ids: string[], self = false) {
  if (!folded.value.size) return
  const above = new Map<string, string | undefined>()
  walk(props.forest.roots, (node, parent) => { above.set(node.id, parent?.id) })
  const next = new Set(folded.value)
  for (const id of ids) for (let at = self ? id : above.get(id); at; at = above.get(at)) next.delete(at)
  if (next.size !== folded.value.size) folded.value = next
}
/** Brings these cards out of closed groups, and the first one into view. */
async function show(ids: string[]) {
  unfold(ids)
  await nextTick()
  const spot = plan.value.spots.get(ids[0]!), box = view.value
  if (!spot || !box) return
  box.scrollTo({ left: (spot.x + spot.w / 2) * scale.value - box.clientWidth / 2, top: (spot.y + spot.h / 2) * scale.value - box.clientHeight / 2, behavior: 'smooth' })
}
defineExpose({ fit, show })
watch(() => room.value > 0, ready => { if (ready) fit() }, { immediate: true })

// ---------- What is drawn ----------
const places = computed(() => {
  const by = drag.value?.by
  if (!by || !held.value.size) return at.value
  const next = new Map(at.value)
  for (const id of held.value) { const spot = next.get(id); if (spot) next.set(id, { ...spot, x: spot.x + by.x, y: spot.y + by.y }) }
  return next
})
/** While a card is dragged only the places it can go to matter. */
const lit = computed(() => (drag.value?.moving ? null : props.lit))
const cards = computed(() => nodes.value.flatMap(({ node }) => {
  const spot = places.value.get(node.id)
  if (!spot) return []
  const person = node.kind === 'person' ? byId.value.get(node.id) : undefined
  if (node.kind === 'person' && !person) return []
  return [{
    id: node.id, node, person, dot: !!person?.department, sub: person ? person.job_title || person.department || person.email : '',
    label: person && [person.name, person.job_title, person.department, byId.value.get(person.manager_user_id) && t('uo_reports_to', { name: byId.value.get(person.manager_user_id)!.name })].filter(Boolean).join(', '),
    count: size(node), tone: props.tone(node) || 'rgb(var(--v-theme-on-surface))',
    off: !!lit.value && node.kind === 'person' && !lit.value.has(node.id),
    style: { width: `${spot.w}px`, height: `${spot.h}px`, transform: `translate(${spot.x}px, ${spot.y}px)` },
  }]
}))
const tones = computed(() => new Map(nodes.value.map(({ node }) => [node.id, props.tone(node)])))
const line = (from: string, to: string, draw: (a: Spot, b: Spot) => string) => {
  const a = places.value.get(from), b = places.value.get(to)
  return a && b ? draw(a, b) : ''
}
const lines = computed(() => plan.value.links.map(link => ({
  key: `${link.from}>${link.to}`, d: line(link.from, link.to, (a, b) => linkPath(link.shape, a, b)), extra: link.extra,
  // Lines to the heads of teams share a stretch, so they share a color.
  tone: link.shape === 'down' ? '' : tones.value.get(link.to), off: !!lit.value && !lit.value.has(link.to),
})).filter(link => link.d))
const lights = computed(() => {
  if (drag.value?.moving) return []
  const links = new Map(plan.value.links.map(link => [`${link.from}>${link.to}`, link]))
  return props.flows.map(flow => {
    const key = `${flow.from}>${flow.to}`, link = links.get(key)
    return { key, arc: !link || link.extra, d: line(flow.from, flow.to, (a, b) => (link ? linkPath(link.shape, a, b) : arcPath(a, b))) }
  }).filter(light => light.d)
})
const removeLabel = (person: OrgPerson) => t('uo_remove_assignee', { name: person.name })
</script>

<style scoped>
.org { position: relative; min-height: 0; }
.org-view {
  height: 100%;
  overflow: auto;
  padding: 24px 24px 64px;
  overscroll-behavior-x: contain;
  background: radial-gradient(circle, rgba(var(--v-theme-on-surface), .1) 1px, transparent 1.4px) 0 0 / 20px 20px local;
  scrollbar-width: thin;
}
.is-panning .org-view { cursor: grabbing; user-select: none; }
.is-dragging { user-select: none; cursor: grabbing; }
.org-sheet { position: relative; margin: 0 auto; }
.org-space { position: absolute; inset: 0 auto auto 0; transform-origin: 0 0; }
.org-links { position: absolute; inset: 0; overflow: visible; pointer-events: none; }
.org-link {
  --tone: rgb(var(--v-theme-on-surface));
  fill: none;
  stroke: color-mix(in srgb, var(--tone) 34%, rgb(var(--v-theme-surface)));
  stroke-width: 1.75;
  transition: opacity .2s ease;
}
.org-link.is-extra { stroke-dasharray: 4 5; }
.org-link.is-off { opacity: .35; }
/* Work runs along the line, from whoever gives it to whoever takes it. */
.org-light {
  fill: none;
  stroke: rgb(var(--v-theme-primary));
  stroke-width: 2.25;
  stroke-linecap: round;
  stroke-dasharray: 10 8;
  animation: org-run .9s linear infinite;
}
.org-light.is-arc { stroke-width: 1.75; stroke-dasharray: 1 8; }
@keyframes org-run { to { stroke-dashoffset: -18; } }

.org-loose {
  position: absolute;
  inset: 0 0 auto;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding-top: 10px;
  border-top: 1px dashed rgba(var(--v-theme-on-surface), .2);
  color: var(--cqa-muted);
  font-size: .8125rem;
  font-weight: 600;
}
.org-loose b, .org-head b { font-size: .75rem; font-weight: 600; font-variant-numeric: tabular-nums; }
.org-loose b { padding: 0 7px; border-radius: 10px; background: rgba(var(--v-theme-on-surface), .08); line-height: 20px; }
.org-loose.is-target { background: rgba(var(--v-theme-primary), .06); border-top-color: rgb(var(--v-theme-primary)); }

.org-spot { position: absolute; top: 0; left: 0; transition: opacity .2s ease; animation: org-in .3s ease-out; }
.org-spot.is-off { opacity: .32; }
.org-spot.is-held { z-index: 3; pointer-events: none; }
@keyframes org-in { from { opacity: 0; } }
.org-card {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  height: 100%;
  padding: 0 12px;
  border: 1px solid var(--cqa-line);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 1px 2px rgba(15, 23, 42, .05), 0 6px 16px -10px rgba(15, 23, 42, .22);
  color: inherit;
  font: inherit;
  text-align: start;
  transition: border-color .15s ease, box-shadow .2s ease, scale .2s ease;
}
button.org-card { cursor: pointer; }
@media (hover: hover) { button.org-card:hover { border-color: color-mix(in srgb, var(--tone, currentColor) 45%, transparent); } }
.org-card:focus-visible, .org-fold:focus-visible, .org-out:focus-visible, .org-fit:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.org-card.is-picked { border-color: rgb(var(--v-theme-primary)); box-shadow: 0 0 0 3px rgba(var(--v-theme-primary), .14); }
.org-card.is-target { border-color: rgb(var(--v-theme-primary)); box-shadow: 0 0 0 4px rgba(var(--v-theme-primary), .2); scale: 1.03; }
.org-card.is-draft { border: 1.5px dashed rgb(var(--v-theme-primary)); }
.org-card.is-extra { border-style: dashed; }
.is-lead > .org-card { scale: 1.04; box-shadow: 0 18px 36px -12px rgba(15, 23, 42, .4); }
.org-face { position: relative; display: grid; flex: none; border-radius: 50%; box-shadow: 0 0 0 2px rgb(var(--v-theme-surface)), 0 0 0 3.5px color-mix(in srgb, var(--tone) 55%, rgb(var(--v-theme-surface))); }
.org-rank { position: absolute; right: -5px; bottom: -4px; width: 17px; height: 17px; border-radius: 50%; background: rgb(var(--v-theme-surface)); color: color-mix(in srgb, rgb(var(--v-theme-warning)) 80%, rgb(var(--v-theme-on-surface))); }
.org-words { display: grid; min-width: 0; flex: 1; }
.org-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: .875rem; font-weight: 600; line-height: 1.35; }
.org-sub { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--cqa-muted); font-size: .75rem; line-height: 1.4; }
.org-sub i { display: inline-block; width: 7px; height: 7px; margin-inline-end: 6px; border-radius: 50%; background: color-mix(in srgb, var(--tone) 75%, rgb(var(--v-theme-on-surface))); }
.org-head { background: color-mix(in srgb, var(--tone) 11%, rgb(var(--v-theme-surface))); border-color: color-mix(in srgb, var(--tone) 28%, transparent); color: color-mix(in srgb, var(--tone) 70%, rgb(var(--v-theme-on-surface))); }
.org-head .org-name { flex: 1; }
.org-head.is-company { justify-content: center; }
.org-head.is-company .org-name { flex: 0 1 auto; }
.org-add { justify-content: center; gap: 6px; border-style: dashed; border-color: rgba(var(--v-theme-on-surface), .3); background: rgb(var(--v-theme-surface)); box-shadow: none; color: var(--cqa-muted); font-size: .8125rem; font-weight: 600; }
.org-add:hover { color: rgb(var(--v-theme-primary)); border-color: rgb(var(--v-theme-primary)); }
.org-fold, .org-out {
  position: absolute;
  display: grid;
  place-items: center;
  min-width: 22px;
  height: 22px;
  padding: 0 5px;
  border: 1px solid var(--cqa-line);
  border-radius: 11px;
  background: rgb(var(--v-theme-surface));
  color: var(--cqa-muted);
  font: 600 .6875rem/1 var(--cqa-font);
  cursor: pointer;
}
.org-fold { left: 50%; bottom: -11px; translate: -50% 0; opacity: 0; transition: opacity .15s ease; }
.org-spot:hover > .org-fold, .org-fold:focus-visible, .org-fold[aria-expanded='false'] { opacity: 1; }
@media (hover: none) { .org-fold { opacity: 1; } }
.org-out { right: -8px; top: -8px; }
.org-out:hover { color: rgb(var(--v-theme-error)); }
.org-says {
  position: absolute;
  z-index: 4;
  width: max-content;
  max-width: 280px;
  translate: 14px 22px;
  padding: 6px 12px;
  border-radius: 10px;
  background: rgb(var(--v-theme-on-surface));
  color: rgb(var(--v-theme-surface));
  font-size: .8125rem;
  font-weight: 500;
  pointer-events: none;
}
.org-says.is-left { translate: calc(-100% - 14px) 22px; }
.org-zoom { position: absolute; right: 14px; bottom: 14px; z-index: 2; display: flex; align-items: center; padding: 2px; border: 1px solid var(--cqa-line); border-radius: 10px; background: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float); }
.org-fit { min-width: 46px; border: 0; background: none; color: var(--cqa-muted); font: 600 .75rem/1 var(--cqa-font); font-variant-numeric: tabular-nums; cursor: pointer; }
@media (prefers-reduced-motion: reduce) {
  .org-light, .org-spot { animation: none; }
  .org-card, .org-spot, .org-link { transition: none; }
}
</style>
