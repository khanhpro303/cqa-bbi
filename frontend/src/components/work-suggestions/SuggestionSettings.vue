<!-- Which internal groups the AI reads, when, and for how much. Owners and admins. -->
<template>
  <v-dialog v-model="open" max-width="620" scrollable @after-leave="focusBack">
    <v-card class="cqa-dialog" data-testid="suggestion-settings">
      <v-card-title>{{ t('wsug_settings') }}</v-card-title>
      <v-card-text class="settings">
        <v-alert v-if="!reading.agents_on" type="warning" variant="tonal" density="compact">{{ t('wsug_agents_off') }}</v-alert>
        <v-switch v-model="form.on" color="primary" density="compact" hide-details :label="t('wsug_on')" data-testid="suggestion-on" />

        <section>
          <h3>{{ t('wsug_groups') }}</h3>
          <p>{{ t('wsug_groups_hint') }}</p>
          <p>{{ t('wsug_privacy') }}</p>
          <p v-if="!reading.groups.length" class="settings__none">{{ t('wsug_groups_none') }}</p>
          <ul v-else class="settings__groups">
            <li v-for="group in reading.groups" :key="group.id">
              <v-checkbox v-model="form.groups" :value="group.id" :disabled="!!group.problem && !group.chosen" density="compact" hide-details :data-testid="`suggestion-group-${group.id}`">
                <template #label>
                  <span class="settings__group">
                    <strong>{{ group.name }}</strong>
                    <span><img :src="ZALO_LOGO_URL" alt="" width="14" height="14" />{{ group.channel }}</span>
                    <span v-if="group.problem" class="cqa-state is-warning">{{ problemText(group.problem) }}</span>
                  </span>
                </template>
              </v-checkbox>
            </li>
          </ul>
        </section>

        <div class="cqa-pair">
          <v-select v-if="hours" v-model="hours" :items="HOURS" :label="t('wsug_hours')" multiple chips closable-chips density="compact" hide-details="auto" :error-messages="hours.length ? '' : t('wsug_hours_none')" data-testid="suggestion-hours" />
          <v-text-field v-else v-model="form.cron" :label="t('wsug_cron')" density="compact" hide-details="auto" />
          <v-text-field v-model.number="form.budget_usd" type="number" min="0.05" max="50" step="0.5" :label="t('wsug_budget')" suffix="USD" density="compact" :hint="t('wsug_budget_hint')" persistent-hint />
        </div>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" role="alert">{{ error }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">{{ t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="hours?.length === 0" data-testid="suggestion-save" @click="save">{{ t('save') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import axios from 'axios'
import api from '../../api'
import { ZALO_LOGO_URL } from '../../utils/channel'
import { useFocusBack } from '../../utils/focusBack'
import { cronOf, hoursOf, type SuggestionReading } from './types'
import { useProblemText } from './problems'

const props = defineProps<{ tenantId: string; reading: SuggestionReading }>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [reading: SuggestionReading] }>()
const { t } = useI18n()
const problemText = useProblemText()
const focusBack = useFocusBack(() => open.value)

const HOURS = Array.from({ length: 24 }, (_, hour) => ({ value: hour, title: `${String(hour).padStart(2, '0')}:00` }))
const form = reactive({ on: false, groups: [] as string[], cron: '', budget_usd: 1 })
/** Null for a schedule that was written by hand: it is edited as it is. */
const hours = ref<number[] | null>(null)
const saving = ref(false)
const error = ref('')

watch(open, now => {
  if (!now) return
  const { on, groups, cron, budget_usd } = props.reading
  // Opened for the first time it is to be switched on; nothing runs before it is saved.
  Object.assign(form, { on: on || !groups.some(g => g.chosen), groups: groups.filter(g => g.chosen).map(g => g.id), cron, budget_usd })
  hours.value = hoursOf(cron)
  error.value = ''
}, { immediate: true })

async function save() {
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<SuggestionReading>(`/tenants/${props.tenantId}/work-suggestion-settings`, { ...form, cron: hours.value ? cronOf(hours.value) : form.cron, budget_usd: Number(form.budget_usd) || 0 })
    emit('saved', data)
    open.value = false
  } catch (e) {
    error.value = (axios.isAxiosError(e) && (e.response?.data as { message?: string } | undefined)?.message) || t('wsug_save_failed')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.settings { display: grid; gap: 18px; }
h3 { margin: 0; font-size: 0.9375rem; font-weight: 650; }
p { margin: 2px 0 0; color: var(--cqa-muted); font-size: 0.8438rem; line-height: 1.5; }
.settings__none { padding: 12px 0; }
.settings__groups { margin: 8px 0 0; padding: 0; list-style: none; border: 1px solid var(--cqa-line); border-radius: 12px; }
.settings__groups li { padding: 6px 12px; }
/* Why it cannot be chosen is what there is to read: it must not fade. */
.settings__groups :deep(.v-selection-control--disabled) { opacity: 1; }
.settings__groups :deep(.v-selection-control--disabled .v-selection-control__wrapper) { opacity: 0.4; }
.settings__groups :deep(.v-label) { opacity: 1; white-space: normal; }
.settings__groups li + li { border-top: 1px solid var(--cqa-line); }
.settings__group { display: grid; gap: 1px; min-width: 0; padding-block: 4px; font-size: 0.875rem; overflow-wrap: anywhere; }
.settings__group strong { font-weight: 600; }
.settings__group span { display: flex; align-items: center; gap: 5px; font-size: 0.8125rem; }
</style>
