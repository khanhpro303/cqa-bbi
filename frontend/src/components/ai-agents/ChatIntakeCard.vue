<!-- How every chat channel takes a message before an agent reads it. Each part
     is turned on for staff first, then for everyone; off is the old way. -->
<template>
  <v-card class="cqa-floating mb-4" variant="flat" elevation="0" data-testid="chat-intake">
    <div class="cqa-floating-head">
      <div class="flex-grow-1 intro">
        <h2>{{ t('ci_title') }}</h2>
        <p>{{ t('ci_intro') }}</p>
      </div>
    </div>
    <v-progress-linear v-if="loading" indeterminate color="primary" :aria-label="t('loading')" />
    <v-alert v-if="loadFailed" type="error" variant="tonal" density="compact" class="mx-4 mb-4" data-testid="chat-intake-error">
      {{ t('ci_load_failed') }}
      <v-btn variant="text" size="small" @click="load">{{ t('retry') }}</v-btn>
    </v-alert>
    <ul v-if="state" class="parts">
      <li v-for="part in PARTS" :key="part.key" class="part">
        <div class="about">
          <strong>{{ t(`ci_${part.key}`) }}</strong>
          <p>{{ t(`ci_${part.key}_desc`) }}</p>
        </div>
        <v-btn-toggle
          :model-value="state[part.key]"
          mandatory
          divided
          density="compact"
          variant="outlined"
          color="primary"
          class="modes"
          :disabled="!canEdit || saving"
          :aria-label="t(`ci_${part.key}`)"
          :data-testid="`chat-intake-${part.key}`"
          @update:model-value="mode => choose(part.key, mode as IntakeMode)"
        >
          <v-btn v-for="mode in part.modes" :key="mode" :value="mode" class="text-none" :data-testid="`chat-intake-${part.key}-${mode}`">{{ t(`ci_mode_${mode}`) }}</v-btn>
        </v-btn-toggle>
      </li>
    </ul>
    <p v-if="state && !canEdit" class="notes">{{ t('ci_admin_only') }}</p>

    <v-dialog :model-value="!!asking" max-width="520" @update:model-value="asking = null">
      <v-card v-if="asking && state" class="cqa-dialog" data-testid="chat-intake-confirm">
        <v-card-title>
          <v-icon color="warning">mdi-account-multiple-check-outline</v-icon>
          {{ t('ci_confirm_title') }}
        </v-card-title>
        <v-card-text>
          <p>{{ t(`ci_${asking}_all`) }}</p>
          <v-alert v-if="asking === 'session' && state.channels_without_keyword.length" type="warning" variant="tonal" density="compact" class="mt-3" data-testid="chat-intake-open-channels">
            {{ t('ci_open_channels') }}
            <div class="d-flex flex-wrap ga-1 mt-2">
              <v-chip v-for="channel in state.channels_without_keyword" :key="channel.id" size="small" variant="tonal">
                <ChannelLabel :channel-id="channel.id" :channel-type="channel.channel_type" :name="channel.name">{{ channel.name }}</ChannelLabel>
              </v-chip>
            </div>
          </v-alert>
        </v-card-text>
        <v-card-actions class="justify-end">
          <v-btn variant="outlined" @click="asking = null">{{ t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="saving" data-testid="chat-intake-confirm-all" @click="save(asking, 'all')">{{ t('ci_confirm_button') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import ChannelLabel from '../channels/ChannelLabel.vue'

type IntakeMode = 'off' | 'staff' | 'all'
type IntakePart = 'session' | 'history'
type IntakeState = Record<IntakePart, IntakeMode> & {
  channels_without_keyword: Array<{ id: string, name: string, channel_type: string }>
}
const PARTS: Array<{ key: IntakePart, modes: IntakeMode[] }> = [
  { key: 'session', modes: ['off', 'staff', 'all'] },
  { key: 'history', modes: ['off', 'staff', 'all'] },
]

const props = defineProps<{ tenantId: string, canEdit: boolean }>()
const emit = defineEmits<{ notify: [text: string, color: string] }>()
const { t } = useI18n()

const state = ref<IntakeState | null>(null)
const loading = ref(false)
const loadFailed = ref(false)
const saving = ref(false)
// The part that someone is about to turn on for everyone.
const asking = ref<IntakePart | null>(null)

const url = () => `/tenants/${props.tenantId}/settings/chat-intake`

async function load() {
  const tenant = props.tenantId
  loading.value = true
  loadFailed.value = false
  try {
    const { data } = await api.get<IntakeState>(url())
    if (tenant === props.tenantId) state.value = data
  } catch {
    if (tenant === props.tenantId) loadFailed.value = true
  } finally {
    if (tenant === props.tenantId) loading.value = false
  }
}

async function choose(part: IntakePart, mode: IntakeMode) {
  if (!state.value || mode === state.value[part]) return
  if (mode !== 'all') return save(part, mode)
  // A keyword may have been cleared on another page since the last load.
  await load()
  if (!loadFailed.value) asking.value = part
}

async function save(part: IntakePart, mode: IntakeMode) {
  const tenant = props.tenantId
  saving.value = true
  try {
    const { data } = await api.put<IntakeState>(url(), { [part]: mode })
    if (tenant === props.tenantId) {
      state.value = data
      asking.value = null
    }
    emit('notify', t('ci_saved'), 'success')
  } catch {
    emit('notify', t('ci_save_failed'), 'error')
  } finally {
    saving.value = false
  }
}

watch(() => props.tenantId, () => { state.value = null; asking.value = null; void load() }, { immediate: true })
</script>

<style scoped>
.cqa-floating { container: chat-intake / inline-size; }
.intro h2 { font-size: 1rem; font-weight: 650; line-height: 1.4; }
.parts { list-style: none; margin: 0; padding: 0; }
.part {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px 20px;
  padding: 14px 20px;
  border-top: 1px solid var(--cqa-line);
}
.about { min-width: 0; }
.about strong { font-weight: 600; }
.about p { margin: 2px 0 0; font-size: 0.8125rem; line-height: 1.5; color: var(--cqa-muted); }
.notes { margin: 0; padding: 12px 20px 16px; border-top: 1px solid var(--cqa-line); font-size: 0.8125rem; color: var(--cqa-muted); }
@container chat-intake (max-width: 640px) {
  .part { grid-template-columns: minmax(0, 1fr); }
  .modes { display: flex; width: 100%; height: 44px; }
  .modes :deep(.v-btn) { flex: 1 1 0; }
}
</style>
