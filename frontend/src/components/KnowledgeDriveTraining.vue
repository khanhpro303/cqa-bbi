<!-- Training the notes by chat: whether the app can write in the folder, and who may ask it to. -->
<template>
  <v-card ref="card" class="cqa-floating" tag="section" aria-labelledby="kd-train-title" data-testid="kd-train">
    <div class="cqa-floating-head train-head">
      <span class="train-icon" aria-hidden="true"><v-icon icon="mdi-brain" size="20" /></span>
      <div>
        <h2 id="kd-train-title">{{ t('kd_train') }}</h2>
        <p>{{ t('kd_train_hint') }}</p>
      </div>
    </div>
    <v-alert v-if="outcome" :type="outcome === 'success' ? 'success' : 'warning'" variant="tonal" density="compact" class="train-outcome" data-testid="kd-train-outcome">
      {{ outcome === 'success' ? t('kd_train_connected') : errorText(outcome) }}
      <v-btn v-if="outcome === 'author_needs_access' && canEdit" size="small" variant="outlined" class="text-none mt-2" :loading="busy" data-testid="kd-train-wide" @click="connect(true)">
        <img src="/assets/brand/google-logo.svg" alt="" width="16" height="16" class="me-2">{{ t('kd_train_wide') }}
      </v-btn>
    </v-alert>
    <p v-if="failed" class="train-failed">{{ t('kd_train_failed') }} <v-btn variant="text" size="small" class="text-none" @click="load">{{ t('kb_retry') }}</v-btn></p>
    <v-skeleton-loader v-else-if="!training" type="list-item-two-line@3" />
    <ul v-else>
      <li data-testid="kd-train-edit">
        <div class="train-about">
          <strong>{{ t('kd_train_edit') }}</strong>
          <span class="cqa-pill" :class="training.can_edit ? 'is-success' : 'is-warning'">{{ t(training.can_edit ? 'kd_train_ready' : 'kd_train_problem') }}</span>
          <p>{{ editText }}</p>
        </div>
      </li>
      <li data-testid="kd-train-new">
        <div class="train-about">
          <strong><img src="/assets/brand/google-logo.svg" alt="" width="16" height="16">{{ t('kd_train_new') }}</strong>
          <span class="cqa-pill" :class="creates.tone">{{ t(creates.state) }}</span>
          <p>{{ creates.text }}</p>
        </div>
        <div v-if="canEdit && training.needs_author" class="train-actions">
          <v-btn v-if="training.google_ready && !training.author_works" color="primary" variant="tonal" class="text-none" :loading="busy" data-testid="kd-train-connect" @click="connect(false)">
            <img src="/assets/brand/google-logo.svg" alt="" width="18" height="18" class="me-2">{{ t(training.author ? 'kd_train_reconnect' : 'kd_train_connect') }}
          </v-btn>
          <v-btn v-if="training.author" variant="text" class="text-none" :disabled="busy" data-testid="kd-train-remove" @click="removing = true">{{ t('kd_train_remove') }}</v-btn>
        </div>
      </li>
      <li data-testid="kd-train-who">
        <div class="train-about">
          <strong>{{ t('kd_train_who') }}</strong>
          <div v-if="training.trainers.length" class="train-people">
            <span v-for="person in training.trainers" :key="person.user_id" class="train-person">
              <IdentityAvatar :name="person.name" :src="person.avatar" size="24" />
              <span>{{ person.name }}</span>
            </span>
          </div>
          <p v-else>{{ t('kd_train_nobody') }}</p>
        </div>
        <div class="train-actions"><v-btn variant="text" class="text-none" :to="`/${tenantId}/users`">{{ t('kd_train_users') }}</v-btn></div>
      </li>
    </ul>

    <v-dialog v-model="removing" :persistent="busy" max-width="440px">
      <v-card class="cqa-dialog">
        <v-card-title>{{ t('kd_train_remove_title') }}</v-card-title>
        <v-card-text>{{ t('kd_train_remove_confirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="busy" @click="removing = false">{{ t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="busy" data-testid="kd-train-remove-confirm" @click="remove">{{ t('kd_train_remove') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import api from '../api'
import { providerRedirect } from '../utils/provider-redirect'
import IdentityAvatar from './channels/IdentityAvatar.vue'

interface Training {
  can_edit: boolean
  edit_error: string
  /** New files need a person's account, except in a shared drive. */
  needs_author: boolean
  author: { email: string; error: string } | null
  author_works: boolean
  google_ready: boolean
  trainers: { user_id: string; name: string; avatar?: string }[]
}

const props = defineProps<{ tenantId: string; canEdit: boolean; serviceEmail: string }>()
const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const base = computed(() => `/tenants/${props.tenantId}/knowledge/drive`)

const training = ref<Training | null>(null)
const failed = ref(false)
const busy = ref(false)
const removing = ref(false)
/** How connecting an account went: "success", or a code of kd_err_*. */
const outcome = ref('')

// Nothing here is tried again by itself, as syncing is: those codes have their own words.
const errorText = (code: string) => t([`kd_note_err_${code}`, `kd_err_${code}`].find((key) => te(key)) ?? 'kd_note_err_internal')
const editText = computed(() => {
  if (training.value!.edit_error) return errorText(training.value!.edit_error)
  return training.value!.can_edit ? t('kd_train_edit_ok') : t('kd_train_edit_needs', { email: props.serviceEmail })
})
const creates = computed(() => {
  const { can_edit, needs_author, author, author_works, google_ready } = training.value!
  const ready = { state: 'kd_train_ready', tone: 'is-success' }
  const missing = { state: 'kd_train_missing', tone: 'is-quiet' }
  const problem = { state: 'kd_train_problem', tone: 'is-warning' }
  // A new note also adds lines to INDEX and LOG, which are changed like any note.
  if (!can_edit) return { ...problem, text: editText.value }
  if (!needs_author) return { ...ready, text: t('kd_train_new_shared') }
  if (author && author_works) return { ...ready, text: t('kd_train_new_ok', { email: author.email }) }
  if (!google_ready) return { ...missing, text: t('kd_train_new_off') }
  return author ? { ...problem, text: errorText(author.error || 'author_signed_out') } : { ...missing, text: t('kd_train_new_needs') }
})

async function load() {
  failed.value = false
  try {
    training.value = (await api.get(`${base.value}/training`)).data
  } catch {
    failed.value = !training.value
  }
}

/** Goes to Google; the way back is this page with ?drive_author=. */
async function connect(wide: boolean) {
  if (busy.value) return
  busy.value = true
  outcome.value = ''
  try {
    const { data } = await api.post(`${base.value}/author/start`, { wide }, { timeout: 15000 })
    window.location.assign(providerRedirect('google', data.redirect_url))
  } catch (e: any) {
    outcome.value = e?.response?.data?.error || 'google_service_unavailable'
  } finally {
    busy.value = false
  }
}

async function remove() {
  busy.value = true
  outcome.value = ''
  try {
    training.value = (await api.delete(`${base.value}/author`)).data
  } catch {
    outcome.value = 'save_failed'
  } finally {
    busy.value = false
    removing.value = false
  }
}

const card = useTemplateRef<{ $el?: HTMLElement }>('card')
onMounted(async () => {
  const { drive_author: result, ...query } = route.query
  if (typeof result === 'string') {
    outcome.value = result
    void router.replace({ path: route.path, query, hash: route.hash })
  }
  await load()
  // The card is far down the page that Google returns to.
  await nextTick()
  if (outcome.value) card.value?.$el?.scrollIntoView?.({ block: 'center' })
})
</script>

<style scoped>
.train-head { flex-wrap: nowrap; justify-content: flex-start; align-items: flex-start; gap: 14px; }
.train-head > div { min-width: 0; }
.train-head h2 { margin: 0; font-size: 1.0625rem; font-weight: 700; line-height: 1.4; letter-spacing: -.01em; }
.train-head p { margin-top: 2px; font-size: .8125rem; line-height: 1.5; }
.train-icon { display: grid; place-items: center; flex: none; width: 38px; height: 38px; border-radius: 11px; background: rgba(var(--v-theme-primary), .1); color: rgb(var(--v-theme-primary)); }
.train-outcome { margin: 0 20px 16px; font-size: .875rem; line-height: 1.5; overflow-wrap: anywhere; }
.train-failed { margin: 0; padding: 0 20px 18px; color: var(--cqa-muted); font-size: .875rem; }
ul { margin: 0; padding: 0; border-top: 1px solid var(--cqa-line); list-style: none; }
li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; padding: 12px 20px; }
li + li { border-top: 1px solid var(--cqa-line); }
.train-about { display: flex; flex: 1 1 260px; flex-wrap: wrap; align-items: center; gap: 4px 10px; min-width: 0; }
.train-about strong { display: inline-flex; align-items: center; gap: 7px; font-size: .9375rem; font-weight: 650; line-height: 1.4; }
.train-about p { flex-basis: 100%; margin: 0; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; overflow-wrap: anywhere; }
.train-people { display: flex; flex-basis: 100%; flex-wrap: wrap; gap: 6px; margin-top: 4px; }
.train-person { display: inline-flex; align-items: center; gap: 7px; max-width: 100%; padding: 3px 12px 3px 4px; border: 1px solid var(--cqa-line); border-radius: 999px; font-size: .8125rem; line-height: 1.5; }
.train-person > span:last-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.train-actions { display: flex; flex-wrap: wrap; gap: 6px; }
.train-actions .v-btn { letter-spacing: normal; }
.train-actions .v-btn--variant-text { margin-inline-end: -16px; }
@container drive (max-width: 640px) {
  .train-head { padding: 16px 14px 14px; }
  .train-outcome { margin-inline: 14px; }
  .train-failed { padding-inline: 14px; }
  li { padding-inline: 14px; }
  .train-actions { width: 100%; }
  .train-actions .v-btn { flex: 1 1 auto; min-height: 40px; margin-inline-end: 0; }
}
</style>
