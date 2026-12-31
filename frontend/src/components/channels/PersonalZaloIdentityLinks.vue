<template>
  <v-card id="personal-zalo-staff" class="cqa-floating identity-panel">
    <div class="identity-header">
      <h2 ref="sectionHeading" tabindex="-1" class="identity-heading">
        <v-icon class="identity-icon" size="21">mdi-account-check-outline</v-icon>
        {{ $t('personal_zalo_identity_title') }}
      </h2>
      <div v-if="accountBound" class="identity-actions">
        <v-btn v-if="pairingEnabled" color="primary" size="small" variant="tonal"
          :prepend-icon="quickLink ? 'mdi-key-outline' : 'mdi-link-variant'"
          :disabled="busy" @click="toggleQuickLink">
          {{ $t(quickLink ? 'personal_zalo_identity_use_code' : 'personal_zalo_identity_quick_link') }}
        </v-btn>
        <v-btn size="small" variant="text" prepend-icon="mdi-refresh"
          :loading="loading" :disabled="busy" @click="refreshAll">
          {{ $t('refresh') }}
        </v-btn>
      </div>
    </div>
    <p class="identity-description">{{ $t('personal_zalo_identity_description') }}</p>

    <v-alert v-if="!accountBound" type="info" variant="tonal" density="compact">
      {{ $t('personal_zalo_identity_connect_first') }}
    </v-alert>
    <template v-else>
      <v-alert v-if="!quickLink && !pairingEnabled && !loading" type="info" variant="tonal" density="compact" class="mb-4">
        {{ $t('personal_zalo_identity_prerequisites') }}
      </v-alert>
      <v-alert v-if="error" type="error" variant="tonal" density="compact" role="alert" class="mb-4">
        {{ $t(error) }}
      </v-alert>
      <v-alert v-if="approvalNotice && links.some((link) => link.id === approvalNotice?.id)"
        type="success" variant="tonal" density="compact" role="status" class="mb-4">
        {{ $t('personal_zalo_identity_approved', { name: approvalNotice.name }) }}
      </v-alert>
      <form v-if="quickLink" ref="linkForm" tabindex="-1" class="identity-form" :aria-label="$t('personal_zalo_identity_quick_link')" @submit.prevent="approve">
        <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('personal_zalo_identity_quick_help') }}</p>
        <v-alert v-if="conversationError" type="error" variant="tonal" density="compact" class="mb-3">
          {{ $t('personal_zalo_identity_chat_load_error') }}
        </v-alert>
        <v-alert v-if="notice" type="warning" variant="tonal" density="compact" class="mb-3">
          {{ $t(notice) }}
        </v-alert>
        <div class="identity-choice">
          <span :id="`${formId}-kind`" class="identity-choice-label">{{ $t('personal_zalo_identity_kind') }}</span>
          <v-chip-group :model-value="kind" column mandatory selected-class="text-primary" role="group"
            :aria-labelledby="`${formId}-kind`" :disabled="busy" @update:model-value="selectKind">
            <v-chip v-for="option in kindOptions" :key="option.value" :value="option.value" size="small" variant="outlined"
              role="button" :aria-pressed="kind === option.value">
              {{ option.title }}
            </v-chip>
          </v-chip-group>
        </div>
        <div class="identity-choice">
          <span :id="`${formId}-scope`" class="identity-choice-label">{{ $t('personal_zalo_identity_scope') }}</span>
          <v-chip-group :model-value="scope" column mandatory selected-class="text-primary" role="group"
            :aria-labelledby="`${formId}-scope`" :disabled="busy" @update:model-value="selectScope">
            <v-chip v-for="option in contactScopes" :key="option" :value="option" size="small" variant="outlined"
              role="button" :aria-pressed="scope === option">
              {{ $t(`personal_zalo_identity_scope_${option}`) }}
            </v-chip>
          </v-chip-group>
        </div>
        <v-autocomplete v-if="scope === 'group'" :model-value="group" v-model:search="groupSearch" :items="groupOptions"
          :label="$t('personal_zalo_identity_group')" :no-data-text="$t('personal_zalo_identity_no_group')"
          density="compact" variant="outlined" hide-details clearable no-filter return-object item-title="name" item-value="id"
          :disabled="busy" :loading="loadingGroups" class="identity-field identity-group" @update:model-value="selectGroup" />
        <div class="identity-fields">
          <v-autocomplete v-model="conversationId" v-model:search="conversationSearch" :items="conversationOptions"
            :label="$t('personal_zalo_identity_direct_chat')" :no-data-text="$t(noPersonText)"
            density="compact" variant="outlined" hide-details clearable no-filter
            :disabled="busy || (scope === 'group' && !group)" :loading="searching" class="identity-field">
            <template v-if="selectedConversation" #prepend-inner>
              <IdentityAvatar class="me-1" size="24" :name="selectedConversation.name || selectedConversation.detail" :src="selectedConversation.avatar"
                :customer="kind === 'customer'" />
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="item.name || item.detail" :subtitle="item.name ? item.detail : undefined">
                <template #prepend>
                  <IdentityAvatar class="me-3" style="--avatar-size: 32px" :name="item.name || item.detail" :src="item.avatar"
                    :customer="kind === 'customer'" />
                </template>
              </v-list-item>
            </template>
          </v-autocomplete>
          <v-autocomplete v-model="targetId" v-model:search="staffSearch" :items="targetOptions"
            :label="$t(kind === 'staff' ? 'personal_zalo_identity_staff' : 'personal_zalo_identity_customer')"
            density="compact" variant="outlined" hide-details :disabled="busy" :loading="loading"
            class="identity-field">
            <template v-if="selectedStaff" #prepend-inner>
              <IdentityAvatar class="me-1" size="24" :name="selectedStaff.person.name" :src="selectedStaff.person.avatar" :customer="kind === 'customer'" />
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps">
                <template #prepend>
                  <IdentityAvatar class="me-3" style="--avatar-size: 32px" :name="item.person.name"
                    :src="item.person.avatar" :customer="kind === 'customer'" />
                </template>
              </v-list-item>
            </template>
          </v-autocomplete>
          <v-btn type="submit" color="primary" :loading="approving" :disabled="busy || !canApprove">
            {{ $t('personal_zalo_identity_approve') }}
          </v-btn>
        </div>
        <p v-if="contactTotal > contactsShown" class="text-caption text-medium-emphasis mt-2">
          {{ $t('personal_zalo_identity_contacts_more', { shown: contactsShown, total: contactTotal }) }}
        </p>
        <v-alert v-if="selectedConversation?.stranger" type="warning" variant="tonal" density="compact" class="mt-3">
          {{ $t('personal_zalo_identity_stranger') }}
        </v-alert>
      </form>
      <form v-else class="identity-form" @submit.prevent="issue">
        <div class="identity-fields">
          <v-select :model-value="kind" :items="kindOptions" :label="$t('personal_zalo_identity_kind')"
            density="compact" variant="outlined" hide-details :disabled="busy || !pairingEnabled"
            class="identity-field" @update:model-value="selectKind" />
          <v-autocomplete v-model="targetId" :items="targetOptions" :label="$t('personal_zalo_identity_person')"
            density="compact" variant="outlined" hide-details :disabled="busy || !pairingEnabled" :loading="loading"
            class="identity-field">
            <template v-if="selectedStaff" #prepend-inner>
              <IdentityAvatar class="me-1" size="24" :name="selectedStaff.person.name" :src="selectedStaff.person.avatar" :customer="kind === 'customer'" />
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps">
                <template #prepend>
                  <IdentityAvatar class="me-3" style="--avatar-size: 32px" :name="item.person.name"
                    :src="item.person.avatar" :customer="kind === 'customer'" />
                </template>
              </v-list-item>
            </template>
          </v-autocomplete>
          <v-btn type="submit" color="primary" :loading="issuing" :disabled="busy || !pairingEnabled || !targetId">
            {{ $t('personal_zalo_identity_issue') }}
          </v-btn>
        </div>
      </form>

      <v-sheet v-if="issued && !quickLink" border rounded="lg" class="pa-3 mt-4" aria-live="polite">
        <div class="d-flex align-start ga-2 mb-2">
          <p class="text-body-2 flex-grow-1">{{ $t('personal_zalo_identity_send', { name: issued.name }) }}</p>
          <v-btn icon="mdi-close" size="small" variant="text"
            :aria-label="$t('personal_zalo_identity_hide')" @click="issued = null" />
        </div>
        <div class="d-flex align-start flex-wrap ga-2">
          <v-text-field :model-value="issued.verification_command" :label="$t('personal_zalo_identity_command')"
            density="compact" variant="outlined" hide-details readonly class="identity-field" />
          <v-btn variant="tonal" prepend-icon="mdi-content-copy" @click="copyCommand">
            {{ $t(copied ? 'personal_zalo_identity_copied' : 'personal_zalo_identity_copy') }}
          </v-btn>
        </div>
        <p class="text-caption text-medium-emphasis mt-2">{{ expiry(issued.expires_at) }}</p>
      </v-sheet>

      <PersonalZaloUnlinkedStaff v-if="!staffZalo && !loading && !loadFailed" :staff="options.staff" :links="links" :disabled="busy" @pick="linkStaff" />

      <ul v-if="links.length" class="identity-list">
        <li v-for="{ link, person, name } in pagedRows" :key="link.id" class="identity-row">
          <IdentityAvatar :name="name" :src="person?.avatar" :customer="link.kind === 'customer'" />
          <div class="identity-name">
            <strong>{{ name }}</strong>
            <span v-if="link.verified_at && link.sender_id">Zalo ID {{ link.sender_id }}</span>
            <span v-else>{{ expiry(link.expires_at) }}</span>
          </div>
          <div class="identity-role">
            <v-icon size="16">{{ link.kind === 'staff' ? 'mdi-badge-account-outline' : 'mdi-account-outline' }}</v-icon>
            {{ $t(link.kind === 'staff' ? 'crm_directory_staff' : 'crm_directory_customer') }}
          </div>
          <span class="identity-status" :class="linkStatus(link)">
            <v-icon size="15">{{ link.verified_at ? 'mdi-check-circle' : 'mdi-clock-outline' }}</v-icon>
            {{ $t(linkStatus(link)) }}
          </span>
          <v-btn size="small" variant="text" color="error" :disabled="busy"
            :aria-label="$t('personal_zalo_identity_revoke_name', { name })"
            @click="confirmRevoke(link, $event)">
            {{ $t('revoke') }}
          </v-btn>
        </li>
      </ul>
      <v-pagination v-if="pageCount > 1" v-model="page" :length="pageCount"
        :total-visible="5" density="compact" class="mt-3" />

      <v-dialog :model-value="Boolean(pendingRevoke)" max-width="440" :aria-label="revokeTitle"
        :persistent="revoking !== ''" @update:model-value="dismissRevoke" @after-leave="restoreFocus">
        <v-card v-if="pendingRevoke" :title="revokeTitle">
          <v-card-text>{{ $t('personal_zalo_identity_revoke_confirm') }}</v-card-text>
          <v-card-actions>
            <v-spacer />
            <v-btn :disabled="revoking !== ''" @click="pendingRevoke = null">{{ $t('cancel') }}</v-btn>
            <v-btn color="error" :loading="revoking !== ''" @click="revoke">{{ $t('revoke') }}</v-btn>
          </v-card-actions>
        </v-card>
      </v-dialog>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import { computed, nextTick, onMounted, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import IdentityAvatar from './IdentityAvatar.vue'
import PersonalZaloUnlinkedStaff from './PersonalZaloUnlinkedStaff.vue'
import type { StaffOption } from './unlinkedStaff'

type IdentityKind = 'staff' | 'customer'
type IdentityOption = { id: string; name: string; avatar?: string; channel_name?: string; customer_code?: string }
type IdentityOptions = { staff: (IdentityOption & StaffOption)[]; customers: IdentityOption[]; pairing_enabled: boolean }
type DirectConversation = { id: string; name: string; sender_id: string }
type GroupSender = { sender_id: string; name: string; group_name?: string }
type ContactSource = 'friend' | 'request_received' | 'request_sent' | 'group_member'
type Contact = { id: string; name: string; avatar?: string; sources: ContactSource[] }
type ContactPage = { contacts: Contact[]; total: number; sources: Partial<Record<ContactSource, string>> }
type ZaloGroup = { id: string; name: string }
// A person to link: a synced 1:1 chat ("c:" + id), a sender seen in a customer
// group ("g:" + Zalo ID), or someone the account itself sees on Zalo without
// any message ("p:" + Zalo ID). evidence is what the server checks again.
type StaffCandidate = {
  key: string
  senderId: string
  name: string
  // Tells people with the same name apart: where the account sees them, and the Zalo ID.
  detail: string
  avatar?: string
  stranger?: boolean
  evidence: Record<string, string>
}
const contactScopes = ['all', 'requests', 'friends', 'group'] as const
type ContactScope = typeof contactScopes[number]
type IdentityLink = {
  id: string
  kind: IdentityKind
  target_id: string
  expires_at: string
  sender_id?: string
  verified_at?: string
}
type IssuedLink = IdentityLink & { verification_command: string; name: string }

const props = defineProps<{
  tenantId: string
  channelId: string
  accountBound: boolean
  channelAllowsPairing: boolean
  // A staff member's own Zalo: no bot runs there, so nobody is missing.
  staffZalo?: boolean
}>()
const { t, locale } = useI18n()
const endpoint = computed(() => `/tenants/${props.tenantId}/channels/${props.channelId}/personal-zalo/identity-links`)
const formId = useId()
const kind = ref<IdentityKind>('staff')
const targetId = ref<string | null>(null)
const options = ref<IdentityOptions>({ staff: [], customers: [], pairing_enabled: false })
const links = ref<IdentityLink[]>([])
const page = ref(1)
const issued = ref<IssuedLink | null>(null)
const quickLink = ref(false)
const approving = ref(false)
const approvalNotice = ref<{ id: string; name: string } | null>(null)
const conversationId = ref<string | null>(null)
const conversationSearch = ref('')
const staffSearch = ref('')
const conversations = ref<StaffCandidate[]>([])
const searching = ref(false)
const conversationError = ref(false)
const conversationRefresh = ref(0)
const scope = ref<ContactScope>('all')
const group = ref<ZaloGroup | null>(null)
const groupSearch = ref('')
const groupOptions = ref<ZaloGroup[]>([])
const loadingGroups = ref(false)
const groupsError = ref(false)
const contactNotice = ref('')
const contactTotal = ref(0)
const contactsShown = ref(0)
let rereadContacts = false
const pendingRevoke = ref<IdentityLink | null>(null)
const loading = ref(false)
const loadFailed = ref(false) // the links or the people on screen may not be all
const issuing = ref(false)
const revoking = ref('')
const error = ref('')
const copied = ref(false)
const sectionHeading = ref<HTMLElement | null>(null)
const linkForm = ref<HTMLElement | null>(null)
let revokeActivator: HTMLElement | null = null

const busy = computed(() => loading.value || issuing.value || approving.value || revoking.value !== '')
const pairingEnabled = computed(() => props.channelAllowsPairing && options.value.pairing_enabled)
const revokeTitle = computed(() => pendingRevoke.value
  ? t('personal_zalo_identity_revoke_name', { name: targetName(pendingRevoke.value.kind, pendingRevoke.value.target_id) })
  : undefined)
const kindOptions = computed(() => [
  { title: t('personal_zalo_identity_staff'), value: 'staff' },
  { title: t('personal_zalo_identity_customer'), value: 'customer' },
])
const targetOptions = computed(() => sourceOptions(kind.value).map((person) => ({
  title: [person.name, person.channel_name || person.customer_code].filter(Boolean).join(' · '),
  value: person.id,
  person,
})))
const conversationOptions = computed(() => conversations.value.map((candidate) => ({
  ...candidate,
  title: [candidate.name, candidate.detail].filter(Boolean).join(' · '),
  value: candidate.key,
})))
const notice = computed(() => scope.value === 'group' && groupsError.value ? 'personal_zalo_identity_contacts_error' : contactNotice.value)
const noPersonText = computed(() => scope.value === 'all' ? 'personal_zalo_identity_no_direct_chat' : 'personal_zalo_identity_no_contact')
const selectedConversation = computed(() => conversationOptions.value.find((item) => item.value === conversationId.value))
const selectedStaff = computed(() => targetOptions.value.find((item) => item.value === targetId.value))
const canApprove = computed(() => selectedConversation.value && selectedStaff.value &&
  (!conversationSearch.value || selectedConversation.value.title === conversationSearch.value) &&
  (!staffSearch.value || selectedStaff.value.title === staffSearch.value))

const rows = computed(() => {
  const profiles = {
    staff: new Map(options.value.staff.map(person => [person.id, person])),
    customer: new Map(options.value.customers.map(person => [person.id, person])),
  }
  return links.value.map(link => {
    const person = profiles[link.kind].get(link.target_id)
    return { link, person, name: person?.name || link.target_id }
  })
})
const pageCount = computed(() => Math.max(1, Math.ceil(rows.value.length / 10)))
const pagedRows = computed(() => rows.value.slice((page.value - 1) * 10, page.value * 10))
watch(pageCount, (count) => { if (page.value > count) page.value = count })

function sourceOptions(identityKind: IdentityKind) {
  return identityKind === 'staff' ? options.value.staff : options.value.customers
}

function targetName(identityKind: IdentityKind, id: string) {
  return sourceOptions(identityKind).find((person) => person.id === id)?.name || id
}

function linkStatus(link: IdentityLink) {
  if (link.verified_at) return 'personal_zalo_identity_verified'
  return Date.parse(link.expires_at) <= Date.now() ? 'personal_zalo_identity_expired' : 'personal_zalo_identity_pending'
}

function expiry(value: string) {
  return t('personal_zalo_identity_expiry', {
    time: new Intl.DateTimeFormat(locale.value, { dateStyle: 'short', timeStyle: 'short' }).format(new Date(value)),
  })
}

function selectKind(value: IdentityKind) {
  kind.value = value
  targetId.value = null
  staffSearch.value = ''
}

function clearPerson() {
  conversationId.value = null
  conversationSearch.value = ''
  conversations.value = []
}

function selectScope(value: ContactScope) {
  scope.value = value
  group.value = null
  groupSearch.value = ''
  clearPerson()
}

function selectGroup(value: ZaloGroup | null) {
  group.value = value
  clearPerson()
}

function refreshAll() {
  // Only this button asks Zalo again. Everything else can use the recent list.
  rereadContacts = true
  return refresh()
}

function toggleQuickLink() {
  quickLink.value = !quickLink.value
  selectKind('staff')
  selectScope('all')
  approvalNotice.value = null
  error.value = ''
}

// Opens the link form for a person of the "not linked yet" list. Who they are
// on Zalo is still picked by hand: names alone do not prove it.
async function linkStaff(id: string) {
  if (busy.value) return
  if (quickLink.value) {
    selectKind('staff')
    // The chat picked before is somebody else's.
    conversationId.value = null
    conversationSearch.value = ''
  } else {
    toggleQuickLink()
  }
  targetId.value = id
  await nextTick()
  linkForm.value?.focus()
}

async function refresh() {
  if (!props.accountBound || loading.value) return
  loading.value = true
  loadFailed.value = false
  error.value = ''
  conversationRefresh.value++
  const [linksResult, optionsResult] = await Promise.allSettled([
    api.get<IdentityLink[]>(endpoint.value),
    api.get<IdentityOptions>(`${endpoint.value}/options`),
  ])
  try {
    if (linksResult.status === 'fulfilled') {
      links.value = linksResult.value.data || []
    }
    if (optionsResult.status === 'fulfilled') {
      const nextOptions = optionsResult.value.data
      options.value = { ...nextOptions, staff: nextOptions.staff || [], customers: nextOptions.customers || [] }
      // Codes need Chatbot auto-reply (off under Internbot); linking works always.
      if (!pairingEnabled.value && !quickLink.value) {
        quickLink.value = true
        selectKind('staff')
      }
    } else {
      options.value = { staff: [], customers: [], pairing_enabled: false }
    }
    if (issued.value && !links.value.some((link) => link.id === issued.value?.id && !link.verified_at && Date.parse(link.expires_at) > Date.now())) {
      issued.value = null
    }
    if (linksResult.status === 'rejected' || optionsResult.status === 'rejected') {
      loadFailed.value = true
      error.value = 'personal_zalo_identity_load_error'
    }
  } catch {
    options.value = { staff: [], customers: [], pairing_enabled: false }
    loadFailed.value = true
    error.value = 'personal_zalo_identity_load_error'
  } finally {
    loading.value = false
  }
}

watch([quickLink, conversationSearch, conversationRefresh, scope, group], ([open, search], previous, onCleanup) => {
  searching.value = false
  conversationError.value = false
  if (!open) return
  const selected = selectedConversation.value
  const selectedLabel = selected?.title === search
  const refreshRequested = previous && previous[2] !== conversationRefresh.value
  if (selected && search && !selectedLabel) conversationId.value = null
  if (selectedLabel && !refreshRequested) return
  if (!conversationId.value) conversations.value = []
  contactNotice.value = ''
  contactTotal.value = contactsShown.value = 0
  if (scope.value === 'group' && !group.value) return

  const controller = new AbortController()
  searching.value = true
  const timer = setTimeout(async () => {
    try {
      const q = selectedLabel ? '' : search
      let messaged: StaffCandidate[] = []
      let contacts: StaffCandidate[] = []
      const show = () => {
        if (controller.signal.aborted) return
        const known = new Set(messaged.map((candidate) => candidate.senderId))
        const data = [...messaged, ...contacts.filter((candidate) => !known.has(candidate.senderId))]
        const retained = conversations.value.find((candidate) => candidate.key === conversationId.value)
        conversations.value = retained && !data.some((candidate) => candidate.key === retained.key) ? [retained, ...data] : data
      }
      // Reading Zalo can take seconds. Whoever has written shows up without waiting for it.
      await Promise.all([
        scope.value === 'all' && loadMessagedPeople(q, controller.signal).then((people) => { messaged = people; show() }),
        loadContacts(q, controller.signal).then((people) => { contacts = people; show() }),
      ])
    } catch {
      if (!controller.signal.aborted) conversationError.value = true
    } finally {
      if (!controller.signal.aborted) searching.value = false
    }
  }, search && !selectedLabel ? 250 : 0)
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })
})

// People with a synced message: 1:1 chats, then senders seen only in groups.
async function loadMessagedPeople(q: string, signal: AbortSignal): Promise<StaffCandidate[]> {
  const request = { params: { q }, signal }
  const [direct, groups] = await Promise.allSettled([
    api.get<DirectConversation[]>(`${endpoint.value}/direct-conversations`, request),
    api.get<GroupSender[]>(`${endpoint.value}/group-senders`, request),
  ])
  if (signal.aborted) return []
  if (direct.status === 'rejected' || groups.status === 'rejected') conversationError.value = true
  const directChats = direct.status === 'fulfilled' ? direct.value.data || [] : []
  const directSenders = new Set(directChats.map((chat) => chat.sender_id))
  return [
    ...directChats.map((chat) => ({
      key: `c:${chat.id}`,
      senderId: chat.sender_id,
      name: chat.name,
      detail: chat.sender_id,
      evidence: { conversation_id: chat.id },
    })),
    ...(groups.status === 'fulfilled' ? groups.value.data || [] : [])
      .filter((sender) => !directSenders.has(sender.sender_id))
      .map((sender) => ({
        key: `g:${sender.sender_id}`,
        senderId: sender.sender_id,
        name: sender.name,
        detail: [sender.group_name ? t('personal_zalo_identity_in_group', { group: sender.group_name }) : '',
          sender.sender_id].filter(Boolean).join(' · '),
        evidence: { group_sender_id: sender.sender_id },
      })),
  ]
}

// People the Zalo account sees on its own. Losing this list only costs a
// notice: whoever has already written can still be linked.
async function loadContacts(q: string, signal: AbortSignal): Promise<StaffCandidate[]> {
  const selectedGroup = group.value
  try {
    const { data } = await api.get<ContactPage>(`${endpoint.value}/contacts`, { signal, params: {
      q,
      ...(selectedGroup ? { group_id: selectedGroup.id } : scope.value !== 'all' && { scope: scope.value }),
      ...(rereadContacts && { refresh: true }),
    } })
    if (signal.aborted) return []
    rereadContacts = false
    const contacts = data.contacts || []
    contactTotal.value = data.total || 0
    contactsShown.value = contacts.length
    const states = Object.values(data.sources || {})
    if (states.includes('partial')) contactNotice.value = 'personal_zalo_identity_group_partial'
    if (states.includes('unavailable')) contactNotice.value = 'personal_zalo_identity_contacts_partial'
    return contacts.map((contact) => {
      const known = contact.sources.find((source) => source === 'friend' || source === 'group_member')
      return {
        key: `p:${contact.id}`,
        senderId: contact.id,
        name: contact.name,
        detail: `${selectedGroup
          ? t('personal_zalo_identity_in_group', { group: selectedGroup.name })
          : t(`personal_zalo_identity_source_${known || contact.sources[0]}`)} · ${contact.id}`,
        avatar: contact.avatar,
        stranger: !known,
        evidence: { contact_id: contact.id, ...(selectedGroup && { contact_group_id: selectedGroup.id }) },
      }
    })
  } catch {
    if (!signal.aborted) {
      contactNotice.value = selectedGroup ? 'personal_zalo_identity_group_error' : 'personal_zalo_identity_contacts_error'
    }
    return []
  }
}

watch([scope, groupSearch, conversationRefresh], ([current, search], _previous, onCleanup) => {
  if (current !== 'group' || (group.value && group.value.name === search)) return
  const controller = new AbortController()
  loadingGroups.value = true
  const timer = setTimeout(async () => {
    try {
      const { data } = await api.get<{ items: ZaloGroup[]; status: string }>(
        `/tenants/${props.tenantId}/channels/${props.channelId}/personal-zalo/groups`,
        { params: { q: search, limit: 50 }, signal: controller.signal })
      if (controller.signal.aborted) return
      groupOptions.value = (data.items || []).map(({ id, name }) => ({ id, name: name || id }))
      groupsError.value = data.status !== 'ready'
    } catch {
      if (controller.signal.aborted) return
      groupOptions.value = []
      groupsError.value = true
    } finally {
      if (!controller.signal.aborted) loadingGroups.value = false
    }
  }, search ? 250 : 0)
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
    loadingGroups.value = false
  })
})

watch(staffSearch, (search) => {
  if (quickLink.value && search && selectedStaff.value && selectedStaff.value.title !== search) {
    targetId.value = null
  }
})

async function approve() {
  const person = selectedConversation.value
  if (!props.accountBound || !quickLink.value || busy.value || !canApprove.value || !person || !targetId.value) return
  approving.value = true
  error.value = ''
  approvalNotice.value = null
  const name = targetName(kind.value, targetId.value)
  try {
    const { data: link } = await api.post<IdentityLink>(`${endpoint.value}/approve-${kind.value}`, {
      ...person.evidence,
      target_id: targetId.value,
    })
    links.value = [link, ...links.value.filter((existing) => existing.id !== link.id)]
    if (issued.value?.id === link.id) issued.value = null
    approvalNotice.value = { id: link.id, name }
    conversationId.value = null
    conversationSearch.value = ''
    staffSearch.value = ''
    targetId.value = null
  } catch (err) {
    const code = isAxiosError(err) ? err.response?.data?.error : ''
    if ([
      'personal_zalo_identity_conversation_not_found',
      'personal_zalo_identity_target_not_found',
      'personal_zalo_staff_approval_conflict',
      'personal_zalo_identity_sender_is_staff',
      'personal_zalo_account_not_connected',
      'personal_zalo_contacts_unavailable',
    ].includes(code)) {
      error.value = code
    } else {
      error.value = 'personal_zalo_identity_approve_error'
    }
  } finally {
    approving.value = false
  }
}

async function issue() {
  if (!props.accountBound || !pairingEnabled.value || busy.value || !targetId.value) return
  issuing.value = true
  error.value = ''
  const name = targetName(kind.value, targetId.value)
  try {
    const { data } = await api.post<Omit<IssuedLink, 'name'>>(endpoint.value, { kind: kind.value, target_id: targetId.value })
    const { verification_command, ...link } = data
    issued.value = { ...link, verification_command, name }
    links.value = [link, ...links.value.filter((existing) => existing.kind !== link.kind || existing.target_id !== link.target_id)]
    targetId.value = null
    copied.value = false
  } catch (err) {
    const code = isAxiosError(err) ? err.response?.data?.error : ''
    if (code === 'personal_zalo_pairing_disabled') {
      options.value.pairing_enabled = false
      error.value = 'personal_zalo_identity_pairing_disabled'
    } else if (code === 'personal_zalo_account_not_bound') {
      error.value = 'personal_zalo_identity_connect_first'
    } else if (code === 'personal_zalo_identity_link_exists') {
      error.value = code
    } else {
      error.value = 'personal_zalo_identity_issue_error'
    }
  } finally {
    issuing.value = false
  }
}

async function copyCommand() {
  if (!issued.value) return
  if (Date.parse(issued.value.expires_at) <= Date.now()) {
    issued.value = null
    error.value = 'personal_zalo_identity_expired'
    return
  }
  try {
    await navigator.clipboard.writeText(issued.value.verification_command)
    copied.value = true
  } catch {
    error.value = 'personal_zalo_identity_copy_error'
  }
}

function dismissRevoke(open: boolean) {
  if (!open && !revoking.value) pendingRevoke.value = null
}

function confirmRevoke(link: IdentityLink, event: MouseEvent) {
  revokeActivator = event.currentTarget instanceof HTMLElement ? event.currentTarget : null
  pendingRevoke.value = link
}

function restoreFocus() {
  const target = revokeActivator?.isConnected ? revokeActivator : sectionHeading.value
  target?.focus({ preventScroll: true })
  revokeActivator = null
}

async function revoke() {
  if (busy.value || !pendingRevoke.value) return
  const linkId = pendingRevoke.value.id
  revoking.value = linkId
  error.value = ''
  try {
    await api.delete(`${endpoint.value}/${linkId}`)
    links.value = links.value.filter((link) => link.id !== linkId)
    if (issued.value?.id === linkId) issued.value = null
  } catch {
    error.value = 'personal_zalo_identity_revoke_error'
  } finally {
    pendingRevoke.value = null
    revoking.value = ''
  }
}

watch(() => props.channelAllowsPairing, refresh)
onMounted(refresh)
</script>

<style scoped>
.identity-panel { container-type: inline-size; padding: 20px; }
.identity-header, .identity-heading, .identity-actions, .identity-role, .identity-status {
  display: flex;
  align-items: center;
  gap: 6px;
}
.identity-header { flex-wrap: wrap; justify-content: space-between; gap: 12px; }
.identity-heading { margin: 0; font-size: 1.05rem; line-height: 1.4; gap: 12px; }
.identity-heading .identity-icon {
  flex: none;
  width: 36px;
  height: 36px;
  border-radius: 11px;
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), .09);
}
.identity-description, .identity-role, .identity-name span {
  color: var(--cqa-muted);
  font-size: .8125rem;
  line-height: 1.5;
}
.identity-description { margin: 12px 0 16px; }
.identity-form { background: var(--cqa-tint); padding: 16px; border-radius: 12px; scroll-margin-top: 80px; }
.identity-form:focus { outline: 2px solid rgba(var(--v-theme-primary), .5); }
.identity-fields { display: grid; align-items: center; grid-template-columns: 1fr 1.5fr auto; gap: 12px; }
.identity-choice { display: flex; align-items: center; flex-wrap: wrap; gap: 0 10px; margin-bottom: 6px; }
.identity-choice-label { font-size: .8125rem; color: var(--cqa-muted); min-width: 5.5rem; }
.identity-group { margin-bottom: 12px; }
.identity-field { flex: 1 1 14rem; min-width: 0; }
.identity-fields :deep(.v-field), .identity-group :deep(.v-field) { background: rgb(var(--v-theme-surface)); }
.identity-fields :deep(.v-btn) { min-height: 40px; }
.identity-list { margin: 12px 0 0; padding: 0; }
.identity-row {
  display: grid;
  grid-template-columns: auto minmax(0, 2fr) minmax(118px, 1fr) minmax(130px, .75fr) auto;
  gap: 6px 12px;
  align-items: center;
  padding: 12px 4px;
}
.identity-row + .identity-row { border-top: 1px solid var(--cqa-line); }
.identity-row:last-child { padding-bottom: 0; }
.identity-name { display: grid; gap: 2px; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.identity-name strong { font-weight: 620; font-size: .9375rem; }
.identity-status {
  justify-self: start;
  border-radius: 24px;
  padding: 4px 10px;
  font-weight: 550;
  font-size: .75rem;
  background: var(--cqa-tint);
  color: var(--cqa-muted);
}
.personal_zalo_identity_verified { color: #067451; background: #def8ee; }
.personal_zalo_identity_pending { color: #865005; background: #fff1cf; }
.v-theme--dark .personal_zalo_identity_verified { color: #80eac4; background: #164538; }
.v-theme--dark .personal_zalo_identity_pending { color: #ffdb85; background: #513b1c; }
@container (max-width: 710px) {
  .identity-fields { grid-template-columns: minmax(0, 1fr); }
  .identity-row { grid-template-columns: auto 1fr auto; }
  .identity-role { grid-column: 2; grid-row: 2; }
  .identity-row :deep(.v-btn) { grid-column: 3; justify-self: end; }
}
@container (max-width: 470px) {
  .identity-row { grid-template-columns: auto minmax(0, 1fr) auto; padding-inline: 0; gap: 8px; }
  .identity-name { grid-column: 2 / -1; }
  .identity-role { grid-column: 2 / -1; }
  .identity-status { grid-column: 1 / 3; }
  .identity-actions { flex-wrap: wrap; }
  .identity-form { padding: 12px; }
}
</style>
