<!-- One line that scrolls sideways: it fades where there is more, a wheel moves it too, and a mouse gets arrows. -->
<template>
  <div class="side" :class="{ 'has-before': before, 'has-after': after }">
    <div ref="track" class="side-track" @scroll.passive="measure" @wheel="wheel"><div ref="row" class="side-row"><slot /></div></div>
    <!-- For a mouse only: with the keyboard, what has the focus scrolls into sight. -->
    <button v-if="before" type="button" class="side-go is-before" tabindex="-1" :aria-label="t('msg_scroll_back')" @click="go(-1)"><v-icon size="18">mdi-chevron-left</v-icon></button>
    <button v-if="after" type="button" class="side-go is-after" tabindex="-1" :aria-label="t('msg_scroll_on')" @click="go(1)"><v-icon size="18">mdi-chevron-right</v-icon></button>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useElementWidth } from '../../composables/useElementWidth'
import { still } from './motion'

const { t } = useI18n()
const track = useTemplateRef('track')
const row = useTemplateRef('row')
const before = ref(false)
const after = ref(false)

function measure() {
  const line = track.value
  if (!line) return
  before.value = line.scrollLeft > 2
  after.value = line.scrollWidth - line.clientWidth - line.scrollLeft > 2
}
onMounted(measure)
watch([useElementWidth(track), useElementWidth(row)], measure)

function go(way: number) {
  const line = track.value
  line?.scrollBy({ left: way * line.clientWidth * 0.7, behavior: still() ? 'instant' : 'smooth' })
}
function wheel(event: WheelEvent) {
  const line = track.value
  if (!line || line.scrollWidth <= line.clientWidth || Math.abs(event.deltaX) >= Math.abs(event.deltaY)) return
  const next = Math.max(0, Math.min(line.scrollWidth - line.clientWidth, line.scrollLeft + event.deltaY))
  if (next === line.scrollLeft) return
  event.preventDefault()
  line.scrollLeft = next
}
/** Brings what is chosen into sight. */
async function reveal(selector: string) {
  await nextTick()
  const line = track.value, item = line?.querySelector<HTMLElement>(selector)
  if (!line || !item) return
  const box = line.getBoundingClientRect(), at = item.getBoundingClientRect(), room = 34
  const by = at.left < box.left + room ? at.left - box.left - room : at.right > box.right - room ? at.right - box.right + room : 0
  if (by) line.scrollBy({ left: by, behavior: still() ? 'instant' : 'smooth' })
}
defineExpose({ reveal })
</script>

<style scoped>
.side { --before: 0px; --after: 0px; position: relative; min-inline-size: 0; }
.side.has-before { --before: 34px; }
.side.has-after { --after: 34px; }
.side-row { display: flex; align-items: center; gap: 6px; inline-size: max-content; padding: var(--side-pad, 0); }
.side-track { overflow: auto hidden; overscroll-behavior-x: contain; scrollbar-width: none; -webkit-mask-image: linear-gradient(90deg, transparent, #000 var(--before), #000 calc(100% - var(--after)), transparent); mask-image: linear-gradient(90deg, transparent, #000 var(--before), #000 calc(100% - var(--after)), transparent); }
.side-track::-webkit-scrollbar { display: none; }
.side-go { position: absolute; inset-block: 0; display: grid; place-items: center; inline-size: 24px; block-size: 24px; margin-block: auto; padding: 0; border: 1px solid var(--cqa-line); border-radius: 50%; background: rgb(var(--v-theme-surface)); box-shadow: 0 1px 5px rgba(15, 23, 42, 0.14); color: var(--cqa-muted); cursor: pointer; transition: color 0.2s ease; }
.side-go:hover { color: rgb(var(--v-theme-on-surface)); }
.side-go.is-before { inset-inline-start: 5px; }
.side-go.is-after { inset-inline-end: 5px; }
@media (pointer: coarse) { .side-go { display: none; } }
</style>
