<!--
  What stands beside a conversation and the customer never sees: threads with agents,
  quality checks, classification. It wears the colors of CQA, the conversation those of
  the app it came from, so nobody writes in the wrong one.
-->
<template>
  <aside ref="lane" class="lane" :class="{ 'is-over': over }" :aria-label="t('msg_lane')" data-testid="lane" @keydown.esc="onEscape">
    <div class="lane-body">
      <header class="lane-head">
        <div ref="bar" class="lane-tabs" role="tablist" :aria-label="t('msg_lane')" @keydown="onKey">
          <button v-for="item in tabs" :id="`lane-tab-${item.name}`" :key="item.name" type="button" role="tab" :aria-selected="tab === item.name" aria-controls="lane-panel" :tabindex="tab === item.name ? 0 : -1" @click="emit('tab', item.name)">
            {{ item.title }}<span v-if="item.count">{{ item.count }}</span>
          </button>
          <i v-if="mark" class="lane-tabs__mark" :style="{ transform: `translateX(${mark.left}px) scaleX(${mark.width})` }" aria-hidden="true" />
        </div>
        <v-btn :icon="phone ? 'mdi-close' : 'mdi-chevron-double-right'" variant="text" size="small" :aria-label="t('msg_lane_close')" :title="t('msg_lane_close')" data-testid="lane-close" @click="emit('close')" />
      </header>
      <div id="lane-panel" class="lane-panel" role="tabpanel" :aria-labelledby="`lane-tab-${tab}`">
        <Transition :name="way">
          <ThreadChat v-if="tab === 'work' && threadId" key="thread" ref="chat" class="lane-view" :thread-id="threadId" :name="threads.find(item => item.id === threadId)?.title || ''" :state="state" :customer="customer" :anchor="anchor" :can-reply="canReply" @back="emit('thread', '')" @find="emit('find', $event)" @use="(words, from) => emit('use', words, from)" @go="emit('go', $event)" />
          <div v-else :key="tab" class="lane-view lane-scroll" tabindex="0">
            <ThreadList v-if="tab === 'work'" :threads="threads" :loaded="threadsLoaded" @open="emit('thread', $event)" @begin="emit('begin')" />
            <QcPanel v-else-if="tab === 'qc'" :loading="evaluating" :timeline="timeline" :channel="channel" :customer="customer" :photos="photos" :customer-photo="customerPhoto" />
            <ClassPanel v-else :loading="evaluating" :groups="groups" />
          </div>
        </Transition>
      </div>
    </div>
  </aside>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WorkState, WorkThread } from '../../stores/conversations'
import type { QcEvaluationGroup, QcSnapshot } from '../../utils/qc-evaluation'
import ClassPanel from './ClassPanel.vue'
import QcPanel from './QcPanel.vue'
import ThreadChat from './ThreadChat.vue'
import ThreadList from './ThreadList.vue'
import type { LaneTab } from './lane'

const props = defineProps<{
  tab: LaneTab
  phone: boolean
  /** It lies over the conversation: there is no room beside it. */
  over: boolean
  threads: readonly WorkThread[]
  threadsLoaded: boolean
  /** The open thread; '' for the list. */
  threadId: string
  state: WorkState
  anchor: { id: string; name: string; words: string } | null
  canReply: boolean
  customer: string
  channel: { id: string; type: string; name: string; avatarUrl: string }
  /** Photos of who the evidence quotes, by name, and of the customer of a one-to-one chat. */
  photos?: Readonly<Record<string, string>>
  customerPhoto?: string
  evaluating: boolean
  timeline: QcSnapshot[]
  groups: QcEvaluationGroup[]
}>()
const emit = defineEmits<{
  tab: [tab: LaneTab]
  close: []
  thread: [id: string]
  begin: []
  find: [messageId: string]
  use: [words: string, from: DOMRect | undefined]
  go: [path: string]
}>()
const { t } = useI18n()

const tabs = computed(() => [
  { name: 'work' as const, title: t('msg_lane_work'), count: props.threads.length },
  { name: 'qc' as const, title: t('evaluate'), count: props.timeline.length },
  { name: 'class' as const, title: t('msg_classification'), count: props.groups.length },
])

// ---------- Moving between them ----------
/** Deeper goes to the left, back to the right, like the tabs stand. */
const way = ref('ahead')
const depth = () => tabs.value.findIndex(item => item.name === props.tab) * 2 + (props.tab === 'work' && props.threadId ? 1 : 0)
let before = depth()
watch(depth, now => { way.value = now > before ? 'ahead' : 'back'; before = now }, { flush: 'pre' })

const bar = useTemplateRef('bar')
const mark = ref<{ left: number; width: number } | null>(null)
function place() {
  const button = bar.value?.querySelector<HTMLElement>('[aria-selected="true"]')
  mark.value = button?.offsetWidth ? { left: button.offsetLeft + 10, width: button.offsetWidth - 20 } : null
}
watch([() => props.tab, tabs], () => { void nextTick(place) })
const sizes = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(place)
const chosen = () => bar.value?.querySelector<HTMLElement>('[aria-selected="true"]')
onMounted(() => {
  place()
  if (bar.value) sizes?.observe(bar.value)
  // What opened it lies under it now.
  if (props.over && !(props.tab === 'work' && props.threadId)) chosen()?.focus({ preventScroll: true })
})
/** Over the conversation it closes like everything that lies over something. */
function onEscape(event: KeyboardEvent) {
  if (!props.over || event.defaultPrevented || event.isComposing) return
  event.stopPropagation()
  emit('close')
}
const lane = useTemplateRef('lane')
const chat = useTemplateRef('chat')
defineExpose({
  /** The person is in it. */
  holds: () => !!lane.value?.contains(document.activeElement),
  /** To the field of the open thread. */
  write: () => chat.value?.focus(),
})
onBeforeUnmount(() => sizes?.disconnect())
function onKey(event: KeyboardEvent) {
  const step = { ArrowRight: 1, ArrowLeft: -1 }[event.key]
  if (!step) return
  event.preventDefault()
  const at = tabs.value.findIndex(item => item.name === props.tab)
  emit('tab', tabs.value[(at + step + tabs.value.length) % tabs.value.length]!.name)
  void nextTick(() => chosen()?.focus())
}
</script>

<style scoped>
.lane { position: relative; z-index: 1; flex: none; inline-size: var(--lane-width); min-block-size: 0; overflow: hidden; border-inline-start: 1px solid var(--cqa-line); background: rgb(var(--v-theme-surface)); }
/* It keeps its width while the lane opens, so nothing in it wraps anew. */
.lane-body { display: flex; flex-direction: column; inline-size: calc(var(--lane-width) - 1px); block-size: 100%; }
.lane.is-over { position: absolute; inset-block: 0; inset-inline-end: 0; z-index: 3; box-shadow: -22px 0 48px -28px rgba(15, 23, 42, 0.5); }
.lane-head { display: flex; flex: none; align-items: center; gap: 4px; min-block-size: 64px; padding: 0 8px 0 10px; border-block-end: 1px solid var(--cqa-line); }
.lane-tabs { position: relative; display: flex; flex: 1; align-self: stretch; min-inline-size: 0; overflow-x: auto; scrollbar-width: none; }
.lane-tabs button { display: flex; flex: none; align-items: center; gap: 6px; padding: 0 10px; border: 0; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.875rem; font-weight: 600; white-space: nowrap; cursor: pointer; transition: color 0.2s ease; }
.lane-tabs button:hover, .lane-tabs button[aria-selected='true'] { color: rgb(var(--v-theme-on-surface)); }
.lane-tabs button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -4px; border-radius: 10px; }
.lane-tabs span { min-inline-size: 18px; padding-inline: 5px; border-radius: 9px; background: rgba(var(--v-theme-on-surface), 0.08); font-size: 0.6875rem; font-weight: 700; line-height: 18px; text-align: center; font-variant-numeric: tabular-nums; }
.lane-tabs__mark { position: absolute; inset: auto auto 0 0; inline-size: 1px; block-size: 3px; background: rgb(var(--v-theme-primary)); transform-origin: 0 50%; transition: transform 0.34s cubic-bezier(0.2, 0.8, 0.2, 1); }

.lane-panel { position: relative; display: flex; flex: 1 1 0; min-block-size: 0; overflow: hidden; }
.lane-view { flex: 1 1 0; min-inline-size: 0; }
/* `max-content`: a card that clips its corners would otherwise be squeezed to the height of the lane instead of making it scroll. */
.lane-scroll { display: grid; grid-auto-rows: max-content; align-content: start; gap: 12px; padding: 14px; overflow-y: auto; overscroll-behavior: contain; }
.lane-scroll > * { min-inline-size: 0; }
.lane-scroll:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }

.ahead-enter-active, .ahead-leave-active, .back-enter-active, .back-leave-active { transition: opacity 0.24s ease, transform 0.36s cubic-bezier(0.2, 0.8, 0.2, 1); }
.ahead-leave-active, .back-leave-active { position: absolute; inset: 0; }
.ahead-enter-from { opacity: 0; transform: translateX(44px); }
.ahead-leave-to { opacity: 0; transform: translateX(-28px); }
.back-enter-from { opacity: 0; transform: translateX(-28px); }
.back-leave-to { opacity: 0; transform: translateX(44px); }
@media (prefers-reduced-motion: reduce) { .lane-tabs__mark, .ahead-enter-active, .ahead-leave-active, .back-enter-active, .back-leave-active { transition: none; } }
</style>
