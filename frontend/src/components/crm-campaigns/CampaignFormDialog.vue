<template>
  <v-dialog v-model="open" max-width="860" scrollable persistent>
    <v-card>
      <v-card-title class="d-flex align-center py-3">
        <v-icon color="primary" class="mr-2">mdi-bullhorn-outline</v-icon>
        {{ form.id ? $t('campaign_edit') : $t('campaign_create') }}
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :disabled="!!saving" @click="close" />
      </v-card-title>
      <v-divider />

      <v-card-text style="max-height: 72vh">
        <v-stepper v-model="step" :items="stepLabels" hide-actions flat class="campaign-stepper">
          <!-- Step 1: General -->
          <template #item.1>
            <v-form ref="form1Ref" class="pt-2">
              <v-select
                v-model="campaignKind"
                :items="campaignKinds"
                item-title="title"
                item-value="value"
                :label="$t('campaign_kind')"
                :disabled="!!form.id"
                variant="outlined"
                density="comfortable"
                class="mb-1"
              />
              <v-text-field
                v-model="form.name"
                :label="$t('campaign_name') + ' *'"
                variant="outlined"
                density="comfortable"
                :rules="[v => !!(v && v.trim()) || $t('required')]"
                class="mb-1"
              />
              <v-text-field
                v-model="form.description"
                :label="$t('campaign_desc')"
                variant="outlined"
                density="comfortable"
                class="mb-1"
              />
              <ChannelSelect
                v-if="!isInternalDelivery"
                v-model="form.channelId"
                :items="channelOptions"
                item-title="name"
                item-value="id"
                :label="$t('campaign_channel') + ' *'"
                variant="outlined"
                density="comfortable"
                :rules="[(v: unknown) => !!v || $t('required')]"
                :hint="form.debt ? $t('campaign_debt_channel_hint') : form.offer ? $t('campaign_offer_channel_hint') : undefined"
                :persistent-hint="!!form.debt || !!form.offer"
              />
            </v-form>
          </template>

          <!-- Step 2: Message -->
          <template #item.2>
            <v-form ref="form2Ref" class="pt-2">
              <CampaignDebtFields v-if="form.debt" v-model="form.debt" />
              <template v-else>
                <CampaignOfferFields v-if="form.offer" v-model="form.offer" />
                <MessageComposer
                  ref="composerRef"
                  v-model="form.message"
                  :groups="groups"
                  :media-only="!!form.offer"
                  :text-only="!!form.followUp"
                  :no-mentions="personalChannel"
                />
                <v-alert v-if="personalChannel && !form.offer && !form.debt && !form.followUp" variant="tonal" color="info" density="compact" class="mt-3 text-body-2">
                  {{ $t('campaign_broadcast_personal_hint') }}
                </v-alert>
                <v-alert v-if="form.followUp" variant="tonal" color="primary" density="compact" class="mt-3 text-body-2">
                  {{ $t('campaign_follow_up_message_hint', { variables: followUpVariables(form.followUp.trigger).join(', ') }) }}
                </v-alert>
              </template>
            </v-form>
          </template>

          <!-- Step 3: Schedule & segments -->
          <template #item.3>
            <v-form ref="form3Ref" class="pt-2">
              <template v-if="form.followUp">
                <CampaignFollowUpFields
                  v-model="form.followUp"
                  :message-text="form.message.text"
                  class="mb-5"
                />
                <template v-if="isInternalDelivery">
                  <v-select
                    v-model="internalChannelId"
                    :items="internalOptions"
                    item-title="name"
                    item-value="id"
                    :label="$t('campaign_channel') + ' *'"
                    :hint="$t('campaign_follow_up_internal_channel_hint')"
                    persistent-hint
                    variant="outlined"
                    density="comfortable"
                    :rules="[v => !!v || $t('required')]"
                    :loading="internalOptionsLoading"
                    :disabled="internalOptionsLoading"
                    :no-data-text="$t('campaign_follow_up_internal_no_channels')"
                  />
                  <v-select
                    v-model="internalGroupId"
                    :items="internalGroups"
                    item-title="name"
                    item-value="id"
                    :label="$t(requiresInternalGroupConfirmation ? 'campaign_follow_up_personal_group' : 'campaign_follow_up_internal_group') + ' *'"
                    :hint="$t(requiresInternalGroupConfirmation ? 'campaign_follow_up_personal_group_hint' : 'campaign_follow_up_internal_group_hint')"
                    persistent-hint
                    variant="outlined"
                    density="comfortable"
                    prepend-inner-icon="mdi-account-group"
                    :rules="[v => !!v || $t('campaign_follow_up_internal_group_required')]"
                    :disabled="!selectedInternalChannel || internalOptionsLoading"
                    :no-data-text="$t('campaign_follow_up_internal_no_groups')"
                  />
                  <v-checkbox
                    v-if="requiresInternalGroupConfirmation && internalGroupId"
                    v-model="internalGroupConfirmed"
                    :label="$t('campaign_follow_up_internal_group_confirm')"
                    :rules="[v => v || $t('campaign_follow_up_internal_group_confirm_required')]"
                    density="comfortable"
                  />
                  <v-alert
                    v-if="internalOptionsError"
                    type="error"
                    variant="tonal"
                    density="compact"
                    class="mt-3 text-body-2"
                  >
                    {{ $t('campaign_follow_up_internal_options_error') }}
                    <v-btn variant="text" size="small" @click="internalOptionsRevision++">{{ $t('retry') }}</v-btn>
                  </v-alert>
                </template>
                <v-autocomplete
                  v-else
                  v-model="followUpGroupIds"
                  :items="scheduleGroups"
                  item-title="name"
                  item-value="id"
                  :label="$t('campaign_follow_up_audience')"
                  :hint="$t('campaign_follow_up_audience_hint')"
                  persistent-hint
                  multiple
                  chips
                  closable-chips
                  variant="outlined"
                  density="comfortable"
                  prepend-inner-icon="mdi-account-multiple"
                  :no-data-text="$t('campaign_follow_up_no_groups')"
                />
                <v-alert v-if="!isInternalDelivery && followUpGroupIds.length === 0" type="info" variant="tonal" density="compact" class="mt-3 text-body-2">
                  {{ $t('campaign_follow_up_all_groups') }}
                </v-alert>
              </template>
              <template v-else>
              <CampaignOfferPreview
                v-if="form.offer"
                :offer="form.offer"
                :groups="groups"
                :preferred-group-id="preferredOfferPreviewGroupId"
                :channel-id="form.channelId"
                :link="form.message.link"
                :disabled="!!saving"
                class="mb-4"
              />
              <p class="text-caption text-grey-darken-1 mb-3">{{ $t('campaign_schedule_hint') }}</p>
              <v-alert v-if="form.offer" type="info" variant="tonal" density="compact" class="mb-3 text-body-2">
                {{ $t('campaign_offer_schedule_hint') }}
              </v-alert>
              <v-alert v-if="form.debt" type="info" variant="tonal" density="compact" class="mb-3 text-body-2">
                {{ $t('campaign_debt_schedule_hint') }}
              </v-alert>

              <SegmentScheduleRow
                v-for="(seg, i) in form.segments"
                :key="seg.id"
                v-model="form.segments[i]"
                :index="i"
                :groups="scheduleGroups"
                :offer-mode="!!form.offer || !!form.debt"
                :no-groups-text="form.debt ? $t('campaign_debt_no_groups') : undefined"
                @remove="removeSegment(i)"
              />

              <v-alert
                v-if="form.segments.length === 0"
                type="info"
                variant="tonal"
                density="compact"
                class="mb-3 text-body-2"
              >
                {{ $t('campaign_no_segment') }}
              </v-alert>

              <v-btn
                variant="tonal"
                color="primary"
                prepend-icon="mdi-plus"
                size="small"
                @click="addSegment"
              >
                {{ $t('campaign_add_segment') }}
              </v-btn>
              <v-btn
                v-if="form.debt"
                variant="text"
                color="primary"
                prepend-icon="mdi-account-multiple-plus"
                size="small"
                class="ml-2"
                :disabled="missingDebtGroups.length === 0"
                @click="addAllDebtGroups"
              >
                {{ $t('campaign_debt_add_all_groups', { count: missingDebtGroups.length }) }}
              </v-btn>
              </template>
            </v-form>
          </template>
        </v-stepper>
      </v-card-text>

      <v-divider />
      <v-card-actions class="py-3 px-4">
        <v-btn
          v-if="step > 1"
          variant="text"
          prepend-icon="mdi-chevron-left"
          :disabled="!!saving"
          @click="step--"
        >
          {{ $t('back') }}
        </v-btn>
        <v-spacer />
        <v-btn variant="text" :disabled="!!saving" @click="close">{{ $t('cancel') }}</v-btn>
        <v-btn v-if="step < 3" color="primary" append-icon="mdi-chevron-right" @click="next">
          {{ $t('next') }}
        </v-btn>
        <template v-else>
          <v-btn variant="tonal" color="blue-grey" :loading="saving === 'draft'" :disabled="saving === 'active'" @click="submit('draft')">
            {{ $t('campaign_save_draft') }}
          </v-btn>
          <v-btn color="primary" :loading="saving === 'active'" :disabled="saving === 'draft'" @click="submit('active')">
            {{ $t('campaign_activate') }}
          </v-btn>
        </template>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { isAxiosError } from 'axios'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ChannelSelect from '../channels/ChannelSelect.vue'
import CampaignDebtFields from './CampaignDebtFields.vue'
import CampaignFollowUpFields from './CampaignFollowUpFields.vue'
import { followUpVariables } from './followUpOptions'
import CampaignOfferFields from './CampaignOfferFields.vue'
import CampaignOfferPreview from './CampaignOfferPreview.vue'
import MessageComposer from './MessageComposer.vue'
import SegmentScheduleRow from './SegmentScheduleRow.vue'
import { getCampaignInternalDeliveryOptions, saveCampaign, setCampaignStatus } from './campaignsApi'
import type { Campaign, CampaignChannelOption, CampaignDebt, CampaignFollowUp, CampaignFormState, CampaignGroupOption, CampaignInternalDeliveryChannel, CampaignSegment } from './types'

const { t, te } = useI18n()

const props = defineProps<{
  modelValue: boolean
  groups: CampaignGroupOption[]
  channels: CampaignChannelOption[]
  editing?: Campaign | null
}>()

const emit = defineEmits<{
  'update:modelValue': [boolean]
  // Second arg is an optional i18n warning key (e.g. saved but channel disabled),
  // letting the parent show a warning toast instead of the default success one.
  saved: [Campaign, string?]
  error: [string]
}>()

const open = ref(props.modelValue)
watch(() => props.modelValue, (v) => { open.value = v; if (v) resetForm() })
watch(open, (v) => emit('update:modelValue', v))

const step = ref(1)
const form1Ref = ref<any>(null)
const form2Ref = ref<any>(null)
const form3Ref = ref<any>(null)
const composerRef = ref<{ commit: () => Promise<void> } | null>(null)
const saving = ref<false | 'draft' | 'active'>(false)
const internalOptions = ref<CampaignInternalDeliveryChannel[]>([])
const internalOptionsLoading = ref(false)
const internalOptionsError = ref(false)
const internalOptionsRevision = ref(0)

const stepLabels = computed(() => [
  t('campaign_section_general'),
  t(form.value.debt ? 'campaign_debt_section' : form.value.offer ? 'campaign_offer_section' : 'campaign_section_message'),
  t(form.value.followUp ? 'campaign_follow_up_section' : 'campaign_section_schedule'),
])

function emptyForm(): CampaignFormState {
  return {
    name: '',
    description: '',
    channelId: props.channels[0]?.id ?? '',
    message: {
      text: '',
      link: undefined,
      images: [],
      reminderText: undefined,
      mentionPlacement: 'prefix',
      mentionGreeting: undefined,
      mentionMode: 'none',
      mentionUserIds: [],
      mentionGroupId: undefined,
    },
    segments: [],
  }
}

const form = ref<CampaignFormState>(emptyForm())
const campaignKinds = computed(() => [
  { value: 'broadcast', title: t('campaign_kind_broadcast') },
  { value: 'offer', title: t('campaign_kind_offer') },
  { value: 'debt', title: t('campaign_kind_debt') },
  { value: 'follow_up', title: t('campaign_kind_follow_up') },
])
type CampaignKind = 'broadcast' | 'offer' | 'debt' | 'follow_up'
function defaultDebt(): CampaignDebt {
  return {
    upcomingEnabled: true,
    upcomingDays: 3,
    dueEnabled: true,
    overdueEnabled: true,
    overdueMaxReminders: 3,
    overdueWindowDays: 7,
    upcomingTemplate: '',
    dueTemplate: '',
    overdueTemplate: '',
  }
}
function defaultFollowUp(): CampaignFollowUp {
  return {
    trigger: 'delivery_completed',
    days: 2,
    time: '09:00',
  }
}
const campaignKind = computed<CampaignKind>({
  get: () => form.value.followUp ? 'follow_up' : form.value.debt ? 'debt' : form.value.offer ? 'offer' : 'broadcast',
  set: (kind) => {
    if (kind === campaignKind.value) return
    const wasFollowUp = !!form.value.followUp
    form.value.offer = kind === 'offer' ? {
      sku: '',
      historyMonths: 12,
      greetingTemplate: t('campaign_offer_default_greeting'),
      prompt: t('campaign_offer_default_prompt'),
      sourceType: 'manual',
      maxReminders: 0,
    } : undefined
    form.value.debt = kind === 'debt' ? defaultDebt() : undefined
    form.value.followUp = kind === 'follow_up' ? defaultFollowUp() : undefined
    if (kind === 'follow_up' && !form.value.message.text.trim()) {
      form.value.message.text = t('campaign_follow_up_default_message')
    }
    if (!channelOptions.value.some((channel) => channel.id === form.value.channelId)) {
      form.value.channelId = channelOptions.value[0]?.id ?? ''
    }
    if (kind === 'follow_up') {
      form.value.segments = []
    } else if (wasFollowUp) {
      form.value.segments = [newSegment()]
    } else {
      form.value.segments = form.value.segments.map((segment) => ({
        ...segment,
        scheduleKind: kind === 'offer' ? 'once' : 'recurring',
      }))
    }
  },
})
// Every campaign kind can go through Zalo OA or a personal Zalo account.
const isInternalDelivery = computed(() => form.value.followUp?.trigger === 'delivery_created')
const channelOptions = computed(() => props.channels.map(channel => ({ ...channel, channel_type: channel.channelType })))
const selectedChannel = computed(() => channelOptions.value.find((channel) => channel.id === form.value.channelId))
const personalChannel = computed(() => selectedChannel.value?.channelType === 'personal_zalo_import')
const selectedInternalChannel = computed(() => internalOptions.value.find((channel) => channel.id === form.value.channelId))
const internalGroups = computed(() => selectedInternalChannel.value?.groups ?? [])
const requiresInternalGroupConfirmation = computed(() => selectedInternalChannel.value?.channelType === 'personal_zalo_import')
const internalChannelId = computed({
  get: () => selectedInternalChannel.value?.id ?? '',
  set: (id: string) => {
    if (id === form.value.channelId) return
    form.value.channelId = id
    internalGroupId.value = ''
  },
})
const internalGroupId = computed({
  get: () => form.value.followUp?.internalGroupId ?? '',
  set: (id: string) => {
    if (form.value.followUp) {
      form.value.followUp = { ...form.value.followUp, internalGroupId: id || undefined, internalGroupConfirmed: undefined }
    }
  },
})
const internalGroupConfirmed = computed({
  get: () => form.value.followUp?.internalGroupConfirmed === true,
  set: (confirmed: boolean) => {
    if (form.value.followUp) form.value.followUp = { ...form.value.followUp, internalGroupConfirmed: confirmed || undefined }
  },
})
const scheduleGroups = computed(() => {
  if (form.value.followUp) {
    return props.groups.filter((group) => group.zaloGroupId && (group.customerCodes?.length ?? 0) > 0 &&
      group.channelId === form.value.channelId)
  }
  if (form.value.debt) {
    const personal = selectedChannel.value?.channelType === 'personal_zalo_import'
    return props.groups.filter((group) => group.zaloGroupId && (group.customerCodes?.length ?? 0) > 0 &&
      (group.channelId === form.value.channelId || (!personal && !group.channelId)))
  }
  if (!form.value.offer) {
    // A personal Zalo account reaches only its own groups, found by mã KH.
    if (!personalChannel.value) return props.groups
    return props.groups.filter((group) => group.zaloGroupId && (group.customerCodes?.length ?? 0) > 0 &&
      group.channelId === form.value.channelId)
  }
  // A personal Zalo account only reaches the groups synced from it.
  const personal = selectedChannel.value?.channelType === 'personal_zalo_import'
  return props.groups.filter((group) => group.zaloGroupId &&
    (group.channelId === form.value.channelId || (!personal && !group.channelId)))
})
const followUpGroupIds = computed<string[]>({
  get: () => form.value.segments.map((segment) => segment.groupId).filter(Boolean),
  set: (ids) => {
    form.value.segments = ids.map((id) => {
      const group = scheduleGroups.value.find((item) => item.id === id)
      return {
        id: form.value.segments.find((segment) => segment.groupId === id)?.id ?? `seg_${Math.random().toString(36).slice(2, 9)}`,
        groupId: id,
        groupName: group?.name ?? '',
        scheduleKind: 'event',
        mentionMode: 'none',
        mentionUserIds: [],
      }
    })
  },
})
watch(isInternalDelivery, (internal) => {
  if (!open.value || !form.value.followUp) return
  const formerDefault = t(internal ? 'campaign_follow_up_default_message' : 'campaign_follow_up_internal_default_message')
  if (!form.value.message.text.trim() || form.value.message.text === formerDefault) {
    form.value.message.text = t(internal ? 'campaign_follow_up_internal_default_message' : 'campaign_follow_up_default_message')
  }
  if (internal) form.value.segments = []
})
watch([open, isInternalDelivery, internalOptionsRevision], async ([dialogOpen, internal], _, onCleanup) => {
  internalOptions.value = []
  internalOptionsError.value = false
  internalOptionsLoading.value = dialogOpen && internal
  if (!dialogOpen || !internal) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const { channels } = await getCampaignInternalDeliveryOptions(controller.signal)
    if (controller.signal.aborted || !open.value || !isInternalDelivery.value) return
    internalOptions.value = channels
    if (!selectedInternalChannel.value) {
      internalChannelId.value = channels.length === 1 ? channels[0]!.id : ''
    } else if (internalGroupId.value && !internalGroups.value.some((group) => group.id === internalGroupId.value)) {
      internalGroupId.value = ''
    }
  } catch {
    if (!controller.signal.aborted) internalOptionsError.value = true
  } finally {
    if (!controller.signal.aborted) internalOptionsLoading.value = false
  }
})
const missingDebtGroups = computed(() => scheduleGroups.value
  .filter((group) => !form.value.segments.some((segment) => segment.groupId === group.id)))

function addAllDebtGroups() {
  const template = form.value.segments[form.value.segments.length - 1]
  const added = missingDebtGroups.value.map((group) => ({
    ...newSegment(),
    groupId: group.id,
    groupName: group.name,
    scheduleKind: template?.scheduleKind ?? 'recurring',
    cron: template?.cron ?? '0 9 * * *',
    runAt: template?.runAt,
  }))
  const kept = form.value.segments.filter((segment) => segment.groupId)
  form.value = { ...form.value, segments: [...kept, ...added] }
}
const preferredOfferPreviewGroupId = computed(() => form.value.segments
  .find((segment) => scheduleGroups.value.some((group) => group.id === segment.groupId))?.groupId,
)

function newSegment(): CampaignSegment {
  return {
    id: `seg_${Math.random().toString(36).slice(2, 9)}`,
    groupId: '',
    groupName: '',
    scheduleKind: form.value.followUp ? 'event' : form.value.offer ? 'once' : 'recurring',
    cron: '0 9 * * *',
    mentionMode: 'none',
    mentionUserIds: [],
  }
}

function resetForm() {
  step.value = 1
  if (props.editing) {
    // Tag is stored per-segment on the backend but edited campaign-level now, so
    // reconstruct the message-level tag state from the segments (first segment
    // wins; the group holding selected members is preferred for re-loading names).
    const segs = props.editing.segments
    const tagSeg = segs.find((s) => (s.mentionUserIds?.length ?? 0) > 0) ?? segs[0]
    // Deep-ish clone so edits stay local until saved.
    form.value = {
      id: props.editing.id,
      name: props.editing.name,
      description: props.editing.description ?? '',
      channelId: props.editing.channelId,
      offer: props.editing.offer ? { ...props.editing.offer } : undefined,
      debt: props.editing.debt ? { ...props.editing.debt } : undefined,
      followUp: props.editing.followUp ? { ...props.editing.followUp } : undefined,
      message: {
        ...props.editing.message,
        mentionMode: tagSeg?.mentionMode ?? 'none',
        mentionUserIds: tagSeg?.mentionUserIds ?? [],
        mentionGroupId: tagSeg?.groupId || undefined,
      },
      segments: segs.map((s) => ({ ...s })),
    }
  } else {
    form.value = emptyForm()
    form.value.segments = [newSegment()]
  }
}

function addSegment() {
  form.value = { ...form.value, segments: [...form.value.segments, newSegment()] }
}

function removeSegment(i: number) {
  form.value = {
    ...form.value,
    segments: form.value.segments.filter((_, idx) => idx !== i),
  }
}

// Validate the current step before advancing; gate forward navigation only.
async function next() {
  if (step.value === 1) {
    const { valid } = (await form1Ref.value?.validate()) || { valid: false }
    if (valid) step.value = 2
    return
  }
  if (step.value === 2) {
    const { valid } = (await form2Ref.value?.validate()) || { valid: false }
    // Fallback guard in case the composer's required rule is absent.
    if (!valid || (!form.value.offer && !form.value.debt && !form.value.message.text.trim())) return
    step.value = 3
  }
}

async function submit(target: 'draft' | 'active') {
  if (saving.value) return
  saving.value = target
  try {
    const { valid } = (await form3Ref.value?.validate()) || { valid: false }
    if (!valid) return
    const segments = isInternalDelivery.value ? [] : form.value.segments
    if (!form.value.followUp && segments.length === 0) {
      emit('error', 'campaign_no_segment_error')
      return
    }
    const offer = form.value.offer
    const debt = form.value.debt
    const followUp = form.value.followUp
    if (followUp?.trigger === 'delivery_created') {
      if (internalOptionsLoading.value || !selectedInternalChannel.value ||
        !internalGroups.value.some((group) => group.id === followUp.internalGroupId)) {
        emit('error', 'campaign_follow_up_error_internal_target_required')
        return
      }
      if (requiresInternalGroupConfirmation.value && !followUp.internalGroupConfirmed) {
        emit('error', 'campaign_follow_up_internal_group_confirm_required')
        return
      }
    }
    if (followUp && form.value.message.text.match(/\{[^{}]*\}/g)?.some((token) => !followUpVariables(followUp.trigger).includes(token))) {
      emit('error', 'campaign_follow_up_invalid_variable')
      return
    }
    if (debt && new Set(segments.map((segment) => segment.groupId)).size !== segments.length) {
      emit('error', 'campaign_debt_error_invalid_segments')
      return
    }
    if (debt && (target === 'active' || props.editing?.status === 'active') && !offerScheduleCanActivate(segments)) {
      emit('error', 'campaign_offer_error_invalid_schedule')
      return
    }
    if (offer) {
      if (new Set(segments.map((segment) => segment.groupId)).size !== segments.length) {
        emit('error', 'campaign_offer_error_invalid_segments')
        return
      }
      if (offer.maxReminders && !segments.some((segment) => segment.scheduleKind === 'recurring')) {
        emit('error', 'campaign_offer_schedule_reminder_required')
        return
      }
      if ((target === 'active' || props.editing?.status === 'active') && !offerScheduleCanActivate(segments)) {
        emit('error', 'campaign_offer_error_invalid_schedule')
        return
      }
    }
    // Upload any pending images first, then persist the campaign with their paths.
    try {
      if (!debt) await composerRef.value?.commit()
    } catch (err) {
      // Surface the real cause (HTTP status + backend error body, or a 413 from
      // the proxy) so upload failures are diagnosable instead of swallowed.
      console.error('[crm-campaign] image upload failed', err)
      emit('error', 'campaign_image_upload_error')
      return
    }
    // Tag is configured campaign-level (on the message) but the backend + runner
    // apply it per-segment. Mirror the message-level mode/members onto every
    // segment so the contract is unchanged. "selected" IDs only resolve in the
    // group they belong to; other groups simply tag no one for those IDs.
    const tagMode = offer || debt || followUp || personalChannel.value ? 'none' : form.value.message.mentionMode ?? 'none'
    const tagIds = tagMode === 'selected' ? (form.value.message.mentionUserIds ?? []) : []
    const payload: CampaignFormState = {
      ...form.value,
      message: debt
        ? { text: '' }
        : offer
          ? { text: '', link: form.value.message.link, images: form.value.message.images }
          : followUp ? { text: form.value.message.text } : form.value.message,
      debt: debt ? {
        ...debt,
        upcomingDays: Number(debt.upcomingDays),
        overdueMaxReminders: Number(debt.overdueMaxReminders),
        overdueWindowDays: Number(debt.overdueWindowDays),
      } : undefined,
      followUp: followUp ? {
        ...followUp,
        days: followUp.trigger === 'delivery_created' ? 0 : Number(followUp.days),
        time: followUp.trigger === 'delivery_created' ? '' : followUp.time,
        fromStatus: followUp.fromStatus || undefined,
        toStatus: followUp.toStatus || undefined,
        internalGroupConfirmed: isInternalDelivery.value && requiresInternalGroupConfirmation.value
          ? followUp.internalGroupConfirmed
          : undefined,
      } : undefined,
      offer: offer ? {
        ...offer,
        historyMonths: Number(offer.historyMonths),
        maxReminders: Number(offer.maxReminders || 0),
        reminderPrompt: offer.maxReminders ? offer.reminderPrompt : undefined,
      } : undefined,
      segments: segments.map((s) => ({
        ...s,
        mentionMode: tagMode,
        mentionUserIds: tagIds,
      })),
    }

    let saved = await saveCampaign(payload)
    form.value.id = saved.id

    // Editing an active campaign onto a missing/disabled channel auto-pauses it
    // server-side (UpdateCampaign). Surface why instead of a silent status flip.
    if (props.editing?.status === 'active' && saved.status === 'paused') {
      emit('saved', saved, 'campaign_autopaused_channel_inactive')
      open.value = false
      return
    }

    if (target === 'active') {
      try {
        saved = (await setCampaignStatus(saved.id, 'active')) ?? saved
      } catch (e: any) {
        // The campaign is already persisted (as draft) — only activation failed
        // because the channel is off. Refresh the list and tell the user why.
        const code = e?.response?.data?.error
        if (code === 'channel_inactive' || code === 'channel_not_found') {
          emit('saved', saved, 'campaign_saved_but_channel_inactive')
          open.value = false
          return
        }
        if (code === 'follow_up_watch_disabled' || code === 'follow_up_internal_target_unavailable' || code === 'follow_up_internal_group_confirmation_required') {
          emit('saved', saved, code === 'follow_up_watch_disabled'
            ? 'campaign_follow_up_saved_watch_disabled'
            : 'campaign_follow_up_saved_internal_target_unavailable')
          open.value = false
          return
        }
        throw e
      }
    }
    emit('saved', saved)
    open.value = false
  } catch (error) {
    const code = isAxiosError<{ error?: string }>(error) ? error.response?.data?.error : undefined
    const key = code?.startsWith('offer_')
      ? `campaign_offer_error_${code.slice(6)}`
      : code?.startsWith('debt_')
        ? `campaign_debt_error_${code.slice(5)}`
        : code?.startsWith('follow_up_')
          ? `campaign_follow_up_error_${code.slice(10)}`
          : code?.startsWith('broadcast_') ? `campaign_broadcast_error_${code.slice(10)}`
            : code === 'invalid_images' ? 'campaign_invalid_images' : ''
    emit('error', key && te(key) ? key : 'campaign_save_error')
  } finally {
    saving.value = false
  }
}

function offerScheduleCanActivate(segments: CampaignSegment[]) {
  const now = Date.now()
  const previouslySaved = props.editing?.segments ?? []
  const runnable = (segment: CampaignSegment) => segment.scheduleKind === 'recurring' || Date.parse(segment.runAt ?? '') > now
  const completed = (segment: CampaignSegment) => previouslySaved.some((saved) =>
    saved.id === segment.id && saved.scheduleKind === 'once' && Boolean(saved.runAt) && saved.runAt === segment.runAt && !saved.nextRunAt,
  )
  return segments.some(runnable) && segments.every((segment) => runnable(segment) || completed(segment))
}

function close() {
  open.value = false
}
</script>

<style scoped>
/* Stepper sits inside the scrollable card body — drop the elevated card chrome. */
.campaign-stepper {
  background: transparent;
}
.campaign-stepper :deep(.v-stepper-header) {
  box-shadow: none;
  margin-bottom: 4px;
}
.campaign-stepper :deep(.v-stepper-window) {
  margin: 0;
}
</style>
