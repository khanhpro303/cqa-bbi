<template>
  <!-- The runs under the day they last moved, newest first -->
  <div ref="scroller" class="sl" @keydown.down.prevent="step(1)" @keydown.up.prevent="step(-1)">
    <div class="sl-rows">
      <span v-if="mark" class="sl-mark" :class="{ 'is-still': !gliding }" :style="{ transform: `translateY(${mark.top}px)`, height: `${mark.height}px` }" aria-hidden="true" />
      <TransitionGroup tag="ul" :name="gliding ? 'row' : 'still'" :aria-label="$t('as_list_label')">
        <li v-for="item in items" :key="item.key" :class="{ 'sl-day': !item.session }">
          <template v-if="!item.session">{{ $t(`as_day_${item.day}`) }}</template>
          <SessionRow
            v-else
            :session="item.session"
            :photo="facesOf(item.session).requester"
            :group-photo="facesOf(item.session).group"
            :open="!picking && item.session.id === openId"
            :picking="picking"
            :picked="picked?.includes(item.session.id)"
            :locked="picking ? lockedOf?.(item.session) : ''"
            :now="now"
            :tr="tr"
            :locale="locale"
            @pick="$emit('pick', item.session)"
          />
        </li>
      </TransitionGroup>
    </div>
    <div v-if="hasMore" ref="end" class="sl-more">
      <v-btn variant="text" size="small" class="text-none" :loading="loadingMore" data-testid="sessions-more" @click="$emit('more')">{{ $t('as_load_more') }}</v-btn>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import SessionRow from './SessionRow.vue'
import type { AgentSession, SessionFaces } from './types'
import { dayOfSession, type SessionDay, type Translator } from './sessionFormat'

const props = defineProps<{
  sessions: AgentSession[]
  facesOf: (session: AgentSession) => Required<SessionFaces>
  openId?: string
  now: number
  tr: Translator
  locale: string
  picking?: boolean
  picked?: string[]
  /** Why a run cannot be picked, '' when it can. */
  lockedOf?: (session: AgentSession) => string
  hasMore?: boolean
  loadingMore?: boolean
}>()
const emit = defineEmits<{ pick: [session: AgentSession], more: [] }>()

interface Item { key: string, day: SessionDay, session?: AgentSession }

/** A heading before the first run of each day. The API sends the newest first. */
const items = computed(() => props.sessions.flatMap((session, i): Item[] => {
  const day = dayOfSession(session.updated_at, props.now)
  const before = i > 0 ? dayOfSession(props.sessions[i - 1].updated_at, props.now) : undefined
  const row = { key: session.id, day, session }
  return day === before ? [row] : [{ key: `day-${day}`, day }, row]
}))

// ---------- Moving ----------
const scroller = useTemplateRef('scroller')
/** Rows glide when the list changes under the reader, not as it first appears. */
const gliding = ref(false)
/** Behind the open row; it slides to the next one that opens. */
const mark = ref<{ top: number, height: number } | null>(null)
function place() {
  const row = scroller.value?.querySelector<HTMLElement>('.sr.is-open')?.parentElement
  mark.value = row ? { top: row.offsetTop, height: row.offsetHeight } : null
}
watch(() => [items.value, props.openId, props.picking], () => {
  place()
  requestAnimationFrame(() => { gliding.value = true })
}, { flush: 'post' })
/** Names wrap, so rows change height with the width of the list. */
const sizes = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(place)
onMounted(() => {
  void nextTick(place)
  requestAnimationFrame(() => { gliding.value = true })
  const rows = scroller.value?.querySelector('.sl-rows')
  if (rows) sizes?.observe(rows)
})
onBeforeUnmount(() => sizes?.disconnect())

/** The arrows go from row to row. */
function step(by: number) {
  const all = [...scroller.value?.querySelectorAll<HTMLElement>('.sr') ?? []]
  all[all.indexOf(document.activeElement as HTMLElement) + by]?.focus()
}

/** The next page is asked for when the end comes into sight; its button is for the keyboard, and after a failure. */
const end = useTemplateRef('end')
watch(end, (element, _, onCleanup) => {
  if (!element || typeof IntersectionObserver === 'undefined') return
  const seen = new IntersectionObserver(([entry]) => { if (entry?.isIntersecting && !props.loadingMore) emit('more') })
  seen.observe(element)
  onCleanup(() => seen.disconnect())
}, { flush: 'post' })
</script>

<style scoped>
.sl { flex: 1 1 0; min-block-size: 0; overflow: hidden auto; overscroll-behavior: contain; }
.sl-rows { position: relative; padding: 0 6px 6px; }
.sl-rows ul { margin: 0; padding: 0; list-style: none; }
.sl-rows li { padding-block: 1px; }
.sl-rows .sl-day { padding: 12px 12px 4px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 600; }
.sl-mark {
  position: absolute;
  inset: 0 6px auto;
  border-radius: 12px;
  background: rgba(var(--v-theme-primary), 0.09);
  transition: transform 0.36s cubic-bezier(0.2, 0.8, 0.2, 1), height 0.2s ease;
}
.sl-mark.is-still { transition: none; }
.sl-more { display: grid; place-items: center; min-block-size: 52px; }
.row-move { transition: transform 0.42s cubic-bezier(0.2, 0.8, 0.2, 1); }
.row-enter-active { transition: opacity 0.3s ease, transform 0.42s cubic-bezier(0.2, 0.8, 0.2, 1); }
.row-enter-from { opacity: 0; transform: translateY(-12px); }
.row-leave-active { position: absolute; inset-inline: 6px; opacity: 0; }
@media (prefers-reduced-motion: reduce) { .sl-mark, .row-move, .row-enter-active { transition: none !important; } }
</style>
