<template>
  <!-- The one avatar for people: photo, then initials, then a person icon. -->
  <span class="profile-avatar" :style="avatarStyle" aria-hidden="true">
    <img v-if="photo && photo !== failed" :src="photo" alt="" loading="lazy" decoding="async"
      referrerpolicy="no-referrer" draggable="false" @error="failed = photo">
    <span v-else-if="initials">{{ initials }}</span>
    <v-icon v-else size="1.5em">mdi-account</v-icon>
  </span>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { avatarInitials, avatarTone, safeAvatarUrl } from '../../utils/avatar'

const props = withDefaults(defineProps<{
  name?: string | null
  src?: string | null
  /** Pixels. Leave out to size with the `--avatar-size` CSS variable (40px by default). */
  size?: number | string
  /** Fixed color for customer (true) or staff (false); left out, the color follows the name. */
  customer?: boolean
}>(), { name: '', src: '', size: undefined, customer: undefined })

const failed = ref('')
const photo = computed(() => safeAvatarUrl(props.src))
const pixels = computed(() => Number(props.size) || 0)
// Small circles need fewer or larger letters to stay readable.
const tiny = computed(() => pixels.value > 0 && pixels.value < 24)
const textScale = computed(() => (tiny.value ? 0.54 : pixels.value > 0 && pixels.value < 32 ? 0.42 : 0.36))
const initials = computed(() => avatarInitials(props.name, tiny.value ? 1 : 2))
const avatarStyle = computed(() => ({
  '--avatar-tone': props.customer === undefined ? avatarTone(props.name) : props.customer ? '#0F766E' : '#1D4ED8',
  '--avatar-text': String(textScale.value),
  ...(pixels.value ? { '--avatar-size': `${pixels.value}px` } : {}),
}))
</script>

<style scoped>
.profile-avatar {
  display: inline-grid;
  place-items: center;
  flex: none;
  vertical-align: middle;
  width: var(--avatar-size, 40px);
  aspect-ratio: 1;
  border-radius: 50%;
  overflow: hidden;
  /* Mixed with the theme colors, so the letters stay readable in light and dark mode. */
  color: color-mix(in srgb, var(--avatar-tone) 62%, rgb(var(--v-theme-on-surface)));
  background: color-mix(in srgb, var(--avatar-tone) 16%, rgb(var(--v-theme-surface)));
  font-weight: 650;
  font-size: calc(var(--avatar-size, 40px) * var(--avatar-text));
  line-height: 1;
  letter-spacing: normal;
  user-select: none;
}
img { width: 100%; height: 100%; object-fit: cover; min-height: 0; pointer-events: none; }
</style>
