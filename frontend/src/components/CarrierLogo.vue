<template>
  <span class="carrier-logo" aria-hidden="true">
    <img v-if="source" :src="source" alt="" width="46" height="24" />
    <v-icon v-else size="20">mdi-truck-outline</v-icon>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ provider: string }>()

const files = new Map([
  ['ghn', 'ghn.png'],
  ['ghtk', 'ghtk.png'],
  ['viettelpost', 'viettelpost.svg'],
  ['vnpost', 'vnpost.png'],
])

const source = computed(() => {
  const file = files.get(props.provider)
  return file ? `/assets/brand/carriers/${file}` : ''
})
</script>

<style scoped>
.carrier-logo {
  display: inline-grid;
  place-items: center;
  flex: 0 0 auto;
  width: 54px;
  height: 32px;
  border: 1px solid #e4e7ec;
  border-radius: 7px;
  background: #fff;
  color: #667085;
}

.carrier-logo img {
  display: block;
  width: 46px;
  height: 24px;
  object-fit: contain;
}
</style>
