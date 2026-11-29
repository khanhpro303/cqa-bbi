<template>
  <span
    v-if="meta.logoUrl && variant === 'badge'"
    class="ai-provider-badge"
    :style="badgeStyle"
  >
    <img
      :src="meta.logoUrl"
      :alt="altText"
      :width="badgeLogoSize"
      :height="badgeLogoSize"
      class="ai-provider-logo"
      :class="[
        `ai-provider-logo--${meta.shape}`,
        { 'ai-provider-logo--framed': meta.framed },
      ]"
      :style="badgeLogoStyle"
    />
  </span>
  <img
    v-else-if="meta.logoUrl"
    :src="meta.logoUrl"
    :alt="altText"
    :width="numericSize"
    :height="numericSize"
    class="ai-provider-logo"
    :class="[
      `ai-provider-logo--${meta.shape}`,
      { 'ai-provider-logo--framed': meta.framed },
    ]"
    :style="logoStyle"
  />
  <v-avatar
    v-else-if="variant === 'badge'"
    :color="meta.color"
    variant="tonal"
    :size="numericSize"
    rounded="lg"
    class="flex-shrink-0"
  >
    <v-icon :size="badgeIconSize">{{ meta.icon }}</v-icon>
  </v-avatar>
  <v-icon
    v-else
    :color="meta.color"
    :size="numericSize"
    class="flex-shrink-0"
  >
    {{ meta.icon }}
  </v-icon>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { aiProviderMeta, type AIProviderBrandMeta } from '../utils/aiProvider'

const props = withDefaults(defineProps<{
  provider?: string | null
  metaOverride?: AIProviderBrandMeta
  size?: number | string
  variant?: 'mark' | 'badge'
  alt?: string
}>(), {
  provider: '',
  metaOverride: undefined,
  size: 18,
  variant: 'mark',
  alt: '',
})

const meta = computed(() => props.metaOverride ?? aiProviderMeta(props.provider))
const numericSize = computed(() => {
  const parsed = Number(props.size)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 18
})
const badgeLogoSize = computed(() => (meta.value.shape === 'rounded' ? numericSize.value : Math.max(12, Math.round(numericSize.value * 0.72))))
const badgeIconSize = computed(() => Math.max(12, Math.round(numericSize.value * 0.56)))
const altText = computed(() => props.alt || meta.value.label)

function logoStyleFor(dimension: number) {
  return {
    width: `${dimension}px`,
    height: `${dimension}px`,
    borderRadius: meta.value.shape === 'rounded'
      ? `${Math.max(4, Math.round(dimension * 0.24))}px`
      : '0px',
  }
}

const logoStyle = computed(() => logoStyleFor(numericSize.value))
const badgeLogoStyle = computed(() => logoStyleFor(badgeLogoSize.value))
const badgeStyle = computed(() => ({
  width: `${numericSize.value}px`,
  height: `${numericSize.value}px`,
  borderRadius: `${Math.max(5, Math.round(numericSize.value * 0.28))}px`,
}))
</script>

<style scoped>
.ai-provider-logo {
  display: inline-block;
  flex: 0 0 auto;
  object-fit: contain;
  vertical-align: middle;
}

.ai-provider-logo--rounded {
  object-fit: cover;
}

.ai-provider-logo--framed {
  box-shadow: 0 0 0 1px rgba(var(--v-border-color), var(--v-border-opacity));
}

.ai-provider-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 0 0 1px rgba(var(--v-border-color), var(--v-border-opacity));
}
</style>
