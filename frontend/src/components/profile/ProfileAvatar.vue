<!-- Who is signed in: the picture (and the way to change it), the name and the email. -->
<template>
  <div class="who">
    <button type="button" class="who-photo" :aria-label="$t('avatar_change')" @click="dialog = true">
      <IdentityAvatar :name="label" :src="user?.avatar" />
      <span class="who-badge" aria-hidden="true"><v-icon size="16">mdi-camera</v-icon></span>
    </button>
    <div class="who-words">
      <strong v-if="user?.name">{{ user.name }}</strong>
      <span class="who-email">{{ user?.email }}</span>
      <v-btn size="small" variant="tonal" color="primary" data-testid="avatar-change" @click="dialog = true">{{ $t('avatar_change') }}</v-btn>
      <small>{{ $t(note) }}</small>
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
.who { --avatar-size: 104px; display: flex; flex-direction: column; align-items: center; gap: 16px; text-align: center; }
.who-photo {
  position: relative;
  flex: none;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: none;
  box-shadow: 0 0 0 4px rgb(var(--v-theme-surface)), 0 14px 28px -10px rgba(15, 23, 42, 0.4);
  line-height: 0;
  cursor: pointer;
}
.who-photo:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 6px; }
.who-badge {
  position: absolute;
  right: 0;
  bottom: 0;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border: 3px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
}
.who-words { display: flex; flex-direction: column; align-items: center; min-width: 0; max-width: 100%; }
.who-words strong { max-width: 100%; font-size: 1.125rem; font-weight: 650; line-height: 1.35; overflow-wrap: anywhere; }
.who-email { max-width: 100%; margin-top: 2px; color: var(--cqa-muted); line-height: 1.45; overflow-wrap: anywhere; }
.who-words .v-btn { margin-top: 14px; }
.who-words small { margin-top: 8px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }
/* Same width as ProfileDialog.vue: one column, so the picture stands beside the words. */
@media (max-width: 719.98px) {
  .who { --avatar-size: 76px; flex-direction: row; text-align: start; }
  .who-words { align-items: flex-start; }
}
</style>
