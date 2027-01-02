<!-- Everything the AI suggests, as a view of the chat panel: no page of its own. Owners and admins set it up here too. -->
<template>
  <div class="suggestions" tabindex="-1" data-testid="suggestions-view">
    <div v-if="store.reading" class="suggestions__bar">
      <span v-if="store.running" role="status"><span class="cqa-pill is-info is-live">{{ t('wsug_running') }}</span> {{ t('wsug_running_hint') }}</span>
      <span v-else :title="seen.join(', ') || undefined" data-testid="suggestions-last">{{ lastLook }}</span>
      <v-btn v-if="store.reading.saved && store.hasSight" icon variant="text" size="small" :disabled="store.running || !store.reading.agents_on" :aria-label="t('wsug_run')" :title="t('wsug_run')" data-testid="suggestions-run" @click="store.readNow()"><v-icon size="20">mdi-refresh</v-icon></v-btn>
      <v-btn icon variant="text" size="small" :aria-label="t('wsug_settings')" :title="t('wsug_settings')" data-testid="suggestions-settings" @click="openSettings()"><v-icon size="20">mdi-cog-outline</v-icon></v-btn>
    </div>

    <p v-if="store.reading && !store.reading.agents_on" class="suggestions__note cqa-state is-warning">{{ t('wsug_agents_off') }}</p>
    <ul v-else-if="troubled.length && !store.running" class="suggestions__note" data-testid="suggestions-trouble">
      <li v-for="(one, at) in troubled" :key="at" class="cqa-state is-warning"><strong>{{ one.name }}</strong>: <ProviderText :text="problemText(one.problem)" /></li>
    </ul>
    <p v-if="off" class="suggestions__note" data-testid="suggestions-off">{{ t('wsug_switched_off') }}</p>
    <button v-if="narrow" type="button" class="suggestions__wider" data-testid="suggestions-wider" @click="openSettings(true)"><v-icon size="18" color="primary" aria-hidden="true">mdi-creation-outline</v-icon><span>{{ t('wsug_wider') }}</span><v-icon size="18" aria-hidden="true">mdi-chevron-right</v-icon></button>
    <p v-if="store.problem" class="suggestions__note cqa-state is-error" role="alert">{{ t(store.problem) }}</p>

    <div v-if="store.loading && !store.list.length" class="cqa-empty" role="status"><v-progress-circular indeterminate size="24" width="3" color="primary" :aria-label="t('loading')" /></div>
    <div v-else-if="store.failed && !store.list.length" class="cqa-empty" role="alert">{{ t('wsug_load_failed') }}<v-btn variant="tonal" size="small" @click="store.load()">{{ t('retry') }}</v-btn></div>
    <div v-else-if="!store.list.length && (!store.reading || store.reading.agents_on || !store.isSetUp)" class="cqa-empty" data-testid="suggestions-empty">
      <template v-if="store.reading && !store.isSetUp">{{ t('wsug_off') }}<v-btn color="primary" variant="flat" size="small" @click="openSettings()">{{ t('wsug_choose') }}</v-btn></template>
      <template v-else>{{ t(nothing) }}</template>
    </div>
    <section v-for="part in parts" :key="part.key" :aria-label="part.title || undefined">
      <h3 v-if="part.title">{{ part.title }}</h3>
      <SuggestionCard v-for="s in part.items" :key="s.id" :s="s" grouped @go="emit('go', $event)" />
    </section>

    <button type="button" class="suggestions__past" :aria-expanded="!!store.closed" data-testid="suggestions-closed" @click="store.closed ? (store.closed = null) : store.loadClosed()">{{ t(store.closed ? 'wsug_past_hide' : 'wsug_past_show') }}</button>
    <section v-if="store.closed">
      <p v-if="!store.closed.length" class="suggestions__note">{{ t('wsug_none_closed') }}</p>
      <SuggestionCard v-for="s in store.closed" :key="s.id" :s="s" @go="emit('go', $event)" />
    </section>
    <p class="suggestions__note"><ProviderText :text="t('wsug_scope')" /></p>

    <SuggestionSettings v-if="store.reading" v-model="settings" :tenant-id="store.tenantId" :reading="store.reading" :wider="wider" @saved="store.saved" @go="emit('go', $event)" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useWorkSuggestionsStore } from '../../stores/workSuggestions'
import ProviderText from '../ProviderText.vue'
import SuggestionCard from './SuggestionCard.vue'
import SuggestionSettings from './SuggestionSettings.vue'
import { useProblemText } from './problems'
import { dayAndTime, partOf, type SuggestionPart } from './types'

const emit = defineEmits<{ go: [path: string] }>()
const { t, locale } = useI18n()
const store = useWorkSuggestionsStore()
const problemText = useProblemText()

const settings = ref(false)
/** The settings were opened to let the AI see the whole app. */
const wider = ref(false)
function openSettings(all = false) {
  wider.value = all
  settings.value = true
}
/** Set up when the AI read the chosen groups alone. */
const narrow = computed(() => !!store.reading?.saved && store.reading.on && !store.reading.app)

/** Set up and switched off: what is listed is from before. */
const off = computed(() => !!store.reading?.saved && !store.reading.on && store.list.length > 0)
/** Nothing is listed: because there is nothing, or because the AI has not looked for this person. */
const nothing = computed(() => {
  if (store.running) return 'wsug_none_yet'
  const mine = store.mine
  if (!mine) return 'wsug_none'
  if (!mine.on) return 'wsug_none_off'
  return mine.looked_at && (!mine.problem || mine.problem === 'behind') ? 'wsug_none' : 'wsug_none_unseen'
})

const managers = computed(() => store.reading?.lookers?.find(l => !l.name))
const seen = computed(() => managers.value?.pages ?? [])
const lastLook = computed(() => {
  const at = store.reading?.last_run_at
  if (!at) return t('wsug_never')
  const what = [seen.value.length ? t('wsug_n_pages', { n: seen.value.length }) : '', store.chosen.length ? t('wsug_n_groups', { n: store.chosen.length }) : ''].filter(Boolean)
  return [t('wsug_last', { when: dayAndTime(at, locale.value) }), what.join(', ')].filter(Boolean).join(' · ')
})
/** Whom it did not look for to the end, and the groups with a reason of their own. */
const troubled = computed(() => {
  const all = managers.value?.problem
  // That messages are left says the group itself.
  return [...(store.reading?.lookers ?? []).filter(l => l.problem && l.problem !== 'behind').map(l => ({ name: t('wsug_for', { name: l.name || t('wsug_managers') }), problem: l.problem })),
    ...store.chosen.filter(g => g.problem && (g.problem !== all || g.problem === 'behind'))]
})
const TITLES: Record<SuggestionPart, string> = { sure: '', unsure: 'wsug_part_unsure', same: 'wsug_part_same' }
const parts = computed(() => (Object.keys(TITLES) as SuggestionPart[])
  .map(key => ({ key, title: TITLES[key] && t(TITLES[key]), items: store.list.filter(s => partOf(s) === key) })).filter(part => part.items.length))
</script>

<style scoped>
.suggestions { display: flex; flex: 1; flex-direction: column; gap: 10px; min-height: 0; padding: 12px 14px 20px; overflow-y: auto; overscroll-behavior: contain; outline: none; font-size: 0.875rem; }
.suggestions > * { flex: none; }
.suggestions__bar { display: flex; align-items: center; gap: 2px; min-height: 36px; color: var(--cqa-muted); font-size: 0.8125rem; font-variant-numeric: tabular-nums; }
.suggestions__bar > span { margin-inline-end: auto; }
.suggestions__note { margin: 0 2px; padding: 0; list-style: none; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.suggestions__note.cqa-state, .suggestions__note .cqa-state { color: color-mix(in srgb, rgb(var(--tone)) 62%, rgb(var(--v-theme-on-surface))); }
.suggestions__wider { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 8px 12px; border: 1px dashed rgba(var(--v-theme-primary), 0.4); border-radius: 14px; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer; }
.suggestions__wider span { flex: 1; min-width: 0; }
.suggestions__wider:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
section { display: grid; gap: 8px; }
h3 { margin: 6px 2px 0; color: var(--cqa-muted); font-size: 0.8125rem; font-weight: 600; }
.cqa-empty { padding-block: 36px; }
.suggestions__past { align-self: flex-start; min-height: 36px; padding: 0 2px; border: 0; background: none; color: var(--chat-link, rgb(var(--v-theme-primary))); font: inherit; font-size: 0.8125rem; font-weight: 600; cursor: pointer; }
.suggestions__past:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 6px; }
@media (pointer: coarse) { .suggestions__bar .v-btn { width: 40px; height: 40px; } .suggestions__past { min-height: 44px; } }
</style>
