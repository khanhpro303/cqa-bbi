<template>
  <div>
    <h3 class="text-subtitle-1 font-weight-bold mb-2">{{ $t('debt_source') }}</h3>
    <v-row dense>
      <v-col cols="12" sm="6">
        <v-text-field
          v-model="model.start_date"
          :label="$t('debt_start_date')"
          type="date"
          :max="customerDebtToday()"
          :hint="$t('debt_start_hint')"
          persistent-hint
        />
      </v-col>
      <v-col cols="12" sm="6">
        <v-text-field v-model="model.branch" :label="$t('debt_branch')" :placeholder="$t('debt_branch_default')" persistent-placeholder />
      </v-col>
      <v-col cols="6">
        <v-text-field v-model="model.currency" :label="$t('debt_currency')" maxlength="3" placeholder="VND" persistent-placeholder />
      </v-col>
      <v-col cols="6">
        <v-text-field v-model="model.account" :label="$t('debt_account')" />
      </v-col>
    </v-row>
    <v-checkbox v-model="model.include_dependent_branches" :label="$t('debt_dependent_branches')" hide-details class="mb-2" />
    <v-text-field
      v-model.number="model.upcoming_days"
      :label="$t('debt_upcoming_days')"
      type="number"
      min="1"
      max="90"
      :hint="$t('debt_upcoming_days_hint')"
      persistent-hint
      class="mb-4"
    />

    <v-divider class="mb-4" />
    <h3 class="text-subtitle-1 font-weight-bold mb-2">{{ $t('debt_reminder_template') }}</h3>
    <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('debt_reminder_default') }}</p>
    <v-textarea
      v-for="field in templateFields"
      :key="field.key"
      v-model="model[field.key]"
      :label="$t(field.label)"
      counter="2000"
      rows="3"
    />
    <p class="text-body-2 text-medium-emphasis mt-2 mb-2">{{ $t('debt_reminder_variables') }}</p>
    <ul class="debt-template-variables">
      <li v-for="token in reminderTokens" :key="token"><code>{{ '{' + '{' + token + '}' + '}' }}</code></li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import { customerDebtToday, reminderTokens, type CustomerDebtConfig } from '../../utils/customer-debt'

const model = defineModel<CustomerDebtConfig>({ required: true })
const templateFields = [
  { key: 'reminder_template', label: 'debt_reminder_message' },
  { key: 'overdue_reminder_template', label: 'debt_overdue_message' },
  { key: 'upcoming_reminder_template', label: 'debt_upcoming_message' },
] as const
</script>

<style scoped>
.debt-template-variables {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  padding: 0;
  list-style: none;
  overflow-wrap: anywhere;
}
</style>
