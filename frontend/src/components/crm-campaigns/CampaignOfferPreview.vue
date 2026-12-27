<template>
  <v-card variant="outlined">
    <v-card-text>
      <div class="text-subtitle-2 mb-1">{{ $t('campaign_preview') }}</div>
      <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('campaign_offer_preview_scope') }}</p>
      <p v-if="!groups.length" class="text-body-2 text-medium-emphasis">
        {{ $t('campaign_offer_preview_required') }}
      </p>
      <div v-else class="d-flex flex-wrap align-start ga-2">
        <v-select
          v-model="groupId"
          :items="groups"
          item-title="name"
          item-value="id"
          :label="$t('campaign_offer_preview_group')"
          variant="outlined"
          density="comfortable"
          class="flex-grow-1"
          hide-details
        />
        <v-btn
          type="button"
          variant="tonal"
          color="primary"
          prepend-icon="mdi-text-search"
          :disabled="!groupId || !channelId || disabled"
          :loading="loading"
          @click="loadPreview"
        >
          {{ $t('campaign_offer_preview_button') }}
        </v-btn>
      </div>

      <BotWaiting v-if="loading" class="mt-3" data-testid="offer-waiting" />
      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3">
        {{ error }}
      </v-alert>
      <div v-if="preview" class="mt-3">
        <p class="text-body-2 font-weight-medium" role="status">
          {{ $t('campaign_offer_preview_counts', { eligible: preview.eligible, skipped: preview.skipped }) }}
        </p>
        <v-list v-if="preview.customers?.length" density="compact" class="offer-customer-list mt-2">
          <v-list-item v-for="(customer, index) in preview.customers" :key="index" :title="customer.name || '—'" :subtitle="reason(customer.reason)">
            <template #prepend>
              <v-icon :color="customer.eligible ? 'success' : undefined">
                {{ customer.eligible ? 'mdi-check-circle-outline' : 'mdi-minus-circle-outline' }}
              </v-icon>
            </template>
          </v-list-item>
        </v-list>
        <p v-else class="text-body-2 text-medium-emphasis mt-2">{{ $t('campaign_offer_preview_empty') }}</p>
        <template v-if="preview.draft">
          <div class="text-caption font-weight-medium mt-3 mb-1">{{ $t('campaign_offer_preview_draft') }}</div>
          <div v-ascii-reveal="preview.draft" class="offer-draft text-body-2 pa-3 rounded bg-surface-variant" v-text="preview.draft" />
        </template>
        <p v-else-if="preview.eligible" class="text-body-2 text-medium-emphasis mt-2">
          {{ offerError(preview.draftError, 'campaign_offer_preview_no_draft') }}
        </p>
      </div>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import BotWaiting from '../BotWaiting.vue'
import { vAsciiReveal } from '../../utils/asciiReveal'
import { isAxiosError } from 'axios'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { previewCampaignOffer } from './campaignsApi'
import type { CampaignOffer, CampaignOfferPreview, SelectOption } from './types'

const props = defineProps<{
  offer: CampaignOffer
  channelId: string
  groups: SelectOption[]
  preferredGroupId?: string
  link?: string
  disabled?: boolean
}>()

const { t, te } = useI18n()
const chosenGroupId = ref('')
const groupId = computed({
  get: () => {
    if (props.groups.some((group) => group.id === chosenGroupId.value)) return chosenGroupId.value
    const preferred = props.groups.find((group) => group.id === props.preferredGroupId)
    return preferred?.id ?? props.groups[0]?.id ?? ''
  },
  set: (id: string) => { chosenGroupId.value = id },
})
const preview = ref<CampaignOfferPreview>()
const loading = ref(false)
const error = ref('')
let request: AbortController | undefined

watch([groupId, () => props.offer, () => props.channelId, () => props.link], clearPreview, { deep: true })
onBeforeUnmount(clearPreview)

function clearPreview() {
  request?.abort()
  loading.value = false
  error.value = ''
  preview.value = undefined
}

function reason(code: string) {
  const key = `campaign_offer_reason_${code}`
  return te(key) ? t(key) : ''
}

function offerError(code: string | undefined, fallback: string) {
  const key = code?.startsWith('offer_') ? `campaign_offer_error_${code.slice(6)}` : ''
  return t(key && te(key) ? key : fallback)
}

async function loadPreview() {
  if (!groupId.value || props.disabled) return
  clearPreview()
  const previewRequest = new AbortController()
  request = previewRequest
  loading.value = true
  try {
    const offer = {
      ...props.offer,
      historyMonths: Number(props.offer.historyMonths),
      maxReminders: Number(props.offer.maxReminders || 0),
    }
    const result = await previewCampaignOffer(offer, groupId.value, props.channelId, props.link, previewRequest.signal)
    if (!previewRequest.signal.aborted) preview.value = result
  } catch (failure) {
    if (!previewRequest.signal.aborted) {
      const code = isAxiosError<{ error?: string }>(failure) ? failure.response?.data?.error : undefined
      error.value = offerError(code, 'campaign_offer_preview_error')
    }
  } finally {
    if (!previewRequest.signal.aborted) loading.value = false
  }
}
</script>

<style scoped>
.offer-customer-list {
  max-height: 14rem;
  overflow-y: auto;
}
.offer-draft {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
</style>
