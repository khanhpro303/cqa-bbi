import { computed, ref, watch } from 'vue'
import { defineStore } from 'pinia'
import api from '../api'
import type { Suggestion, SuggestionMark, SuggestionMine, SuggestionReading } from '../components/work-suggestions/types'
import { useAppChatStore } from './appChat'
import { useAuthStore } from './auth'

/** How old the list may be when the chat is opened again. */
const FRESH = 5 * 60_000
/** A run ends by itself after 25 minutes. */
const RUN_MAX = 26 * 60_000
/** How often a run is looked after: at first, and once it takes longer. */
const SOON = 5000
const LATER = 20_000
/** How many the empty chat shows. */
const FIRST = 3
/** What a suggestion names a button of a page by. */
const BUTTON = 'app_do:'
/** How long a suggestion that was put aside can be taken back where it stood. */
export const UNDO_FOR = 6000

/**
 * "Đề xuất hôm nay": what the AI found worth doing when it looked through the app. It
 * lives inside the in-app chat and has no page: the empty chat shows the first
 * ones, a view of the panel all of them.
 */
export const useWorkSuggestionsStore = defineStore('workSuggestions', () => {
  const auth = useAuthStore()
  const chat = useAppChatStore()

  const tenantId = ref('')
  const list = ref<Suggestion[]>([])
  /** What was done or put aside; null until it is asked for. */
  const closed = ref<Suggestion[] | null>(null)
  /** Only owners and admins get it. */
  const reading = ref<SuggestionReading | null>(null)
  const mine = ref<SuggestionMine | null>(null)
  const loading = ref(false)
  const failed = ref(false)
  /** Marked just now and still in its place, to be taken back. */
  const leaving = ref<Record<string, SuggestionMark>>({})
  /** What is being saved, by suggestion. */
  const busy = ref<Record<string, string>>({})
  /** Keys of the app's words, '' when all went well: of the list, and of one suggestion. */
  const problem = ref('')
  const trouble = ref({ id: '', key: '' })
  /** What a screen reader says of the last press. */
  const said = ref('')
  /** Rises when the chat starts on one. */
  const started = ref(0)
  const loadedAt = ref(0)
  /** The news of them that were told of last, and that the list was read after. */
  let heard = ''
  const readSince = ref('')

  // What a suggestion rests on is left to the server: it gives nobody one they may not read.
  const may = computed(() => auth.canView('work_suggestions'))
  const canEdit = computed(() => auth.canEdit('work_suggestions'))
  const open = computed(() => list.value.filter(s => !leaving.value[s.id]))
  const chosen = computed(() => reading.value?.groups.filter(g => g.chosen) ?? [])
  /** What may be done already is for the full list. */
  const first = computed(() => list.value.filter(s => !s.same_work).slice(0, FIRST))
  /** Nobody knows yet whether there are some. */
  const waiting = computed(() => may.value && !loadedAt.value && !failed.value)
  /** There is something for the AI to look at. */
  const hasSight = computed(() => !!reading.value?.app || chosen.value.length > 0)
  const isSetUp = computed(() => !!reading.value?.on && hasSight.value)
  const base = () => `/tenants/${encodeURIComponent(tenantId.value)}`

  /** The chat has the tool, or the button of the page, for this person: it says so itself, by their rights of now. */
  const canDo = (s: Suggestion) => {
    const able = chat.abilities
    if (!canEdit.value || !s.tool || !able?.ready) return false
    return s.tool.startsWith(BUTTON) ? !!able.actions?.some(action => BUTTON + action.name === s.tool) : able.tools.some(tool => tool.name === s.tool)
  }

  function enter(tenant: string) {
    if (tenant !== tenantId.value) {
      clearTimeout(timer)
      pending.value = loadedAt.value = 0
      heard = said.value = readSince.value = ''
      trouble.value = { id: '', key: '' }
      tenantId.value = tenant
      list.value = []
      closed.value = reading.value = mine.value = null
      leaving.value = busy.value = {}
      failed.value = loading.value = false
      problem.value = ''
    }
    if (tenant && may.value && Date.now() - loadedAt.value > FRESH) void load()
  }
  /** New ones were told of at this time. */
  function hear(at: string) {
    if (!at || at === heard) return
    heard = at
    void load()
  }

  let asked = 0
  async function load() {
    if (!tenantId.value || !may.value) return
    const call = ++asked, tenant = tenantId.value, told = heard
    loading.value = true
    try {
      const { data } = await api.get<{ suggestions?: Suggestion[] | null; reading?: SuggestionReading | null; mine?: SuggestionMine | null }>(`${base()}/work-suggestions`, { params: { state: 'open' } })
      if (call !== asked || tenant !== tenantId.value) return
      // One that can still be taken back keeps its place.
      const fresh = data.suggestions ?? []
      list.value = [...fresh, ...list.value.filter(s => leaving.value[s.id] && !fresh.some(f => f.id === s.id))]
      reading.value = data.reading ?? null
      mine.value = data.mine ?? null
      loadedAt.value = Date.now()
      readSince.value = told
      failed.value = false
      if (pending.value && ((reading.value?.last_run_at ?? '') !== lastRun || Date.now() > pending.value)) pending.value = 0
      if (running.value) follow()
      if (closed.value) void loadClosed()
    } catch {
      if (call === asked) failed.value = true
    } finally {
      if (call === asked) loading.value = false
    }
  }
  async function loadClosed() {
    const tenant = tenantId.value
    try {
      const { data } = await api.get<{ suggestions?: Suggestion[] | null }>(`${base()}/work-suggestions`, { params: { state: 'closed' } })
      if (tenant === tenantId.value) closed.value = data.suggestions ?? []
    } catch { problem.value = 'wsug_load_failed' }
  }

  async function mark(s: Suggestion, word: SuggestionMark): Promise<void> {
    const tenant = tenantId.value
    trouble.value = { id: '', key: '' }
    busy.value = { ...busy.value, [s.id]: word }
    try {
      const say = async () => !!(await api.post<{ suggestion?: { done?: boolean } }>(`${base()}/work-suggestions/${encodeURIComponent(s.id)}/mark`, { mark: word })).data?.suggestion?.done
      let done = await say()
      // Opening one that somebody closed, the first word only takes back one's own.
      if (word === 'open' && done && s.done) done = await say()
      if (tenant !== tenantId.value) return
      const { [s.id]: _, ...others } = leaving.value
      leaving.value = word === 'open' ? others : { ...others, [s.id]: word }
      said.value = word === 'open' ? done ? 'wsug_said_closed' : 'wsug_said_open' : word === 'done' ? s.shared ? 'wsug_said_done' : 'wsug_said_done_own' : 'wsug_said_away'
      if (word === 'open') void load()
      else setTimeout(() => leave(s.id, word), UNDO_FOR)
    } catch {
      if (tenant === tenantId.value) { trouble.value = { id: s.id, key: 'wsug_mark_failed' }; void load() }
    } finally {
      const { [s.id]: _, ...others } = busy.value
      busy.value = others
    }
  }
  function leave(id: string, word: SuggestionMark) {
    if (leaving.value[id] !== word) return // taken back
    list.value = list.value.filter(s => s.id !== id)
    const { [id]: _, ...others } = leaving.value
    leaving.value = others
    if (closed.value) void loadClosed()
  }

  /** Has the chat prepare it in a new conversation: the card there waits for the person. */
  async function start(s: Suggestion, words: string) {
    trouble.value = { id: '', key: '' }
    if (chat.busy) { trouble.value = { id: s.id, key: 'wsug_chat_busy' }; return }
    if (await chat.startSuggestion(s.id, words)) started.value++
    void load() // not sent, it may be done or gone by now
  }
  watch(() => chat.busy, now => { if (!now && trouble.value.key === 'wsug_chat_busy') trouble.value = { id: '', key: '' } })

  // ---------- Looking now ----------
  /** Until when a run started here is believed to go on. */
  const pending = ref(0)
  const running = computed(() => pending.value > 0 || reading.value?.last_run_status === 'running')
  /** The end of the last run before it. */
  let lastRun = ''
  let timer: ReturnType<typeof setTimeout> | undefined, since = 0
  async function readNow() {
    lastRun = reading.value?.last_run_at ?? ''
    problem.value = ''
    try {
      await api.post(`${base()}/work-suggestion-settings/run`)
    } catch {
      problem.value = 'wsug_run_failed'
      return
    }
    pending.value = Date.now() + RUN_MAX
    since = 0
    follow()
  }
  /** Looks again while a run goes on, whoever started it, and somebody looks at it. */
  function follow() {
    clearTimeout(timer)
    since ||= Date.now()
    timer = setTimeout(async () => {
      if (chat.visible && !document.hidden) await load()
      if (running.value) follow()
      else since = 0
    }, Date.now() - since < 60_000 ? SOON : LATER)
  }
  function saved(now: SuggestionReading) {
    const first = !hasSight.value || !reading.value?.saved || now.app && !reading.value.app
    reading.value = now
    if (first && isSetUp.value && now.agents_on) void readNow() // the first ones need not wait for tomorrow
    else void load()
  }

  return { tenantId, list, closed, reading, mine, loading, failed, leaving, busy, problem, trouble, said, started, readSince, may, canEdit, open, first, waiting, chosen, hasSight, isSetUp, running, canDo, enter, hear, load, loadClosed, mark, start, readNow, saved }
})
