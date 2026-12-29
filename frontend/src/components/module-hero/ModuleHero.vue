<!--
  The top of a module: its title in front of a small 3D scene that melts into
  the page. The words never wait for the scene, and stand on their own where
  3D is missing. Slots: `beside` (next to the title), default (the description,
  when it needs markup) and `actions`.
-->
<template>
  <header class="module-hero" :class="{ 'is-compact': compact }" :style="{ '--hero-a': palettes[scene][0], '--hero-b': palettes[scene][1] }">
    <div class="module-hero__stage" aria-hidden="true">
      <ModuleScene v-if="ready" ref="scenery" :key="scene" :name="scene" />
    </div>
    <div class="module-hero__words">
      <div class="module-hero__title">
        <h1>{{ title }}</h1>
        <slot name="beside" />
      </div>
      <p v-if="description || $slots.default" class="module-hero__text"><slot>{{ description }}</slot></p>
      <div v-if="$slots.actions" class="module-hero__actions"><slot name="actions" /></div>
    </div>
  </header>
</template>

<script setup lang="ts">
import { useTemplateRef } from 'vue'
import type { HeroGoal } from './goal'
import { ModuleScene, useSceneReady } from './lazyScene'
import { palettes, type SceneName } from './palettes'

defineProps<{
  scene: SceneName
  title: string
  description?: string
  /** A low one, for a page whose work fills the window. */
  compact?: boolean
}>()

const scenery = useTemplateRef<HeroGoal>('scenery')
defineExpose<HeroGoal>({
  place: () => scenery.value?.place?.() ?? null,
  receive: step => scenery.value?.receive?.(step),
})

// The page's own data goes first; the scene comes when the browser has a moment.
const ready = useSceneReady()
</script>

<style scoped>
.module-hero {
  /* Padding of the page around it (DefaultLayout): the scene runs to its edges. */
  --hero-bleed: 16px;
  container: module-hero / inline-size;
  position: relative;
  margin-bottom: 16px;
}
.module-hero__stage {
  position: absolute;
  inset: calc(var(--hero-bleed) * -1) calc(var(--hero-bleed) * -1) auto;
  --hero-glow: 180px;
  height: 124px;
  pointer-events: none;
  /* The scene ends in the page on every side, not at the edge of a picture. */
  mask-image: linear-gradient(#000 82%, transparent), linear-gradient(90deg, transparent, #000 48px, #000 calc(100% - 40px), transparent);
  mask-composite: intersect;
}
/* The light of the scene, there before the scene is. */
.module-hero__stage::before {
  content: '';
  position: absolute;
  inset: 0;
  background:
    radial-gradient(ellipse var(--hero-glow) 56% at calc(100% - var(--hero-glow) * 0.8) 60%, color-mix(in srgb, var(--hero-a) 20%, transparent), transparent),
    radial-gradient(ellipse calc(var(--hero-glow) * 0.6) 46% at calc(100% - var(--hero-glow) * 0.35) 44%, color-mix(in srgb, var(--hero-b) 16%, transparent), transparent);
}
.module-hero__words { position: relative; }
.module-hero__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  align-content: center;
  gap: 4px 12px;
  width: 38%;
  min-height: 96px;
}
.module-hero h1 {
  margin: 0;
  font-size: 1.375rem;
  font-weight: 700;
  line-height: 1.22;
  letter-spacing: -0.02em;
  text-wrap: balance;
}
.module-hero__text { margin: 0; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; }
.module-hero__actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: 12px; }

/* A tablet: the title stands on the text below it. */
@container module-hero (min-width: 600px) {
  .module-hero__title { align-content: end; padding-bottom: 10px; }
}
/* Room for the words beside the scene. The title keeps its place when the text or buttons under it change. */
@container module-hero (min-width: 860px) {
  .module-hero__stage { --hero-glow: 340px; height: 212px; }
  .module-hero__words {
    width: min(100% - 470px, 720px);
    min-height: 184px;
    padding-top: 34px;
  }
  .module-hero__title { width: auto; min-height: 0; padding: 0; }
  .module-hero h1 { font-size: 1.875rem; }
  .module-hero__text { margin-top: 8px; font-size: 0.9375rem; }
  .module-hero__actions { margin-top: 18px; }
}
/* A page that needs its height for the work: the title and the scene in one low row. */
.module-hero.is-compact { margin-bottom: 12px; }
.is-compact .module-hero__stage { --hero-glow: 130px; height: 84px; }
.is-compact .module-hero__title { align-content: center; width: auto; max-width: 70%; min-height: 44px; padding: 0; }
.is-compact .module-hero__text { display: none; }
@container module-hero (min-width: 860px) {
  .is-compact .module-hero__stage { --hero-glow: 220px; height: 126px; }
  .is-compact .module-hero__words { width: min(100% - 300px, 860px); min-height: 78px; padding-top: 0; }
  .is-compact .module-hero__title { max-width: none; min-height: 36px; }
  .is-compact h1 { font-size: 1.5rem; }
  .is-compact .module-hero__text { display: block; margin-top: 2px; font-size: 0.875rem; }
}
@media (min-width: 840px) {
  .module-hero { --hero-bleed: 24px; }
}
@media (prefers-reduced-motion: no-preference) {
  .module-hero__words > * { animation: hero-words 0.55s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; }
  .module-hero__words > :nth-child(2) { animation-delay: 0.06s; }
  .module-hero__words > :nth-child(3) { animation-delay: 0.12s; }
}
@keyframes hero-words { from { opacity: 0; transform: translateY(8px); } }
</style>
