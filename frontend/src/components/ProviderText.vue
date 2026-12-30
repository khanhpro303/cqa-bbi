<!-- A sentence with the logo of each outside system beside its name. No spaces between the tags: they would show. -->
<template>
  <template v-for="(part, index) in parts" :key="index"><span v-if="part.logo" class="provider"><img :src="part.logo" alt="">{{ part.text }}</span><template v-else>{{ part.text }}</template></template>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { providerParts } from '../utils/providerLogo'

const props = defineProps<{ text: string }>()
const parts = computed(() => providerParts(props.text))
</script>

<style scoped>
.provider { white-space: nowrap; }
.provider img { width: auto; height: 1.05em; max-width: 3.2em; object-fit: contain; margin-inline-end: 0.28em; vertical-align: -0.17em; }
</style>
