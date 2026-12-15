<template>
  <div class="opening" data-testid="sm-opening">
    <div class="d-flex align-center ga-3">
      <v-avatar size="36" color="primary" variant="tonal"><v-icon icon="mdi-message-arrow-right-outline" /></v-avatar>
      <div class="flex-grow-1 min-w-0">
        <div class="text-title-small font-weight-bold">{{ $t('sm_open_title') }}</div>
        <div class="text-body-small text-medium-emphasis">{{ $t('sm_open_hint') }}</div>
      </div>
      <v-switch v-model="openFirst" color="primary" density="compact" hide-details inset class="flex-grow-0 flex-shrink-0" data-testid="sm-field-open-first" />
    </div>

    <div v-if="openFirst" class="mt-3">
      <div v-if="!customer" class="text-body-medium text-medium-emphasis" data-testid="sm-open-no-customer">{{ $t('sm_open_pick_customer') }}</div>
      <v-progress-linear v-else-if="loading" indeterminate color="primary" rounded />
      <v-alert v-else-if="!usable.length" type="warning" variant="tonal" density="compact" data-testid="sm-open-none">
        {{ $t('sm_open_none') }}
      </v-alert>
      <template v-else>
        <div class="text-body-small text-medium-emphasis mb-2">{{ $t('sm_open_where') }}</div>
        <div class="contacts" role="radiogroup">
          <button type="button" class="contact" :class="{ 'contact--on': contact === '' }" :aria-pressed="contact === ''" data-testid="sm-open-contact-auto"
            @click="contact = ''">
            <v-icon size="20" icon="mdi-auto-fix" class="contact-icon" />
            <span class="contact-body">
              <span class="contact-name">{{ $t('sm_open_auto') }}</span>
              <span class="contact-meta">{{ $t('sm_open_auto_hint', { where: usable[0].label }) }}</span>
            </span>
          </button>
          <button v-for="c in list" :key="c.key" type="button" class="contact" :class="{ 'contact--on': contact === c.key, 'contact--off': !c.usable }"
            :disabled="!c.usable" :aria-pressed="contact === c.key" :data-testid="`sm-open-contact-${c.kind}`" @click="contact = c.key">
            <v-icon size="20" :icon="kindIcon(c.kind)" class="contact-icon" />
            <span class="contact-body">
              <span class="contact-name">{{ c.label }}</span>
              <span class="contact-meta">{{ c.usable ? lastText(c.last_customer_at) : c.reason }}</span>
            </span>
          </button>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { contactLabel, type OpeningContact } from './openingContacts'

// SalesOpeningFields is the "Bot nhắn chào hàng trước" part of the mission
// form: the switch, and the chats where the bot can write to the customer
// first (GET /sales-missions/contacts), the one the customer wrote in last
// on top, only where the mission lets the bot sell (scope: all, private,
// group). A Zalo OA chat is only offered within Zalo's 7 days.

const props = defineProps<{ tenantId: string, customer: string, alertGroupId?: string, scope?: string }>()
const openFirst = defineModel<boolean>('openFirst', { default: false })
const contact = defineModel<string>('contact', { default: '' })
const { t } = useI18n()

const contacts = ref<OpeningContact[]>([])
const loading = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
let seq = 0

const list = computed(() => contacts.value.map(c => ({ ...c, label: labelOf(c) })))
const usable = computed(() => list.value.filter(c => c.usable))

function labelOf(c: OpeningContact): string {
  return contactLabel(c, t)
}
function kindIcon(kind: string): string {
  return kind === 'group' ? 'mdi-account-group-outline' : kind === 'personal' ? 'mdi-cellphone-message' : 'mdi-store-outline'
}
function lastText(at: string | null): string {
  if (!at) return t('sm_open_last_unknown')
  const mins = Math.max(0, Math.round((Date.now() - new Date(at).getTime()) / 60000))
  if (mins < 60) return t('sm_open_last_minutes', { n: Math.max(1, mins) })
  if (mins < 48 * 60) return t('sm_open_last_hours', { n: Math.round(mins / 60) })
  return t('sm_open_last_days', { n: Math.round(mins / 1440) })
}

async function load() {
  const code = props.customer.trim()
  const mine = ++seq
  if (!code || !openFirst.value) {
    contacts.value = []
    loading.value = false
    return
  }
  loading.value = true
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/sales-missions/contacts`, {
      params: { customer: code, alert_group_id: props.alertGroupId || undefined, scope: props.scope || undefined },
    })
    if (mine !== seq) return
    contacts.value = data.contacts || []
    // A chat picked before that is no longer reachable: back to automatic.
    if (contact.value && !contacts.value.some(c => c.key === contact.value && c.usable)) contact.value = ''
  } catch {
    if (mine === seq) contacts.value = []
  } finally {
    if (mine === seq) loading.value = false
  }
}
watch(() => [props.customer, props.alertGroupId, props.scope, openFirst.value], () => {
  clearTimeout(timer)
  timer = setTimeout(load, 250)
}, { immediate: true })
onBeforeUnmount(() => clearTimeout(timer))

defineExpose({ contacts, load, labelOf })
</script>

<style scoped>
.opening {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 12px;
  padding: 12px 14px;
}
.min-w-0 {
  min-width: 0;
}
.contacts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  gap: 8px;
}
.contact {
  display: flex;
  align-items: center;
  gap: 10px;
  text-align: left;
  padding: 8px 12px;
  border-radius: 10px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: rgb(var(--v-theme-surface));
  transition: border-color 0.15s, box-shadow 0.15s;
  cursor: pointer;
}
.contact:hover:not(:disabled, .contact--on) {
  border-color: rgba(var(--v-theme-primary), 0.5);
}
.contact--on {
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 0 0 0 1px rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.04);
}
.contact--off {
  opacity: 0.55;
  cursor: not-allowed;
}
.contact-icon {
  color: rgb(var(--v-theme-primary));
  flex: none;
}
.contact-body {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.contact-name {
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.3;
}
.contact-meta {
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.62);
  line-height: 1.3;
}
</style>
