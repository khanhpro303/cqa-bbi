<template>
  <img
    v-if="meta.logoUrl"
    :src="meta.logoUrl"
    :alt="altText"
    :width="numericSize"
    :height="numericSize"
    class="notification-provider-logo"
    :class="[
      `notification-provider-logo--${meta.shape}`,
      `notification-provider-logo--${variant}`,
      { 'notification-provider-logo--framed': meta.kind === 'resend' },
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
import { notificationBrandMeta } from '../../utils/notificationProvider'

const props = withDefaults(defineProps<{
  provider?: string | null
  size?: number | string
  variant?: 'mark' | 'badge'
  alt?: string
}>(), {
  provider: 'email',
  size: 20,
  variant: 'mark',
  alt: '',
})

const meta = computed(() => notificationBrandMeta(props.provider))
const numericSize = computed(() => {
  const parsed = Number(props.size)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 20
})
const badgeIconSize = computed(() => Math.max(14, Math.round(numericSize.value * 0.52)))
const altText = computed(() => props.alt || meta.value.label)

const logoStyle = computed(() => ({
  width: `${numericSize.value}px`,
  height: `${numericSize.value}px`,
  borderRadius: meta.value.shape === 'circle'
    ? '50%'
    : `${Math.max(4, Math.round(numericSize.value * 0.24))}px`,
}))
</script>

<style scoped>
.notification-provider-logo {
  display: inline-block;
  flex: 0 0 auto;
  object-fit: cover;
  vertical-align: middle;
}

.notification-provider-logo--framed {
  box-shadow: 0 0 0 1px rgba(var(--v-border-color), var(--v-border-opacity));
}
</style>
