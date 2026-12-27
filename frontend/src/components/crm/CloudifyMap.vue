<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ProvinceRelief from '../geo/ProvinceRelief.vue'
import ProvinceShape from '../geo/ProvinceShape.vue'
import CloudifyProvinceSummary from './CloudifyProvinceSummary.vue'
import { linkStatuses, type CustomerRow, type ProvinceTally } from './cloudifyCustomers'
import { vAsciiReveal } from '../../utils/asciiReveal'

// Where the customers are: the country in blocks, and beside it the same
// numbers as a list, or the chosen province. Search and status filter both.
const props = defineProps<{
  provinces: ProvinceTally[]
  /** Key of the chosen province; null for all of them. */
  selected: string | null
  /** The customers the filters leave. */
  customers: CustomerRow[]
}>()
const emit = defineEmits<{ 'update:selected': [key: string | null]; list: []; clear: [] }>()
const { t } = useI18n()

// A taste of the province; the list view has them all.
const preview = 20

const active = ref('')
const byCode = computed(() => new Map(props.provinces.filter(item => item.code).map(item => [item.code, item])))
const values = computed(() => Object.fromEntries([...byCode.value].map(([code, item]) => [code, item.count])))
const ranking = computed(() => props.provinces.filter(item => item.count).sort((a, b) => Number(!a.key) - Number(!b.key) || b.count - a.count))
const all = computed(() => ranking.value.reduce((sum, item) => sum + item.count, 0))
const most = computed(() => Math.max(1, ...ranking.value.map(item => item.count)))
const chosen = computed(() => props.selected === null ? undefined : props.provinces.find(item => item.key === props.selected))
const iconOf = (row: CustomerRow) => linkStatuses.find(look => look.value === row.status)!.icon

const panel = ref<HTMLElement>()
// The province a keyboard user just opened or left: their focus moves along.
let followed: string | null = null
function choose(key: string) {
  active.value = ''
  followed = panel.value?.querySelector(':focus-visible') ? key : null
  emit('update:selected', key === props.selected ? null : key)
}
function follow(side: Element) {
  if (followed === null) return
  const target = side.querySelector<HTMLElement>(`[data-key="${followed}"]`) || side.querySelector('button')
  followed = null
  target?.focus()
}
/** Picked on the map: on a phone the panel that tells about it may be below the screen. */
function pick(code: string) {
  choose(byCode.value.get(code)!.key)
  const still = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
  panel.value?.scrollIntoView?.({ block: 'nearest', behavior: still ? 'instant' : 'smooth' })
}
</script>

<template>
  <div class="explore">
    <!-- A swipe turns the map; the CRM tabs around it would take it as "next tab". -->
    <div class="scene" @touchend.stop>
      <ProvinceRelief v-model:active="active" class="relief" :values="values" :selected="chosen?.code" :label="t('crm_cloudify_map_label')"
        @select="pick">
        <template #card="{ code, label }">
          <CloudifyProvinceSummary :code="code" :name="label" :tally="byCode.get(code)" :all="all" />
        </template>
        <template #failed>{{ t('crm_cloudify_map_failed') }}</template>
      </ProvinceRelief>
      <p class="hint">{{ t('crm_cloudify_map_hint') }}</p>
    </div>

    <aside ref="panel" class="panel">
      <Transition name="panel" mode="out-in" @enter="follow">
        <section v-if="chosen" :key="chosen.key || 'unknown'" class="side" data-testid="cloudify-map-province">
          <v-btn size="small" variant="text" class="back text-none" prepend-icon="mdi-arrow-left" data-testid="cloudify-map-back"
            @click="choose(chosen.key)">
            {{ t('crm_cloudify_map_all') }}
          </v-btn>
          <CloudifyProvinceSummary class="chosen" :code="chosen.code" :name="chosen.name" :tally="chosen" :all="all" />
          <ul v-if="customers.length" class="scroll people">
            <li v-for="row in customers.slice(0, preview)" :key="row.customer_code">
              <v-icon size="16" :class="`is-${row.status}`" :aria-label="t(`crm_cloudify_status_${row.status}`)" role="img">{{ iconOf(row) }}</v-icon>
              <span class="person">
                <span class="person-name">{{ row.name || row.customer_code }}</span>
                <span class="person-more">{{ [row.name && row.customer_code, row.phones[0]?.number].filter(Boolean).join(' · ') || t('crm_cloudify_no_phone') }}</span>
              </span>
            </li>
          </ul>
          <v-btn v-if="customers.length" variant="tonal" color="primary" class="open text-none" append-icon="mdi-arrow-right"
            data-testid="cloudify-map-open" @click="emit('list')">
            {{ t('crm_cloudify_map_open', { count: customers.length.toLocaleString('vi') }) }}
          </v-btn>
        </section>

        <section v-else key="all" class="side" data-testid="cloudify-map-ranking">
          <p v-ascii-reveal class="total"><b data-ascii-value>{{ all.toLocaleString('vi') }}</b> {{ t('crm_cloudify_map_customers') }}</p>
          <p class="sub">{{ t('crm_cloudify_map_covered', { count: ranking.filter(item => item.key).length }) }}</p>
          <ul v-if="ranking.length" class="scroll ranks" @pointerleave="active = ''">
            <li v-for="item in ranking" :key="item.key || 'unknown'">
              <button type="button" class="rank" :class="{ 'is-active': item.code && item.code === active }" :data-key="item.key" :data-testid="`cloudify-rank-${item.key || 'unknown'}`"
                @pointerenter="active = item.code" @focus="active = item.code" @blur="active = ''" @click="choose(item.key)">
                <ProvinceShape :code="item.code" :name="item.name" size="30" />
                <span class="rank-name">{{ item.name || t('crm_cloudify_province_unknown') }}</span>
                <b>{{ item.count.toLocaleString('vi') }}</b>
                <span class="track" aria-hidden="true"><span :style="{ transform: `scaleX(${item.count / most})` }" /></span>
              </button>
            </li>
          </ul>
          <div v-else class="nothing">
            <span>{{ t('crm_cloudify_no_match') }}</span>
            <v-btn size="small" variant="tonal" class="text-none" @click="emit('clear')">{{ t('crm_cloudify_clear_filters') }}</v-btn>
          </div>
        </section>
      </Transition>
    </aside>
  </div>
</template>

<style scoped>
/* One window: the map and its panel share a height, and only the panel scrolls. */
.explore { display: grid; grid-template-columns: minmax(0, 1fr) 304px; height: clamp(440px, 100dvh - 360px, min(760px, 72cqi)); border-top: 1px solid var(--cqa-line); }
.scene { position: relative; min-width: 0; background: radial-gradient(120% 90% at 45% 40%, transparent 30%, var(--cqa-tint)); }
.relief { position: absolute; inset: 0; }
.hint { position: absolute; inset: auto 16px 12px; margin: 0; font-size: .75rem; color: var(--cqa-muted); pointer-events: none; }

.panel { min-width: 0; min-height: 0; border-inline-start: 1px solid var(--cqa-line); overflow: hidden; }
.side { display: flex; flex-direction: column; height: 100%; padding: 14px 0 0; }
.side > * { flex: none; margin-inline: 16px; }
.side > .scroll { flex: 1; min-height: 0; margin: 10px 0 0; padding: 0 8px 8px; list-style: none; overflow-y: auto; overscroll-behavior: contain; scrollbar-width: thin; }
.total { margin-block: 0; font-size: .875rem; }
.total b { font-size: 1.5rem; font-weight: 700; line-height: 1.2; font-variant-numeric: tabular-nums; }
.sub { margin-block: 0; font-size: .8125rem; color: var(--cqa-muted); }

.rank {
  display: grid; grid-template-columns: 30px minmax(0, 1fr) auto; align-items: center; gap: 0 10px; width: 100%; padding: 5px 8px;
  border: 0; border-radius: 10px; background: none; color: inherit; font: inherit; font-size: .8125rem; text-align: start; cursor: pointer;
  transition: background-color .15s ease;
}
.rank .province-shape { grid-row: 1 / 3; }
.rank:hover, .rank.is-active { background: var(--cqa-tint); }
.rank:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.rank-name { font-weight: 600; line-height: 1.4; overflow-wrap: break-word; }
.rank b { font-weight: 650; font-variant-numeric: tabular-nums; }
.track { grid-column: 2 / 4; height: 4px; margin-top: 3px; border-radius: 2px; background: rgba(var(--v-theme-on-surface), .07); overflow: hidden; }
.track span { display: block; height: 100%; border-radius: 2px; background: rgb(var(--v-theme-primary)); transform-origin: 0 50%; transition: transform .45s cubic-bezier(.2, .8, .2, 1); }

.side > .back { align-self: flex-start; margin: -4px 0 8px 8px; letter-spacing: normal; }
.people { border-top: 1px solid var(--cqa-line); }
.people li { display: flex; gap: 10px; padding: 7px 8px; font-size: .8125rem; line-height: 1.4; }
.people li + li { border-top: 1px solid var(--cqa-line); }
.people .v-icon { margin-top: 2px; color: var(--cqa-muted); }
.people .is-linked { color: rgb(var(--v-theme-success)); }
.people .is-pending_qr { color: rgb(var(--v-theme-warning)); }
.person { min-width: 0; }
.person-name { display: block; font-weight: 600; overflow-wrap: anywhere; }
.person-more { display: block; color: var(--cqa-muted); font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.side > .open { margin-block: 10px 14px; letter-spacing: normal; }
.nothing { display: flex; flex-direction: column; align-items: center; gap: 10px; margin-block: auto; font-size: .875rem; text-align: center; color: var(--cqa-muted); }

.panel-enter-active { transition: opacity .2s ease, transform .24s cubic-bezier(.2, .8, .2, 1); }
.panel-leave-active { transition: opacity .1s ease; }
.panel-enter-from { opacity: 0; transform: translateX(10px); }
.panel-leave-to { opacity: 0; }

@container customers (max-width: 760px) {
  .explore { grid-template-columns: minmax(0, 1fr); height: auto; }
  .scene { height: clamp(320px, 120cqi, 480px); }
  .panel { height: 400px; border-inline-start: 0; border-top: 1px solid var(--cqa-line); }
}
@media (prefers-reduced-motion: reduce) {
  .explore *, .explore *::after { transition: none !important; }
}
</style>
