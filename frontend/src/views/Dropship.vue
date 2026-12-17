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

    <v-alert v-if="authStore.tenantPerms.dropshipAccounting" type="info" variant="tonal" class="mb-5" icon="mdi-cash-sync">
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
        <v-form class="board-search" @submit.prevent="searchShipments">
          <v-text-field
            v-model="shipmentSearch"
            :label="t('dropship_search_reference')"
            prepend-inner-icon="mdi-magnify"
            maxlength="100"
            density="compact"
            hide-details
            clearable
            @click:clear="resetShipmentSearch"
          />
          <v-btn type="submit" variant="tonal">{{ t('dropship_search_submit') }}</v-btn>
        </v-form>

        <v-chip-group v-model="boardFilter" mandatory class="board-filters" :aria-label="t('dropship_board_filters')">
          <v-chip
            v-for="filter in boardFilters"
            :key="filter.key"
            :value="filter.key"
            :color="filter.color"
            variant="tonal"
            :prepend-icon="filter.icon"
            filter
          >
            {{ filter.label }}
            <span class="board-filter__count">{{ filter.count }}</span>
          </v-chip>
        </v-chip-group>

        <v-progress-linear v-if="loadingShipments" indeterminate color="primary" class="mb-3" />
        <div v-if="!visibleShipments.length && !loadingShipments" class="board-empty">
          <v-icon size="48" class="mb-2">mdi-package-variant-closed</v-icon>
          <div>{{ t(boardFilter === 'identity' ? 'dropship_no_waiting_shipments' : boardFilter === 'all' ? 'dropship_empty' : 'dropship_board_empty_filter') }}</div>
        </div>
        <div v-else class="board-grid">
          <ShipmentCard
            v-for="shipment in visibleShipments"
            :key="shipment.id"
            :shipment="shipment"
            :catalog="catalog"
            :can-write="canWrite"
            :can-mark-paid="isAdmin && canMarkPaid(shipment)"
            :selected="detailOpen && selectedId === shipment.id"
            @open="openShipment"
            @identity="openIdentity"
            @paid="openPayment"
          />
        </div>
        <v-alert type="info" variant="tonal" density="compact" class="mt-5">
          {{ t('dropship_accounting_flow_help') }}
        </v-alert>
      </v-window-item>

      <v-window-item value="connections">
        <v-alert v-if="!isAdmin" type="warning" variant="tonal">{{ t('dropship_admin_only') }}</v-alert>
        <template v-else>
          <v-alert type="info" variant="tonal" icon="mdi-webhook" class="mb-4">{{ t('dropship_connections_intro') }}</v-alert>
          <v-row>
            <v-col
              v-for="item in connectionCards"
              :key="item.profile.key"
              cols="12"
              :md="item.profile.recommended ? 12 : 6"
            >
              <ConnectionCard
                :profile="item.profile"
                :connection="item.connection"
                :brand="brandOf(catalog, item.profile.brand)"
                :busy="connectionBusy[item.profile.key]"
                :result="connectionResults[item.profile.key]"
                @save="payload => saveConnection(item.profile.key, payload)"
                @action="(action, input) => runConnectionAction(item.profile.key, action, input)"
              />
            </v-col>
          </v-row>
        </template>
      </v-window-item>
    </v-window>

    <v-navigation-drawer
      v-model="detailOpen"
      location="end"
      temporary
      :width="520"
      class="shipment-drawer"
      :aria-label="t('dropship_detail_title')"
    >
      <ShipmentDetail v-if="selectedShipment" :shipment="selectedShipment" :catalog="catalog" :base-url="baseURL" @close="detailOpen = false">
        <template #actions>
          <v-btn v-if="canWrite && needsIdentity(selectedShipment)" color="primary" size="small" variant="flat"
            prepend-icon="mdi-tag-plus-outline" @click="openIdentity(selectedShipment)">
            {{ t('dropship_assign_identity') }}
          </v-btn>
          <v-btn
            v-if="canWrite && selectedShipment.state !== 'rejected' && canRefreshShipment(selectedShipment)"
            size="small"
            variant="tonal"
            prepend-icon="mdi-sync"
            :loading="busyShipmentId === selectedShipment.id"
            @click="refreshShipment(selectedShipment)"
          >
            {{ t('dropship_refresh') }}
          </v-btn>
          <v-chip v-else-if="!canRefreshShipment(selectedShipment)" size="small" prepend-icon="mdi-webhook" variant="tonal" color="info">
            {{ t('dropship_vtp_webhook_tracking') }}
          </v-chip>
          <v-btn
            v-if="canRefreshAccounting(selectedShipment)"
            size="small"
            color="primary"
            variant="tonal"
            prepend-icon="mdi-book-refresh"
            :loading="busyAccountingId === selectedShipment.id"
            @click="refreshAccounting(selectedShipment)"
          >
            {{ t('dropship_accounting_refresh') }}
          </v-btn>
          <v-btn
            v-if="isAdmin && canMarkPaid(selectedShipment)"
            size="small"
            color="success"
            variant="tonal"
            prepend-icon="mdi-cash-check"
            @click="openPayment(selectedShipment)"
          >
            {{ t('dropship_mark_paid') }}
          </v-btn>
        </template>
      </ShipmentDetail>
    </v-navigation-drawer>

    <v-dialog v-model="identityDialog" max-width="520">
      <v-card>
        <v-card-title>{{ t('dropship_assign_identity') }}</v-card-title>
        <v-card-subtitle v-if="identityShipment" class="d-flex align-center ga-2">
          <CarrierLogo :provider="identityShipment.carrier_key || identityShipment.provider" :brand="brandOf(catalog, identityShipment.carrier_key)" />
          <span>{{ carrierName(identityShipment) }} · {{ shipmentCode(identityShipment) }}</span>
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
                <CarrierLogo :provider="paymentShipment.carrier_key || paymentShipment.provider" :brand="brandOf(catalog, paymentShipment.carrier_key)" />
                <span>{{ carrierName(paymentShipment) }}</span>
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
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import api from '../api'
import CarrierLogo from '../components/CarrierLogo.vue'
import ConnectionCard from '../components/dropship/ConnectionCard.vue'
import ShipmentCard from '../components/dropship/ShipmentCard.vue'
import ShipmentDetail from '../components/dropship/ShipmentDetail.vue'
import {
  brandOf, emptyCatalog, matchesFilter, needsIdentity, normalizeCatalog, shipmentCode, sourceProfile,
  type ActionResult, type BoardFilter, type ConnectionView, type Shipment, type ShippingCatalog, type SourceProfile,
} from '../components/dropship/shipping'
import { useTenantEventRefresh } from '../composables/useTenantEvents'
import { useAuthStore } from '../stores/auth'

type Provider = string

interface Connection extends ConnectionView {
  provider: Provider
}

interface CRMGroup {
  id: string
  name: string
  customer_codes: string[]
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
const catalog = ref<ShippingCatalog>(emptyCatalog())
const groups = ref<CRMGroup[]>([])
const shipments = ref<Shipment[]>([])
const loading = ref(false)
const loadingShipments = ref(false)
const boardFilter = ref<BoardFilter>('all')
const shipmentSearch = ref<string | null>('')
const appliedShipmentSearch = ref('')
const boardFilterDefs: { key: BoardFilter; icon: string; color?: string }[] = [
  { key: 'all', icon: 'mdi-package-variant' },
  { key: 'problem', icon: 'mdi-alert-circle-outline', color: 'error' },
  { key: 'active', icon: 'mdi-truck-fast-outline', color: 'primary' },
  { key: 'identity', icon: 'mdi-tag-outline', color: 'warning' },
  { key: 'delivered', icon: 'mdi-check-decagram-outline', color: 'success' },
  { key: 'closed', icon: 'mdi-archive-outline' },
]
const boardFilters = computed(() => boardFilterDefs.map(filter => ({
  ...filter,
  label: t('dropship_filter_' + filter.key),
  count: shipments.value.filter(shipment => matchesFilter(catalog.value, shipment, filter.key)).length,
})))
// What needs a person (problems, unconfirmed bookings) comes first; the rest
// keeps the server's newest-first order.
const visibleShipments = computed(() => shipments.value
  .filter(shipment => matchesFilter(catalog.value, shipment, boardFilter.value))
  .map((shipment, index) => ({ shipment, index, problem: matchesFilter(catalog.value, shipment, 'problem') }))
  .sort((a, b) => Number(b.problem) - Number(a.problem) || a.index - b.index)
  .map(item => item.shipment))
let shipmentRequest = 0
const creating = ref(false)
const busyShipmentId = ref('')
const busyAccountingId = ref('')
const connectionBusy = reactive<Record<string, string>>({})
const connectionResults = reactive<Record<string, ActionResult | null>>({})
const detailOpen = ref(false)
const selectedId = ref('')
const selectedSnapshot = ref<Shipment | null>(null)
// The open shipment follows the list, so a webhook update shows at once.
const selectedShipment = computed(() => shipments.value.find(item => item.id === selectedId.value) || selectedSnapshot.value)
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
  .filter(connection => connection.available && connection.configured && connection.enabled && canBook(connection.provider))
  .map(connection => ({ value: connection.provider, label: providerName(connection.provider) })))
const requiredRules = computed(() => [(value: unknown) => !!String(value ?? '').trim() || t('dropship_required')])
const positiveRules = computed(() => [(value: unknown) => Number(value) > 0 || t('dropship_positive')])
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
  const next = data.connections || []
  connections.value = next.map(connection => {
    const previous = connections.value.find(item => item.provider === connection.provider)
    return previous && connection.provider !== savedProvider && JSON.stringify(previous) === JSON.stringify(connection) ? previous : connection
  })
}

async function loadCatalog() {
  try {
    const { data } = await api.get(`${baseURL.value}/catalog`)
    catalog.value = normalizeCatalog(data)
  } catch {
    // The board still works from the server-resolved fields.
    catalog.value = emptyCatalog()
  }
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
  boardFilter.value = 'all'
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

function openShipment(shipment: Shipment) {
  selectedId.value = shipment.id
  selectedSnapshot.value = shipment
  detailOpen.value = true
}

// Escape closes the detail sheet, as it does a dialog.
function closeOnEscape(event: KeyboardEvent) {
  if (event.key === 'Escape' && !identityDialog.value && !paymentDialog.value) detailOpen.value = false
}
watch(detailOpen, open => {
  if (open) window.addEventListener('keydown', closeOnEscape)
  else window.removeEventListener('keydown', closeOnEscape)
})
onUnmounted(() => window.removeEventListener('keydown', closeOnEscape))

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
    await Promise.all([loadCatalog(), loadConnections(), loadGroups(), loadShipments()])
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

async function saveConnection(provider: Provider, payload: Record<string, unknown>) {
  if (connectionBusy[provider]) return
  connectionBusy[provider] = 'save'
  connectionResults[provider] = null
  try {
    await api.put(`${baseURL.value}/connections/${provider}`, payload)
    await loadConnections(provider)
    notify(t('dropship_connection_saved'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    connectionBusy[provider] = ''
  }
}

// Admin actions a source offers (test, register or remove CQA's webhook,
// simulate one in sandbox), named by its catalog profile.
async function runConnectionAction(provider: Provider, action: string, input: Record<string, unknown>) {
  if (connectionBusy[provider]) return
  connectionBusy[provider] = action
  try {
    const { data } = await api.post(`${baseURL.value}/connections/${provider}/actions/${action}`, input)
    const result = data.result as ActionResult
    connectionResults[provider] = result
    if (result?.shipment) replaceShipment(result.shipment)
    await loadConnections(provider)
  } catch (error) {
    connectionResults[provider] = { ok: false, message: errorText(error, t('dropship_action_error')), registered: false }
  } finally {
    connectionBusy[provider] = ''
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
  return sourceProfile(catalog.value, provider)?.name || provider
}

function carrierName(shipment: Shipment) {
  return shipment.carrier_name || brandOf(catalog.value, shipment.carrier_key)?.name || providerName(shipment.provider)
}

// Booking from CQA: only sources the catalog marks as able to create.
function canBook(provider: Provider) {
  const profile = sourceProfile(catalog.value, provider)
  return profile ? profile.can_create : provider !== 'goship'
}

function canRefreshShipment(shipment: Shipment) {
  const profile = sourceProfile(catalog.value, shipment.provider)
  return profile ? profile.can_refresh : shipment.provider !== 'viettelpost'
}

function money(amount: number | null | undefined) {
  if (amount == null) return '—'
  return new Intl.NumberFormat(locale.value === 'vi' ? 'vi-VN' : 'en-US', { style: 'currency', currency: 'VND', maximumFractionDigits: 0 }).format(amount || 0)
}

// Connection cards follow the catalog (recommended sources first); without
// it, each saved connection still gets its token and webhook fields.
function fallbackProfile(provider: Provider): SourceProfile {
  return {
    key: provider, name: provider, kind: 'direct', brand: provider, summary: '', recommended: false,
    sandbox_only: false, can_create: provider !== 'goship', can_refresh: provider !== 'viettelpost', webhook_auth: '',
    fields: [
      { key: 'token', label: t('dropship_token'), label_en: t('dropship_token'), help: t('dropship_token_hint'), secret: true, required: true },
      { key: 'webhook_secret', label: t('dropship_webhook_secret'), label_en: t('dropship_webhook_secret'), secret: true, required: false, min_length: 24, max_length: 200 },
    ],
    actions: [], statuses: [],
  }
}

const connectionCards = computed(() => {
  const profiles = catalog.value.sources.length
    ? [...catalog.value.sources].sort((a, b) => Number(b.recommended) - Number(a.recommended))
    : connections.value.map(connection => fallbackProfile(connection.provider))
  return profiles.map(profile => ({
    profile,
    connection: connections.value.find(connection => connection.provider === profile.key)
      ?? { provider: profile.key, available: true, configured: false, enabled: false, sandbox: true, sandbox_only: profile.sandbox_only, shop_id: '' },
  }))
})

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

.board-search {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  max-width: 640px;
  margin-bottom: 12px;
}

.board-filters {
  margin-bottom: 12px;
}

.board-filter__count {
  margin-left: 6px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.board-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 380px), 1fr));
  gap: 12px;
}

.board-empty {
  padding: 48px 16px;
  border: 1px dashed rgba(var(--v-theme-on-surface), 0.16);
  border-radius: 14px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  text-align: center;
}

.field-label {
  color: rgb(var(--v-theme-on-surface));
  font-size: 0.75rem;
  opacity: 0.65;
}

.font-monospace {
  font-family: 'Courier New', monospace;
}

@media (max-width: 600px) {
  .shipment-drawer {
    width: 100% !important;
  }
}
</style>
