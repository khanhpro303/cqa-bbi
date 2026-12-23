<template>
  <div class="d-flex align-center ga-4">
    <button type="button" class="profile-photo" :aria-label="$t('avatar_change')" @click="dialog = true">
      <IdentityAvatar :name="label" :src="user?.avatar" size="84" />
      <span class="profile-photo__badge" aria-hidden="true"><v-icon size="16">mdi-camera</v-icon></span>
    </button>
    <div class="min-w-0">
      <div class="text-body-2 text-medium-emphasis mb-2">{{ $t(note) }}</div>
      <v-btn size="small" variant="tonal" color="primary" data-testid="avatar-change" @click="dialog = true">{{ $t('avatar_change') }}</v-btn>
    </div>
    <AvatarDialog v-if="opened" v-model="dialog" />
  </div>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from 'vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { useAuthStore } from '../../stores/auth'

const AvatarDialog = defineAsyncComponent(() => import('./AvatarDialog.vue'))

const authStore = useAuthStore()
const user = computed(() => authStore.user)
const label = computed(() => user.value?.name || user.value?.email || '')
const note = computed(() => {
  if (!user.value?.avatar) return 'avatar_note_none'
  return user.value.avatar === user.value.zalo_avatar ? 'avatar_note_zalo' : 'avatar_note_own'
})

const dialog = ref(false)
// Loaded on first use, then kept so it can animate shut.
const opened = ref(false)
watch(dialog, open => { if (open) opened.value = true })
</script>

<style scoped>
.profile-photo { position: relative; flex: none; padding: 0; border: 0; border-radius: 50%; background: none; cursor: pointer; }
.profile-photo:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 3px; }
.profile-photo__badge {
  position: absolute;
  right: -2px;
  bottom: -2px;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  border: 2px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
}
</style>
