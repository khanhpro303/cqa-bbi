<!-- Who caused a log entry: a person with their avatar, or the system itself. -->
<template>
  <span class="log-actor">
    <span v-if="system" class="log-actor__system" aria-hidden="true"><v-icon size="16">mdi-cog-outline</v-icon></span>
    <IdentityAvatar v-else :name="name" :src="user?.avatar" size="30" />
    <span class="log-actor__words">
      <b>{{ system ? $t('log_system') : name || $t('al_someone') }}</b>
      <small v-if="note" :title="note">{{ note }}</small>
    </span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import type { TenantUser } from '../../stores/users'

const props = defineProps<{ userId?: string; email?: string; users: TenantUser[] }>()

const { t } = useI18n()
// Scheduled work signs with "system", in either field, or not at all.
const id = computed(() => props.userId === 'system' ? '' : props.userId || '')
const email = computed(() => props.email === 'system' ? '' : props.email || '')
const system = computed(() => !id.value && !email.value)
// Someone who left the workspace is no longer in the list: their email stays.
const user = computed(() => props.users.find(item => id.value ? item.user_id === id.value : item.email === email.value))
const name = computed(() => user.value?.name || user.value?.email || email.value)
const note = computed(() => {
  if (system.value) return t('al_auto')
  const address = user.value?.email || email.value
  return address === name.value ? '' : address
})
</script>

<style scoped>
.log-actor { display: inline-flex; align-items: center; gap: 10px; min-width: 0; max-width: 100%; }
.log-actor__system {
  display: grid;
  place-items: center;
  flex: none;
  width: 30px;
  height: 30px;
  border-radius: 50%;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: var(--cqa-muted);
}
.log-actor__words { min-width: 0; }
.log-actor b, .log-actor small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.log-actor b { font-weight: 550; }
.log-actor small { color: var(--cqa-muted); font-size: .75rem; }
</style>
