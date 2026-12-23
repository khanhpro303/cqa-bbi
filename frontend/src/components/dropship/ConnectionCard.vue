<template>
  <v-card class="connection-card" :class="{ 'connection-card--recommended': profile.recommended }" variant="flat">
    <div class="connection-card__head">
      <CarrierLogo :provider="profile.brand || profile.key" :brand="brand" />
      <div class="min-w-0 flex-grow-1">
        <div class="d-flex align-center flex-wrap ga-2">
          <span class="text-subtitle-1 font-weight-bold">{{ profile.name }}</span>
          <v-chip v-if="profile.recommended" size="x-small" color="primary" variant="flat" prepend-icon="mdi-star">{{ t('dropship_recommended') }}</v-chip>
          <v-chip size="x-small" variant="tonal">{{ t(profile.kind === 'aggregator' ? 'dropship_kind_aggregator' : 'dropship_kind_direct') }}</v-chip>
          <v-chip v-if="sandbox" size="x-small" color="warning" variant="tonal" prepend-icon="mdi-flask-outline">{{ t('dropship_environment_sandbox') }}</v-chip>
        </div>
        <p class="text-body-2 text-medium-emphasis mb-0 mt-1">{{ profile.summary }}</p>
      </div>
      <v-chip size="small" :color="health.color" variant="tonal" :prepend-icon="health.icon" class="flex-shrink-0">{{ health.text }}</v-chip>
    </div>

    <v-card-text class="connection-card__body">
      <div class="connection-card__fields">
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
        />
      </div>

      <v-switch
        v-if="bookingSwitch"
        v-model="enabled"
        :label="t('dropship_enabled')"
        color="primary"
        hide-details
        class="mt-1"
        :disabled="!connection.available || !connection.configured && !values.token"
      />

      <!-- A source CQA cannot register with: the admin pastes this address there. -->
      <div v-if="connection.webhook_url && !has('register_webhook')" class="mt-3">
        <div class="field-label mb-1">{{ t('dropship_webhook_url') }}</div>
        <div class="webhook-box">
          <code>{{ connection.webhook_url }}</code>
          <v-btn icon="mdi-content-copy" size="x-small" variant="text" :aria-label="t('dropship_copy')" @click="copy(connection.webhook_url)" />
        </div>
        <p class="text-caption text-medium-emphasis mt-1 mb-0">{{ t('dropship_webhook_manual_hint', { source: profile.name }) }}</p>
      </div>

      <div class="connection-card__actions">
        <v-btn
          color="primary"
          variant="flat"
          prepend-icon="mdi-content-save-outline"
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
      <p v-if="has('sync_shipments') && connection.configured" class="text-caption text-medium-emphasis mt-2 mb-0">{{ t('dropship_sync_hint') }}</p>
      <!-- The switch may be folded away: the pending change shows here too. -->
      <p v-if="unsaved" class="text-caption text-warning mt-2 mb-0" role="status">
        {{ t(profile.actions.length ? 'dropship_save_before_action' : 'dropship_save_to_apply') }}
      </p>

      <v-alert v-if="result && !unsaved" :type="result.ok ? 'success' : 'warning'" variant="tonal" density="compact" class="mt-3" role="status">
        <div>{{ result.message }}</div>
        <ul v-if="result.webhooks?.length" class="connection-card__hooks">
          <li v-for="hook in result.webhooks" :key="hook.id">
            <code>{{ hook.endpoint }}</code>
            <v-chip v-if="hook.ours" size="x-small" color="success" variant="tonal" class="ml-1">{{ t('dropship_webhook_ours') }}</v-chip>
          </li>
        </ul>
      </v-alert>

      <!-- Environment, webhook upkeep and test tools: for whoever sets the
           connection up, folded away from daily use. -->
      <div class="connection-card__more" :class="{ 'is-open': detailsOpen }">
        <button
          type="button"
          class="connection-card__toggle"
          :aria-expanded="detailsOpen"
          :aria-controls="detailsId"
          data-testid="connection-details-toggle"
          @click="detailsOpen = !detailsOpen"
        >
          <v-icon size="18">mdi-tune-variant</v-icon>
          <span class="connection-card__toggle-title">{{ t('dropship_connection_details') }}</span>
          <span class="connection-card__toggle-hint" :class="{ 'text-warning': environmentChanged }">{{ detailsHint }}</span>
          <v-icon size="18" class="connection-card__chevron">mdi-chevron-down</v-icon>
        </button>
        <v-expand-transition>
          <div v-show="detailsOpen" :id="detailsId" class="connection-card__details">
            <section class="connection-card__block">
              <div class="field-label">{{ t('dropship_connection_environment') }}</div>
              <v-switch
                v-model="sandbox"
                :label="t('dropship_sandbox')"
                color="warning"
                hide-details
                density="compact"
                :disabled="!connection.available || profile.sandbox_only"
              />
              <p v-if="profile.sandbox_only" class="text-caption text-medium-emphasis mb-0">{{ t('dropship_vnpost_uat') }}</p>
              <p v-if="sandbox && profile.key === 'goship'" class="text-caption text-medium-emphasis mb-0">{{ t('dropship_goship_sandbox_hint') }}</p>
            </section>

            <!-- A registration outlives its secret: removing it never needs the URL. -->
            <section v-if="registeredHook || has('unregister_webhook') && connection.webhook_registered" class="connection-card__block">
              <div class="field-label">{{ t('dropship_webhook_url') }}</div>
              <div v-if="registeredHook && connection.webhook_url" class="webhook-box">
                <code>{{ connection.webhook_url }}</code>
                <v-btn icon="mdi-content-copy" size="x-small" variant="text" :aria-label="t('dropship_copy')" @click="copy(connection.webhook_url)" />
              </div>
              <div v-if="has('unregister_webhook') && connection.webhook_registered">
                <v-btn
                  variant="tonal"
                  color="error"
                  size="small"
                  prepend-icon="mdi-link-variant-off"
                  :disabled="unsaved || !!busy"
                  :loading="busy === 'unregister_webhook'"
                  @click="run('unregister_webhook')"
                >
                  {{ t('dropship_action_unregister_webhook') }}
                </v-btn>
              </div>
            </section>

            <section v-if="has('simulate_webhook')" class="connection-card__block connection-card__simulate">
              <div class="field-label">{{ t('dropship_simulate_title') }}</div>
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
              <p class="text-caption text-medium-emphasis mb-0">
                {{ simulatedCode ? t('dropship_simulate_continue', { code: simulatedCode }) : t('dropship_simulate_hint') }}
              </p>
            </section>

            <a v-if="profile.docs" :href="profile.docs" target="_blank" rel="noopener noreferrer" class="connection-card__docs">
              <v-icon size="16">mdi-book-open-variant</v-icon>{{ t('dropship_source_docs', { source: profile.name }) }}
            </a>
          </div>
        </v-expand-transition>
      </div>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CarrierLogo from '../CarrierLogo.vue'
import { useConnectionNotice } from '../../composables/connectionNotice'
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
const detailsOpen = ref(false)
const detailsId = `connection-details-${useId()}`

// Actions run on the saved connection and environment, then reload the form.
// While it holds edits they wait for a save, so a test never reports on the
// old token, "remove webhook" never hits the wrong environment, and typed
// values are not lost.
const environmentChanged = computed(() => sandbox.value !== props.connection.sandbox)
const { dirty: unsaved, markSaved } = useConnectionNotice(() => [sandbox.value, ...props.profile.fields.map(field => values[field.key])])

// A saved connection resets the form; secrets are never sent back, so their
// fields start empty and keep the saved value unless the admin types one.
watch(() => props.connection, connection => {
  for (const field of props.profile.fields) {
    values[field.key] = field.secret ? '' : String((connection as unknown as Record<string, unknown>)[field.key] ?? '')
  }
  enabled.value = connection.enabled
  sandbox.value = connection.sandbox
  markSaved(connection.configured)
}, { immediate: true })

watch(() => props.result, result => {
  if (result?.shipment?.carrier_code?.startsWith('GSSIM')) simulatedCode.value = result.shipment.carrier_code
})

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

// What the folded details hold, in one line: the environment the switch
// shows (and that Save sends), whether that is saved yet, and whether CQA is
// registered for the source's webhooks.
const detailsHint = computed(() => [
  t(sandbox.value ? 'dropship_connection_on_sandbox' : 'dropship_connection_on_live'),
  environmentChanged.value ? t('dropship_unsaved') : '',
  props.connection.webhook_registered ? t('dropship_webhook_on') : '',
].filter(Boolean).join(' · '))

// CQA registers this source's webhook itself, so its address is upkeep
// detail; a source without that action shows it up front to be pasted.
const registeredHook = computed(() => !!props.connection.webhook_url && has('register_webhook'))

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
  display: flex;
  flex-direction: column;
  height: 100%;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 16px;
  background: rgb(var(--v-theme-surface));
  transition: box-shadow 0.2s ease, border-color 0.2s ease;
}

.connection-card:hover {
  box-shadow: 0 10px 28px rgba(15, 23, 42, 0.08);
}

.connection-card--recommended {
  border-color: rgba(var(--v-theme-primary), 0.55);
  box-shadow: inset 4px 0 0 rgb(var(--v-theme-primary));
}

.connection-card--recommended:hover {
  box-shadow: inset 4px 0 0 rgb(var(--v-theme-primary)), 0 10px 28px rgba(15, 23, 42, 0.08);
}

.connection-card__head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 16px 16px 0;
}

.connection-card__body {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  padding-top: 14px;
}

.connection-card__fields {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 280px), 1fr));
  align-items: start;
  gap: 4px 16px;
}

.connection-card__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 14px;
}

/* The details sit at the card's foot, so cards in a row line up. */
.connection-card__more {
  margin-top: auto;
  padding-top: 14px;
}

.connection-card__toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 9px 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 12px;
  background: rgba(var(--v-theme-on-surface), 0.03);
  color: rgb(var(--v-theme-on-surface));
  font-size: 0.85rem;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.connection-card__toggle:hover {
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.connection-card__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.connection-card__toggle-title {
  flex-shrink: 0;
  font-weight: 700;
}

.connection-card__toggle-hint {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.78rem;
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.connection-card__chevron {
  flex-shrink: 0;
  margin-left: auto;
  transition: transform 0.2s ease;
}

.is-open .connection-card__toggle {
  border-bottom-left-radius: 0;
  border-bottom-right-radius: 0;
}

.is-open .connection-card__chevron {
  transform: rotate(180deg);
}

.connection-card__details {
  display: grid;
  gap: 14px;
  padding: 14px 12px 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-top: 0;
  border-radius: 0 0 12px 12px;
}

.connection-card__block {
  display: grid;
  gap: 6px;
  justify-items: start;
}

.connection-card__block > * {
  max-width: 100%;
}

.connection-card__block .webhook-box {
  width: 100%;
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

.connection-card__docs {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  justify-self: start;
  color: rgb(var(--v-theme-primary));
  font-size: 0.85rem;
  font-weight: 600;
  text-decoration: none;
}

.connection-card__docs:hover,
.connection-card__docs:focus-visible {
  text-decoration: underline;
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
  justify-content: space-between;
  gap: 4px;
  padding: 6px 6px 6px 10px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  font-size: 0.85rem;
}

.field-label {
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.75rem;
  font-weight: 700;
  letter-spacing: 0.02em;
}

.min-w-0 {
  min-width: 0;
}

@media (max-width: 600px) {
  .connection-card__head {
    flex-wrap: wrap;
  }

  .connection-card__toggle-hint {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .connection-card,
  .connection-card__toggle,
  .connection-card__chevron {
    transition: none;
  }
}
</style>
