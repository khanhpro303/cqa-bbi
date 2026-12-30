<!--
  Where conversations come from, in one line. An app with several pages (fanpages, Zalo
  accounts) opens a small bubble with them: by resting the pointer on it, or by a press.
-->
<template>
  <SideScroller ref="line" class="source-bar" role="group" :aria-label="t('channel_type')">
    <SourcePill v-if="showOwn" type="zalo_oa" :name="t('msg_zalo_mine')" :title="t('msg_zalo_mine_hint')" :pressed="own" data-testid="inbox-own" @click="emit('choose', { own: !own, kind: '', channel: '' })" />
    <template v-for="source in sources" :key="source.value">
      <v-menu v-if="source.pages.length > 1" :model-value="opened === source.value" location="bottom" offset="6" open-on-hover :open-on-click="false" :close-on-content-click="false" :open-delay="120" :close-delay="220" @update:model-value="turn(source, $event)">
        <template #activator="{ props: menu }">
          <SourcePill v-bind="{ ...menu, ...face(source), 'aria-haspopup': undefined }" pages :data-testid="`source-${source.value}`" @click="press(source)" />
        </template>
        <!-- A menu that stays open on a click swallows Enter, which presses the buttons in it. -->
        <div class="source-pages" :class="`is-${source.value}`" role="group" :aria-label="t('msg_source_each', { name: source.title })" @keydown.enter.stop>
          <SideScroller>
            <button type="button" class="source-page is-all" :aria-pressed="pressed(source) && !chosen(source)" @click="pick(source, '')">{{ t('msg_source_all') }}</button>
            <button v-for="page in source.pages" :key="page.value" type="button" class="source-page" :title="page.title" :aria-pressed="page.value === channel" data-testid="source-page" @click="pick(source, page.value)">
              <ChannelAvatar :channel-type="source.value" :channel-id="page.value" :avatar-url="page.avatar_url" size="26" aria-hidden="true" />
              <span>{{ page.title }}</span>
            </button>
          </SideScroller>
        </div>
      </v-menu>
      <SourcePill v-else v-bind="face(source)" :title="hint(source)" :data-testid="`source-${source.value}`" @click="press(source)" />
    </template>
  </SideScroller>
</template>

<script lang="ts">
export interface SourcePage { title: string; value: string; avatar_url: string }
/** A chat app: connected, to be connected, or to come. */
export interface Source { title: string; value: string; state: 'on' | 'off' | 'soon'; pages: SourcePage[] }
</script>

<script setup lang="ts">
import { onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import SideScroller from './SideScroller.vue'
import SourcePill from './SourcePill.vue'

const props = defineProps<{
  sources: Source[]
  /** The chosen app and the chosen page of one; '' for none. */
  kind: string
  channel: string
  /** Only the chats of the person's own Zalo, and whether to offer that. */
  own: boolean
  showOwn: boolean
}>()
const emit = defineEmits<{ choose: [change: { kind: string; channel: string; own: boolean }]; connect: []; /** The bubble, which is drawn outside of the page's flow. */ bubble: [open: boolean] }>()
const { t } = useI18n()
const line = useTemplateRef('line')
/** Whose pages are shown. */
const opened = ref('')

const chosen = (source: Source) => source.pages.find(page => page.value === props.channel)
const pressed = (source: Source) => props.kind === source.value || !!chosen(source)
/** The pill wears the photo and the name of the page that was chosen. */
function face(source: Source) {
  const page = chosen(source)
  return { type: source.value, name: page?.title ?? source.title, channelId: page?.value ?? '', avatarUrl: page?.avatar_url ?? '', state: source.state, pressed: pressed(source) }
}
const hint = (source: Source) => (source.state === 'on' ? source.title : t(`msg_source_${source.state}`, { name: source.title }))

watch(opened, name => emit('bubble', !!name))

/** Until when the focus that comes back to a pill does not open its bubble again. */
let quiet = 0
/** The focus goes back to the pill, not lost with the bubble that held it. */
function hush() {
  if (!document.activeElement?.closest('.source-pages')) return
  quiet = performance.now() + 400
  line.value?.$el.querySelector('[aria-expanded="true"]')?.focus()
}
function turn(source: Source, open: boolean) {
  if (open) {
    if (performance.now() > quiet) opened.value = source.value
  } else if (opened.value === source.value) {
    hush()
    opened.value = ''
  }
}
function press(source: Source) {
  if (source.state === 'soon') return
  if (source.state === 'off') { emit('connect'); return }
  const several = source.pages.length > 1
  // Without a pointer to rest, a press is how to see the pages again.
  if (several && pressed(source) && opened.value !== source.value) { opened.value = source.value; return }
  const on = !pressed(source)
  opened.value = on && several ? source.value : ''
  emit('choose', { kind: on ? source.value : '', channel: '', own: false })
}
function pick(source: Source, page: string) {
  hush()
  opened.value = ''
  emit('choose', { kind: source.value, channel: page, own: false })
}
const reveal = () => { void line.value?.reveal('[aria-pressed="true"]') }
onMounted(reveal)
// Also once the pages are known: a link may have chosen one before that.
watch(() => [props.kind, props.channel, props.own, props.sources.find(pressed)?.value], reveal)
</script>

<style scoped>
.source-bar { --side-pad: 10px 14px 11px; }
/* A breath of the color of the app over glass. */
.source-pages { --tint: 0, 132, 255; max-inline-size: min(440px, calc(100vw - 24px)); border: 1px solid rgba(var(--tint), 0.16); border-radius: 22px; background: linear-gradient(100deg, rgba(var(--tint), 0.09), rgba(var(--tint), 0.02) 70%), rgba(var(--v-theme-surface), 0.86); box-shadow: 0 10px 30px -12px rgba(15, 23, 42, 0.28), 0 2px 6px rgba(15, 23, 42, 0.06); -webkit-backdrop-filter: blur(14px) saturate(1.4); backdrop-filter: blur(14px) saturate(1.4); }
.source-pages.is-instagram { --tint: 214, 41, 118; }
.source-pages.is-shopee { --tint: 238, 77, 45; }
.source-pages .side { --side-pad: 5px; }
.source-page { display: inline-flex; flex: none; align-items: center; gap: 7px; block-size: 34px; padding: 0 12px 0 4px; border: 0; border-radius: 17px; background: none; color: rgb(var(--v-theme-on-surface)); font: inherit; font-size: 0.8125rem; cursor: pointer; transition: background-color 0.2s ease; }
.source-page.is-all { padding-inline: 12px; }
.source-page span { max-inline-size: 150px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.source-page:hover { background: rgba(var(--tint), 0.09); }
.source-page[aria-pressed='true'] { background: rgba(var(--tint), 0.15); font-weight: 600; }
.source-page:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
@media (pointer: coarse) { .source-page { block-size: 44px; border-radius: 22px; padding-inline-start: 8px; } }
@media (prefers-reduced-motion: reduce) { .source-page { transition: none; } }
</style>
