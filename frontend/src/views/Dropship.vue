<template>
  <div class="dropship-page">
    <div class="d-flex align-start flex-wrap ga-3 mb-5">
      <div>
        <h1 class="text-h5 font-weight-bold">{{ t('nav_dropship') }}</h1>
        <p class="text-body-2 text-medium-emphasis mt-1 mb-0">{{ t('dropship_intro') }}</p>
      </div>
      <v-spacer />
      <v-btn
        variant="tonal"
        prepend-icon="mdi-refresh"
        :loading="loading"
        @click="loadAll"
      >
        {{ t('dropship_refresh_all') }}
      </v-btn>
    </div>

    <v-alert type="info" variant="tonal" class="mb-5" icon="mdi-cash-sync">
      <div class="font-weight-bold">{{ t('dropship_policy_title') }}</div>
      <div class="text-body-2">{{ t('dropship_policy_body') }}</div>
    </v-alert>

    <v-tabs v-model="tab" color="primary" show-arrows class="mb-4">
      <v-tab v-if="canWrite" value="create" prepend-icon="mdi-package-variant-plus">{{ t('dropship_create_tab') }}</v-tab>
      <v-tab value="shipments" prepend-icon="mdi-truck-check-outline">{{ t('dropship_shipments_tab') }}</v-tab>
      <v-tab v-if="isAdmin" value="connections" prepend-icon="mdi-connection">{{ t('dropship_connections_tab') }}</v-tab>
    </v-tabs>

    <v-window v-model="tab">
      <v-window-item v-if="canWrite" value="create">
        <v-alert v-if="!groups.length && !loading" type="warning" variant="tonal" class="mb-4">
          {{ t('dropship_no_groups') }}
        </v-alert>
        <v-alert v-if="!availableProviders.length && !loading" type="warning" variant="tonal" class="mb-4">
          {{ t('dropship_no_provider') }}
        </v-alert>

        <v-form ref="createFormRef" :disabled="creating" @submit.prevent="createShipment">
          <v-card class="mb-4">
            <v-card-title class="text-subtitle-1 font-weight-bold">{{ t('dropship_create_tab') }}</v-card-title>
            <v-card-text>
              <v-row>
                <v-col cols="12" md="4">
                  <v-select
                    v-model="draft.provider"
                    :items="availableProviders"
                    item-title="label"
                    item-value="value"
                    :label="t('dropship_provider')"
                    :rules="requiredRules"
                  >
                    <template #selection="{ item }">
                      <div class="d-flex align-center ga-2">
                        <CarrierLogo :provider="item.value" />
                        <span>{{ item.label }}</span>
                      </div>
                    </template>
                    <template #item="{ props: itemProps, item }">
                      <v-list-item v-bind="itemProps" role="option">
                        <template #prepend>
                          <CarrierLogo :provider="item.value" class="mr-3" />
                        </template>
                      </v-list-item>
                    </template>
                  </v-select>
                </v-col>
                <v-col cols="12" md="4">
                  <v-select
                    v-model="draft.crm_group_id"
                    :items="groups"
                    item-title="name"
                    item-value="id"
                    :label="t('dropship_group')"
                    :rules="requiredRules"
                  />
                </v-col>
                <v-col cols="12" md="4">
                  <v-select
                    v-model="draft.customer_code"
                    :items="selectedGroup?.customer_codes || []"
                    :label="t('dropship_customer_code')"
                    :rules="requiredRules"
                  />
                </v-col>
                <v-col cols="12">
                  <v-text-field
                    v-model.trim="draft.order_reference"
                    :label="t('dropship_order_ref')"
                    :rules="requiredRules"
                    maxlength="80"
                  />
                </v-col>
              </v-row>
            </v-card-text>
          </v-card>

          <v-row>
            <v-col cols="12" lg="7">
              <v-card height="100%">
                <v-card-title class="text-subtitle-1 font-weight-bold">{{ t('dropship_recipient') }}</v-card-title>
                <v-card-text>
                  <v-row>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.trim="draft.recipient.name" :label="t('dropship_recipient_name')" :rules="requiredRules" maxlength="160" />
                    </v-col>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.trim="draft.recipient.phone" :label="t('dropship_phone')" :rules="requiredRules" maxlength="20" inputmode="tel" />
                    </v-col>
                    <v-col cols="12">
                      <v-text-field v-model.trim="draft.recipient.address" :label="t('dropship_address')" :rules="requiredRules" maxlength="500" />
                    </v-col>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.trim="draft.recipient.province" :label="t('dropship_province')" :rules="requiredRules" maxlength="120" />
                    </v-col>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.trim="draft.recipient.district" :label="t('dropship_district')" maxlength="120" />
                    </v-col>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.trim="draft.recipient.ward" :label="t('dropship_ward')" :rules="requiredRules" maxlength="120" />
                    </v-col>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.trim="draft.recipient.street" :label="t('dropship_street')" maxlength="160" />
                    </v-col>
                    <template v-if="draft.provider === 'viettelpost'">
                      <v-col cols="12" sm="4">
                        <v-text-field v-model.number="draft.recipient.province_id" type="number" min="1" :label="t('dropship_province_id')" :rules="positiveRules" />
                      </v-col>
                      <v-col cols="12" sm="4">
                        <v-text-field v-model.number="draft.recipient.district_id" type="number" min="1" :label="t('dropship_district_id')" :hint="t('dropship_district_id_hint')" persistent-hint />
                      </v-col>
                      <v-col cols="12" sm="4">
                        <v-text-field v-model.number="draft.recipient.ward_id" type="number" min="1" :label="t('dropship_ward_id')" :rules="positiveRules" />
                      </v-col>
                    </template>
                <template v-else-if="draft.provider === 'vnpost'">
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.trim="draft.recipient.province_code" :label="t('dropship_vnpost_province')" :rules="requiredRules" maxlength="20" />
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.trim="draft.recipient.district_code" :label="t('dropship_vnpost_district')" :hint="t('dropship_district_id_hint')" maxlength="20" />
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.trim="draft.recipient.ward_code" :label="t('dropship_vnpost_ward')" :rules="requiredRules" maxlength="20" />
                  </v-col>
                </template>
                  </v-row>
                </v-card-text>
              </v-card>
            </v-col>
            <v-col cols="12" lg="5">
              <v-card height="100%">
                <v-card-title class="text-subtitle-1 font-weight-bold">{{ t('dropship_parcel') }}</v-card-title>
                <v-card-text>
                  <v-text-field v-model.trim="draft.parcel.description" :label="t('dropship_description')" :rules="requiredRules" maxlength="250" />
                  <v-row>
                    <v-col cols="12" sm="6">
                      <v-text-field v-model.number="draft.parcel.weight_grams" type="number" min="1" :label="t('dropship_weight')" :rules="positiveRules" />
                    </v-col>
                    <v-col cols="4" sm="2">
                      <v-text-field v-model.number="draft.parcel.length_cm" type="number" min="1" :label="t('dropship_length')" :rules="positiveRules" />
                    </v-col>
                    <v-col cols="4" sm="2">
                      <v-text-field v-model.number="draft.parcel.width_cm" type="number" min="1" :label="t('dropship_width')" :rules="positiveRules" />
                    </v-col>
                    <v-col cols="4" sm="2">
                      <v-text-field v-model.number="draft.parcel.height_cm" type="number" min="1" :label="t('dropship_height')" :rules="positiveRules" />
                    </v-col>
                  </v-row>
                  <v-text-field v-model.number="draft.parcel.declared_value" type="number" min="1" :label="t('dropship_declared_value')" :rules="positiveRules" />
                  <v-text-field
                    v-if="draft.provider === 'ghtk' || draft.provider === 'viettelpost' || draft.provider === 'vnpost'"
                    v-model.trim="draft.parcel.service_code"
                    :label="t(draft.provider === 'viettelpost' ? 'dropship_vtp_service_code' : 'dropship_service_code')"
                    :rules="draft.provider === 'ghtk' ? [] : requiredRules"
                    maxlength="80"
                  />
                </v-card-text>
              </v-card>
            </v-col>
          </v-row>

          <v-card v-if="draft.provider === 'ghtk' || draft.provider === 'viettelpost' || draft.provider === 'vnpost'" class="mt-4">
            <v-card-title class="text-subtitle-1 font-weight-bold">{{ t('dropship_sender') }}</v-card-title>
            <v-card-text>
              <v-row dense>
                <v-col cols="12" sm="6"><v-text-field v-model.trim="draft.sender.name" :label="t('dropship_sender_name')" :rules="requiredRules" /></v-col>
                <v-col cols="12" sm="6"><v-text-field v-model.trim="draft.sender.phone" :label="t('dropship_phone')" :rules="requiredRules" inputmode="tel" /></v-col>
                <v-col cols="12"><v-text-field v-model.trim="draft.sender.address" :label="t('dropship_address')" :rules="requiredRules" /></v-col>
                <v-col cols="12" sm="4"><v-text-field v-model.trim="draft.sender.province" :label="t('dropship_province')" :rules="requiredRules" /></v-col>
                <v-col cols="12" sm="4"><v-text-field v-model.trim="draft.sender.district" :label="t('dropship_district')" /></v-col>
                <v-col cols="12" sm="4"><v-text-field v-model.trim="draft.sender.ward" :label="t('dropship_ward')" :rules="requiredRules" /></v-col>
                <template v-if="draft.provider === 'viettelpost'">
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.number="draft.sender.province_id" type="number" min="1" :label="t('dropship_province_id')" :rules="positiveRules" />
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.number="draft.sender.district_id" type="number" min="1" :label="t('dropship_district_id')" :hint="t('dropship_district_id_hint')" persistent-hint />
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.number="draft.sender.ward_id" type="number" min="1" :label="t('dropship_ward_id')" :rules="positiveRules" />
                  </v-col>
                </template>
                <template v-else-if="draft.provider === 'vnpost'">
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.trim="draft.sender.province_code" :label="t('dropship_vnpost_province')" :rules="requiredRules" maxlength="20" />
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.trim="draft.sender.district_code" :label="t('dropship_vnpost_district')" :hint="t('dropship_district_id_hint')" maxlength="20" />
                  </v-col>
                  <v-col cols="12" sm="4">
                    <v-text-field v-model.trim="draft.sender.ward_code" :label="t('dropship_vnpost_ward')" :rules="requiredRules" maxlength="20" />
                  </v-col>
                </template>
              </v-row>
            </v-card-text>
          </v-card>

          <v-alert v-if="selectedConnection?.sandbox" type="info" variant="tonal" class="mt-4">
            {{ t('dropship_sandbox_hint') }}
          </v-alert>

          <v-card class="mt-4 pa-4">
            <div class="d-flex align-center flex-wrap ga-3">
              <div class="text-caption text-medium-emphasis flex-grow-1">
                {{ t('dropship_submit_hint') }}

              </div>
              <v-btn
                type="submit"
                color="primary"
                size="large"
                prepend-icon="mdi-truck-fast-outline"
                :loading="creating"
                :disabled="!groups.length || !availableProviders.length"
              >
                {{ lastCreateFailed ? t('dropship_retry') : t('dropship_submit') }}
              </v-btn>
            </div>
          </v-card>
        </v-form>
      </v-window-item>

      <v-window-item value="shipments">
        <v-form class="d-flex align-start ga-2 mb-3" @submit.prevent="searchShipments">
          <v-text-field
            v-model="shipmentSearch"
            :label="t('dropship_search_reference')"
            maxlength="100"
            density="compact"
            hide-details
            clearable
            @click:clear="resetShipmentSearch"
          />
          <v-btn type="submit" variant="tonal" prepend-icon="mdi-magnify">{{ t('dropship_search_submit') }}</v-btn>
        </v-form>
        <v-alert type="info" variant="tonal" class="mb-4">
          {{ t('dropship_accounting_flow_help') }}
        </v-alert>
        <div class="d-flex flex-wrap ga-2 mb-3">
          <v-btn size="small" :variant="awaitingOnly ? 'text' : 'tonal'" @click="awaitingOnly = false">
            {{ t('dropship_all_shipments') }}
          </v-btn>
          <v-btn size="small" :variant="awaitingOnly ? 'tonal' : 'text'" prepend-icon="mdi-tag-outline" @click="awaitingOnly = true">
            {{ t('dropship_waiting_filter', { count: pendingCount }) }}
          </v-btn>
        </div>
        <v-card :loading="loadingShipments">
          <v-card-text v-if="!visibleShipments.length && !loadingShipments" class="text-center text-medium-emphasis py-10">
            <v-icon size="42" class="mb-2">mdi-package-variant-closed</v-icon>
            <div>{{ t(awaitingOnly ? 'dropship_no_waiting_shipments' : 'dropship_empty') }}</div>
          </v-card-text>
          <v-expansion-panels v-else variant="accordion">
            <v-expansion-panel v-for="shipment in visibleShipments" :key="shipment.id">
              <v-expansion-panel-title>
                <div class="shipment-heading">
                  <div class="d-flex align-center ga-3">
                    <CarrierLogo :provider="shipment.provider" />
                    <div class="text-break">
                      <div class="font-weight-bold">{{ providerName(shipment.provider) }} · {{ shipment.carrier_code || shipment.client_ref }}</div>
                      <div class="text-caption text-medium-emphasis">{{ shipment.origin === 'carrier' ? t('dropship_source_carrier') : shipment.order_reference }}<template v-if="shipment.customer_code"> · {{ shipment.customer_code }}</template></div>
                    </div>
                  </div>
                  <div class="d-flex flex-wrap ga-2 justify-end">
                    <v-chip size="small" :color="shipmentStateColor(shipment.state)" variant="tonal">{{ shipment.sandbox ? t('dropship_sandbox') + ' · ' : '' }}{{ shippingStatus(shipment) }}</v-chip>
                    <v-chip size="small" color="primary" variant="tonal">{{ money(shipment.carrier_fee) }}</v-chip>
                    <v-chip size="small" :color="debtColor(shipment.debt_state)" variant="tonal">{{ statusLabel(shipment.debt_state) }}</v-chip>
                  </div>
                </div>
              </v-expansion-panel-title>
              <v-expansion-panel-text>
                <v-row dense>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_client_ref') }}</div><div class="font-monospace">{{ shipment.client_ref }}</div></v-col>
                  <v-col v-if="shipment.carrier_reference && shipment.origin === 'carrier'" cols="12" sm="6" md="3">
                    <div class="field-label">{{ t('dropship_carrier_reference') }}</div>
                    <div>{{ shipment.carrier_reference }}</div>
                  </v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_carrier_code') }}</div><div>{{ shipment.carrier_code || '—' }}</div></v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_fee') }}</div><div>{{ money(shipment.carrier_fee) }}</div></v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_debt') }}</div><div>{{ money(shipment.debt_amount) }}</div></v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_notice') }}</div><div>{{ shipment.tracking_notice ? statusLabel(shipment.tracking_notice) : '—' }}</div></v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_expense_ref') }}</div><div class="font-monospace">{{ shipment.expense_ref || '—' }}</div></v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_receipt_ref') }}</div><div class="font-monospace">{{ shipment.receipt_ref || '—' }}</div></v-col>
                  <v-col cols="12" sm="6" md="3"><div class="field-label">{{ t('dropship_payment_ref') }}</div><div class="font-monospace">{{ shipment.payment_ref || '—' }}</div></v-col>
                </v-row>
                <div class="d-flex flex-wrap ga-2 mt-4">
                  <v-btn v-if="canWrite && awaitingIdentity(shipment)" color="primary" size="small" variant="tonal"
                    prepend-icon="mdi-tag-plus-outline" @click="openIdentity(shipment)">
                    {{ t('dropship_assign_identity') }}
                  </v-btn>
                  <v-btn
                    v-if="canWrite && shipment.state !== 'rejected' && shipment.provider !== 'viettelpost'"
                    size="small"
                    variant="tonal"
                    prepend-icon="mdi-sync"
                    :loading="busyShipmentId === shipment.id"
                    @click="refreshShipment(shipment)"
                  >
                    {{ t('dropship_refresh') }}
                  </v-btn>
                  <v-chip v-else-if="shipment.provider === 'viettelpost'" size="small" prepend-icon="mdi-webhook" variant="tonal" color="info">
                    {{ t('dropship_vtp_webhook_tracking') }}
                  </v-chip>
                  <v-btn
                    v-if="canRefreshAccounting(shipment)"
                    size="small"
                    color="primary"
                    variant="tonal"
                    prepend-icon="mdi-book-refresh"
                    :loading="busyAccountingId === shipment.id"
                    @click="refreshAccounting(shipment)"
                  >
                    {{ t('dropship_accounting_refresh') }}
                  </v-btn>
                  <v-btn
                    v-if="isAdmin && canMarkPaid(shipment)"
                    size="small"
                    color="success"
                    variant="tonal"
                    prepend-icon="mdi-cash-check"
                    @click="openPayment(shipment)"
                  >
                    {{ t('dropship_mark_paid') }}
                  </v-btn>
                </div>
              </v-expansion-panel-text>
            </v-expansion-panel>
          </v-expansion-panels>
        </v-card>
      </v-window-item>

      <v-window-item value="connections">
        <v-alert v-if="!isAdmin" type="warning" variant="tonal">{{ t('dropship_admin_only') }}</v-alert>
        <v-row v-else>
          <v-col v-for="connection in connectionDrafts" :key="connection.provider" cols="12" md="6">
            <v-card height="100%" :class="{ 'opacity-70': !connection.available }">
              <v-card-title class="d-flex flex-wrap align-center ga-2">
                <CarrierLogo :provider="connection.provider" />
                <span>{{ providerName(connection.provider) }}</span>
                <v-spacer />
                <v-chip size="small" :color="connectionStatusColor(connection)" variant="tonal">
                  {{ connection.available ? (connection.configured ? t('dropship_connection_configured') : t('dropship_connection_missing')) : t('dropship_connection_unavailable') }}
                </v-chip>
              </v-card-title>
              <v-card-text>
                <v-alert v-if="connection.sandbox_only" type="info" variant="tonal" density="compact" class="mb-4">
                  {{ t('dropship_vnpost_uat') }}
                </v-alert>
                <v-alert v-if="!connection.available" type="info" variant="tonal" density="compact" class="mb-4">
                  {{ t('dropship_unavailable_hint') }}
                </v-alert>
                <v-text-field v-if="connection.provider === 'ghn' || connection.provider === 'vnpost'" v-model.trim="connection.shop_id" :label="t(connection.provider === 'vnpost' ? 'dropship_vnpost_customer' : 'dropship_shop_id')" :disabled="!connection.available" />
                <v-text-field
                  v-model="connection.token"
                  :label="t('dropship_token')"
                  type="password"
                  autocomplete="new-password"
                  :hint="t(connection.provider === 'viettelpost' ? 'dropship_vtp_token_hint' : 'dropship_token_hint')"
                  persistent-hint
                  :disabled="!connection.available"
                  class="mb-2"
                />
                <v-text-field
                  v-if="connection.provider === 'ghtk' || connection.provider === 'vnpost'"
                  v-model.trim="connection.partner_code"
                  :label="t(connection.provider === 'vnpost' ? 'dropship_vnpost_contract' : 'dropship_partner_code')"
                  :placeholder="connection.partner_configured ? t('dropship_rotate_token') : undefined"
                  type="password"
                  autocomplete="off"
                />
                <v-text-field
                  v-model="connection.webhook_secret"
                  :label="t(connection.provider === 'viettelpost' ? 'dropship_vtp_webhook_secret' : 'dropship_webhook_secret')"
                  :placeholder="connection.webhook_configured ? t('dropship_webhook_secret_saved') : undefined"
                  :hint="t(connection.provider === 'viettelpost' ? 'dropship_vtp_webhook_secret_hint' : 'dropship_webhook_secret_hint')"
                  :disabled="!connection.available"
                  :rules="webhookSecretRules"
                  type="password"
                  autocomplete="new-password"
                  persistent-hint
                  counter="200"
                  maxlength="200"
                  class="mb-2"
                />
                <v-switch v-model="connection.enabled" :label="t('dropship_enabled')" color="primary" :disabled="!connection.available || !connection.configured && !connection.token" />
                <v-switch v-model="connection.sandbox" :label="t('dropship_sandbox')" color="warning" :disabled="!connection.available || connection.sandbox_only" />
                <div v-if="connection.webhook_url" class="mb-4">
                  <div class="field-label mb-1">{{ t('dropship_webhook_url') }}</div>
                  <div class="webhook-box">
                    <code>{{ connection.webhook_url }}</code>
                    <v-btn icon="mdi-content-copy" size="x-small" variant="text" :aria-label="t('dropship_copy')" @click="copy(connection.webhook_url)" />
                  </div>
                </div>
                <v-btn
                  color="primary"
                  variant="tonal"
                  :disabled="!connection.available || !!savingProvider"
                  :loading="savingProvider === connection.provider"
                  @click="saveConnection(connection)"
                >
                  {{ t('dropship_save_connection') }}
                </v-btn>
              </v-card-text>
            </v-card>
          </v-col>
        </v-row>
      </v-window-item>
    </v-window>

    <v-dialog v-model="identityDialog" max-width="520">
      <v-card>
        <v-card-title>{{ t('dropship_assign_identity') }}</v-card-title>
        <v-card-subtitle v-if="identityShipment" class="d-flex align-center ga-2">
          <CarrierLogo :provider="identityShipment.provider" />
          <span>{{ providerName(identityShipment.provider) }} · {{ identityShipment.carrier_code }}</span>
        </v-card-subtitle>
        <v-card-text>
          <p class="text-body-2 mb-4">{{ t('dropship_assign_identity_help') }}</p>
          <v-alert v-if="identityOptionsFailed" type="error" variant="tonal" class="mb-3">
            {{ t('dropship_load_error') }}
            <v-btn size="small" variant="text" @click="loadIdentityGroups">{{ t('dropship_refresh') }}</v-btn>
          </v-alert>
          <v-autocomplete v-model="identity.customerCode" :items="identityCodes" :label="t('dropship_customer_code')"
            :loading="loadingIdentity" clearable />
          <v-autocomplete v-model="identity.groupId" :items="matchingIdentityGroups" item-title="name" item-value="id"
            :label="t('dropship_group')" :loading="loadingIdentity" clearable />
          <p v-if="identityMatches.length > 1" class="text-body-2 mb-3">{{ t('dropship_error_dropship_identity_choice_required') }}</p>
          <p class="text-body-2 mb-0">{{ t('dropship_import_tracking_only') }}</p>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="savingIdentity" @click="identityDialog = false">{{ t('cancel') }}</v-btn>
          <v-btn color="primary" :loading="savingIdentity"
            :disabled="loadingIdentity || identityMatches.length !== 1 || savingIdentity" @click="saveIdentity">
            {{ t('dropship_assign_identity') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="paymentDialog" max-width="480">
      <v-card>
        <v-card-title>{{ t('dropship_mark_paid') }}</v-card-title>
        <v-card-text>
          <template v-if="paymentShipment">
            <dl class="mb-3">
              <dt class="field-label">{{ t('dropship_customer_code') }}</dt>
              <dd class="mb-2">{{ paymentShipment.customer_code }}</dd>
              <dt class="field-label">{{ t('dropship_order_ref') }}</dt>
              <dd class="mb-2">{{ paymentShipment.origin === 'carrier' ? paymentShipment.carrier_reference || paymentShipment.carrier_code : paymentShipment.order_reference }}</dd>
              <dt class="text-caption text-medium-emphasis">{{ t('dropship_provider') }}</dt>
              <dd class="d-flex align-center ga-2">
                <CarrierLogo :provider="paymentShipment.provider" />
                <span>{{ providerName(paymentShipment.provider) }}</span>
              </dd>
            </dl>
            <v-alert type="warning" variant="tonal" density="compact" class="mb-4">
              {{ t('dropship_payment_help', { amount: money(paymentShipment.debt_amount) }) }}
            </v-alert>
          </template>
          <v-text-field v-model.trim="payment.reference" :label="t('dropship_payment_ref')" :rules="requiredRules" />
          <v-text-field
            v-model.trim="payment.accountSuffix"
            :label="t('dropship_payment_account_suffix')"
            :hint="t('dropship_payment_account_suffix_hint')"
            :rules="paymentAccountRules"
            maxlength="4"
            autocomplete="off"
            autocapitalize="characters"
            persistent-hint
          />
          <v-text-field
            v-model.number="payment.amount"
            :label="t('dropship_payment_amount')"
            type="number"
            min="1"
            step="1"
            :rules="paymentAmountRules"
          />
          <v-text-field v-model="payment.date" :label="t('dropship_payment_date')" type="date" :max="maxPaymentDate" :rules="paymentDateRules" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="paymentDialog = false">{{ t('cancel') }}</v-btn>
          <v-btn color="success" :loading="savingPayment" :disabled="!paymentValid" @click="savePayment">{{ t('dropship_mark_paid') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar.show" :color="snackbar.color" timeout="5000" role="status">
      {{ snackbar.text }}
    </v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import api from '../api'
import CarrierLogo from '../components/CarrierLogo.vue'
import { useTenantEventRefresh } from '../composables/useTenantEvents'
import { useAuthStore } from '../stores/auth'

type Provider = 'ghn' | 'ghtk' | 'viettelpost' | 'vnpost'

interface Connection {
  provider: Provider
  configured: boolean
  enabled: boolean
  sandbox: boolean
  sandbox_only: boolean
  shop_id: string
  webhook_url?: string
  available: boolean
  token?: string
  partner_code?: string
  partner_configured?: boolean
  webhook_secret?: string
  webhook_configured?: boolean
}

interface CRMGroup {
  id: string
  name: string
  customer_codes: string[]
}

interface Shipment {
  id: string
  client_ref: string
  origin?: string
  assigned_at?: string
  carrier_reference?: string
  provider: Provider
  crm_group_id: string
  customer_code: string
  order_reference: string
  carrier_code: string
  carrier_status: string
  carrier_fee: number | null
  sandbox: boolean
  state: string
  tracking_notice: string
  debt_state: string
  debt_amount: number
  receipt_ref?: string
  expense_ref?: string
  payment_ref?: string
}

const providerLabels: Record<Provider, string> = {
  ghn: 'Giao Hàng Nhanh',
  ghtk: 'Giao Hàng Tiết Kiệm',
  viettelpost: 'Viettel Post',
  vnpost: 'Vietnam Post',
}

const route = useRoute()
const authStore = useAuthStore()
const { t, locale } = useI18n()
const tenantId = computed(() => String(route.params.tenantId || ''))
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const canWrite = computed(() => authStore.canEdit('orders'))
const baseURL = computed(() => `/tenants/${tenantId.value}/dropship`)
const tab = ref('shipments')
const connections = ref<Connection[]>([])
const connectionDrafts = ref<Connection[]>([])
const groups = ref<CRMGroup[]>([])
const shipments = ref<Shipment[]>([])
const loading = ref(false)
const loadingShipments = ref(false)
const awaitingOnly = ref(false)
const shipmentSearch = ref<string | null>('')
const appliedShipmentSearch = ref('')
const pendingCount = computed(() => shipments.value.filter(awaitingIdentity).length)
const visibleShipments = computed(() => awaitingOnly.value ? shipments.value.filter(awaitingIdentity) : shipments.value)
let shipmentRequest = 0
const creating = ref(false)
const busyShipmentId = ref('')
const busyAccountingId = ref('')
const savingProvider = ref('')
const savingPayment = ref(false)
const createFormRef = ref<{ validate: () => Promise<{ valid: boolean }> } | null>(null)
const snackbar = reactive({ show: false, text: '', color: 'success' })

function emptyRecipient() {
  return {
    name: '', phone: '', address: '', province: '', district: '', ward: '', street: '',
    province_code: '', district_code: '', ward_code: '',
    province_id: null as number | null, district_id: null as number | null, ward_id: null as number | null,
  }
}

function defaultParcel() {
  return { description: '', weight_grams: 500, length_cm: 20, width_cm: 15, height_cm: 10, declared_value: 0, service_code: '' }
}

const requestIds = new Map<string, string>()
const failedRequests = reactive(new Set<string>())
const draft = reactive({
  provider: '' as Provider | '',
  crm_group_id: '',
  customer_code: '',
  order_reference: '',
  sender: { name: '', phone: '', address: '', province: '', district: '', ward: '', province_code: '', district_code: '', ward_code: '', province_id: null as number | null, district_id: null as number | null, ward_id: null as number | null },
  recipient: emptyRecipient(),
  parcel: defaultParcel(),
})

const selectedConnection = computed(() => connections.value.find(connection => connection.provider === draft.provider))
const draftRequestKey = computed(() => JSON.stringify([selectedConnection.value?.sandbox, draft.order_reference.trim().toUpperCase()]))
const lastCreateFailed = computed(() => failedRequests.has(draftRequestKey.value))

const selectedGroup = computed(() => groups.value.find(group => group.id === draft.crm_group_id))
const availableProviders = computed(() => connections.value
  .filter(connection => connection.available && connection.configured && connection.enabled)
  .map(connection => ({ value: connection.provider, label: providerName(connection.provider) })))
const requiredRules = computed(() => [(value: unknown) => !!String(value ?? '').trim() || t('dropship_required')])
const positiveRules = computed(() => [(value: unknown) => Number(value) > 0 || t('dropship_positive')])
const webhookSecretRules = computed(() => [
  (value: unknown) => !String(value || '') || (String(value).length >= 24 && String(value).length <= 200) || t('dropship_webhook_secret_length'),
])

watch(() => draft.crm_group_id, () => {
  const codes = selectedGroup.value?.customer_codes || []
  if (!codes.includes(draft.customer_code)) draft.customer_code = codes[0] || ''
})

watch(availableProviders, providers => {
  if (!providers.some(provider => provider.value === draft.provider)) draft.provider = providers[0]?.value || ''
}, { immediate: true })

function notify(text: string, color = 'success') {
  snackbar.text = text
  snackbar.color = color
  snackbar.show = true
}

function errorText(error: unknown, fallback: string) {
  const message = (error as { response?: { data?: { error?: string; message?: string } } })?.response?.data
  if (message?.error) {
    const key = 'dropship_error_' + message.error
    const localized = t(key)
    if (localized !== key) return localized
  }
  return message?.message || fallback
}

async function loadConnections(savedProvider?: Provider) {
  const { data } = await api.get<{ connections: Connection[] }>(`${baseURL.value}/connections`)
  connections.value = data.connections || []
  connectionDrafts.value = connections.value.map(connection => {
    const draft = savedProvider && savedProvider !== connection.provider
      ? connectionDrafts.value.find(item => item.provider === connection.provider)
      : undefined
    return draft ?? { ...connection, token: '', webhook_secret: '' }
  })
}

async function loadGroups() {
  const { data } = await api.get(`${baseURL.value}/groups`)
  groups.value = data.groups || []
}

async function loadShipments(showLoading = true) {
  const request = ++shipmentRequest
  if (showLoading) loadingShipments.value = true
  try {
    const { data } = await api.get(`${baseURL.value}/shipments`, appliedShipmentSearch.value
      ? { params: { q: appliedShipmentSearch.value } }
      : undefined)
    if (request === shipmentRequest) shipments.value = data.shipments || []
  } catch (err) {
    if (request === shipmentRequest) throw err
  } finally {
    if (request === shipmentRequest) loadingShipments.value = false
  }
}

async function searchShipments() {
  appliedShipmentSearch.value = shipmentSearch.value?.trim() || ''
  awaitingOnly.value = false
  shipments.value = []
  try {
    await loadShipments()
  } catch (err) {
    notify(errorText(err, t('dropship_search_failed')), 'error')
  }
}

function resetShipmentSearch() {
  shipmentSearch.value = ''
  void searchShipments()
}

function awaitingIdentity(shipment: Shipment) {
  return shipment.origin === 'carrier' && !shipment.assigned_at
}

const identityDialog = ref(false)
const identityShipment = ref<Shipment | null>(null)
const identityGroups = ref<CRMGroup[]>([])
const loadingIdentity = ref(false)
const savingIdentity = ref(false)
const identityOptionsFailed = ref(false)
const identity = reactive<{ customerCode: string | null; groupId: string | null }>({
  customerCode: null,
  groupId: null,
})
const matchingIdentityGroups = computed(() => identityGroups.value.filter(group =>
  !identity.customerCode || group.customer_codes.includes(identity.customerCode)))
const identityCodes = computed(() => [...new Set(identityGroups.value
  .filter(group => !identity.groupId || group.id === identity.groupId)
  .flatMap(group => group.customer_codes))].sort())
const identityMatches = computed(() => {
  if (!identity.customerCode && !identity.groupId) return []
  return matchingIdentityGroups.value.filter(group => !identity.groupId || group.id === identity.groupId)
    .flatMap(group => group.customer_codes.filter(code => !identity.customerCode || code === identity.customerCode)
      .map(code => ({ groupId: group.id, code })))
})

async function loadIdentityGroups() {
  if (loadingIdentity.value) return
  loadingIdentity.value = true
  identityOptionsFailed.value = false
  try {
    const { data } = await api.get(`${baseURL.value}/identity-options`)
    identityGroups.value = data.groups || []
  } catch {
    identityOptionsFailed.value = true
  } finally {
    loadingIdentity.value = false
  }
}

function openIdentity(shipment: Shipment) {
  identityShipment.value = shipment
  identity.customerCode = null
  identity.groupId = null
  identityGroups.value = []
  identityDialog.value = true
  void loadIdentityGroups()
}

async function saveIdentity() {
  if (!identityShipment.value || identityMatches.value.length !== 1 || savingIdentity.value) return
  try {
    savingIdentity.value = true
    const { data } = await api.patch(`${baseURL.value}/shipments/${identityShipment.value.id}/identity`, {
      customer_code: identity.customerCode || '',
      crm_group_id: identity.groupId || '',
      bill_shipping: false,
    })
    replaceShipment(data.shipment)
    identityDialog.value = false
    notify(t('dropship_identity_saved'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    savingIdentity.value = false
  }
}

async function loadAll() {
  loading.value = true
  try {
    await Promise.all([loadConnections(), loadGroups(), loadShipments()])
  } catch (error) {
    notify(errorText(error, t('dropship_load_error')), 'error')
  } finally {
    loading.value = false
  }
}

function trimmedOptional(value: string) {
  const trimmed = value.trim()
  return trimmed || undefined
}

function positiveOrNull(value: number | null) {
  return Number(value) > 0 ? Number(value) : null
}

async function createShipment() {
  const validation = await createFormRef.value?.validate()
  const connection = selectedConnection.value
  if (!validation?.valid || creating.value || !connection) return
  const requestKey = draftRequestKey.value
  const requestId = requestIds.get(requestKey) ?? crypto.randomUUID()
  requestIds.set(requestKey, requestId)
  creating.value = true
  try {
    const { data } = await api.post(`${baseURL.value}/shipments`, {
      request_id: requestId,
      provider: draft.provider,
      sandbox: connection.sandbox,
      crm_group_id: draft.crm_group_id,
      customer_code: draft.customer_code,
      order_reference: draft.order_reference,
      recipient: {
        name: draft.recipient.name,
        phone: draft.recipient.phone,
        address: draft.recipient.address,
        province: draft.recipient.province,
        district: trimmedOptional(draft.recipient.district),
        ward: draft.recipient.ward,
        street: trimmedOptional(draft.recipient.street),
        province_id: draft.provider === 'viettelpost' ? Number(draft.recipient.province_id) : undefined,
        district_id: draft.provider === 'viettelpost' ? positiveOrNull(draft.recipient.district_id) : undefined,
        ward_id: draft.provider === 'viettelpost' ? Number(draft.recipient.ward_id) : undefined,
        province_code: draft.provider === 'vnpost' ? draft.recipient.province_code : undefined,
        district_code: draft.provider === 'vnpost' ? draft.recipient.district_code : undefined,
        ward_code: draft.provider === 'vnpost' ? draft.recipient.ward_code : undefined,
      },
      sender: draft.provider === 'ghtk' || draft.provider === 'viettelpost' || draft.provider === 'vnpost' ? {
        name: draft.sender.name,
        phone: draft.sender.phone,
        address: draft.sender.address,
        province: draft.sender.province,
        district: trimmedOptional(draft.sender.district),
        ward: draft.sender.ward,
        province_id: draft.provider === 'viettelpost' ? Number(draft.sender.province_id) : undefined,
        district_id: draft.provider === 'viettelpost' ? positiveOrNull(draft.sender.district_id) : undefined,
        ward_id: draft.provider === 'viettelpost' ? Number(draft.sender.ward_id) : undefined,
        province_code: draft.provider === 'vnpost' ? draft.sender.province_code : undefined,
        district_code: draft.provider === 'vnpost' ? draft.sender.district_code : undefined,
        ward_code: draft.provider === 'vnpost' ? draft.sender.ward_code : undefined,
      } : undefined,
      parcel: {
        description: draft.parcel.description,
        weight_grams: Number(draft.parcel.weight_grams),
        length_cm: Number(draft.parcel.length_cm),
        width_cm: Number(draft.parcel.width_cm),
        height_cm: Number(draft.parcel.height_cm),
        declared_value: Number(draft.parcel.declared_value),
        service_code: trimmedOptional(draft.parcel.service_code),
      },
    })
    const shipment = (data.shipment || data) as Shipment
    if (shipment.state === 'rejected') {
      replaceShipment(shipment.id ? shipment : undefined)
      failedRequests.add(requestKey)
      notify(t('dropship_rejected_hint'), 'error')
      return
    }
    if (appliedShipmentSearch.value) {
      resetShipmentSearch()
    }
    if (shipment.id) shipments.value = [shipment, ...shipments.value.filter(item => item.id !== shipment.id)]
    if (shipment.state !== 'created') {
      failedRequests.add(requestKey)
      notify(t('dropship_unconfirmed_hint'), 'warning')
      tab.value = 'shipments'
      return
    }
    failedRequests.delete(requestKey)
    draft.order_reference = ''
    draft.recipient = emptyRecipient()
    draft.parcel = defaultParcel()
    notify(t('dropship_created'))
    tab.value = 'shipments'
  } catch (error) {
    failedRequests.add(requestKey)
    await loadShipments().catch(() => undefined)
    notify(errorText(error, t('dropship_create_error')), 'error')
  } finally {
    creating.value = false
  }
}

async function refreshShipment(shipment: Shipment) {
  busyShipmentId.value = shipment.id
  try {
    const { data } = await api.post(`${baseURL.value}/shipments/${shipment.id}/refresh`)
    replaceShipment(data.shipment || data)
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    busyShipmentId.value = ''
  }
}

async function saveConnection(connection: Connection) {
  if (savingProvider.value) return
  savingProvider.value = connection.provider
  try {
    const payload: Record<string, unknown> = {
      shop_id: connection.shop_id,
      enabled: connection.enabled,
      sandbox: connection.sandbox,
      partner_code: trimmedOptional(connection.partner_code || ''),
    }
    if (connection.token?.trim()) payload.token = connection.token.trim()
    if (connection.webhook_secret?.trim()) {
      payload.webhook_secret = connection.webhook_secret.trim()
    }
    await api.put(`${baseURL.value}/connections/${connection.provider}`, payload)
    await loadConnections(connection.provider)
    notify(t('dropship_connection_saved'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    savingProvider.value = ''
  }
}

const accountingReviewStates = new Set([
  'expense_check', 'expense_review', 'receipt_check', 'receipt_review', 'qr_debt_changed', 'qr_recipient_review',
])

function canRefreshAccounting(shipment: Shipment) {
  return isAdmin.value && !shipment.sandbox && accountingReviewStates.has(shipment.debt_state)
}

async function refreshAccounting(shipment: Shipment) {
  busyAccountingId.value = shipment.id
  try {
    await api.post(`${baseURL.value}/shipments/${shipment.id}/accounting/refresh`)
    await loadShipments()
    notify(t('dropship_accounting_refreshed'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    busyAccountingId.value = ''
  }
}

const paymentDialog = ref(false)
const paymentShipment = ref<Shipment | null>(null)
const maxPaymentDate = ref(vietnamToday())
const payment = reactive<{ reference: string; accountSuffix: string; amount: number | null; date: string }>({
  reference: '',
  accountSuffix: '',
  amount: null,
  date: '',
})
const paymentAccountSuffix = computed(() => payment.accountSuffix.trim().toUpperCase())
const paymentAccountSuffixFormat = /^[A-Z0-9]{3,4}$/
const paymentAccountRules = computed(() => [
  () => paymentAccountSuffixFormat.test(paymentAccountSuffix.value) || t('dropship_payment_account_suffix_required'),
])
const paymentAmountRules = computed(() => [
  (value: unknown) => Number.isInteger(Number(value)) && Number(value) > 0 || t('dropship_payment_integer'),
  (value: unknown) => Number(value) === Number(paymentShipment.value?.debt_amount) || t('dropship_payment_exact'),
])
const paymentDateRules = computed(() => [
  (value: unknown) => /^\d{4}-\d{2}-\d{2}$/.test(String(value || '')) || t('dropship_payment_date_required'),
  (value: unknown) => String(value || '') <= maxPaymentDate.value || t('dropship_payment_date_future'),
])
const paymentValid = computed(() =>
  !!payment.reference.trim() &&
  paymentAccountSuffixFormat.test(paymentAccountSuffix.value) &&
  Number.isInteger(Number(payment.amount)) &&
  Number(payment.amount) > 0 &&
  Number(payment.amount) === Number(paymentShipment.value?.debt_amount) &&
  /^\d{4}-\d{2}-\d{2}$/.test(payment.date) &&
  payment.date <= maxPaymentDate.value,
)

function vietnamToday() {
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: 'Asia/Ho_Chi_Minh',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(new Date())
  const value = Object.fromEntries(parts.map(part => [part.type, part.value]))
  return `${value.year}-${value.month}-${value.day}`
}

function canMarkPaid(shipment: Shipment) {
  return ['qr_sent', 'qr_queued', 'qr_unconfirmed'].includes(shipment.debt_state)
}

function openPayment(shipment: Shipment) {
  paymentShipment.value = shipment
  payment.reference = ''
  payment.accountSuffix = ''
  payment.amount = null
  maxPaymentDate.value = vietnamToday()
  payment.date = ''
  paymentDialog.value = true
}

async function savePayment() {
  if (!paymentShipment.value || !paymentValid.value || savingPayment.value) return
  savingPayment.value = true
  try {
    await api.post(`${baseURL.value}/shipments/${paymentShipment.value.id}/paid`, {
      payment_ref: payment.reference.trim(),
      payment_account_suffix: paymentAccountSuffix.value,
      amount: Number(payment.amount),
      payment_date: payment.date,
    })
    await loadShipments()
    paymentDialog.value = false
    notify(t('dropship_payment_saved'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    savingPayment.value = false
  }
}

function replaceShipment(next?: Shipment) {
  if (!next || appliedShipmentSearch.value) {
    void loadShipments(false).catch(() => undefined)
    return
  }
  const index = shipments.value.findIndex(item => item.id === next.id)
  if (index === -1) shipments.value.unshift(next)
  else shipments.value[index] = next
}

function providerName(provider: Provider) {
  return providerLabels[provider] || provider
}

function money(amount: number | null | undefined) {
  if (amount == null) return '—'
  return new Intl.NumberFormat(locale.value === 'vi' ? 'vi-VN' : 'en-US', { style: 'currency', currency: 'VND', maximumFractionDigits: 0 }).format(amount || 0)
}

function statusLabel(state: string) {
  const key = 'dropship_status_' + state
  const value = t(key)
  return value === key ? state : value
}

function shippingStatus(shipment: Shipment) {
  if (shipment.state !== 'created' || !shipment.carrier_status) return statusLabel(shipment.state)
  const ghtkStatuses: Record<string, string> = { '1': 'ready_to_pick', '2': 'ready_to_pick', '3': 'picked', '4': 'delivering', '5': 'delivered', '6': 'delivered', '-1': 'cancel', '11': 'returned', '21': 'returned' }
  const viettelPostStatuses: Record<string, string> = {
    '-100': 'ready_to_pick',
    '100': 'ready_to_pick',
    '101': 'delivered',
    '102': 'picked',
    '103': 'picked',
    '104': 'picked',
    '105': 'picked',
    '106': 'delivering',
    '107': 'delivered',
    '200': 'returning',
    '201': 'returned',
    '202': 'delivering',
    '300': 'cancel',
    '301': 'cancel',
    '302': 'cancel',
    '400': 'picked',
    '501': 'delivery_failed',
    '503': 'returning',
    '504': 'returned',
  }
  if (shipment.provider === 'ghtk') return statusLabel(ghtkStatuses[shipment.carrier_status] || shipment.carrier_status)
  if (shipment.provider === 'viettelpost') return statusLabel(viettelPostStatuses[shipment.carrier_status] || shipment.carrier_status.toLowerCase())
  return statusLabel(shipment.carrier_status)
}

function shipmentStateColor(state: string) {
  if (state === 'created' || state === 'delivered') return 'success'
  if (state === 'unconfirmed' || state === 'creating') return 'warning'
  if (state === 'rejected' || state === 'cancelled') return 'error'
  return 'info'
}

function debtColor(state: string) {
  if (state === 'paid') return 'success'
  if (state === 'qr_sent' || state === 'qr_unconfirmed' || state === 'qr_debt_changed') return 'warning'
  if (state.endsWith('_review')) return 'error'
  if (state.endsWith('_check') || state.endsWith('_queued')) return 'info'
  return 'grey'
}

function connectionStatusColor(connection: Connection) {
  if (!connection.available) return 'warning'
  return connection.configured ? 'success' : 'grey'
}

async function copy(value: string) {
  await navigator.clipboard.writeText(value)
}

useTenantEventRefresh(() => tenantId.value, 'dropship_shipments_updated', async () => {
  await loadShipments(false).catch(() => undefined)
})
onMounted(loadAll)
</script>

<style scoped>
.dropship-page {
  max-width: 1440px;
  margin: 0 auto;
}

.shipment-heading {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 16px;
  width: 100%;
  padding-right: 12px;
}

.field-label {
  color: rgb(var(--v-theme-on-surface));
  font-size: 0.75rem;
  opacity: 0.65;
}

.webhook-box {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
}

.webhook-box code {
  overflow-wrap: anywhere;
  flex: 1;
  min-width: 0;
}

.font-monospace {
  font-family: 'Courier New', monospace;
}

@media (max-width: 700px) {
  .shipment-heading {
    grid-template-columns: 1fr;
  }

  .shipment-heading > :last-child {
    justify-content: flex-start !important;
  }
}
</style>
