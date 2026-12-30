<template>
  <v-dialog :model-value="modelValue" max-width="640" @update:model-value="$emit('update:modelValue', $event)">
    <v-card data-testid="browser-create-dialog">
      <v-card-title class="d-flex align-center ga-2">
        <v-icon color="primary">mdi-web</v-icon>{{ $t('as_create_title') }}
      </v-card-title>
      <v-card-text>
        <v-alert v-if="unavailable" type="info" variant="tonal" density="compact" class="mb-3">{{ $t('as_create_unavailable') }}</v-alert>
        <v-alert v-else-if="!loading && !agentItems.length" type="info" variant="tonal" density="compact" class="mb-3" data-testid="browser-create-none">
          {{ $t('as_create_none') }}
        </v-alert>
        <v-select v-model="draft.agent_id" :items="agentItems" :label="$t('as_create_agent')" :loading="loading" data-testid="browser-create-agent" />
        <v-combobox
          v-if="openSites"
          v-model="draft.entry_url"
          :items="entryItems"
          :label="$t('as_create_entry')"
          :hint="$t('as_create_entry_open_hint')"
          persistent-hint
          :error-messages="draft.entry_url && !entryValid ? $t('as_create_entry_invalid') : undefined"
          :disabled="!draft.agent_id"
          class="mb-2"
          data-testid="browser-create-entry"
        />
        <v-select v-else v-model="draft.entry_url" :items="entryItems" :label="$t('as_create_entry')" :disabled="!draft.agent_id" data-testid="browser-create-entry" />
        <v-textarea
          v-model="draft.goal"
          :label="$t('as_create_goal')"
          :hint="$t('as_create_goal_hint')"
          persistent-hint
          rows="4"
          counter="4000"
          data-testid="browser-create-goal"
        />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="creating" :disabled="!valid" data-testid="browser-create-submit" @click="submit">
          {{ $t('as_create_submit') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { isExactHTTPSURL } from '../ai-agents/browserTypes'
import type { Agent } from '../ai-agents/types'
import { runtimeLabel } from './sessionFormat'
import type { BrowserGrant } from './types'

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  agents: Agent[]
  grants: BrowserGrant[]
  loading?: boolean
  unavailable?: boolean
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: boolean): void
  (event: 'created', id: string): void
  (event: 'notify', text: string, color?: string): void
}>()

const { t, te } = useI18n()
const draft = reactive({ agent_id: '', entry_url: '', goal: '' })
const creating = ref(false)

const agentItems = computed(() => props.grants
  .map(grant => props.agents.find(agent => agent.id === grant.agent_id))
  .filter((agent): agent is Agent => !!agent)
  .map(agent => ({ title: `${agent.name} · ${runtimeLabel(agent.runtime)}`, value: agent.id })))
const selectedGrant = computed(() => props.grants.find(grant => grant.agent_id === draft.agent_id))
const entryItems = computed(() => selectedGrant.value?.entries || [])
// With open websites the person may paste any HTTPS page; the server checks it again.
const openSites = computed(() => !!selectedGrant.value?.open_sites)
const entryValid = computed(() => entryItems.value.includes(draft.entry_url) || (openSites.value && isExactHTTPSURL(draft.entry_url || '')))
const valid = computed(() => !props.unavailable && !!draft.agent_id && entryValid.value && !!draft.goal.trim() && draft.goal.trim().length <= 4000)

watch(() => draft.agent_id, () => {
  if (!entryValid.value) draft.entry_url = entryItems.value[0] || ''
})
watch(agentItems, items => {
  if (!items.some(item => item.value === draft.agent_id)) draft.agent_id = items[0]?.value || ''
}, { immediate: true })

async function submit() {
  if (!valid.value || creating.value) return
  creating.value = true
  try {
    const { data } = await api.post(`/tenants/${props.tenantId}/browser-tasks`, {
      agent_id: draft.agent_id,
      entry_url: (draft.entry_url || '').trim(),
      goal: draft.goal.trim(),
    })
    draft.goal = ''
    emit('update:modelValue', false)
    emit('notify', t('as_create_done'), 'success')
    if (data?.id) emit('created', String(data.id))
  } catch (e: any) {
    const code = e?.response?.data?.error
    const reason = `as_err_${code}`
    emit('notify', t(code === 'ai_agents_off' ? 'ag_off_error' : te(reason) ? reason : 'as_create_failed'), 'error')
  } finally {
    creating.value = false
  }
}

defineExpose({ draft, submit, agentItems, entryItems, openSites, valid })
</script>
