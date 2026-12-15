<template>
  <div data-testid="complaint-case-settings">
    <v-alert type="info" variant="tonal" density="compact" class="mb-4">
      {{ $t(channelType === 'personal_zalo_import' ? 'personal_zalo_complaint_settings_desc' : 'zalo_oa_complaint_settings_desc') }}
    </v-alert>
    <v-switch
      v-model="settings.complaint_cases"
      :label="$t('complaint_cases_switch')"
      :hint="$t(channelType === 'personal_zalo_import' ? 'personal_zalo_complaint_cases_switch_hint' : 'complaint_cases_switch_hint')"
      persistent-hint
      density="compact"
      color="primary"
      :data-testid="channelType === 'personal_zalo_import' ? 'personal-zalo-complaint-cases' : 'complaint-cases'"
    />
    <template v-if="settings.complaint_cases">
      <v-text-field
        v-model.number="settings.complaint_resolved_days"
        type="number"
        min="1"
        :max="MAX_COMPLAINT_RESOLVED_DAYS"
        :label="$t('complaint_resolved_days')"
        :hint="$t('complaint_resolved_days_hint')"
        persistent-hint
        density="compact"
        class="mt-3"
        style="max-width: 320px"
        :data-testid="channelType === 'personal_zalo_import' ? 'personal-zalo-complaint-resolved-days' : 'complaint-resolved-days'"
      />
      <section v-if="channelType === 'personal_zalo_import'" class="mt-5" data-testid="personal-zalo-complaint-group-customers">
        <div class="text-subtitle-1 font-weight-medium">{{ $t('personal_zalo_complaint_group_customers_title') }}</div>
        <p class="text-body-2 text-medium-emphasis mb-3">
          {{ $t('personal_zalo_complaint_group_customers_hint') }}
        </p>
        <v-alert v-if="conversationLoadError" type="error" variant="tonal" density="compact" class="mb-3">
          {{ $t('personal_zalo_complaint_group_load_error') }}
        </v-alert>
        <v-alert v-if="!customerMappingsValid" type="error" variant="tonal" density="compact" class="mb-3">
          {{ $t('personal_zalo_complaint_mapping_incomplete') }}
        </v-alert>
        <div v-for="(row, index) in customerRows" :key="row.key" class="d-flex flex-wrap ga-2 align-start mb-2">
          <v-autocomplete
            v-model="row.conversationId"
            :items="conversationItemsFor(index)"
            :label="$t('personal_zalo_complaint_source_group')"
            :no-data-text="$t('personal_zalo_complaint_no_source_groups')"
            :loading="loadingConversations"
            density="compact"
            variant="outlined"
            clearable
            no-filter
            class="complaint-customer-field"
            :data-testid="`personal-zalo-complaint-group-${index}`"
            @update:model-value="syncCustomerMappings"
            @update:search="searchConversations"
          />
          <v-text-field
            v-model="row.customerCode"
            :label="$t('personal_zalo_complaint_customer_code')"
            :hint="$t('personal_zalo_complaint_customer_code_hint')"
            persistent-hint
            density="compact"
            variant="outlined"
            maxlength="50"
            class="complaint-customer-field"
            :data-testid="`personal-zalo-complaint-customer-code-${index}`"
            @update:model-value="syncCustomerMappings"
          />
          <v-btn
            icon="mdi-delete-outline"
            variant="text"
            color="error"
            :aria-label="$t('personal_zalo_complaint_remove_mapping')"
            @click="removeCustomerRow(index)"
          />
        </div>
        <v-btn
          variant="tonal"
          prepend-icon="mdi-plus"
          :disabled="customerRows.length >= MAX_COMPLAINT_CUSTOMER_MAPPINGS"
          data-testid="personal-zalo-complaint-add-mapping"
          @click="addCustomerRow"
        >
          {{ $t('personal_zalo_complaint_add_mapping') }}
        </v-btn>
      </section>
    </template>
    <template v-if="settings.complaint_cases || selectedFallbackGroup || settings.complaint_streams.length">
      <div v-if="channelType === 'personal_zalo_import' && personalAlertGroups.status === 'unavailable' && groupOptions.length" class="text-caption">
        {{ $t('personal_zalo_alert_groups_load_error') }}
      </div>
      <v-select
        :model-value="selectedFallbackGroup"
        :items="alertGroupChoices"
        :loading="loadingGroups || (channelType === 'personal_zalo_import' && personalAlertGroups.status === 'loading')"
        :no-data-text="$t(groupOptionsMessage)"
        :label="$t('complaint_fallback_group')"
        :hint="$t('complaint_fallback_group_hint')"
        persistent-hint
        clearable
        data-testid="complaint-fallback-group"
        class="mt-3"
        @update:model-value="selectFallbackGroup"
      />
      <ComplaintStreams
        v-model="settings.complaint_streams"
        :group-options="alertGroupChoices"
        :loading-groups="loadingGroups || (channelType === 'personal_zalo_import' && personalAlertGroups.status === 'loading')"
        :no-groups-text="$t(groupOptionsMessage)"
      />
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import type { Conversation } from '../../stores/conversations'
import ComplaintStreams from './ComplaintStreams.vue'
import {
  personalZaloGroupChoicePrefix,
  personalZaloGroupChoices,
  personalZaloHandoverGroupOptions,
  type PersonalZaloAlertGroupDirectory,
  type PersonalZaloHandoverGroup,
} from './personalZaloGroupSettings'
import { MAX_COMPLAINT_RESOLVED_DAYS, type ComplaintStream } from './zaloGroupSettings'

const props = defineProps<{
  tenantId: string
  channelId: string
  channelType: 'zalo_oa' | 'personal_zalo_import'
  personalAlertGroups: PersonalZaloAlertGroupDirectory
}>()
const { t } = useI18n()
const emit = defineEmits<{ validity: [valid: boolean] }>()
const settings = defineModel<{
  complaint_cases: boolean
  complaint_resolved_days: number
  complaint_fallback_group_id: string
  complaint_fallback_personal_zalo_group_id: string
  complaint_streams: ComplaintStream[]
  complaint_group_customers?: Record<string, string>
}>({ required: true })
const groupOptions = ref<Array<{ title: string; value: string }>>([])
const loadingGroups = ref(true)
const groupLoadError = ref(false)
const alertGroupChoices = computed(() => props.channelType === 'personal_zalo_import'
  ? [
    ...personalZaloGroupChoices(props.personalAlertGroups.groups, name => t('personal_zalo_alert_group_option', { name })),
    ...groupOptions.value,
  ]
  : groupOptions.value)
const selectedFallbackGroup = computed(() => settings.value.complaint_fallback_personal_zalo_group_id
  ? personalZaloGroupChoicePrefix + settings.value.complaint_fallback_personal_zalo_group_id
  : settings.value.complaint_fallback_group_id || null)
const groupOptionsMessage = computed(() => {
  const personalStatus = props.channelType === 'personal_zalo_import' ? props.personalAlertGroups.status : 'ready'
  if (loadingGroups.value || personalStatus === 'loading') return 'loading'
  if (groupLoadError.value || personalStatus === 'unavailable') return 'complaint_stream_groups_load_error'
  return props.channelType === 'personal_zalo_import'
    ? 'personal_zalo_handover_no_groups'
    : 'complaint_stream_no_groups'
})
const MAX_COMPLAINT_CUSTOMER_MAPPINGS = 100
type CustomerRow = { key: number; conversationId: string | null; customerCode: string }
type ConversationItem = { title: string; value: string }
const knownConversations = ref<Record<string, ConversationItem>>({})
const loadingConversations = ref(false)
const conversationLoadError = ref(false)
let nextCustomerRowKey = 0
let searchTimer: ReturnType<typeof setTimeout> | undefined
let searchController: AbortController | undefined
const customerRows = ref<CustomerRow[]>(Object.entries(settings.value.complaint_group_customers || {}).map(([conversationId, customerCode]) => ({
  key: nextCustomerRowKey++,
  conversationId,
  customerCode,
})))
const customerMappingsValid = computed(() => !settings.value.complaint_cases || (customerRows.value.length <= MAX_COMPLAINT_CUSTOMER_MAPPINGS && customerRows.value.every((row) => {
  const hasConversation = Boolean(row.conversationId?.trim())
  const hasCustomerCode = Boolean(row.customerCode.trim())
  return hasConversation === hasCustomerCode
})))
const conversationItems = computed(() => {
  const items = { ...knownConversations.value }
  customerRows.value.forEach((row) => {
    if (row.conversationId && !items[row.conversationId]) {
      items[row.conversationId] = { title: row.conversationId, value: row.conversationId }
    }
  })
  return Object.values(items)
})

function selectFallbackGroup(value: string | null) {
  const personal = value?.startsWith(personalZaloGroupChoicePrefix) ? value : ''
  settings.value.complaint_fallback_personal_zalo_group_id = personal.slice(personalZaloGroupChoicePrefix.length)
  settings.value.complaint_fallback_group_id = personal ? '' : value || ''
}

watch(customerMappingsValid, (valid) => emit('validity', valid), { immediate: true })

function conversationItemsFor(rowIndex: number) {
  const selectedElsewhere = new Set(customerRows.value
    .filter((_, index) => index !== rowIndex)
    .map((row) => row.conversationId)
    .filter(Boolean))
  return conversationItems.value.filter((item) => !selectedElsewhere.has(item.value))
}

function syncCustomerMappings() {
  settings.value.complaint_group_customers = Object.fromEntries(customerRows.value.flatMap((row) => {
    const conversationID = row.conversationId?.trim() || ''
    const customerCode = row.customerCode.trim()
    return conversationID && customerCode ? [[conversationID, customerCode]] : []
  }))
}

function addCustomerRow() {
  if (customerRows.value.length < MAX_COMPLAINT_CUSTOMER_MAPPINGS) {
    customerRows.value.push({ key: nextCustomerRowKey++, conversationId: '', customerCode: '' })
  }
}

function removeCustomerRow(index: number) {
  customerRows.value.splice(index, 1)
  syncCustomerMappings()
}

async function loadConversations(search = '') {
  searchController?.abort()
  const controller = new AbortController()
  searchController = controller
  loadingConversations.value = true
  conversationLoadError.value = false
  try {
    const { data } = await api.get<{ data?: Conversation[] }>(`/tenants/${props.tenantId}/conversations`, {
      params: {
        channel_id: props.channelId,
        thread_type: 'group',
        search: search.trim() || undefined,
        per_page: 30,
      },
      signal: controller.signal,
    })
    if (controller.signal.aborted) return
    const conversations = Array.isArray(data?.data) ? data.data : []
    knownConversations.value = {
      ...knownConversations.value,
      ...Object.fromEntries(conversations.map((conversation) => [conversation.id, {
        title: conversation.customer_name ? `${conversation.customer_name} · ${conversation.id}` : conversation.id,
        value: conversation.id,
      }])),
    }
  } catch {
    if (!controller.signal.aborted) conversationLoadError.value = true
  } finally {
    if (!controller.signal.aborted) loadingConversations.value = false
  }
}

function searchConversations(search: string | null) {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => loadConversations(search || ''), search ? 250 : 0)
}

onMounted(async () => {
  if (props.channelType === 'personal_zalo_import') void loadConversations()
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/crm/groups`)
    const groups = Array.isArray(data) ? data.filter(group => !group.owner_count) : []
    groupOptions.value = props.channelType === 'personal_zalo_import'
      ? personalZaloHandoverGroupOptions(groups as PersonalZaloHandoverGroup[])
      : groups
        .filter((group) => {
          const hasCustomerLinks = Boolean(group.customer_code) ||
            (Array.isArray(group.customer_codes) && group.customer_codes.length > 0) ||
            (Array.isArray(group.customers) && group.customers.length > 0)
          return group.zalo_group_id && !hasCustomerLinks && (!group.channel_id || group.channel_id === props.channelId)
        })
        .map((group) => ({ title: group.name, value: group.id }))
  } catch {
    groupLoadError.value = true
  } finally {
    loadingGroups.value = false
  }
})

onBeforeUnmount(() => {
  clearTimeout(searchTimer)
  searchController?.abort()
})
</script>

<style scoped>
.complaint-customer-field {
  flex: 1 1 280px;
}
</style>
