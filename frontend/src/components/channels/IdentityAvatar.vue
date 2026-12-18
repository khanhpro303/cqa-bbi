<template>
  <span class="profile-avatar" :class="{ customer }" aria-hidden="true">
    <img v-if="src && src !== failed" :src="src" alt="" loading="lazy" referrerpolicy="no-referrer"
      @error="failed = src">
    <span v-else>{{ initials }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'

const props = defineProps<{ name: string; src?: string; customer: boolean }>()
const failed = ref('')
const initials = computed(() => {
  const words = props.name.trim().split(/\s+/)
  const parts = words.length > 1 ? [words[0], words.at(-1)!] : words
  return parts.map(word => Array.from(word)[0]).join('').toLocaleUpperCase()
})
</script>

<style scoped>
.profile-avatar {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: var(--avatar-size, 40px);
  aspect-ratio: 1;
  border-radius: 50%;
  overflow: hidden;
  color: #394fa6;
  background: #e6edff;
  font-weight: 650;
  font-size: 0.84rem;
  letter-spacing: normal;
}
.customer { color: #096958; background: #d9f5ee; }
img { width: 100%; height: 100%; object-fit: cover; min-height: 0; }
</style>
