<template>
  <div data-testid="panel-missions">
    <v-card class="pa-4 pa-sm-5 mb-4">
      <div class="d-flex align-start flex-wrap ga-3 mb-3">
        <div class="text-body-2 text-medium-emphasis flex-grow-1" style="min-width: 260px">{{ $t('sm_intro') }}</div>
        <v-btn-toggle v-model="filter" density="compact" variant="outlined" mandatory divided data-testid="sm-filter">
          <v-btn value="open" size="small">{{ $t('sm_filter_open') }}</v-btn>
          <v-btn value="" size="small">{{ $t('sm_filter_all') }}</v-btn>
        </v-btn-toggle>
        <v-btn variant="text" size="small" prepend-icon="mdi-refresh" :loading="loading" @click="load">{{ $t('sm_reload') }}</v-btn>
        <v-btn v-if="canEdit" color="primary" prepend-icon="mdi-flag-plus-outline" data-testid="sm-new" @click="openEditor(null)">{{ $t('sm_new') }}</v-btn>
      </div>

      <v-alert v-if="options && !options.agents_enabled" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="sm-warn-agents-off">
        {{ $t('sm_warn_agents_off') }}
      </v-alert>
      <v-alert v-else-if="options && !options.agents.length" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="sm-warn-no-agent">
        {{ $t('sm_warn_no_agent') }}
      </v-alert>
      <v-alert v-else-if="options?.sales_team && !options.sales_team.active" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="sm-warn-team-off">
        {{ $t('sm_warn_team_off') }}
      </v-alert>

      <div v-if="!missions.length && !loading" class="text-medium-emphasis py-6 text-center" data-testid="sm-empty">{{ $t('sm_empty') }}</div>
      <div v-else class="overflow-x-auto">
        <v-table density="comfortable" hover style="min-width: 820px;">
          <thead>
            <tr>
              <th>{{ $t('sm_col_mission') }}</th>
              <th>{{ $t('sm_col_customer') }}</th>
              <th class="text-right">{{ $t('sm_col_lot') }}</th>
              <th class="text-right">{{ $t('sm_col_prices') }}</th>
              <th>{{ $t('sm_col_status') }}</th>
              <th>{{ $t('sm_col_result') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in missions" :key="m.id" class="cursor-pointer" :data-testid="`sm-row-${m.id}`" @click="openDetail(m.id)">
              <td>
                <div class="font-weight-medium">{{ m.title }}</div>
                <div v-if="m.lot_mode === 'line'" class="text-caption text-medium-emphasis">{{ m.product_name }} · {{ $t('sm_lot_row_line', { code: m.line_code, n: (m.lot_items || []).length }) }}</div>
                <div v-else class="text-caption text-medium-emphasis">{{ m.product_name }} · {{ m.sku }}</div>
              </td>
              <td>
                <div>{{ m.customer_code }}</div>
                <div class="text-caption text-medium-emphasis">{{ m.customer_name }}</div>
              </td>
              <td class="text-right tabular">
                {{ m.quantity }} {{ (m.unit || '').toLowerCase() }}
                <div v-if="m.whole_lot" class="text-caption text-medium-emphasis">{{ $t('sm_field_whole_lot') }}</div>
              </td>
              <td class="text-right tabular">
                {{ vnd(m.opening_price) }} / <strong>{{ vnd(m.current_offer || m.opening_price) }}</strong> / <span class="text-error">{{ vnd(m.floor_price) }}</span>
                <div class="text-caption text-medium-emphasis">{{ $t('sm_offers_count', { n: m.offers }) }}</div>
              </td>
              <td><v-chip size="small" variant="tonal" :color="statusColor(m.status)">{{ statusText(m.status) }}</v-chip></td>
              <td class="text-caption">
                <span v-if="m.agreed_price">{{ m.agreed_quantity }} × {{ vnd(m.agreed_price) }}</span>
                <span v-if="m.order_code"> · {{ m.order_code }}</span>
              </td>
            </tr>
          </tbody>
        </v-table>
      </div>
    </v-card>

    <!-- Create / edit -->
    <v-dialog v-model="editor" :max-width="draft.lot_mode === 'line' ? 960 : 760" scrollable>
      <v-card>
        <v-card-title class="text-h6">{{ draft.id ? $t('sm_dialog_edit') : $t('sm_dialog_new') }}</v-card-title>
        <v-card-text>
          <div class="text-subtitle-2 font-weight-bold mb-2">{{ $t('sm_section_what') }}</div>
          <v-row dense>
            <v-col cols="12" md="6">
              <v-autocomplete
                v-model="draft.customer_code"
                v-model:search="customerSearch"
                :items="customerItems"
                item-title="title"
                item-value="value"
                :label="$t('sm_field_customer')"
                :hint="$t('sm_field_customer_hint')"
                :error-messages="fieldError('customer_code')"
                :loading="customerLoading"
                :no-data-text="customerNoData"
                persistent-hint
                no-filter
                @update:menu="customerMenu"
                variant="outlined"
                density="compact"
                data-testid="sm-field-customer"
              />
            </v-col>
            <v-col cols="12">
              <div class="text-caption text-medium-emphasis mb-1">{{ $t('sm_lot_mode') }}</div>
              <v-btn-toggle v-model="draft.lot_mode" mandatory density="compact" variant="outlined" divided color="primary" data-testid="sm-lot-mode">
                <v-btn value="sku" size="small" prepend-icon="mdi-barcode">{{ $t('sm_lot_mode_sku') }}</v-btn>
                <v-btn value="line" size="small" prepend-icon="mdi-view-list-outline">{{ $t('sm_lot_mode_line') }}</v-btn>
              </v-btn-toggle>
              <div class="text-caption text-medium-emphasis mt-1">{{ $t(draft.lot_mode === 'line' ? 'sm_lot_mode_line_hint' : 'sm_lot_mode_sku_hint') }}</div>
            </v-col>
            <v-col v-if="draft.lot_mode === 'line'" cols="12">
              <v-autocomplete
                v-model="draft.line_code"
                v-model:search="lineSearch"
                :items="lineItems"
                item-title="title"
                item-value="value"
                :label="$t('sm_field_line')"
                :hint="$t('sm_field_line_hint')"
                :error-messages="fieldError('line_code')"
                :loading="lineLoading"
                :no-data-text="lineNoData"
                persistent-hint
                no-filter
                @update:menu="lineMenu"
                variant="outlined"
                density="compact"
                data-testid="sm-field-line"
                @update:model-value="pickLine"
              />
            </v-col>
            <v-col v-else cols="12" md="6">
              <v-autocomplete
                v-model="draft.sku"
                v-model:search="productSearch"
                :items="productItems"
                item-title="title"
                item-value="value"
                :label="$t('sm_field_product')"
                :hint="$t('sm_field_product_hint')"
                :error-messages="fieldError('sku')"
                :loading="productLoading"
                :no-data-text="productNoData"
                persistent-hint
                no-filter
                @update:menu="productMenu"
                variant="outlined"
                density="compact"
                data-testid="sm-field-product"
                @update:model-value="pickProduct"
              />
            </v-col>
            <v-col v-if="draft.lot_mode === 'sku' && draft.sku" cols="12">
              <v-card variant="tonal" density="compact" class="pa-3" data-testid="sm-product-facts">
                <div v-if="factsLoading" class="text-caption text-medium-emphasis">{{ $t('sm_facts_loading') }}</div>
                <div v-else-if="facts" class="facts">
                  <div>
                    <div class="text-caption text-medium-emphasis">{{ $t('sm_facts_price') }}</div>
                    <div class="font-weight-medium tabular" data-testid="sm-facts-price">{{ facts.list_price ? vnd(facts.list_price) : $t('sm_facts_no_price') }}</div>
                    <div class="text-caption text-medium-emphasis">{{ facts.live ? $t('sm_facts_live') : $t('sm_facts_synced', { time: formatTime(facts.synced_at) }) }}</div>
                  </div>
                  <div>
                    <div class="text-caption text-medium-emphasis">{{ draft.lot_warehouses.length ? $t('sm_facts_stock_chosen') : $t('sm_facts_stock') }}</div>
                    <div class="font-weight-medium tabular" data-testid="sm-facts-stock">{{ stockShown === null ? $t('sm_facts_stock_unknown') : `${stockShown} ${(facts.unit || '').toLowerCase()}` }}</div>
                    <div class="text-caption text-medium-emphasis">{{ facts.copy_sku ? $t('sm_facts_stock_with_copy', { copy: facts.copy_sku }) : $t('sm_facts_stock_main') }}</div>
                  </div>
                  <div>
                    <div class="text-caption text-medium-emphasis"><v-icon size="x-small" icon="mdi-eye-off-outline" /> {{ $t('sm_facts_purchase') }}</div>
                    <div class="font-weight-medium tabular" data-testid="sm-facts-purchase">{{ facts.purchase_price ? vnd(facts.purchase_price) : $t('sm_facts_no_price') }}</div>
                    <div class="text-caption text-medium-emphasis">{{ $t('sm_facts_purchase_hint') }}</div>
                  </div>
                  <div>
                    <div class="text-caption text-medium-emphasis"><v-icon size="x-small" icon="mdi-eye-outline" /> {{ $t('sm_facts_customer_last') }}</div>
                    <div class="font-weight-medium tabular" data-testid="sm-facts-customer-last">{{ facts.customer_last ? vnd(facts.customer_last.price) : (draft.customer_code ? $t('sm_facts_customer_none') : $t('sm_facts_pick_customer')) }}</div>
                    <div v-if="facts.customer_last" class="text-caption text-medium-emphasis">
                      {{ $t('sm_facts_customer_last_detail', { qty: facts.customer_last.quantity, unit: (facts.unit || '').toLowerCase(), date: formatDate(facts.customer_last.date) }) }}
                    </div>
                    <div v-else class="text-caption text-medium-emphasis">{{ $t('sm_facts_customer_last_hint') }}</div>
                  </div>
                </div>
                <div v-else class="text-caption text-error">{{ factsError || $t('sm_facts_failed') }}</div>
              </v-card>
            </v-col>
            <v-col v-if="draft.lot_mode === 'sku'" cols="12" md="4">
              <v-text-field v-model.number="draft.quantity" type="number" min="1" :label="$t('sm_field_quantity')" :error-messages="fieldError('quantity')"
                variant="outlined" density="compact" data-testid="sm-field-quantity" />
            </v-col>
            <v-col cols="12" :md="draft.lot_mode === 'sku' ? 8 : 12">
              <v-switch v-model="draft.whole_lot" color="primary" inset density="compact" :label="$t('sm_field_whole_lot')" :hint="$t('sm_field_whole_lot_hint')" persistent-hint />
            </v-col>
            <v-col cols="12">
              <SalesLotCard
                v-model:colors="draft.lot_colors"
                v-model:sizes="draft.lot_sizes"
                v-model:warehouses="draft.lot_warehouses"
                v-model:items="draft.lot_items"
                :tenant-id="tenantId"
                :mode="draft.lot_mode"
                :sku="draft.sku"
                :line-code="draft.line_code"
                :quantity="draft.quantity"
                :customer="draft.customer_code"
                :mission-id="draft.id"
                @check="lotCheck = $event"
              />
              <div v-if="fieldError('lot').length || fieldError('lot_items').length" class="text-caption text-error mt-1" data-testid="sm-lot-error">
                {{ [...fieldError('lot'), ...fieldError('lot_items')].join(' ') }}
              </div>
            </v-col>
            <v-col cols="12">
              <v-text-field v-model="draft.title" :label="$t('sm_field_title')" :hint="$t('sm_field_title_hint')" :error-messages="fieldError('title')"
                persistent-hint variant="outlined" density="compact" />
            </v-col>
          </v-row>

          <div class="text-subtitle-2 font-weight-bold mt-4 mb-2">{{ $t('sm_section_price') }}</div>
          <v-row dense>
            <v-col cols="12" md="6">
              <v-text-field v-model.number="draft.list_price" type="number" :label="$t('sm_field_list_price')"
                :hint="draft.list_price_custom ? $t('sm_field_list_price_hint') : $t('sm_field_list_price_locked_hint')"
                :readonly="!draft.list_price_custom" :error-messages="fieldError('list_price')"
                persistent-hint variant="outlined" density="compact" :suffix="vndSuffix(draft.list_price)"
                :prepend-inner-icon="draft.list_price_custom ? undefined : 'mdi-lock-outline'" data-testid="sm-field-list-price">
                <template #append>
                  <v-checkbox-btn v-model="draft.list_price_custom" density="compact" data-testid="sm-field-list-price-custom" @update:model-value="toggleCustomPrice" />
                  <span class="text-caption text-no-wrap">{{ $t('sm_field_list_price_custom') }}</span>
                </template>
              </v-text-field>
            </v-col>
            <v-col cols="12" md="6">
              <v-text-field v-model.number="draft.opening_price" type="number" :label="$t('sm_field_opening')" :hint="$t('sm_field_opening_hint')"
                :error-messages="fieldError('opening_price')" persistent-hint variant="outlined" density="compact" :suffix="vndSuffix(draft.opening_price)"
                data-testid="sm-field-opening" />
            </v-col>
            <v-col cols="12" md="6">
              <v-text-field v-model.number="draft.floor_price" type="number" :label="$t('sm_field_floor')" :hint="$t('sm_field_floor_hint')"
                :error-messages="fieldError('floor_price')" persistent-hint variant="outlined" density="compact" prepend-inner-icon="mdi-eye-off-outline"
                :suffix="vndSuffix(draft.floor_price)" data-testid="sm-field-floor" />
            </v-col>
            <v-col cols="12" md="6">
              <v-text-field v-model.number="draft.max_step" type="number" :label="$t('sm_field_step')" :hint="$t('sm_field_step_hint')"
                persistent-hint variant="outlined" density="compact" :suffix="vndSuffix(draft.max_step)" />
            </v-col>
          </v-row>
          <v-alert v-for="w in priceWarnings" :key="w.key" :type="w.error ? 'error' : 'warning'" variant="tonal" density="compact" class="mt-2"
            :data-testid="`sm-warn-${w.key}`">{{ w.text }}</v-alert>

          <div class="d-flex align-center mt-4 mb-2">
            <div class="text-subtitle-2 font-weight-bold flex-grow-1">{{ $t('sm_section_how') }}</div>
            <v-menu v-if="noteTemplates.length">
              <template #activator="{ props: menu }">
                <v-btn v-bind="menu" size="small" variant="text" prepend-icon="mdi-text-box-outline" data-testid="sm-note-template">{{ $t('sm_use_template') }}</v-btn>
              </template>
              <v-list density="compact">
                <v-list-item v-for="tpl in noteTemplates" :key="tpl.key" :title="tpl.title" @click="draft.brief = tpl.text" />
              </v-list>
            </v-menu>
          </div>
          <v-textarea v-model="draft.brief" :label="$t('sm_field_brief')" :hint="$t('sm_field_brief_hint')" :error-messages="fieldError('brief')"
            persistent-hint variant="outlined" density="compact" rows="3" auto-grow counter="4000" data-testid="sm-field-brief" />
          <v-radio-group v-model="draft.close_mode" :label="$t('sm_field_close_mode')" density="compact" class="mt-2" hide-details>
            <v-radio value="customer_confirm" :label="$t('sm_close_customer_confirm')" />
            <v-radio value="manager" :label="$t('sm_close_manager')" />
          </v-radio-group>
          <v-row dense class="mt-2">
            <v-col cols="12" md="6">
              <v-select v-model="draft.agent_key" :items="agentItems" :label="$t('sm_field_agent')" :error-messages="fieldError('agent_key')"
                variant="outlined" density="compact" />
            </v-col>
            <v-col cols="12" md="6">
              <v-text-field v-model="draft.deadline_local" type="datetime-local" :label="$t('sm_field_deadline')" :hint="$t('sm_field_deadline_hint')"
                persistent-hint variant="outlined" density="compact" clearable />
            </v-col>
            <v-col cols="12">
              <v-select v-model="draft.owner_user_id" :items="ownerItems" :label="$t('sm_field_owner')" :hint="$t('sm_field_owner_hint')"
                :error-messages="fieldError('owner_user_id')" persistent-hint variant="outlined" density="compact" data-testid="sm-field-owner" />
            </v-col>
            <v-col cols="12">
              <v-select v-model="draft.alert_group_id" :items="alertItems" :label="$t('sm_field_alert_group')" :hint="$t('sm_field_alert_group_hint')"
                :error-messages="fieldError('alert_group_id')" persistent-hint variant="outlined" density="compact" />
            </v-col>
          </v-row>
          <v-alert v-if="saveError" type="error" variant="tonal" density="compact" class="mt-3">{{ saveError }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="editor = false">{{ $t('sm_cancel') }}</v-btn>
          <v-btn color="primary" :loading="saving" data-testid="sm-save" @click="save">{{ $t('sm_save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Detail -->
    <v-dialog v-model="detailOpen" max-width="820" scrollable>
      <v-card v-if="detail">
        <v-card-title class="d-flex align-center flex-wrap ga-2">
          <span class="text-h6">{{ detail.mission.title }}</span>
          <v-chip size="small" variant="tonal" :color="statusColor(detail.mission.status)">{{ statusText(detail.mission.status) }}</v-chip>
        </v-card-title>
        <v-card-text>
          <div class="d-flex flex-wrap ga-4 mb-3 text-body-2">
            <div><span class="text-medium-emphasis">{{ $t('sm_col_customer') }}:</span> {{ detail.mission.customer_code }} {{ detail.mission.customer_name }}</div>
            <div><span class="text-medium-emphasis">{{ $t('sm_col_lot') }}:</span> {{ detail.mission.quantity }} {{ detail.mission.product_name }}</div>
            <div><span class="text-medium-emphasis">{{ $t('sm_col_prices') }}:</span>
              {{ vnd(detail.mission.opening_price) }} / {{ vnd(detail.mission.current_offer || detail.mission.opening_price) }} /
              <span class="text-error">{{ vnd(detail.mission.floor_price) }}</span></div>
            <div v-if="detail.mission.agreed_price"><span class="text-medium-emphasis">{{ $t('sm_detail_agreed') }}:</span>
              {{ detail.mission.agreed_quantity }} × {{ vnd(detail.mission.agreed_price) }}</div>
            <div v-if="detail.mission.order_code"><span class="text-medium-emphasis">{{ $t('sm_detail_order') }}:</span> {{ detail.mission.order_code }}</div>
          </div>
          <div v-if="detail.mission.lot_warehouses?.length" class="text-body-2 mb-2" data-testid="sm-detail-warehouses">
            <span class="text-medium-emphasis">{{ $t('sm_lot_warehouses') }}:</span> {{ detail.mission.lot_warehouses.join(', ') }}
          </div>
          <template v-if="detail.mission.lot_mode === 'line'">
            <div class="text-subtitle-2 font-weight-bold mb-1">{{ $t('sm_detail_lot_items', { code: detail.mission.line_code }) }}</div>
            <v-table density="compact" class="mb-3" data-testid="sm-detail-items">
              <thead>
                <tr>
                  <th>{{ $t('sm_lot_v_sku') }}</th>
                  <th>{{ $t('sm_lot_v_color') }}</th>
                  <th>{{ $t('sm_lot_v_size') }}</th>
                  <th class="text-right">{{ $t('sm_lot_v_quantity') }}</th>
                  <th v-if="detail.mission.agreed_items?.length" class="text-right">{{ $t('sm_lot_v_agreed') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="it in detail.mission.lot_items || []" :key="it.sku">
                  <td><code>{{ it.sku }}</code></td>
                  <td>{{ it.color || '—' }}</td>
                  <td>{{ it.size || '—' }}</td>
                  <td class="text-right tabular">{{ it.quantity }}</td>
                  <td v-if="detail.mission.agreed_items?.length" class="text-right tabular">{{ agreedOf(it.sku) || '—' }}</td>
                </tr>
              </tbody>
            </v-table>
          </template>
          <v-alert v-if="detail.mission.outcome" variant="tonal" density="compact" class="mb-3">
            <strong>{{ $t('sm_detail_outcome') }}:</strong> {{ detail.mission.outcome }}
          </v-alert>
          <div v-if="detail.mission.owner_user_id" class="text-body-2 mb-2">
            <span class="text-medium-emphasis">{{ $t('sm_field_owner') }}:</span> {{ ownerName(detail.mission.owner_user_id) }}
          </div>
          <v-alert v-if="detail.mission.last_instruction || detail.mission.manager_price" type="info" variant="tonal" density="compact" class="mb-3" data-testid="sm-instruction">
            <div v-if="detail.mission.manager_price"><strong>{{ $t('sm_detail_manager_price') }}:</strong> {{ vnd(detail.mission.manager_price) }}</div>
            <div v-if="detail.mission.last_instruction"><strong>{{ $t('sm_detail_instruction') }}:</strong> {{ detail.mission.last_instruction }}</div>
          </v-alert>
          <template v-if="detail.questions?.length">
            <div class="text-subtitle-2 font-weight-bold mb-1">{{ $t('sm_detail_questions') }}</div>
            <v-table density="compact" class="mb-4" data-testid="sm-questions">
              <tbody>
                <tr v-for="q in detail.questions" :key="q.id">
                  <td class="text-no-wrap"><code>{{ q.code }}</code></td>
                  <td>
                    <div>{{ q.question }}<span v-if="q.price"> · {{ vnd(q.price) }}</span></div>
                    <div v-if="q.answer" class="text-caption"><strong>{{ $t('sm_question_answer') }}:</strong> {{ q.answer }}</div>
                    <div class="text-caption text-medium-emphasis">{{ formatTime(q.asked_at) }}<span v-if="q.sent_via"> · {{ viaText(q.sent_via) }}</span></div>
                  </td>
                  <td class="text-no-wrap"><v-chip size="x-small" variant="tonal" :color="q.status === 'answered' ? 'success' : q.status === 'pending' ? 'warning' : 'grey'">{{ questionStatus(q.status) }}</v-chip></td>
                </tr>
              </tbody>
            </v-table>
          </template>

          <div class="text-subtitle-2 font-weight-bold">{{ $t('sm_detail_bot_view') }}</div>
          <div class="text-caption text-medium-emphasis mb-1">{{ $t('sm_detail_bot_view_hint') }}</div>
          <pre class="bot-brief mb-4" data-testid="sm-bot-brief">{{ detail.mission.bot_brief }}</pre>

          <div class="text-subtitle-2 font-weight-bold mb-1">{{ $t('sm_detail_history') }}</div>
          <v-timeline density="compact" side="end" truncate-line="both">
            <v-timeline-item v-for="e in detail.events" :key="e.id" size="x-small" :dot-color="eventColor(e.kind)">
              <div class="text-body-2">
                <strong>{{ eventText(e.kind) }}</strong>
                <span v-if="e.price"> · {{ vnd(e.price) }}</span>
                <span v-if="e.quantity"> · {{ e.quantity }}</span>
              </div>
              <div v-if="e.text" class="text-caption text-medium-emphasis">{{ eventNote(e) }}</div>
              <div class="text-caption text-medium-emphasis">{{ formatTime(e.created_at) }}</div>
            </v-timeline-item>
          </v-timeline>
        </v-card-text>
        <v-card-actions class="flex-wrap">
          <template v-if="canEdit">
            <v-btn v-if="editable(detail.mission.status)" variant="text" prepend-icon="mdi-pencil" @click="openEditor(detail.mission)">{{ $t('sm_action_edit') }}</v-btn>
            <v-btn v-if="detail.mission.status === 'active'" variant="text" @click="setStatus('paused')">{{ $t('sm_action_pause') }}</v-btn>
            <v-btn v-if="['paused', 'needs_manager', 'lost', 'expired'].includes(detail.mission.status)" variant="text" @click="setStatus('active')">{{ $t('sm_action_resume') }}</v-btn>
            <v-btn v-if="['needs_manager', 'awaiting_confirm'].includes(detail.mission.status)" variant="text" color="success" @click="setStatus('won')">{{ $t('sm_action_mark_won') }}</v-btn>
            <v-btn v-if="detail.mission.status === 'needs_manager'" variant="text" @click="setStatus('lost')">{{ $t('sm_action_mark_lost') }}</v-btn>
            <v-btn v-if="editable(detail.mission.status)" variant="text" color="error" @click="setStatus('cancelled')">{{ $t('sm_action_cancel') }}</v-btn>
          </template>
          <v-spacer />
          <v-btn variant="text" @click="detailOpen = false">{{ $t('sm_cancel') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'
import { useMissionPicker } from './useMissionPicker'
import SalesLotCard, { type LotCheck, type LotItem } from './SalesLotCard.vue'

export interface SalesMission {
  id: string
  title: string
  customer_code: string
  customer_name: string
  sku: string
  product_name: string
  unit: string
  quantity: number
  whole_lot: boolean
  list_price: number
  opening_price: number
  floor_price: number
  max_step: number
  brief: string
  agent_key: string
  close_mode: 'customer_confirm' | 'manager'
  alert_group_id: string
  status: string
  deadline: string | null
  current_offer: number
  customer_bid: number
  offers: number
  agreed_price: number
  agreed_quantity: number
  order_code: string
  outcome: string
  owner_user_id?: string
  manager_price?: number
  last_instruction?: string
  bot_brief?: string
  list_price_custom?: boolean
  customer_last_price?: number
  // A lot picked as a whole product line: line_code, colour and size
  // filters, and the SKUs with their quantities. lot_warehouses: the
  // warehouses whose available stock the lot may use (empty: main only).
  lot_mode?: 'sku' | 'line'
  line_code?: string
  lot_colors?: string[] | null
  lot_sizes?: string[] | null
  lot_warehouses?: string[] | null
  lot_items?: { sku: string, name?: string, color?: string, size?: string, quantity: number, price?: number }[] | null
  agreed_items?: { sku: string, quantity: number }[] | null
}

// ProductFacts is GET /sales-missions/product: the ERP view of a product.
// purchase_price is internal; the bot never sees it.
interface ProductFacts {
  sku: string
  name: string
  unit: string
  list_price: number
  purchase_price: number
  synced_at: string
  live: boolean
  copy_sku?: string
  stock: number | null
  customer_last?: { price: number, quantity: number, date: string, order_ref: string } | null
}

interface MissionQuestion {
  id: string
  code: string
  status: string
  question: string
  price: number
  answer: string
  sent_via: string
  asked_at: string
}

interface MissionEvent {
  id: string
  kind: string
  actor: string
  price: number
  quantity: number
  text: string
  created_at: string
}

interface Options {
  agents_enabled: boolean
  agents: { key: string, name: string, is_active: boolean }[]
  alert_groups: { id: string, name: string }[]
  owners?: { id: string, name: string, email: string }[]
  sales_team?: { exists: boolean, active: boolean, id: string }
}

interface SalesTemplate { key: string, title: string, field: string, text: string }

const props = defineProps<{ tenantId: string, canEdit: boolean }>()
const emit = defineEmits<{ notify: [text: string, color?: string] }>()
const { t, te } = useI18n()

const filter = ref<'open' | ''>('open')
const missions = ref<SalesMission[]>([])
const loading = ref(false)
const options = ref<Options | null>(null)

const base = computed(() => `/tenants/${props.tenantId}/sales-missions`)
let loadRequest = 0

async function load() {
  const request = ++loadRequest
  const status = filter.value
  loading.value = true
  try {
    const [list, opts] = await Promise.all([
      api.get(base.value, { params: { status } }),
      api.get(`${base.value}/options`),
    ])
    if (request !== loadRequest) return
    missions.value = list.data.missions || []
    options.value = opts.data
    loadTemplates()
  } catch {
    if (request !== loadRequest) return
    emit('notify', t('ag_test_err_generic'), 'error')
  } finally {
    if (request === loadRequest) loading.value = false
  }
}
watch(filter, load)
onMounted(load)
useTenantEventRefresh(() => props.tenantId, 'sales_missions_updated', load)

const templates = ref<SalesTemplate[]>([])
let templatesLoaded = false
async function loadTemplates() {
  if (templatesLoaded) return
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/sales-templates`)
    templates.value = data.templates || []
    templatesLoaded = true
  } catch {
    templates.value = []
  }
}
const noteTemplates = computed(() => templates.value.filter(x => x.field === 'mission_note'))
const ownerItems = computed(() => [
  { title: t('sm_field_owner_me'), value: '' },
  ...(options.value?.owners || []).map(o => ({ title: o.name ? `${o.name} (${o.email})` : o.email, value: o.id })),
])
function ownerName(id: string): string {
  const o = options.value?.owners?.find(x => x.id === id)
  return o ? (o.name || o.email) : id
}
function questionStatus(s: string): string {
  return te(`sm_question_${s}`) ? t(`sm_question_${s}`) : s
}
function viaText(v: string): string {
  return te(`sm_via_${v}`) ? t(`sm_via_${v}`) : v
}

const vndFormat = new Intl.NumberFormat('vi-VN')
function vnd(v: number | null | undefined): string {
  return v ? `${vndFormat.format(v)} đ` : '—'
}
function vndSuffix(v: number | null | undefined): string {
  return v ? vndFormat.format(v) : ''
}
function formatDate(s: string): string {
  return new Date(s).toLocaleDateString('vi-VN', { day: '2-digit', month: '2-digit', year: 'numeric' })
}
function formatTime(s: string): string {
  return new Date(s).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}
function statusText(s: string): string {
  return te(`sm_status_${s}`) ? t(`sm_status_${s}`) : s
}
function statusColor(s: string): string {
  return ({ active: 'primary', awaiting_confirm: 'info', won: 'success', lost: 'grey', needs_manager: 'warning', paused: 'grey', cancelled: 'grey', expired: 'grey' } as Record<string, string>)[s] || 'grey'
}
// Refusals store the backend's reason code; show it in words.
function eventNote(e: { kind: string; text: string }) {
  if (e.kind.endsWith('_refused') && te(`sm_refuse_${e.text}`)) return t(`sm_refuse_${e.text}`)
  return e.text
}

function eventText(kind: string): string {
  return te(`sm_event_${kind}`) ? t(`sm_event_${kind}`) : kind
}
function eventColor(kind: string): string {
  if (['offer_refused', 'close_refused', 'order_failed'].includes(kind)) return 'error'
  if (['agreed', 'order_written', 'manager_answer'].includes(kind)) return 'success'
  if (['customer_bid', 'asked_manager'].includes(kind)) return 'info'
  return 'primary'
}
function editable(status: string): boolean {
  return ['active', 'paused', 'needs_manager'].includes(status)
}

// ---- editor ----
interface Draft {
  id: string
  title: string
  customer_code: string
  sku: string
  quantity: number
  whole_lot: boolean
  list_price: number
  list_price_custom: boolean
  opening_price: number
  floor_price: number
  max_step: number
  brief: string
  agent_key: string
  close_mode: 'customer_confirm' | 'manager'
  alert_group_id: string
  owner_user_id: string
  deadline_local: string
  lot_mode: 'sku' | 'line'
  line_code: string
  lot_colors: string[]
  lot_sizes: string[]
  lot_warehouses: string[]
  // null: all the usable stock of every SKU of the line.
  lot_items: LotItem[] | null
}
const editor = ref(false)
const saving = ref(false)
const saveError = ref('')
const errors = ref<Record<string, string>>({})
const draft = ref<Draft>(emptyDraft())
const tenantBase = () => `/tenants/${props.tenantId}`
const {
  search: customerSearch, items: customerItems, loading: customerLoading, noDataText: customerNoData, onMenu: customerMenu, seed: seedCustomer,
} = useMissionPicker('customer', tenantBase, t, () => draft.value.customer_code)
const {
  search: productSearch, items: productItems, loading: productLoading, noDataText: productNoData, onMenu: productMenu, seed: seedProduct,
} = useMissionPicker('product', tenantBase, t, () => draft.value.sku)
const {
  search: lineSearch, items: lineItems, loading: lineLoading, noDataText: lineNoData, onMenu: lineMenu, seed: seedLine,
} = useMissionPicker('line', tenantBase, t, () => draft.value.line_code)
const lotCheck = ref<LotCheck | null>(null)

function emptyDraft(): Draft {
  return {
    id: '', title: '', customer_code: '', sku: '', quantity: 1, whole_lot: true, list_price: 0, list_price_custom: false, opening_price: 0, floor_price: 0,
    max_step: 0, brief: '', agent_key: '', close_mode: 'customer_confirm', alert_group_id: '', owner_user_id: '', deadline_local: '',
    lot_mode: 'sku', line_code: '', lot_colors: [], lot_sizes: [], lot_warehouses: [], lot_items: null,
  }
}
function toLocalInput(iso: string | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}
function openEditor(m: SalesMission | null) {
  errors.value = {}
  saveError.value = ''
  if (m) {
    draft.value = {
      id: m.id, title: m.title, customer_code: m.customer_code, sku: m.sku, quantity: m.quantity, whole_lot: m.whole_lot,
      list_price: m.list_price, list_price_custom: !!m.list_price_custom, opening_price: m.opening_price, floor_price: m.floor_price, max_step: m.max_step, brief: m.brief,
      agent_key: m.agent_key, close_mode: m.close_mode, alert_group_id: m.alert_group_id, owner_user_id: m.owner_user_id || '',
      deadline_local: toLocalInput(m.deadline),
      lot_mode: m.lot_mode === 'line' ? 'line' : 'sku', line_code: m.line_code || '', lot_colors: [...(m.lot_colors || [])],
      lot_sizes: [...(m.lot_sizes || [])], lot_warehouses: [...(m.lot_warehouses || [])],
      lot_items: m.lot_mode === 'line' ? (m.lot_items || []).map(it => ({ sku: it.sku, quantity: it.quantity })) : null,
    }
    seedCustomer({ title: `${m.customer_code} - ${m.customer_name}`, value: m.customer_code })
    if (m.lot_mode === 'line') {
      draft.value.sku = ''
      seedProduct(null)
      seedLine({ title: `${m.line_code} - ${m.product_name}`, value: m.line_code || '' })
    } else {
      seedProduct({ title: `${m.sku} - ${m.product_name}`, value: m.sku })
      seedLine(null)
    }
  } else {
    draft.value = emptyDraft()
    seedCustomer(null)
    seedProduct(null)
    seedLine(null)
  }
  lotCheck.value = null
  facts.value = null
  detailOpen.value = false
  editor.value = true
  loadFacts()
}
function fieldError(field: string): string[] {
  return errors.value[field] ? [errors.value[field]] : []
}
function pickProduct(sku: string) {
  const item = productItems.value.find(i => i.value === sku)
  if (item?.price && !draft.value.list_price_custom) draft.value.list_price = item.price
}
// A new line starts with every colour, size and all the usable stock.
function pickLine() {
  draft.value.lot_colors = []
  draft.value.lot_sizes = []
  draft.value.lot_items = null
}
watch(() => editor.value && draft.value.lot_mode, mode => {
  if (!mode) return
  if (mode === 'line') draft.value.lot_items = draft.value.lot_items ?? null
  lotCheck.value = null
})
// The line lot's ERP price is its lowest SKU price, unless "Giá khác".
watch(lotCheck, c => {
  if (c && draft.value.lot_mode === 'line' && !draft.value.list_price_custom) draft.value.list_price = c.list_price
})
// stockShown: the stock of the warehouses the lot may use, once checked.
const stockShown = computed(() => {
  if (lotCheck.value && lotCheck.value.lot_mode === draft.value.lot_mode) return lotCheck.value.stock_known ? lotCheck.value.usable : null
  return facts.value ? facts.value.stock : null
})
function agreedOf(sku: string): number {
  return detail.value?.mission.agreed_items?.find(x => x.sku === sku)?.quantity || 0
}

// ---- product facts: ERP price, stock, purchase price, customer's last price ----
const facts = ref<ProductFacts | null>(null)
const factsLoading = ref(false)
const factsError = ref('')
let factsSeq = 0
async function loadFacts() {
  const { sku, customer_code: customer } = draft.value
  const seq = ++factsSeq
  factsError.value = ''
  if (!sku) {
    facts.value = null
    return
  }
  factsLoading.value = true
  try {
    const { data } = await api.get(`${base.value}/product`, { params: { sku, customer } })
    if (seq !== factsSeq) return
    facts.value = data.product
    // The ERP price is the list price unless the manager chose another.
    if (facts.value && !draft.value.list_price_custom) draft.value.list_price = facts.value.list_price
  } catch (e: any) {
    if (seq !== factsSeq) return
    facts.value = null
    factsError.value = e?.response?.data?.message || ''
  } finally {
    if (seq === factsSeq) factsLoading.value = false
  }
}
watch(() => [draft.value.sku, draft.value.customer_code], () => { if (editor.value) loadFacts() })
function toggleCustomPrice(custom: boolean | null) {
  if (custom) return
  if (draft.value.lot_mode === 'line' && lotCheck.value) draft.value.list_price = lotCheck.value.list_price
  else if (facts.value) draft.value.list_price = facts.value.list_price
}

// priceWarnings: checks against the ERP while the manager types. Only the
// floor below the purchase price blocks saving (the server refuses it too).
const priceWarnings = computed(() => {
  const out: { key: string, text: string, error?: boolean }[] = []
  const d = draft.value
  const c = lotCheck.value
  // A line lot is checked by the lot card (stock per SKU); its prices are
  // the lowest ERP price and the highest company purchase price.
  const f = d.lot_mode === 'line'
    ? (c ? { purchase_price: c.purchase_price, list_price: c.list_price, stock: null, unit: c.unit, customer_last: c.customer_last || null } : null)
    : (facts.value ? { ...facts.value, stock: stockShown.value } : null)
  if (!f) return out
  const opening = Number(d.opening_price) || 0
  const floor = Number(d.floor_price) || 0
  const qty = Number(d.quantity) || 0
  if (f.purchase_price && floor && floor < f.purchase_price) {
    out.push({ key: 'floor-purchase', error: true, text: t('sm_warn_floor_purchase', { price: vnd(f.purchase_price) }) })
  }
  if (f.list_price && opening > f.list_price) {
    out.push({ key: 'opening-list', text: t('sm_warn_opening_list', { price: vnd(f.list_price) }) })
  }
  if (f.stock !== null && f.stock !== undefined && qty > f.stock) {
    out.push({ key: 'stock', text: t('sm_warn_stock', { stock: f.stock, unit: (f.unit || '').toLowerCase() }) })
  }
  if (f.customer_last && opening > f.customer_last.price) {
    out.push({ key: 'customer-last', text: t('sm_warn_customer_last', { price: vnd(f.customer_last.price) }) })
  }
  return out
})

const agentItems = computed(() => [
  { title: t('sm_field_agent_any'), value: '' },
  ...(options.value?.agents || []).map(a => ({ title: a.name, value: a.key })),
])
const alertItems = computed(() => [
  { title: t('sm_field_alert_none'), value: '' },
  ...(options.value?.alert_groups || []).map(g => ({ title: g.name, value: g.id })),
])

async function save() {
  saving.value = true
  errors.value = {}
  saveError.value = ''
  const d = draft.value
  const body = {
    title: d.title, customer_code: d.customer_code, sku: d.sku, quantity: Number(d.quantity) || 0, whole_lot: d.whole_lot,
    list_price: Number(d.list_price) || 0, list_price_custom: d.list_price_custom, opening_price: Number(d.opening_price) || 0, floor_price: Number(d.floor_price) || 0,
    max_step: Number(d.max_step) || 0, brief: d.brief, agent_key: d.agent_key, close_mode: d.close_mode, alert_group_id: d.alert_group_id,
    owner_user_id: d.owner_user_id,
    deadline: d.deadline_local ? new Date(d.deadline_local).toISOString() : null,
    lot_mode: d.lot_mode,
    lot_warehouses: d.lot_warehouses,
    ...(d.lot_mode === 'line'
      ? {
          sku: '', line_code: d.line_code, lot_colors: d.lot_colors, lot_sizes: d.lot_sizes,
          // Save exactly what the check showed; the server checks it again.
          lot_items: d.lot_items ?? (lotCheck.value ? lotCheck.value.variants.map(v => ({ sku: v.sku, quantity: v.quantity })) : null),
          quantity: lotCheck.value?.quantity || 0,
        }
      : {}),
  }
  try {
    if (d.id) await api.put(`${base.value}/${d.id}`, body)
    else await api.post(base.value, body)
    editor.value = false
    emit('notify', t('sm_saved'))
    await load()
  } catch (e: any) {
    const data = e?.response?.data
    if (data?.field) errors.value = { [data.field]: data.message }
    else saveError.value = data?.message || t('sm_save_failed')
  } finally {
    saving.value = false
  }
}

// ---- detail ----
const detailOpen = ref(false)
const detail = ref<{ mission: SalesMission, events: MissionEvent[], questions?: MissionQuestion[] } | null>(null)
async function openDetail(id: string) {
  const { data } = await api.get(`${base.value}/${id}`)
  detail.value = data
  detailOpen.value = true
}
async function setStatus(status: string) {
  if (!detail.value) return
  try {
    await api.post(`${base.value}/${detail.value.mission.id}/status`, { status })
    emit('notify', t('sm_status_changed'))
    await openDetail(detail.value.mission.id)
    await load()
  } catch (e: any) {
    emit('notify', e?.response?.data?.message || t('sm_save_failed'), 'error')
  }
}

defineExpose({ load, missions, openEditor, save, draft, errors, facts, priceWarnings, loadFacts, lotCheck, openDetail })
</script>

<style scoped>
.tabular {
  font-variant-numeric: tabular-nums;
}
.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 12px;
}
.cursor-pointer {
  cursor: pointer;
}
.bot-brief {
  white-space: pre-wrap;
  font-family: inherit;
  font-size: 0.85rem;
  background: rgba(var(--v-theme-on-surface), 0.04);
  border-radius: 8px;
  padding: 12px;
}
</style>
