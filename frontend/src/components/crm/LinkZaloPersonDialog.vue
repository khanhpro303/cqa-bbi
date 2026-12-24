<script setup lang="ts">
import { isAxiosError } from 'axios'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { foldSearchText } from '../chat-memory/labels'
import type { UnverifiedPerson } from './unverifiedPeople'

type Kind = 'customer' | 'staff'
type Profile = { id: string; name: string; avatar?: string; channel_name?: string; customer_code?: string }
type Link = { kind: Kind; target_id: string; verified_at?: string }

const props = defineProps<{ modelValue: boolean; tenantId: string; person: UnverifiedPerson | null; groupCodes: string[] }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; linked: [name: string] }>()
const { t } = useI18n()

const kind = ref<Kind>('customer')
const targetId = ref<string | null>(null)
const profiles = ref<Record<Kind, Profile[]>>({ customer: [], staff: [] })
const taken = ref(new Set<string>())
const loading = ref(false)
const saving = ref(false)
const error = ref('')
let request = 0

const endpoint = computed(() => `/tenants/${props.tenantId}/channels/${props.person?.channel_id}/personal-zalo/identity-links`)
const personName = computed(() => props.person?.name || t('crm_unverified_no_name'))

// A profile is worth a look first when it carries the person's Zalo name or a
// customer code of the group they were seen in. The admin still decides.
const suggested = (profile: Profile) => {
  const words = foldSearchText(props.person?.name).split(/\s+/).filter(Boolean)
  const name = foldSearchText(profile.name).split(/\s+/)
  return (words.length > 1 && words.every(word => name.includes(word))) ||
    (!!profile.customer_code && props.groupCodes.includes(profile.customer_code))
}
const options = computed(() => profiles.value[kind.value]
  .map(profile => {
    const linked = taken.value.has(`${kind.value}:${profile.id}`)
    return {
      profile, linked, hint: !linked && suggested(profile), value: profile.id,
      title: [profile.name, profile.customer_code || profile.channel_name].filter(Boolean).join(' · '),
      props: { disabled: linked },
    }
  })
  .sort((a, b) => Number(a.linked) - Number(b.linked) || Number(b.hint) - Number(a.hint)))
const target = computed(() => options.value.find(option => option.value === targetId.value))

watch(() => [props.modelValue, props.person] as const, async ([open, person]) => {
  const current = ++request
  if (!open || !person) return
  kind.value = 'customer'
  targetId.value = null
  error.value = ''
  loading.value = true
  try {
    const [choices, links] = await Promise.all([
      api.get<{ staff?: Profile[]; customers?: Profile[] }>(`${endpoint.value}/options`),
      api.get<Link[]>(endpoint.value),
    ])
    if (current !== request) return
    profiles.value = { customer: choices.data.customers || [], staff: choices.data.staff || [] }
    taken.value = new Set((links.data || []).filter(link => link.verified_at).map(link => `${link.kind}:${link.target_id}`))
  } catch {
    if (current === request) error.value = 'personal_zalo_identity_load_error'
  } finally {
    if (current === request) loading.value = false
  }
}, { immediate: true })

function selectKind(value: Kind) {
  kind.value = value
  targetId.value = null
}

const knownErrors = [
  'personal_zalo_identity_conversation_not_found',
  'personal_zalo_identity_target_not_found',
  'personal_zalo_staff_approval_conflict',
  'personal_zalo_identity_sender_is_staff',
  'personal_zalo_account_not_connected',
  'personal_zalo_contacts_unavailable',
]
async function save() {
  const person = props.person
  if (!person || !targetId.value || saving.value) return
  saving.value = true
  error.value = ''
  try {
    // The server asks Zalo again whether this person is in the group.
    await api.post(`${endpoint.value}/approve-${kind.value}`, {
      contact_id: person.zalo_user_id,
      contact_group_id: person.groups.find(group => group.zalo_group_id)?.zalo_group_id,
      target_id: targetId.value,
    })
    emit('linked', personName.value)
    emit('update:modelValue', false)
  } catch (err) {
    const code = isAxiosError(err) ? err.response?.data?.error : ''
    error.value = knownErrors.includes(code) ? code : 'personal_zalo_identity_approve_error'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <v-dialog :model-value="modelValue" max-width="500" :persistent="saving" aria-labelledby="crm-link-person-title"
    @update:model-value="emit('update:modelValue', $event)">
    <v-card v-if="person" class="cqa-dialog">
      <v-card-title id="crm-link-person-title">
        <v-icon>mdi-link-variant</v-icon>{{ t('crm_unverified_dialog_title') }}
      </v-card-title>
      <v-card-text>
        <div class="person">
          <IdentityAvatar customer style="--avatar-size: 56px" :name="person.name || '?'" :src="person.avatar" />
          <div class="min-w-0">
            <div class="name">{{ personName }}</div>
            <div class="detail">Zalo ID {{ person.zalo_user_id }}</div>
            <div class="detail">{{ person.groups.map(group => group.name).join(', ') }}</div>
          </div>
        </div>

        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4" role="alert">{{ t(error) }}</v-alert>

        <v-btn-toggle :model-value="kind" mandatory divided color="primary" variant="outlined" density="comfortable" class="kinds"
          :disabled="saving" :aria-label="t('personal_zalo_identity_kind')" @update:model-value="selectKind">
          <v-btn value="customer" prepend-icon="mdi-account-star-outline">{{ t('crm_unverified_as_customer') }}</v-btn>
          <v-btn value="staff" prepend-icon="mdi-badge-account-outline">{{ t('crm_directory_staff') }}</v-btn>
        </v-btn-toggle>

        <v-autocomplete v-model="targetId" :items="options" :loading="loading" :disabled="saving" hide-details
          data-testid="link-person-target" :label="t(kind === 'staff' ? 'crm_unverified_pick_staff' : 'crm_unverified_pick_customer')"
          :no-data-text="t(kind === 'staff' ? 'crm_unverified_no_staff' : 'crm_unverified_no_customer')">
          <template v-if="target" #prepend-inner>
            <IdentityAvatar class="me-1" size="24" :name="target.profile.name" :src="target.profile.avatar" :customer="kind === 'customer'" />
          </template>
          <template #item="{ props: itemProps, item }">
            <v-list-item v-bind="itemProps" :title="item.profile.name"
              :subtitle="item.linked ? t('crm_unverified_taken') : item.profile.customer_code || item.profile.channel_name">
              <template #prepend>
                <IdentityAvatar class="me-3" style="--avatar-size: 34px" :name="item.profile.name" :src="item.profile.avatar"
                  :customer="kind === 'customer'" />
              </template>
              <template v-if="item.hint" #append>
                <v-chip size="x-small" color="primary" variant="tonal">{{ t('crm_unverified_suggested') }}</v-chip>
              </template>
            </v-list-item>
          </template>
        </v-autocomplete>
        <p class="note">{{ t(kind === 'staff' ? 'crm_unverified_staff_note' : 'crm_unverified_customer_note') }}</p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="emit('update:modelValue', false)">{{ t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" data-testid="link-person-save" :loading="saving" :disabled="!targetId || loading" @click="save">
          {{ t('crm_unverified_link') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.person { display: flex; align-items: center; gap: 14px; margin-bottom: 18px; }
.name { font-size: 1rem; font-weight: 650; overflow-wrap: anywhere; }
.detail { font-size: .8125rem; color: var(--cqa-muted); overflow-wrap: anywhere; }
.kinds { display: grid; grid-template-columns: 1fr 1fr; width: 100%; margin-bottom: 16px; }
.note { margin: 12px 0 0; font-size: .8125rem; color: var(--cqa-muted); }
</style>
