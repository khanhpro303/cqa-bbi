<!-- What the AI looks at, when, for whom and for how much. Owners and admins. -->
<template>
  <v-dialog v-model="open" max-width="620" scrollable @after-leave="focusBack">
    <v-card class="cqa-dialog" data-testid="suggestion-settings">
      <v-card-title>{{ t('wsug_settings') }}</v-card-title>
      <v-card-text class="settings">
        <v-alert v-if="!reading.agents_on" type="warning" variant="tonal" density="compact">{{ t('wsug_agents_off') }}</v-alert>
        <v-switch v-model="form.on" color="primary" density="compact" hide-details :label="t('wsug_on')" data-testid="suggestion-on" />

        <section>
          <v-switch v-model="form.app" color="primary" density="compact" hide-details :label="t('wsug_app')" aria-describedby="suggestion-app-hint" data-testid="suggestion-app" />
          <p id="suggestion-app-hint"><ProviderText :text="t('wsug_app_hint')" /></p>
          <p v-if="form.app && reading.unsorted_groups" data-testid="suggestion-unsorted"><ProviderText :text="t('wsug_unsorted', { n: reading.unsorted_groups })" /> <button type="button" @click="go('crm?tab=groups')">{{ t('wsug_unsorted_open') }}</button></p>
        </section>

        <section>
          <h3><ProviderText :text="t('wsug_groups')" /></h3>
          <p>{{ t('wsug_groups_hint') }}</p>
          <p v-if="!reading.groups.length" class="settings__none">{{ t('wsug_groups_none') }}</p>
          <ul v-else class="settings__groups">
            <li v-for="group in reading.groups" :key="group.id">
              <v-checkbox v-model="form.groups" :value="group.id" :disabled="!!group.problem && !group.chosen" density="compact" hide-details :data-testid="`suggestion-group-${group.id}`">
                <template #label>
                  <span class="settings__group">
                    <strong>{{ group.name }}</strong>
                    <span><img :src="ZALO_LOGO_URL" alt="" width="14" height="14" />{{ group.channel }}</span>
                    <span v-if="group.problem" class="cqa-state is-warning"><ProviderText :text="problemText(group.problem)" /></span>
                  </span>
                </template>
              </v-checkbox>
            </li>
          </ul>
        </section>

        <div class="cqa-pair">
          <v-select v-if="hours" v-model="hours" :items="HOURS" :label="t('wsug_hours')" multiple chips closable-chips density="compact" hide-details="auto" :error-messages="hours.length ? '' : t('wsug_hours_none')" data-testid="suggestion-hours" />
          <v-text-field v-else v-model="form.cron" :label="t('wsug_cron')" density="compact" hide-details="auto" />
          <v-text-field v-model.number="form.budget_usd" type="number" min="0.05" max="50" step="0.5" :label="t('wsug_budget')" suffix="USD" density="compact" :hint="t('wsug_budget_hint', { spent })" persistent-hint />
        </div>

        <section data-testid="suggestion-lookers">
          <h3>{{ t('wsug_lookers') }}</h3>
          <p>{{ t('wsug_lookers_managers') }}<template v-if="members.length"> {{ t('wsug_lookers_members', { names: members.join(', ') }) }}</template></p>
          <p v-if="pages.length" data-testid="suggestion-pages">{{ t('wsug_pages', { pages: pages.join(', ') }) }}</p>
          <p>{{ t('wsug_lookers_hint') }} <button v-if="auth.canView('users')" type="button" @click="go('users?tab=users')">{{ t('wsug_lookers_open') }}</button></p>
        </section>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" role="alert">{{ error }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">{{ t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="hours?.length === 0 || form.on && !form.app && !form.groups.length" data-testid="suggestion-save" @click="save">{{ t('save') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import axios from 'axios'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import { ZALO_LOGO_URL } from '../../utils/channel'
import { useFocusBack } from '../../utils/focusBack'
import ProviderText from '../ProviderText.vue'
import { cronOf, hoursOf, type SuggestionReading } from './types'
import { useProblemText } from './problems'

const props = defineProps<{
  tenantId: string
  reading: SuggestionReading
  /** Opened to let the AI see the whole app: that is switched on, and waits to be saved. */
  wider?: boolean
}>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ saved: [reading: SuggestionReading]; go: [path: string] }>()
const { t, locale } = useI18n()
const auth = useAuthStore()
const problemText = useProblemText()
const focusBack = useFocusBack(() => open.value)

const HOURS = Array.from({ length: 24 }, (_, hour) => ({ value: hour, title: `${String(hour).padStart(2, '0')}:00` }))
const members = computed(() => (props.reading.lookers ?? []).map(l => l.name).filter(Boolean))
const pages = computed(() => props.reading.lookers?.find(l => !l.name)?.pages ?? [])
const spent = computed(() => new Intl.NumberFormat(locale.value, { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(props.reading.spent_usd ?? 0))
function go(page: string) {
  open.value = false
  emit('go', `/${props.tenantId}/${page}`)
}
const form = reactive({ on: false, app: false, groups: [] as string[], cron: '', budget_usd: 1 })
/** Null for a schedule that was written by hand: it is edited as it is. */
const hours = ref<number[] | null>(null)
const saving = ref(false)
const error = ref('')

watch(open, now => {
  if (!now) return
  const { on, app, saved, groups, cron, budget_usd } = props.reading
  // Opened for the first time it is to be switched on; nothing runs before it is saved.
  Object.assign(form, { on: on || !saved, app: app || !!props.wider, groups: groups.filter(g => g.chosen).map(g => g.id), cron, budget_usd })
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
p button { padding: 0; border: 0; background: none; color: var(--chat-link, rgb(var(--v-theme-primary))); font: inherit; font-weight: 600; cursor: pointer; }
p button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 4px; }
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
@media (pointer: coarse) { p button { min-height: 40px; } }
</style>
