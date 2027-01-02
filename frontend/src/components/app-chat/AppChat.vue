<!--
  The in-app chat: a panel on the right that pushes the page aside, and the
  mascot that opens it, with the robot of the test chat above. The layout mounts it on every page of a company.
  An open artifact and the test chat stand in the same place, so they cover the chat until they close.
-->
<template>
  <template v-if="present">
    <v-navigation-drawer
      tag="aside"
      :model-value="shown"
      location="end"
      :permanent="docked"
      :temporary="!docked"
      :scrim="false"
      :width="panelWidth"
      :touchless="true"
      disable-route-watcher
      disable-resize-watcher
      class="app-chat border-s"
      :class="{ 'app-chat--resizing': resizing, 'app-chat--over': shown && !docked }"
      :aria-label="t('apc_name')"
      data-testid="app-chat"
      @update:model-value="() => { /* Opens and closes with the store alone, whatever the window does. */ }"
    >
      <div
        v-if="!phone"
        class="app-chat__edge"
        role="separator"
        aria-orientation="vertical"
        tabindex="0"
        :aria-label="t('apc_resize')"
        :aria-valuemin="CHAT_MIN_WIDTH"
        :aria-valuemax="widest"
        :aria-valuenow="panelWidth"
        @pointerdown="startResize"
        @keydown.left.prevent="setWidth(panelWidth + 24)"
        @keydown.right.prevent="setWidth(panelWidth - 24)"
      />
      <div class="app-chat__body" :style="phone ? keyboardRoom : undefined">
        <!-- On phones the resume button needs its own row above the chat controls. -->
        <div id="app-chat-guide" />
        <ChatPanel
          v-if="shown"
          :mascot="mascot"
          :person="person"
          :page="page"
          :tour-view="guide.chatPanel"
          :fresh="fresh && !guide.chatPanel"
          :focus-first="writing && !guide.chatPanel"
          :full="phone"
          @close="close"
          @go="go"
        />
      </div>
    </v-navigation-drawer>
    <TestLauncher v-if="!phone && robot" :low="shown" @open="test.openOn(route)" />
    <ChatLauncher
      v-if="!phone && !shown && !test.beside && guide.view !== 'home'"
      ref="launcher"
      :stacked="robot"
      :mascot="mascot"
      :person="person"
      :plain="chat.plain || guide.view === 'tour'"
      :unread="chat.alert"
      :news="guide.view === 'tour' ? undefined : chat.tidings[0]"
      :others="chat.tidings.length - 1"
      :working="chat.busy"
      :covered="chat.isOpen && (artifact.isOpen || test.visible)"
      :first-greeting="chat.firstGreeting"
      @open="open"
      @news="openNews"
      @hush="chat.hush"
    />
  </template>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useDisplay, useLayout } from 'vuetify'
import { useI18n } from 'vue-i18n'
import ChatLauncher from './ChatLauncher.vue'
import { useChatNews } from '../../composables/useChatNews'
import { usePanelResize } from '../../composables/usePanelResize'
import { usePhoneScreen } from '../../composables/usePhoneScreen'
import { CHAT_MIN_WIDTH, useAppChatStore } from '../../stores/appChat'
import { useArtifactPanelStore } from '../../stores/artifactPanel'
import { useAuthStore } from '../../stores/auth'
import { useGuideStore } from '../../stores/guide'
import { useTestChatStore } from '../../stores/testChat'
import TestLauncher from '../test-chat/TestLauncher.vue'
import { mascotOf } from '../../utils/avatar'

const ChatPanel = defineAsyncComponent(() => import('./ChatPanel.vue'))

const props = defineProps<{
  tenantId: string
  /** The side menu as this person sees it: it names the open page. */
  menu: { route: string; label: string }[]
}>()

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const guide = useGuideStore()
const artifact = useArtifactPanelStore()
const chat = useAppChatStore()
const test = useTestChatStore()
const { width: viewport, mdAndUp } = useDisplay()
const { mainRect } = useLayout()

const RAIL = 56
/** The least a page keeps beside the chat; with less, the chat lies over it. */
const PAGE_MIN = 720
const phone = computed(() => !mdAndUp.value)
const docked = computed(() => viewport.value >= RAIL + PAGE_MIN + CHAT_MIN_WIDTH)
const widest = computed(() => Math.max(CHAT_MIN_WIDTH, viewport.value - RAIL - (docked.value ? PAGE_MIN : 200)))
const panelWidth = computed(() => (phone.value ? viewport.value : Math.min(chat.width, widest.value)))
const setWidth = (px: number) => chat.setWidth(Math.min(px, widest.value))
const { resizing, startResize } = usePanelResize(setWidth)

const present = computed(() => !!props.tenantId && !!auth.user?.id && !!auth.tenantPerms.role)
// The guide normally makes room for the page. Only the chat walkthrough needs the panel.
const shown = computed(() => present.value && (guide.view === 'tour'
  ? !!guide.chatPanel
  : guide.view !== 'home' && chat.isOpen && !artifact.isOpen && !test.isOpen))
watch(() => shown.value && !guide.chatPanel, value => {
  chat.visible = value
  if (value) chat.unread = false
}, { immediate: true })
watch(() => guide.chatPanel, (panel, previous) => {
  if (panel && !previous && present.value) void chat.loadAbilities()
})

/** The robot of the test chat stands in the same corner, above the mascot. On a phone both are in the top bar. */
const robot = computed(() => test.modes.length > 0 && !test.visible && guide.view !== 'home' && !guide.chatPanel)

/** Opened just now by the person; a panel that was left open does not greet again. */
const fresh = ref(false)
/** The next panel takes the focus: the person asked for it here. */
const writing = ref(false)
watch(() => [present.value ? props.tenantId : '', present.value ? auth.user!.id : ''] as const, ([tenant, user]) => {
  fresh.value = writing.value = false
  chat.enter(tenant, user, !phone.value)
}, { immediate: true })

useChatNews(chat)

const mascot = computed(() => mascotOf(auth.user?.avatar))
/** Vietnamese names end with the given name. */
const person = computed(() => (auth.user?.name || '').trim().split(/\s+/).at(-1) ?? '')

const page = computed(() => {
  const base = `/${props.tenantId}`
  const item = props.menu.filter(({ route: to }) => route.path === to || (to !== base && route.path.startsWith(`${to}/`))).at(-1)
  const section = route.path.slice(base.length + 1).split('/')[0] ?? ''
  if (!item) return { title: '', section, text: '' }
  const title = t(item.label), within = (path: string) => path.slice(base.length) || '/'
  const long = `${title} (${within(route.fullPath)})`
  return { title, section, text: long.length <= 200 ? long : `${title} (${within(route.path)})`.slice(0, 200) }
})

// ---------- Opening and closing ----------
const launcher = useTemplateRef('launcher')

function open() {
  // The guide already handled the launcher click and opened a temporary panel.
  if (guide.chatPanel) return
  if (artifact.isOpen) artifact.close()
  test.close()
  fresh.value = !chat.isOpen
  writing.value = !phone.value
  chat.open()
  // A phone has no room to say what the dot is about: it opens on it.
  if (phone.value && !chat.busy && chat.tidings[0]) void chat.openNews(chat.tidings[0].id)
}
function openNews(chatId: string) {
  if (artifact.isOpen) artifact.close()
  test.close()
  writing.value = !phone.value
  chat.open()
  void chat.openNews(chatId)
}
// A link from elsewhere, such as the person's Telegram: /<company>?chat=suggestions
watch(() => present.value && route.query.chat === 'suggestions', asked => {
  if (!asked) return
  const { chat: _, ...query } = route.query
  void router.replace({ query })
  open()
  chat.view = 'suggestions'
}, { immediate: true })
async function close() {
  chat.close()
  await nextTick()
  if (launcher.value) launcher.value.focus()
  else document.querySelector<HTMLElement>('[data-testid=chat-open-bar]')?.focus() // the phone's button, in the top bar
}
function go(path: string) {
  void router.push(path)
  if (phone.value) chat.close()
}
function onKey(event: KeyboardEvent) {
  if (event.key.toLowerCase() !== 'j' || !(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey) return
  if (!present.value || guide.view === 'home' || guide.view === 'tour' || document.querySelector('.v-dialog.v-overlay--active')) return
  event.preventDefault()
  if (shown.value) void close()
  else open()
}

// ---------- Room for others ----------
// What floats in the corner (the launcher, the guide's button) keeps clear of the panel.
const side = computed(() => (shown.value && phone.value ? '100vw' : `${docked.value || !shown.value ? mainRect.value.right : panelWidth.value}px`))
watch(side, value => document.documentElement.style.setProperty('--cqa-side', value), { immediate: true })

/** Room at the end of a page that scrolls, so that the round buttons cover no last row for good. */
const FOOT = 128
/** What the robot adds above the mascot. */
const FOOT_ROBOT = 52
const main = () => document.querySelector<HTMLElement>('.v-main')
let foot = 0
function fitFoot() {
  const page = main()
  if (!page) return
  const room = phone.value ? 0 : shown.value ? (robot.value ? FOOT : 0) : FOOT + (robot.value ? FOOT_ROBOT : 0)
  const wanted = page.offsetHeight - foot > window.innerHeight + 4 ? room : 0
  if (wanted === foot) return
  foot = wanted
  page.style.setProperty('--cqa-foot', `${foot}px`)
}
const pageSize = new ResizeObserver(fitFoot)
watch([shown, phone, robot], () => { void nextTick(fitFoot) })

// ---------- On a phone the chat is a screen of its own ----------
const { keyboardRoom } = usePhoneScreen(computed(() => shown.value && phone.value), () => {
  if (guide.chatPanel) guide.close()
  else chat.close()
}, () => { if (chat.visible) chat.close() })

onMounted(() => {
  if (main()) pageSize.observe(main()!)
  window.addEventListener('keydown', onKey)
})
onBeforeUnmount(() => {
  pageSize.disconnect()
  main()?.style.removeProperty('--cqa-foot')
  window.removeEventListener('keydown', onKey)
  document.documentElement.style.removeProperty('--cqa-side')
  chat.visible = false
  chat.enter('', '', false)
})
defineExpose({ open })
</script>

<style scoped>
.app-chat { overflow: visible; }
.app-chat--resizing { transition: none !important; user-select: none; }
.app-chat--over { box-shadow: -18px 0 48px -24px rgba(15, 23, 42, 0.45); }
.app-chat :deep(.v-navigation-drawer__content) { display: flex; flex-direction: column; overflow: hidden; }
.app-chat__body { display: flex; flex: 1; flex-direction: column; min-height: 0; }
.app-chat__edge { position: absolute; top: 0; bottom: 0; left: -4px; z-index: 2; width: 8px; cursor: col-resize; touch-action: none; }
.app-chat__edge:hover, .app-chat__edge:focus-visible, .app-chat--resizing .app-chat__edge { outline: none; background: rgba(var(--v-theme-primary), 0.25); }
@media print { .app-chat { display: none !important; } }
</style>
