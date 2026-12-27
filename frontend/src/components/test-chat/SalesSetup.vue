<!-- What a test of a Sales agent starts from: the agent, the customer the tester plays, the lot and its prices. -->
<template>
  <div class="sales-setup" data-testid="sc-setup">
    <h3>{{ $t('sc_setup_title') }}</h3>
    <p class="sales-setup__intro">{{ $t('sc_intro') }}</p>
    <v-alert v-if="agents && !agents.length" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="sc-no-agent">
      {{ $t('sc_need_agent') }}
    </v-alert>
    <v-row dense>
      <v-col cols="12">
        <v-select v-model="draft.agent_key" :items="agentItems" :label="$t('sc_field_agent')" :error-messages="fieldError('agent_key')"
          variant="outlined" density="compact" data-testid="sc-field-agent" />
      </v-col>
      <v-col cols="12">
        <MissionPicker
          v-model="draft.customer_code"
          kind="customer"
          :tenant-id="tenantId"
          :label="$t('sc_field_customer')"
          :hint="$t('sc_field_customer_hint')"
          :error-messages="fieldError('customer_code')"
          icon="mdi-account-outline"
          testid="sc-field-customer"
        />
      </v-col>
      <!-- Where the tester plays the customer: whose ERP permissions the bot reads with -->
      <v-col cols="12" data-testid="sc-role">
        <v-select v-model="playGroupId" :items="roleItems" :label="$t('sc_role_label')" :loading="rolesLoading"
          :disabled="!draft.customer_code" variant="outlined" density="compact" hide-details data-testid="sc-field-role" />
        <div v-if="selectedGrant" class="d-flex align-center ga-1 mt-1 text-caption" :class="grantColor(selectedGrant)" data-testid="sc-role-grant">
          <v-icon size="small">{{ grantIcon(selectedGrant) }}</v-icon>
          <span>{{ grantText(selectedGrant) }}</span>
        </div>
      </v-col>
      <v-col cols="12">
        <SalesLotFields v-model:lot="draft" :tenant-id="tenantId" :customer="draft.customer_code" :errors="errors" id-prefix="sc" @check="lotCheck = $event" />
      </v-col>
      <v-col cols="12" sm="4">
        <v-text-field v-model.number="draft.opening_price" type="number" :label="$t('sm_field_opening')" :error-messages="fieldError('opening_price')"
          :suffix="vndSuffix(draft.opening_price)" variant="outlined" density="compact" data-testid="sc-field-opening" />
      </v-col>
      <v-col cols="12" sm="4">
        <v-text-field v-model.number="draft.floor_price" type="number" :label="$t('sm_field_floor')" :error-messages="fieldError('floor_price')"
          :suffix="vndSuffix(draft.floor_price)" prepend-inner-icon="mdi-eye-off-outline" variant="outlined" density="compact" data-testid="sc-field-floor" />
      </v-col>
      <v-col cols="12" sm="4">
        <v-text-field v-model.number="draft.max_step" type="number" :label="$t('sm_field_step')" :suffix="vndSuffix(draft.max_step)"
          variant="outlined" density="compact" />
      </v-col>
      <v-col cols="12">
        <v-textarea v-model="draft.brief" :label="$t('sm_field_brief')" :error-messages="fieldError('brief')" rows="2" auto-grow
          variant="outlined" density="compact" />
      </v-col>
      <v-col cols="12">
        <v-switch v-model="draft.open_first" color="primary" inset density="compact" :label="$t('sc_open_first')" :hint="$t('sc_open_first_hint')"
          persistent-hint data-testid="sc-open-first" />
      </v-col>
      <v-col cols="12">
        <v-radio-group v-model="draft.close_mode" :label="$t('sm_field_close_mode')" density="compact" class="close-mode-options" hide-details inline>
          <v-radio value="customer_confirm" :label="$t('sc_close_customer_confirm')" />
          <v-radio value="manager" :label="$t('sc_close_manager')" />
        </v-radio-group>
      </v-col>
    </v-row>
    <v-alert v-if="setupError" type="error" variant="tonal" density="compact" class="mt-3">{{ setupError }}</v-alert>
    <div class="sales-setup__go">
      <v-btn color="primary" variant="flat" block size="large" class="text-none" prepend-icon="mdi-play-circle-outline" :loading="starting" :disabled="!draft.agent_key" data-testid="sc-start" @click="test.start()">
        {{ $t('sc_start') }}
      </v-btn>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import MissionPicker from '../ai-agents/MissionPicker.vue'
import SalesLotFields from '../ai-agents/SalesLotFields.vue'
import { useGrantWords } from './grantWords'
import type { useSalesConsole } from './useSalesConsole'

const props = defineProps<{ tenantId: string, test: ReturnType<typeof useSalesConsole> }>()
const { t } = useI18n()
const { grantText, grantIcon, grantUsable } = useGrantWords()
const grantColor = (g: Parameters<typeof grantUsable>[0]) => (grantUsable(g) ? 'text-medium-emphasis' : 'text-warning')

// The test outlives this form: it is made once by the pane.
const { agents, draft, lotCheck, errors, setupError, starting, roles, rolesLoading, playGroupId, selectedGrant } = props.test

const agentItems = computed(() => (agents.value || []).map(a => ({ title: a.is_active ? a.name : `${a.name} (${t('ag_inactive').toLowerCase()})`, value: a.key })))
const roleItems = computed(() => [
  { title: t('sc_role_direct'), value: '' },
  ...(roles.value?.groups || []).map(g => ({ title: t('sc_role_group', { name: g.name || g.group_id }), value: g.group_id || '' })),
])
function fieldError(field: string): string[] {
  return errors.value[field] ? [errors.value[field]] : []
}
const vndFormat = new Intl.NumberFormat('vi-VN')
function vndSuffix(v: number | null | undefined): string {
  return v ? vndFormat.format(v) : ''
}
</script>

<style scoped>
.sales-setup { flex: 1 1 0; min-height: 0; padding: 16px 16px 0; overflow-y: auto; }
.sales-setup h3 { margin: 0 0 4px; font-size: 1rem; font-weight: 650; }
.sales-setup__intro { margin: 0 0 16px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.sales-setup__go { position: sticky; bottom: 0; z-index: 1; margin: 12px -16px 0; padding: 12px 16px; border-top: 1px solid var(--cqa-line); background: rgb(var(--v-theme-surface)); }
.close-mode-options :deep(.v-selection-control-group--inline) { gap: 8px 24px; }
</style>
