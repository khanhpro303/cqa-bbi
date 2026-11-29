<template>
  <v-card class="pa-4 pa-sm-6" data-testid="notification-routes-settings">
    <div class="notification-header mb-5">
      <div class="notification-header__copy">
        <div class="d-flex align-center ga-2 text-subtitle-1 font-weight-bold mb-1">
          <v-icon size="20" color="primary">mdi-bell-cog-outline</v-icon>
          <span>{{ tr('title') }}</span>
        </div>
        <div class="text-body-2 text-medium-emphasis">{{ tr('intro') }}</div>
      </div>
      <v-btn
        v-if="canManage"
        color="primary"
        prepend-icon="mdi-plus"
        class="notification-header__cta"
        data-testid="notification-route-add"
        @click="openCreate()"
      >{{ tr('add') }}</v-btn>
    </div>

    <v-alert v-if="!canManage" type="info" variant="tonal" density="compact" class="mb-4">
      {{ tr('readOnly') }}
    </v-alert>
    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-4">
      <div class="d-flex align-center justify-space-between ga-3">
        <span>{{ tr('loadFailed') }}</span>
        <v-btn variant="text" size="small" :loading="loading" @click="loadRoutes">{{ tr('retry') }}</v-btn>
      </div>
    </v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-4" />

    <div v-else class="d-flex flex-column ga-4">
      <v-card
        v-for="provider in providers"
        :key="provider.value"
        variant="outlined"
        class="pa-4 pa-sm-5 notification-provider-card"
        :data-testid="`notification-provider-${provider.value}`"
      >
        <div class="provider-card-header">
          <div class="provider-card-identity">
            <NotificationProviderIcon :provider="provider.value" :size="40" variant="badge" />
            <div class="provider-card-copy">
              <div class="d-flex align-center flex-wrap ga-2">
                <span class="text-subtitle-1 font-weight-bold">{{ provider.title }}</span>
                <v-chip size="x-small" variant="tonal" :color="providerStatus(provider.value).color">
                  {{ providerStatus(provider.value).label }}
                </v-chip>
              </div>
              <div class="text-body-2 text-medium-emphasis mt-1">{{ tr(provider.description) }}</div>
            </div>
          </div>
          <v-btn
            v-if="canManage"
            variant="outlined"
            size="small"
            prepend-icon="mdi-plus"
            class="provider-add-btn"
            :data-testid="`notification-route-add-${provider.value}`"
            @click="openCreate(provider.value)"
          >{{ tr('add') }}</v-btn>
        </div>

        <v-divider class="my-3" />

        <div v-if="routesFor(provider.value).length === 0" class="notification-route-empty text-body-2 text-medium-emphasis">
          <div class="notification-route-icon-slot d-none d-sm-flex">
            <v-icon size="18" color="medium-emphasis">mdi-routes</v-icon>
          </div>
          <span>{{ tr('noRoutes') }}</span>
        </div>

        <div v-else class="notification-routes-list">
          <div
            v-for="routeItem in routesFor(provider.value)"
            :key="routeItem.id"
            class="notification-route-row"
            :data-testid="`notification-route-${routeItem.id}`"
          >
            <div class="notification-route-main">
              <div class="notification-route-icon-slot">
                <v-icon size="20" :color="routeStatusIcon(routeItem).color">
                  {{ routeStatusIcon(routeItem).icon }}
                </v-icon>
              </div>
              <div class="notification-route-info">
                <div class="notification-route-title-line">
                  <span class="notification-route-name font-weight-medium text-body-2">{{ routeItem.name }}</span>
                  <v-chip
                    size="x-small"
                    variant="tonal"
                    :color="routeStatus(routeItem).color"
                    class="notification-route-status-chip"
                  >
                    {{ routeStatus(routeItem).label }}
                  </v-chip>
                </div>
                <div
                  class="notification-route-dest text-caption text-medium-emphasis"
                  :title="destinationTitle(routeItem)"
                >
                  <v-icon size="14" class="flex-shrink-0">{{ destinationIcon(routeItem) }}</v-icon>
                  <span class="text-truncate">{{ destinationLabel(routeItem) }}</span>
                </div>
              </div>
            </div>

            <div v-if="canManage" class="notification-route-actions">
              <v-switch
                :model-value="routeItem.enabled"
                color="primary"
                density="compact"
                hide-details
                class="notification-route-switch"
                :disabled="pendingRouteId === routeItem.id || !routeItem.configured"
                :aria-label="`${tr('enableRoute')} ${routeItem.name}`"
                @update:model-value="toggleRoute(routeItem, Boolean($event))"
              />
              <v-divider vertical class="notification-route-divider d-none d-sm-block" />
              <div class="notification-route-buttons">
                <v-btn
                  variant="outlined"
                  size="small"
                  prepend-icon="mdi-send-check-outline"
                  class="notification-route-btn"
                  :loading="testingRouteId === routeItem.id"
                  :disabled="!!pendingRouteId || !routeItem.configured"
                  @click="testRoute(routeItem)"
                >{{ tr('test') }}</v-btn>
                <v-btn
                  variant="tonal"
                  size="small"
                  prepend-icon="mdi-pencil-outline"
                  class="notification-route-btn"
                  :disabled="pendingRouteId === routeItem.id"
                  @click="openEdit(routeItem)"
                >{{ tr('edit') }}</v-btn>
              </div>
            </div>
          </div>
        </div>
      </v-card>
    </div>

    <v-dialog v-model="dialogOpen" max-width="620" persistent :aria-label="dialogTitle">
      <v-card>
        <v-card-title class="d-flex align-center ga-3 pt-4 px-5">
          <NotificationProviderIcon :provider="draft.provider" :size="26" variant="badge" />
          <span class="text-truncate">{{ dialogTitle }}</span>
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" :disabled="saving" :aria-label="tr('close')" @click="closeDialog" />
        </v-card-title>
        <v-divider />
        <v-card-text class="pt-4 px-5">
          <v-alert v-if="formError" type="error" variant="tonal" density="compact" class="mb-4">
            {{ formError }}
          </v-alert>
          <v-text-field v-model="draft.name" :label="tr('routeName')" autocomplete="off" class="mb-3" />
          <v-select
            v-model="draft.provider"
            :label="tr('provider')"
            :items="providerItems"
            :disabled="Boolean(editingId)"
            class="mb-2"
          >
            <template #selection="{ item }">
              <div class="d-flex align-center ga-2">
                <NotificationProviderIcon :provider="item.value" :size="18" variant="mark" />
                <span>{{ item.title }}</span>
              </div>
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="undefined">
                <template #prepend>
                  <NotificationProviderIcon :provider="item.value" :size="20" variant="mark" class="mr-3" />
                </template>
                <v-list-item-title>{{ item.title }}</v-list-item-title>
              </v-list-item>
            </template>
          </v-select>
          <v-switch v-model="draft.enabled" :label="tr('enableRoute')" color="primary" class="mb-3" hide-details />

          <template v-if="draft.provider === 'resend'">
            <v-text-field v-model="draft.from" :label="tr('sender')" :hint="tr('senderHint')" persistent-hint class="mb-3" />
            <v-text-field v-model="draft.to" :label="tr('recipient')" :hint="tr('recipientHint')" persistent-hint class="mb-3" />
            <v-text-field
              v-model="draft.secret"
              :label="tr('resendKey')"
              :type="showSecret ? 'text' : 'password'"
              :append-inner-icon="showSecret ? 'mdi-eye-off' : 'mdi-eye'"
              autocomplete="new-password"
              :hint="secretHint"
              persistent-hint
              @click:append-inner="showSecret = !showSecret"
            />
          </template>

          <template v-else-if="draft.provider === 'smtp'">
            <v-row dense class="mb-1">
              <v-col cols="12" sm="8"><v-text-field v-model="draft.smtp_host" :label="tr('smtpHost')" /></v-col>
              <v-col cols="12" sm="4">
                <v-select
                  v-model.number="draft.smtp_port"
                  :label="tr('smtpPort')"
                  :items="[465, 587, 2525]"
                  :hint="tr('smtpPortHint')"
                  persistent-hint
                />
              </v-col>
            </v-row>
            <v-text-field v-model="draft.smtp_user" :label="tr('smtpUser')" autocomplete="username" class="mb-3" />
            <v-text-field v-model="draft.from" :label="tr('sender')" class="mb-3" />
            <v-text-field v-model="draft.to" :label="tr('recipient')" :hint="tr('recipientHint')" persistent-hint class="mb-3" />
            <v-text-field
              v-model="draft.secret"
              :label="tr('smtpPassword')"
              :type="showSecret ? 'text' : 'password'"
              :append-inner-icon="showSecret ? 'mdi-eye-off' : 'mdi-eye'"
              autocomplete="new-password"
              :hint="secretHint"
              persistent-hint
              @click:append-inner="showSecret = !showSecret"
            />
          </template>

          <template v-else>
            <v-text-field
              v-model="draft.chat_id"
              :label="tr('telegramChatId')"
              :hint="tr('telegramChatIdHint')"
              persistent-hint
              class="mb-3"
            />
            <v-text-field
              v-model="draft.secret"
              :label="tr('telegramToken')"
              :type="showSecret ? 'text' : 'password'"
              :append-inner-icon="showSecret ? 'mdi-eye-off' : 'mdi-eye'"
              autocomplete="new-password"
              :hint="secretHint"
              persistent-hint
              @click:append-inner="showSecret = !showSecret"
            />
          </template>
        </v-card-text>
        <v-divider />
        <v-card-actions class="px-5 py-3">
          <v-spacer />
          <v-btn variant="text" :disabled="saving" @click="closeDialog">{{ tr('close') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="saving" @click="saveRoute">{{ tr('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3500">{{ snackText }}</v-snackbar>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'
import NotificationProviderIcon from './NotificationProviderIcon.vue'
import { notificationRoutesText, type NotificationRoutesMessageKey } from './notificationRoutesLocale'

type Provider = 'smtp' | 'resend' | 'telegram'

export interface NotificationRoute {
  id: string
  name: string
  provider: Provider
  enabled: boolean
  configured: boolean
  has_secret: boolean
  from?: string
  to?: string
  smtp_host?: string
  smtp_port?: number
  smtp_user?: string
  chat_id?: string
}

interface RouteDraft {
  name: string
  provider: Provider
  enabled: boolean
  from: string
  to: string
  smtp_host: string
  smtp_port: number
  smtp_user: string
  chat_id: string
  secret: string
}

const props = defineProps<{ tenantId: string }>()
const { locale } = useI18n()
const auth = useAuthStore()
const canManage = computed(() => ['owner', 'admin'].includes(auth.tenantPerms.role))
const tr = (key: NotificationRoutesMessageKey) => notificationRoutesText(locale.value, key)

const providers: Array<{ value: Provider; title: string; description: NotificationRoutesMessageKey }> = [
  { value: 'smtp', title: 'SMTP', description: 'smtpDescription' },
  { value: 'resend', title: 'Resend', description: 'resendDescription' },
  { value: 'telegram', title: 'Telegram', description: 'telegramDescription' },
]
const providerItems = providers.map(provider => ({ title: provider.title, value: provider.value }))

const routes = ref<NotificationRoute[]>([])
const loading = ref(false)
const loadError = ref(false)
const dialogOpen = ref(false)
const showSecret = ref(false)
const editingId = ref('')
const editingHasSecret = ref(false)
const originalSMTP = ref<{ host: string; port: number; user: string }>()
const saving = ref(false)
const pendingRouteId = ref('')
const testingRouteId = ref('')
const formError = ref('')
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')
let loadToken = 0

const emptyDraft = (provider: Provider = 'resend'): RouteDraft => ({
  name: '', provider, enabled: true, from: '', to: '', smtp_host: '', smtp_port: 587,
  smtp_user: '', chat_id: '', secret: '',
})
const draft = reactive<RouteDraft>(emptyDraft())

function showSnack(message: string, color = 'success') {
  snackText.value = message
  snackColor.value = color
  snackbar.value = true
}

async function loadRoutes() {
  const requestedTenant = props.tenantId
  const token = ++loadToken
  loading.value = true
  loadError.value = false
  try {
    const { data } = await api.get(`/tenants/${requestedTenant}/settings/notification-routes`)
    if (token !== loadToken || requestedTenant !== props.tenantId) return
    routes.value = Array.isArray(data?.routes) ? data.routes : []
  } catch {
    if (token !== loadToken || requestedTenant !== props.tenantId) return
    loadError.value = true
  } finally {
    if (token === loadToken && requestedTenant === props.tenantId) loading.value = false
  }
}

function routesFor(provider: Provider) {
  return routes.value.filter(route => route.provider === provider)
}

function providerStatus(provider: Provider) {
  const providerRoutes = routesFor(provider)
  if (providerRoutes.some(route => route.enabled && route.configured)) return { label: tr('enabled'), color: 'success' }
  if (providerRoutes.some(route => route.configured)) return { label: tr('disabled'), color: 'warning' }
  return { label: tr('missing'), color: 'grey' }
}

function routeStatus(route: NotificationRoute) {
  if (!route.configured) return { label: tr('notConfigured'), color: 'error' }
  return route.enabled ? { label: tr('enabled'), color: 'success' } : { label: tr('disabled'), color: 'warning' }
}

function routeStatusIcon(route: NotificationRoute) {
  if (!route.configured) return { icon: 'mdi-alert-circle-outline', color: 'error' }
  return route.enabled
    ? { icon: 'mdi-check-circle', color: 'success' }
    : { icon: 'mdi-pause-circle-outline', color: 'warning' }
}

function destinationLabel(route: NotificationRoute) {
  if (route.provider === 'telegram') return route.chat_id || tr('unknownDestination')
  return route.to || tr('unknownDestination')
}

function destinationIcon(route: NotificationRoute) {
  return route.provider === 'telegram' ? 'mdi-account-group-outline' : 'mdi-email-outline'
}

function destinationTitle(route: NotificationRoute) {
  const dest = destinationLabel(route)
  if (route.provider === 'smtp' && route.smtp_host) {
    return `${route.smtp_host}:${route.smtp_port || 587} · ${dest}`
  }
  if (route.from) return `${route.from} → ${dest}`
  return dest
}

const dialogTitle = computed(() => editingId.value ? `${tr('edit')} ${draft.name}` : tr('add'))
const requireSMTPPassword = computed(() => {
  const original = originalSMTP.value
  return draft.provider === 'smtp' && !!original && editingHasSecret.value && !!draft.smtp_user.trim() &&
    (draft.smtp_host.trim() !== original.host || Number(draft.smtp_port) !== original.port || draft.smtp_user.trim() !== original.user)
})
const secretHint = computed(() => {
  if (requireSMTPPassword.value) return tr('smtpPasswordChanged')
  if (draft.provider === 'smtp' && !draft.smtp_user.trim()) return tr('smtpNoAuth')
  return editingHasSecret.value ? tr('secretSaved') : tr('secretRequired')
})

function replaceDraft(value: RouteDraft) {
  Object.assign(draft, value)
}

function openCreate(provider: Provider = 'resend') {
  if (!canManage.value) return
  editingId.value = ''
  editingHasSecret.value = false
  originalSMTP.value = undefined
  formError.value = ''
  showSecret.value = false
  replaceDraft(emptyDraft(provider))
  dialogOpen.value = true
}

function openEdit(route: NotificationRoute) {
  if (!canManage.value || pendingRouteId.value === route.id) return
  editingId.value = route.id
  editingHasSecret.value = route.has_secret
  originalSMTP.value = { host: route.smtp_host || '', port: route.smtp_port || 587, user: route.smtp_user || '' }
  formError.value = ''
  showSecret.value = false
  replaceDraft({
    name: route.name,
    provider: route.provider,
    enabled: route.enabled,
    from: route.from || '',
    to: route.to || '',
    smtp_host: route.smtp_host || '',
    smtp_port: route.smtp_port || 587,
    smtp_user: route.smtp_user || '',
    chat_id: route.chat_id || '',
    secret: '',
  })
  dialogOpen.value = true
}

function closeDialog() {
  if (saving.value) return
  dialogOpen.value = false
  formError.value = ''
  showSecret.value = false
}

function routePayload() {
  return {
    name: draft.name.trim(),
    provider: draft.provider,
    enabled: draft.enabled,
    from: draft.from.trim(),
    to: draft.to.trim(),
    smtp_host: draft.smtp_host.trim(),
    smtp_port: Number(draft.smtp_port) || 0,
    smtp_user: draft.smtp_user.trim(),
    chat_id: draft.chat_id.trim(),
    secret: draft.provider === 'smtp' && !draft.smtp_user.trim() ? '' : draft.secret,
  }
}

function validateDraft() {
  if (!draft.name.trim()) return tr('validationName')
  if (requireSMTPPassword.value && !draft.secret.trim()) return tr('smtpPasswordChanged')
  if ((draft.provider !== 'smtp' || draft.smtp_user.trim()) && !editingHasSecret.value && !draft.secret.trim()) return tr('secretRequired')
  if (draft.provider === 'smtp') {
    const port = Number(draft.smtp_port)
    if (!draft.smtp_host.trim() || ![465, 587, 2525].includes(port) || !draft.from.trim() || !draft.to.trim()) return tr('validationFields')
  }
  if (draft.provider === 'resend' && (!draft.from.trim() || !draft.to.trim())) return tr('validationFields')
  if (draft.provider === 'telegram' && !draft.chat_id.trim()) return tr('validationFields')
  return ''
}

async function saveRoute() {
  if (!canManage.value || saving.value || (editingId.value && pendingRouteId.value === editingId.value)) return
  formError.value = validateDraft()
  if (formError.value) return
  const requestedTenant = props.tenantId
  const routeId = editingId.value
  saving.value = true
  try {
    const url = `/tenants/${requestedTenant}/settings/notification-routes${routeId ? `/${routeId}` : ''}`
    const { data } = routeId ? await api.put(url, routePayload()) : await api.post(url, routePayload())
    if (requestedTenant !== props.tenantId) return
    const saved = data as NotificationRoute
    const index = routes.value.findIndex(route => route.id === saved.id)
    if (index >= 0) routes.value[index] = saved
    else routes.value.push(saved)
    dialogOpen.value = false
    showSnack(tr('saveSuccess'))
  } catch (error: any) {
    formError.value = error.response?.data?.error === 'notification_route_smtp_password_required'
      ? tr('smtpPasswordChanged')
      : error.response?.data?.details || tr('saveFailed')
  } finally {
    saving.value = false
  }
}

async function toggleRoute(route: NotificationRoute, enabled: boolean) {
  if (!canManage.value || pendingRouteId.value || (dialogOpen.value && editingId.value === route.id)) return
  const requestedTenant = props.tenantId
  pendingRouteId.value = route.id
  try {
    const { data } = await api.patch(`/tenants/${requestedTenant}/settings/notification-routes/${route.id}`, { enabled })
    if (requestedTenant !== props.tenantId) return
    const index = routes.value.findIndex(current => current.id === route.id)
    if (index >= 0) routes.value[index] = data
    showSnack(tr('saveSuccess'))
  } catch (error: any) {
    showSnack(error.response?.data?.error || tr('saveFailed'), 'error')
  } finally {
    pendingRouteId.value = ''
  }
}

async function testRoute(route: NotificationRoute) {
  if (!canManage.value || testingRouteId.value || !route.configured) return
  const requestedTenant = props.tenantId
  testingRouteId.value = route.id
  try {
    await api.post(`/tenants/${requestedTenant}/settings/notification-routes/${route.id}/test`)
    if (requestedTenant !== props.tenantId) return
    showSnack(tr('testAccepted'))
  } catch (error: any) {
    showSnack(error.response?.data?.details || tr('testFailed'), 'error')
  } finally {
    testingRouteId.value = ''
  }
}

watch(() => props.tenantId, loadRoutes)
onMounted(loadRoutes)

defineExpose({
  routes, loadRoutes, openCreate, openEdit, saveRoute, toggleRoute, testRoute,
  draft, canManage, providerStatus, routeStatus, dialogOpen, editingId, formError,
})
</script>

<style scoped>
.notification-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.notification-header__copy {
  flex: 1 1 auto;
  min-width: 0;
}

.notification-header__cta {
  flex: 0 0 auto;
  white-space: nowrap;
}

.provider-card-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.provider-card-identity {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  flex: 1 1 auto;
  min-width: 0;
}

.provider-card-copy {
  flex: 1 1 auto;
  min-width: 0;
}

.provider-add-btn {
  flex: 0 0 auto;
  white-space: nowrap;
}

.notification-route-empty {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 6px 0 2px;
}

.notification-routes-list {
  display: flex;
  flex-direction: column;
}

.notification-route-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 10px 0;
}

.notification-route-row + .notification-route-row {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.notification-route-main {
  display: flex;
  align-items: center;
  gap: 12px;
  flex: 1 1 0;
  min-width: 0;
}

.notification-route-icon-slot {
  width: 40px;
  flex: 0 0 40px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.notification-route-info {
  flex: 1 1 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.notification-route-title-line {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  min-width: 0;
}

.notification-route-name {
  min-width: 0;
  overflow-wrap: anywhere;
  line-height: 1.35;
}

.notification-route-status-chip {
  flex: 0 0 auto;
  white-space: nowrap;
}

.notification-route-dest {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  line-height: 1.35;
}

.notification-route-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: 0 0 auto;
  flex-wrap: nowrap;
}

.notification-route-switch {
  flex: 0 0 auto;
}

.notification-route-switch :deep(.v-selection-control) {
  min-height: 28px;
}

.notification-route-switch :deep(.v-switch__track) {
  margin: 0;
}

.notification-route-divider {
  height: 20px;
  align-self: center;
}

.notification-route-buttons {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: nowrap;
}

.notification-route-btn {
  white-space: nowrap;
  letter-spacing: normal;
}

@media (max-width: 640px) {
  .notification-header {
    flex-direction: column;
    align-items: stretch;
    gap: 12px;
  }

  .notification-header__cta {
    align-self: flex-start;
  }

  .provider-card-header {
    flex-direction: column;
    align-items: stretch;
  }

  .provider-add-btn {
    align-self: flex-start;
    margin-left: 52px;
  }

  .notification-route-row {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
    padding: 12px 0;
  }

  .notification-route-actions {
    padding-left: 52px;
    justify-content: space-between;
    width: 100%;
  }
}

@media (max-width: 420px) {
  .provider-add-btn {
    margin-left: 0;
  }

  .notification-route-actions {
    padding-left: 0;
  }
}
</style>
