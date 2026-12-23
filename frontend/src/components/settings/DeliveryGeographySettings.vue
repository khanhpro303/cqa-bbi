<template>
  <v-card class="geography" variant="flat" data-testid="delivery-geography-settings">
    <div class="route-stripe" aria-hidden="true" />
    <header class="geography-header">
      <div class="hero-icon" aria-hidden="true"><v-icon size="26">mdi-truck-fast-outline</v-icon></div>
      <div class="hero-text">
        <h2>{{ $t('delivery_geography_tab') }}</h2>
        <p>{{ words.description }}</p>
        <div class="formula" data-testid="geography-formula">
          <span class="formula-chip"><v-icon size="16">mdi-calendar-check-outline</v-icon>{{ words.formulaCalendar }}</span>
          <span class="formula-op" aria-hidden="true">+</span>
          <span class="formula-chip formula-zone"><v-icon size="16">mdi-map-marker-distance</v-icon>{{ words.formulaZone }}</span>
          <span class="formula-op" aria-hidden="true">=</span>
          <span class="formula-chip formula-result"><v-icon size="16">mdi-package-variant-closed-check</v-icon>{{ words.formulaResult }}</span>
        </div>
      </div>
      <v-btn
        v-if="canEdit && draft"
        class="reset-btn"
        variant="text"
        prepend-icon="mdi-restore"
        :disabled="saving || isDefault"
        @click="resetDefaults"
      >{{ words.reset }}</v-btn>
    </header>

    <v-alert v-if="error" type="error" variant="tonal" class="mx-6 mb-4" :text="error">
      <template v-if="!draft" #append>
        <v-btn variant="text" @click="load">{{ words.retry }}</v-btn>
      </template>
    </v-alert>

    <div v-if="loading" class="geography-loading">
      <v-skeleton-loader type="image" class="skeleton-map" />
      <div class="skeleton-side">
        <v-skeleton-loader type="card" />
        <v-skeleton-loader type="list-item@4" />
      </div>
    </div>

    <template v-if="draft">
      <div class="geography-body">
        <section class="geography-map" :aria-label="words.map">
          <p v-if="mapError" class="map-feedback" role="status">{{ words.mapError }}</p>
          <div class="map-viewport">
            <div ref="mapContainer" class="map-canvas" />
            <v-btn
              v-if="mapReady"
              class="map-fit"
              size="small"
              icon="mdi-fit-to-screen-outline"
              :aria-label="words.fitMap"
              :title="words.fitMap"
              @click="fitMap"
            />
          </div>
          <div class="map-legend" role="group" :aria-label="words.legend" @mouseleave="hoverZone = null">
            <strong>{{ words.legend }}</strong>
            <button
              v-for="zone in draft.zones"
              :key="zone.id"
              type="button"
              class="legend-row"
              :class="{ 'legend-active': highlightZone === zone.id }"
              :style="{ '--zone-color': colors[zone.id] }"
              :aria-pressed="filterZone === zone.id"
              @mouseenter="hoverZone = zone.id"
              @focus="hoverZone = zone.id"
              @blur="hoverZone = null"
              @click="toggleFilter(zone.id)"
            >
              <span class="zone-dot" />
              <span class="legend-name">{{ words.zones[zone.id] }}</span>
              <b>+{{ zone.extra_days || 0 }}</b>
            </button>
            <span v-if="!mapError && canEdit" class="legend-help">{{ words.mapHelp }}</span>
          </div>
          <div class="map-credit">
            <a href="https://github.com/truongdinh018/GeoVN/tree/da3c58c3a0dc21dcb651fa08200aff57492e5a9f" target="_blank" rel="noopener noreferrer">GeoVN</a>
            · <a href="https://github.com/thanglequoc/vietnamese-provinces-database" target="_blank" rel="noopener noreferrer">Vietnamese Provinces Database</a>
            · <a :href="licenseURL" target="_blank" rel="noopener noreferrer">MIT</a>
          </div>
        </section>

        <section class="zone-grid" :aria-label="words.zonesTitle">
          <div
            v-for="zone in draft.zones"
            :key="zone.id"
            class="zone"
            :class="{ 'zone-over': dropZone === zone.id, 'zone-lit': highlightZone === zone.id, 'zone-fixed': zone.id === 'hcm' }"
            :style="{ '--zone-color': colors[zone.id] }"
            :data-testid="`zone-${zone.id}`"
            @mouseenter="hoverZone = zone.id"
            @mouseleave="hoverZone = null"
            @dragover="acceptProvince($event, zone.id)"
            @dragleave="dropZone = null"
            @drop="dropProvince($event, zone.id)"
          >
            <div class="zone-heading">
              <span class="zone-dot" />
              <strong>{{ words.zones[zone.id] }}</strong>
              <span v-if="savedDays(zone.id) !== zone.extra_days" class="was" :title="words.savedValue">
                {{ words.was }} {{ savedDays(zone.id) }}
              </span>
              <v-icon
                v-if="canEdit && zone.id !== 'hcm'"
                class="zone-handle"
                size="19"
                draggable="true"
                :title="words.dragZone"
                @dragstart="startDrag($event, zone.id, 'zone')"
                @dragend="endDrag"
              >mdi-drag</v-icon>
              <v-icon v-else-if="zone.id === 'hcm'" class="zone-lock" size="16" :title="words.hcmFixed">mdi-lock-outline</v-icon>
            </div>
            <div class="zone-days">
              <template v-if="canEdit && zone.id !== 'hcm'">
                <button
                  type="button"
                  class="step-btn"
                  :aria-label="words.decrease + ' · ' + words.zones[zone.id]"
                  :disabled="saving || !(zone.extra_days > 0)"
                  @click="step(zone, -1)"
                ><v-icon size="18">mdi-minus</v-icon></button>
                <input
                  v-model.number="zone.extra_days"
                  class="offset-field"
                  :class="{ 'offset-invalid': !validDays(zone.extra_days) }"
                  :aria-label="words.offset + ' · ' + words.zones[zone.id]"
                  type="number" min="0" max="365" step="1" inputmode="numeric" :disabled="saving"
                />
                <button
                  type="button"
                  class="step-btn"
                  :aria-label="words.increase + ' · ' + words.zones[zone.id]"
                  :disabled="saving || !(zone.extra_days < 365)"
                  @click="step(zone, 1)"
                ><v-icon size="18">mdi-plus</v-icon></button>
              </template>
              <b v-else class="days-static">+{{ zone.extra_days }}</b>
              <span class="days-unit">{{ words.days }}</span>
            </div>
            <div class="zone-footer">
              <span>{{ zone.id === 'hcm' ? words.fixed : zone.province_codes.length + ' ' + words.provincesShort }}</span>
              <span v-if="zone.id !== 'hcm'" class="zone-meter" aria-hidden="true">
                <span :style="{ width: share(zone) + '%' }" />
              </span>
            </div>
          </div>
        </section>

        <section class="province-panel" :aria-label="words.provinces">
          <div class="province-panel-top">
            <v-text-field
              v-model="query"
              :label="words.search"
              prepend-inner-icon="mdi-magnify"
              variant="outlined"
              density="compact"
              clearable
              hide-details
            />
            <div class="zone-filters" role="group" :aria-label="words.filter">
              <button
                type="button"
                class="filter-chip"
                :class="{ 'filter-on': !filterZone }"
                :aria-pressed="!filterZone"
                @click="filterZone = null"
              >{{ words.all }} <span>{{ provinces.length }}</span></button>
              <button
                v-for="zone in draft.zones"
                :key="zone.id"
                type="button"
                class="filter-chip"
                :class="{ 'filter-on': filterZone === zone.id }"
                :style="{ '--zone-color': colors[zone.id] }"
                :aria-pressed="filterZone === zone.id"
                :data-testid="`filter-${zone.id}`"
                @click="toggleFilter(zone.id)"
              ><span class="zone-dot" />{{ words.zones[zone.id] }} <span>{{ zone.province_codes.length }}</span></button>
            </div>
          </div>
          <TransitionGroup ref="listEl" tag="ul" name="row" class="province-list">
            <li
              v-for="item in listItems"
              :key="item.key"
              :class="item.kind === 'head' ? 'group-head' : 'province-item'"
              :style="{ '--zone-color': colors[item.zone.id] }"
              :data-code="item.kind === 'row' ? item.province.code : undefined"
            >
              <template v-if="item.kind === 'head'">
                <span class="zone-dot" />
                <strong>{{ words.zones[item.zone.id] }}</strong>
                <span class="group-days">+{{ item.zone.extra_days || 0 }} {{ words.days }}</span>
                <span class="group-count">{{ item.count }}</span>
              </template>
              <template v-else>
                <button
                  type="button"
                  class="province-row"
                  :class="{ 'province-active': selectedCode === item.province.code, 'province-hover': hoverCode === item.province.code }"
                  :aria-pressed="selectedCode === item.province.code"
                  :aria-expanded="selectedCode === item.province.code"
                  :draggable="canEdit && item.province.code !== '79' && !saving"
                  @click="toggleProvince(item.province.code)"
                  @dragstart="startDrag($event, item.province.code, 'province')"
                  @dragend="endDrag"
                >
                  <v-icon v-if="canEdit && item.province.code !== '79'" size="17" class="province-handle" aria-hidden="true">mdi-drag</v-icon>
                  <span class="province-name">{{ item.province.name }}</span>
                  <span v-if="movedCodes.has(item.province.code)" class="moved-dot" :title="words.moved" :aria-label="words.moved" />
                  <span class="province-days">+{{ item.zone.extra_days || 0 }} {{ words.days }}</span>
                  <v-icon size="16" class="province-chevron" aria-hidden="true">mdi-chevron-down</v-icon>
                </button>
                <div v-if="selectedCode === item.province.code" class="province-detail" data-testid="province-detail">
                  <p>{{ words.preview(item.province.name, item.zone.extra_days || 0) }}</p>
                  <p v-if="item.province.code === '79'" class="detail-note">{{ words.hcmFixed }}</p>
                  <div v-else-if="canEdit" class="move-to" role="group" :aria-label="words.moveTo">
                    <span>{{ words.moveTo }}</span>
                    <button
                      v-for="zone in movableZones"
                      :key="zone.id"
                      type="button"
                      class="move-chip"
                      :class="{ 'move-current': zone.id === item.zone.id }"
                      :style="{ '--zone-color': colors[zone.id] }"
                      :aria-pressed="zone.id === item.zone.id"
                      :disabled="saving"
                      :data-testid="`move-${zone.id}`"
                      @click="assign(item.province.code, zone.id)"
                    ><span class="zone-dot" />{{ words.zones[zone.id] }} · +{{ zone.extra_days || 0 }}</button>
                  </div>
                </div>
              </template>
            </li>
            <li v-if="!listItems.length" key="empty" class="empty-provinces">{{ words.noResults }}</li>
          </TransitionGroup>
        </section>
      </div>

      <Transition name="savebar">
        <div v-if="canEdit && dirty" class="save-bar" data-testid="geography-save-bar" role="status">
          <v-icon size="20" :color="valid ? 'primary' : 'error'">{{ valid ? 'mdi-pencil-circle-outline' : 'mdi-alert-circle-outline' }}</v-icon>
          <span class="save-bar-text">{{ valid ? words.unsaved(changeCount) : words.invalidDays }}</span>
          <v-btn variant="text" :disabled="saving" @click="discard">{{ words.discard }}</v-btn>
          <v-btn color="primary" variant="flat" :disabled="!valid" :loading="saving" @click="save">{{ words.save }}</v-btn>
        </div>
      </Transition>
      <v-snackbar v-model="saved" color="success" :timeout="2500">{{ words.saved }}</v-snackbar>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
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
type ListItem =
  | { kind: 'head'; key: string; zone: Zone; count: number }
  | { kind: 'row'; key: string; zone: Zone; province: Province }

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const { locale } = useI18n()
const copy = {
  vi: {
    description: 'Mỗi vùng có số ngày riêng, được cộng thêm vào ngày giao dự kiến sau khi đã tính theo lịch làm việc.',
    formulaCalendar: 'Ngày giao theo lịch làm việc', formulaZone: 'Số ngày của vùng', formulaResult: 'Ngày giao dự kiến',
    reset: 'Khôi phục mặc định', save: 'Lưu thay đổi', saved: 'Đã lưu địa lý giao hàng', retry: 'Thử lại',
    discard: 'Hoàn tác', unsaved: (n: number) => `Có ${n} thay đổi chưa lưu`,
    invalidDays: 'Số ngày cộng thêm phải là số nguyên từ 0 đến 365.',
    zones: { north: 'Phía Bắc', central: 'Miền Trung', south: 'Phía Nam', hcm: 'TP. Hồ Chí Minh' },
    zonesTitle: 'Vùng giao hàng', legend: 'Vùng giao hàng',
    days: 'ngày', offset: 'Số ngày cộng thêm', provincesShort: 'tỉnh/thành', provinces: 'Tỉnh, thành phố',
    decrease: 'Bớt 1 ngày', increase: 'Thêm 1 ngày', was: 'trước:', savedValue: 'Giá trị đang lưu',
    fixed: 'Cố định +0 ngày', hcmFixed: 'TP. Hồ Chí Minh luôn dùng ngày giao gốc (+0 ngày).',
    search: 'Tìm tỉnh/thành', filter: 'Lọc theo vùng', all: 'Tất cả', noResults: 'Không có tỉnh/thành phù hợp.',
    moveTo: 'Chuyển sang vùng', moved: 'Đã đổi vùng, chưa lưu',
    preview: (name: string, days: number) => days
      ? `Đơn giao tới ${name}: ngày theo lịch làm việc + ${days} ngày.`
      : `Đơn giao tới ${name}: giữ nguyên ngày theo lịch làm việc.`,
    map: 'Bản đồ Việt Nam', fitMap: 'Xem toàn quốc', dragZone: 'Kéo vùng lên một tỉnh trên bản đồ',
    mapHelp: 'Bấm tỉnh để xem, kéo vùng lên bản đồ hoặc kéo tỉnh vào thẻ vùng để đổi.',
    mapError: 'Bản đồ chưa tải được. Bạn vẫn có thể dùng danh sách tỉnh.',
    loadError: 'Không tải được địa lý giao hàng.', saveError: 'Không lưu được địa lý giao hàng.',
  },
  en: {
    description: 'Each zone has its own days, added to the estimated delivery date after the work calendar is applied.',
    formulaCalendar: 'Work-calendar date', formulaZone: 'Zone days', formulaResult: 'Estimated delivery',
    reset: 'Restore defaults', save: 'Save changes', saved: 'Delivery geography saved', retry: 'Retry',
    discard: 'Discard', unsaved: (n: number) => `${n} unsaved ${n === 1 ? 'change' : 'changes'}`,
    invalidDays: 'Additional days must be a whole number from 0 to 365.',
    zones: { north: 'North', central: 'Central', south: 'South', hcm: 'Ho Chi Minh City' },
    zonesTitle: 'Delivery zones', legend: 'Delivery zones',
    days: 'days', offset: 'Additional days', provincesShort: 'provinces', provinces: 'Provinces and cities',
    decrease: 'One day less', increase: 'One day more', was: 'was', savedValue: 'Saved value',
    fixed: 'Fixed at +0 days', hcmFixed: 'Ho Chi Minh City always uses the original date (+0 days).',
    search: 'Find a province or city', filter: 'Filter by zone', all: 'All', noResults: 'No matching provinces or cities.',
    moveTo: 'Move to', moved: 'Zone changed, not saved yet',
    preview: (name: string, days: number) => days
      ? `Orders to ${name}: work-calendar date + ${days} days.`
      : `Orders to ${name}: work-calendar date unchanged.`,
    map: 'Vietnam map', fitMap: 'Fit all of Vietnam', dragZone: 'Drag this zone onto a province on the map',
    mapHelp: 'Click a province to inspect it; drag a zone onto the map or a province onto a zone card to change it.',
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
const hoverCode = ref('')
const dropZone = ref<ZoneID | null>(null)
const hoverZone = ref<ZoneID | null>(null)
const filterZone = ref<ZoneID | null>(null)
const mapContainer = ref<HTMLDivElement>()
const listEl = ref<{ $el: HTMLElement }>()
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
const savedSnapshot = computed<Geography | undefined>(() => savedGeography.value ? JSON.parse(savedGeography.value) : undefined)
const savedZoneByCode = computed(() => {
  const byCode = new Map<string, ZoneID>()
  for (const zone of savedSnapshot.value?.zones ?? []) {
    for (const code of zone.province_codes) byCode.set(code, zone.id)
  }
  return byCode
})
const movedCodes = computed(() => {
  const moved = new Set<string>()
  for (const [code, zone] of zoneByCode.value) {
    if (savedZoneByCode.value.get(code) !== zone.id) moved.add(code)
  }
  return moved
})
const changeCount = computed(() => movedCodes.value.size + (draft.value?.zones ?? [])
  .filter(zone => savedDays(zone.id) !== zone.extra_days).length)
const highlightZone = computed(() => hoverZone.value ?? filterZone.value)
const movableZones = computed(() => (draft.value?.zones ?? []).filter(zone => zone.id !== 'hcm'))
const filteredProvinces = computed(() => {
  const search = fold(query.value ?? '')
  return provinces.value.filter(province => fold(province.name).includes(search) || province.code.includes(search))
})
const listItems = computed<ListItem[]>(() => {
  const items: ListItem[] = []
  for (const zone of draft.value?.zones ?? []) {
    if (filterZone.value && filterZone.value !== zone.id) continue
    const rows = filteredProvinces.value.filter(province => zoneByCode.value.get(province.code)?.id === zone.id)
    if (!rows.length) continue
    items.push({ kind: 'head', key: 'zone-' + zone.id, zone, count: rows.length })
    for (const province of rows) items.push({ kind: 'row', key: 'province-' + province.code, zone, province })
  }
  return items
})
const dirty = computed(() => JSON.stringify(draft.value) !== savedGeography.value)
const isDefault = computed(() => !!defaults.value && JSON.stringify(draft.value) === JSON.stringify(defaults.value))
const valid = computed(() => draft.value?.zones.every(zone => validDays(zone.extra_days)) ?? false)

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

function validDays(value: unknown) {
  return Number.isInteger(value) && (value as number) >= 0 && (value as number) <= 365
}

function savedDays(zoneID: ZoneID) {
  return savedSnapshot.value?.zones.find(zone => zone.id === zoneID)?.extra_days
}

function share(zone: Zone) {
  return provinces.value.length ? Math.round(zone.province_codes.length / provinces.value.length * 100) : 0
}

function step(zone: Zone, delta: number) {
  if (!props.canEdit || saving.value || zone.id === 'hcm') return
  const current = Number.isInteger(zone.extra_days) ? zone.extra_days : 0
  zone.extra_days = Math.min(365, Math.max(0, current + delta))
}

function toggleFilter(zoneID: ZoneID) {
  filterZone.value = filterZone.value === zoneID ? null : zoneID
}

async function load() {
  const current = ++request
  const tenant = props.tenantId
  if (!tenant) return
  draft.value = undefined
  defaults.value = undefined
  selectedCode.value = ''
  filterZone.value = null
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

function discard() {
  if (savedSnapshot.value) draft.value = clone(savedSnapshot.value)
  error.value = ''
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

async function revealProvince(code: string) {
  const visible = listItems.value.some(item => item.kind === 'row' && item.province.code === code)
  if (!visible) {
    query.value = ''
    filterZone.value = null
  }
  await nextTick()
  const row = listEl.value?.$el?.querySelector<HTMLElement>(`[data-code="${code}"]`)
  row?.scrollIntoView?.({
    block: 'nearest',
    behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',
  })
}

function selectProvince(code: string, reveal = false) {
  selectedCode.value = code
  if (reveal) void revealProvince(code)
}

function toggleProvince(code: string) {
  selectedCode.value = selectedCode.value === code ? '' : code
}

function assign(code: string, zoneID: string) {
  if (!props.canEdit || saving.value || code === '79' || zoneID === 'hcm') return
  const from = zoneByCode.value.get(code)
  const to = draft.value?.zones.find(zone => zone.id === zoneID)
  if (!from || !to || from.id === to.id) return
  from.province_codes = from.province_codes.filter(item => item !== code)
  to.province_codes = [...to.province_codes, code].sort()
  selectProvince(code, true)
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
  const hovered = hoverCode.value === code
  const dimmed = !!highlightZone.value && zoneByCode.value.get(code)?.id !== highlightZone.value
  return {
    color: active || hovered ? '#ffffff' : '#0b203a',
    weight: active ? 2.75 : hovered ? 1.75 : 1,
    fillColor: zoneColor(code),
    fillOpacity: active ? 1 : dimmed ? 0.16 : hovered ? 0.97 : 0.84,
  }
}

function tooltipFor(province: Province) {
  const zone = zoneByCode.value.get(province.code)
  const label = document.createElement('span')
  label.className = 'geo-tooltip'
  const name = document.createElement('strong')
  name.textContent = province.name
  label.append(name)
  if (zone) {
    const detail = document.createElement('span')
    detail.textContent = `${words.value.zones[zone.id]} · +${zone.extra_days || 0} ${words.value.days}`
    label.append(detail)
  }
  return label
}

function fitMap() {
  if (boundaries) map?.fitBounds(boundaries.getBounds(), { padding: [20, 20], animate: false })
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
        if (province) layer.bindTooltip(() => tooltipFor(province), { sticky: true, className: 'geo-tooltip-wrap' })
        layer.on('click', () => selectProvince(code, true))
        layer.on('mouseover', () => { hoverCode.value = code })
        layer.on('mouseout', () => { if (hoverCode.value === code) hoverCode.value = '' })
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

watch([zoneByCode, selectedCode, hoverCode, highlightZone], () => {
  boundaries?.setStyle(styleBoundary)
})

onBeforeUnmount(() => {
  request++
  disposeMap()
})
</script>

<style scoped>
.geography {
  container: geography / inline-size;
  --geo-height: clamp(540px, 74vh, 780px);
  position: relative;
  overflow: visible;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: var(--cqa-radius);
}
.route-stripe {
  height: 5px;
  border-radius: var(--cqa-radius) var(--cqa-radius) 0 0;
  background: linear-gradient(90deg, #7667ff 0 25%, #e6a83f 25% 50%, #1baa8b 50% 75%, #f27383 75%);
}
.geography-header { display: flex; align-items: flex-start; gap: 16px; padding: 22px 24px 18px; }
.hero-icon {
  flex: 0 0 52px; height: 52px; display: grid; place-items: center; border-radius: 16px;
  color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .1);
}
.hero-text { flex: 1; min-width: 0; }
.hero-text h2 { margin: 0; font-size: clamp(1.35rem, 2.1vw, 1.8rem); line-height: 1.18; letter-spacing: -.03em; }
.hero-text p { margin: 6px 0 0; color: rgba(var(--v-theme-on-surface), .67); font-size: .9rem; }
.reset-btn { flex: 0 0 auto; }
.formula { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: 12px; }
.formula-chip {
  display: inline-flex; align-items: center; gap: 6px; padding: 5px 11px; border-radius: 999px; font-size: .78rem;
  background: rgba(var(--v-theme-on-surface), .06); color: rgba(var(--v-theme-on-surface), .82);
}
.formula-zone { background: linear-gradient(90deg, #7667ff22, #e6a83f22, #1baa8b22); }
.formula-result { background: rgba(var(--v-theme-primary), .1); color: rgb(var(--v-theme-primary)); font-weight: 600; }
.formula-op { font-weight: 700; color: rgba(var(--v-theme-on-surface), .45); }

.geography-loading { display: grid; grid-template-columns: minmax(0, .9fr) minmax(0, 1.1fr); gap: 16px; padding: 0 24px 24px; }
.skeleton-map :deep(.v-skeleton-loader__image) { height: 420px; border-radius: 18px; }
.skeleton-side { display: grid; gap: 12px; align-content: start; }

.geography-body {
  display: grid;
  grid-template-columns: minmax(320px, .9fr) minmax(0, 1.1fr);
  grid-template-rows: auto minmax(0, 1fr);
  grid-template-areas: "map zones" "map list";
  gap: 14px;
  height: var(--geo-height);
  padding: 0 24px 24px;
}

/* Map */
.geography-map {
  grid-area: map; display: flex; flex-direction: column; min-width: 0; overflow: hidden; border-radius: 18px;
  background:
    radial-gradient(circle at 80% 12%, #2b4d7255, transparent 45%),
    radial-gradient(ellipse at 15% 5%, #244364, #0a1e35 66%);
}
.map-viewport { position: relative; isolation: isolate; flex: 1; min-height: 0; }
.map-canvas { position: absolute; inset: 0; z-index: 0; background: transparent; }
.map-legend {
  display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 2px;
  margin: 0 8px; padding: 8px; color: #f2f7ff; background: #0f1d31e6;
  border: 1px solid #65789255; border-radius: 12px; font-size: .8rem;
}
.map-legend > strong { grid-column: 1 / -1; padding: 0 4px 4px; font-size: .78rem; letter-spacing: .02em; color: #c9d7ea; }
.legend-row {
  display: flex; align-items: center; gap: 8px; padding: 5px 6px; border: 0; border-radius: 8px;
  background: transparent; color: inherit; font: inherit; text-align: left; cursor: pointer;
  transition: background-color .15s ease;
}
.legend-row:hover, .legend-active { background: #ffffff1a; }
.legend-row[aria-pressed="true"] { box-shadow: inset 0 0 0 1px var(--zone-color); }
.legend-name { flex: 1; }
.legend-row b { font-variant-numeric: tabular-nums; }
.legend-help { grid-column: 1 / -1; padding: 4px 4px 0; color: #b5c6dc; font-size: .7rem; line-height: 1.35; }
.map-feedback { margin: 0; padding: 12px; color: #e3edfa; font-size: .8rem; }
.map-fit { position: absolute; z-index: 550; top: 79px; right: 10px; border-radius: 6px; }
.map-credit { padding: 4px 8px; color: #e3edfa; font-size: .64rem; text-align: right; }
.map-credit a { color: inherit; }
.geography-map :deep(.geo-tooltip-wrap) { padding: 6px 9px; border-radius: 8px; border: 0; box-shadow: 0 6px 18px #0b203a40; }
.geography-map :deep(.geo-tooltip) { display: grid; gap: 1px; font-size: .78rem; }
.geography-map :deep(.geo-tooltip span) { color: #5a6b80; font-size: .72rem; }

/* Zone cards */
.zone-grid { grid-area: zones; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
.zone {
  position: relative; min-width: 0; padding: 12px 14px; border-radius: 14px;
  border: 1px solid color-mix(in srgb, var(--zone-color) 30%, transparent);
  background: color-mix(in srgb, var(--zone-color) 8%, rgb(var(--v-theme-surface)));
  transition: transform .18s ease, box-shadow .18s ease, background-color .18s ease;
}
.zone::before {
  content: ""; position: absolute; inset: 10px auto 10px 0; width: 3px; border-radius: 0 3px 3px 0; background: var(--zone-color);
}
.zone-lit { box-shadow: 0 6px 20px color-mix(in srgb, var(--zone-color) 22%, transparent); transform: translateY(-1px); }
.zone-over { outline: 2px dashed var(--zone-color); outline-offset: 2px; background: color-mix(in srgb, var(--zone-color) 18%, rgb(var(--v-theme-surface))); }
.zone-heading { display: flex; align-items: center; gap: 7px; min-height: 24px; font-size: .86rem; }
.zone-heading strong { line-height: 1.15; white-space: nowrap; }
.zone-dot { flex: 0 0 9px; width: 9px; height: 9px; background: var(--zone-color); border-radius: 50%; }
.zone-handle { margin-left: auto; cursor: grab; opacity: .6; }
.was + .zone-handle { margin-left: 0; }
.zone-handle:hover { opacity: 1; }
.zone-lock { margin-left: auto; opacity: .55; }
.zone-days { display: flex; align-items: center; flex-wrap: wrap; gap: 4px; margin-top: 8px; }
.step-btn {
  display: grid; place-items: center; width: 28px; height: 28px; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px; background: rgb(var(--v-theme-surface)); color: inherit; cursor: pointer; transition: background-color .15s ease;
}
.step-btn:hover:not(:disabled) { background: color-mix(in srgb, var(--zone-color) 16%, rgb(var(--v-theme-surface))); }
.step-btn:disabled { opacity: .4; cursor: default; }
.offset-field {
  width: 48px; height: 32px; border: 1px solid transparent; border-radius: 8px; background: transparent; color: inherit;
  text-align: center; font-size: 1.45rem; font-weight: 800; font-variant-numeric: tabular-nums; -moz-appearance: textfield;
}
.offset-field::-webkit-inner-spin-button, .offset-field::-webkit-outer-spin-button { -webkit-appearance: none; margin: 0; }
.offset-field:hover:not(.offset-invalid) { border-color: rgba(var(--v-border-color), var(--v-border-opacity)); }
.offset-invalid { border-color: rgb(var(--v-theme-error)); color: rgb(var(--v-theme-error)); }
.days-static { min-width: 32px; font-size: 1.45rem; font-weight: 800; font-variant-numeric: tabular-nums; }
.days-unit { font-size: .84rem; color: rgba(var(--v-theme-on-surface), .72); }
.was { margin-left: auto; padding: 1px 7px; border-radius: 999px; font-size: .7rem; background: rgba(var(--v-theme-warning), .16); white-space: nowrap; }
.zone-footer { display: flex; align-items: center; gap: 10px; margin-top: 8px; font-size: .74rem; color: rgba(var(--v-theme-on-surface), .67); }
.zone-footer > span:first-child { white-space: nowrap; }
.zone-meter { flex: 1; height: 5px; border-radius: 999px; overflow: hidden; background: color-mix(in srgb, var(--zone-color) 16%, transparent); }
.zone-meter span { display: block; height: 100%; border-radius: inherit; background: var(--zone-color); transition: width .3s ease; }

/* Province list */
.province-panel {
  grid-area: list; display: flex; flex-direction: column; min-height: 0; min-width: 0; overflow: hidden;
  border-radius: 16px; border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.province-panel-top { display: grid; gap: 10px; padding: 12px; border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); }
.zone-filters { display: flex; flex-wrap: wrap; gap: 6px; }
.filter-chip {
  display: inline-flex; align-items: center; gap: 6px; padding: 4px 10px; border-radius: 999px; font: inherit; font-size: .76rem;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity)); background: transparent; color: inherit; cursor: pointer;
  transition: background-color .15s ease, border-color .15s ease;
}
.filter-chip > span:last-child { color: rgba(var(--v-theme-on-surface), .55); font-variant-numeric: tabular-nums; }
.filter-chip:hover { background: rgba(var(--v-theme-on-surface), .05); }
.filter-on { border-color: var(--zone-color, rgb(var(--v-theme-primary))); background: color-mix(in srgb, var(--zone-color, rgb(var(--v-theme-primary))) 12%, transparent); font-weight: 600; }
.province-list { position: relative; flex: 1; min-height: 0; overflow: auto; margin: 0; padding: 0 6px 8px; list-style: none; }
.group-head {
  position: sticky; top: 0; z-index: 2; display: flex; align-items: center; gap: 8px; margin: 0 -6px; padding: 9px 14px 7px;
  font-size: .78rem; background: rgb(var(--v-theme-surface));
  border-bottom: 1px solid color-mix(in srgb, var(--zone-color) 30%, transparent);
}
.group-head strong { text-transform: uppercase; letter-spacing: .04em; }
.group-days { color: var(--zone-color); font-weight: 700; }
.group-count {
  margin-left: auto; min-width: 22px; padding: 0 6px; border-radius: 999px; text-align: center; font-variant-numeric: tabular-nums;
  background: color-mix(in srgb, var(--zone-color) 14%, transparent);
}
.province-item { margin-top: 2px; }
.province-row {
  display: flex; width: 100%; padding: 8px 8px; align-items: center; gap: 6px; text-align: left; border: 0; border-radius: 9px;
  background: transparent; color: inherit; font: inherit; font-size: .84rem; cursor: pointer; transition: background-color .15s ease;
}
.province-row:hover, .province-hover { background: rgba(var(--v-theme-on-surface), .05); }
.province-active { background: color-mix(in srgb, var(--zone-color) 14%, transparent); font-weight: 600; }
.province-row:focus-visible, .offset-field:focus-visible, .step-btn:focus-visible, .filter-chip:focus-visible,
.legend-row:focus-visible, .move-chip:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.province-handle { cursor: grab; opacity: .45; }
.province-name { flex: 1; min-width: 0; }
.moved-dot { width: 7px; height: 7px; border-radius: 50%; background: rgb(var(--v-theme-warning)); }
.province-days {
  padding: 1px 8px; border-radius: 999px; white-space: nowrap; font-size: .76rem; font-variant-numeric: tabular-nums;
  background: color-mix(in srgb, var(--zone-color) 14%, transparent);
}
.province-chevron { opacity: .4; transition: transform .2s ease; }
.province-active .province-chevron { transform: rotate(180deg); }
.province-detail {
  margin: 4px 4px 8px 26px; padding: 10px 12px; border-radius: 10px; font-size: .8rem;
  border-left: 3px solid var(--zone-color); background: rgba(var(--v-theme-on-surface), .035);
  animation: detail-in .2s ease;
}
.province-detail p { margin: 0; }
.detail-note { margin-top: 4px !important; color: rgba(var(--v-theme-on-surface), .62); }
.move-to { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: 8px; }
.move-to > span { margin-right: 2px; color: rgba(var(--v-theme-on-surface), .62); }
.move-chip {
  display: inline-flex; align-items: center; gap: 6px; padding: 4px 10px; border-radius: 999px; font: inherit; font-size: .76rem;
  border: 1px solid color-mix(in srgb, var(--zone-color) 40%, transparent); background: rgb(var(--v-theme-surface)); color: inherit; cursor: pointer;
}
.move-chip:hover:not(:disabled) { background: color-mix(in srgb, var(--zone-color) 12%, rgb(var(--v-theme-surface))); }
.move-current { background: color-mix(in srgb, var(--zone-color) 22%, rgb(var(--v-theme-surface))); font-weight: 700; }
.empty-provinces { padding: 16px 8px; color: rgba(var(--v-theme-on-surface), .67); font-size: .8rem; }
.row-move { transition: transform .32s cubic-bezier(.2, .8, .2, 1); }
.row-enter-active { transition: opacity .2s ease; }
.row-enter-from { opacity: 0; }
@keyframes detail-in { from { opacity: 0; transform: translateY(-4px); } to { opacity: 1; transform: none; } }

/* Save bar */
.save-bar {
  position: sticky; bottom: 16px; z-index: 600; display: flex; align-items: center; gap: 10px; flex-wrap: wrap;
  margin: -8px 24px 20px; padding: 10px 12px 10px 16px; border-radius: 14px;
  background: rgb(var(--v-theme-surface)); border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  box-shadow: 0 10px 30px rgba(11, 32, 58, .16);
}
.save-bar-text { flex: 1; min-width: 160px; font-size: .88rem; font-weight: 600; }
.savebar-enter-active, .savebar-leave-active { transition: opacity .2s ease, transform .2s ease; }
.savebar-enter-from, .savebar-leave-to { opacity: 0; transform: translateY(12px); }

@media (prefers-reduced-motion: reduce) {
  .zone, .row-move, .row-enter-active, .savebar-enter-active, .savebar-leave-active, .province-chevron, .zone-meter span { transition: none; }
  .province-detail { animation: none; }
}
/* Map and list side by side need room in the card itself: the app sidebar and
   the settings menu both take from the window width. */
@container geography (max-width: 760px) {
  .geography-body {
    height: auto; grid-template-columns: minmax(0, 1fr); grid-template-rows: none;
    grid-template-areas: "zones" "map" "list";
  }
  .map-viewport { flex: none; height: 440px; }
  .province-panel { max-height: 520px; }
  .geography-loading { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 760px) {
  .geography-header { flex-wrap: wrap; padding: 18px 16px 14px; }
  .hero-icon { display: none; }
  .hero-text { flex-basis: 100%; }
  .reset-btn { margin-left: -12px; }
  .formula { gap: 4px; }
  .formula-chip { padding: 4px 9px; font-size: .72rem; white-space: nowrap; }
  .map-legend { display: none; }
  .save-bar-text { flex: 1 1 calc(100% - 40px); }
  .save-bar .v-btn:first-of-type { margin-left: auto; }
  .geography-body { padding: 0 16px 16px; }
  .map-viewport { height: 380px; }
  .province-panel { max-height: 440px; }
  .save-bar { margin-inline: 12px; }
  .geography-loading { padding: 0 16px 16px; }
}
@media (max-width: 560px) {
  .zone-grid { grid-template-columns: minmax(0, 1fr); gap: 8px; }
  .zone { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; column-gap: 10px; }
  .zone-days { grid-row: span 2; grid-column: 2; margin-top: 0; flex-wrap: nowrap; }
  .zone-footer { margin-top: 4px; }
}
@media (max-width: 420px) {
  .zone { padding: 10px 10px 10px 12px; }
  .step-btn { width: 26px; height: 26px; }
  .offset-field { width: 40px; font-size: 1.3rem; }
}
</style>
