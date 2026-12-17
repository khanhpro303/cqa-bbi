<template>
  <span class="carrier-logo" :class="{ 'carrier-logo--mark': !source && mark }" :style="markStyle" aria-hidden="true">
    <img v-if="source" :src="source" alt="" width="46" height="24" />
    <span v-else-if="mark" class="carrier-logo__mark">{{ mark }}</span>
    <v-icon v-else size="20">mdi-truck-outline</v-icon>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { CarrierBrand } from './dropship/shipping'

// A carrier's logo: the brand's own file when the catalog has one, else its
// short name on its colour, so a carrier new to the catalog still reads.
const props = defineProps<{ provider: string; brand?: CarrierBrand }>()

const files = new Map([
  ['ghn', 'ghn.png'],
  ['ghtk', 'ghtk.png'],
  ['viettelpost', 'viettelpost.svg'],
  ['vnpost', 'vnpost.png'],
])

const source = computed(() => {
  const file = props.brand?.logo || files.get(props.brand?.key || props.provider)
  return file && /^[\w.-]+$/.test(file) ? `/assets/brand/carriers/${file}` : ''
})

const mark = computed(() => (props.brand?.short || '').slice(0, 4))

const markStyle = computed(() => {
  const color = props.brand?.color
  if (source.value || !mark.value || !color || !/^#[0-9a-f]{6}$/i.test(color)) return undefined
  return { background: color, borderColor: color }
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

.carrier-logo--mark {
  background: rgb(var(--v-theme-primary));
  color: #fff;
}

.carrier-logo__mark {
  font-size: 0.72rem;
  font-weight: 800;
  letter-spacing: 0.02em;
  line-height: 1;
}
</style>
