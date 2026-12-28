<!-- One person in the menu of a select: photo, name, role and one more line. -->
<template>
  <v-list-item v-bind="{ ...$attrs, title: undefined }" density="comfortable">
    <template #prepend>
      <span v-if="user.icon" class="kind mr-3" aria-hidden="true"><v-icon :icon="user.icon" size="18" /></span>
      <IdentityAvatar v-else :name="user.name" :src="user.avatar" size="30" class="mr-3" />
    </template>
    <v-list-item-title class="d-flex align-center ga-2 text-body-2 font-weight-medium">
      <span class="text-truncate">{{ user.name || user.title }}</span>
      <v-chip v-if="user.role" size="x-small" variant="tonal" class="text-uppercase flex-shrink-0">{{ user.role }}</v-chip>
    </v-list-item-title>
    <v-list-item-subtitle v-if="user.detail || user.email" class="text-caption">{{ user.detail || user.email }}</v-list-item-subtitle>
  </v-list-item>
</template>

<script lang="ts">
export interface UserOption {
  value: string; title: string; name: string; avatar?: string; email?: string; role?: string; detail?: string
  /** A kind of people, not one person: this icon stands in for the avatar. */
  icon?: string
}
</script>
<script setup lang="ts">
import IdentityAvatar from '../channels/IdentityAvatar.vue'

// The select also passes a title, which would repeat the name.
defineOptions({ inheritAttrs: false })
defineProps<{ user: UserOption }>()
</script>

<style scoped>
.kind { display: grid; place-items: center; width: 30px; height: 30px; border-radius: 50%; background: rgba(var(--v-theme-on-surface), .06); color: var(--cqa-muted); }
</style>
