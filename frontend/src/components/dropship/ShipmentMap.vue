<template>
  <div
    class="ship-map"
    :class="{ 'ship-map--still': !moving, 'ship-map--dim': !!focusKey, 'ship-map--static': !interactive }"
    :data-ready="ready ? 'true' : 'false'"
    role="region"
    :aria-label="t('dropship_map_title')"
  >
    <div ref="canvas" class="ship-map__canvas" />
    <div v-if="$slots.overlay" class="ship-map__overlay"><slot name="overlay" /></div>
    <p v-if="failed" class="ship-map__feedback" role="status">{{ t('dropship_map_failed') }}</p>
    <p v-else-if="ready && !plan.routes.length" class="ship-map__feedback">
      {{ t(single ? 'dropship_map_no_route' : 'dropship_map_empty') }}
    </p>
    <v-btn
      v-if="interactive && ready && plan.routes.length"
      class="ship-map__fit"
      icon="mdi-fit-to-screen-outline"
      size="small"
      variant="flat"
      :aria-label="t('dropship_map_fit')"
      :title="t('dropship_map_fit')"
      @click="fit(true)"
    />
    <div v-if="legend" class="ship-map__legend">
      <span class="ship-map__key ship-map__key--moving">{{ t('dropship_map_key_moving') }}</span>
      <span class="ship-map__key ship-map__key--problem">{{ t('dropship_map_key_problem') }}</span>
      <span class="ship-map__key ship-map__key--done">{{ t('dropship_map_key_done') }}</span>
      <span class="ship-map__note">
        {{ t('dropship_map_estimated') }}<template v-if="plan.unplaced"> · {{ t('dropship_map_unplaced', { count: plan.unplaced }) }}</template>
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
import L from 'leaflet'
import 'leaflet/dist/leaflet.css'
import { computed, onBeforeUnmount, onMounted, ref, useSlots, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { shipmentCode, type RoutePoint, type Shipment, type ShipmentEvent, type ShippingCatalog } from './shipping'
import { arcPath, arcPoint, routePlan, type MapRoute, type MapVehicle } from './trackingMap'
import { loadVietnamProvinces, mainlandBounds } from '../geo/vietnamMap'

// The tracking map: each route bows from the pickup province to the delivery
// province, and each parcel rides it as far as its status has reached. It is
// drawn from the shipments it is given, so the live stream that refreshes the
// list moves the vehicles too.
const props = withDefaults(defineProps<{
  catalog: ShippingCatalog
  shipments: Shipment[]
  // One shipment's own map (detail sheet, customer card): labelled ends,
  // and its timeline (events) places a return or incident where it stopped.
  single?: boolean
  events?: ShipmentEvent[]
  // On the board: the timelines loaded so far, by shipment id (needsTimeline).
  timelines?: Record<string, ShipmentEvent[]>
  selectedId?: string
  highlightId?: string
  // Shipments a live update just moved: their vehicle ripples.
  pulseIds?: string[]
  interactive?: boolean
  animated?: boolean
  legend?: boolean
}>(), {
  events: () => [],
  pulseIds: () => [],
  selectedId: '',
  highlightId: '',
  interactive: true,
  animated: true,
  legend: true,
})
// ready: the map is drawn, or could not load and says so.
const emit = defineEmits<{ pick: [ids: string[]]; ready: [] }>()
const { t } = useI18n()
const slots = useSlots()

const canvas = ref<HTMLElement | null>(null)
const ready = ref(false)
const failed = ref(false)
const reducedMotion = typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
const moving = computed(() => props.animated && !reducedMotion)
const plan = computed(() => routePlan(props.catalog, props.shipments, {
  single: props.single,
  timelines: props.single && props.shipments[0] ? { [props.shipments[0].id]: props.events } : props.timelines,
}))
const focusKey = computed(() => {
  if (props.single) return ''
  const id = props.highlightId || props.selectedId
  return id ? plan.value.routes.find(route => route.ids.includes(id))?.key || '' : ''
})

let map: L.Map | undefined
let observer: ResizeObserver | undefined
let routeLayer: L.LayerGroup | undefined
let fitted = ''
let drawn = ''
// Someone panned or zoomed: the map stops framing the routes by itself.
let touched = false
const provinceShapes = new Map<string, Element>()
const routeShapes = new Map<string, Element[]>()

interface VehicleMarker {
  marker: L.Marker
  route: MapRoute
  vehicle: MapVehicle
  look: string
  t: number
  frame: number
}
const vehicles = new Map<string, VehicleMarker>()

function element(tag: string, className: string, text?: string) {
  const node = document.createElement(tag)
  node.className = className
  if (text !== undefined) node.textContent = text
  return node
}

function icon(name: string) {
  return element('i', `mdi ${/^mdi-[\w-]+$/.test(name) ? name : 'mdi-truck-fast-outline'}`)
}

function routeName(route: MapRoute) {
  const ends = [route.from?.name, route.to?.name].filter(Boolean)
  return ends.join(' → ')
}

function vehicleTitle(route: MapRoute, vehicle: MapVehicle) {
  const box = element('div', 'ship-map__tip')
  if (vehicle.ids.length === 1) {
    const shipment = props.shipments.find(item => item.id === vehicle.ids[0])
    if (shipment) {
      box.append(element('strong', '', shipmentCode(shipment)))
      box.append(element('span', '', shipment.status_label || shipment.carrier_status || ''))
    }
  } else {
    box.append(element('strong', '', t('dropship_map_route_count', { count: vehicle.ids.length })))
  }
  const name = routeName(route)
  if (name) box.append(element('span', 'ship-map__tip-route', name))
  return box
}

function pinIcon(end: 'from' | 'to', route: MapRoute) {
  const done = end === 'to' && route.vehicles.length > 0 && route.vehicles.every(vehicle => vehicle.terminal && vehicle.tone === 'success')
  const root = element('div', `ship-pin ship-pin--${end} ship-pin--${done ? 'success' : route.tone}${route.active && end === 'to' ? ' is-active' : ''}`)
  root.append(element('span', 'ship-pin__ring'))
  const head = element('span', 'ship-pin__head')
  head.append(icon(end === 'from' ? 'mdi-storefront-outline' : done ? 'mdi-check-bold' : 'mdi-map-marker'))
  root.append(head)
  root.append(element('span', 'ship-pin__shadow'))
  return L.divIcon({ html: root, className: 'ship-map__marker', iconSize: [30, 38], iconAnchor: [15, 34] })
}

function vehicleIcon(vehicle: MapVehicle) {
  const pulse = vehicle.ids.some(id => props.pulseIds.includes(id))
  const root = element('div', `ship-veh ship-veh--${vehicle.tone}${pulse ? ' is-pulse' : ''}${vehicle.terminal ? ' is-terminal' : ''}`)
  root.append(element('span', 'ship-veh__ring'))
  if (!vehicle.terminal) root.append(element('span', 'ship-veh__nose'))
  const body = element('span', 'ship-veh__body')
  body.append(icon(vehicle.icon))
  root.append(body)
  if (vehicle.ids.length > 1) root.append(element('span', 'ship-veh__count', String(vehicle.ids.length)))
  root.append(element('span', 'ship-veh__shadow'))
  return L.divIcon({ html: root, className: 'ship-map__marker ship-map__marker--vehicle', iconSize: [34, 34], iconAnchor: [17, 17] })
}

function vehicleAt(route: MapRoute, t: number) {
  if (route.from && route.to) return arcPoint(route.from, route.to, t)
  const end = (route.to || route.from) as RoutePoint
  return { lat: end.lat, lng: end.lng, heading: 0 }
}

function place(entry: VehicleMarker, t: number) {
  entry.t = t
  const point = vehicleAt(entry.route, t)
  entry.marker.setLatLng([point.lat, point.lng])
  const node = entry.marker.getElement()?.querySelector<HTMLElement>('.ship-veh')
  if (node) {
    node.style.setProperty('--heading', `${point.heading}deg`)
    // The vehicle faces where it is going; west-bound ones are mirrored.
    node.classList.toggle('is-westbound', Math.abs(point.heading) > 90)
  }
}

function drive(entry: VehicleMarker, target: number) {
  cancelAnimationFrame(entry.frame)
  const start = entry.t
  if (!moving.value || Math.abs(target - start) < 0.001) {
    place(entry, target)
    return
  }
  const began = performance.now()
  const duration = 900 + 900 * Math.abs(target - start)
  const step = (now: number) => {
    const k = Math.min(1, (now - began) / duration)
    const eased = k < 0.5 ? 4 * k * k * k : 1 - Math.pow(-2 * k + 2, 3) / 2
    place(entry, start + (target - start) * eased)
    if (k < 1) entry.frame = requestAnimationFrame(step)
  }
  entry.frame = requestAnimationFrame(step)
}

function pick(ids: string[]) {
  if (props.interactive && ids.length) emit('pick', [...ids])
}

// What the route layer shows; it is redrawn only when this changes, so a
// live update that only moves a parcel does not replay the pins' drop.
function routeLook() {
  return JSON.stringify(plan.value.routes.map(route => [
    route.key, route.ids, route.tone, route.active, route.vehicles.map(vehicle => [vehicle.tone, vehicle.terminal]),
  ]))
}

function drawRoutes() {
  if (!map || !routeLayer) return
  const look = routeLook()
  if (look === drawn) return
  drawn = look
  routeLayer.clearLayers()
  routeShapes.clear()
  const starts = new Set<string>()
  const stops = new Set<string>()
  for (const route of plan.value.routes) {
    const shapes: Element[] = []
    if (route.from && route.to && route.from.code !== route.to.code) {
      const path = arcPath(route.from, route.to)
      const weight = Math.min(7, 2.5 + Math.log2(route.ids.length))
      const base = L.polyline(path, {
        pane: 'ship-routes', className: `ship-map__route ship-map__route--${route.tone}`, weight: weight + 4, interactive: props.interactive,
      }).addTo(routeLayer)
      base.on('click', () => pick(route.ids))
      const flow = L.polyline(path, {
        pane: 'ship-routes', className: `ship-map__flow ship-map__flow--${route.tone}${route.active ? ' is-active' : ''}`, weight, interactive: false,
      }).addTo(routeLayer)
      for (const layer of [base, flow]) {
        const shape = layer.getElement()
        if (shape) shapes.push(shape)
      }
    }
    for (const [end, point] of [['from', route.from], ['to', route.to]] as const) {
      if (!point) continue
      const pin = L.marker([point.lat, point.lng], { icon: pinIcon(end, route), interactive: props.interactive, keyboard: false, zIndexOffset: end === 'to' ? 200 : 100 })
        .addTo(routeLayer)
      pin.on('click', () => pick(route.ids))
      if (props.single) {
        pin.bindTooltip(element('span', '', point.name), { permanent: true, direction: end === 'from' ? 'left' : 'right', offset: [end === 'from' ? -12 : 12, -14], className: 'ship-map__label' })
      } else if (props.interactive) {
        pin.bindTooltip(element('span', '', point.name), { direction: 'top', offset: [0, -30], className: 'ship-map__label' })
      }
      const shape = pin.getElement()
      if (shape) shapes.push(shape)
      ;(end === 'from' ? starts : stops).add(point.code)
    }
    routeShapes.set(route.key, shapes)
  }
  for (const [code, shape] of provinceShapes) {
    shape.classList.toggle('is-from', starts.has(code))
    shape.classList.toggle('is-to', stops.has(code))
  }
}

function drawVehicles() {
  if (!map) return
  const seen = new Set<string>()
  for (const route of plan.value.routes) {
    for (const vehicle of route.vehicles) {
      // A delivered parcel is the destination pin's tick, not a vehicle.
      if (vehicle.terminal && vehicle.t >= 1 && route.to) continue
      seen.add(vehicle.key)
      const look = JSON.stringify([vehicle.ids, vehicle.tone, vehicle.icon, vehicle.terminal, vehicle.ids.some(id => props.pulseIds.includes(id))])
      let entry = vehicles.get(vehicle.key)
      if (entry) {
        entry.route = route
        entry.vehicle = vehicle
        // A new icon replays its entrance, so only a changed vehicle gets one.
        if (entry.look !== look) entry.marker.setIcon(vehicleIcon(vehicle))
        entry.look = look
        entry.marker.unbindTooltip()
      } else {
        // On a shipment's own map the parcel drives out from the pickup
        // point to where its status has reached.
        const start = props.single && moving.value && route.from && route.to ? 0 : vehicle.t
        const first = vehicleAt(route, start)
        const marker = L.marker([first.lat, first.lng], { icon: vehicleIcon(vehicle), interactive: props.interactive, keyboard: false, zIndexOffset: 400 })
          .addTo(map)
        marker.on('click', () => pick(entry!.vehicle.ids))
        entry = { marker, route, vehicle, look, t: start, frame: 0 }
        vehicles.set(vehicle.key, entry)
      }
      if (props.interactive) entry.marker.bindTooltip(vehicleTitle(route, vehicle), { direction: 'top', offset: [0, -16], className: 'ship-map__tip-wrap' })
      drive(entry, vehicle.t)
    }
  }
  for (const [key, entry] of vehicles) {
    if (seen.has(key)) continue
    cancelAnimationFrame(entry.frame)
    entry.marker.remove()
    vehicles.delete(key)
  }
}

function applyFocus() {
  const key = focusKey.value
  for (const [routeKey, shapes] of routeShapes) {
    for (const shape of shapes) shape.classList.toggle('is-focus', routeKey === key)
  }
  for (const entry of vehicles.values()) {
    entry.marker.getElement()?.classList.toggle('is-focus', entry.route.key === key)
  }
}

function bounds() {
  const points: [number, number][] = []
  for (const route of plan.value.routes) {
    if (route.from && route.to) points.push(...arcPath(route.from, route.to, 12))
    else for (const point of [route.from, route.to]) if (point) points.push([point.lat, point.lng])
  }
  return points
}

function fit(animate = false) {
  if (!map) return
  if (animate) touched = false
  const points = bounds()
  if (!points.length) {
    map.fitBounds(mainlandBounds, { animate: false })
  } else if (points.length === 1) {
    map.setView(points[0], 7, { animate })
  } else {
    // Keep the routes clear of the title above and the legend below.
    const top = slots.overlay ? 56 : 28
    const bottom = props.legend ? 76 : 28
    map.fitBounds(L.latLngBounds(points), {
      animate, maxZoom: 7.5,
      paddingTopLeft: [props.single ? 56 : 28, top], paddingBottomRight: [props.single ? 56 : 28, bottom],
    })
  }
}

function render() {
  if (!map) return
  drawRoutes()
  drawVehicles()
  applyFocus()
  // Frame the routes once, and again when the set of routes changes, until
  // someone moves the map: a live update never pulls it away from where they
  // look (the frame button brings the routes back).
  const signature = plan.value.routes.map(route => route.key).sort().join(',')
  if (signature !== fitted) {
    fitted = signature
    if (!touched) fit(false)
  }
}

async function init(container: HTMLElement) {
  try {
    const provinces = await loadVietnamProvinces()
    if (canvas.value !== container) return
    map = L.map(container, {
      zoomControl: false,
      attributionControl: false,
      scrollWheelZoom: false,
      dragging: props.interactive,
      touchZoom: props.interactive,
      doubleClickZoom: props.interactive,
      boxZoom: false,
      keyboard: props.interactive,
      zoomAnimation: props.interactive,
      fadeAnimation: false,
      markerZoomAnimation: props.interactive,
      zoomSnap: 0.25,
      minZoom: 4,
      maxZoom: 10,
    })
    // Layers join the map only once it has a view.
    map.fitBounds(mainlandBounds, { animate: false })
    if (props.interactive) L.control.zoom({ position: 'topright' }).addTo(map)
    map.on('dragstart', () => { touched = true })
    container.addEventListener('pointerdown', event => {
      if ((event.target as Element | null)?.closest?.('.leaflet-control-zoom')) touched = true
    })
    map.createPane('ship-land').style.zIndex = '300'
    map.createPane('ship-routes').style.zIndex = '420'
    const land = L.geoJSON(provinces, {
      pane: 'ship-land',
      interactive: false,
      style: () => ({ className: 'ship-map__land', weight: 1 }),
    }).addTo(map)
    // Shapes exist once the layer is on the map.
    land.eachLayer(layer => {
      const code = (layer as L.Path & { feature?: { properties?: { code?: string } } }).feature?.properties?.code
      const shape = (layer as L.Path).getElement?.()
      if (code && shape) provinceShapes.set(code, shape)
    })
    routeLayer = L.layerGroup().addTo(map)
    render()
    // The first size often comes after the map is made (a sheet sliding in,
    // a folded panel opening): frame the routes again until someone moves it.
    observer = new ResizeObserver(() => {
      map?.invalidateSize({ pan: false })
      if (!touched) fit(false)
    })
    observer.observe(container)
    ready.value = true
    emit('ready')
  } catch {
    if (canvas.value !== container) return
    failed.value = true
    // Done as far as it goes: a card waiting for the map is not held up.
    emit('ready')
  }
}

function dispose() {
  observer?.disconnect()
  observer = undefined
  for (const entry of vehicles.values()) cancelAnimationFrame(entry.frame)
  vehicles.clear()
  routeShapes.clear()
  provinceShapes.clear()
  map?.remove()
  map = undefined
  routeLayer = undefined
  fitted = ''
  drawn = ''
  touched = false
  ready.value = false
}

onMounted(() => {
  if (canvas.value) void init(canvas.value)
})
watch(plan, render)
watch(() => props.pulseIds, drawVehicles)
watch(focusKey, applyFocus)
onBeforeUnmount(dispose)
</script>

<style>
/* Leaflet builds the map outside Vue's tree, so these rules are global and
   scoped by the .ship-map prefix instead. */
.ship-map {
  --sea: rgba(var(--v-theme-info), 0.17);
  position: relative;
  container-type: inline-size;
  overflow: hidden;
  min-height: 180px;
  border-radius: 18px;
  background:
    radial-gradient(120% 80% at 80% 0%, rgba(var(--v-theme-primary), 0.08), transparent 60%),
    linear-gradient(170deg, var(--sea), rgba(var(--v-theme-info), 0.03)),
    rgb(var(--v-theme-surface));
  isolation: isolate;
}

.ship-map__canvas {
  position: absolute;
  inset: 0;
  background: transparent;
  font: inherit;
}

.ship-map .leaflet-container {
  background: transparent;
  font: inherit;
}

/* Land is raised off the sea: a hard lip and a soft shadow give the map a
   3D relief without any tiles. */
.ship-map .leaflet-ship-land-pane svg {
  filter:
    drop-shadow(0 4px 0 rgba(var(--v-theme-on-surface), 0.13))
    drop-shadow(0 12px 16px rgba(15, 23, 42, 0.2));
}

.ship-map .ship-map__land {
  fill: rgb(var(--v-theme-surface));
  fill-opacity: 1;
  stroke: rgba(var(--v-theme-on-surface), 0.2);
  stroke-width: 0.8;
  transition: fill 0.3s ease;
}

.ship-map .ship-map__land.is-from {
  fill: color-mix(in srgb, rgb(var(--v-theme-info)) 14%, rgb(var(--v-theme-surface)));
}

.ship-map .ship-map__land.is-to {
  fill: color-mix(in srgb, rgb(var(--v-theme-primary)) 12%, rgb(var(--v-theme-surface)));
}

.ship-map .ship-map__route {
  fill: none;
  stroke: rgba(var(--v-theme-on-surface), 0.08);
  stroke-linecap: round;
  cursor: pointer;
  transition: opacity 0.2s ease, stroke 0.2s ease;
}

.ship-map .ship-map__flow {
  --route: rgb(var(--v-theme-info));
  fill: none;
  stroke: var(--route);
  stroke-linecap: round;
  stroke-opacity: 0.55;
  transition: opacity 0.2s ease;
}

.ship-map .ship-map__flow.is-active {
  stroke-dasharray: 2 12;
  stroke-opacity: 0.95;
  animation: ship-map-flow 1.1s linear infinite;
}

.ship-map .ship-map__flow--primary { --route: rgb(var(--v-theme-primary)); }
.ship-map .ship-map__flow--success { --route: rgb(var(--v-theme-success)); }
.ship-map .ship-map__flow--warning { --route: rgb(var(--v-theme-warning)); }
.ship-map .ship-map__flow--error { --route: rgb(var(--v-theme-error)); }
.ship-map .ship-map__flow--grey { --route: rgba(var(--v-theme-on-surface), 0.45); }

.ship-map--dim .ship-map__flow:not(.is-focus),
.ship-map--dim .ship-map__route:not(.is-focus),
.ship-map--dim .ship-map__marker:not(.is-focus) {
  opacity: 0.28;
}

.ship-map .ship-map__route.is-focus {
  stroke: rgba(var(--v-theme-primary), 0.16);
}

@keyframes ship-map-flow {
  to { stroke-dashoffset: -14; }
}

.ship-map__marker {
  background: none;
  border: 0;
  transition: opacity 0.2s ease;
}

/* Pins: a tilted head over a ground shadow, so they stand on the map. */
.ship-pin {
  --pin: rgb(var(--v-theme-primary));
  position: relative;
  width: 30px;
  height: 38px;
  animation: ship-pin-drop 0.5s cubic-bezier(0.34, 1.56, 0.64, 1) both;
}

.ship-pin--success { --pin: rgb(var(--v-theme-success)); }
.ship-pin--warning { --pin: rgb(var(--v-theme-warning)); }
.ship-pin--error { --pin: rgb(var(--v-theme-error)); }
.ship-pin--grey { --pin: rgba(var(--v-theme-on-surface), 0.55); }
.ship-pin.ship-pin--from { --pin: rgb(var(--v-theme-info)); }

.ship-pin__head {
  position: absolute;
  top: 0;
  left: 3px;
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border: 2px solid #fff;
  border-radius: 50% 50% 50% 0;
  background: linear-gradient(135deg, color-mix(in srgb, var(--pin) 70%, #fff), var(--pin));
  box-shadow: 0 4px 8px rgba(15, 23, 42, 0.28);
  color: #fff;
  transform: rotate(-45deg);
}

.ship-pin__head .mdi {
  font-size: 13px;
  line-height: 1;
  transform: rotate(45deg);
}

.ship-pin--from .ship-pin__head {
  border-radius: 8px;
  transform: none;
}

.ship-pin--from .ship-pin__head .mdi {
  transform: none;
}

.ship-pin__shadow {
  position: absolute;
  bottom: 1px;
  left: 9px;
  width: 12px;
  height: 5px;
  border-radius: 50%;
  background: rgba(15, 23, 42, 0.3);
  filter: blur(1px);
}

.ship-pin__ring {
  position: absolute;
  bottom: -4px;
  left: 1px;
  width: 28px;
  height: 14px;
  border: 2px solid var(--pin);
  border-radius: 50%;
  opacity: 0;
}

.ship-pin.is-active .ship-pin__ring {
  animation: ship-ring 2.2s ease-out infinite;
}

@keyframes ship-pin-drop {
  from { opacity: 0; transform: translateY(-18px); }
  to { opacity: 1; transform: none; }
}

@keyframes ship-ring {
  0% { opacity: 0.8; transform: scale(0.4); }
  100% { opacity: 0; transform: scale(1.6); }
}

/* Vehicles: a badge with the phase icon, a nose pointing where it heads,
   and a shadow that bobs with it. */
.ship-veh {
  --veh: rgb(var(--v-theme-info));
  position: relative;
  width: 34px;
  height: 34px;
  animation: ship-veh-in 0.45s cubic-bezier(0.34, 1.56, 0.64, 1) both;
}

.ship-veh--primary { --veh: rgb(var(--v-theme-primary)); }
.ship-veh--success { --veh: rgb(var(--v-theme-success)); }
.ship-veh--warning { --veh: rgb(var(--v-theme-warning)); }
.ship-veh--error { --veh: rgb(var(--v-theme-error)); }
.ship-veh--grey { --veh: rgba(var(--v-theme-on-surface), 0.55); }

.ship-veh__body {
  position: absolute;
  inset: 4px;
  z-index: 2;
  display: grid;
  place-items: center;
  border: 2px solid #fff;
  border-radius: 50%;
  background: linear-gradient(150deg, color-mix(in srgb, var(--veh) 65%, #fff), var(--veh));
  box-shadow: 0 6px 12px rgba(15, 23, 42, 0.3), inset 0 -3px 0 rgba(0, 0, 0, 0.12);
  color: #fff;
  animation: ship-veh-bob 1.6s ease-in-out infinite;
}

.ship-veh__body .mdi {
  font-size: 15px;
  line-height: 1;
}

.ship-veh.is-westbound .ship-veh__body .mdi {
  transform: scaleX(-1);
}

.ship-veh__nose {
  position: absolute;
  inset: 0;
  z-index: 1;
  transform: rotate(var(--heading, 0deg));
}

.ship-veh__nose::after {
  position: absolute;
  top: 50%;
  right: -3px;
  border-top: 6px solid transparent;
  border-bottom: 6px solid transparent;
  border-left: 9px solid var(--veh);
  content: '';
  transform: translateY(-50%);
}

.ship-veh__ring {
  position: absolute;
  inset: 0;
  border: 2px solid var(--veh);
  border-radius: 50%;
  opacity: 0;
}

.ship-veh:not(.is-terminal) .ship-veh__ring {
  animation: ship-ring 2.4s ease-out infinite;
}

.ship-veh.is-pulse .ship-veh__ring {
  border-width: 3px;
  animation: ship-ring 0.9s ease-out 4;
}

.ship-veh__shadow {
  position: absolute;
  bottom: -5px;
  left: 9px;
  width: 16px;
  height: 5px;
  border-radius: 50%;
  background: rgba(15, 23, 42, 0.28);
  filter: blur(1.5px);
  animation: ship-veh-shadow 1.6s ease-in-out infinite;
}

.ship-veh.is-terminal .ship-veh__body,
.ship-veh.is-terminal .ship-veh__shadow {
  animation: none;
}

.ship-veh__count {
  position: absolute;
  top: -6px;
  right: -8px;
  z-index: 3;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border: 2px solid #fff;
  border-radius: 9px;
  background: rgb(var(--v-theme-on-surface));
  color: rgb(var(--v-theme-surface));
  font-size: 10px;
  font-weight: 800;
  line-height: 14px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.ship-map__marker--vehicle.is-focus .ship-veh__body {
  box-shadow: 0 0 0 4px rgba(var(--v-theme-primary), 0.25), 0 6px 12px rgba(15, 23, 42, 0.3);
}

@keyframes ship-veh-in {
  from { opacity: 0; transform: scale(0.3); }
  to { opacity: 1; transform: none; }
}

@keyframes ship-veh-bob {
  0%, 100% { transform: translateY(0); }
  50% { transform: translateY(-3px); }
}

@keyframes ship-veh-shadow {
  0%, 100% { opacity: 1; transform: scaleX(1); }
  50% { opacity: 0.6; transform: scaleX(0.75); }
}

.ship-map__label {
  padding: 3px 8px;
  border: 0;
  border-radius: 999px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 3px 10px rgba(15, 23, 42, 0.16);
  color: rgb(var(--v-theme-on-surface));
  font-size: 0.74rem;
  font-weight: 700;
  white-space: nowrap;
}

.ship-map__label::before {
  display: none;
}

.ship-map__tip-wrap {
  padding: 6px 10px;
  border-radius: 10px;
  font: inherit;
}

.ship-map__tip {
  display: grid;
  gap: 1px;
  font-size: 0.78rem;
}

.ship-map__tip-route {
  color: rgba(0, 0, 0, 0.6);
}

.ship-map__overlay {
  position: absolute;
  top: 12px;
  left: 12px;
  z-index: 500;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  max-width: calc(100% - 64px);
}

.ship-map__fit {
  position: absolute !important;
  top: 86px;
  right: 10px;
  z-index: 500;
  box-shadow: 0 1px 5px rgba(0, 0, 0, 0.25);
}

.ship-map .leaflet-control-zoom {
  border: 0;
  border-radius: 10px;
  overflow: hidden;
  box-shadow: 0 1px 5px rgba(0, 0, 0, 0.25);
}

.ship-map__feedback {
  position: absolute;
  top: 50%;
  left: 50%;
  z-index: 500;
  width: min(80%, 320px);
  margin: 0;
  padding: 10px 14px;
  border-radius: 12px;
  background: rgba(var(--v-theme-surface), 0.92);
  box-shadow: 0 4px 14px rgba(15, 23, 42, 0.12);
  color: rgba(var(--v-theme-on-surface), 0.75);
  font-size: 0.85rem;
  text-align: center;
  transform: translate(-50%, -50%);
}

.ship-map__legend {
  position: absolute;
  right: 10px;
  bottom: 10px;
  left: 10px;
  z-index: 500;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 12px;
  padding: 6px 10px;
  border-radius: 12px;
  background: rgba(var(--v-theme-surface), 0.88);
  backdrop-filter: blur(6px);
  box-shadow: 0 2px 10px rgba(15, 23, 42, 0.1);
  color: rgba(var(--v-theme-on-surface), 0.75);
  font-size: 0.72rem;
}

.ship-map__key {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-weight: 600;
}

.ship-map__key::before {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: currentColor;
  content: '';
}

.ship-map__key--moving::before { background: rgb(var(--v-theme-info)); }
.ship-map__key--problem::before { background: rgb(var(--v-theme-warning)); }
.ship-map__key--done::before { background: rgb(var(--v-theme-success)); }

.ship-map__note {
  flex: 1 1 200px;
  text-align: right;
  opacity: 0.85;
}

.ship-map--static .ship-map__route {
  cursor: default;
}

.ship-map--still *,
.ship-map--still *::before,
.ship-map--still *::after {
  animation: none !important;
  transition: none !important;
}

/* On a narrow map the colours speak for themselves; the note stays. */
@container (max-width: 460px) {
  .ship-map__key {
    display: none;
  }

  .ship-map__note {
    flex-basis: 100%;
    font-size: 0.68rem;
    text-align: left;
  }
}

@media (prefers-reduced-motion: reduce) {
  .ship-map *,
  .ship-map *::before,
  .ship-map *::after {
    animation: none !important;
    transition: none !important;
  }
}
</style>
