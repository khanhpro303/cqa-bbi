<template>
  <div class="dropship-page">
    <div class="d-flex align-start flex-wrap ga-3 mb-5">
      <div>
        <div class="d-flex align-center flex-wrap ga-2">
          <h1 class="text-h5 font-weight-bold">{{ t('nav_dropship') }}</h1>
          <span class="live-badge" :class="{ 'is-live': live }" role="status" :title="t('dropship_live_hint')" data-testid="dropship-live">
            <span class="live-badge__dot" />{{ t(live ? 'dropship_live_on' : 'dropship_live_off') }}
          </span>
        </div>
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

    <v-alert v-if="accounting.enabled" type="info" variant="tonal" class="mb-5" icon="mdi-cash-sync">
      <div class="font-weight-bold">{{ t('dropship_policy_title') }}</div>
      <div class="text-body-2">{{ t('dropship_policy_body') }}</div>
    </v-alert>
    <v-alert v-else-if="accountingLoaded" type="info" variant="tonal" class="mb-5" icon="mdi-pause-circle-outline">
      {{ t('dropship_accounting_paused_help') }}
    </v-alert>

    <v-tabs v-model="tab" color="primary" show-arrows class="mb-4">
      <v-tab v-if="canWrite" value="create" prepend-icon="mdi-package-variant-plus">{{ t('dropship_create_tab') }}</v-tab>
      <v-tab value="shipments" prepend-icon="mdi-truck-check-outline">{{ t('dropship_shipments_tab') }}</v-tab>
      <v-tab v-if="isAdmin" value="connections" prepend-icon="mdi-connection">{{ t('dropship_connections_tab') }}</v-tab>
    </v-tabs>

    <v-window v-model="tab" class="dropship-window">
      <v-window-item v-if="canWrite" value="create">
        <v-alert v-if="!groups.length && !loading" type="info" variant="tonal" class="mb-4">
          {{ t('dropship_no_groups') }}
        </v-alert>
        <v-alert v-if="!availableProviders.length && !loading" type="warning" variant="tonal" class="mb-4">
          {{ t('dropship_no_provider') }}
        </v-alert>

        <v-form ref="createFormRef" class="booking-layout" :disabled="creating" @submit.prevent="createShipment">
          <div class="booking-steps">
            <BookingSection v-bind="bookingStep.order" icon="mdi-clipboard-text-outline" :subtitle="t('dropship_booking_step_order_hint')">
              <template v-if="environmentItems.length > 1" #actions>
                <div class="booking-environment">
                  <span class="booking-environment__label">{{ t('dropship_environment') }}</span>
                  <v-btn-toggle
                    :model-value="bookingSandbox"
                    mandatory
                    divided
                    density="compact"
                    variant="outlined"
                    color="primary"
                    :aria-label="t('dropship_environment')"
                    @update:model-value="(value: boolean) => environmentChoice = value"
                  >
                    <v-btn v-for="item in environmentItems" :key="String(item.value)" :value="item.value" size="small">{{ item.title }}</v-btn>
                  </v-btn-toggle>
                </div>
              </template>
              <v-row>
                <v-col cols="12" md="6">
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
                <v-col cols="12" md="6">
                  <v-text-field
                    v-model.trim="draft.order_reference"
                    :label="t('dropship_order_ref')"
                    :rules="requiredRules"
                    maxlength="80"
                  />
                </v-col>
                <v-col cols="12" md="6">
                  <v-combobox
                    v-model="draft.customer_code"
                    v-model:search="customerSearch"
                    :items="customerItems"
                    item-title="title"
                    item-value="value"
                    :return-object="false"
                    :label="t('dropship_customer_code')"
                    :hint="t('dropship_customer_code_hint')"
                    :rules="requiredRules"
                    maxlength="50"
                  />
                </v-col>
                <v-col cols="12" md="6">
                  <v-select
                    v-model="draft.crm_group_id"
                    :items="codeGroups"
                    item-title="title"
                    item-value="id"
                    :label="t('dropship_notice_group')"
                    :hint="groupHint"
                    :disabled="!codeGroups.length"
                    persistent-hint
                    clearable
                  />
                </v-col>
              </v-row>
            </BookingSection>

            <BookingSection v-bind="bookingStep.recipient" icon="mdi-account-outline" :subtitle="t('dropship_booking_step_recipient_hint')">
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
                <v-col v-if="booking.locations && selectedConnection" cols="12">
                  <LocationPicker
                    :base-url="baseURL"
                    :provider="draft.provider"
                    :sandbox="bookingSandbox"
                    :address="draft.recipient"
                    @change="value => Object.assign(draft.recipient, value)"
                  />
                </v-col>
                <template v-else>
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
                </template>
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
            </BookingSection>

            <BookingSection v-bind="bookingStep.parcel" icon="mdi-cube-outline" :subtitle="t('dropship_booking_step_parcel_hint')">
              <v-row>
                <v-col cols="12">
                  <v-text-field v-model.trim="draft.parcel.description" :label="t('dropship_description')" :rules="requiredRules" maxlength="250" />
                </v-col>
                <v-col cols="12" sm="6" md="3">
                  <v-text-field v-model.number="draft.parcel.weight_grams" type="number" min="1" :label="t('dropship_weight')" :rules="positiveRules" />
                </v-col>
                <v-col cols="4" md="3">
                  <v-text-field v-model.number="draft.parcel.length_cm" type="number" min="1" :label="t('dropship_length')" :rules="positiveRules" />
                </v-col>
                <v-col cols="4" md="3">
                  <v-text-field v-model.number="draft.parcel.width_cm" type="number" min="1" :label="t('dropship_width')" :rules="positiveRules" />
                </v-col>
                <v-col cols="4" md="3">
                  <v-text-field v-model.number="draft.parcel.height_cm" type="number" min="1" :label="t('dropship_height')" :rules="positiveRules" />
                </v-col>
                <v-col cols="12" sm="6">
                  <v-text-field v-model.number="draft.parcel.declared_value" type="number" min="1" :label="t('dropship_declared_value')" :rules="positiveRules" />
                </v-col>
                <v-col v-if="draft.provider === 'ghtk' || draft.provider === 'viettelpost' || draft.provider === 'vnpost'" cols="12" sm="6">
                  <v-text-field
                    v-model.trim="draft.parcel.service_code"
                    :label="t(draft.provider === 'viettelpost' ? 'dropship_vtp_service_code' : 'dropship_service_code')"
                    :rules="draft.provider === 'ghtk' ? [] : requiredRules"
                    maxlength="80"
                  />
                </v-col>
              </v-row>
            </BookingSection>

            <BookingSection v-if="booking.sender" v-bind="bookingStep.sender" icon="mdi-storefront-outline" :subtitle="t('dropship_booking_step_sender_hint')">
              <v-row>
                <v-col cols="12" sm="6"><v-text-field v-model.trim="draft.sender.name" :label="t('dropship_sender_name')" :rules="requiredRules" /></v-col>
                <v-col cols="12" sm="6"><v-text-field v-model.trim="draft.sender.phone" :label="t('dropship_phone')" :rules="requiredRules" inputmode="tel" /></v-col>
                <v-col cols="12"><v-text-field v-model.trim="draft.sender.address" :label="t('dropship_address')" :rules="requiredRules" /></v-col>
                <v-col v-if="booking.locations && selectedConnection" cols="12">
                  <LocationPicker
                    :base-url="baseURL"
                    :provider="draft.provider"
                    :sandbox="bookingSandbox"
                    :address="draft.sender"
                    @change="value => Object.assign(draft.sender, value)"
                  />
                </v-col>
                <template v-else>
                  <v-col cols="12" sm="4"><v-text-field v-model.trim="draft.sender.province" :label="t('dropship_province')" :rules="requiredRules" /></v-col>
                  <v-col cols="12" sm="4"><v-text-field v-model.trim="draft.sender.district" :label="t('dropship_district')" /></v-col>
                  <v-col cols="12" sm="4"><v-text-field v-model.trim="draft.sender.ward" :label="t('dropship_ward')" :rules="requiredRules" /></v-col>
                </template>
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
            </BookingSection>

            <BookingSection v-if="booking.quotes" v-bind="bookingStep.quote" icon="mdi-cash-multiple" :subtitle="t('dropship_booking_step_quote_hint')">
              <template #actions>
                <v-btn
                  variant="tonal"
                  color="primary"
                  prepend-icon="mdi-cash-multiple"
                  :loading="quoting"
                  :disabled="!quoteReady || creating"
                  @click="loadQuotes"
                >
                  {{ quotes.length ? t('dropship_quotes_refresh') : t('dropship_quotes_get') }}
                </v-btn>
              </template>
              <div class="pb-3">
                <p v-if="!quoteReady" class="booking-note mb-0"><v-icon size="16">mdi-information-outline</v-icon>{{ t('dropship_quotes_need_route') }}</p>
                <p v-else-if="quoteError" class="text-body-2 text-error mb-0">{{ quoteError }}</p>
                <p v-else-if="quoted && !quotes.length" class="text-body-2 mb-0">{{ t('dropship_quotes_empty') }}</p>
                <QuotePicker v-if="quotes.length" v-model="draft.quote" :quotes="quotes" :catalog="catalog" :disabled="creating" />
                <p v-if="quotes.length && !draft.quote" class="text-body-2 text-medium-emphasis mt-2 mb-0">{{ t('dropship_quotes_pick') }}</p>
              </div>
            </BookingSection>
          </div>

          <div class="booking-aside">
            <BookingSummary
              :catalog="catalog"
              :provider="draft.provider"
              :provider-name="draft.provider ? providerName(draft.provider) : ''"
              :sandbox="!!selectedConnection && bookingSandbox"
              :from="booking.sender ? areaOf(draft.sender) : t('dropship_summary_shop_pickup')"
              :to="areaOf(draft.recipient)"
              :facts="summaryFacts"
              :steps="bookingSteps"
              :quote="pickedQuote"
              :quote-pending="booking.quotes && !pickedQuote"
            >
              <template #footer>
                <v-alert v-if="selectedConnection && bookingSandbox" type="info" variant="tonal" density="compact" icon="mdi-flask-outline">
                  {{ t('dropship_sandbox_hint') }}
                </v-alert>
                <v-btn
                  type="submit"
                  color="primary"
                  size="large"
                  block
                  prepend-icon="mdi-truck-fast-outline"
                  :loading="creating"
                  :disabled="!availableProviders.length || !bookingSandbox && !accountingLoaded || booking.quotes && !draft.quote"
                >
                  {{ lastCreateFailed ? t('dropship_retry') : t('dropship_submit') }}
                </v-btn>
                <p class="text-caption text-medium-emphasis mb-0">{{ t('dropship_submit_hint') }}</p>
              </template>
            </BookingSummary>
          </div>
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
        <div class="board-search board-search--filters" role="group" :aria-label="t('dropship_list_filters')" data-testid="shipment-filters">
          <v-autocomplete v-model="listFilter.customer" :items="filterItems.customers" :label="t('dropship_filter_customer')"
            :loading="loadingFilters" density="compact" hide-details clearable data-testid="filter-customer" @focus="loadFilterOptions" />
          <v-autocomplete v-model="listFilter.group" :items="filterItems.groups" :label="t('dropship_notice_group')"
            :loading="loadingFilters" density="compact" hide-details clearable data-testid="filter-group" @focus="loadFilterOptions" />
          <v-autocomplete v-model="listFilter.staff" :items="filterItems.staff" :label="t('dropship_filter_staff')"
            :loading="loadingFilters" density="compact" hide-details clearable data-testid="filter-staff" @focus="loadFilterOptions" />
        </div>

        <v-progress-linear v-if="loadingShipments" indeterminate color="primary" class="mb-3" />
        <div class="board-layout" :class="{ 'board-layout--map-open': mapOpen }">
          <section class="board-map" :aria-label="t('dropship_map_title')">
            <ShipmentMap
              class="board-map__map"
              :catalog="catalog"
              :shipments="boardShipments"
              :selected-id="detailOpen ? selectedId : ''"
              :highlight-id="hoverId"
              :pulse-ids="freshIds"
              :timelines="boardTimelines"
              @pick="pickFromMap"
            >
              <template #overlay>
                <span class="board-map__title"><v-icon size="16">mdi-map-marker-path</v-icon>{{ t('dropship_map_title') }}</span>
              </template>
            </ShipmentMap>
          </section>
          <div class="board-list">
            <div class="board-filters" role="group" :aria-label="t('dropship_board_filters')">
              <button
                v-for="filter in boardFilters"
                :key="filter.key"
                type="button"
                class="board-filter"
                :class="[`board-filter--${filter.color || 'neutral'}`, { 'is-active': boardFilter === filter.key }]"
                :aria-pressed="boardFilter === filter.key"
                @click="boardFilter = filter.key"
              >
                <span class="board-filter__icon"><v-icon size="18">{{ filter.icon }}</v-icon></span>
                <span class="board-filter__label">{{ filter.label }}</span>
                <span class="board-filter__count">{{ filter.count }}</span>
              </button>
            </div>
            <div class="board-list__bar">
              <v-chip v-if="routeFilter" closable color="primary" variant="tonal" prepend-icon="mdi-map-marker-path"
                :close-label="t('dropship_route_filter_clear')" data-testid="route-filter" @click:close="routeFilter = null">
                {{ t('dropship_route_filter', { route: routeFilter.label, count: visibleShipments.length }) }}
              </v-chip>
              <v-spacer />
              <v-btn class="board-list__map-toggle" size="small" variant="tonal" :prepend-icon="mapOpen ? 'mdi-map-minus' : 'mdi-map-outline'"
                :aria-expanded="mapOpen" @click="mapOpen = !mapOpen">
                {{ t(mapOpen ? 'dropship_map_hide' : 'dropship_map_show') }}
              </v-btn>
            </div>
            <div v-if="!visibleShipments.length && !loadingShipments" class="board-empty">
              <ParcelCube icon="mdi-package-variant-closed" tone="grey" :size="40" class="mx-auto mb-2" />
              <div>{{ t(boardFilter === 'identity' ? 'dropship_no_waiting_shipments' : boardFilter === 'all' ? 'dropship_empty' : 'dropship_board_empty_filter') }}</div>
            </div>
            <div v-else class="board-grid">
              <ShipmentCard
                v-for="shipment in visibleShipments"
                :key="shipment.id"
                :shipment="shipment"
                :catalog="catalog"
                :can-write="canWrite"
                :can-mark-paid="accounting.enabled && isAdmin && canMarkPaid(shipment)"
                :selected="detailOpen && selectedId === shipment.id"
                :fresh="freshIds.includes(shipment.id)"
                @open="openShipment"
                @identity="openIdentity"
                @paid="openPayment"
                @hover="id => hoverId = id"
              />
            </div>
          </div>
        </div>
        <v-alert v-if="accounting.enabled" type="info" variant="tonal" density="compact" class="mt-5">
          {{ t('dropship_accounting_flow_help') }}
        </v-alert>
      </v-window-item>

      <v-window-item value="connections">
        <v-alert v-if="!isAdmin" type="warning" variant="tonal">{{ t('dropship_admin_only') }}</v-alert>
        <template v-else>
          <v-card class="mb-4" variant="outlined">
            <v-card-title class="d-flex align-center ga-2 text-subtitle-1 font-weight-bold">
              <v-icon icon="mdi-cash-sync" />
              {{ t('dropship_accounting_settings') }}
            </v-card-title>
            <v-card-text>
              <p class="text-body-2 text-medium-emphasis mb-4">{{ t('dropship_accounting_settings_help') }}</p>
              <v-alert v-if="accountingLoadError" type="error" variant="tonal" density="compact" class="mb-3">
                {{ t('dropship_accounting_settings_load_error') }}
                <v-btn size="small" variant="text" @click="retryAccounting">{{ t('retry') }}</v-btn>
              </v-alert>
              <v-switch v-model="accountingDraft.enabled" color="primary" inset :label="t('dropship_accounting_enabled')"
                :disabled="savingAccounting || !accountingLoaded" data-testid="accounting-enabled" />
              <v-row v-if="accountingDraft.enabled" dense>
                <v-col cols="12" md="8">
                  <v-text-field v-model.trim="accountingDraft.branch_field" :label="t('dropship_accounting_branch_field')"
                    :hint="t('dropship_accounting_branch_field_help')" :rules="branchFieldRules" maxlength="80" persistent-hint />
                </v-col>
                <v-col cols="12" md="4">
                  <v-text-field v-model.number="accountingDraft.branch_id" type="number" min="1" step="1"
                    :label="t('dropship_accounting_branch_id')" :rules="accountingBranchIDRules" />
                </v-col>
              </v-row>
            </v-card-text>
            <v-card-actions>
              <v-spacer />
              <v-btn color="primary" variant="tonal" :loading="savingAccounting" :disabled="!accountingLoaded"
                @click="saveAccounting">{{ t('save') }}</v-btn>
            </v-card-actions>
          </v-card>
          <div class="board-filters connection-overview" role="list" :aria-label="t('dropship_connections_tab')" data-testid="connection-overview">
            <div
              v-for="stat in connectionStats"
              :key="stat.key"
              role="listitem"
              class="board-filter board-filter--static"
              :class="`board-filter--${stat.color || 'neutral'}`"
            >
              <span class="board-filter__icon"><v-icon size="18">{{ stat.icon }}</v-icon></span>
              <span class="board-filter__label">{{ stat.label }}</span>
              <span class="board-filter__count" :class="{ 'board-filter__count--text': stat.text }">{{ stat.value }}</span>
            </div>
          </div>
          <p class="connection-intro"><v-icon size="16">mdi-information-outline</v-icon>{{ t('dropship_connections_intro') }}</p>
          <div class="connection-grid">
            <ConnectionCard
              v-for="item in connectionCards"
              :key="item.profile.key"
              :class="{ 'connection-grid__wide': item.profile.recommended }"
              :profile="item.profile"
              :connection="item.connection"
              :brand="brandOf(catalog, item.profile.brand)"
              :busy="connectionBusy[item.profile.key]"
              :result="connectionResults[item.profile.key]"
              @save="payload => saveConnection(item.profile.key, payload)"
              @action="(action, input) => runConnectionAction(item.profile.key, action, input)"
            />
          </div>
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
      <ShipmentDetail
        v-if="selectedShipment"
        :shipment="selectedShipment"
        :catalog="catalog"
        :base-url="baseURL"
        :live="live"
        :fresh="freshIds.includes(selectedShipment.id)"
        @close="detailOpen = false"
        @share="openShare"
      >
        <template #actions>
          <v-btn v-if="canWrite && needsIdentity(selectedShipment)" color="primary" size="small" variant="flat"
            prepend-icon="mdi-tag-plus-outline" @click="openIdentity(selectedShipment)">
            {{ t('dropship_assign_identity') }}
          </v-btn>
          <v-btn v-else-if="canWrite && canCompleteSelectedIdentity(selectedShipment)" size="small" variant="tonal"
            prepend-icon="mdi-tag-check-outline" @click="openIdentity(selectedShipment)">
            {{ t('dropship_complete_identity') }}
          </v-btn>
          <v-btn v-if="canWrite && canReplaceIdentity(selectedShipment)" size="small" variant="text"
            prepend-icon="mdi-tag-edit-outline" data-testid="replace-identity" @click="openReplaceIdentity(selectedShipment)">
            {{ t('dropship_replace_identity') }}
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
            v-if="accounting.enabled && isAdmin && canMarkPaid(selectedShipment)"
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
        <v-card-title>{{ identityTitle }}</v-card-title>
        <v-card-subtitle v-if="identityShipment" class="d-flex align-center ga-2">
          <CarrierLogo :provider="identityShipment.carrier_key || identityShipment.provider" :brand="brandOf(catalog, identityShipment.carrier_key)" />
          <span>{{ carrierName(identityShipment) }} · {{ shipmentCode(identityShipment) }}</span>
        </v-card-subtitle>
        <v-card-text>
          <p class="text-body-2 mb-4">{{ t('dropship_assign_identity_help') }}</p>
          <v-alert v-if="identityReplacing" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="identity-replace-help">
            {{ t('dropship_replace_identity_help') }}
          </v-alert>
          <v-alert v-if="identityOptionsFailed" type="error" variant="tonal" class="mb-3">
            {{ t('dropship_load_error') }}
            <v-btn size="small" variant="text" @click="loadIdentityGroups">{{ t('dropship_refresh') }}</v-btn>
          </v-alert>
          <v-text-field v-model.trim="identity.orderCode" :label="t('dropship_order_code')" maxlength="64"
            :readonly="!!identityShipment?.order_code && !identityReplacing" :loading="orderLinkLoading" clearable
            :error-messages="orderLinkError ? [orderLinkError] : []" :hint="t('dropship_order_code_hint')" persistent-hint
            class="mb-2" data-testid="identity-order-code" @blur="lookupOrderLink" @keydown.enter.prevent="lookupOrderLink" />
          <v-alert v-if="orderLink" type="info" variant="tonal" density="compact" class="mb-3" data-testid="identity-order-link">
            {{ t('dropship_order_link_customer', { code: orderLink.customer_code, name: orderLink.customer_name || '' }) }}
            <div v-if="orderLink.on_delivery_list" class="text-caption">{{ t('dropship_order_link_on_list') }}</div>
            <div v-if="orderLink.cancelled" class="text-caption">{{ t('dropship_error_dropship_order_cancelled') }}</div>
          </v-alert>
          <v-combobox v-model="identity.customerCode" :items="identityCodes" :label="t('dropship_customer_code')"
            :loading="loadingIdentity" maxlength="50" :clearable="!identityLocked" :readonly="identityLocked" />
          <v-autocomplete v-model="identity.groupId" :items="matchingIdentityGroups" item-title="name" item-value="id"
            :label="t('dropship_notice_group')" :loading="loadingIdentity" :clearable="!identityGroupLocked" :readonly="identityGroupLocked"
            :hint="identityCodeOnly ? t('dropship_notice_group_none') : ''" persistent-hint />
          <p v-if="identityMatches.length > 1" class="text-body-2 mb-3">{{ t('dropship_error_dropship_identity_choice_required') }}</p>
          <v-switch v-if="showIdentityBilling" v-model="identity.billShipping" color="primary" density="compact" inset
            :disabled="!identityCanBill || identityShipment?.bill_shipping" hide-details class="mt-2" data-testid="identity-bill-shipping"
            :label="t('dropship_bill_shipping')" />
          <p v-if="showIdentityBilling" class="text-body-2 mb-0">
            {{ identity.billShipping
              ? t('dropship_bill_shipping_help', { fee: money(identityShipment?.carrier_fee) })
              : identityShipment?.sandbox ? t('dropship_bill_shipping_sandbox') : t('dropship_import_tracking_only') }}
          </p>
          <p v-else class="text-body-2 mb-0">{{ t('dropship_accounting_disabled_tracking') }}</p>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="savingIdentity" @click="identityDialog = false">{{ t('cancel') }}</v-btn>
          <v-btn color="primary" :loading="savingIdentity"
            :disabled="loadingIdentity || !identityReady || savingIdentity" @click="saveIdentity">
            {{ identityTitle }}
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

    <ShipmentShareDialog
      v-model="shareOpen"
      :shipment="shareShipment"
      :catalog="catalog"
      :base-url="baseURL"
      :link="shareLink"
      @notify="notify"
    />

    <v-snackbar v-model="snackbar.show" :color="snackbar.color" timeout="5000" role="status">
      {{ snackbar.text }}
    </v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import api from '../api'
import CarrierLogo from '../components/CarrierLogo.vue'
import BookingSection from '../components/dropship/BookingSection.vue'
import BookingSummary from '../components/dropship/BookingSummary.vue'
import ConnectionCard from '../components/dropship/ConnectionCard.vue'
import LocationPicker from '../components/dropship/LocationPicker.vue'
import ParcelCube from '../components/dropship/ParcelCube.vue'
import QuotePicker from '../components/dropship/QuotePicker.vue'
import ShipmentCard from '../components/dropship/ShipmentCard.vue'
import ShipmentDetail from '../components/dropship/ShipmentDetail.vue'
import ShipmentMap from '../components/dropship/ShipmentMap.vue'
import ShipmentShareDialog from '../components/dropship/ShipmentShareDialog.vue'
import { readBookingDraft, type BookingDraft } from '../components/dropship/bookingDraft'
import { needsTimeline, routeKey } from '../components/dropship/trackingMap'
import { useShipmentTimelines } from '../components/dropship/useShipmentEvents'
import {
  brandOf, canCompleteIdentity, canReplaceIdentity, canShare, emptyCatalog, formatMoney, matchesFilter, needsIdentity, normalizeCatalog, orderCodePattern,
  relativeTime, shipmentCode, sourceProfile,
  trackingNumber,
  type ActionResult, type BoardFilter, type BookingProfile, type ConnectionView, type Shipment, type ShippingCatalog,
  type ShippingQuote, type SourceProfile,
} from '../components/dropship/shipping'
import { useQueuedRefresh, useTenantEvents } from '../composables/useTenantEvents'
import { useAuthStore } from '../stores/auth'

type Provider = string

interface Connection extends ConnectionView {
  provider: Provider
}

// A customer group that can receive shipment notices, on any surface.
interface CRMGroup {
  id: string
  name: string
  surface?: string
  customer_codes: string[]
  debt_ready?: boolean
  // Its surface can reach it now (e.g. personal Zalo runs the Chatbot there).
  ready?: boolean
}

interface CustomerOption {
  code: string
  name?: string
}

interface AccountingSettings {
  enabled: boolean
  branch_field: string
  branch_id: number | null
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
const accounting = reactive<AccountingSettings>({ enabled: false, branch_field: '', branch_id: null })
const accountingDraft = reactive<AccountingSettings>({ enabled: false, branch_field: '', branch_id: null })
const savingAccounting = ref(false)
const accountingLoaded = ref(false)
const accountingLoadError = ref(false)
let accountingRequest = 0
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
// The map shows the whole filter; a route picked on it narrows the list.
const boardShipments = computed(() => shipments.value.filter(shipment => matchesFilter(catalog.value, shipment, boardFilter.value)))
// A return or incident on the map stays where its timeline stopped.
const boardTimelines = useShipmentTimelines(() => baseURL.value, () => shipments.value.filter(shipment => needsTimeline(catalog.value, shipment)))
// A route picked on the map, kept by its key so live updates join it.
const routeFilter = ref<{ key: string; label: string } | null>(null)
watch(boardFilter, () => { routeFilter.value = null })
// What needs a person (problems, unconfirmed bookings) comes first; the rest
// keeps the server's newest-first order.
const visibleShipments = computed(() => boardShipments.value
  .filter(shipment => !routeFilter.value || routeKey(shipment) === routeFilter.value.key)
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
const hoverId = ref('')
// On a narrow screen the map folds above the list; wide screens always show it.
const mapOpen = ref(false)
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
  quote: '',
})

const selectedConnection = computed(() => connections.value.find(connection => connection.provider === draft.provider))
// A source that keeps both environments on (Goship) books in the one picked
// here, production first; otherwise in the one that is on.
const environmentChoice = ref<boolean | null>(null)
const bookingEnvironments = computed(() => {
  const connection = selectedConnection.value
  if (!connection) return [] as boolean[]
  return connection.booking_environments ?? [connection.sandbox]
})
const bookingSandbox = computed(() => {
  const options = bookingEnvironments.value
  if (environmentChoice.value !== null && options.includes(environmentChoice.value)) return environmentChoice.value
  return options.includes(false) ? false : options[0] ?? !!selectedConnection.value?.sandbox
})
const environmentItems = computed(() => bookingEnvironments.value.map(sandbox => ({
  value: sandbox, title: t(sandbox ? 'dropship_environment_sandbox' : 'dropship_environment_live'),
})))
const draftRequestKey = computed(() => JSON.stringify([bookingSandbox.value, draft.order_reference.trim().toUpperCase()]))
const lastCreateFailed = computed(() => failedRequests.has(draftRequestKey.value))

const selectedGroup = computed(() => groups.value.find(group => group.id === draft.crm_group_id))
// The customer code is what ties a shipment to a customer. A group only
// decides where its notices go, on whichever surface (Zalo OA or personal).
// Codes come from the company's customer list (searched as staff type) and
// from CRM groups.
const customerResults = ref<CustomerOption[]>([])
const customerSearch = ref('')
const customerItems = computed(() => {
  const named = new Map<string, string>()
  for (const customer of customerResults.value) named.set(customer.code, customer.name || '')
  for (const code of groups.value.flatMap(group => group.customer_codes)) if (!named.has(code)) named.set(code, '')
  return [...named].map(([code, name]) => ({ value: code, title: name ? `${code} · ${name}` : code }))
    .sort((a, b) => a.value.localeCompare(b.value))
})
let customerTimer: ReturnType<typeof setTimeout> | undefined
let customerRequest = 0
watch(customerSearch, value => {
  clearTimeout(customerTimer)
  const query = (value || '').trim()
  // Skip what a pick put in the field (its "code · name" title).
  if (!query || customerItems.value.some(item => item.title === query && item.title !== item.value)) return
  customerTimer = setTimeout(async () => {
    const request = ++customerRequest
    try {
      const { data } = await api.get<{ customers: CustomerOption[] }>(`${baseURL.value}/customers`, { params: { q: query } })
      if (request === customerRequest) customerResults.value = data.customers || []
    } catch {
      // Search only helps typing; the field still takes a code.
    }
  }, 250)
})
const codeGroups = computed(() => {
  const code = (draft.customer_code || '').trim()
  return groups.value
    .filter(group => code && group.customer_codes.includes(code))
    .map(group => ({
      id: group.id, ready: group.ready !== false,
      title: [group.name, group.surface ? surfaceName(group.surface) : '', group.ready === false ? t('dropship_group_not_ready_short') : '']
        .filter(Boolean).join(' · '),
    }))
})
const groupHint = computed(() => {
  if ((draft.customer_code || '').trim() && !codeGroups.value.length) return t('dropship_notice_group_none')
  if (selectedGroup.value?.ready === false) return t('dropship_group_not_ready')
  if (selectedGroup.value && selectedGroup.value.debt_ready === false && accounting.enabled) return t('dropship_notice_group_debt')
  return t('dropship_notice_group_hint')
})
const booking = computed<BookingProfile>(() => sourceProfile(catalog.value, draft.provider)?.booking ?? legacyBooking(draft.provider))
const availableProviders = computed(() => connections.value
  .filter(connection => connection.available && connection.configured && connection.enabled && canBook(connection.provider) &&
    (connection.booking_environments ?? [connection.sandbox]).length > 0)
  .map(connection => ({ value: connection.provider, label: providerName(connection.provider) })))
const requiredRules = computed(() => [(value: unknown) => !!String(value ?? '').trim() || t('dropship_required')])
const positiveRules = computed(() => [(value: unknown) => Number(value) > 0 || t('dropship_positive')])
const branchFieldPattern = /^[A-Za-z_][A-Za-z0-9_]{0,79}$/
const branchFieldRules = computed(() => [
  (value: unknown) => branchFieldPattern.test(String(value || '')) || t('dropship_accounting_branch_field_invalid'),
])
const accountingBranchIDRules = computed(() => [
  (value: unknown) => Number.isSafeInteger(Number(value)) && Number(value) > 0 || t('dropship_accounting_branch_id_invalid'),
])
watch([() => draft.customer_code, groups], () => {
  const options = codeGroups.value
  const ready = options.filter(group => group.ready)
  if (!options.some(group => group.id === draft.crm_group_id)) draft.crm_group_id = ready.length === 1 ? ready[0].id : ''
})

function surfaceName(surface: string) {
  const key = 'dropship_surface_' + surface
  const label = t(key)
  return label === key ? surface : label
}

// Price quotes belong to one route and parcel: any change asks again.
const quotes = ref<ShippingQuote[]>([])
const quoting = ref(false)
const quoted = ref(false)
const quoteError = ref('')
const quoteKey = computed(() => JSON.stringify([
  draft.provider, bookingSandbox.value,
  draft.sender.province_code, draft.sender.ward_code, draft.recipient.province_code, draft.recipient.ward_code,
  draft.parcel.weight_grams, draft.parcel.length_cm, draft.parcel.width_cm, draft.parcel.height_cm, draft.parcel.declared_value,
]))
const quoteReady = computed(() => booking.value.quotes && !!selectedConnection.value &&
  !!draft.sender.province_code && !!draft.sender.ward_code && !!draft.recipient.province_code && !!draft.recipient.ward_code &&
  Number(draft.parcel.weight_grams) > 0 && Number(draft.parcel.length_cm) > 0 && Number(draft.parcel.width_cm) > 0 &&
  Number(draft.parcel.height_cm) > 0 && Number(draft.parcel.declared_value) >= 0)
let quotedFor = ''
watch(quoteKey, key => {
  if (key === quotedFor) return
  quotes.value = []
  quoted.value = false
  quoteError.value = ''
  draft.quote = ''
})

async function loadQuotes() {
  const connection = selectedConnection.value
  if (!quoteReady.value || !connection || quoting.value) return
  const key = quoteKey.value
  quoting.value = true
  quoteError.value = ''
  try {
    const { data } = await api.post<{ quotes: ShippingQuote[] }>(`${baseURL.value}/quotes/${encodeURIComponent(draft.provider)}`, {
      sandbox: bookingSandbox.value,
      sender: locatedAddress(draft.sender),
      recipient: locatedAddress(draft.recipient),
      parcel: {
        weight_grams: Number(draft.parcel.weight_grams), length_cm: Number(draft.parcel.length_cm),
        width_cm: Number(draft.parcel.width_cm), height_cm: Number(draft.parcel.height_cm),
        declared_value: Number(draft.parcel.declared_value),
      },
    })
    if (key !== quoteKey.value) return
    quotedFor = key
    quotes.value = data.quotes || []
    quoted.value = true
    if (!quotes.value.some(quote => quote.id === draft.quote)) draft.quote = ''
  } catch (error) {
    if (key === quoteKey.value) quoteError.value = errorText(error, t('dropship_quotes_failed'))
  } finally {
    quoting.value = false
  }
}

function locatedAddress(address: { province: string; province_code: string; ward: string; ward_code: string }) {
  return { province: address.province, province_code: address.province_code, ward: address.ward, ward_code: address.ward_code }
}

// The booking form's steps, numbered in the order shown, and whether each
// already has what booking needs. Display only: the form's rules and the
// submit stay the judges.
type BookingAddress = typeof draft.sender | typeof draft.recipient
const filled = (...values: unknown[]) => values.every(value => !!String(value ?? '').trim())
const positive = (...values: unknown[]) => values.every(value => Number(value) > 0)
function addressReady(address: BookingAddress) {
  if (!filled(address.name, address.phone, address.address, address.province, address.ward)) return false
  // Picked from the source's list: a name without its code is not picked yet.
  if (booking.value.locations && selectedConnection.value) return filled(address.province_code, address.ward_code)
  if (draft.provider === 'viettelpost') return positive(address.province_id, address.ward_id)
  if (draft.provider === 'vnpost') return filled(address.province_code, address.ward_code)
  return true
}
const bookingSteps = computed(() => {
  const parcel = draft.parcel
  const steps = [
    { key: 'order', title: t('dropship_booking_step_order'), done: filled(draft.provider, draft.customer_code, draft.order_reference) },
    { key: 'recipient', title: t('dropship_recipient'), done: addressReady(draft.recipient) },
    {
      key: 'parcel', title: t('dropship_parcel'),
      done: filled(parcel.description) && positive(parcel.weight_grams, parcel.length_cm, parcel.width_cm, parcel.height_cm, parcel.declared_value) &&
        (draft.provider !== 'viettelpost' && draft.provider !== 'vnpost' || filled(parcel.service_code)),
    },
  ]
  if (booking.value.sender) steps.push({ key: 'sender', title: t('dropship_sender'), done: addressReady(draft.sender) })
  if (booking.value.quotes) steps.push({ key: 'quote', title: t('dropship_quotes_title'), done: !!draft.quote })
  return steps.map(step => ({ ...step, id: `booking-step-${step.key}` }))
})
const bookingStep = computed(() => Object.fromEntries(bookingSteps.value.map(({ key, id, title, done }, index) => [key, { id, step: index + 1, title, done }])))
const pickedQuote = computed(() => quotes.value.find(quote => quote.id === draft.quote))

function areaOf(address: { province: string; ward: string; district?: string }) {
  return address.province || address.district || address.ward || ''
}

const summaryFacts = computed(() => {
  const parcel = draft.parcel
  const customer = customerItems.value.find(item => item.value === draft.customer_code)?.title || draft.customer_code || ''
  const size = positive(parcel.length_cm, parcel.width_cm, parcel.height_cm) ? `${parcel.length_cm}×${parcel.width_cm}×${parcel.height_cm} cm` : ''
  return [
    { icon: 'mdi-account-tie-outline', label: t('dropship_customer_code'), value: customer },
    { icon: 'mdi-account-group-outline', label: t('dropship_notice_group'), value: codeGroups.value.find(group => group.id === draft.crm_group_id)?.title || '' },
    { icon: 'mdi-receipt-text-outline', label: t('dropship_order_ref'), value: draft.order_reference },
    { icon: 'mdi-account-outline', label: t('dropship_recipient'), value: [draft.recipient.name, draft.recipient.phone].filter(Boolean).join(' · ') },
    { icon: 'mdi-cube-outline', label: t('dropship_parcel'), value: [positive(parcel.weight_grams) ? `${parcel.weight_grams} g` : '', size].filter(Boolean).join(' · ') },
    { icon: 'mdi-shield-check-outline', label: t('dropship_declared_value'), value: positive(parcel.declared_value) ? formatMoney(parcel.declared_value, String(locale.value)) : '' },
  ]
})

// A source's address codes only mean something to that source and
// environment: switching either picks the province and ward again.
watch(() => [draft.provider, bookingSandbox.value], (now, before) => {
  if (!before || now[0] === before[0] && now[1] === before[1]) return
  for (const address of [draft.sender, draft.recipient]) {
    Object.assign(address, { province_code: '', district_code: '', ward_code: '' })
    if (booking.value.locations) Object.assign(address, { province: '', district: '', ward: '' })
  }
  restoreSender()
})

// The pickup address is the same shop most of the time: this browser keeps
// the last one used per source and environment.
const senderKey = computed(() => `cqa.dropship.sender.${tenantId.value}.${draft.provider}.${bookingSandbox.value ? 'sandbox' : 'live'}`)

function restoreSender() {
  if (!booking.value.sender || !draft.provider) return
  try {
    const saved = JSON.parse(localStorage.getItem(senderKey.value) || 'null')
    if (saved && typeof saved === 'object') {
      for (const key of Object.keys(draft.sender) as (keyof typeof draft.sender)[]) {
        const value = saved[key]
        if (typeof value === typeof draft.sender[key] || value === null) (draft.sender as Record<string, unknown>)[key] = value
      }
    }
  } catch {
    // A damaged entry is ignored; the form stays as typed.
  }
}

function rememberSender() {
  if (!booking.value.sender) return
  try {
    localStorage.setItem(senderKey.value, JSON.stringify(draft.sender))
  } catch {
    // Storage may be full or disabled; nothing else depends on it.
  }
}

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

// The list narrowed on the server by customer ("-": not assigned yet),
// notice group or the person who booked or assigned the parcel. The choices
// come from recent shipments, read when a filter is first opened.
interface FilterOption { value: string; label: string; count: number }
const listFilter = reactive<{ customer: string | null; group: string | null; staff: string | null }>({ customer: null, group: null, staff: null })
const filterOptions = ref<{ customers: FilterOption[]; groups: FilterOption[]; staff: FilterOption[] } | null>(null)
const loadingFilters = ref(false)
const filterItems = computed(() => {
  const options = filterOptions.value
  const item = (option: FilterOption, label: string) => ({ value: option.value, title: `${label} (${option.count})` })
  return {
    customers: (options?.customers || []).map(option => item(option, option.value === '-' ? t('dropship_filter_unassigned') : option.label)),
    groups: (options?.groups || []).map(option => item(option, option.label || t('dropship_group_removed'))),
    staff: (options?.staff || []).map(option => item(option, option.label)),
  }
})

async function loadFilterOptions() {
  if (filterOptions.value || loadingFilters.value) return
  loadingFilters.value = true
  try {
    const { data } = await api.get(`${baseURL.value}/shipment-filters`)
    filterOptions.value = data.filters || null
  } catch {
    // The filters stay empty; the list and the search still work.
  } finally {
    loadingFilters.value = false
  }
}

function listParams() {
  const params: Record<string, string> = {}
  if (appliedShipmentSearch.value) params.q = appliedShipmentSearch.value
  if (listFilter.customer) params.customer = listFilter.customer
  if (listFilter.group) params.group = listFilter.group
  if (listFilter.staff) params.staff = listFilter.staff
  return Object.keys(params).length ? params : undefined
}

watch(() => [listFilter.customer, listFilter.group, listFilter.staff], () => {
  routeFilter.value = null
  loadShipments().catch(error => notify(errorText(error, t('dropship_search_failed')), 'error'))
})

async function loadShipments(showLoading = true) {
  const request = ++shipmentRequest
  if (showLoading) loadingShipments.value = true
  try {
    const params = listParams()
    const { data } = await api.get(`${baseURL.value}/shipments`, params ? { params } : undefined)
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
  routeFilter.value = null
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

// A vehicle or route on the map: one parcel opens, several narrow the list.
function pickFromMap(ids: string[]) {
  const picked = shipments.value.filter(shipment => ids.includes(shipment.id))
  if (picked.length === 1) {
    openShipment(picked[0])
    return
  }
  if (!picked.length) return
  const route = picked[0].route
  routeFilter.value = { key: routeKey(picked[0]), label: [route?.from?.name, route?.to?.name].filter(Boolean).join(' → ') }
}

// The customer card follows the list too, so a live update reaches it.
const shareOpen = ref(false)
const shareId = ref('')
const shareSnapshot = ref<Shipment | null>(null)
const shareShipment = computed(() => shipments.value.find(item => item.id === shareId.value) || shareSnapshot.value)
// This page with the shipment's tracking code and id: it opens this very
// customer card, for an AI or a browser task to capture.
const shareLink = computed(() => {
  const shipment = shareShipment.value
  const code = shipment ? trackingNumber(shipment) : ''
  if (!shipment || !code) return ''
  const query = new URLSearchParams({ code, id: shipment.id, share: '1' })
  return `${window.location.origin}${window.location.pathname}?${query}`
})

function openShare(shipment: Shipment) {
  shareId.value = shipment.id
  shareSnapshot.value = shipment
  shareOpen.value = true
}

// ?code=<code> opens that shipment, and &share=1 its customer card; &id=
// (in a copied link) names the very shipment, as an order code may be on
// several.
function linkedCode() {
  const value = route.query?.code
  return typeof value === 'string' ? value.trim().slice(0, 100) : ''
}

// The link's code is looked up on its own, so a list refresh racing it (the
// live stream opening) cannot hide the shipment. A code that fits several
// shipments opens none: the list shows them all.
async function openLinked(code: string) {
  let found: Shipment[] = []
  try {
    const { data } = await api.get(`${baseURL.value}/shipments`, { params: { q: code } })
    found = Array.isArray(data?.shipments) ? data.shipments : []
  } catch {
    found = shipments.value
  }
  const id = route.query?.id
  const wanted = code.toUpperCase()
  const matches = typeof id === 'string' && id
    ? found.filter(shipment => shipment.id === id)
    : found.filter(shipment => [
      shipmentCode(shipment), shipment.tracking_code, shipment.carrier_code, shipment.client_ref,
      shipment.order_reference, shipment.carrier_reference, shipment.order_code,
    ].some(value => value?.toUpperCase() === wanted))
  if (matches.length !== 1) {
    notify(t(matches.length ? 'dropship_link_ambiguous' : 'dropship_link_not_found'), 'warning')
    return
  }
  const match = matches[0]
  if (route.query?.share === '1' && canShare(match)) openShare(match)
  else openShipment(match)
}

// A shipment a live update just moved glows for a few seconds, on its card,
// its detail sheet and its vehicle on the map.
const freshIds = ref<string[]>([])
const freshTimers = new Map<string, ReturnType<typeof setTimeout>>()
watch(() => shipments.value.map(shipment => [shipment.id, [shipment.state, shipment.phase, shipment.carrier_status, shipment.status_at].join('|')] as const),
  (now, before) => {
    if (!before?.length) return
    const previous = new Map(before)
    for (const [id, look] of now) {
      const was = previous.get(id)
      if (was !== undefined && was !== look) markFresh(id)
    }
  })

function markFresh(id: string) {
  if (!freshIds.value.includes(id)) freshIds.value = [...freshIds.value, id]
  clearTimeout(freshTimers.get(id))
  freshTimers.set(id, setTimeout(() => {
    freshIds.value = freshIds.value.filter(item => item !== id)
    freshTimers.delete(id)
  }, 6000))
}
onUnmounted(() => freshTimers.forEach(timer => clearTimeout(timer)))

// Escape closes the detail sheet, as it does a dialog.
function closeOnEscape(event: KeyboardEvent) {
  if (event.key === 'Escape' && !identityDialog.value && !paymentDialog.value && !shareOpen.value) detailOpen.value = false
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
const identity = reactive<{ customerCode: string | null; groupId: string | null; orderCode: string | null; billShipping: boolean }>({
  customerCode: null,
  groupId: null,
  orderCode: null,
  billShipping: false,
})
interface OrderLink { order_code: string; customer_code: string; customer_name?: string; cancelled: boolean; on_delivery_list: boolean }
const orderLink = ref<OrderLink | null>(null)
const orderLinkLoading = ref(false)
const orderLinkError = ref('')
let orderLinkRequest = 0
// Set while the order field holds the carrier's reference, not a typed code.
let orderPrefilled = false
watch(() => identity.orderCode, (code) => {
  if (orderLink.value && orderLink.value.order_code.toUpperCase() === (code || '').trim().toUpperCase()) return
  orderLink.value = null
  orderLinkError.value = ''
})
// Completing an assigned parcel: its customer and group stay as they are.
const identityCompleting = computed(() => !!identityShipment.value?.assigned_at)
const showIdentityBilling = computed(() => accounting.enabled || !!identityShipment.value?.bill_shipping)
const identityCanBill = computed(() => accounting.enabled && !!identityShipment.value && !identityShipment.value.sandbox &&
  (!identityShipment.value.assigned_at || identityShipment.value.debt_state === 'tracking_only'))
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

// A code no group serves is kept on its own: the shipment is tracked and
// no group is notified.
const identityCodeOnly = computed(() => !!identity.customerCode?.trim() && !identity.groupId && identityMatches.value.length === 0)
const identityReady = computed(() => {
  if (orderLinkLoading.value || orderLinkError.value) return false
  if (identityReplacing.value) {
    // A correction changes something and never starts billing.
    const shipment = identityShipment.value
    const changed = (identity.customerCode?.trim() || '') !== (shipment?.customer_code || '') ||
      (identity.groupId || '') !== (shipment?.crm_group_id || '') ||
      (identity.orderCode?.trim() || '').toUpperCase() !== (shipment?.order_code || '').toUpperCase()
    return changed && !identity.billShipping && (identityMatches.value.length === 1 || identityCodeOnly.value)
  }
  if (identityCompleting.value) {
    const shipment = identityShipment.value
    const linksOrder = !shipment?.order_code && !!identity.orderCode?.trim()
    const addsGroup = !shipment?.crm_group_id && !!identity.groupId
    return linksOrder || addsGroup || (identity.billShipping && !shipment?.bill_shipping)
  }
  return identityMatches.value.length === 1 || identityCodeOnly.value
})

// Correcting a wrong assignment (dropship.ReplaceIdentity): customer, group
// and order are chosen again, as on a first assignment.
const identityReplacing = ref(false)
// What an assigned parcel keeps while it is only completed.
const identityLocked = computed(() => identityCompleting.value && !identityReplacing.value)
// A parcel assigned without a group may get one when it is completed.
const identityGroupLocked = computed(() => identityLocked.value && !!identityShipment.value?.crm_group_id)
const identityTitle = computed(() => t(identityReplacing.value
  ? 'dropship_replace_identity'
  : identityCompleting.value ? 'dropship_complete_identity' : 'dropship_assign_identity'))
watch(identityDialog, open => { if (!open) identityReplacing.value = false })
// A group that does not serve the corrected customer is dropped.
watch(() => identity.customerCode, code => {
  if (!identityReplacing.value || !identity.groupId) return
  const group = identityGroups.value.find(item => item.id === identity.groupId)
  if (group && !group.customer_codes.includes(code?.trim() || '')) identity.groupId = null
})

function openReplaceIdentity(shipment: Shipment) {
  openIdentity(shipment)
  identityReplacing.value = true
}

// Reads whose order the code names, and fills the customer it belongs to.
async function lookupOrderLink() {
  if (identityShipment.value?.order_code && !identityReplacing.value) return
  const code = identity.orderCode?.trim() || ''
  const request = ++orderLinkRequest
  orderLinkError.value = ''
  if (!code || (orderLink.value && orderLink.value.order_code.toUpperCase() === code.toUpperCase())) {
    if (!code) orderLink.value = null
    return
  }
  orderLink.value = null
  if (!orderCodePattern.test(code)) {
    orderLinkError.value = t('dropship_error_invalid_input')
    return
  }
  orderLinkLoading.value = true
  try {
    const { data } = await api.get<{ order: OrderLink }>(`${baseURL.value}/order-link`, { params: { code } })
    if (request !== orderLinkRequest) return
    orderLink.value = data.order
    if (data.order.customer_code && (identityReplacing.value || !identityCompleting.value && !identity.customerCode)) {
      // A correction follows the order to its customer.
      identity.customerCode = data.order.customer_code
    }
  } catch (error) {
    if (request !== orderLinkRequest) return
    const unknown = (error as { response?: { data?: { error?: string } } })?.response?.data?.error === 'dropship_order_unknown'
    if (unknown && orderPrefilled && identity.orderCode === code) {
      // The carrier's reference is not an order code: leave the field to staff.
      identity.orderCode = null
    } else {
      orderLinkError.value = errorText(error, t('dropship_action_error'))
    }
  } finally {
    if (request === orderLinkRequest) orderPrefilled = false
    if (request === orderLinkRequest) orderLinkLoading.value = false
  }
}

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
  const assigned = !!shipment.assigned_at
  identity.customerCode = assigned ? shipment.customer_code || null : null
  identity.groupId = assigned ? shipment.crm_group_id || null : null
  identity.billShipping = !!shipment.bill_shipping
  // The carrier's reference is often the shop's order code (Goship order_id).
  const reference = shipment.carrier_reference?.trim() || ''
  identity.orderCode = shipment.order_code || (orderCodePattern.test(reference) ? reference : null)
  orderPrefilled = !shipment.order_code && !!identity.orderCode
  orderLink.value = null
  orderLinkError.value = ''
  identityGroups.value = []
  identityDialog.value = true
  void loadIdentityGroups()
  // A linked order is settled: only a new code needs reading.
  if (identity.orderCode && !shipment.order_code) void lookupOrderLink()
}

function canCompleteSelectedIdentity(shipment: Shipment) {
  if (!canCompleteIdentity(shipment)) return false
  return !shipment.order_code || accounting.enabled || !!shipment.bill_shipping
}

async function saveIdentity() {
  if (!identityShipment.value || !identityReady.value || savingIdentity.value) return
  try {
    savingIdentity.value = true
    const replacing = identityReplacing.value
    const { data } = await api[replacing ? 'put' : 'patch'](`${baseURL.value}/shipments/${identityShipment.value.id}/identity`, {
      customer_code: identity.customerCode?.trim() || '',
      crm_group_id: identity.groupId || '',
      order_code: identity.orderCode?.trim() || '',
      bill_shipping: identity.billShipping,
    })
    // The filter choices count customers and groups: read them again.
    filterOptions.value = null
    replaceShipment(data.shipment)
    identityDialog.value = false
    notify(t(replacing ? 'dropship_identity_replaced' : 'dropship_identity_saved'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    savingIdentity.value = false
  }
}

async function loadAll() {
  loading.value = true
  filterOptions.value = null
  try {
    await Promise.all([loadCatalog(), loadConnections(), loadGroups(), loadShipments(), loadAccounting()])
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
  if (!bookingSandbox.value && !accountingLoaded.value) {
    notify(t('dropship_accounting_not_ready'), 'error')
    return
  }
  const validation = await createFormRef.value?.validate()
  const connection = selectedConnection.value
  if (!validation?.valid || creating.value || !connection) return
  if (booking.value.quotes && !draft.quote) return
  const usesCodes = draft.provider === 'vnpost' || booking.value.locations
  const requestKey = draftRequestKey.value
  const requestId = requestIds.get(requestKey) ?? crypto.randomUUID()
  requestIds.set(requestKey, requestId)
  creating.value = true
  try {
    const { data } = await api.post(`${baseURL.value}/shipments`, {
      request_id: requestId,
      provider: draft.provider,
      sandbox: bookingSandbox.value,
      expected_accounting: bookingSandbox.value ? undefined : accounting.enabled,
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
        province_code: usesCodes ? draft.recipient.province_code : undefined,
        district_code: draft.provider === 'vnpost' ? draft.recipient.district_code : undefined,
        ward_code: usesCodes ? draft.recipient.ward_code : undefined,
      },
      sender: booking.value.sender ? {
        name: draft.sender.name,
        phone: draft.sender.phone,
        address: draft.sender.address,
        province: draft.sender.province,
        district: trimmedOptional(draft.sender.district),
        ward: draft.sender.ward,
        province_id: draft.provider === 'viettelpost' ? Number(draft.sender.province_id) : undefined,
        district_id: draft.provider === 'viettelpost' ? positiveOrNull(draft.sender.district_id) : undefined,
        ward_id: draft.provider === 'viettelpost' ? Number(draft.sender.ward_id) : undefined,
        province_code: usesCodes ? draft.sender.province_code : undefined,
        district_code: draft.provider === 'vnpost' ? draft.sender.district_code : undefined,
        ward_code: usesCodes ? draft.sender.ward_code : undefined,
      } : undefined,
      quote: booking.value.quotes ? draft.quote : undefined,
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
      const reason = String(shipment.details?.rejection_reason ?? '').trim()
      notify(reason ? `${t('dropship_rejected_hint')} ${reason}` : t('dropship_rejected_hint'), 'error')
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
    rememberSender()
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

async function loadAccounting() {
  const request = ++accountingRequest
  const tenant = tenantId.value
  // Fail closed while the tenant-scoped setting is read. A stale enabled
  // value must never expose billing controls for another company.
  accounting.enabled = false
  accounting.branch_field = ''
  accounting.branch_id = null
  accountingDraft.enabled = false
  accountingDraft.branch_field = ''
  accountingDraft.branch_id = null
  accountingLoaded.value = false
  accountingLoadError.value = false
  try {
    const { data } = await api.get<AccountingSettings>(`${baseURL.value}/accounting`)
    if (request !== accountingRequest || tenant !== tenantId.value) return
    if (typeof data?.enabled !== 'boolean') throw new Error('invalid accounting settings')
    accounting.enabled = data.enabled === true
    accounting.branch_field = data.branch_field || ''
    accounting.branch_id = Number(data.branch_id) > 0 ? Number(data.branch_id) : null
    accountingDraft.enabled = accounting.enabled
    accountingDraft.branch_field = accounting.branch_field
    accountingDraft.branch_id = accounting.branch_id
    accountingLoaded.value = true
  } catch (error) {
    if (request === accountingRequest && tenant === tenantId.value) accountingLoadError.value = true
    throw error
  }
}

async function retryAccounting() {
  try {
    await loadAccounting()
  } catch (error) {
    notify(errorText(error, t('dropship_load_error')), 'error')
  }
}

async function saveAccounting() {
  const branchField = accountingDraft.enabled ? accountingDraft.branch_field.trim() : accounting.branch_field
  const branchID = accountingDraft.enabled ? Number(accountingDraft.branch_id) : Number(accounting.branch_id) || 0
  if (!accountingLoaded.value || savingAccounting.value || accountingDraft.enabled &&
    (!branchFieldPattern.test(branchField) || !Number.isSafeInteger(branchID) || branchID <= 0)) return
  savingAccounting.value = true
  try {
    await api.put(`${baseURL.value}/accounting`, {
      enabled: accountingDraft.enabled,
      branch_field: branchField,
      branch_id: branchID || 0,
    })
    await loadAccounting()
    notify(t('dropship_accounting_settings_saved'))
  } catch (error) {
    notify(errorText(error, t('dropship_action_error')), 'error')
  } finally {
    savingAccounting.value = false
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
  return accounting.enabled && isAdmin.value && !shipment.sandbox && accountingReviewStates.has(shipment.debt_state)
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
  return ['qr_sent', 'qr_queued', 'qr_unconfirmed', 'qr_recipient_review'].includes(shipment.debt_state)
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
  // A searched or filtered list is read again: the parcel may no longer fit.
  if (!next || listParams()) {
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
    actions: [], statuses: [], booking: legacyBooking(provider),
  }
}

// Without the catalog (an older server), the direct carriers that always
// needed a pickup address still get one.
function legacyBooking(provider: Provider): BookingProfile {
  return { locations: false, quotes: false, sender: ['ghtk', 'viettelpost', 'vnpost'].includes(provider) }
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

// The connections at a glance, in the board's tile style: how many sources
// are set up, how many can book now, how many report by webhook and when
// the last report came.
const connectionStats = computed(() => {
  const list = connectionCards.value.map(item => item.connection)
  // CQA knows a registration it made; for a source set up by hand, a
  // webhook that arrived is the only sign.
  const receiving = connectionCards.value.filter(({ profile, connection }) => connection.configured &&
    (profile.actions?.includes('register_webhook') ? connection.webhook_registered : !!connection.last_webhook_at)).length
  const last = list.reduce((latest, connection) => {
    const at = Date.parse(connection.last_webhook_at || '')
    return Number.isNaN(at) || at <= latest ? latest : at
  }, 0)
  return [
    { key: 'connected', icon: 'mdi-connection', color: 'success', label: t('dropship_connections_stat_connected'),
      value: `${list.filter(connection => connection.available && connection.configured).length}/${list.length}` },
    { key: 'booking', icon: 'mdi-truck-fast-outline', color: 'primary', label: t('dropship_connections_stat_booking'), value: String(availableProviders.value.length) },
    { key: 'webhook', icon: 'mdi-webhook', color: 'info', label: t('dropship_connections_stat_webhook'),
      value: String(receiving) },
    { key: 'last', icon: 'mdi-access-point-check', color: last ? 'success' : '', label: t('dropship_connections_stat_last'), text: true,
      value: last ? relativeTime(new Date(last).toISOString(), String(locale.value)) : t('dropship_connections_stat_none') },
  ]
})

// The tenant's live stream (SSE) says when a carrier moved a shipment; the
// list, the map and an open sheet follow, and the header says it is live.
const refreshShipments = useQueuedRefresh(async () => {
  await loadShipments(false).catch(() => undefined)
})
const { connected: live } = useTenantEvents(() => tenantId.value, event => {
  if (event === 'dropship_shipments_updated') refreshShipments()
}, refreshShipments)

onMounted(async () => {
  const code = linkedCode()
  if (code) {
    tab.value = 'shipments'
    shipmentSearch.value = code
    appliedShipmentSearch.value = code
  }
  await loadAll()
  if (code) await openLinked(code)
})

// A booking the staff chat assistant prepared (#draft=… in its link): the
// form opens filled with it once the sources are known, for staff to check,
// quote and book. The fragment is dropped from the address at once.
const pendingDraft = ref<BookingDraft | null>(null)
onMounted(() => {
  const found = readBookingDraft(window.location.hash)
  if (!found) return
  window.history.replaceState(window.history.state, '', window.location.pathname + window.location.search)
  if (!canWrite.value) return
  pendingDraft.value = found
  tab.value = 'create'
})
watch([pendingDraft, loading, connections], async () => {
  const pending = pendingDraft.value
  if (!pending || loading.value || !connections.value.length) return
  pendingDraft.value = null
  // A source the draft names but this company cannot book with is not
  // swapped silently: staff are told to choose one.
  const named = pending.provider
  const providerMissing = !!named && !availableProviders.value.some(provider => provider.value === named)
  if (named && !providerMissing) draft.provider = named
  // A new source clears the address codes first (see the source watcher).
  await nextTick()
  const recipient = Object.fromEntries(Object.entries(pending.recipient).filter(([, value]) => value)) as Record<string, string>
  Object.assign(draft.recipient, recipient, { province_code: '', district_code: '', ward_code: '' })
  const parcel = Object.fromEntries(Object.entries(pending.parcel).filter(([, value]) => value !== undefined))
  Object.assign(draft.parcel, parcel)
  if (pending.order_reference) draft.order_reference = pending.order_reference
  if (pending.customer_code) draft.customer_code = pending.customer_code
  await nextTick()
  const groupName = pending.group?.toLowerCase()
  const group = groupName ? codeGroups.value.filter(item => groups.value.find(g => g.id === item.id)?.name.trim().toLowerCase() === groupName) : []
  if (group.length === 1) draft.crm_group_id = group[0].id
  if (providerMissing) notify(t('dropship_draft_provider_missing', { provider: named }), 'warning')
  else notify(t('dropship_draft_applied'), 'info')
}, { flush: 'post' })
</script>

<style scoped>
.dropship-page {
  max-width: 1440px;
  margin: 0 auto;
}

/* Clip, not hide: the window still hides a sliding tab, but is no scroll
   container, so the board's map can stay in view while the list scrolls. */
.dropship-window {
  overflow: clip;
}

.board-search {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  max-width: 640px;
  margin-bottom: 12px;
}

.board-search--filters {
  max-width: 960px;
  flex-wrap: wrap;
}

.board-search--filters > * {
  flex: 1 1 200px;
}

/* Live badge: the tenant stream is open and the board follows carriers. */
.live-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 2px 10px;
  border-radius: 999px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.75rem;
  font-weight: 700;
}

.live-badge__dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: currentColor;
}

.live-badge.is-live {
  background: rgba(var(--v-theme-success), 0.12);
  color: rgb(var(--v-theme-success));
}

.live-badge.is-live .live-badge__dot {
  box-shadow: 0 0 0 0 rgba(var(--v-theme-success), 0.6);
  animation: live-pulse 1.8s ease-out infinite;
}

/* Status tiles: each filter with its count, the way a delivery dashboard
   leads with what needs attention. */
.board-filters {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 10px;
  margin-bottom: 14px;
}

.board-filter {
  --tile: rgba(var(--v-theme-on-surface), 0.7);
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  grid-template-rows: auto auto;
  align-items: center;
  gap: 2px 10px;
  padding: 10px 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 14px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  text-align: left;
  cursor: pointer;
  transition: border-color 0.2s ease, box-shadow 0.2s ease, transform 0.2s ease;
}

.board-filter--error { --tile: rgb(var(--v-theme-error)); }
.board-filter--primary { --tile: rgb(var(--v-theme-primary)); }
.board-filter--warning { --tile: rgb(var(--v-theme-warning)); }
.board-filter--success { --tile: rgb(var(--v-theme-success)); }
.board-filter--info { --tile: rgb(var(--v-theme-info)); }

.board-filter:hover {
  box-shadow: 0 6px 18px rgba(15, 23, 42, 0.08);
  transform: translateY(-1px);
}

.board-filter:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.board-filter.is-active {
  border-color: var(--tile);
  background: color-mix(in srgb, var(--tile) 8%, rgb(var(--v-theme-surface)));
  box-shadow: inset 0 0 0 1px var(--tile);
}

.board-filter__icon {
  display: grid;
  grid-row: 1 / 3;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 11px;
  background: color-mix(in srgb, var(--tile) 14%, transparent);
  color: var(--tile);
}

.board-filter__label {
  overflow: hidden;
  color: rgba(var(--v-theme-on-surface), 0.68);
  font-size: 0.78rem;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.board-filter__count {
  font-size: 1.35rem;
  font-weight: 800;
  line-height: 1.1;
  font-variant-numeric: tabular-nums;
}

.board-filter__count--text {
  overflow: hidden;
  font-size: 1rem;
  line-height: 1.5;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* A tile that only reports (the connections overview), not a filter. */
.board-filter--static,
.board-filter--static:hover {
  box-shadow: none;
  cursor: default;
  transform: none;
}

.board-filters.connection-overview {
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
}

.connection-intro {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 0 0 16px;
  color: rgba(var(--v-theme-on-surface), 0.68);
  font-size: 0.875rem;
}

.connection-intro .v-icon {
  margin-top: 2px;
  color: rgb(var(--v-theme-info));
}

.connection-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 440px), 1fr));
  align-items: stretch;
  gap: 16px;
}

.connection-grid__wide {
  grid-column: 1 / -1;
}

/* The list beside a live map that stays in view while the list scrolls. */
.board-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(360px, 46%);
  grid-template-areas: 'list map';
  align-items: start;
  gap: 16px;
}

.board-map {
  position: sticky;
  top: 12px;
  grid-area: map;
  height: clamp(440px, calc(100vh - 260px), 720px);
}

.board-map__map {
  height: 100%;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}

.board-map__title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 5px 12px;
  border-radius: 999px;
  background: rgba(var(--v-theme-surface), 0.92);
  box-shadow: 0 2px 10px rgba(15, 23, 42, 0.12);
  font-size: 0.8rem;
  font-weight: 700;
}

.board-list {
  grid-area: list;
  min-width: 0;
}

.board-list__bar {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 0;
}

.board-list__bar:has(> *:not(.v-spacer):not(.board-list__map-toggle)) {
  margin-bottom: 12px;
}

.board-list__map-toggle {
  display: none;
}

.board-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 360px), 1fr));
  gap: 12px;
}

.board-empty {
  padding: 40px 16px;
  border: 1px dashed rgba(var(--v-theme-on-surface), 0.16);
  border-radius: 16px;
  color: rgba(var(--v-theme-on-surface), 0.6);
  text-align: center;
}

/* Booking: numbered steps beside a summary that stays in view, the way the
   board keeps its map beside the list. */
.booking-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(320px, 360px);
  align-items: start;
  gap: 16px;
}

.booking-steps {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 14px;
  min-width: 0;
}

.booking-aside {
  position: sticky;
  top: 12px;
  max-height: calc(100vh - 24px);
  overflow-y: auto;
  border-radius: 16px;
  overscroll-behavior: contain;
}

.booking-environment {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.booking-environment__label {
  color: rgba(var(--v-theme-on-surface), 0.6);
  font-size: 0.75rem;
  font-weight: 600;
}

.booking-note {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border: 1px dashed rgba(var(--v-theme-on-surface), 0.16);
  border-radius: 12px;
  color: rgba(var(--v-theme-on-surface), 0.64);
  font-size: 0.875rem;
}

@keyframes live-pulse {
  0% { box-shadow: 0 0 0 0 rgba(var(--v-theme-success), 0.6); }
  80%, 100% { box-shadow: 0 0 0 7px rgba(var(--v-theme-success), 0); }
}

@media (min-width: 1500px) {
  .board-filters {
    grid-template-columns: repeat(6, minmax(0, 1fr));
  }
}

@media (max-width: 1100px) {
  .board-filters {
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  }

  .board-layout {
    grid-template-columns: minmax(0, 1fr);
    grid-template-areas: 'list';
  }

  .board-map {
    position: static;
    display: none;
    height: 320px;
    margin-bottom: 4px;
  }

  .board-layout--map-open {
    grid-template-areas: 'map' 'list';
  }

  .board-layout--map-open .board-map {
    display: block;
  }

  .board-list__bar {
    margin-bottom: 12px;
  }

  .board-list__map-toggle {
    display: inline-flex;
  }

  .booking-layout {
    grid-template-columns: minmax(0, 1fr);
  }

  .booking-aside {
    position: static;
    max-height: none;
    overflow: visible;
  }
}

@media (prefers-reduced-motion: reduce) {
  .live-badge.is-live .live-badge__dot {
    animation: none;
  }

  .board-filter {
    transition: none;
  }

  .board-filter:hover {
    transform: none;
  }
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
