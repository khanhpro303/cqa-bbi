<!-- The 3D part of a module's title, in its own chunk with three.js. -->
<template>
  <div ref="host" class="module-scene" :class="{ 'module-scene--on': shown }" />
</template>

<script lang="ts">
import { Stage } from './stage'

// One stage for the whole app. undefined: not tried yet, null: this device cannot draw it.
let stage: Stage | null | undefined
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useTheme } from 'vuetify'
import type { Look } from './stage'
import type { HeroGoal } from './goal'
import type { SceneName } from './palettes'

const props = defineProps<{ name: SceneName; shy?: boolean }>()

const host = useTemplateRef('host')
const shown = ref(false)
const theme = useTheme()
const calm = window.matchMedia('(prefers-reduced-motion: reduce)')
const still = ref(calm.matches)
const look = computed<Look>(() => ({ dark: theme.current.value.dark, page: String(theme.current.value.colors.background), still: still.value, shy: props.shy }))
const onCalm = () => { still.value = calm.matches }

onMounted(async () => {
  const element = host.value
  if (!element) return
  calm.addEventListener('change', onCalm)
  try {
    stage ??= stage === null ? null : new Stage()
    if (await stage?.open(element, element.closest<HTMLElement>('.module-hero, .auth-page') ?? element, props.name, look.value)) {
      shown.value = true
      // The theme may have changed while the scene was being prepared.
      stage?.setLook(look.value)
    }
  } catch {
    // No 3D on this device: the title keeps its light and stands on its own.
    stage?.close(element)
    stage = null
  }
})
onBeforeUnmount(() => {
  calm.removeEventListener('change', onCalm)
  if (host.value) stage?.close(host.value)
})
defineExpose<HeroGoal>({
  place: () => (host.value && stage?.goal(host.value)) || null,
  receive: step => { if (host.value) stage?.receive(host.value, step) },
})
watch(look, value => { if (shown.value) stage?.setLook(value) })
</script>

<style scoped>
.module-scene { position: absolute; inset: 0; opacity: 0; transition: opacity 0.5s ease; pointer-events: none; }
.module-scene--on { opacity: 1; }
</style>
