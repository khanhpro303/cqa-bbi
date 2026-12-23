<script setup lang="ts">
import { computed, defineAsyncComponent, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import ProvinceShape from '../geo/ProvinceShape.vue'
import { readLocalStorage, writeLocalStorage } from '../../utils/storage'
import { linkStatuses, searchRows, tallyProvinces, toRow, type CustomerRow, type LinkStatus } from './cloudifyCustomers'

// Only those who open the map download it.
const CloudifyMap = defineAsyncComponent(() => import('./CloudifyMap.vue'))

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const emit = defineEmits<{ qr: [customer: CustomerRow]; assigned: []; notify: [text: string, color: string] }>()
const { t } = useI18n()

const pageSize = 10
// One, two or three even rows of tiles, whatever the width: 6 = 6×1 = 3×2 = 2×3.
const tilesPerPage = 6
const statusLooks: { value: LinkStatus | 'all'; icon: string }[] = [
  { value: 'all', icon: 'mdi-account-multiple-outline' },
  ...linkStatuses,
]
const views = [
  { value: 'list', icon: 'mdi-format-list-bulleted' },
  { value: 'map', icon: 'mdi-map-outline' },
] as const
type ViewName = typeof views[number]['value']
const viewKey = 'cqa_cloudify_view'

const rows = shallowRef<CustomerRow[]>([])
const loading = ref(false)
const failed = ref(false)
const search = ref<string | null>('')
const status = ref<LinkStatus | 'all'>('all')
// null: every province; '': the customers whose address names none.
const province = ref<string | null>(null)
const provincePage = ref(1)
const chosenView = ref<ViewName>(readLocalStorage(viewKey) === 'map' ? 'map' : 'list')
const page = ref(1)

const searched = computed(() => searchRows(rows.value, search.value))
const inProvince = (row: CustomerRow) => province.value === null || row.provinceKey === province.value
const inStatus = (row: CustomerRow) => status.value === 'all' || row.status === status.value
const matches = computed(() => searched.value.filter(row => inProvince(row) && inStatus(row)))
// Each filter counts what the other filters leave, so a number is what a click shows.
const statuses = computed(() => {
  const pool = searched.value.filter(inProvince)
  return statusLooks.map(look => ({
    ...look, count: look.value === 'all' ? pool.length : pool.filter(row => row.status === look.value).length,
  }))
})
const provinces = computed(() => tallyProvinces(rows.value, searched.value, status.value))
const provinceCount = computed(() => provinces.value.filter(item => item.key).length)
// Without a known province there is nothing to put on a map.
const view = computed(() => provinceCount.value ? chosenView.value : 'list')
const provincePages = computed(() => Math.max(1, Math.ceil(provinces.value.length / tilesPerPage)))
const shownProvinces = computed(() => provinces.value.slice((provincePage.value - 1) * tilesPerPage, provincePage.value * tilesPerPage))
// Said on the button too: its tile may be on another page.
const chosenProvince = computed(() => provinces.value.find(item => item.key === province.value)?.name || t('crm_cloudify_province_unknown'))
const turn = ref<'next' | 'prev'>('next')

function showProvinces(target: number) {
  const next = Math.min(provincePages.value, Math.max(1, target))
  if (next === provincePage.value) return
  turn.value = next > provincePage.value ? 'next' : 'prev'
  provincePage.value = next
}
function show(name: ViewName) {
  chosenView.value = name
  writeLocalStorage(viewKey, name)
}

const filtered = computed(() => !!search.value?.trim() || status.value !== 'all' || province.value !== null)
const pageCount = computed(() => Math.max(1, Math.ceil(matches.value.length / pageSize)))
const shown = computed(() => matches.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const range = computed(() => ({
  from: matches.value.length ? (page.value - 1) * pageSize + 1 : 0,
  to: Math.min(page.value * pageSize, matches.value.length),
  total: matches.value.length,
}))

watch([search, status, province], () => { page.value = 1 })
watch(pageCount, count => { if (page.value > count) page.value = count })
watch(provinces, list => {
  if (province.value !== null && !list.some(item => item.key === province.value)) province.value = null
  showProvinces(provincePage.value)
})
// Chosen on the map, or anywhere else: the tiles open at it.
watch(province, key => {
  if (key !== null) showProvinces(Math.floor(provinces.value.findIndex(item => item.key === key) / tilesPerPage) + 1)
})

let request = 0
async function load() {
  const current = ++request
  loading.value = true
  failed.value = false
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/crm/cloudify-customers`)
    if (current !== request) return
    rows.value = (Array.isArray(data) ? data : []).map(toRow)
  } catch {
    if (current !== request) return
    failed.value = true
    // The last good list stays; without one the card itself says what failed.
    if (rows.value.length) emit('notify', t('crm_cloudify_load_error'), 'error')
  } finally {
    if (current === request) loading.value = false
  }
}
watch(() => props.tenantId, () => {
  rows.value = []
  clearFilters()
  void load()
}, { immediate: true })

function clearFilters() {
  search.value = ''
  status.value = 'all'
  province.value = null
}

const placeOf = (row: CustomerRow) => [row.province, row.region].filter(Boolean).join(' · ')
const iconOf = (row: CustomerRow) => linkStatuses.find(look => look.value === row.status)!.icon
const labelOf = (row: { name: string; customer_code: string }) => row.name || row.customer_code

const assigning = ref<CustomerRow | null>(null)
const assignOpen = ref(false)
const assignPhone = ref('')
const assignForm = ref<{ validate: () => Promise<{ valid: boolean }> } | null>(null)
const saving = ref(false)
const phoneRules = [
  (value?: string) => !!value?.trim() || t('crm_cloudify_assign_required'),
  (value?: string) => /^[0-9]{9,11}$/.test((value || '').trim()) || t('crm_cloudify_assign_invalid'),
]

function openAssign(row: CustomerRow) {
  assigning.value = row
  assignPhone.value = row.cqa_phone || row.cloudify_phone
  assignOpen.value = true
}

async function saveAssign() {
  const row = assigning.value
  if (!props.canEdit || !row || !assignForm.value || saving.value) return
  saving.value = true
  try {
    assignPhone.value = (assignPhone.value || '').trim()
    const { valid } = await assignForm.value.validate()
    if (!valid) return
    await api.post(`/tenants/${props.tenantId}/crm/cloudify-customers/assign-phone`, {
      customer_code: row.customer_code, name: labelOf(row), phone_number: assignPhone.value,
    })
    emit('notify', t('crm_cloudify_assign_saved', { name: labelOf(row) }), 'success')
    assignOpen.value = false
    emit('assigned')
    await load()
  } catch (err) {
    const response = err as { response?: { data?: { error?: string } } }
    emit('notify', response.response?.data?.error || t('crm_cloudify_assign_error'), 'error')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <v-card class="cqa-floating customers" :aria-label="t('crm_cloudify_customers')" tag="section">
    <v-progress-linear v-if="loading" indeterminate color="primary" height="2" class="busy" />

    <div class="statuses" role="group" :aria-label="t('crm_cloudify_status')">
      <button v-for="item in statuses" :key="item.value" type="button" class="status" :class="`is-${item.value}`"
        :aria-pressed="status === item.value" :data-testid="`cloudify-status-${item.value}`" @click="status = item.value">
        <span class="status-icon" aria-hidden="true"><v-icon size="20">{{ item.icon }}</v-icon></span>
        <span class="status-text">
          <span class="status-count">{{ item.count.toLocaleString('vi') }}</span>
          <span class="status-name">{{ t(`crm_cloudify_status_${item.value}`) }}</span>
        </span>
      </button>
    </div>

    <div class="tools">
      <v-text-field v-model="search" data-testid="cloudify-search" prepend-inner-icon="mdi-magnify" clearable single-line
        hide-details density="compact" :placeholder="t('crm_cloudify_search')" :aria-label="t('crm_cloudify_search')" />
      <v-btn-toggle v-if="provinceCount" :model-value="view" mandatory density="compact" variant="outlined" color="primary" divided class="views"
        :aria-label="t('crm_cloudify_view')" @update:model-value="show">
        <v-btn v-for="item in views" :key="item.value" :value="item.value" :prepend-icon="item.icon" class="text-none"
          :title="t(`crm_cloudify_view_${item.value}`)" :data-testid="`cloudify-view-${item.value}`">
          <span class="view-name">{{ t(`crm_cloudify_view_${item.value}`) }}</span>
        </v-btn>
      </v-btn-toggle>
      <v-btn variant="outlined" prepend-icon="mdi-refresh" class="refresh text-none" data-testid="cloudify-refresh"
        :loading="loading" @click="load">
        {{ t('crm_cloudify_refresh') }}
      </v-btn>
    </div>

    <CloudifyMap v-if="view === 'map'" v-model:selected="province" :provinces="provinces" :customers="matches"
      @list="show('list')" @clear="clearFilters" />

    <section v-if="provinceCount && view === 'list'" class="provinces" aria-labelledby="cloudify-provinces-title">
      <header class="provinces-head">
        <h2 id="cloudify-provinces-title">{{ t('crm_cloudify_provinces') }}</h2>
        <p>{{ t('crm_cloudify_provinces_hint') }}</p>
        <v-btn v-if="province !== null" size="small" variant="text" class="text-none" prepend-icon="mdi-close"
          data-testid="cloudify-province-clear" @click="province = null">
          {{ t('crm_cloudify_province_clear', { name: chosenProvince }) }}
        </v-btn>
        <div v-if="provincePages > 1" class="turner" role="group" :aria-label="t('crm_cloudify_provinces_total', { count: provinceCount })">
          <v-btn icon="mdi-chevron-left" size="small" density="comfortable" variant="text" data-testid="cloudify-provinces-prev"
            :disabled="provincePage === 1" :aria-label="t('crm_cloudify_provinces_prev')" @click="showProvinces(provincePage - 1)" />
          <span role="status">{{ provincePage }}/{{ provincePages }}</span>
          <v-btn icon="mdi-chevron-right" size="small" density="comfortable" variant="text" data-testid="cloudify-provinces-next"
            :disabled="provincePage === provincePages" :aria-label="t('crm_cloudify_provinces_next')" @click="showProvinces(provincePage + 1)" />
        </div>
      </header>
      <!-- Always one page of tiles, so the customers below never move. -->
      <Transition :name="`turn-${turn}`" mode="out-in">
        <div :key="provincePage" v-touch="{ left: () => showProvinces(provincePage + 1), right: () => showProvinces(provincePage - 1) }"
          class="tiles" role="group" aria-labelledby="cloudify-provinces-title">
          <button v-for="item in shownProvinces" :key="item.key || 'unknown'" type="button" class="tile"
            :class="{ 'is-empty': !item.count }" :aria-pressed="province === item.key"
            :data-testid="`cloudify-province-${item.key || 'unknown'}`" @click="province = province === item.key ? null : item.key">
            <ProvinceShape :code="item.code" :name="item.name" />
            <span class="tile-text">
              <span class="tile-name">{{ item.name || t('crm_cloudify_province_unknown') }}</span>
              <span class="tile-count">{{ t('crm_cloudify_province_count', { count: item.count.toLocaleString('vi') }) }}</span>
            </span>
          </button>
        </div>
      </Transition>
    </section>

    <div v-if="view === 'list'" class="list" :class="{ 'is-readonly': !canEdit }" :aria-busy="loading">
      <div v-if="shown.length" class="row captions" aria-hidden="true">
        <span class="who">{{ t('crm_cloudify_col_customer') }}</span>
        <span class="address">{{ t('crm_cloudify_col_address') }}</span>
        <span class="phones">{{ t('crm_cloudify_col_phone') }}</span>
        <span class="link">{{ t('crm_cloudify_col_link') }}</span>
      </div>

      <TransitionGroup v-if="shown.length" tag="ul" name="customer" class="rows" appear>
        <li v-for="(row, index) in shown" :key="row.customer_code" class="row" :style="{ '--index': index }" data-testid="cloudify-row">
          <ProvinceShape class="shape" :code="row.province_code" :name="row.province" />
          <div class="who">
            <span class="code">{{ row.customer_code }}</span>
            <span v-if="row.name" class="name">{{ row.name }}</span>
            <span class="place">{{ placeOf(row) || t('crm_cloudify_province_unknown') }}</span>
          </div>
          <p class="address" :class="{ missing: !row.address }">{{ row.address || t('crm_cloudify_no_address') }}</p>
          <div class="phones">
            <span v-for="line in row.phones" :key="line.number" class="phone">
              <span class="number">{{ line.number }}</span>
              <span class="source">{{ line.sources.map(source => t(`crm_cloudify_phone_${source}`)).join(' · ') }}</span>
            </span>
            <span v-if="!row.phones.length" class="missing">{{ t('crm_cloudify_no_phone') }}</span>
          </div>
          <div class="link">
            <span class="badge" :class="`is-${row.status}`">
              <IdentityAvatar v-if="row.status === 'linked'" customer :name="row.name" :src="row.avatar" size="24" />
              <v-icon v-else size="16" aria-hidden="true">{{ iconOf(row) }}</v-icon>
              {{ t(`crm_cloudify_status_${row.status}`) }}
            </span>
            <span v-if="row.verify_token" class="verify">
              <code>verify {{ row.verify_token }}</code>
              <v-btn icon="mdi-qrcode" size="small" density="comfortable" variant="text" data-testid="cloudify-qr"
                :aria-label="t('crm_cloudify_show_qr', { name: labelOf(row) })" :title="t('crm_cloudify_show_qr', { name: labelOf(row) })"
                @click="emit('qr', row)" />
            </span>
          </div>
          <v-btn v-if="canEdit" size="small" variant="outlined" class="action text-none" prepend-icon="mdi-cellphone-link"
            data-testid="cloudify-assign" :aria-label="t(row.cqa_phone ? 'crm_cloudify_reassign_for' : 'crm_cloudify_assign_for', { name: labelOf(row) })"
            @click="openAssign(row)">
            {{ t(row.cqa_phone ? 'crm_cloudify_reassign' : 'crm_cloudify_assign') }}
          </v-btn>
        </li>
      </TransitionGroup>

      <v-skeleton-loader v-else-if="loading" type="list-item-avatar-two-line@6" />
      <div v-else-if="failed" class="nothing" role="alert">
        <v-icon size="34" color="error" aria-hidden="true">mdi-cloud-alert-outline</v-icon>
        <span>{{ t('crm_cloudify_load_error') }}</span>
        <v-btn size="small" variant="tonal" class="text-none" @click="load">{{ t('crm_cloudify_refresh') }}</v-btn>
      </div>
      <div v-else class="nothing" data-testid="cloudify-empty">
        <v-icon size="34" aria-hidden="true">mdi-account-search-outline</v-icon>
        <span>{{ t(filtered ? 'crm_cloudify_no_match' : 'crm_cloudify_empty') }}</span>
        <v-btn v-if="filtered" size="small" variant="tonal" class="text-none" @click="clearFilters">{{ t('crm_cloudify_clear_filters') }}</v-btn>
      </div>
    </div>

    <footer v-if="view === 'list' && matches.length" class="foot">
      <span role="status">{{ t('crm_cloudify_range', range) }}</span>
      <v-pagination v-if="pageCount > 1" v-model="page" :length="pageCount" :total-visible="5" density="compact" size="small"
        active-color="primary" />
    </footer>

    <v-dialog v-model="assignOpen" max-width="480">
      <v-card v-if="assigning" class="cqa-dialog">
        <v-card-title>
          <v-icon>mdi-cellphone-link</v-icon>
          {{ t('crm_cloudify_assign_title') }}
        </v-card-title>
        <v-card-text>
          <div class="target">
            <ProvinceShape :code="assigning.province_code" :name="assigning.province" />
            <span class="who">
              <span class="code">{{ assigning.customer_code }}</span>
              <span v-if="assigning.name" class="name">{{ assigning.name }}</span>
            </span>
          </div>
          <v-form ref="assignForm" @submit.prevent="saveAssign">
            <v-text-field v-model="assignPhone" :label="t('crm_cloudify_assign_field')" :hint="t('crm_cloudify_assign_hint')"
              persistent-hint autofocus inputmode="tel" :rules="phoneRules" data-testid="cloudify-assign-phone" />
          </v-form>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="assignOpen = false">{{ t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="saving" data-testid="cloudify-assign-save" @click="saveAssign">
            {{ t('crm_cloudify_assign_confirm') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<style scoped>
/* Clip, not hidden: hidden makes a scroll box, and the pager could not stick to the window. */
.customers { container: customers / inline-size; overflow: clip; }
.busy { position: absolute; inset: 0 0 auto; z-index: 3; }

.statuses { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); border-bottom: 1px solid var(--cqa-line); }
.status {
  --tone: var(--v-theme-on-surface);
  position: relative; display: flex; align-items: center; gap: 12px; min-width: 0; padding: 13px 20px;
  border: 0; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer;
  transition: background-color .18s ease;
}
.status.is-linked { --tone: var(--v-theme-success); }
.status.is-pending_qr { --tone: var(--v-theme-warning); }
.status + .status { border-inline-start: 1px solid var(--cqa-line); }
.status::after {
  content: ''; position: absolute; inset: auto 0 -1px; height: 3px; border-radius: 3px 3px 0 0;
  background: rgb(var(--v-theme-primary)); transform: scaleX(0); transition: transform .25s cubic-bezier(.2, .8, .2, 1);
}
.status[aria-pressed='true']::after { transform: none; }
.status:hover, .status[aria-pressed='true'] { background: var(--cqa-tint); }
.status-icon {
  display: grid; place-items: center; flex: none; width: 38px; height: 38px; border-radius: 11px;
  color: color-mix(in srgb, rgb(var(--tone)) 78%, rgb(var(--v-theme-on-surface))); background: rgba(var(--tone), .12);
}
.is-all .status-icon, .is-unconfigured .status-icon { color: var(--cqa-muted); background: rgba(var(--v-theme-on-surface), .06); }
.status-text { min-width: 0; }
.status-count { display: block; font-size: 1.25rem; font-weight: 700; line-height: 1.2; font-variant-numeric: tabular-nums; }
.status-name { display: block; font-size: .8125rem; line-height: 1.4; color: var(--cqa-muted); }

.tools { display: flex; gap: 12px; padding: 14px 20px 12px; }
.tools > .v-text-field { flex: 1; min-width: 0; }
.tools :deep(.v-field) { border-radius: 10px; font-size: .875rem; }
.tools :deep(input::placeholder) { opacity: .7; }
.refresh { height: 40px; letter-spacing: normal; }
.views { flex: none; height: 40px; }
.views .v-btn { letter-spacing: normal; }
.views, .views .v-btn { border-color: rgba(var(--v-theme-on-surface), .16); }
/* Quiet until needed: one strong button per row would shout over the customers. */
.refresh, .action { border-color: rgba(var(--v-theme-on-surface), .16); }
li.row:hover .action, .action:focus-visible { color: rgb(var(--v-theme-primary)); border-color: rgba(var(--v-theme-primary), .45); }

.provinces { padding: 0 20px 16px; }
.provinces-head { display: flex; align-items: center; gap: 2px 10px; flex-wrap: wrap; min-height: 28px; margin-bottom: 8px; }
.provinces-head h2 { margin: 0; font-size: .875rem; font-weight: 650; line-height: 1.4; }
.provinces-head p { flex: 1; min-width: 0; margin: 0; font-size: .8125rem; color: var(--cqa-muted); }
.turner { display: flex; align-items: center; margin-inline-end: -6px; font-size: .8125rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
/* A short last page keeps the height of a full one. */
.tiles { --rows: 1; display: grid; gap: 10px; grid-template: repeat(var(--rows), minmax(56px, auto)) / repeat(calc(6 / var(--rows)), minmax(0, 1fr)); }
.tile {
  display: flex; align-items: center; gap: 9px; min-width: 0; padding: 7px 8px 7px 7px;
  border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner);
  background: rgb(var(--v-theme-surface)); color: inherit; font: inherit; text-align: start; cursor: pointer;
  transition: transform .2s ease, border-color .2s ease, box-shadow .2s ease, opacity .2s ease;
}
.tile .province-shape { --shape-size: 40px; }
.tile:hover { transform: translateY(-2px); box-shadow: var(--cqa-shadow-float); }
.tile[aria-pressed='true'] { border-color: rgb(var(--v-theme-primary)); box-shadow: inset 0 0 0 1px rgb(var(--v-theme-primary)); }
.tile.is-empty:not([aria-pressed='true']) { opacity: .5; }
.tile-text { flex: 1; min-width: 0; }
.tile-name { display: block; font-size: .8125rem; font-weight: 600; line-height: 1.35; overflow-wrap: break-word; }
.tile-count { display: block; font-size: .75rem; line-height: 1.4; color: var(--cqa-muted); font-variant-numeric: tabular-nums; }

.status:focus-visible, .tile:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }

.list { border-top: 1px solid var(--cqa-line); }
.rows { margin: 0; padding: 0; list-style: none; }
.row {
  display: grid; align-items: center; gap: 4px 16px; padding: 10px 20px;
  grid-template-columns: 52px minmax(0, 1.05fr) minmax(0, 1.65fr) minmax(0, .8fr) minmax(0, .9fr) 112px;
  grid-template-areas: 'shape who address phones link action';
}
.is-readonly .row { grid-template-columns: 52px minmax(0, 1.05fr) minmax(0, 1.65fr) minmax(0, .8fr) minmax(0, .9fr); grid-template-areas: 'shape who address phones link'; }
li.row { transition: background-color .15s ease; }
li.row + li.row { border-top: 1px solid var(--cqa-line); }
li.row:hover { background: var(--cqa-tint); }
/* Tabbing to a button never leaves it under the pager. */
li.row .v-btn { scroll-margin-block: 60px; }
.row > .shape { grid-area: shape; --shape-size: 52px; transition: transform .25s cubic-bezier(.2, .8, .2, 1); }
li.row:hover > .shape { transform: scale(1.06); }
.row > .who { grid-area: who; }
.row > .address { grid-area: address; }
.row > .phones { grid-area: phones; }
.row > .link { grid-area: link; }
.row > .action { grid-area: action; justify-self: end; letter-spacing: normal; }
.captions { padding-block: 9px; background: var(--cqa-tint); border-bottom: 1px solid var(--cqa-line); font-size: .75rem; font-weight: 600; color: var(--cqa-muted); }

.who { min-width: 0; }
.code { display: block; font-size: .9375rem; font-weight: 650; line-height: 1.4; overflow-wrap: anywhere; }
.name { display: block; font-size: .84375rem; line-height: 1.45; overflow-wrap: break-word; }
.place { display: block; font-size: .78125rem; line-height: 1.5; color: var(--cqa-muted); }
.address { margin: 0; min-width: 0; font-size: .84375rem; line-height: 1.5; overflow-wrap: break-word; }
.missing { color: var(--cqa-muted); font-size: .8125rem; opacity: .8; }
.captions .address { font-size: inherit; line-height: inherit; }
li .phones, li .link { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; min-width: 0; }
.phone { max-width: 100%; }
.number { display: block; font-size: .875rem; font-weight: 550; line-height: 1.4; font-variant-numeric: tabular-nums; overflow-wrap: break-word; }
.source { display: block; font-size: .71875rem; line-height: 1.35; color: var(--cqa-muted); }

.badge {
  --tone: var(--v-theme-on-surface);
  display: inline-flex; align-items: center; gap: 6px; min-height: 28px; padding: 2px 10px 2px 8px; border-radius: 14px;
  font-size: .78125rem; font-weight: 600; line-height: 1.3;
  color: color-mix(in srgb, rgb(var(--tone)) 62%, rgb(var(--v-theme-on-surface))); background: rgba(var(--tone), .12);
}
.badge.is-linked { --tone: var(--v-theme-success); padding-inline-start: 2px; }
.badge.is-pending_qr { --tone: var(--v-theme-warning); }
.badge.is-unconfigured { color: var(--cqa-muted); background: rgba(var(--v-theme-on-surface), .06); font-weight: 500; }
.verify { display: inline-flex; align-items: center; gap: 2px; }
.verify code { font-size: .75rem; font-weight: 600; white-space: nowrap; }

.nothing { display: flex; flex-direction: column; align-items: center; gap: 10px; padding: 48px 20px; font-size: .875rem; color: var(--cqa-muted); text-align: center; }

.foot {
  position: sticky; bottom: 0; z-index: 2; display: flex; align-items: center; justify-content: space-between; gap: 12px;
  min-height: 48px; padding: 6px 14px 6px 20px; border-top: 1px solid var(--cqa-line);
  background: rgb(var(--v-theme-surface)); font-size: .8125rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums;
}
.foot > span { white-space: nowrap; }

.target { display: flex; align-items: center; gap: 12px; margin-bottom: 18px; }

.customer-enter-active { transition: opacity .26s ease, transform .26s cubic-bezier(.2, .8, .2, 1); transition-delay: calc(var(--index) * 18ms); }
.customer-enter-from { opacity: 0; transform: translateY(8px); }
/* The old page goes at once: two pages at a time would stretch the card. */
.customer-leave-active { display: none; }
.turn-next-enter-active, .turn-prev-enter-active { transition: opacity .2s ease, transform .26s cubic-bezier(.2, .8, .2, 1); }
.turn-next-leave-active, .turn-prev-leave-active { transition: opacity .1s ease, transform .1s ease; }
.turn-next-enter-from, .turn-prev-leave-to { opacity: 0; transform: translateX(28px); }
.turn-prev-enter-from, .turn-next-leave-to { opacity: 0; transform: translateX(-28px); }

@container customers (max-width: 860px) {
  .tiles { --rows: 2; }
  .captions { display: none; }
  .row, .is-readonly .row {
    gap: 6px 14px; grid-template-columns: 52px minmax(0, 1.3fr) minmax(0, 1fr) auto;
    grid-template-areas: 'shape who link action' 'shape address phones phones';
  }
  .is-readonly .row { grid-template-columns: 52px minmax(0, 1.3fr) minmax(0, 1fr); grid-template-areas: 'shape who link' 'shape address phones'; }
}
@container customers (max-width: 600px) {
  .statuses { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .status { gap: 10px; padding: 12px 14px; }
  .status:nth-child(3) { border-inline-start: 0; }
  .status:nth-child(n + 3) { border-top: 1px solid var(--cqa-line); }
  .status-icon { width: 34px; height: 34px; }
  .status-count { font-size: 1.125rem; }
  .status-name { font-size: .75rem; }
  .tools { padding: 14px; gap: 8px; }
  .refresh { min-width: 40px; padding: 0; font-size: 0; }
  .refresh :deep(.v-btn__prepend) { margin: 0; font-size: 1.125rem; }
  .views .v-btn { min-width: 40px; padding: 0; }
  .views :deep(.v-btn__prepend) { margin: 0; font-size: 1.125rem; }
  .view-name { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }
  .provinces { padding: 0 14px 14px; }
  .provinces-head p { order: 1; flex-basis: 100%; }
  .provinces-head h2 { flex: 1; }
  .tiles { --rows: 3; gap: 8px; }
  .row, .is-readonly .row {
    gap: 8px 12px; padding: 14px; grid-template-columns: 48px minmax(0, 1fr) auto;
    grid-template-areas: 'shape who action' 'address address address' 'contact contact contact';
  }
  .is-readonly .row { grid-template-areas: 'shape who who' 'address address address' 'contact contact contact'; }
  /* Their own line, side by side, so a long status never squeezes the name. */
  .row > .phones { grid-area: contact; justify-self: start; max-width: 50%; }
  .row > .link { grid-area: contact; justify-self: end; max-width: 50%; }
  .row > .shape { --shape-size: 48px; }
  .row > .action { height: 36px; }
  li .link { align-items: flex-end; }
  .foot { padding: 6px 6px 6px 14px; }
  /* No room for page numbers: previous, this page, next. */
  .foot :deep(.v-pagination__item:not(.v-pagination__item--is-active)) { display: none; }
}
@media (prefers-reduced-motion: reduce) {
  .customers *, .customers *::after { transition: none !important; animation: none !important; }
}
</style>
