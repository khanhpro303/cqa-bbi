<template>
  <div>
    <v-alert type="info" variant="tonal" density="compact" class="mb-4 text-body-2">
      {{ $t('campaign_debt_intro') }}
    </v-alert>

    <v-card variant="outlined" class="pa-3 mb-3">
      <v-switch v-model="debt.upcomingEnabled" color="primary" hide-details density="compact" :label="$t('campaign_debt_upcoming')" />
      <template v-if="debt.upcomingEnabled">
        <v-text-field
          v-model.number="debt.upcomingDays"
          type="number"
          min="1"
          :max="MAX_UPCOMING_DAYS"
          :label="$t('campaign_debt_upcoming_days')"
          :hint="$t('campaign_debt_upcoming_days_hint')"
          persistent-hint
          :rules="[v => wholeNumber(v, 1, MAX_UPCOMING_DAYS) || $t('campaign_debt_rule_range', { min: 1, max: MAX_UPCOMING_DAYS })]"
          variant="outlined"
          density="comfortable"
          class="mt-3 mb-2"
        />
        <v-textarea
          v-model="debt.upcomingTemplate"
          :label="$t('campaign_debt_template_upcoming')"
          :placeholder="defaults?.templates.upcoming"
          persistent-placeholder
          :rules="[templateRule]"
          counter="2000"
          rows="3"
          auto-grow
          variant="outlined"
          density="comfortable"
        />
      </template>
    </v-card>

    <v-card variant="outlined" class="pa-3 mb-3">
      <v-switch v-model="debt.dueEnabled" color="primary" hide-details density="compact" :label="$t('campaign_debt_due')" />
      <template v-if="debt.dueEnabled">
        <p class="text-body-2 text-medium-emphasis mt-2 mb-3">{{ $t('campaign_debt_due_hint') }}</p>
        <v-textarea
          v-model="debt.dueTemplate"
          :label="$t('campaign_debt_template_due')"
          :placeholder="defaults?.templates.due"
          persistent-placeholder
          :rules="[templateRule]"
          counter="2000"
          rows="3"
          auto-grow
          variant="outlined"
          density="comfortable"
        />
      </template>
    </v-card>

    <v-card variant="outlined" class="pa-3 mb-3">
      <v-switch v-model="debt.overdueEnabled" color="primary" hide-details density="compact" :label="$t('campaign_debt_overdue')" />
      <template v-if="debt.overdueEnabled">
        <v-row dense class="mt-3">
          <v-col cols="6">
            <v-text-field
              v-model.number="debt.overdueMaxReminders"
              type="number"
              min="1"
              :max="MAX_REMINDERS"
              :label="$t('campaign_debt_overdue_times')"
              :rules="[v => wholeNumber(v, 1, MAX_REMINDERS) || $t('campaign_debt_rule_range', { min: 1, max: MAX_REMINDERS })]"
              variant="outlined"
              density="comfortable"
            />
          </v-col>
          <v-col cols="6">
            <v-text-field
              v-model.number="debt.overdueWindowDays"
              type="number"
              min="1"
              :max="MAX_WINDOW_DAYS"
              :label="$t('campaign_debt_overdue_window')"
              :rules="[v => wholeNumber(v, 1, MAX_WINDOW_DAYS) || $t('campaign_debt_rule_range', { min: 1, max: MAX_WINDOW_DAYS })]"
              variant="outlined"
              density="comfortable"
            />
          </v-col>
        </v-row>
        <p class="text-body-2 text-medium-emphasis mb-3">{{ overdueSummary }}</p>
        <v-textarea
          v-model="debt.overdueTemplate"
          :label="$t('campaign_debt_template_overdue')"
          :placeholder="defaults?.templates.overdue"
          persistent-placeholder
          :rules="[templateRule]"
          counter="2000"
          rows="3"
          auto-grow
          variant="outlined"
          density="comfortable"
        />
        <div class="d-flex flex-wrap ga-2 mt-2">
          <v-btn
            type="button"
            size="small"
            variant="tonal"
            :disabled="!debt.overdueTemplate"
            @click="debt.overdueTemplate = ''"
          >
            {{ $t('campaign_debt_template_use_summary') }}
          </v-btn>
          <v-btn
            v-if="defaults?.overdueDetailedTemplate"
            type="button"
            size="small"
            variant="tonal"
            @click="debt.overdueTemplate = defaults?.overdueDetailedTemplate ?? ''"
          >
            {{ $t('campaign_debt_template_use_details') }}
          </v-btn>
        </div>
      </template>
    </v-card>

    <v-input :model-value="anyKind" :rules="[v => !!v || $t('campaign_debt_pick_kind')]" hide-details="auto" class="mb-2" />

    <p class="text-body-2 text-medium-emphasis mb-1">{{ $t('campaign_debt_template_hint') }}</p>
    <ul class="debt-template-variables mb-2">
      <li v-for="token in variables" :key="token"><code>{{ '{' + '{' + token + '}' + '}' }}</code></li>
    </ul>
    <v-alert v-if="defaultsError" type="warning" variant="tonal" density="compact" class="text-body-2">
      {{ $t('campaign_debt_defaults_error') }}
    </v-alert>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { reminderTokens } from '../../utils/customer-debt'
import { getCampaignDebtDefaults } from './campaignsApi'
import type { CampaignDebt, CampaignDebtDefaults } from './types'

const MAX_UPCOMING_DAYS = 90
const MAX_REMINDERS = 10
const MAX_WINDOW_DAYS = 90

const { t } = useI18n()
const debt = defineModel<CampaignDebt>({ required: true })
const defaults = ref<CampaignDebtDefaults | null>(null)
const defaultsError = ref(false)

const variables = computed<readonly string[]>(() => defaults.value?.variables ?? [...reminderTokens, 'overdue_orders'])
const anyKind = computed(() => debt.value.upcomingEnabled || debt.value.dueEnabled || debt.value.overdueEnabled)
const overdueSummary = computed(() => {
  const times = Number(debt.value.overdueMaxReminders) || 0
  const days = Number(debt.value.overdueWindowDays) || 0
  if (times < 1 || days < 1) return ''
  return t('campaign_debt_overdue_summary', { times, days, gap: Math.max(1, Math.floor(days / times)) })
})

function wholeNumber(value: unknown, min: number, max: number) {
  const n = Number(value)
  return Number.isInteger(n) && n >= min && n <= max
}

function templateRule(value: string) {
  const text = value ?? ''
  if ([...text].length > 2000) return t('campaign_debt_template_too_long')
  for (const match of text.matchAll(/\{\{([^{}]*)\}\}/g)) {
    if (!variables.value.includes(match[1]?.trim() ?? '')) return t('campaign_debt_template_bad_variable', { name: match[0] })
  }
  return true
}

onMounted(async () => {
  try {
    defaults.value = await getCampaignDebtDefaults()
  } catch {
    defaultsError.value = true
  }
})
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
