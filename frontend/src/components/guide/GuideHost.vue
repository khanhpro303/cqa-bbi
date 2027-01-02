<!--
  Runs the guide for new users: which steps this person gets, which page each
  one is on, and what is on screen. Loaded only once the guide opens.
-->
<template>
  <GuideHome
    v-if="guide.view === 'home'"
    :main="[chatChapter, ...plan.main.map(describe)]"
    :more="plan.more.map(describe)"
    :steps="stepCount(mainStops)"
    :first-time="firstTime"
    :name="auth.user?.name || ''"
    @start="start"
    @close="leave"
  />
  <Teleport v-else :to="dockResume ? '#app-chat-guide' : 'body'">
    <div :class="themeClasses">
      <GuideSpotlight
        v-if="guide.view === 'tour' && step"
        :target="step.target"
        :fallback="step.fallback"
        :ready="ready"
        :phone="phone"
        @lit="loading = false"
        @touch="tryStep"
      >
        <GuideWindow
          :stops="stops"
          :active="stopIndex"
          :title="t(`guide_${step.key}_title`)"
          :text="text"
          :number="number"
          :total="stepCount(stops)"
          :loading="loading"
          @next="next"
          @back="back"
          @jump="index => goTo(index, 0)"
          @contents="guide.open()"
          @minimize="pause"
          @close="guide.close()"
        />
      </GuideSpotlight>
      <div v-else-if="guide.view === 'paused'" class="guide-pill" :class="{ 'guide-pill--docked': dockResume }" data-testid="guide-pill">
        <button type="button" class="guide-pill__resume" data-testid="guide-resume" @click="goTo(stopIndex, stepIndex)">
          <v-icon size="20" aria-hidden="true">mdi-compass-outline</v-icon>
          {{ t('guide_resume') }}
          <span>{{ number }}/{{ stepCount(stops) }}</span>
        </button>
        <button type="button" class="guide-pill__close" :aria-label="t('guide_close')" @click="guide.close()"><v-icon size="18">mdi-close</v-icon></button>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDisplay, useTheme } from 'vuetify'
import GuideHome, { type GuideHomeChapter } from './GuideHome.vue'
import GuideSpotlight from './GuideSpotlight.vue'
import GuideWindow, { type GuideStop } from './GuideWindow.vue'
import { CHAT_STEPS, GUIDE_ASSISTANT, GUIDE_END, GUIDE_START, guideAccess, planGuide, type GuideChapter, type GuideStep } from './chapters'
import { useAuthStore } from '../../stores/auth'
import { suggestionsFor } from '../app-chat/suggestions'
import { chatToolLabel } from '../app-chat/words'
import { useAppChatStore } from '../../stores/appChat'
import { useGuideStore } from '../../stores/guide'
import { readJsonStorage, writeJsonStorage } from '../../utils/storage'

const props = defineProps<{
  /** The side menu as this person sees it: the guide never leads anywhere else. */
  menu: { route: string; icon: string; label: string }[]
  /** Address of the open company, without a trailing slash. */
  base: string
}>()
const emit = defineEmits<{
  /** Closed for the first time without starting it. */
  later: []
}>()

type Stop = GuideStop & { page: string; steps: GuideStep[] }

const { t, te } = useI18n()
const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const guide = useGuideStore()
const chat = useAppChatStore()
const { mdAndUp } = useDisplay()
const { themeClasses } = useTheme()
const phone = computed(() => !mdAndUp.value)
const dockResume = computed(() => guide.view === 'paused' && phone.value && chat.visible)

// Read once: answering the guide for the first time must not reword its window.
const firstTime = ref(auth.user?.guide_seen === false)

const menuByPage = computed(() => new Map(props.menu.map(item => [item.route.slice(props.base.length + 1), item])))
const access = computed(() => guideAccess(auth.tenantPerms))
const plan = computed(() => planGuide([...menuByPage.value.keys()], access.value))

// Ticks are a convenience of this browser; the server only knows "seen".
const doneKey = `cqa_guide_done:${auth.user?.id ?? ''}`
const saved = readJsonStorage<unknown>(doneKey)
const done = ref<string[]>(Array.isArray(saved) ? saved.filter(page => typeof page === 'string') : [])

function describe(chapter: GuideChapter): GuideHomeChapter {
  const item = menuByPage.value.get(chapter.page)!
  return {
    page: chapter.page,
    title: t(item.label),
    icon: item.icon,
    about: t(`guide_about_${chapter.page.replaceAll('-', '_')}`),
    preview: chapter.preview,
    done: done.value.includes(chapter.page),
  }
}

function toStop(chapter: GuideChapter): Stop {
  const { title, icon, done: seen } = describe(chapter)
  return { key: chapter.page, page: chapter.page, title, icon, done: seen, steps: chapter.steps }
}

// The assistant is available across pages, including for members with no menu chapters.
const chatChapter = computed<GuideHomeChapter>(() => ({
  page: 'app-chat', title: t('guide_chat_title'), about: t('guide_chat_about'),
  icon: 'mdi-message-star-outline', preview: 'chat', done: done.value.includes('app-chat'),
}))
const mainStops = computed<Stop[]>(() => [
  { key: 'start', page: '', title: t('guide_stop_start'), icon: 'mdi-menu', done: false, steps: [GUIDE_START] },
  ...plan.value.main.map(toStop),
  // Said from whatever page the tour ended on.
  { key: 'assistant', page: '*', title: t('guide_stop_assistant'), icon: 'mdi-message-star-outline', done: false, steps: [GUIDE_ASSISTANT] },
  { key: 'end', page: '*', title: t('guide_stop_end'), icon: 'mdi-replay', done: false, steps: [GUIDE_END] },
])
/** A chapter outside the main tour is shown by itself. */
const single = ref('')
const stops = computed<Stop[]>(() => {
  if (single.value === chatChapter.value.page) {
    const { page: key, title, icon, done } = chatChapter.value
    const steps = CHAT_STEPS.filter(({ whenChat }) => !whenChat || (!!chat.abilities && whenChat(chat.abilities, access.value)))
    return [{ key, title, icon, done, page: '*', steps }]
  }
  const chapter = plan.value.more.find(({ page }) => page === single.value)
  return chapter ? [toStop(chapter)] : mainStops.value
})

const stopIndex = ref(0)
const stepIndex = ref(0)
const stop = computed(() => stops.value[stopIndex.value])
const step = computed(() => stop.value?.steps[stepIndex.value])
const stepCount = (list: Stop[]) => list.reduce((sum, { steps }) => sum + steps.length, 0)
const number = computed(() => stepCount(stops.value.slice(0, stopIndex.value)) + stepIndex.value + 1)
const text = computed(() => {
  if (step.value?.key === 'chat_page') {
    if (chat.editing) return t('guide_chat_editing')
    if (!props.menu.some(({ route: path }) => route.path === path || (path !== props.base && route.path.startsWith(`${path}/`)))) {
      return t('guide_chat_no_page')
    }
  }
  if (step.value?.key === 'chat_ask' || step.value?.key === 'chat_actions') {
    const access = chat.abilities
    if (!access) return t('guide_chat_access_unknown', { abilities: t('apc_abilities') })
    if (!access.ready) return t('guide_chat_unavailable')
    if (step.value.key === 'chat_ask') {
      if (chat.editing) return t('guide_chat_editing')
      const section = route.path.slice(props.base.length + 1).split('/')[0] ?? ''
      const [idea] = suggestionsFor({ ...access, tools: access.tools.filter(tool => !tool.writes) }, section)
      return t('guide_chat_ask_text', { example: t(idea ?? 'guide_chat_example') })
    }
    const action = access.tools.find(tool => tool.writes)
    if (!action) return t(access.tools.length ? 'guide_chat_read_only' : 'guide_chat_no_tools')
    return t('guide_chat_actions_text', { action: chatToolLabel(action.name, { t, te }) })
  }
  if (step.value?.key === 'chat_history') return t('guide_chat_history_text', { abilities: t('apc_abilities') })
  if (step.value?.key === 'chat_telegram') return t('guide_chat_telegram_text', { telegram: t('apc_tg') })
  if (step.value?.key === 'chat_suggestions' && !auth.canEdit('work_suggestions')) return t('guide_chat_suggestions_read')
  if (step.value?.key === 'chat_brain') return t('guide_chat_brain_text', { save: t('apc_do_second_brain_draft') })
  const key = `guide_${step.value?.key}_text`
  return t(phone.value && te(`${key}_phone`) ? `${key}_phone` : key)
})

const pagePath = computed(() => stop.value?.page ? `${props.base}/${stop.value.page}` : props.base)
/** The address is the one this step is about, down to the tab. */
const isThere = computed(() => stop.value?.page === '*' || (route.path === pagePath.value
  && Object.entries(step.value?.query ?? {}).every(([key, value]) => route.query[key] === value)))

/** The page of the step is open. */
const ready = ref(false)
/** Still waiting for the page or the element of the step. */
const loading = ref(false)
let latest = 0

async function goTo(nextStop: number, nextStep: number) {
  const run = ++latest
  const returning = guide.view !== 'tour'
  stopIndex.value = nextStop
  stepIndex.value = nextStep
  ready.value = false
  loading.value = true
  guide.chatPanel = step.value!.chatPanel ?? null
  guide.view = 'tour'
  const { query } = step.value!
  // Pages do not write a clicked tab into the address: ask for the tab again.
  const askAgain = returning && isThere.value && !!query
  if (askAgain) await router.replace({ path: pagePath.value })
  if (!isThere.value) await router[askAgain ? 'replace' : 'push']({ path: pagePath.value, query })
  // The page draws its tab after the address changes.
  await nextTick()
  if (run === latest) ready.value = true
}

function start(page?: string) {
  void auth.markGuideSeen()
  single.value = page && (page === chatChapter.value.page || plan.value.more.some(chapter => chapter.page === page)) ? page : ''
  // Some steps of the chat depend on them: know how many there are from the first one.
  if (page === chatChapter.value.page && !chat.abilities) void chat.loadAbilities()
  void goTo(page ? Math.max(0, stops.value.findIndex(item => item.key === page)) : 0, 0)
}

function next() {
  const current = stop.value!
  if (stepIndex.value + 1 < current.steps.length) return void goTo(stopIndex.value, stepIndex.value + 1)
  if ((menuByPage.value.has(current.key) || current.key === chatChapter.value.page) && !done.value.includes(current.key)) {
    done.value = [...done.value, current.key]
    writeJsonStorage(doneKey, done.value)
  }
  if (stopIndex.value + 1 < stops.value.length) return void goTo(stopIndex.value + 1, 0)
  guide.close()
}

function back() {
  if (stepIndex.value) return void goTo(stopIndex.value, stepIndex.value - 1)
  if (stopIndex.value) void goTo(stopIndex.value - 1, stops.value[stopIndex.value - 1]!.steps.length - 1)
}

function tryStep() {
  // Clicking the mascot itself is also a way to start the next step.
  if (step.value?.key === 'chat_open') next()
  else pause()
}

function pause() {
  latest++
  if (guide.chatPanel) {
    // Hand the actual panel to the user before the clicked control handles the event.
    if (!chat.isOpen) chat.open()
    chat.view = guide.chatPanel
    guide.chatPanel = null
  }
  guide.view = 'paused'
}

function leave() {
  if (firstTime.value && auth.user?.guide_seen === false) emit('later')
  void auth.markGuideSeen()
  guide.close()
}

// The person went somewhere on their own (the browser's Back button): step aside.
watch(isThere, there => { if (!there && ready.value && guide.view === 'tour') pause() })
// Permissions changed under the tour and took this step away.
watch(step, current => { if (!current && guide.view !== 'home') guide.open() })
onMounted(() => { if (guide.view !== 'home') guide.open() })
</script>

<style scoped>
.guide-pill {
  position: fixed;
  /* Clear of the chat, when it is open (AppChat.vue), and of the lane of the Messages page. */
  right: calc(var(--cqa-side, 0px) + var(--cqa-lane, 0px) + 20px);
  bottom: calc(20px + env(safe-area-inset-bottom));
  /* Above the page, below the dialogs the person opens while trying things. */
  z-index: 1900;
  display: flex;
  align-items: center;
  overflow: hidden;
  border-radius: 24px;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.2), 0 14px 32px -10px rgba(15, 23, 42, 0.5);
  font-family: var(--cqa-font);
  animation: guide-pill-in 380ms cubic-bezier(0.22, 1, 0.36, 1);
}
.guide-pill--docked {
  position: static;
  width: fit-content;
  max-width: calc(100% - 16px);
  margin: 6px auto;
  box-shadow: none;
}
@keyframes guide-pill-in { from { opacity: 0; transform: translateY(16px) scale(0.94); } }
.guide-pill button { height: 46px; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
.guide-pill button:hover { background: rgba(255, 255, 255, 0.14); }
.guide-pill button:focus-visible { outline: 2px solid currentColor; outline-offset: -4px; border-radius: 24px; }
.guide-pill__resume { display: flex; align-items: center; gap: 8px; padding: 0 10px 0 16px; font-size: 0.9063rem !important; font-weight: 600 !important; }
.guide-pill__resume span { opacity: 0.8; font-weight: 400; font-variant-numeric: tabular-nums; }
.guide-pill__close { width: 42px; }

@media (prefers-reduced-motion: reduce) { .guide-pill { animation: none; } }
</style>
