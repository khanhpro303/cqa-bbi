<!-- One person in the menu of a select: photo, name, role and one more line. -->
<template>
  <v-list-item v-bind="{ ...$attrs, title: undefined }" density="comfortable">
    <template #prepend><IdentityAvatar :name="user.name" :src="user.avatar" size="30" class="mr-3" /></template>
    <v-list-item-title class="d-flex align-center ga-2 text-body-2 font-weight-medium">
      <span class="text-truncate">{{ user.name || user.title }}</span>
      <v-chip v-if="user.role" size="x-small" variant="tonal" class="text-uppercase flex-shrink-0">{{ user.role }}</v-chip>
    </v-list-item-title>
    <v-list-item-subtitle v-if="user.detail || user.email" class="text-caption">{{ user.detail || user.email }}</v-list-item-subtitle>
  </v-list-item>
</template>

<script lang="ts">
export interface UserOption { value: string; title: string; name: string; avatar?: string; email?: string; role?: string; detail?: string }
</script>
<script setup lang="ts">
import IdentityAvatar from '../channels/IdentityAvatar.vue'

// The select also passes a title, which would repeat the name.
defineOptions({ inheritAttrs: false })
defineProps<{ user: UserOption }>()
</script>
