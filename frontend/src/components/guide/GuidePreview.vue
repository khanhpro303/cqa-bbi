<!-- A small drawing of the app: the person's own menu, with the chosen page open. Decorative. -->
<template>
  <div class="preview" aria-hidden="true">
    <div class="preview__app">
      <div class="preview__top"><i /><i /><i /></div>
      <div class="preview__menu">
        <div class="preview__pages" :style="{ transform: `translateY(${-Math.max(0, activeIndex - LAST_ROW) * ROW}px)` }">
          <span class="preview__marker" :style="{ transform: `translateY(${activeIndex * ROW}px)` }" />
          <span v-for="page in pages" :key="page.key" class="preview__item" :class="{ 'is-active': page.key === active }">
            <v-icon size="15">{{ page.icon }}</v-icon>
          </span>
        </div>
      </div>
      <Transition name="preview-page" mode="out-in">
        <div :key="active" class="preview__page" :class="`preview__page--${kind}`">
          <b class="preview__title" />
          <template v-if="kind === 'chat'">
            <span v-for="(side, i) in ['in', 'out', 'in', 'out']" :key="i" class="bubble" :class="`bubble--${side}`" :style="{ '--i': i }" />
          </template>
          <template v-else-if="kind === 'board'">
            <span v-for="column in 3" :key="column" class="column" :style="{ '--i': column - 1 }"><i v-for="card in 4 - column" :key="card" /></span>
          </template>
          <template v-else-if="kind === 'chart'">
            <span v-for="(height, i) in [38, 62, 48, 80, 58, 92]" :key="i" class="bar" :style="{ '--i': i, height: `${height}%` }" />
          </template>
          <template v-else-if="kind === 'form'">
            <span v-for="field in 3" :key="field" class="field" :style="{ '--i': field - 1 }"><i /></span>
          </template>
          <template v-else>
            <span v-for="row in 5" :key="row" class="row" :style="{ '--i': row - 1 }"><i /><i /></span>
          </template>
        </div>
      </Transition>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { GuidePreviewKind } from './chapters'

const props = defineProps<{
  pages: { key: string; icon: string }[]
  active: string
  kind: GuidePreviewKind
}>()

/** Height of one menu row, with its gap; the marker moves in these steps. */
const ROW = 30
/** The last row in sight; the menu slides up for the ones after it. */
const LAST_ROW = 9
const activeIndex = computed(() => Math.max(0, props.pages.findIndex(page => page.key === props.active)))
</script>

<style scoped>
.preview { display: grid; place-items: center; height: 100%; padding: 28px 24px; overflow: hidden; }
.preview__app {
  --ink: rgba(var(--v-theme-on-surface), 0.09);
  display: grid;
  grid-template: 22px minmax(0, 1fr) / 46px minmax(0, 1fr);
  width: 100%;
  height: min(100%, 372px);
  overflow: hidden;
  border: 1px solid var(--cqa-line);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.06), 0 20px 44px -18px rgba(15, 23, 42, 0.32);
}
.preview__top { display: flex; grid-column: 1 / -1; align-items: center; gap: 4px; padding-left: 10px; border-bottom: 1px solid var(--cqa-line); }
.preview__top i { width: 6px; height: 6px; border-radius: 50%; background: var(--ink); }

.preview__menu { overflow: hidden; border-right: 1px solid var(--cqa-line); }
.preview__pages { position: relative; padding: 8px 9px; transition: transform 420ms cubic-bezier(0.22, 1, 0.36, 1); }
.preview__item { position: relative; display: grid; place-items: center; height: 26px; margin-bottom: 4px; color: rgba(var(--v-theme-on-surface), 0.42); transition: color 200ms ease-out; }
.preview__item.is-active { color: rgb(var(--v-theme-primary)); }
.preview__marker {
  position: absolute;
  top: 8px;
  left: 9px;
  width: 27px;
  height: 26px;
  border-radius: 8px;
  background: rgba(var(--v-theme-primary), 0.13);
  box-shadow: 0 0 0 1.5px rgba(var(--v-theme-primary), 0.55);
  transition: transform 420ms cubic-bezier(0.22, 1, 0.36, 1);
}

.preview__page { display: grid; align-content: start; gap: 9px; min-width: 0; padding: 14px; }
.preview__title { grid-column: 1 / -1; width: 46%; height: 9px; margin-bottom: 5px; border-radius: 5px; background: rgba(var(--v-theme-on-surface), 0.2); }
.preview__page span { animation: preview-in 380ms cubic-bezier(0.22, 1, 0.36, 1) calc(var(--i) * 45ms) backwards; }
@keyframes preview-in { from { opacity: 0; transform: translateY(8px); } }

.bubble { height: 30px; border-radius: 11px; background: var(--ink); }
.bubble--in { width: 66%; border-bottom-left-radius: 4px; }
.bubble--out { justify-self: end; width: 56%; border-bottom-right-radius: 4px; background: rgba(var(--v-theme-primary), 0.16); }

.preview__page--board { grid-template-columns: repeat(3, minmax(0, 1fr)); }
.column { display: grid; align-content: start; gap: 6px; min-height: 180px; padding: 6px; border-radius: 9px; background: rgba(var(--v-theme-on-surface), 0.045); }
.column i { height: 38px; border-radius: 6px; background: rgb(var(--v-theme-surface)); box-shadow: 0 0 0 1px var(--cqa-line); }
.column:nth-of-type(2) i:first-child { box-shadow: 0 0 0 1.5px rgba(var(--v-theme-primary), 0.55); }

.preview__page--chart { grid-template: auto 170px / repeat(6, minmax(0, 1fr)); align-items: end; }
.bar { border-radius: 5px 5px 2px 2px; background: var(--ink); }
.bar:last-child { background: rgba(var(--v-theme-primary), 0.55); }

.field { display: block; }
.field::before { content: ''; display: block; width: 34%; height: 6px; margin-bottom: 6px; border-radius: 3px; background: var(--ink); }
.field i { display: block; height: 30px; border-radius: 8px; box-shadow: inset 0 0 0 1px rgba(var(--v-theme-on-surface), 0.16); }
.field:nth-of-type(1) i { box-shadow: inset 0 0 0 1.5px rgba(var(--v-theme-primary), 0.55); }

.row { display: grid; grid-template-columns: 24px 1fr; align-items: center; gap: 9px; }
.row i:first-child { height: 24px; border-radius: 50%; background: var(--ink); }
.row i:last-child { height: 9px; border-radius: 5px; background: var(--ink); }
.row:nth-of-type(1) i:first-child { background: rgba(var(--v-theme-primary), 0.4); }

.preview-page-leave-active { transition: opacity 90ms ease-in; }
.preview-page-leave-to { opacity: 0; }

@media (prefers-reduced-motion: reduce) {
  .preview__marker, .preview__pages, .preview-page-leave-active { transition: none; }
  .preview__page span { animation: none; }
}
</style>
