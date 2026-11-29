<template>
  <div>
    <div class="text-caption text-grey mt-2 mb-1">{{ $t('campaign_alert_additional_outputs') }}</div>
    <NotificationRouteStatus :tenant-id="props.tenantId" :statuses="providerStatuses" :loading="routesLoading" :failed="routeLoadError" @retry="loadRoutes" />
    <v-card v-for="(o, idx) in model" :key="idx" variant="outlined" class="pa-3 mb-2">
      <div class="d-flex align-center mb-2">
        <v-chip size="x-small" :color="o.type === 'telegram' ? 'blue' : 'orange'" variant="tonal">
          {{ o.type === 'telegram' ? 'Telegram' : 'Email' }}
        </v-chip>
        <v-spacer />
        <v-btn icon="mdi-close" size="x-small" variant="text" @click="remove(idx)" />
      </div>

      <v-select
        :model-value="routeSelection(o)"
        :items="routeItems(o)"
        label="Đường gửi"
        density="compact"
        class="mb-2"
        hide-details
        :loading="routesLoading"
        @update:model-value="selectRoute(o, $event)"
      />

      <v-alert v-if="isLegacy(o)" type="info" variant="tonal" density="compact" class="mb-3">
        Đầu ra cũ đang dùng cấu hình riêng đã lưu. Chọn đường gửi để chuyển sang cấu hình dùng chung.
      </v-alert>
    </v-card>

    <v-btn variant="text" size="small" color="primary" :disabled="availableRoutes.length === 0" @click="add">
      <v-icon start>mdi-plus</v-icon>
      {{ $t('campaign_alert_add_channel') }}
    </v-btn>
  </div>
</template>

<script setup lang="ts">
import { toRef } from 'vue'
import NotificationRouteStatus from '../settings/NotificationRouteStatus.vue'
import { routeOptions, useNotificationRoutes, type NotificationRouteOption } from '../../composables/useNotificationRoutes'

export interface AlertOutput {
  type: string
  route_id?: string
  bot_token?: string
  chat_id?: string
  smtp_host?: string
  smtp_port?: number
  smtp_user?: string
  smtp_pass?: string
  from?: string
  to?: string
}

const props = defineProps<{ tenantId: string }>()
const model = defineModel<AlertOutput[]>({ default: () => [] })
const { routes, availableRoutes, providerStatuses, loading: routesLoading, loadError: routeLoadError, loadRoutes } = useNotificationRoutes(toRef(props, 'tenantId'))

function add() {
  const route = availableRoutes.value[0]
  if (!route) return
  model.value = [...model.value, { type: routeType(route.provider), route_id: route.id }]
}

function remove(idx: number) {
  model.value = model.value.filter((_, i) => i !== idx)
}

function routeType(provider: NotificationRouteOption['provider']) {
  return provider === 'telegram' ? 'telegram' : 'email'
}

function routeItems(output: AlertOutput) {
  const items = routeOptions(routes.value, output.route_id)
  if (isLegacy(output)) {
    items.unshift({ title: `Cấu hình riêng cũ · ${output.type === 'telegram' ? 'Telegram' : 'SMTP'}`, value: '__legacy__', props: { disabled: false } })
  }
  return items
}

function isLegacy(output: AlertOutput) {
  return !output.route_id && !!(output.bot_token || output.chat_id || output.smtp_host || output.smtp_port || output.smtp_user || output.smtp_pass || output.from || output.to)
}

function clearInlineCredentials(output: AlertOutput) {
  delete output.bot_token
  delete output.chat_id
  delete output.smtp_host
  delete output.smtp_port
  delete output.smtp_user
  delete output.smtp_pass
  delete output.from
  delete output.to
}

function routeSelection(output: AlertOutput) {
  return isLegacy(output) ? '__legacy__' : output.route_id || null
}

function selectRoute(output: AlertOutput, routeID?: string) {
  if (!routeID || routeID === '__legacy__') return
  const route = availableRoutes.value.find(candidate => candidate.id === routeID)
  if (!route) return
  output.type = routeType(route.provider)
  output.route_id = route.id
  clearInlineCredentials(output)
}
</script>
