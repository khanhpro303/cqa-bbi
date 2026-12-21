<template>
  <v-card class="connection-card" :class="{ 'connection-card--recommended': profile.recommended }" variant="flat">
    <div class="connection-card__head">
      <CarrierLogo :provider="profile.brand || profile.key" :brand="brand" />
      <div class="min-w-0 flex-grow-1">
        <div class="d-flex align-center flex-wrap ga-2">
          <span class="text-subtitle-1 font-weight-bold">{{ profile.name }}</span>
          <v-chip v-if="profile.recommended" size="x-small" color="primary" variant="flat" prepend-icon="mdi-star">{{ t('dropship_recommended') }}</v-chip>
          <v-chip size="x-small" variant="tonal">{{ t(profile.kind === 'aggregator' ? 'dropship_kind_aggregator' : 'dropship_kind_direct') }}</v-chip>
        </div>
        <p class="text-body-2 text-medium-emphasis mb-0 mt-1">{{ profile.summary }}</p>
      </div>
      <v-chip size="small" :color="health.color" variant="tonal" :prepend-icon="health.icon" class="flex-shrink-0">{{ health.text }}</v-chip>
    </div>

    <v-card-text class="pt-2">
      <v-alert v-if="profile.sandbox_only" type="info" variant="tonal" density="compact" class="mb-4">
        {{ t('dropship_vnpost_uat') }}
      </v-alert>
      <a v-if="profile.docs" :href="profile.docs" target="_blank" rel="noopener noreferrer" class="text-body-2 d-inline-flex align-center ga-1 mb-3">
        <v-icon size="16">mdi-book-open-variant</v-icon>{{ t('dropship_source_docs', { source: profile.name }) }}
      </a>

      <v-text-field
        v-for="field in profile.fields"
        :key="field.key"
        v-model.trim="values[field.key]"
        :label="localized(field, lang)"
        :type="field.secret ? 'password' : 'text'"
        :autocomplete="field.secret ? 'new-password' : 'off'"
        :placeholder="savedPlaceholder(field)"
        :hint="field.help && localizedHelp(field)"
        :persistent-hint="!!field.help"
        :rules="fieldRules(field)"
        :maxlength="field.max_length || undefined"
        :disabled="!connection.available"
        class="mb-2"
      />

      <div class="connection-card__switches">
        <v-switch
          v-if="bookingSwitch"
          v-model="enabled"
          :label="t('dropship_enabled')"
          color="primary"
          hide-details
          :disabled="!connection.available || !connection.configured && !values.token"
        />
        <v-switch
          v-model="sandbox"
          :label="t('dropship_sandbox')"
          color="warning"
          hide-details
          :disabled="!connection.available || profile.sandbox_only"
        />
      </div>
      <p v-if="sandbox && profile.key === 'goship'" class="text-caption text-medium-emphasis mt-1">{{ t('dropship_goship_sandbox_hint') }}</p>

      <div v-if="connection.webhook_url" class="mt-4">
        <div class="field-label mb-1">{{ t('dropship_webhook_url') }}</div>
        <div class="webhook-box">
          <code>{{ connection.webhook_url }}</code>
          <v-btn icon="mdi-content-copy" size="x-small" variant="text" :aria-label="t('dropship_copy')" @click="copy(connection.webhook_url)" />
        </div>
        <p v-if="!has('register_webhook')" class="text-caption text-medium-emphasis mt-1 mb-0">{{ t('dropship_webhook_manual_hint', { source: profile.name }) }}</p>
      </div>

      <div class="d-flex flex-wrap ga-2 mt-4">
        <v-btn
          color="primary"
          :disabled="!connection.available || !!busy"
          :loading="busy === 'save'"
          @click="save"
        >
          {{ t('dropship_save_connection') }}
        </v-btn>
        <v-btn v-if="has('test')" variant="tonal" prepend-icon="mdi-lan-check" :disabled="!connection.configured || unsaved || !!busy" :loading="busy === 'test'" @click="run('test')">
          {{ t('dropship_action_test') }}
        </v-btn>
        <v-btn
          v-if="has('register_webhook') && !connection.webhook_registered"
          variant="tonal"
          color="primary"
          prepend-icon="mdi-webhook"
          :disabled="!connection.configured || !connection.webhook_configured || unsaved || !!busy"
          :loading="busy === 'register_webhook'"
          @click="run('register_webhook')"
        >
          {{ t('dropship_action_register_webhook') }}
        </v-btn>
        <v-btn
          v-if="has('unregister_webhook') && connection.webhook_registered"
          variant="text"
          color="error"
          prepend-icon="mdi-webhook-off"
          :disabled="unsaved || !!busy"
          :loading="busy === 'unregister_webhook'"
          @click="run('unregister_webhook')"
        >
          {{ t('dropship_action_unregister_webhook') }}
        </v-btn>
        <v-btn
          v-if="has('sync_shipments')"
          variant="tonal"
          prepend-icon="mdi-cloud-sync-outline"
          :title="t('dropship_sync_hint')"
          :disabled="!connection.configured || unsaved || !!busy"
          :loading="busy === 'sync_shipments'"
          @click="run('sync_shipments')"
        >
          {{ t('dropship_action_sync_shipments') }}
        </v-btn>
      </div>
      <p v-if="has('sync_shipments') && connection.configured" class="text-caption text-medium-emphasis mt-1 mb-0">{{ t('dropship_sync_hint') }}</p>

      <p v-if="unsaved && profile.actions.length" class="text-caption text-warning mt-2 mb-0">{{ t('dropship_save_before_action') }}</p>

      <div v-if="has('simulate_webhook')" class="connection-card__simulate mt-4">
        <div class="field-label mb-2">{{ t('dropship_simulate_title') }}</div>
        <div class="d-flex flex-wrap align-center ga-2">
          <v-select
            v-model="simulateStatus"
            :items="statusItems"
            :label="t('dropship_simulate_status')"
            density="compact"
            hide-details
            class="connection-card__status"
          />
          <v-btn
            variant="tonal"
            prepend-icon="mdi-send-check-outline"
            :disabled="!connection.configured || !connection.sandbox || !connection.webhook_configured || unsaved || !!busy"
            :loading="busy === 'simulate_webhook'"
            @click="simulate"
          >
            {{ t('dropship_action_simulate_webhook') }}
          </v-btn>
          <v-btn v-if="simulatedCode" variant="text" size="small" @click="simulatedCode = ''">{{ t('dropship_simulate_new') }}</v-btn>
        </div>
        <p class="text-caption text-medium-emphasis mt-2 mb-0">
          {{ simulatedCode ? t('dropship_simulate_continue', { code: simulatedCode }) : t('dropship_simulate_hint') }}
        </p>
      </div>

      <v-alert v-if="result" :type="result.ok ? 'success' : 'warning'" variant="tonal" density="compact" class="mt-4" role="status">
        <div>{{ result.message }}</div>
        <ul v-if="result.webhooks?.length" class="connection-card__hooks">
          <li v-for="hook in result.webhooks" :key="hook.id">
            <code>{{ hook.endpoint }}</code>
            <v-chip v-if="hook.ours" size="x-small" color="success" variant="tonal" class="ml-1">{{ t('dropship_webhook_ours') }}</v-chip>
          </li>
        </ul>
      </v-alert>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CarrierLogo from '../CarrierLogo.vue'
import {
  localized, relativeTime,
  type ActionResult, type CarrierBrand, type ConnectionField, type ConnectionView, type SourceProfile,
} from './shipping'

// One shipping source's connection, drawn from its catalog profile: the
// fields to fill, the switches it supports and the actions it offers.
const props = defineProps<{
  profile: SourceProfile
  connection: ConnectionView
  brand?: CarrierBrand
  busy?: string
  result?: ActionResult | null
}>()
const emit = defineEmits<{
  save: [Record<string, unknown>]
  action: [string, Record<string, unknown>]
}>()
const { t, locale } = useI18n()
const lang = computed(() => String(locale.value))

// A direct carrier can be paused for booking. An aggregator (Goship) stays
// on: it also receives every shipment booked elsewhere, so turning it off
// would drop their updates.
const bookingSwitch = computed(() => props.profile.can_create && props.profile.kind !== 'aggregator')
const values = reactive<Record<string, string>>({})
const enabled = ref(false)
const sandbox = ref(false)
const simulateStatus = ref('')
const simulatedCode = ref('')

// A saved connection resets the form; secrets are never sent back, so their
// fields start empty and keep the saved value unless the admin types one.
watch(() => props.connection, connection => {
  for (const field of props.profile.fields) {
    values[field.key] = field.secret ? '' : String((connection as unknown as Record<string, unknown>)[field.key] ?? '')
  }
  enabled.value = connection.enabled
  sandbox.value = connection.sandbox
}, { immediate: true })

watch(() => props.result, result => {
  if (result?.shipment?.carrier_code?.startsWith('GSSIM')) simulatedCode.value = result.shipment.carrier_code
})

// Actions run on the saved environment; while the switch shows another one,
// they wait for a save so "remove webhook" never hits the wrong one.
const unsaved = computed(() => sandbox.value !== props.connection.sandbox)

const statusItems = computed(() => props.profile.statuses.map(status => ({ value: status.code, title: `${status.code} · ${status.label}` })))
watch(statusItems, items => {
  if (!items.some(item => item.value === simulateStatus.value)) simulateStatus.value = items.find(item => item.value === '902')?.value || items[0]?.value || ''
}, { immediate: true })

const health = computed(() => {
  const c = props.connection
  if (!c.available) return { color: 'warning', icon: 'mdi-clock-outline', text: t('dropship_connection_unavailable') }
  if (!c.configured) return { color: 'grey', icon: 'mdi-link-variant-off', text: t('dropship_connection_missing') }
  if (c.last_webhook_at) {
    return { color: 'success', icon: 'mdi-access-point-check', text: t('dropship_webhook_last', { time: relativeTime(c.last_webhook_at, locale.value) }) }
  }
  if (c.webhook_registered) return { color: 'info', icon: 'mdi-webhook', text: t('dropship_webhook_waiting') }
  return { color: 'success', icon: 'mdi-check-circle-outline', text: t('dropship_connection_configured') }
})

function has(action: string) {
  return props.profile.actions?.includes(action)
}

function localizedHelp(field: ConnectionField) {
  return locale.value.startsWith('en') && field.help_en ? field.help_en : field.help
}

function saved(field: ConnectionField) {
  const c = props.connection
  if (field.key === 'token') return c.configured
  if (field.key === 'webhook_secret') return !!c.webhook_configured
  if (field.key === 'partner_code') return !!c.partner_configured
  return false
}

function savedPlaceholder(field: ConnectionField) {
  return field.secret && saved(field) ? t('dropship_secret_saved') : undefined
}

function fieldRules(field: ConnectionField) {
  return [(value: unknown) => {
    const text = String(value ?? '')
    if (!text) return !field.required || field.secret && saved(field) || t('dropship_required')
    if (field.min_length && text.length < field.min_length) return t('dropship_field_length', { min: field.min_length, max: field.max_length || 200 })
    if (field.max_length && text.length > field.max_length) return t('dropship_field_length', { min: field.min_length || 1, max: field.max_length })
    return true
  }]
}

function save() {
  const payload: Record<string, unknown> = {
    // A source that books nothing (Goship) only receives: saving it makes
    // the chosen environment the active one.
    enabled: bookingSwitch.value ? enabled.value : true,
    sandbox: sandbox.value,
  }
  for (const field of props.profile.fields) {
    const value = values[field.key]?.trim() || ''
    if (field.secret) {
      if (value) payload[field.key] = value
    } else {
      payload[field.key] = value
    }
  }
  emit('save', payload)
}

function run(action: string) {
  emit('action', action, { sandbox: props.connection.sandbox })
}

function simulate() {
  emit('action', 'simulate_webhook', { sandbox: true, status: simulateStatus.value, code: simulatedCode.value || undefined })
}

async function copy(value: string) {
  await navigator.clipboard?.writeText(value)
}
</script>

<style scoped>
.connection-card {
  height: 100%;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
}

.connection-card__switches {
  display: flex;
  flex-wrap: wrap;
  column-gap: 24px;
}

.connection-card--recommended {
  border-color: rgb(var(--v-theme-primary));
  border-width: 2px;
}

.connection-card__head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 16px 16px 0;
}

.connection-card__simulate {
  padding: 12px;
  border: 1px dashed rgba(var(--v-theme-on-surface), 0.2);
  border-radius: 10px;
}

.connection-card__status {
  min-width: 220px;
  max-width: 320px;
}

.connection-card__hooks {
  margin: 6px 0 0;
  padding-left: 18px;
  font-size: 0.85rem;
}

.connection-card__hooks code,
.webhook-box code {
  overflow-wrap: anywhere;
}

.webhook-box {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 6px 10px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  font-size: 0.85rem;
}

.field-label {
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.75rem;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.min-w-0 {
  min-width: 0;
}

@media (max-width: 600px) {
  .connection-card__head {
    flex-wrap: wrap;
  }
}
</style>
