<template>
  <div v-for="(kind, i) in flying" :key="i" ref="sheets" class="knowledge-sheet" aria-hidden="true">
    <div class="paper" :style="{ '--file': kind.color }">
      <v-icon :icon="kind.icon" size="22" />
      <i /><i /><i />
    </div>
  </div>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, shallowRef, useTemplateRef } from 'vue'
import type { FileKind } from './knowledgeFiles'
import { throwInto } from './module-hero/flight'
import type { HeroGoal } from './module-hero/goal'

// What was just taught to the chatbot, as sheets that fly from the dialog into
// the book at the top of the page. More than a handful would only be a blur.
const MOST = 5
const HEIGHT = 58

const flying = shallowRef<FileKind[]>([])
const sheets = useTemplateRef<HTMLElement[]>('sheets')
let stop = () => {}
let left = false

async function toss(from: DOMRect | undefined, goal: HeroGoal | null | undefined, kinds: FileKind[]) {
  if (!from?.width || !kinds.length || flying.value.length || !goal?.place?.()) return
  const done = () => { flying.value = [] }
  flying.value = kinds.slice(0, MOST)
  // The dialog also gives the page its scrolling back in this moment.
  await nextTick()
  if (left) return done()
  stop = throwInto(goal, { things: () => sheets.value ?? [], from, size: HEIGHT, fan: 54, done })
}

onBeforeUnmount(() => {
  left = true
  stop()
})
defineExpose({ toss })
</script>

<style scoped>
/* Above the dialog it comes from, which is still closing. */
.knowledge-sheet { position: fixed; top: 0; left: 0; z-index: 2600; pointer-events: none; will-change: transform; }
.paper {
  display: grid; align-content: start; gap: 4px; width: 46px; height: 58px; padding: 6px;
  border-radius: 6px 14px 6px 6px; background: #fff; color: var(--file);
  box-shadow: 0 1px 2px rgba(15, 23, 42, .16), 0 10px 24px -8px rgba(15, 23, 42, .4);
  animation: paper-in .26s cubic-bezier(.2, .8, .2, 1);
}
.paper .v-icon { margin: -1px 0 0 -2px; }
.paper i { height: 3px; border-radius: 2px; background: #d5dbe5; }
.paper i:last-child { width: 60%; }
@keyframes paper-in { from { opacity: 0; transform: scale(.3); } }
</style>
