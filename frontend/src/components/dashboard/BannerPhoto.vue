<template>
  <img
    :src="source"
    :alt="slide.alt"
    :style="{ objectPosition: `50% ${offset ?? slide.offset}%`, backgroundImage: placeholder ? `url(${slide.tiny})` : undefined }"
    decoding="async"
    draggable="false"
  />
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import type { BannerSlide } from './banners'
import { loadBannerPhoto } from './bannerPhotos'

const props = defineProps<{
  slide: BannerSlide
  size: 'full' | 'card'
  /** Overrides the saved crop while someone is adjusting it. */
  offset?: number
  /** Shows the blurred 48px version until the photo arrives. */
  placeholder?: boolean
}>()

const isOwn = () => !!props.slide.id
const source = ref<string | undefined>(isOwn() ? undefined : props.slide[props.size])

watch(() => props.slide[props.size], async (path, previous) => {
  if (!isOwn()) {
    source.value = path
    return
  }
  if (previous) source.value = undefined
  try {
    const url = await loadBannerPhoto(path)
    if (props.slide[props.size] === path) source.value = url
  } catch {
    // The placeholder stays; a later mount tries again.
  }
}, { immediate: true })
</script>
