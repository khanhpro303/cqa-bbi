<template>
  <v-card class="geography" variant="flat" data-testid="delivery-geography-settings">
    <header class="geography-header">
      <div>
        <h2>{{ $t('delivery_geography_tab') }}</h2>
        <p>{{ words.description }}</p>
      </div>
      <div v-if="canEdit && draft" class="geography-actions">
        <v-btn variant="text" :disabled="saving" @click="resetDefaults">{{ words.reset }}</v-btn>
        <v-btn color="primary" :disabled="!dirty || !valid" :loading="saving" @click="save">{{ words.save }}</v-btn>
      </div>
    </header>

    <v-alert v-if="error" type="error" variant="tonal" class="ma-4" :text="error">
      <template v-if="!draft" #append>
        <v-btn variant="text" @click="load">{{ words.retry }}</v-btn>
      </template>
    </v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" />
    <template v-if="draft">
      <div class="zone-grid">
        <div
          v-for="zone in draft.zones"
          :key="zone.id"
          class="zone"
          :class="{ 'zone-over': dropZone === zone.id }"
          :style="{ '--zone-color': colors[zone.id] }"
          @dragover="acceptProvince($event, zone.id)"
          @dragleave="dropZone = null"
          @drop="dropProvince($event, zone.id)"
        >
          <div class="zone-heading">
            <span class="zone-dot" />
            <strong>{{ words.zones[zone.id] }}</strong>
            <v-icon
              v-if="canEdit && zone.id !== 'hcm'"
              class="zone-handle"
              size="19"
              draggable="true"
              :title="words.dragZone"
              @dragstart="startDrag($event, zone.id, 'zone')"
              @dragend="endDrag"
            >mdi-drag</v-icon>
          </div>
          <div class="zone-content">
            <span class="days">
              <span aria-hidden="true">+</span>
              <input
                v-if="canEdit && zone.id !== 'hcm'"
                v-model.number="zone.extra_days"
                class="offset-field"
                :aria-label="words.offset + ' · ' + words.zones[zone.id]"
                type="number" min="0" max="365" step="1" :disabled="saving"
              />
              <b v-else>{{ zone.extra_days }}</b>
              <span>{{ words.days }}</span>
            </span>
            <span class="zone-count">{{ zone.province_codes.length }} {{ words.provincesShort }}</span>
          </div>
        </div>
      </div>

      <div class="geography-body">
        <section class="geography-map" :aria-label="words.map">
          <div ref="mapContainer" class="map-canvas" />
          <div class="map-caption">
            <strong>{{ words.map }}</strong>
            <span v-if="mapError">{{ words.mapError }}</span>
            <span v-else-if="canEdit">{{ words.mapHelp }}</span>
          </div>
          <v-btn
            v-if="mapReady"
            class="map-fit"
            size="small"
            icon="mdi-fit-to-screen-outline"
            :aria-label="words.fitMap"
            :title="words.fitMap"
            @click="fitMap"
          />
          <div class="map-credit">
            <a href="https://github.com/truongdinh018/GeoVN/tree/da3c58c3a0dc21dcb651fa08200aff57492e5a9f" target="_blank" rel="noopener noreferrer">GeoVN</a>
            · <a href="https://github.com/thanglequoc/vietnamese-provinces-database" target="_blank" rel="noopener noreferrer">Vietnamese Provinces Database</a>
            · <a :href="licenseURL" target="_blank" rel="noopener noreferrer">MIT</a>
          </div>
        </section>

        <section class="province-panel" :aria-label="words.provinces">
          <div class="province-panel-top">
            <h3>{{ words.provinces }}</h3>
            <v-text-field
              v-model="query"
              :label="words.search"
              prepend-inner-icon="mdi-magnify"
              variant="outlined"
              density="compact"
              clearable
              hide-details
            />
            <div v-if="selected" class="province-selected">
              <span class="selection-name">{{ selected.name }}</span>
              <v-select
                :model-value="zoneByCode.get(selected.code)?.id"
                :items="zoneOptions"
                :label="words.currentZone"
                :disabled="!canEdit || selected.code === '79' || saving"
                variant="outlined"
                density="compact"
                hide-details
                @update:model-value="assign(selected.code, $event)"
              />
            </div>
          </div>
          <ul class="province-list">
            <li v-for="province in filteredProvinces" :key="province.code">
              <button
                type="button"
                class="province-row"
                :class="{ 'province-active': selectedCode === province.code }"
                :aria-pressed="selectedCode === province.code"
                :draggable="canEdit && province.code !== '79' && !saving"
                @click="selectProvince(province.code)"
                @dragstart="startDrag($event, province.code, 'province')"
                @dragend="endDrag"
              >
                <v-icon v-if="canEdit && province.code !== '79'" size="17" class="province-handle" aria-hidden="true">mdi-drag</v-icon>
                <span class="province-name">{{ province.name }}</span>
                <span class="province-days" :style="{ '--zone-color': zoneColor(province.code) }">
                  +{{ zoneByCode.get(province.code)?.extra_days ?? 0 }} {{ words.days }}
                </span>
              </button>
            </li>
            <li v-if="!filteredProvinces.length" class="empty-provinces">{{ words.noResults }}</li>
          </ul>
        </section>
      </div>
      <v-snackbar v-model="saved" color="success" :timeout="2500">{{ words.saved }}</v-snackbar>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import L from 'leaflet'
import type { FeatureCollection, Geometry } from 'geojson'
import 'leaflet/dist/leaflet.css'
import api from '../../api'

type ZoneID = 'north' | 'central' | 'south' | 'hcm'
interface Province { code: string; name: string }
interface Zone { id: ZoneID; extra_days: number; province_codes: string[] }
interface Geography { zones: Zone[] }
interface SettingsResponse { geography: Geography; defaults: Geography; provinces: Province[] }
interface MapProperties { code: string }

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const { locale } = useI18n()
const copy = {
  vi: {
    description: 'Số ngày theo vùng được cộng vào ngày giao dự kiến sau khi tính lịch làm việc.',
    reset: 'Khôi phục mặc định', save: 'Lưu thay đổi', saved: 'Đã lưu địa lý giao hàng', retry: 'Thử lại',
    zones: { north: 'Phía Bắc', central: 'Miền Trung', south: 'Phía Nam', hcm: 'TP. Hồ Chí Minh' },
    days: 'ngày', offset: 'Số ngày cộng thêm', provincesShort: 'tỉnh/thành', provinces: 'Tỉnh, thành phố',
    search: 'Tìm tỉnh/thành', currentZone: 'Vùng giao hàng', noResults: 'Không có tỉnh/thành phù hợp.',
    map: 'Bản đồ Việt Nam', fitMap: 'Xem toàn quốc', dragZone: 'Kéo vùng lên một tỉnh trên bản đồ',
    mapHelp: 'Kéo vùng lên bản đồ hoặc kéo tỉnh vào một vùng.',
    mapError: 'Bản đồ chưa tải được. Bạn vẫn có thể dùng danh sách tỉnh.',
    loadError: 'Không tải được địa lý giao hàng.', saveError: 'Không lưu được địa lý giao hàng.',
  },
  en: {
    description: 'Regional days are added after the estimated delivery date is calculated from the work calendar.',
    reset: 'Restore defaults', save: 'Save changes', saved: 'Delivery geography saved', retry: 'Retry',
    zones: { north: 'North', central: 'Central', south: 'South', hcm: 'Ho Chi Minh City' },
    days: 'days', offset: 'Additional days', provincesShort: 'provinces', provinces: 'Provinces and cities',
    search: 'Find a province or city', currentZone: 'Delivery zone', noResults: 'No matching provinces or cities.',
    map: 'Vietnam map', fitMap: 'Fit all of Vietnam', dragZone: 'Drag this zone onto a province on the map',
    mapHelp: 'Drag a zone onto the map or drag a province into a zone.',
    mapError: 'The map failed to load. You can still use the province list.',
    loadError: 'Could not load delivery geography.', saveError: 'Could not save delivery geography.',
  },
}
const words = computed(() => locale.value.startsWith('vi') ? copy.vi : copy.en)
const colors: Record<ZoneID, string> = { north: '#7667ff', central: '#e6a83f', south: '#1baa8b', hcm: '#f27383' }
const loading = ref(false)
const saving = ref(false)
const saved = ref(false)
const error = ref('')
const query = ref<string | null>('')
const draft = ref<Geography>()
const defaults = ref<Geography>()
const savedGeography = ref('')
const provinces = ref<Province[]>([])
const selectedCode = ref('')
const dropZone = ref<ZoneID | null>(null)
const mapContainer = ref<HTMLDivElement>()
const mapReady = ref(false)
const mapError = ref(false)
const licenseURL = import.meta.env.BASE_URL + 'maps/vietnam-provinces.MIT.txt'
const zoneByCode = computed(() => {
  const byCode = new Map<string, Zone>()
  for (const zone of draft.value?.zones ?? []) {
    for (const code of zone.province_codes) byCode.set(code, zone)
  }
  return byCode
})
const selected = computed(() => provinces.value.find(province => province.code === selectedCode.value))
const zoneOptions = computed(() => (draft.value?.zones ?? [])
  .filter(zone => zone.id !== 'hcm' || selectedCode.value === '79')
  .map(zone => ({ title: words.value.zones[zone.id], value: zone.id })))
const filteredProvinces = computed(() => {
  const search = fold(query.value ?? '')
  return provinces.value.filter(province => fold(province.name).includes(search) || province.code.includes(search))
})
const dirty = computed(() => JSON.stringify(draft.value) !== savedGeography.value)
const valid = computed(() => draft.value?.zones.every(zone =>
  Number.isInteger(zone.extra_days) && zone.extra_days >= 0 && zone.extra_days <= 365) ?? false)

let map: L.Map | undefined
let boundaries: L.GeoJSON<MapProperties> | undefined
let observer: ResizeObserver | undefined
let request = 0
let dragged: { kind: 'province' | 'zone'; value: string } | undefined

function fold(value: string) {
  return value.toLocaleLowerCase('vi').normalize('NFD').replace(/\p{M}/gu, '').replaceAll('đ', 'd').trim()
}

function clone(geography: Geography): Geography {
  return { zones: geography.zones.map(zone => ({ ...zone, province_codes: [...zone.province_codes] })) }
}

async function load() {
  const current = ++request
  const tenant = props.tenantId
  if (!tenant) return
  draft.value = undefined
  defaults.value = undefined
  selectedCode.value = ''
  error.value = ''
  saved.value = false
  saving.value = false
  loading.value = true
  try {
    const { data } = await api.get<SettingsResponse>(`/tenants/${tenant}/settings/delivery-geography`)
    if (current !== request) return
    provinces.value = [...data.provinces].sort((a, b) => a.name.localeCompare(b.name, 'vi'))
    defaults.value = data.defaults
    draft.value = clone(data.geography)
    savedGeography.value = JSON.stringify(data.geography)
  } catch {
    if (current === request) error.value = words.value.loadError
  } finally {
    if (current === request) loading.value = false
  }
}

function resetDefaults() {
  if (defaults.value) draft.value = clone(defaults.value)
}

async function save() {
  if (!props.canEdit || saving.value || !draft.value || !valid.value) return
  const current = request
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<Geography>(`/tenants/${props.tenantId}/settings/delivery-geography`, draft.value)
    if (current !== request) return
    draft.value = clone(data)
    savedGeography.value = JSON.stringify(data)
    saved.value = true
  } catch (err) {
    if (current !== request) return
    const response = err as { response?: { data?: { error?: string } } }
    error.value = response.response?.data?.error ?? words.value.saveError
  } finally {
    if (current === request) saving.value = false
  }
}

function zoneColor(code: string) {
  const zone = zoneByCode.value.get(code)
  return zone ? colors[zone.id] : '#697b91'
}

function selectProvince(code: string) {
  selectedCode.value = code
}

function assign(code: string, zoneID: string) {
  if (!props.canEdit || saving.value || code === '79' || zoneID === 'hcm') return
  const from = zoneByCode.value.get(code)
  const to = draft.value?.zones.find(zone => zone.id === zoneID)
  if (!from || !to || from.id === to.id) return
  from.province_codes = from.province_codes.filter(item => item !== code)
  to.province_codes = [...to.province_codes, code].sort()
  selectProvince(code)
}

function startDrag(event: DragEvent, value: string, kind: 'zone' | 'province') {
  if (!props.canEdit || saving.value || !event.dataTransfer) return
  dragged = { kind, value }
  event.dataTransfer.setData('text/plain', value)
  event.dataTransfer.effectAllowed = 'move'
}

function endDrag() {
  dragged = undefined
  dropZone.value = null
}

function acceptProvince(event: DragEvent, zoneID: ZoneID) {
  if (dragged?.kind !== 'province' || zoneID === 'hcm') return
  event.preventDefault()
  dropZone.value = zoneID
}

function dropProvince(event: DragEvent, zoneID: ZoneID) {
  if (dragged?.kind !== 'province') return
  event.preventDefault()
  assign(dragged.value, zoneID)
  endDrag()
}

function styleBoundary(feature?: { properties: MapProperties }): L.PathOptions {
  const code = feature?.properties.code ?? ''
  const active = selectedCode.value === code
  return { color: active ? '#ffffff' : '#0b203a', weight: active ? 2.5 : 1, fillColor: zoneColor(code), fillOpacity: active ? 1 : 0.83 }
}

function fitMap() {
  if (boundaries) map?.fitBounds(boundaries.getBounds(), { padding: [24, 24], animate: false })
}

function disposeMap() {
  observer?.disconnect()
  observer = undefined
  map?.remove()
  map = undefined
  boundaries = undefined
  mapReady.value = false
}

watch(() => props.tenantId, load, { immediate: true })
watch(mapContainer, async (container, _, onCleanup) => {
  disposeMap()
  mapError.value = false
  if (!container) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const response = await fetch(import.meta.env.BASE_URL + 'maps/vietnam-provinces.geojson', { signal: controller.signal })
    if (!response.ok) throw new Error('GeoJSON unavailable')
    const features = await response.json() as FeatureCollection<Geometry, MapProperties>
    if (controller.signal.aborted) return
    map = L.map(container, { zoomControl: false, attributionControl: false, scrollWheelZoom: false, zoomSnap: 0.25, maxZoom: 10 })
    L.control.zoom({ position: 'topright' }).addTo(map)
    boundaries = L.geoJSON<MapProperties>(features, {
      style: styleBoundary,
      onEachFeature(feature, layer) {
        const code = feature.properties.code
        const province = provinces.value.find(item => item.code === code)
        if (province) layer.bindTooltip(() => {
          const label = document.createElement('span')
          label.textContent = province.name
          return label
        }, { sticky: true })
        layer.on('click', () => selectProvince(code))
      },
    }).addTo(map)
    fitMap()
    boundaries.eachLayer(layer => {
      if (!(layer instanceof L.Path)) return
      const feature = (layer as L.Path & { feature?: { properties: MapProperties } }).feature
      const code = feature?.properties.code
      const shape = layer.getElement()
      if (!shape || !code) return
      shape.addEventListener('dragover', event => {
        if (dragged?.kind === 'zone' && code !== '79') event.preventDefault()
      })
      shape.addEventListener('drop', event => {
        if (dragged?.kind !== 'zone') return
        event.preventDefault()
        assign(code, dragged.value)
        endDrag()
      })
    })
    observer = new ResizeObserver(() => map?.invalidateSize({ pan: false }))
    observer.observe(container)
    mapReady.value = true
  } catch {
    if (!controller.signal.aborted) {
      disposeMap()
      mapError.value = true
    }
  }
}, { flush: 'post' })

watch([zoneByCode, selectedCode], () => {
  boundaries?.setStyle(styleBoundary)
})

onBeforeUnmount(() => {
  request++
  disposeMap()
})
</script>

<style scoped>
.geography { border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); border-radius: 20px; }
.geography-header { display: flex; justify-content: space-between; align-items: start; gap: 16px; padding: 24px; }
.geography-header h2 { margin: 0; font-size: clamp(1.35rem, 2.1vw, 1.85rem); line-height: 1.18; letter-spacing: -.035em; }
.geography-header p { margin: 8px 0 0; color: rgba(var(--v-theme-on-surface), .67); font-size: .9rem; }
.geography-actions { display: flex; flex-wrap: wrap; gap: 6px; }
.zone-grid { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 10px; padding: 0 24px 18px; }
.zone { min-width: 0; padding: 12px; border-radius: 13px; border: 1px solid color-mix(in srgb, var(--zone-color) 34%, transparent); background: color-mix(in srgb, var(--zone-color) 9%, rgb(var(--v-theme-surface))); }
.zone-over { outline: 2px solid var(--zone-color); background: color-mix(in srgb, var(--zone-color) 20%, rgb(var(--v-theme-surface))); }
.zone-heading, .zone-content, .days { display: flex; align-items: center; gap: 6px; }
.zone-heading { font-size: .84rem; min-height: 26px; }
.zone-heading strong { line-height: 1.15; }
.zone-content { justify-content: space-between; flex-wrap: wrap; margin-top: 5px; }
.zone-dot { flex: 0 0 9px; width: 9px; height: 9px; background: var(--zone-color); border-radius: 50%; }
.zone-handle { margin-left: auto; cursor: grab; }
.days { font-size: .83rem; }
.days b { font-size: 1.1rem; }
.offset-field { width: 42px; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); border-radius: 5px; padding: 0 2px; text-align: center; font-size: 1.05rem; font-weight: 700; font-variant-numeric: tabular-nums; }
.zone-count { font-size: .72rem; color: rgba(var(--v-theme-on-surface), .67); }
.geography-body { display: grid; grid-template-columns: minmax(0, 1fr) minmax(240px, 34%); gap: 12px; padding: 0 24px 24px; }
.geography-map { position: relative; isolation: isolate; height: clamp(415px, 58vh, 650px); min-width: 0; overflow: hidden; border-radius: 16px; background: radial-gradient(ellipse at 15% 5%, #244364, #0a1e35 66%); }
.map-canvas { position: absolute; inset: 0; z-index: 0; background: transparent; }
.map-caption { pointer-events: none; position: absolute; inset: auto auto 14px 14px; z-index: 550; display: grid; gap: 3px; max-width: min(230px, 68%); padding: 8px 10px; color: #f2f7ff; background: #101f34e8; border: 1px solid #65789268; border-radius: 9px; font-size: .8rem; }
.map-caption span { color: #c9d7ea; font-size: .72rem; }
.map-fit { position: absolute; z-index: 550; top: 79px; right: 10px; border-radius: 6px; }
.map-credit { position: absolute; z-index: 550; bottom: 3px; right: 5px; padding: 2px 5px; border-radius: 4px; background: #102034e8; color: #e3edfa; font-size: .64rem; text-align: right; }
.map-credit a { color: inherit; }
.province-panel { display: flex; flex-direction: column; max-height: clamp(415px, 58vh, 650px); min-width: 0; border-radius: 16px; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); overflow: hidden; }
.province-panel-top { display: grid; gap: 9px; padding: 12px; border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); }
.province-panel-top h3 { margin: 0; font-size: .98rem; }
.province-selected { display: grid; gap: 6px; padding: 9px; border-radius: 9px; background: rgba(var(--v-theme-primary), .08); }
.selection-name { font-size: .83rem; font-weight: 700; }
.province-list { min-height: 0; overflow: auto; margin: 0; padding: 4px 6px; list-style: none; }
.province-row { display: flex; width: 100%; padding: 9px 6px; align-items: center; gap: 4px; text-align: left; border: 0; border-radius: 7px; background: transparent; color: inherit; font: inherit; font-size: .81rem; }
.province-row:hover, .province-active { background: rgba(var(--v-theme-primary), .1); }
.province-row:focus-visible, .offset-field:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.province-handle { cursor: grab; }
.province-name { flex: 1; }
.province-days { border-left: 3px solid var(--zone-color); padding-inline: 4px; white-space: nowrap; font-variant-numeric: tabular-nums; }
.empty-provinces { padding: 12px; color: rgba(var(--v-theme-on-surface), .67); font-size: .8rem; }
@media (max-width: 1180px) { .zone-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 760px) {
  .geography-header { flex-direction: column; padding: 16px; }
  .zone-grid, .geography-body { padding-inline: 16px; }
  .geography-body { grid-template-columns: minmax(0, 1fr); }
  .province-panel { max-height: 340px; }
}
</style>
