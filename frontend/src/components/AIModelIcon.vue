<template>
  <AIProviderIcon
    :meta-override="meta"
    :size="size"
    variant="mark"
    :alt="alt"
  />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AIProviderIcon from './AIProviderIcon.vue'
import { aiModelMeta } from '../utils/aiProvider'

const props = withDefaults(defineProps<{
  model?: string | null
  provider?: string | null
  size?: number | string
  alt?: string
}>(), {
  model: '',
  provider: '',
  size: 16,
  alt: '',
})

const meta = computed(() => aiModelMeta(props.model, props.provider))
</script>
