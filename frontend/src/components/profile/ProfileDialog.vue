<!-- The signed-in person's own profile: who they are on the left, what they can change on the right. -->
<template>
  <v-dialog v-model="open" max-width="800" persistent scrollable :aria-labelledby="titleId" @after-leave="onLeft">
    <v-card class="cqa-dialog" data-testid="profile-dialog">
      <v-card-title>
        <v-icon aria-hidden="true">mdi-account-circle</v-icon>
        <span :id="titleId" class="flex-grow-1">{{ $t('user_profile') }}</span>
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('close')" data-testid="profile-close" @click="open = false" />
      </v-card-title>

      <v-card-text class="profile-body">
        <aside class="profile-side">
          <ProfileAvatar />
          <!-- Guide for new users, whenever they want it again -->
          <button type="button" class="profile-guide" :disabled="!hasCompany" data-testid="profile-guide" @click="emit('guide')">
            <v-icon color="primary" aria-hidden="true">mdi-compass-outline</v-icon>
            <span>
              <strong>{{ $t('guide_open') }}</strong>
              <small>{{ $t(hasCompany ? 'guide_open_text' : 'guide_open_no_company') }}</small>
            </span>
          </button>
        </aside>

        <div class="profile-main">
          <form class="profile-name" data-testid="profile-name-form" @submit.prevent="saveName">
            <v-text-field v-model="name" :label="$t('display_name')" autocomplete="name" hide-details data-testid="profile-name" />
            <v-btn type="submit" color="primary" variant="flat" height="48" :loading="savingName" :disabled="name.trim() === (authStore.user?.name || '')" data-testid="profile-save">
              {{ $t('save') }}
            </v-btn>
          </form>

          <h3>{{ $t('security') }}</h3>
          <details class="cqa-panel cqa-fold mb-3" data-testid="profile-password">
            <summary>
              <span class="cqa-fold-icon"><v-icon size="20" aria-hidden="true">mdi-lock-outline</v-icon></span>
              <span class="cqa-fold-name"><strong>{{ $t('change_password') }}</strong></span>
              <v-icon size="20" aria-hidden="true">mdi-chevron-down</v-icon>
            </summary>
            <form class="cqa-fold-body profile-password" data-testid="profile-password-form" @submit.prevent="changePassword">
              <v-text-field v-model="password.current" class="is-wide" :label="$t('current_password')" type="password" autocomplete="current-password" hide-details data-testid="profile-password-current" />
              <v-text-field v-model="password.next" :label="$t('new_password')" type="password" autocomplete="new-password" :hint="$t('password_too_short')" persistent-hint data-testid="profile-password-next" />
              <v-text-field v-model="password.confirm" :label="$t('confirm_password')" type="password" autocomplete="new-password" hide-details data-testid="profile-password-confirm" />
              <v-btn type="submit" color="primary" variant="flat" :loading="changingPassword" data-testid="profile-password-save">{{ $t('change_password') }}</v-btn>
            </form>
          </details>
          <LinkedAccountManager provider="google" :active="open" folded />
          <LinkedAccountManager provider="facebook" :active="open" folded />
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { useGuideStore } from '../../stores/guide'
import { useFocusBack } from '../../utils/focusBack'
import LinkedAccountManager from '../LinkedAccountManager.vue'
import ProfileAvatar from './ProfileAvatar.vue'

defineProps<{
  /** The guide walks through one company, so it needs an open one. */
  hasCompany: boolean
}>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{
  guide: []
  notify: [text: string, color: 'success' | 'error']
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const guide = useGuideStore()
const titleId = useId()

const noPassword = () => ({ current: '', next: '', confirm: '' })
const name = ref('')
const password = ref(noPassword())
const savingName = ref(false)
const changingPassword = ref(false)

// Back from linking an account the dialog opens before the user is loaded.
watch(() => open.value && authStore.user?.id, (ready) => {
  if (!ready) return
  name.value = authStore.user?.name || ''
  password.value = noPassword()
}, { immediate: true })

// The start of the guide is a dialog of its own, which keeps the focus.
const focusBack = useFocusBack(() => open.value)
function onLeft() {
  if (guide.view !== 'home') focusBack()
}

async function saveName() {
  if (savingName.value) return
  if (!name.value.trim()) return emit('notify', t('validation_required'), 'error')
  savingName.value = true
  try {
    await authStore.updateProfile(name.value.trim())
    emit('notify', t('profile_updated'), 'success')
  } catch (err: any) {
    emit('notify', err.response?.data?.error || t('error'), 'error')
  } finally {
    savingName.value = false
  }
}

async function changePassword() {
  if (changingPassword.value) return
  const { current, next, confirm } = password.value
  if (next !== confirm) return emit('notify', t('password_mismatch'), 'error')
  if (next.length < 6) return emit('notify', t('password_too_short'), 'error')
  changingPassword.value = true
  try {
    await api.put('/profile/password', { current_password: current, new_password: next })
    emit('notify', t('success'), 'success')
    password.value = noPassword()
  } catch (err: any) {
    const error = err.response?.data?.error
    emit('notify', error === 'wrong_current_password' ? t('wrong_password') : error || t('error'), 'error')
  } finally {
    changingPassword.value = false
  }
}
</script>

<style scoped>
.profile-body.v-card-text { display: grid; grid-template-columns: 280px minmax(0, 1fr); padding: 0 !important; }
.profile-side {
  display: flex;
  flex-direction: column;
  gap: 24px;
  padding: 28px 20px 20px;
  border-inline-end: 1px solid var(--cqa-line);
  background: radial-gradient(120% 260px at 50% 0, rgba(var(--v-theme-primary), 0.15), transparent 72%), var(--cqa-tint);
}
.profile-main { min-width: 0; padding: 24px 24px 12px; }
.profile-main h3 { margin: 26px 0 10px; font-size: 0.9375rem; font-weight: 650; line-height: 1.4; }
.profile-name { display: flex; align-items: center; gap: 10px; }
.profile-name .v-text-field { flex: 1; min-width: 0; }
.profile-password { display: grid; grid-template-columns: repeat(auto-fit, minmax(206px, 1fr)); gap: 14px 12px; align-items: start; }
.profile-password .is-wide { grid-column: 1 / -1; }
.profile-password .v-btn { justify-self: start; }

.profile-guide {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  width: 100%;
  padding: 12px 14px;
  border: 1px solid var(--cqa-line);
  border-radius: var(--cqa-radius-inner);
  background: rgb(var(--v-theme-surface));
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  transition: border-color 0.15s ease;
}
.profile-guide span { flex: 1; min-width: 0; }
.profile-guide strong { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.5; }
.profile-guide small { display: block; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; }
.profile-guide:hover:enabled { border-color: rgba(var(--v-theme-primary), 0.5); }
.profile-guide:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.profile-guide:disabled { background: none; cursor: default; }

/* Same width as ProfileAvatar.vue. */
@media (max-width: 719.98px) {
  .profile-body.v-card-text { grid-template-columns: minmax(0, 1fr); }
  /* No light here: the words stand beside the picture and need their contrast. */
  .profile-side { gap: 18px; padding: 20px 16px 16px; border-inline-end: 0; border-bottom: 1px solid var(--cqa-line); background: var(--cqa-tint); }
  .profile-main { padding: 20px 16px 8px; }
}
</style>
