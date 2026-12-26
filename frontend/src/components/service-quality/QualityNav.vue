<!--
  The parts of a long page as one floating row that stays under the top bar:
  it says which part is on screen, and a press glides to another. The look is
  that of ViewModeToggle, but these are places, not modes: pressing the part
  being read goes back to where it starts.
-->
<template>
  <nav class="quality-nav" :aria-label="t('sq_nav')">
    <v-btn
      v-for="section in sections"
      :key="section.value"
      class="text-none"
      size="small"
      :variant="current === section.value ? 'tonal' : 'text'"
      :color="current === section.value ? 'primary' : undefined"
      :aria-current="current === section.value ? 'location' : undefined"
      :aria-label="section.alert ? `${section.label} (${section.alert})` : undefined"
      :title="section.alert"
      @click="go(section.value)"
    >
      <template #prepend>
        <v-badge dot color="warning" :model-value="Boolean(section.alert)"><v-icon :icon="section.icon" /></v-badge>
      </template>
      {{ section.label }}
    </v-btn>
  </nav>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

export interface QualitySection {
  /** The id of the part on the page. */
  value: string
  icon: string
  label: string
  /** Why this part should be looked at: puts a dot on its icon. */
  alert?: string
}

const props = defineProps<{ sections: readonly QualitySection[] }>()
const { t } = useI18n()
const read = ref(props.sections[0]?.value ?? '')
/** The last part may be too short to ever reach the reading line: in full view, it is the one. */
const atEnd = ref(false)
const current = computed(() => (atEnd.value && props.sections.at(-1)?.value) || read.value)

let observer: IntersectionObserver | undefined
let endObserver: IntersectionObserver | undefined
function stop() {
  observer?.disconnect()
  endObserver?.disconnect()
}
function observe() {
  stop()
  if (typeof IntersectionObserver === 'undefined') return
  // A thin band a third of the way down the window: the part that crosses it is the one being read.
  observer = new IntersectionObserver(entries => {
    const part = entries.find(entry => entry.isIntersecting)
    if (part) read.value = part.target.id
  }, { rootMargin: '-34% 0px -65% 0px' })
  for (const section of props.sections) {
    const part = document.getElementById(section.value)
    if (part) observer.observe(part)
  }
  const last = document.getElementById(props.sections.at(-1)?.value ?? '')
  if (!last) return
  endObserver = new IntersectionObserver(entries => { atEnd.value = entries.at(-1)!.intersectionRatio >= .99 }, { threshold: .99 })
  endObserver.observe(last)
}

function go(id: string) {
  const part = document.getElementById(id)
  if (!part) return
  const still = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  part.scrollIntoView({ behavior: still ? 'auto' : 'smooth', block: 'start' })
  part.focus({ preventScroll: true })
}

onMounted(observe)
watch(() => props.sections.map(section => section.value).join(), observe, { flush: 'post' })
onBeforeUnmount(stop)
</script>

<style scoped>
.quality-nav {
  position: sticky; top: calc(var(--v-layout-top, 0px) + 10px); z-index: 5; align-self: center; display: flex; gap: 4px;
  max-width: 100%; padding: 4px; overflow-x: auto; scrollbar-width: none;
  border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float);
}
.quality-nav > .v-btn { flex: none; min-width: 0; border-radius: 10px; letter-spacing: normal; transition: background-color .25s ease, color .25s ease; }
.quality-nav > .v-btn[aria-current] { color: color-mix(in srgb, rgb(var(--v-theme-primary)) 74%, rgb(var(--v-theme-on-surface))) !important; }
/* A guide lights up a part of the page: the row steps out of its light. */
:global(body:has(.guide-spotlight) .quality-nav) { position: static; }
/* A phone keeps every icon in reach: only the part being read shows its name. */
@container quality (max-width: 640px) {
  .quality-nav > .v-btn { height: 36px; padding-inline: 12px; }
  .quality-nav :deep(.v-btn__prepend) { margin-inline: 0; }
  .quality-nav :deep(.v-btn__content) { max-width: 160px; padding-inline-start: 6px; overflow: hidden; transition: max-width .35s cubic-bezier(.2, .8, .2, 1), opacity .25s ease, padding .35s ease; }
  .quality-nav > .v-btn:not([aria-current]) :deep(.v-btn__content) { max-width: 0; padding: 0; opacity: 0; }
}
@media (prefers-reduced-motion: reduce) {
  .quality-nav > .v-btn, .quality-nav :deep(.v-btn__content) { transition: none; }
}
</style>
