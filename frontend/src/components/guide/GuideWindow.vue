<!-- The guide window: where you are, what this part is for, and the way on. -->
<template>
  <section
    ref="root"
    class="guide-window"
    role="dialog"
    aria-modal="true"
    :aria-label="t('guide_name')"
    data-testid="guide-window"
    @keydown.tab="keepFocus"
  >
    <div class="guide-window__bar" aria-hidden="true"><span :style="{ transform: `scaleX(${number / total})` }" /></div>

    <header class="guide-window__head">
      <span class="guide-window__count" data-testid="guide-progress">{{ t('guide_progress', { number, total }) }}</span>
      <button type="button" class="guide-window__text-btn" data-testid="guide-contents" @click="emit('contents')">
        <v-icon size="16" aria-hidden="true">mdi-format-list-bulleted</v-icon>{{ t('guide_contents') }}
      </button>
      <button type="button" class="guide-window__icon-btn" :aria-label="t('guide_minimize')" :title="t('guide_minimize')" data-testid="guide-minimize" @click="emit('minimize')">
        <v-icon size="18">mdi-window-minimize</v-icon>
      </button>
      <button type="button" class="guide-window__icon-btn" :aria-label="t('guide_close')" :title="t('guide_close')" data-testid="guide-close" @click="emit('close')">
        <v-icon size="18">mdi-close</v-icon>
      </button>
    </header>

    <nav :aria-label="t('guide_chapters')">
      <ol class="guide-stops">
        <li v-for="(stop, index) in stops" :key="stop.key" :class="{ 'is-active': index === active, 'is-done': stop.done && index !== active }">
          <button
            type="button"
            :aria-label="stop.title"
            :aria-current="index === active ? 'step' : undefined"
            :title="index === active ? undefined : stop.title"
            :data-testid="`guide-stop-${stop.key}`"
            @click="emit('jump', index)"
          >
            <v-icon size="18">{{ stop.icon }}</v-icon>
            <span class="guide-stops__name"><span>{{ stop.title }}</span></span>
            <v-icon v-if="stop.done && index !== active" class="guide-stops__tick" size="13" aria-hidden="true">mdi-check-circle</v-icon>
          </button>
        </li>
      </ol>
    </nav>

    <div class="guide-window__body" aria-live="polite">
      <Transition name="guide-text" mode="out-in">
        <div :key="title + text">
          <h2>
            <svg v-if="last && stops.length > 1" class="guide-window__done" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="11" /><path d="M7 12.4l3.4 3.4L17 9" /></svg>
            <span><ProviderText :text="title" /></span>
          </h2>
          <p><ProviderText :text="text" /></p>
        </div>
      </Transition>
    </div>

    <footer class="guide-window__foot">
      <v-btn v-if="number > 1" variant="text" class="text-none" data-testid="guide-back" @click="emit('back')">{{ t('guide_back') }}</v-btn>
      <v-spacer />
      <v-btn
        ref="nextButton"
        color="primary"
        variant="flat"
        class="text-none"
        :append-icon="last ? undefined : 'mdi-arrow-right'"
        :loading="slow"
        data-testid="guide-next"
        @click="emit('next')"
      >{{ t(!last ? 'guide_next' : stops.length > 1 ? 'guide_finish' : 'guide_done') }}</v-btn>
    </footer>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ProviderText from '../ProviderText.vue'
import { focusQuietly } from './geometry'

export interface GuideStop {
  key: string
  title: string
  icon: string
  done: boolean
}

const props = defineProps<{
  stops: GuideStop[]
  active: number
  title: string
  text: string
  number: number
  total: number
  /** The page of this step is still opening. */
  loading: boolean
}>()
const emit = defineEmits<{ next: []; back: []; jump: [index: number]; contents: []; minimize: []; close: [] }>()

const { t } = useI18n()
const root = ref<HTMLElement | null>(null)
const nextButton = ref<{ $el: HTMLElement } | null>(null)
const last = computed(() => props.number === props.total)

// Most pages open at once: a spinner that flashes says less than none.
const slow = ref(false)
let slowTimer = 0
watch(() => props.loading, loading => {
  window.clearTimeout(slowTimer)
  slow.value = false
  if (loading) slowTimer = window.setTimeout(() => { slow.value = true }, 350)
}, { immediate: true })

function keepFocus(event: KeyboardEvent) {
  const buttons = [...(root.value?.querySelectorAll<HTMLElement>('button:not([disabled])') ?? [])]
  const edge = event.shiftKey ? buttons[0] : buttons[buttons.length - 1]
  if (document.activeElement !== edge) return
  event.preventDefault()
  buttons[event.shiftKey ? buttons.length - 1 : 0]?.focus()
}

function onKeydown(event: KeyboardEvent) {
  if (event.altKey || event.ctrlKey || event.metaKey) return
  if (event.key === 'Escape') emit('minimize')
  else if (event.key === 'ArrowRight' && !last.value) emit('next')
  else if (event.key === 'ArrowLeft' && props.number > 1) emit('back')
  else return
  event.preventDefault()
  event.stopPropagation()
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown, true)
  focusQuietly(nextButton.value?.$el)
})
onBeforeUnmount(() => {
  window.clearTimeout(slowTimer)
  window.removeEventListener('keydown', onKeydown, true)
})
</script>

<style scoped>
.guide-window {
  position: relative;
  width: 420px;
  max-width: 100%;
  overflow: hidden;
  border: 1px solid var(--cqa-line);
  border-radius: 18px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.12), 0 24px 56px -16px rgba(15, 23, 42, 0.45);
  font-family: var(--cqa-font);
}
.guide-window__bar { height: 3px; background: rgba(var(--v-theme-primary), 0.14); }
.guide-window__bar span {
  display: block;
  height: 100%;
  background: rgb(var(--v-theme-primary));
  transform-origin: left;
  transition: transform 520ms cubic-bezier(0.22, 1, 0.36, 1);
}

.guide-window__head { display: flex; align-items: center; gap: 2px; padding: 8px 8px 4px 18px; }
.guide-window__count { flex: 1; color: var(--cqa-muted); font-size: 0.8125rem; font-variant-numeric: tabular-nums; }
.guide-window button { font-family: inherit; }
.guide-window__icon-btn,
.guide-window__text-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-width: 32px;
  height: 32px;
  border: 0;
  border-radius: 9px;
  background: none;
  color: var(--cqa-muted);
  font-size: 0.8125rem;
  cursor: pointer;
  transition: background-color 120ms ease-out, color 120ms ease-out;
}
.guide-window__text-btn { padding: 0 10px; }
.guide-window__icon-btn:hover,
.guide-window__text-btn:hover { background: rgba(var(--v-theme-on-surface), 0.07); color: rgb(var(--v-theme-on-surface)); }
.guide-window button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }

/* The parts of the guide: icons, the open one grows to show its name. */
.guide-stops { display: flex; align-items: center; gap: 4px; margin: 0; padding: 2px 16px 10px; list-style: none; }
.guide-stops li { min-width: 0; }
.guide-stops li:not(.is-active) { flex: none; }
.guide-stops button {
  position: relative;
  display: grid;
  grid-template-columns: auto 0fr;
  align-items: center;
  justify-content: center;
  min-width: 32px;
  max-width: 100%;
  height: 32px;
  padding: 0 7px;
  border: 0;
  border-radius: 16px;
  background: rgba(var(--v-theme-on-surface), 0.055);
  color: var(--cqa-muted);
  cursor: pointer;
  transition: grid-template-columns 420ms cubic-bezier(0.22, 1, 0.36, 1), background-color 200ms ease-out, color 200ms ease-out;
}
.guide-stops button:hover { background: rgba(var(--v-theme-on-surface), 0.11); color: rgb(var(--v-theme-on-surface)); }
.guide-stops .is-active button {
  grid-template-columns: auto 1fr;
  background: rgba(var(--v-theme-primary), 0.12);
  color: rgb(var(--v-theme-primary));
}
.guide-stops__name { min-width: 0; overflow: hidden; }
.guide-stops__name > span {
  display: block;
  padding: 0 5px 0 6px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 0.8125rem;
  font-weight: 600;
}
.guide-stops__tick {
  position: absolute;
  right: -1px;
  bottom: -1px;
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-success));
}

.guide-window__body { min-height: 104px; padding: 4px 18px 0; }
.guide-window__body h2 { display: flex; align-items: center; gap: 8px; margin: 0; font-size: 1.0625rem; font-weight: 650; line-height: 1.4; }
.guide-window__body p { margin: 6px 0 0; color: rgba(var(--v-theme-on-surface), 0.78); font-size: 0.9063rem; line-height: 1.55; }
.guide-window__foot { display: flex; align-items: center; padding: 10px 14px 14px 10px; }

.guide-window__done { flex: none; width: 24px; height: 24px; }
.guide-window__done circle { fill: rgb(var(--v-theme-success)); }
.guide-window__done path {
  fill: none;
  stroke: #fff;
  stroke-width: 2.4;
  stroke-linecap: round;
  stroke-linejoin: round;
  stroke-dasharray: 16;
  animation: guide-check 420ms cubic-bezier(0.22, 1, 0.36, 1) 260ms backwards;
}
@keyframes guide-check { from { stroke-dashoffset: 16; } }

.guide-text-enter-active { transition: opacity 200ms ease-out, transform 260ms cubic-bezier(0.22, 1, 0.36, 1); }
.guide-text-leave-active { transition: opacity 90ms ease-in; }
.guide-text-enter-from { opacity: 0; transform: translateY(8px); }
.guide-text-leave-to { opacity: 0; }

@media (max-width: 599.98px) {
  .guide-window { width: calc(100vw - 16px); }
  .guide-window__icon-btn { min-width: 40px; height: 40px; }
  .guide-window__text-btn { height: 40px; }
  .guide-stops { padding-inline: 12px; }
  /* The name of the open part needs the room of its icon. */
  .guide-stops .is-active .v-icon { display: none; }
  .guide-stops .is-active button { padding-inline: 5px; }
  .guide-window__body { min-height: 112px; }
}
@media (prefers-reduced-motion: reduce) {
  .guide-window__bar span,
  .guide-stops button,
  .guide-text-enter-active,
  .guide-text-leave-active { transition: none; }
  .guide-text-enter-from { transform: none; }
  .guide-window__done path { animation: none; }
}
</style>
