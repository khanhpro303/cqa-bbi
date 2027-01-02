<!-- Everything the AI suggests, as a view of the chat panel: no page of its own. Owners and admins set it up here too. -->
<template>
  <div class="suggestions" tabindex="-1" data-testid="suggestions-view">
    <div v-if="store.reading" class="suggestions__bar">
      <span v-if="store.running" class="cqa-pill is-info is-live" role="status">{{ t('wsug_running') }}</span>
      <span v-else>{{ store.reading.last_run_at ? t('wsug_last', { when: dayAndTime(store.reading.last_run_at, locale) }) : t('wsug_never') }}</span>
      <v-btn v-if="store.chosen.length" icon variant="text" size="small" :disabled="store.running || !store.reading.agents_on" :aria-label="t('wsug_run')" :title="t('wsug_run')" data-testid="suggestions-run" @click="store.readNow()"><v-icon size="20">mdi-refresh</v-icon></v-btn>
      <v-btn icon variant="text" size="small" :aria-label="t('wsug_settings')" :title="t('wsug_settings')" data-testid="suggestions-settings" @click="settings = true"><v-icon size="20">mdi-cog-outline</v-icon></v-btn>
    </div>

    <p v-if="store.reading && !store.reading.agents_on" class="suggestions__note cqa-state is-warning">{{ t('wsug_agents_off') }}</p>
    <ul v-else-if="troubled.length && !store.running" class="suggestions__note" data-testid="suggestions-trouble">
      <li v-for="group in troubled" :key="group.id" class="cqa-state is-warning"><strong>{{ group.name }}</strong>: {{ problemText(group.problem) }}</li>
    </ul>
    <p v-if="store.problem" class="suggestions__note cqa-state is-error" role="alert">{{ t(store.problem) }}</p>

    <div v-if="store.loading && !store.list.length" class="cqa-empty" role="status"><v-progress-circular indeterminate size="24" width="3" color="primary" :aria-label="t('loading')" /></div>
    <div v-else-if="store.failed && !store.list.length" class="cqa-empty" role="alert">{{ t('wsug_load_failed') }}<v-btn variant="tonal" size="small" @click="store.load()">{{ t('retry') }}</v-btn></div>
    <div v-else-if="!store.list.length && (!store.reading || store.reading.agents_on || !store.isSetUp)" class="cqa-empty" data-testid="suggestions-empty">
      <template v-if="store.reading && !store.isSetUp">{{ t('wsug_off') }}<v-btn color="primary" variant="flat" size="small" @click="settings = true">{{ t('wsug_choose') }}</v-btn></template>
      <template v-else>{{ t(store.running ? 'wsug_none_yet' : 'wsug_none') }}</template>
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

    <SuggestionSettings v-if="store.reading" v-model="settings" :tenant-id="store.tenantId" :reading="store.reading" @saved="store.saved" />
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
const troubled = computed(() => store.chosen.filter(g => g.problem))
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
section { display: grid; gap: 8px; }
h3 { margin: 6px 2px 0; color: var(--cqa-muted); font-size: 0.8125rem; font-weight: 600; }
.cqa-empty { padding-block: 36px; }
.suggestions__past { align-self: flex-start; min-height: 36px; padding: 0 2px; border: 0; background: none; color: var(--chat-link, rgb(var(--v-theme-primary))); font: inherit; font-size: 0.8125rem; font-weight: 600; cursor: pointer; }
.suggestions__past:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 6px; }
@media (pointer: coarse) { .suggestions__bar .v-btn { width: 40px; height: 40px; } .suggestions__past { min-height: 44px; } }
</style>
