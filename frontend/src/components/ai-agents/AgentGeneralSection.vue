<!-- Agent editor, first section: who the agent is, whom it answers, whether it is on. -->
<template>
  <section class="cqa-section" aria-labelledby="agent-section-general">
    <header class="cqa-section-head">
      <h3 id="agent-section-general">{{ t('ag_section_general') }}</h3>
      <p>{{ t('ag_section_general_hint') }}</p>
    </header>

    <div class="general">
      <ChoiceCards v-if="isNew && kinds.length > 1" v-model="kind" :label="t('ag_kind_label')" :options="kindOptions" :disabled="readonly" data-testid="agent-kind" />
      <v-alert v-else-if="sales" type="info" variant="tonal" density="compact" icon="mdi-handshake-outline">{{ t('ag_kind_sales_hint') }}</v-alert>

      <div class="cqa-pair">
        <v-text-field
          v-model="draft.name"
          :label="t('ag_field_name')"
          :error-messages="errors.name"
          :readonly="readonly"
          counter="120"
          data-testid="agent-name"
          @update:model-value="onNameInput"
        />
        <v-text-field
          v-model="draft.key"
          :label="t('ag_field_key')"
          :hint="isNew ? t('ag_field_key_hint_new') : t('ag_field_key_hint')"
          persistent-hint
          :error-messages="errors.key"
          :readonly="!isNew || readonly"
          class="agent-code"
          data-testid="agent-key"
          @update:model-value="keyTouched = true"
        />
      </div>

      <v-textarea
        v-model="draft.description"
        :label="t('ag_field_description')"
        :hint="t('ag_field_description_hint')"
        persistent-hint
        :error-messages="errors.description"
        :readonly="readonly"
        rows="2"
        max-rows="5"
        auto-grow
        counter="2000"
      />

      <div>
        <ChoiceCards v-model="draft.audience" :label="t('ag_field_audience')" :options="audienceOptions" :disabled="readonly || sales" data-testid="agent-audience" />
        <p v-if="sales" class="note">{{ t('ag_sales_audience_locked') }}</p>
        <p v-if="errors.audience" class="note text-error" role="alert">{{ errors.audience }}</p>
      </div>

      <ChannelSelect
        v-if="sales"
        v-model="draft.options.assignment_channel_id"
        :items="assignmentChannelItems"
        :label="t('ag_sales_assignment_frontier_title')"
        :hint="t('ag_sales_assignment_frontier_hint')"
        :no-data-text="t('ag_sales_assignment_frontier_empty')"
        :loading="channelsLoading"
        :readonly="readonly"
        :error-messages="errors['options.assignment_channel_id']"
        clearable
        persistent-hint
        density="comfortable"
        variant="outlined"
        data-testid="agent-sales-assignment-channel"
      />

      <div class="cqa-panel line">
        <div class="line-text">
          <strong>{{ draft.is_active ? t('ag_active') : t('ag_inactive') }}</strong>
          <small>{{ t(draft.is_active ? 'ag_active_hint' : 'ag_inactive_hint') }}</small>
        </div>
        <v-switch
          v-model="draft.is_active"
          :aria-label="t('ag_active_switch')"
          density="compact"
          hide-details
          :disabled="readonly"
          data-testid="agent-active"
        />
      </div>

      <div v-if="!isNew && !readonly" class="cqa-panel line" data-testid="agent-delete-line">
        <div class="line-text">
          <strong>{{ t('ag_delete_line') }}</strong>
          <small>{{ teamNames.length ? t('ag_delete_in_team', { teams: teamNames.join(', ') }) : t('ag_delete_line_hint') }}</small>
        </div>
        <v-btn color="error" variant="tonal" prepend-icon="mdi-delete-outline" :disabled="teamNames.length > 0 || busy" data-testid="agent-delete" @click="emit('delete')">{{ t('delete') }}</v-btn>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import ChoiceCards from '../ChoiceCards.vue'
import ChannelSelect from '../channels/ChannelSelect.vue'
import type { Agent, AgentKind, Audience } from './types'
import { AUDIENCES } from './agentRules'
import { slugify } from '../../utils/slug'

const props = defineProps<{
  tenantId: string
  isNew: boolean
  // Kinds the person may create.
  kinds: AgentKind[]
  errors: Record<string, string>
  // Teams the agent is in: it leaves them before it can be deleted.
  teamNames: string[]
  readonly?: boolean
  // A save or a delete is running.
  busy?: boolean
}>()
const draft = defineModel<Agent>({ required: true })
const emit = defineEmits<{ delete: [] }>()
const { t } = useI18n()

const sales = computed(() => draft.value.kind === 'sales')
const kind = computed<AgentKind>({
  get: () => draft.value.kind ?? '',
  set: value => { draft.value.kind = value },
})
const kindOptions = computed(() => props.kinds.map(value => ({
  value,
  icon: value === 'sales' ? 'mdi-handshake-outline' : 'mdi-robot-outline',
  title: t(value === 'sales' ? 'ag_kind_sales' : 'ag_kind_normal'),
  hint: t(value === 'sales' ? 'ag_kind_sales_hint' : 'ag_kind_normal_hint'),
  testId: `agent-kind-${value || 'normal'}`,
})))
const AUDIENCE_ICONS: Record<Audience, string> = {
  customer: 'mdi-account-outline', staff: 'mdi-badge-account-outline', all: 'mdi-account-multiple-outline',
}
const audienceOptions = computed(() => AUDIENCES.map(value => ({
  value, icon: AUDIENCE_ICONS[value], title: t(`ag_audience_${value}`), hint: t(`ag_audience_${value}_hint`), testId: `agent-audience-${value}`,
})))

// The key of a new agent follows its name until someone types a key.
const keyTouched = ref(false)
function onNameInput(name: string) {
  if (props.isNew && !keyTouched.value) draft.value.key = slugify(name || '')
}

// Personal Zalo accounts staff may use to give this Sales agent a mission.
interface ContactChannel { id: string, name: string, channel_type: string }
const channels = ref<ContactChannel[]>([])
const channelsLoading = ref(false)
let channelsRequest = 0
const assignmentChannelItems = computed(() => channels.value
  .filter(channel => channel.channel_type === 'personal_zalo_import')
  .map(channel => ({ title: channel.name, value: channel.id, channel_type: channel.channel_type })))
watch(sales, async on => {
  const request = ++channelsRequest
  if (!on) return
  channelsLoading.value = true
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/sales-missions/options`)
    if (request === channelsRequest) channels.value = data.contact_channels || []
  } catch {
    if (request === channelsRequest) channels.value = []
  } finally {
    if (request === channelsRequest) channelsLoading.value = false
  }
}, { immediate: true })
</script>

<style scoped>
.general { display: grid; gap: 18px; }
.note { margin: 8px 0 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.45; }
.line { display: flex; align-items: center; gap: 12px 16px; padding: 12px 14px; }
.line-text { flex: 1; min-width: 0; }
.line-text strong { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.4; }
.line-text small { display: block; margin-top: 1px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.45; }
.line > .v-switch, .line > .v-btn { flex: none; }
.agent-code :deep(input) { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 0.84375rem; }
</style>
