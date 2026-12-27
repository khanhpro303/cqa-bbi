<!--
  The one place to try the bots: a panel on the right, like the in-app chat, that any
  page opens (stores/testChat). It stays as it is while the person moves between pages.
  An open file and the guide stand in the same place, so they cover it for a while.
-->
<template>
  <v-navigation-drawer
    v-if="opened"
    tag="aside"
    :model-value="shown"
    location="end"
    :permanent="mdAndUp"
    :temporary="!mdAndUp"
    :scrim="false"
    :width="panelWidth"
    :touchless="true"
    disable-route-watcher
    disable-resize-watcher
    class="test-chat border-s"
    :aria-label="t('tc_name')"
    data-testid="test-chat"
    @update:model-value="() => { /* Opens and closes with the store alone. */ }"
  >
    <div class="test-chat__body" :style="mdAndUp ? undefined : keyboardRoom" :inert="!shown" @keydown.esc="onEscape">
      <header class="test-head">
        <span class="test-head__icon" aria-hidden="true"><v-icon size="20">mdi-message-flash-outline</v-icon></span>
        <div class="test-head__title">
          <h2 ref="title" tabindex="-1">{{ t('tc_name') }}</h2>
          <small>{{ t('tc_safe') }}</small>
        </div>
        <div class="skin-switch" role="group" :aria-label="t('tc_skin')" :title="t('tc_skin_hint')">
          <button v-for="name in SKINS" :key="name" type="button" :aria-pressed="test.skin === name" :class="`is-${name}`" :data-testid="`tc-skin-${name}`" @click="test.setSkin(name)"><ChannelAvatar :channel-type="PROVIDERS[name]" size="18" aria-hidden="true" />{{ name === 'zalo' ? 'Zalo' : 'Messenger' }}</button>
        </div>
        <v-btn icon variant="text" size="small" :aria-label="t('tc_close')" :title="t('tc_close')" data-testid="tc-close" @click="close"><v-icon size="20">{{ mdAndUp ? 'mdi-chevron-double-right' : 'mdi-close' }}</v-icon></v-btn>
      </header>

      <div v-if="test.modes.length > 1" class="test-modes" role="group" :aria-label="t('tc_mode')">
        <button v-for="mode in test.modes" :key="mode" type="button" :aria-pressed="test.mode === mode" :data-testid="`tc-mode-${mode}`" @click="test.wanted = mode">
          <v-icon size="17" aria-hidden="true">{{ ICONS[mode] }}</v-icon>{{ t(`tc_mode_${mode}`) }}
        </button>
      </div>

      <!-- Another tab keeps its chat: coming back finds it as it was. -->
      <KeepAlive>
        <component :is="PANES[test.mode]" v-if="test.mode" :key="`${tenantId}-${test.mode}`" :tenant-id="tenantId" :skin="test.skin" v-bind="test.mode === 'sales' ? { roomy } : {}" />
      </KeepAlive>
    </div>
  </v-navigation-drawer>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDisplay, useLayout } from 'vuetify'
import { usePhoneScreen } from '../../composables/usePhoneScreen'
import { useArtifactPanelStore } from '../../stores/artifactPanel'
import { useGuideStore } from '../../stores/guide'
import { useTestChatStore, type TestSkin } from '../../stores/testChat'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import KnowledgeTest from './KnowledgeTest.vue'
import SalesTest from './SalesTest.vue'
import TeamTest from './TeamTest.vue'

defineProps<{ tenantId: string }>()

const PANES = { sales: SalesTest, knowledge: KnowledgeTest, team: TeamTest }
const ICONS = { sales: 'mdi-flag-checkered', knowledge: 'mdi-book-open-variant', team: 'mdi-account-group-outline' }
const SKINS: TestSkin[] = ['zalo', 'messenger']
const PROVIDERS = { zalo: 'zalo_oa', messenger: 'facebook' }

const { t } = useI18n()
const test = useTestChatStore()
const artifact = useArtifactPanelStore()
const guide = useGuideStore()
const { mdAndUp, width: viewport } = useDisplay()
const { mainRect } = useLayout()

const shown = computed(() => test.isOpen && !!test.mode && !artifact.isOpen && guide.view !== 'home' && guide.view !== 'tour')
/** Nothing is drawn or asked for before the first time. */
const opened = ref(false)
watch(shown, value => {
  test.visible = value
  if (value) opened.value = true
}, { immediate: true })

// The rail of the side menu, the least room a page keeps, and what the second chat takes.
const RAIL = 56
const PAGE_MIN = 360
const SECOND = 372 + 16 + 24
const panelWidth = computed(() => (mdAndUp.value ? Math.min(460, viewport.value - RAIL - PAGE_MIN) : viewport.value))
const roomy = computed(() => mdAndUp.value && viewport.value - panelWidth.value - mainRect.value.left >= SECOND)

// ---------- Opening and closing ----------
const title = useTemplateRef('title')
let from: Element | null = null
watch(() => test.asked, async () => {
  if (artifact.isOpen) artifact.close()
  if (!title.value?.closest('.test-chat')?.contains(document.activeElement)) from = document.activeElement
  await nextTick()
  title.value?.focus({ preventScroll: true })
})
async function close() {
  test.close()
  await nextTick()
  // Opened from the side menu of a phone, which has closed since: back to the button of that menu.
  const there = from instanceof HTMLElement && from.isConnected && from.getBoundingClientRect().right >= 0
  const back = there ? from as HTMLElement : document.querySelector<HTMLElement>('.v-app-bar-nav-icon')
  back?.focus({ preventScroll: true })
}
function onEscape(event: KeyboardEvent) {
  if (event.isComposing || document.querySelector('.v-overlay--active')) return
  void close()
}

const { keyboardRoom } = usePhoneScreen(computed(() => shown.value && !mdAndUp.value), test.close)

onBeforeUnmount(() => {
  test.close()
  test.visible = false
})
</script>

<style scoped>
.test-chat, .test-chat :deep(.v-navigation-drawer__content) { overflow: visible; }
.test-chat :deep(.v-navigation-drawer__content) { display: flex; flex-direction: column; }
.test-chat__body { display: flex; flex: 1; flex-direction: column; min-height: 0; background: rgb(var(--v-theme-surface)); }
.test-head { display: flex; flex: none; align-items: center; gap: 10px; min-height: 60px; padding: 8px 8px 8px 14px; border-bottom: 1px solid var(--cqa-line); }
.test-head__icon { display: grid; flex: none; place-items: center; width: 34px; height: 34px; border-radius: 10px; background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-primary)); }
.test-head__title { flex: 1; min-width: 0; }
.test-head h2 { margin: 0; outline: none; font-size: 0.9688rem; font-weight: 650; line-height: 1.35; }
.test-head small { display: block; overflow: hidden; color: var(--cqa-muted); font-size: 0.75rem; text-overflow: ellipsis; white-space: nowrap; }

.skin-switch { display: flex; flex: none; gap: 2px; padding: 3px; border-radius: 10px; background: var(--cqa-tint); }
.skin-switch button { display: inline-flex; align-items: center; gap: 6px; min-height: 28px; padding: 0 10px 0 6px; border: 0; border-radius: 8px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.75rem; font-weight: 650; cursor: pointer; transition: background-color 0.15s ease, color 0.15s ease; }
.skin-switch button[aria-pressed='true'] { background: rgb(var(--v-theme-surface)); color: rgb(var(--v-theme-on-surface)); box-shadow: 0 1px 3px rgba(15, 23, 42, 0.18); }
.v-theme--dark .skin-switch button[aria-pressed='true'] { background: rgba(255, 255, 255, 0.14); }

.test-modes { display: flex; flex: none; gap: 4px; padding: 8px 10px; overflow-x: auto; border-bottom: 1px solid var(--cqa-line); scrollbar-width: none; }
.test-modes button { display: inline-flex; flex: 1 0 auto; align-items: center; justify-content: center; gap: 6px; min-height: 36px; padding: 0 12px; border: 0; border-radius: 10px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.8125rem; font-weight: 600; white-space: nowrap; cursor: pointer; }
.test-modes button:hover { background: var(--cqa-tint); }
.test-modes button[aria-pressed='true'] { background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-on-surface)); }
.test-modes button[aria-pressed='true'] .v-icon { color: rgb(var(--v-theme-primary)); }
:is(.skin-switch, .test-modes) button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
@media (max-width: 480px) {
  .test-head__icon { display: none; }
  .test-head small { white-space: normal; line-height: 1.3; }
}
@media (max-width: 380px) { .test-modes { gap: 2px; padding-inline: 6px; } .test-modes button { gap: 4px; padding-inline: 8px; } }
@media (pointer: coarse) {
  .skin-switch button { min-height: 40px; }
  .test-modes button { min-height: 44px; }
  .test-head > .v-btn { width: 44px; height: 44px; }
}
@media print { .test-chat { display: none !important; } }
</style>
