<!--
  What can be done with the message under the pointer: give it to an agent, copy it.
  One bar for the whole conversation, which goes to where the pointer is; it keeps its
  own state, so moving the pointer never redraws the messages. On a touch screen a
  tap on a message calls it.
-->
<template>
  <Transition name="tools">
    <div v-if="at" :key="at.id" ref="bar" class="message-tools" :class="{ 'is-outgoing': at.outgoing, 'is-over': at.over }" :style="{ top: `${at.top}px`, left: `${at.left}px` }" role="toolbar" :aria-label="t('msg_tools')" data-testid="message-tools" @pointerenter="stay" @pointerleave="leave">
      <button type="button" class="is-main" :title="t('msg_ask_agent')" data-testid="message-ask" @click="emit('ask', at.id); at = null">
        <v-icon size="17" aria-hidden="true">mdi-source-branch</v-icon><span>{{ t('msg_ask_agent') }}</span>
      </button>
      <button v-if="words" type="button" :aria-label="t('msg_copy')" :title="t(copied ? 'msg_copied' : 'msg_copy')" @click="copy">
        <v-icon size="16">{{ copied ? 'mdi-check' : 'mdi-content-copy' }}</v-icon>
      </button>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  /** The element that holds the messages. */
  list: HTMLElement | null
  textOf: (id: string) => string
}>()
const emit = defineEmits<{ ask: [id: string] }>()
const { t } = useI18n()

/** The bar beside a bubble: two round buttons and the gap. */
const WIDTH = 72
const at = ref<{ id: string; top: number; left: number; outgoing: boolean; over: boolean } | null>(null)
const words = computed(() => (at.value ? props.textOf(at.value.id) : ''))
const copied = ref(false)
let timer = 0

function show(row: HTMLElement) {
  const id = row.dataset.messageId, stack = row.querySelector<HTMLElement>('.message-stack'), { list } = props
  if (!id || !stack || !list || row.matches('.message-row--system, .message-row--going, .message-row--unsent')) return
  stay()
  if (at.value?.id === id) return
  copied.value = false
  const outgoing = row.classList.contains('message-row--outgoing')
  const frame = list.getBoundingClientRect(), box = stack.getBoundingClientRect()
  // The hour of a message inside a burst comes beside it too: the bar stands after it.
  const meta = row.querySelector<HTMLElement>('.message-meta')
  const gap = 8 + (meta && getComputedStyle(meta).position === 'absolute' ? meta.offsetWidth + 8 : 0)
  const room = outgoing ? box.left - frame.left : frame.right - box.right
  const over = room < WIDTH + gap
  at.value = {
    id, outgoing, over,
    top: box.top - frame.top + (over ? -18 : Math.min(4, (box.height - 32) / 2)),
    left: outgoing ? (over ? box.left - frame.left + 6 : box.left - frame.left - gap) : over ? box.right - frame.left - 6 : box.right - frame.left + gap,
  }
}
function stay() { clearTimeout(timer) }
function leave() {
  clearTimeout(timer)
  timer = window.setTimeout(() => { at.value = null }, 160)
}
function onOver(event: PointerEvent) {
  if (event.pointerType !== 'mouse') return
  const row = (event.target as HTMLElement).closest<HTMLElement>('.message-row')
  if (row) show(row)
}
let touched = false
function onDown(event: PointerEvent) { touched = event.pointerType !== 'mouse' }
function onTap(event: MouseEvent) {
  const target = event.target as HTMLElement
  if (!touched || target.closest('a, button')) return
  const row = target.closest('.message-stack')?.closest<HTMLElement>('.message-row')
  if (!row || row.dataset.messageId === at.value?.id) at.value = null
  else show(row)
}
async function copy() {
  try {
    await navigator.clipboard.writeText(words.value)
    copied.value = true
  } catch { /* The browser does not allow it: nothing was copied, and nothing says so. */ }
}

watch(() => props.list, (list, _, onCleanup) => {
  if (!list) return
  list.addEventListener('pointerover', onOver)
  list.addEventListener('pointerleave', leave)
  list.addEventListener('pointerdown', onDown)
  list.addEventListener('click', onTap)
  // The messages moved from under it.
  const size = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => { at.value = null })
  size?.observe(list)
  onCleanup(() => {
    size?.disconnect()
    list.removeEventListener('pointerover', onOver)
    list.removeEventListener('pointerleave', leave)
    list.removeEventListener('pointerdown', onDown)
    list.removeEventListener('click', onTap)
  })
}, { immediate: true })
onBeforeUnmount(() => clearTimeout(timer))
</script>

<style scoped>
.message-tools {
  position: absolute;
  z-index: 2;
  display: flex;
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--cqa-line);
  border-radius: 18px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  box-shadow: 0 2px 8px rgba(15, 23, 42, 0.12);
}
.message-tools.is-outgoing { translate: -100%; }
.message-tools.is-over { translate: -100%; }
.message-tools.is-over.is-outgoing { translate: 0; }
button { display: flex; align-items: center; justify-content: center; min-inline-size: 28px; block-size: 28px; padding: 0; border: 0; border-radius: 14px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.7813rem; font-weight: 600; cursor: pointer; transition: background-color 0.18s ease, color 0.18s ease; }
button:hover { background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.is-main { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); }
.is-main:hover, .is-main:focus-visible { background: rgba(var(--v-theme-primary), 0.1); color: color-mix(in srgb, rgb(var(--v-theme-primary)) 82%, rgb(var(--v-theme-on-surface))); }
/* The name unrolls: beside a wide bubble there is only room for the sign. */
.is-main span { max-inline-size: 0; overflow: hidden; white-space: nowrap; transition: max-inline-size 0.28s cubic-bezier(0.2, 0.8, 0.2, 1), padding 0.28s cubic-bezier(0.2, 0.8, 0.2, 1); }
.message-tools:not(.is-over) .is-main:is(:hover, :focus-visible) span { max-inline-size: 90px; padding-inline: 5px 8px; }
.message-tools:not(.is-over) .is-main:is(:hover, :focus-visible) .v-icon { margin-inline-start: 7px; }
.is-main .v-icon { transition: margin 0.28s cubic-bezier(0.2, 0.8, 0.2, 1); }
@media (pointer: coarse) {
  button { min-inline-size: 40px; block-size: 40px; border-radius: 20px; }
  .message-tools { border-radius: 22px; }
  .is-main .v-icon { margin-inline-start: 10px; }
  .is-main span { max-inline-size: 90px !important; padding-inline: 5px 12px !important; }
}
.tools-enter-active { transition: opacity 0.14s ease, scale 0.22s cubic-bezier(0.2, 0.9, 0.3, 1.3); }
.tools-leave-active { transition: opacity 0.1s ease; }
.tools-enter-from { opacity: 0; scale: 0.8; }
.tools-leave-to { opacity: 0; }
@media (prefers-reduced-motion: reduce) { .tools-enter-active, .tools-leave-active, .is-main span, .is-main .v-icon { transition: none; } }
</style>
