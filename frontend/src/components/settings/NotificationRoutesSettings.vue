<template>
  <v-card class="pa-4 pa-sm-6" data-testid="notification-routes-settings">
    <div class="d-flex align-start flex-wrap ga-3 mb-5">
      <div class="flex-grow-1">
        <div class="text-subtitle-1 font-weight-bold mb-1">
          <v-icon start size="small">mdi-send-circle-outline</v-icon>
          {{ tr('title') }}
        </div>
        <div class="text-body-2 text-medium-emphasis">{{ tr('intro') }}</div>
      </div>
      <v-btn
        v-if="canManage"
        color="primary"
        prepend-icon="mdi-plus"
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
        class="pa-4"
        :data-testid="`notification-provider-${provider.value}`"
      >
        <div class="d-flex align-start flex-wrap ga-3 mb-3">
          <v-avatar :color="provider.color" variant="tonal" size="38">
            <v-icon size="20">{{ provider.icon }}</v-icon>
          </v-avatar>
          <div class="flex-grow-1">
            <div class="d-flex align-center flex-wrap ga-2">
              <span class="font-weight-bold">{{ provider.title }}</span>
              <v-chip size="x-small" variant="tonal" :color="providerStatus(provider.value).color">
                {{ providerStatus(provider.value).label }}
              </v-chip>
            </div>
            <div class="text-body-2 text-medium-emphasis mt-1">{{ tr(provider.description) }}</div>
          </div>
          <v-btn
            v-if="canManage"
            variant="tonal"
            size="small"
            prepend-icon="mdi-plus"
            :data-testid="`notification-route-add-${provider.value}`"
            @click="openCreate(provider.value)"
          >{{ tr('add') }}</v-btn>
        </div>

        <v-divider class="mb-2" />
        <div v-if="routesFor(provider.value).length === 0" class="text-body-2 text-medium-emphasis py-3">
          {{ tr('noRoutes') }}
        </div>
        <v-list v-else lines="two" bg-color="transparent" class="pa-0">
          <v-list-item
            v-for="routeItem in routesFor(provider.value)"
            :key="routeItem.id"
            class="px-0 notification-route-row"
            :data-testid="`notification-route-${routeItem.id}`"
          >
            <template #prepend>
              <v-icon :color="routeItem.enabled && routeItem.configured ? 'success' : 'grey'">
                {{ routeItem.enabled && routeItem.configured ? 'mdi-check-circle' : 'mdi-circle-outline' }}
              </v-icon>
            </template>
            <v-list-item-title class="font-weight-medium">{{ routeItem.name }}</v-list-item-title>
            <v-list-item-subtitle>
              {{ destinationLabel(routeItem) }}
            </v-list-item-subtitle>
            <template #append>
              <div class="d-flex align-center flex-wrap justify-end ga-2">
                <v-chip size="x-small" variant="tonal" :color="routeStatus(routeItem).color">
                  {{ routeStatus(routeItem).label }}
                </v-chip>
                <v-switch
                  v-if="canManage"
                  :model-value="routeItem.enabled"
                  color="primary"
                  density="compact"
                  hide-details
                  :disabled="pendingRouteId === routeItem.id || !routeItem.configured"
                  :aria-label="`${tr('enableRoute')} ${routeItem.name}`"
                  @update:model-value="toggleRoute(routeItem, Boolean($event))"
                />
                <v-btn
                  v-if="canManage"
                  variant="text"
                  size="small"
                  :loading="testingRouteId === routeItem.id"
                  :disabled="!!pendingRouteId || !routeItem.configured"
                  @click="testRoute(routeItem)"
                >{{ tr('test') }}</v-btn>
                <v-btn v-if="canManage" variant="text" size="small" :disabled="pendingRouteId === routeItem.id" @click="openEdit(routeItem)">{{ tr('edit') }}</v-btn>
              </div>
            </template>
          </v-list-item>
        </v-list>
      </v-card>
    </div>

    <v-dialog v-model="dialogOpen" max-width="620" persistent :aria-label="dialogTitle">
      <v-card>
        <v-card-title>{{ dialogTitle }}</v-card-title>
        <v-card-text>
          <v-alert v-if="formError" type="error" variant="tonal" density="compact" class="mb-4">
            {{ formError }}
          </v-alert>
          <v-text-field v-model="draft.name" :label="tr('routeName')" autocomplete="off" class="mb-2" />
          <v-select
            v-model="draft.provider"
            :label="tr('provider')"
            :items="providerItems"
            :disabled="Boolean(editingId)"
            class="mb-2"
          />
          <v-switch v-model="draft.enabled" :label="tr('enableRoute')" color="primary" class="mb-2" />

          <template v-if="draft.provider === 'resend'">
            <v-text-field v-model="draft.from" :label="tr('sender')" :hint="tr('senderHint')" persistent-hint class="mb-3" />
            <v-text-field v-model="draft.to" :label="tr('recipient')" :hint="tr('recipientHint')" persistent-hint class="mb-3" />
            <v-text-field
              v-model="draft.secret"
              :label="tr('resendKey')"
              type="password"
              autocomplete="new-password"
              :hint="secretHint"
              persistent-hint
            />
          </template>

          <template v-else-if="draft.provider === 'smtp'">
            <v-row dense>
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
            <v-text-field v-model="draft.smtp_user" :label="tr('smtpUser')" autocomplete="username" />
            <v-text-field v-model="draft.from" :label="tr('sender')" />
            <v-text-field v-model="draft.to" :label="tr('recipient')" :hint="tr('recipientHint')" persistent-hint class="mb-3" />
            <v-text-field
              v-model="draft.secret"
              :label="tr('smtpPassword')"
              type="password"
              autocomplete="new-password"
              :hint="secretHint"
              persistent-hint
            />
          </template>

          <template v-else>
            <v-text-field v-model="draft.chat_id" :label="tr('telegramChatId')" class="mb-3" />
            <v-text-field
              v-model="draft.secret"
              :label="tr('telegramToken')"
              type="password"
              autocomplete="new-password"
              :hint="secretHint"
              persistent-hint
            />
          </template>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="saving" @click="closeDialog">{{ tr('close') }}</v-btn>
          <v-btn color="primary" :loading="saving" @click="saveRoute">{{ tr('save') }}</v-btn>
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

const providers: Array<{ value: Provider; title: string; icon: string; color: string; description: NotificationRoutesMessageKey }> = [
  { value: 'smtp', title: 'SMTP', icon: 'mdi-email-fast-outline', color: 'blue', description: 'smtpDescription' },
  { value: 'resend', title: 'Resend', icon: 'mdi-email-sync-outline', color: 'purple', description: 'resendDescription' },
  { value: 'telegram', title: 'Telegram', icon: 'mdi-send-outline', color: 'cyan', description: 'telegramDescription' },
]
const providerItems = providers.map(provider => ({ title: provider.title, value: provider.value }))

const routes = ref<NotificationRoute[]>([])
const loading = ref(false)
const loadError = ref(false)
const dialogOpen = ref(false)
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

function destinationLabel(route: NotificationRoute) {
  if (route.provider === 'telegram') return route.chat_id || tr('unknownDestination')
  return route.to || tr('unknownDestination')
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
  replaceDraft(emptyDraft(provider))
  dialogOpen.value = true
}

function openEdit(route: NotificationRoute) {
  if (!canManage.value || pendingRouteId.value === route.id) return
  editingId.value = route.id
  editingHasSecret.value = route.has_secret
  originalSMTP.value = { host: route.smtp_host || '', port: route.smtp_port || 587, user: route.smtp_user || '' }
  formError.value = ''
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
.notification-route-row :deep(.v-list-item__append) {
  max-width: 60%;
}

@media (max-width: 700px) {
  .notification-route-row :deep(.v-list-item__append) {
    max-width: 100%;
    margin-inline-start: 8px;
  }
}
</style>
