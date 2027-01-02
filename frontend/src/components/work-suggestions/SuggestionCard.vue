<!--
  One thing the AI suggests doing, as a line of the chat. Pressing it has the chat prepare it; what it
  rests on unfolds in place, and putting it aside leaves a way back for a moment.
-->
<template>
  <article ref="card" class="suggestion" :class="{ 'is-open': more, 'is-gone': gone }" data-testid="suggestion">
    <div v-if="gone" class="suggestion__gone">
      <span>{{ t(gone === 'done' ? s.shared ? 'wsug_said_done' : 'wsug_said_done_own' : 'wsug_said_away') }}</span>
      <button type="button" data-testid="suggestion-undo" @click="say('open')">{{ t('wsug_undo') }}</button>
    </div>
    <template v-else>
      <button type="button" class="suggestion__main cqa-glow" :disabled="!!busy" :aria-expanded="doable ? undefined : more" :title="doable ? t('wsug_do') : undefined" data-testid="suggestion-main" @pointermove="glow" @click="doable ? start() : more = !more">
        <v-progress-circular v-if="busy === 'start'" indeterminate size="18" width="2" color="primary" />
        <v-icon v-else size="18" :color="doable ? 'primary' : undefined" aria-hidden="true">{{ s.done || s.mark ? 'mdi-check' : doable ? 'mdi-creation-outline' : 'mdi-lightbulb-outline' }}</v-icon>
        <span class="suggestion__words">
          <strong>{{ s.title }}</strong>
          <small>
            <span v-if="s.sources?.length" :title="s.sources.join(', ')"><img v-if="logo" :src="logo" alt="" width="14" height="14" /><ProviderText :text="someOf(s.sources)" /></span>
            <span v-if="s.at" :class="{ 'cqa-state is-warning': s.past && !shut }">{{ t(s.past ? 'wsug_past' : 'wsug_at', { when: dayAndTime(s.at, locale) }) }}</span>
            <span v-if="shut">{{ outcome }}</span>
            <template v-else>
              <template v-if="!grouped">
                <span v-if="s.unsure">{{ t('wsug_unsure') }}</span>
                <span v-if="s.same_work">{{ t('wsug_same_short') }}</span>
              </template>
              <span v-if="s.taken_by">{{ s.taken_by_me ? t('wsug_taken_me') : t('wsug_taken', { name: s.taken_by }) }}</span>
            </template>
          </small>
        </span>
      </button>
      <button type="button" class="suggestion__side" :aria-label="t(more ? 'wsug_less' : 'wsug_why')" :title="t(more ? 'wsug_less' : 'wsug_why')" :aria-expanded="more" data-testid="suggestion-more" @click="more = !more"><v-icon size="18">mdi-chevron-down</v-icon></button>
      <button v-if="store.canEdit && !shut" type="button" class="suggestion__side" :disabled="!!busy" :aria-label="t('wsug_put_aside', { title: s.title })" :title="t('wsug_mark_not_needed')" data-testid="suggestion-away" @click="say('not_needed')"><v-icon size="17">mdi-close</v-icon></button>
      <p v-if="store.trouble.id === s.id" class="suggestion__trouble cqa-state is-error" role="alert">{{ t(store.trouble.key) }}</p>
      <div class="suggestion__fold"><SmoothFold :open="more">
        <div class="suggestion__more">
          <p v-if="s.todo !== s.title" class="suggestion__todo">{{ s.todo }}</p>
          <p v-if="s.reason">{{ s.reason }}</p>
          <p v-if="s.same_work">{{ s.same_work.title ? t('wsug_same', { work: s.same_work.title }) : t('wsug_same_hidden') }}</p>
          <ul :aria-label="t('wsug_because')">
            <li v-for="(e, at) in s.evidence" :key="e.message_id ?? at" data-testid="suggestion-evidence">
              <div class="suggestion__where">
                <component :is="canOpen(e) ? 'button' : 'span'" :type="canOpen(e) ? 'button' : undefined" @click="canOpen(e) && emit('go', pathOf(e))"><img v-if="e.channel_type && channelLogoUrl(e.channel_type)" :src="channelLogoUrl(e.channel_type)" alt="" width="14" height="14" /><ProviderText :text="(e.message_id ? e.group || e.channel : e.title) ?? ''" /><v-icon v-if="canOpen(e)" size="14" aria-hidden="true">mdi-arrow-top-right</v-icon></component>
                <span v-if="e.customer" class="cqa-pill is-quiet">{{ t('wsug_customer') }}</span>
              </div>
              <template v-if="e.message_id"><strong>{{ e.from }}</strong> <time v-if="e.at" :datetime="e.at">{{ dayAndTime(e.at, locale) }}</time><br />{{ e.text }}<template v-if="e.files?.length"> ({{ e.files.join(', ') }})</template></template>
              <template v-else>{{ e.saw }}</template>
            </li>
          </ul>
          <p v-if="store.canEdit && !doable && !shut">{{ t(s.tool ? 'wsug_no_right' : 'wsug_by_hand') }}</p>
          <footer v-if="store.canEdit">
            <v-btn v-if="shut" variant="tonal" size="small" :loading="busy === 'open'" data-testid="suggestion-open" @click="say('open')">{{ t('wsug_mark_open') }}</v-btn>
            <template v-else>
              <v-btn v-if="doable" color="primary" variant="flat" size="small" :disabled="!!busy" @click="start">{{ t('wsug_do') }}</v-btn>
              <v-btn variant="tonal" size="small" :loading="busy === 'done'" :disabled="!!busy" data-testid="suggestion-done" @click="say('done')">{{ t('wsug_mark_done') }}</v-btn>
              <v-btn variant="text" size="small" :loading="busy === 'wrong'" :disabled="!!busy" @click="say('wrong')">{{ t('wsug_mark_wrong') }}</v-btn>
            </template>
          </footer>
        </div>
      </SmoothFold></div>
    </template>
  </article>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import ProviderText from '../ProviderText.vue'
import SmoothFold from '../agent-sessions/SmoothFold.vue'
import { useAuthStore } from '../../stores/auth'
import { useWorkSuggestionsStore } from '../../stores/workSuggestions'
import { channelLogoUrl } from '../../utils/channel'
import { glow } from '../../utils/glow'
import { dayAndTime, someOf, type Suggestion, type SuggestionEvidence, type SuggestionMark } from './types'

const props = defineProps<{
  s: Suggestion
  /** It stands under a heading that says why it needs a closer look. */
  grouped?: boolean
}>()
const emit = defineEmits<{ go: [path: string] }>()
const { t, locale } = useI18n()
const store = useWorkSuggestionsStore()
const auth = useAuthStore()
const router = useRouter()

const more = ref(false)
const starting = ref(false)
const gone = computed(() => store.leaving[props.s.id])
const busy = computed(() => (starting.value ? 'start' : store.busy[props.s.id] ?? ''))
const shut = computed(() => props.s.done || !!props.s.mark)
const doable = computed(() => !shut.value && store.canDo(props.s))
/** Of the chat that is named first. */
const logo = computed(() => channelLogoUrl(props.s.evidence[0]?.message_id ? props.s.evidence[0].channel_type : ''))
const pathOf = (e: SuggestionEvidence) => `/${store.tenantId}/${e.page}`
/** The page of a tool can ask for more than the tool does. */
function canOpen(e: SuggestionEvidence): boolean {
  if (!e.page) return false
  const { perm, anyPerm } = router.resolve(pathOf(e)).meta as { perm?: string; anyPerm?: string[] }
  return (!perm || auth.canView(perm)) && (!anyPerm || anyPerm.some(auth.canView))
}
const outcome = computed(() => props.s.done
  ? props.s.done_by ? t('wsug_done_by', { name: props.s.done_by }) : t('wsug_done_in_group')
  : t(`wsug_mark_${props.s.mark}`))

// ---------- The keyboard stays where the press was ----------
const card = useTemplateRef<HTMLElement>('card')
const MAIN = '.suggestion__main, .suggestion__gone button'
async function say(word: SuggestionMark) {
  await store.mark(props.s, word)
  await nextTick()
  if (!document.activeElement || document.activeElement === document.body) card.value?.querySelector<HTMLElement>(MAIN)?.focus()
}
onBeforeUnmount(() => {
  const own = card.value
  if (!own?.contains(document.activeElement)) return
  const next = (own.nextElementSibling ?? own.previousElementSibling)?.querySelector<HTMLElement>(MAIN)
  ;(next ?? own.closest<HTMLElement>('[tabindex="-1"]'))?.focus({ preventScroll: true })
})

async function start() {
  starting.value = true
  await store.start(props.s, t('wsug_ask', { title: props.s.title }))
  starting.value = false
}
</script>

<style scoped>
button { padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
.suggestion { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; align-items: center; min-width: 0; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); text-align: start; transition: border-color 0.2s; }
.suggestion:hover, .suggestion.is-open { border-color: rgba(var(--v-theme-primary), 0.4); }
.suggestion__main { display: flex; align-items: flex-start; gap: 10px; min-width: 0; min-height: 52px; padding: 10px 4px 10px 12px; border-radius: 13px 0 0 13px; text-align: start; }
.suggestion__main > .v-icon, .suggestion__main > .v-progress-circular { flex: none; margin-top: 1px; }
.suggestion__words { display: grid; gap: 2px; min-width: 0; }
.suggestion__words strong { display: -webkit-box; overflow: hidden; font-size: 0.9063rem; font-weight: 600; line-height: 1.4; overflow-wrap: anywhere; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.is-open .suggestion__words strong { -webkit-line-clamp: none; }
small { display: flex; flex-wrap: wrap; gap: 0 6px; color: var(--cqa-muted); font-size: 0.7813rem; line-height: 1.5; }
small > span { display: inline-flex; align-items: center; gap: 4px; min-width: 0; overflow-wrap: anywhere; }
small > span + span::before { content: '·'; }
.suggestion__side { display: grid; place-items: center; width: 30px; height: 36px; border-radius: 10px; color: var(--cqa-muted); }
.suggestion__side:hover { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
.suggestion__side:last-of-type { margin-inline-end: 6px; }
.suggestion__side .mdi-chevron-down { transition: rotate 0.2s ease; }
.is-open .suggestion__side .mdi-chevron-down { rotate: 180deg; }
.suggestion__trouble { grid-column: 1 / -1; margin: 0; padding: 0 14px 10px 40px; color: color-mix(in srgb, rgb(var(--tone)) 80%, rgb(var(--v-theme-on-surface))); font-size: 0.8125rem; line-height: 1.5; }
.suggestion__fold { grid-column: 1 / -1; min-width: 0; }
.suggestion__more { display: grid; gap: 8px; padding: 2px 14px 12px; font-size: 0.8438rem; line-height: 1.5; }
.suggestion__more > * { min-width: 0; margin: 0; overflow-wrap: anywhere; }
.suggestion__more p { color: var(--cqa-muted); }
.suggestion__more .suggestion__todo { color: inherit; white-space: pre-line; }
ul { display: grid; gap: 6px; padding: 0; list-style: none; }
li { padding: 7px 10px; border-inline-start: 2px solid rgba(var(--v-theme-primary), 0.35); border-radius: 0 8px 8px 0; background: var(--cqa-tint); white-space: pre-line; overflow-wrap: anywhere; }
.suggestion__where { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 8px; margin-bottom: 2px; font-size: 0.8125rem; }
.suggestion__where > :first-child { display: inline-flex; align-items: center; gap: 5px; min-width: 0; color: var(--cqa-muted); font-weight: 600; text-align: start; }
.suggestion__where > button { color: var(--chat-link, rgb(var(--v-theme-primary))); }
.suggestion__where .cqa-pill { font-size: 0.75rem; }
li time { color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
footer { display: flex; flex-wrap: wrap; gap: 6px; }
footer .v-btn { letter-spacing: normal; }
.suggestion__gone { display: flex; grid-column: 1 / -1; align-items: center; justify-content: space-between; gap: 12px; min-height: 44px; padding: 6px 14px; color: var(--cqa-muted); font-size: 0.8438rem; }
.suggestion__gone button { flex: none; min-height: 32px; color: var(--chat-link, rgb(var(--v-theme-primary))); font-weight: 600; }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
@media (pointer: coarse) {
  .suggestion__side { width: 40px; height: 44px; }
  .suggestion__side:last-of-type { margin-inline-end: 2px; }
  footer .v-btn, .suggestion__gone button { height: 40px; }
  .suggestion__where > button { min-height: 40px; }
}
@media (prefers-reduced-motion: reduce) { .suggestion, .suggestion__side .mdi-chevron-down { transition: none; } }
</style>
