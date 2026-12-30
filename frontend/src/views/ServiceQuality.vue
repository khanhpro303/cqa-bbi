<template>
  <div class="service-quality-page sq-soft">
    <ModuleHero scene="service-quality" :title="t('sq_title')" :description="t('sq_subtitle')">
      <template #actions>
        <v-btn
          v-if="authStore.canEdit('jobs')"
          variant="tonal"
          color="primary"
          prepend-icon="mdi-creation"
          :to="`/${tenantId}/jobs/create?template=messenger-insights`"
        >
          {{ t('sq_create_analysis') }}
        </v-btn>
        <v-btn
          v-if="canEditPolicy"
          variant="outlined"
          prepend-icon="mdi-tune"
          @click="openPolicyDialog"
        >
          {{ t('sq_response_threshold') }}
        </v-btn>
        <v-btn
          ref="classifyTriggerRef"
          variant="outlined"
          prepend-icon="mdi-tag-outline"
          class="sq-classify-btn"
          :disabled="!labelSource"
          :aria-expanded="classifyDrawerOpen"
          aria-controls="classification-drawer"
          :aria-label="labelSourceName ? `${t('sq_classification_btn')} (${t('sq_classification_badge_aria', { source: labelSourceName })})` : t('sq_classification_btn')"
          @click="openClassifyDrawer"
        >
          <span>{{ t('sq_classification_btn') }}</span>
          <v-chip
            v-if="labelSourceName"
            size="x-small"
            variant="tonal"
            :color="labelSource === 'pancake' ? 'primary' : 'info'"
            class="ml-2 sq-source-badge"
            aria-hidden="true"
          >
            {{ labelSourceName }}
          </v-chip>
        </v-btn>
        <v-btn color="primary" prepend-icon="mdi-refresh" :loading="loading" @click="loadReport(true, reportScope)">
          {{ t('sq_refresh') }}
        </v-btn>
      </template>
    </ModuleHero>

    <!-- What is measured (filters), then the numbers: the filters rule everything down to the conversations. -->
    <v-card id="quality-overview" class="cqa-floating sq-card sq-part" role="region" :aria-label="t('sq_nav_overview')" tabindex="-1">
      <v-progress-linear v-if="loading && report" class="sq-busy" indeterminate color="primary" height="2" />
      <div class="sq-filters">
        <ChannelSelect
          v-model="channelId"
          :items="channelOptions"
          item-title="title"
          item-value="value"
          :label="t('sq_page')"
          density="compact"
          variant="outlined"
          hide-details
          class="sq-channel-select"
        />
        <v-text-field v-model="dateFrom" :label="t('sq_date_from')" type="date" density="compact" variant="outlined" hide-details class="sq-date-input" :disabled="allTime" />
        <v-text-field v-model="dateTo" :label="t('sq_date_to')" type="date" density="compact" variant="outlined" hide-details class="sq-date-input" :disabled="allTime" />
        <v-switch v-model="allTime" :label="t('sq_all_time')" color="primary" density="compact" hide-details class="sq-all-time-switch" />
        <v-btn variant="tonal" color="primary" prepend-icon="mdi-filter" class="sq-apply-btn" :disabled="!dateRangeValid" @click="loadReport(true)">
          {{ t('sq_apply') }}
        </v-btn>
        <span v-if="!dateRangeValid" class="text-caption text-error">{{ t('sq_invalid_range') }}</span>
        <div class="sq-filters__meta">
          <span v-if="loading && loadedBatchCount" class="cqa-state is-info" role="status">{{ t('sq_loading_batches', { count: loadedBatchCount }) }}</span>
          <span v-if="report">
            {{ t(autoRefreshEnabled ? 'sq_updated' : 'sq_updated_manual', { date: formatDateTime(report.generated_at), timezone: report.policy.timezone }) }}
          </span>
          <div class="sq-notices">
            <v-menu location="bottom end" :offset="8" :close-on-content-click="false">
              <template #activator="{ props }">
                <v-btn v-bind="props" icon="mdi-information-outline" color="info" variant="text" size="small" :aria-label="t('sq_data_scope')" />
              </template>
              <v-card class="sq-notice sq-soft" elevation="8">
                <v-alert
                  id="dashboard-scope-notice"
                  type="info"
                  variant="tonal"
                  density="compact"
                >
                  <div class="font-weight-medium">{{ t('sq_data_scope') }}</div>
                  <div class="text-body-2 mt-1">{{ t('sq_scope_description') }}</div>
                </v-alert>
              </v-card>
            </v-menu>
            <v-menu v-if="report && (report.summary.waiting || report.summary.overdue)" location="bottom end" :offset="8">
              <template #activator="{ props }">
                <v-btn v-bind="props" icon variant="text" size="small" :aria-label="t('sq_queue_current')">
                  <v-badge dot :color="report.summary.overdue ? 'error' : 'warning'">
                    <v-icon
                      :color="report.summary.overdue ? 'error' : 'warning'"
                      icon="mdi-message-alert-outline"
                      size="22"
                    />
                  </v-badge>
                </v-btn>
              </template>
              <v-card class="sq-notice sq-soft" elevation="8">
                <v-alert
                  id="dashboard-queue-notice"
                  :type="report.summary.overdue ? 'error' : 'warning'"
                  variant="tonal"
                  density="compact"
                >
                  <div class="d-flex align-center justify-space-between flex-wrap ga-2">
                    <div>
                      <strong>{{ t('sq_overdue_count', { count: report.summary.overdue }) }}</strong>
                      <span class="mx-1">·</span>
                      {{ t('sq_waiting_count', { count: report.summary.waiting }) }}
                      <div class="text-caption mt-1">{{ t('sq_queue_current') }}</div>
                    </div>
                    <v-btn size="small" variant="outlined" aria-controls="conversation-queue" @click="viewQueue">
                      {{ t('sq_view_queue') }}
                    </v-btn>
                  </div>
                </v-alert>
              </v-card>
            </v-menu>
          </div>
        </div>
      </div>
      <QualityFigures v-if="report" class="sq-figures" :items="figures" lead />
      <QualityFigures v-else-if="loading" class="sq-figures" :skeleton="8" lead />
      <p v-if="report?.invalid_timestamps" class="sq-overview__note cqa-state is-warning" role="status">
        <v-icon size="18" aria-hidden="true">mdi-alert-outline</v-icon>
        <span>{{ t('sq_invalid_timestamps', { count: report.invalid_timestamps }) }}</span>
      </p>
    </v-card>

    <v-alert v-if="errorMessage" type="error" variant="tonal" closable @click:close="errorMessage = ''">
      <div>{{ errorMessage }}</div>
      <v-btn class="mt-2" size="small" variant="outlined" @click="loadReport(true, reportScope)">{{ t('sq_retry') }}</v-btn>
    </v-alert>

    <template v-if="loading && !report">
      <div class="sq-pair" aria-hidden="true">
        <v-card v-for="n in 2" :key="n" class="cqa-floating sq-card sq-wait"><v-skeleton-loader type="heading, list-item-avatar-two-line@3" /></v-card>
      </div>
      <v-card class="cqa-floating sq-card sq-wait"><v-skeleton-loader type="table" /></v-card>
    </template>

    <template v-else-if="report">
      <QualityNav :sections="sections" />

      <section id="quality-charts" class="sq-part sq-pair sq-rise" tabindex="-1" :aria-label="t('sq_nav_charts')">
        <v-card class="cqa-floating sq-card sq-card--even sq-sources">
          <div class="sq-head">
            <div class="sq-head__name">
              <span class="sq-icon" aria-hidden="true"><v-icon size="20">mdi-cloud-sync</v-icon></span>
              <div class="sq-head__words">
                <h2>{{ t('sq_data_source') }}</h2>
                <p>{{ t('sq_scanned', { count: report.conversations_scanned }) }}</p>
              </div>
            </div>
          </div>
          <ul v-if="report.pages.length" class="sq-sources__list" role="list">
            <li v-for="page in report.pages" :key="page.id" class="sq-source" :style="{ '--tone': toneOf(syncColor(page)) }">
              <span class="sq-source__icon" aria-hidden="true"><v-icon size="20" :icon="page.is_active ? 'mdi-facebook' : 'mdi-link-off'" /></span>
              <div class="sq-source__words">
                <strong>{{ page.name }}</strong>
                <span>{{ page.last_sync_at ? formatDateTime(page.last_sync_at) : t('sq_not_synced') }}</span>
              </div>
              <TonePill :color="syncColor(page)" :live="page.last_sync_status === 'syncing'">{{ syncLabel(page.last_sync_status) }}</TonePill>
            </li>
          </ul>
          <div v-else class="cqa-empty">
            <v-icon size="42" aria-hidden="true">mdi-facebook</v-icon>
            <span>{{ t('sq_no_pages') }}</span>
            <v-btn v-if="authStore.canView('channels')" color="primary" variant="tonal" :to="`/${tenantId}/channels`">{{ t('sq_connect_page') }}</v-btn>
          </div>
        </v-card>
        <ServiceQualityCharts :rows="report.rows" :from="report.from" :to="report.to" :tenant-id="tenantId" :report-version="report.generated_at" :product-grouping-enabled="report.product_grouping_enabled" :product-grouping-version="report.product_grouping_version" :scope="reportScope" :lead-quality="insightAggregates.leadQuality" :allow-report-refresh="autoRefreshEnabled && !scopeChanged && !loading" @refresh-report="refreshReportForChart" />
      </section>

      <section id="quality-content" class="sq-part sq-rise" style="--rise: 1" tabindex="-1" aria-labelledby="quality-content-title">
        <v-card class="cqa-floating sq-card sq-card--even">
          <div class="sq-head">
            <div class="sq-head__name">
              <span class="sq-icon" aria-hidden="true"><v-icon size="20">mdi-chart-box-outline</v-icon></span>
              <div class="sq-head__words">
                <h2 id="quality-content-title">{{ t('sq_content') }}</h2>
                <p>{{ t('sq_aggregate_scope', { eligible: insightAggregates.eligibleConversations, stale: insightAggregates.excludedStale, outside: insightAggregates.excludedOutsideWindow }) }}</p>
              </div>
            </div>
            <div v-if="authStore.canEdit('jobs')" class="sq-head__tools">
              <v-btn size="small" variant="text" color="primary" :to="`/${tenantId}/jobs/create?template=messenger-insights`">
                {{ t('sq_configure_ai') }}
              </v-btn>
            </div>
          </div>
          <InsightWordcloudPanel :groups="insightGroups" :conversations="report.rows" :tenant-id="tenantId" :can-view-messages="canViewMessages" />
        </v-card>
      </section>

      <section
        id="conversation-queue"
        ref="conversationQueue"
        class="conversation-queue sq-part sq-rise"
        style="--rise: 2"
        data-guide="quality-queue"
        tabindex="-1"
        aria-labelledby="conversation-queue-title"
      >
        <v-card class="cqa-floating sq-card">
          <div class="sq-head">
            <div class="sq-head__name">
              <span class="sq-icon" aria-hidden="true"><v-icon size="20">mdi-message-alert-outline</v-icon></span>
              <div class="sq-head__words">
                <h2 id="conversation-queue-title" class="queue-title text-subtitle-1">{{ queueTitle }}</h2>
                <p role="status">
                  {{ t('sq_matching', { count: filteredRows.length }) }}<span v-if="statusFilter === 'overdue' || statusFilter === 'waiting'">{{ t('sq_queue_date_note') }}</span>
                </p>
              </div>
            </div>
            <div class="sq-head__tools">
              <v-select
                v-model="statusFilter"
                :items="statusOptions"
                item-title="title"
                item-value="value"
                :label="t('sq_status')"
                density="compact"
                variant="outlined"
                hide-details
              />
              <v-btn
                v-if="authStore.canEdit('jobs') && staleInsightCount"
                size="small"
                color="warning"
                variant="tonal"
                icon="mdi-creation"
                :aria-label="t('sq_reanalyse_now', { count: staleInsightCount })"
                :title="t('sq_reanalyse_now', { count: staleInsightCount })"
                :loading="reanalysingStale"
                :disabled="loading"
                @click="reanalyseStaleInsights"
              />
              <v-text-field
                v-model="search"
                :label="t('sq_search_customer')"
                prepend-inner-icon="mdi-magnify"
                density="compact"
                variant="outlined"
                hide-details
                clearable
              />
            </div>
          </div>
          <v-data-table
            class="conversation-table sq-table sq-table--pinned"
            v-model:page="conversationPage"
            :headers="headers"
            :items="filteredRows"
            item-value="conversation_id"
            :items-per-page="20"
            :items-per-page-options="[20, 50, 100]"
            :no-data-text="t('sq_no_conversations')"
            hover
          >
            <template #no-data>
              <div class="cqa-empty"><v-icon size="36" aria-hidden="true">mdi-message-text-outline</v-icon><span>{{ t('sq_no_conversations') }}</span></div>
            </template>
            <template #item.customer_name="{ item }">
              <div class="py-2 conversation-customer-cell">
                <div class="font-weight-medium conversation-customer-text" :title="item.customer_name || undefined">{{ item.customer_name || t('sq_customer_fallback') }}</div>
                <div class="text-caption text-medium-emphasis conversation-customer-text">
                  <ChannelLabel :channel-id="item.channel_id" channel-type="facebook" :name="item.channel_name" size="16" />
                </div>
              </div>
            </template>
            <template #item.status="{ item }">
              <TonePill :color="statusColor(item.status)">{{ statusLabel(item.status) }}</TonePill>
            </template>
            <template #item.waiting="{ item }">
              <span v-if="item.waiting" class="text-no-wrap" :class="item.status === 'overdue' ? 'cqa-state is-error font-weight-bold' : ''">{{ formatDuration(item.waiting.seconds) }}</span>
              <span v-else>—</span>
            </template>
            <template #item.last_message_at="{ item }">
              <span class="text-no-wrap">{{ item.last_message_at ? formatDateTime(item.last_message_at) : '—' }}</span>
            </template>
            <template #item.insight="{ item }">
              <div class="d-flex align-center ga-1 conversation-insight-cell">
                <TonePill v-if="item.insight" :color="item.insight_stale ? 'warning' : 'success'">
                  {{ item.insight_stale ? t('sq_reanalyse') : t('sq_analysed') }}
                </TonePill>
                <span v-else class="text-medium-emphasis text-no-wrap">{{ t('sq_none') }}</span>
                <TonePill v-if="item.insight?.lead_quality?.level === 'converted'" color="primary" solid>
                  {{ t('sq_lead_converted') }}
                </TonePill>
                <TonePill
                  v-else-if="item.insight?.order_outcomes?.some(order => order.status === 'confirmed')"
                  color="teal"
                  icon="mdi-cart-check"
                >
                  {{ t('sq_order_confirmed') }}
                </TonePill>
              </div>
            </template>
            <template #item.quality_analysis="{ item }">
              <div class="quality-analysis-status-cell">
                <TonePill v-if="item.quality_analysis_stale" color="warning">
                  {{ t('sq_quality_reanalyse') }}
                </TonePill>
                <TonePill v-else-if="item.quality_analysis" :color="qualityVerdictColor(item.quality_analysis.verdict)">
                  {{ t('sq_quality_analysed') }}<template v-if="item.quality_analysis.score != null"> · {{ item.quality_analysis.score }}/100</template>
                </TonePill>
                <span v-else class="text-medium-emphasis">{{ t('sq_quality_not_analysed') }}</span>
              </div>
            </template>
            <template #item.actions="{ item }">
              <div class="d-flex flex-nowrap ga-1 justify-end conversation-actions-cell">
                <v-btn icon="mdi-eye-outline" variant="text" size="small" :title="t('sq_view_detail')" @click="openDetail(item)" />
                <v-btn
                  v-if="canViewMessages"
                  icon="mdi-open-in-new"
                  variant="text"
                  size="small"
                  color="primary"
                  :title="t('sq_open_messages')"
                  :to="messageLink(item)"
                />
                <v-btn
                  v-if="item.waiting && canResolve"
                  icon="mdi-check-circle-outline"
                  variant="text"
                  size="small"
                  color="success"
                  :title="t('sq_mark_resolved')"
                  @click="openResolve(item)"
                />
              </div>
            </template>
          </v-data-table>
        </v-card>
      </section>
    </template>

    <!-- Labels put on by hand do not follow the filters above, so they come after everything that does. -->
    <MetaLabelsPanel
      id="quality-labels"
      v-model:drawer-open="classifyDrawerOpen"
      :return-focus-el="classifyTriggerEl"
      class="sq-part"
      tabindex="-1"
      :aria-label="t('sq_nav_labels')"
      @source-change="labelSource = $event"
      @attention="labelsNeedLook = $event"
    />

    <v-dialog v-model="detailDialog" max-width="760" scrollable>
      <v-card v-if="selectedRow" class="cqa-dialog sq-soft">
        <v-card-title class="flex-nowrap">
          <v-icon aria-hidden="true">mdi-message-text-outline</v-icon>
          <span class="sq-detail__title">
            {{ t('sq_detail_title', { customer: selectedRow.customer_name || t('sq_customer_fallback') }) }}
          </span>
          <v-btn icon="mdi-close" variant="text" size="small" class="flex-shrink-0" :aria-label="t('pg_close')" @click="detailDialog = false" />
        </v-card-title>
        <v-card-text>
          <p class="sq-detail__history">{{ t('sq_history', { date: selectedRow.history_from ? formatDateTime(selectedRow.history_from) : t('sq_unknown') }) }}</p>
          <v-alert v-if="selectedRow.insight_stale" type="warning" variant="tonal" density="compact" class="mb-4">
            {{ t('sq_stale_warning') }}
          </v-alert>
          <template v-if="selectedRow.insight">
            <section class="sq-block">
              <h3>{{ t('sq_summary') }}</h3>
              <p v-ascii-reveal="selectedRow.insight.summary">{{ selectedRow.insight.summary || t('sq_no_summary') }}</p>
            </section>
            <section class="sq-block">
              <h3>{{ t('sq_intents') }}</h3>
              <div class="d-flex flex-wrap ga-2">
                <TonePill v-for="intent in selectedRowIntents" :key="intent.key" color="primary">{{ intent.label }}</TonePill>
                <span v-if="!selectedRowIntents.length" class="sq-block__none">{{ t('sq_unidentified') }}</span>
              </div>
            </section>
            <section class="sq-block">
              <h3>{{ t('sq_products') }}</h3>
              <ul v-if="selectedRow.insight.products?.length" class="sq-facts" role="list">
                <li v-for="(product, index) in selectedRow.insight.products" :key="`${product.name}-${index}`">
                  <v-icon size="18" aria-hidden="true">mdi-package-variant</v-icon>
                  <div>
                    <strong>{{ product.name }} <span v-if="product.sku" class="cqa-pill is-quiet">SKU {{ product.sku }}</span></strong>
                    <span>{{ product.evidence || t('sq_no_evidence') }}</span>
                  </div>
                </li>
              </ul>
              <div v-else class="sq-block__none">{{ t('sq_no_products') }}</div>
            </section>
            <section class="sq-block">
              <h3>{{ t('sq_feedback') }}</h3>
              <ul v-if="selectedRow.insight.feedback?.length" class="sq-facts" role="list">
                <li v-for="(feedback, index) in selectedRow.insight.feedback" :key="`${feedback.category}-${index}`">
                  <v-icon size="18" aria-hidden="true">mdi-comment-quote-outline</v-icon>
                  <div>
                    <strong>{{ feedback.category }} · {{ sentimentLabel(feedback.sentiment) }}</strong>
                    <span>{{ feedback.evidence || t('sq_no_evidence') }}</span>
                  </div>
                </li>
              </ul>
              <div v-else class="sq-block__none">{{ t('sq_no_feedback') }}</div>
            </section>
            <section class="sq-block">
              <h3>{{ t('sq_orders') }}</h3>
              <div v-if="!selectedRow.insight.order_outcomes?.length" class="sq-block__none">{{ t('sq_no_orders') }}</div>
              <div v-for="(order, index) in selectedRow.insight.order_outcomes || []" :key="order.order_id || index" class="sq-order">
                <div class="d-flex align-center flex-wrap ga-2 mb-2">
                  <TonePill :color="order.status === 'confirmed' ? 'teal' : 'grey'">{{ t(`sq_order_${order.status}`) }}</TonePill>
                  <TonePill v-if="isGeneratedOrderRef(order.order_ref)" color="grey">{{ t('sq_order_auto') }}</TonePill>
                  <span v-else-if="order.order_ref" class="text-body-2">{{ t('sq_order_ref') }}: {{ order.order_ref }}</span>
                  <span v-if="order.confidence != null" class="text-caption text-medium-emphasis">{{ t('sq_order_confidence') }}: {{ Math.round(order.confidence * 100) }}%</span>
                </div>
                <div class="text-body-2 mb-2"><strong>{{ t('sq_order_total') }}:</strong> {{ formatOrderTotal(order) }}</div>
                <div class="text-body-2 order-evidence">
                  <strong>{{ t('sq_order_confirmation_evidence') }}:</strong>
                  <blockquote v-if="getOrderConfirmationEvidence(order)" class="sq-quote">
                    {{ getOrderConfirmationEvidence(order) }}
                  </blockquote>
                  <span v-else class="text-medium-emphasis"> {{ t('sq_order_evidence_unavailable') }}</span>
                </div>
                <div v-if="getOrderAmountEvidence(order)" class="text-body-2 mt-2 order-evidence">
                  <strong>{{ t('sq_order_amount_evidence') }}:</strong>
                  <blockquote class="sq-quote">
                    {{ getOrderAmountEvidence(order) }}
                  </blockquote>
                </div>
              </div>
            </section>
            <section class="sq-block">
              <h3>{{ t('sq_lead_quality') }}</h3>
              <v-alert v-if="selectedRow.insight.lead_quality" :type="leadAlertType(selectedRow.insight.lead_quality.level)" variant="tonal" density="compact">
                <div class="d-flex align-center ga-1">
                  <v-icon v-if="selectedRow.insight.lead_quality.level === 'converted'" size="small" color="primary">mdi-check-decagram</v-icon>
                  <strong>{{ leadLabel(selectedRow.insight.lead_quality.level) }}</strong>
                </div>
                <div v-ascii-reveal="selectedRow.insight.lead_quality.reason || selectedRow.insight.lead_quality.evidence">{{ selectedRow.insight.lead_quality.reason || selectedRow.insight.lead_quality.evidence || t('sq_no_reason') }}</div>
                <div v-if="selectedRow.insight.lead_quality.reason && selectedRow.insight.lead_quality.evidence" class="text-caption mt-1">{{ selectedRow.insight.lead_quality.evidence }}</div>
              </v-alert>
            </section>
          </template>
          <v-alert v-else type="info" variant="tonal" density="compact">
            {{ t('sq_no_analysis') }}
          </v-alert>

          <section class="sq-block">
            <h3>{{ t('sq_quality_analysis_detail') }}</h3>
            <v-alert v-if="selectedRow.quality_analysis_stale" type="warning" variant="tonal" density="compact" class="mb-2">
              {{ t('sq_quality_stale_warning') }}
            </v-alert>
            <v-expansion-panels v-if="selectedRow.quality_analysis" variant="accordion" class="cqa-panel quality-analysis-panels">
              <v-expansion-panel elevation="0">
                <v-expansion-panel-title>
                  <div class="d-flex align-center flex-wrap ga-2 quality-analysis-panel-title">
                    <v-icon size="small" :color="qualityVerdictColor(selectedRow.quality_analysis.verdict)">mdi-clipboard-check-outline</v-icon>
                    <strong>{{ qualityVerdictLabel(selectedRow.quality_analysis.verdict) }}</strong>
                    <TonePill v-if="selectedRow.quality_analysis.score != null" :color="qualityScoreColor(selectedRow.quality_analysis.score)">
                      {{ selectedRow.quality_analysis.score }}/100
                    </TonePill>
                    <span class="text-caption text-medium-emphasis">{{ t('sq_quality_issue_count', { count: selectedRow.quality_analysis.violations.length }) }}</span>
                  </div>
                </v-expansion-panel-title>
                <v-expansion-panel-text>
                  <div class="text-caption text-medium-emphasis mb-2">
                    {{ selectedRow.quality_analysis.job_name }} · {{ formatDateTime(selectedRow.quality_analysis.evaluated_at) }}
                  </div>
                  <v-alert
                    v-if="selectedRow.quality_analysis.review"
                    v-ascii-reveal="selectedRow.quality_analysis.review"
                    :type="selectedRow.quality_analysis.verdict === 'PASS' ? 'success' : 'warning'"
                    variant="tonal"
                    density="compact"
                    class="mb-3"
                  >
                    {{ selectedRow.quality_analysis.review }}
                  </v-alert>
                  <div v-for="(violation, index) in selectedRow.quality_analysis.violations" :key="`${violation.rule_name}-${index}`" class="quality-analysis-detail-item">
                    <div class="d-flex align-center flex-wrap ga-2 mb-2">
                      <TonePill :color="qualityViolationColor(violation.severity)">
                        {{ qualitySeverityLabel(violation.severity) }}
                      </TonePill>
                      <strong class="text-body-2">{{ violation.rule_name }}</strong>
                    </div>
                    <EvidenceTranscript
                      v-if="violation.evidence"
                      class="quality-analysis-evidence"
                      :evidence="violation.evidence"
                      :tone="qualityViolationColor(violation.severity)"
                      v-bind="evidenceChannel(selectedRow.channel_id, { channelType: 'facebook', channelName: selectedRow.channel_name })"
                      :customer-name="selectedRow.customer_name"
                      :customer-photo="customerPhotoOf(selectedRow.conversation_id)"
                    />
                    <p v-if="violation.explanation" v-ascii-reveal="violation.explanation" class="text-body-2 text-medium-emphasis mb-1">{{ violation.explanation }}</p>
                    <p v-if="violation.suggestion" v-ascii-reveal="violation.suggestion" class="text-body-2 cqa-state is-success mb-0">
                      <v-icon size="small" class="mr-1">mdi-lightbulb</v-icon>{{ violation.suggestion }}
                    </p>
                    <v-alert v-if="violation.detail_error" type="warning" variant="tonal" density="compact" class="mt-2">
                      {{ t('sq_quality_detail_error') }}
                    </v-alert>
                  </div>
                  <div v-if="!selectedRow.quality_analysis.violations.length" class="text-body-2 text-medium-emphasis">
                    {{ selectedRow.quality_analysis.verdict === 'PASS' ? t('sq_quality_no_issues') : t('sq_quality_no_issue_details') }}
                  </div>
                  <v-alert v-if="selectedRow.quality_analysis.detail_error" type="warning" variant="tonal" density="compact" class="mt-2">
                    {{ t('sq_quality_detail_error') }}
                  </v-alert>
                </v-expansion-panel-text>
              </v-expansion-panel>
            </v-expansion-panels>
            <div v-else class="sq-block__none">
              {{ t('sq_no_quality_analysis') }}
            </div>
          </section>

          <section class="sq-block">
            <h3>{{ t('sq_turns') }}</h3>
            <v-progress-linear v-if="loadingDeferredTurns" indeterminate color="primary" class="mb-2" />
            <v-alert v-if="deferredTurnsError" type="error" variant="tonal" density="compact" class="mb-2">
              {{ deferredTurnsError }}
              <v-btn size="small" variant="text" @click="loadDeferredTurns(selectedRow)">{{ t('sq_retry') }}</v-btn>
            </v-alert>
            <v-table density="compact" class="cqa-panel">
              <thead><tr><th>{{ t('sq_started') }}</th><th>{{ t('sq_status') }}</th><th>{{ t('sq_working_time') }}</th><th>{{ t('sq_customer_messages') }}</th></tr></thead>
              <tbody>
                <tr v-for="(turn, index) in visibleTurns" :key="index">
                  <td>{{ formatDateTime(turn.started_at) }}</td>
                  <td>{{ statusLabel(turn.status) }}</td>
                  <td>{{ formatDuration(turn.seconds) }}</td>
                  <td>{{ turn.customer_messages }}</td>
                </tr>
                <tr v-if="!selectedRow.turns.length && !selectedRow.turns_deferred"><td colspan="4" class="text-medium-emphasis text-center py-4">{{ t('sq_no_turns') }}</td></tr>
              </tbody>
            </v-table>
            <v-pagination v-if="selectedRow.turns.length > turnsPerPage" v-model="turnPage" :length="Math.ceil(selectedRow.turns.length / turnsPerPage)" density="compact" />
          </section>
        </v-card-text>
        <v-card-actions>
          <span v-if="selectedRow.resolution_note" class="text-caption text-medium-emphasis px-2">{{ t('sq_resolution_note', { note: selectedRow.resolution_note }) }}</span>
          <v-spacer />
          <BotWaiting v-if="reanalysingRow" class="mr-2" />
          <v-btn
            v-if="authStore.canEdit('jobs')"
            variant="tonal"
            color="primary"
            prepend-icon="mdi-refresh"
            :loading="reanalysingRow"
            :disabled="loading"
            class="mr-2"
            @click="reanalyseCurrentRow"
          >
            {{ t('sq_reanalyse_action') }}
          </v-btn>
          <v-btn v-if="canViewMessages" color="primary" variant="flat" :to="messageLink(selectedRow)">{{ t('sq_open_conversation') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="resolveDialog" max-width="520">
      <v-card class="cqa-dialog sq-soft">
        <v-card-title><v-icon color="success" aria-hidden="true">mdi-check-circle-outline</v-icon>{{ t('sq_mark_resolved') }}</v-card-title>
        <v-card-text>
          <p class="text-body-2 mb-3">
            {{ t('sq_resolve_description') }}
          </p>
          <v-textarea
            v-model="resolveNote"
            :label="t('sq_resolve_reason')"
            :placeholder="t('sq_resolve_placeholder')"
            rows="3"
            maxlength="500"
            counter
            autofocus
          />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="resolveDialog = false">{{ t('sq_cancel') }}</v-btn>
          <v-btn color="success" variant="flat" :loading="resolving" :disabled="!resolveNote.trim()" @click="resolveConversation">{{ t('sq_confirm_resolved') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="policyDialog" max-width="560">
      <v-card class="cqa-dialog sq-soft">
        <v-card-title><v-icon aria-hidden="true">mdi-tune</v-icon>{{ t('sq_policy_title') }}</v-card-title>
        <v-card-text>
          <v-alert type="info" variant="tonal" density="compact" class="mb-4">{{ t('sq_policy_description') }}</v-alert>
          <v-switch v-model="policyForm.all_day" :label="t('sq_all_day')" color="primary" />
          <v-row v-if="!policyForm.all_day">
            <v-col cols="6"><v-text-field v-model="policyForm.work_start" :label="t('sq_work_start')" type="time" /></v-col>
            <v-col cols="6"><v-text-field v-model="policyForm.work_end" :label="t('sq_work_end')" type="time" /></v-col>
          </v-row>
          <v-text-field v-model.number="policyForm.target_minutes" :label="t('sq_target_minutes')" type="number" min="1" max="1440" />
          <v-text-field v-model.number="policyForm.overdue_minutes" :label="t('sq_overdue_minutes')" type="number" min="1" max="1440" />
          <v-text-field v-model="policyForm.timezone" :label="t('sq_timezone')" :hint="t('sq_timezone_hint')" persistent-hint />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="policyDialog = false">{{ t('sq_cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="savingPolicy" :disabled="!policyValid" @click="savePolicy">{{ t('sq_save_policy') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar" :color="snackColor" timeout="3500">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import BotWaiting from '../components/BotWaiting.vue'
import MetaLabelsPanel from '../components/MetaLabelsPanel.vue'
import ServiceQualityCharts from '../components/ServiceQualityCharts.vue'
import InsightWordcloudPanel from '../components/InsightWordcloudPanel.vue'
import EvidenceTranscript from '../components/EvidenceTranscript.vue'
import ChannelLabel from '../components/channels/ChannelLabel.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import { useEvidenceChannels } from '../composables/useEvidenceChannels'
import { useConversationPhotos } from '../components/messages/useConversationPhotos'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import {
  aggregateInsights,
  messengerIntentEntries,
  type ConversationInsight,
  type OrderOutcome,
  type ServiceQualityStatus,
} from '../utils/service-quality'
import type { LabelSource } from '../utils/meta-labels'
import ModuleHero from '../components/module-hero/ModuleHero.vue'
import QualityFigures, { type QualityFigure } from '../components/service-quality/QualityFigures.vue'
import QualityNav from '../components/service-quality/QualityNav.vue'
import TonePill from '../components/service-quality/TonePill.vue'
import { toneOf } from '../components/service-quality/tones'
import '../components/service-quality/quality.css'
import { vAsciiReveal } from '../utils/asciiReveal'

interface Policy {
  timezone: string
  work_start: string
  work_end: string
  all_day: boolean
  target_minutes: number
  overdue_minutes: number
}

interface Page {
  id: string
  name: string
  last_sync_at: string | null
  last_sync_status: string
  is_active: boolean
}

interface Turn {
  started_at: string
  replied_at?: string
  last_customer_id: string
  last_customer_at: string
  seconds: number
  customer_messages: number
  first: boolean
  status: ServiceQualityStatus
}

interface Row {
  conversation_id: string
  customer_name: string
  channel_id: string
  channel_name: string
  last_message_at: string | null
  status: ServiceQualityStatus
  waiting?: Turn
  turns: Turn[]
  turns_deferred?: boolean
  insight?: ConversationInsight
  insight_at?: string
  insight_job_id?: string
  insight_stale: boolean
  quality_analysis?: QualityAnalysis
  quality_analysis_stale: boolean
  resolution_note?: string
  history_from?: string
}

interface QualityAnalysis {
  job_run_id: string
  job_name: string
  evaluated_at: string
  verdict: 'PASS' | 'FAIL' | 'SKIP' | string
  score?: number
  review?: string
  violations: QualityViolation[]
  detail_error?: boolean
}

interface QualityViolation {
  severity: string
  rule_name: string
  evidence?: string
  explanation?: string
  suggestion?: string
  detail_error?: boolean
}

interface Report {
  product_grouping_enabled: boolean
  product_grouping_version: string
  policy: Policy
  generated_at: string
  from: string
  to: string
  pages: Page[]
  summary: {
    answered: number
    on_time: number
    on_time_percent: number | null
    median_seconds: number | null
    p90_seconds: number | null
    first_median_seconds: number | null
    waiting: number
    overdue: number
    resolved: number
  }
  rows: Row[]
  invalid_timestamps: number
  conversations_scanned: number
  messages_scanned?: number
  answer_seconds?: number[]
  first_answer_seconds?: number[]
  next_cursor?: string
}

const { t, locale } = useI18n()
const numberLocale = computed(() => locale.value === 'en' ? 'en-US' : 'vi-VN')
const route = useRoute()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const { ensureEvidenceChannels, evidenceChannel } = useEvidenceChannels(tenantId)
const loading = ref(false)
const report = shallowRef<Report | null>(null)
const reportScope = ref({ from: '', to: '', channel_id: '' })
const pageCatalog = ref<Page[]>([])
const errorMessage = ref('')
const channelId = ref('')
const statusFilter = ref('all')
const search = ref('')
const conversationQueue = ref<HTMLElement | null>(null)
const conversationPage = ref(1)
const queueTitle = computed(() => statusFilter.value === 'overdue'
  ? t('sq_queue_overdue')
  : statusFilter.value === 'waiting' ? t('sq_queue_waiting') : t('sq_conversations'))
const detailDialog = ref(false)
const selectedRow = ref<Row | null>(null)
const selectedRowIntents = computed(() => messengerIntentEntries(selectedRow.value?.insight?.intents))
const resolveDialog = ref(false)
const resolveTarget = ref<Row | null>(null)
const resolveNote = ref('')
const resolving = ref(false)
const policyDialog = ref(false)
const savingPolicy = ref(false)
const reanalysingStale = ref(false)
const classifyDrawerOpen = ref(false)
// Unknown until the panel has resolved the company's default source.
const labelSource = ref<LabelSource | null>(null)
/** The labels stand at the end of the page: their warnings are pointed at from the row of parts. */
const labelsNeedLook = ref(false)
const labelSourceName = computed(() => labelSource.value === null ? '' : labelSource.value === 'pancake' ? 'Pancake' : 'Meta')
const classifyTriggerRef = ref<{ $el?: HTMLElement } | HTMLElement | null>(null)
const classifyTriggerEl = computed<HTMLElement | null>(() => {
  const target = classifyTriggerRef.value
  if (!target) return null
  if (typeof HTMLElement !== 'undefined' && target instanceof HTMLElement) return target
  return typeof target === 'object' && '$el' in target && target.$el instanceof HTMLElement ? target.$el : null
})
function openClassifyDrawer() {
  classifyDrawerOpen.value = true
}
const policyForm = ref<Policy>({ timezone: 'Asia/Ho_Chi_Minh', work_start: '08:00', work_end: '22:00', all_day: false, target_minutes: 5, overdue_minutes: 15 })
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')
let refreshTimer: number | undefined
let activeController: AbortController | null = null
let requestSequence = 0

function localDate(offsetDays = 0) {
  const parts = new Intl.DateTimeFormat('en-CA', { timeZone: 'Asia/Ho_Chi_Minh', year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(new Date())
  const part = (name: string) => parts.find(p => p.type === name)!.value
  const date = new Date(`${part('year')}-${part('month')}-${part('day')}T12:00:00Z`)
  date.setUTCDate(date.getUTCDate() + offsetDays)
  return date.toISOString().slice(0, 10)
}

const dateFrom = ref(localDate(-6))
const dateTo = ref(localDate())
const allTime = ref(false)
const loadedBatchCount = ref(0)
const autoRefreshEnabled = ref(false)
const draftScope = computed(() => ({
  channel_id: channelId.value,
  from: allTime.value ? 'all' : dateFrom.value,
  to: allTime.value ? '' : dateTo.value,
}))
const scopeChanged = computed(() => draftScope.value.channel_id !== reportScope.value.channel_id
  || draftScope.value.from !== reportScope.value.from || draftScope.value.to !== reportScope.value.to)
function validRange({ from, to }: { from: string; to: string }) {
  return from === 'all' ? !to : Boolean(from && to && from <= to)
}
const dateRangeValid = computed(() => validRange(draftScope.value))
const canViewMessages = computed(() => authStore.canView('messages'))
/** A Page's chat has one customer, so the photo of the conversation is theirs. */
const customerPhotoOf = useConversationPhotos(() => tenantId.value, () => {
  const row = canViewMessages.value ? selectedRow.value : null
  return row?.quality_analysis?.violations?.some(violation => violation.evidence) ? [row.conversation_id] : []
})
const canResolve = computed(() => authStore.canEdit('service_quality'))
const canEditPolicy = computed(() => authStore.canEdit('settings'))
const channelOptions = computed(() => [
  { title: t('sq_all_pages'), value: '' },
  ...pageCatalog.value.map(page => ({ title: page.name, value: page.id, channel_type: 'facebook' })),
])
const statusOptions = computed(() => [
  { title: t('sq_all_statuses'), value: 'all' },
  { title: t('sq_overdue'), value: 'overdue' },
  { title: t('sq_waiting'), value: 'waiting' },
  { title: t('sq_answered'), value: 'answered' },
  { title: t('sq_resolved'), value: 'resolved' },
  { title: t('sq_no_request'), value: 'no_request' },
])
const headers = computed(() => [
  { title: t('sq_customer_page'), key: 'customer_name', sortable: true },
  { title: t('sq_status'), key: 'status', sortable: true },
  { title: t('sq_waiting'), key: 'waiting', sortable: false },
  { title: t('sq_last_message'), key: 'last_message_at', sortable: true },
  { title: t('sq_ai_content'), key: 'insight', sortable: false },
  { title: t('sq_quality_analysis'), key: 'quality_analysis', sortable: false },
  { title: '', key: 'actions', sortable: false, align: 'end' as const },
])

const filteredRows = computed(() => {
  const term = (search.value || '').trim().toLocaleLowerCase(locale.value)
  return (report.value?.rows || []).filter(row => {
    if (statusFilter.value !== 'all' && row.status !== statusFilter.value) return false
    if (!term) return true
    return `${row.customer_name} ${row.channel_name} ${row.insight?.summary || ''}`.toLocaleLowerCase(locale.value).includes(term)
  })
})

const staleInsightGroups = computed(() => {
  const groups = new Map<string, string[]>()
  for (const row of report.value?.rows || []) {
    if (!row.insight_stale || !row.insight_job_id) continue
    const ids = groups.get(row.insight_job_id) || []
    ids.push(row.conversation_id)
    groups.set(row.insight_job_id, ids)
  }
  return groups
})
const staleInsightCount = computed(() => [...staleInsightGroups.value.values()].reduce((total, ids) => total + ids.length, 0))

watch([statusFilter, search, tenantId], () => { conversationPage.value = 1 })
watch(tenantId, () => { labelSource.value = null })

async function viewQueue() {
  if (!report.value) return
  statusFilter.value = report.value.summary.overdue ? 'overdue' : 'waiting'
  search.value = ''
  conversationPage.value = 1
  await nextTick()
  conversationQueue.value?.scrollIntoView({
    behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth',
    block: 'start',
  })
  conversationQueue.value?.focus({ preventScroll: true })
}

const insightAggregates = computed(() => report.value
  ? aggregateInsights(report.value.rows, report.value.from, report.value.to)
  : aggregateInsights([], new Date(0), new Date(0)))

const insightGroups = computed(() => [
  { title: t('sq_main_intents'), icon: 'mdi-cart-outline', kind: 'intent', items: insightAggregates.value.intents },
  { title: t('sq_products'), icon: 'mdi-package-variant-closed', kind: 'product', items: insightAggregates.value.products },
  { title: t('sq_customer_feedback'), icon: 'mdi-comment-quote-outline', kind: 'feedback', items: insightAggregates.value.feedback },
  { title: t('sq_lead_quality'), icon: 'mdi-account-star-outline', kind: 'lead', items: insightAggregates.value.leadQuality },
].map(group => ({ ...group, items: group.items.map(item => ({ ...item, label: displayAggregateLabel(group.kind, item.label) })) })))

const kpis = computed(() => {
  const summary = report.value!.summary
  const policy = report.value!.policy
  return [
    { label: t('sq_answered_period'), value: summary.answered.toLocaleString(numberLocale.value), hint: t('sq_sla_denominator'), icon: 'mdi-message-check-outline', color: 'primary' },
    { label: t('sq_on_time_target', { minutes: policy.target_minutes }), value: summary.on_time_percent == null ? '—' : `${summary.on_time_percent.toLocaleString(numberLocale.value, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}%`, hint: t('sq_turn_count', { onTime: summary.on_time, answered: summary.answered }), icon: 'mdi-timer-check-outline', color: 'success' },
    { label: t('sq_median'), value: formatDuration(summary.median_seconds), hint: t('sq_period_turns'), icon: 'mdi-timer-outline', color: 'info' },
    { label: t('sq_p90'), value: formatDuration(summary.p90_seconds), hint: t('sq_p90_hint'), icon: 'mdi-chart-timeline-variant', color: 'deep-purple' },
    { label: t('sq_first_observed'), value: formatDuration(summary.first_median_seconds), hint: t('sq_synced_history'), icon: 'mdi-ray-start-arrow', color: 'indigo' },
    { label: t('sq_waiting_now'), value: summary.waiting.toLocaleString(numberLocale.value), hint: t('sq_waiting_hint'), icon: 'mdi-account-clock-outline', color: 'warning' },
    { label: t('sq_overdue_target', { minutes: policy.overdue_minutes }), value: summary.overdue.toLocaleString(numberLocale.value), hint: t('sq_current_queue'), icon: 'mdi-alert-circle-outline', color: 'error' },
    { label: t('sq_resolved_period'), value: summary.resolved.toLocaleString(numberLocale.value), hint: t('sq_not_response'), icon: 'mdi-check-decagram-outline', color: 'teal' },
  ]
})

/** The same numbers with the share answered in time first: the page opens with it. */
const figures = computed<QualityFigure[]>(() => {
  const [answered, onTime, ...rest] = kpis.value
  const percent = report.value!.summary.on_time_percent
  return [{ ...onTime!, share: percent == null ? null : percent / 100 }, answered!, ...rest]
})

const sections = computed(() => [
  { value: 'quality-overview', icon: 'mdi-speedometer', label: t('sq_nav_overview') },
  { value: 'quality-charts', icon: 'mdi-chart-donut', label: t('sq_nav_charts') },
  { value: 'quality-content', icon: 'mdi-chart-box-outline', label: t('sq_content') },
  { value: 'conversation-queue', icon: 'mdi-message-alert-outline', label: t('sq_conversations') },
  { value: 'quality-labels', icon: 'mdi-tag-outline', label: t('sq_nav_labels'), alert: labelsNeedLook.value ? t('sq_nav_labels_alert') : undefined },
])

const policyValid = computed(() => {
  const p = policyForm.value
  return Boolean(p.timezone && /^\d{2}:\d{2}$/.test(p.work_start) && /^\d{2}:\d{2}$/.test(p.work_end)
    && (p.all_day || p.work_start < p.work_end) && p.target_minutes >= 1 && p.overdue_minutes >= p.target_minutes && p.overdue_minutes <= 1440)
})

async function loadReport(force = false, requestedScope = draftScope.value) {
  if (!validRange(requestedScope)) return
  if (loading.value && !force) return
  if (force) activeController?.abort()
  const controller = new AbortController()
  activeController = controller
  const sequence = ++requestSequence
  loading.value = true
  loadedBatchCount.value = 0
  errorMessage.value = ''
  const scope = { ...requestedScope }
  const targetTenant = tenantId.value
  autoRefreshEnabled.value = false
  const appliedScopeChanged = scope.channel_id !== reportScope.value.channel_id
    || scope.from !== reportScope.value.from || scope.to !== reportScope.value.to
  reportScope.value = scope
  if (appliedScopeChanged) {
    report.value = null
    conversationPage.value = 1
  }
  try {
    const batches: Report[] = []
    const seenCursors = new Set<string>()
    let cursor = ''
    let asOf = ''
    do {
      const data = await loadReportBatch(targetTenant, scope, cursor, asOf, controller.signal)
      if (sequence !== requestSequence || controller.signal.aborted || targetTenant !== tenantId.value) return
      const first = batches[0]
      if (first && (first.generated_at !== data.generated_at || first.from !== data.from || first.to !== data.to
        || JSON.stringify(first.policy) !== JSON.stringify(data.policy))) throw new Error('Report scope changed')
      if (data.next_cursor) {
        if (seenCursors.has(data.next_cursor)) throw new Error('Repeated report cursor')
        seenCursors.add(data.next_cursor)
      }
      if ((first || data.next_cursor) && (data.answer_seconds?.length ?? 0) !== data.summary.answered) {
        throw new Error('Incomplete response samples')
      }
      batches.push(data)
      loadedBatchCount.value = batches.length
      asOf ||= data.generated_at
      cursor = data.next_cursor || ''
    } while (cursor)
    const data = mergeReportBatches(batches)
    if (!data || sequence !== requestSequence) return
    report.value = data
    pageCatalog.value = data.pages
    autoRefreshEnabled.value = batches.length === 1 && (data.messages_scanned ?? 0) < 100_000 && !isLongRange(scope.from, scope.to)
    if (channelId.value === scope.channel_id && channelId.value && !data.pages.some(page => page.id === channelId.value)) channelId.value = ''
  } catch (error: any) {
    if (error?.code === 'ERR_CANCELED' || sequence !== requestSequence) return
    report.value = null
    if (Array.isArray(error?.response?.data?.pages)) pageCatalog.value = error.response.data.pages
    errorMessage.value = error?.response?.data?.error || t('sq_load_error')
  } finally {
    if (sequence === requestSequence) {
      loading.value = false
      loadedBatchCount.value = 0
    }
  }
}

const maxBatchRetryDelayMs = 65_000

function retryDelayMs(error: any) {
  const headers = error?.response?.headers
  const value = headers?.['retry-after'] ?? headers?.get?.('retry-after')
  if (typeof value !== 'string' && typeof value !== 'number') return 1_000
  const seconds = Number(value)
  if (Number.isFinite(seconds)) return Math.min(maxBatchRetryDelayMs, Math.max(0, seconds * 1_000))
  const date = Date.parse(String(value))
  return Number.isFinite(date) ? Math.min(maxBatchRetryDelayMs, Math.max(0, date - Date.now())) : 1_000
}

function abortableDelay(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    if (signal.aborted) {
      reject(new DOMException('Aborted', 'AbortError'))
      return
    }
    const onAbort = () => {
      window.clearTimeout(timer)
      reject(new DOMException('Aborted', 'AbortError'))
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener('abort', onAbort)
      resolve()
    }, ms)
    signal.addEventListener('abort', onAbort, { once: true })
  })
}

async function loadReportBatch(targetTenant: string, scope: { from: string; to: string; channel_id: string }, cursor: string, asOf: string, signal: AbortSignal) {
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      const { data } = await api.get<Report>(`/tenants/${targetTenant}/service-quality`, {
        params: { ...scope, batch: 1, ...(cursor ? { cursor, as_of: asOf } : {}) },
        signal,
      })
      return data
    } catch (error: any) {
      const status = error?.response?.status
      if (attempt || (status !== 429 && status !== 503)) throw error
      await abortableDelay(retryDelayMs(error), signal)
    }
  }
  throw new Error('report batch retry exhausted')
}

function refreshReportForChart(manual = false) {
  if (loading.value || (!manual && (scopeChanged.value || !autoRefreshEnabled.value))) return
  void loadReport(true, reportScope.value)
}

function isLongRange(from: string, to: string) {
  if (from === 'all') return true
  const start = new Date(`${from}T00:00:00Z`).getTime()
  const end = new Date(`${to}T00:00:00Z`).getTime()
  return Number.isFinite(start) && Number.isFinite(end) && end - start >= 31 * 86_400_000
}

function nearestRank(values: number[], quantile: number): number | null {
  if (!values.length) return null
  return values[Math.ceil(quantile * values.length) - 1]!
}

function mergeReportBatches(batches: Report[]): Report | null {
  if (!batches.length) return null
  const first = batches[0]!
  const base = { ...first, next_cursor: undefined, answer_seconds: undefined, first_answer_seconds: undefined }
  if (batches.length === 1) return base
  const rows = batches.flatMap(batch => batch.rows)
  rows.sort((a, b) => {
    if (a.waiting && b.waiting) return b.waiting.seconds - a.waiting.seconds || a.conversation_id.localeCompare(b.conversation_id)
    if (a.waiting) return -1
    if (b.waiting) return 1
    return a.conversation_id.localeCompare(b.conversation_id)
  })
  const answerSeconds = batches.flatMap(batch => batch.answer_seconds || []).sort((a, b) => a - b)
  const firstAnswerSeconds = batches.flatMap(batch => batch.first_answer_seconds || []).sort((a, b) => a - b)
  const summary = batches.reduce((total, batch) => ({
    ...total,
    answered: total.answered + batch.summary.answered,
    on_time: total.on_time + batch.summary.on_time,
    waiting: total.waiting + batch.summary.waiting,
    overdue: total.overdue + batch.summary.overdue,
    resolved: total.resolved + batch.summary.resolved,
  }), { ...first.summary, answered: 0, on_time: 0, waiting: 0, overdue: 0, resolved: 0 })
  summary.on_time_percent = summary.answered ? summary.on_time * 100 / summary.answered : null
  summary.median_seconds = nearestRank(answerSeconds, 0.5)
  summary.p90_seconds = nearestRank(answerSeconds, 0.9)
  summary.first_median_seconds = nearestRank(firstAnswerSeconds, 0.5)
  return {
    ...base,
    rows,
    summary,
    invalid_timestamps: batches.reduce((total, batch) => total + batch.invalid_timestamps, 0),
    conversations_scanned: batches.reduce((total, batch) => total + batch.conversations_scanned, 0),
    messages_scanned: batches.reduce((total, batch) => total + (batch.messages_scanned ?? 0), 0),
  }
}

interface ConversationMsg {
  id: string
  sender_type: string
  sender_name: string
  content: string
  sent_at: string
}

const detailMessages = ref<Record<string, ConversationMsg>>({})
const loadingDetailMessages = ref(false)
const loadingDeferredTurns = ref(false)
const deferredTurnsError = ref('')
const turnsPerPage = 30
const turnPage = ref(1)
const visibleTurns = computed(() => selectedRow.value?.turns.slice((turnPage.value - 1) * turnsPerPage, turnPage.value * turnsPerPage))
let detailController: AbortController | undefined
watch(detailDialog, open => {
  if (!open) detailController?.abort()
})

async function loadDeferredTurns(row: Row) {
  if (!row.turns_deferred || !report.value) return
  const signal = detailController?.signal
  const targetTenant = tenantId.value
  const targetConversation = row.conversation_id
  const targetReport = report.value.generated_at
  loadingDeferredTurns.value = true
  deferredTurnsError.value = ''
  try {
    const { data } = await api.get<Report>(`/tenants/${targetTenant}/service-quality`, {
      params: { ...reportScope.value, conversation_id: targetConversation, as_of: targetReport },
      signal,
    })
    const fullRow = data.rows.find(item => item.conversation_id === targetConversation)
    if (signal?.aborted || tenantId.value !== targetTenant || selectedRow.value?.conversation_id !== targetConversation) return
    if (!fullRow || data.generated_at !== targetReport || JSON.stringify(data.policy) !== JSON.stringify(report.value?.policy)) {
      throw new Error('Missing or outdated conversation details')
    }
    selectedRow.value = { ...selectedRow.value, turns: fullRow.turns, turns_deferred: false }
  } catch {
    if (!signal?.aborted && tenantId.value === targetTenant && selectedRow.value?.conversation_id === targetConversation) {
      deferredTurnsError.value = t('sq_turns_load_error')
    }
  } finally {
    if (!signal?.aborted) loadingDeferredTurns.value = false
  }
}

function missingOrderEvidenceIDs(row: Row) {
  const ids = new Set<string>()
  for (const order of row.insight?.order_outcomes || []) {
    if (!order.confirmation_evidence?.trim() && order.confirmation_message_id) ids.add(order.confirmation_message_id)
    if (!order.amount_evidence?.trim() && order.amount_message_id) ids.add(order.amount_message_id)
    if (!order.confirmation_evidence?.trim()) {
      for (const id of order.evidence_message_ids || []) ids.add(id)
    }
  }
  return [...ids]
}

async function fetchConversationMessagesForDetail(row: Row) {
  const ids = missingOrderEvidenceIDs(row)
  if (!row.conversation_id || !tenantId.value || !ids.length) return
  const signal = detailController?.signal
  loadingDetailMessages.value = true
  try {
    const map: Record<string, ConversationMsg> = {}
    for (let start = 0; start < ids.length; start += 50) {
      const { data } = await api.get<{ messages: ConversationMsg[] }>(
        `/tenants/${tenantId.value}/conversations/${row.conversation_id}/messages`,
        { params: { message_ids: ids.slice(start, start + 50).join(',') }, signal },
      )
      if (signal?.aborted) return
      for (const msg of data.messages || []) {
        map[msg.id] = msg
      }
    }
    detailMessages.value = map
  } catch {
    // Non-blocking fallback
  } finally {
    if (!signal?.aborted) loadingDetailMessages.value = false
  }
}

function openDetail(row: Row) {
  detailController?.abort()
  detailController = new AbortController()
  turnPage.value = 1
  selectedRow.value = { ...row }
  detailMessages.value = {}
  deferredTurnsError.value = ''
  loadingDeferredTurns.value = false
  detailDialog.value = true
  if (row.turns_deferred) void loadDeferredTurns(row)
  if (canViewMessages.value) {
    void fetchConversationMessagesForDetail(row)
  }
}

function isGeneratedOrderRef(ref?: string): boolean {
  if (!ref) return false
  return ref.startsWith('cqa_')
}

function isRealOrderConfirmation(text: string): boolean {
  if (!text) return false
  const lower = text.toLowerCase()
  return /nhận đơn|lên đơn|tạo đơn|chốt đơn|đặt hàng|đơn của|mã vận đơn|tracking/i.test(lower)
}

function getOrderConfirmationEvidence(order: OrderOutcome): string {
  // If lead_quality has real order confirmation evidence, prefer it over an old deposit or missing text
  const leadEvidence = selectedRow.value?.insight?.lead_quality?.evidence
  if (leadEvidence && isRealOrderConfirmation(leadEvidence)) {
    return leadEvidence.trim()
  }

  if (order.confirmation_evidence && order.confirmation_evidence.trim()) {
    return order.confirmation_evidence.trim()
  }
  if (order.confirmation_message_id && detailMessages.value[order.confirmation_message_id]?.content) {
    return detailMessages.value[order.confirmation_message_id].content.trim()
  }
  if (order.evidence_message_ids?.length) {
    for (const id of order.evidence_message_ids) {
      if (detailMessages.value[id]?.content) {
        return detailMessages.value[id].content.trim()
      }
    }
  }
  if (leadEvidence) {
    return leadEvidence.trim()
  }
  return ''
}

function getOrderAmountEvidence(order: OrderOutcome): string {
  if (order.amount_evidence) {
    return order.amount_evidence.trim()
  }
  if (order.amount_message_id && detailMessages.value[order.amount_message_id]?.content) {
    return detailMessages.value[order.amount_message_id].content.trim()
  }
  return ''
}

function parseMoneyText(text: string): { amount: number; isDeposit: boolean } | null {
  if (!text) return null
  const clean = text.toLowerCase()

  const isDeposit = /(?:cọc|đặt cọc|chuyển cọc)/i.test(clean)

  // 1. Numbers with dot/comma thousand separators: e.g. 2.790.000đ, 2.790.000, 450,000 ₫
  const sepMatch = clean.match(/(?:tổng|đơn|hết|tiền|giá|cọc)?\s*([0-9]{1,3}(?:[.,][0-9]{3})+)\s*(?:₫|đ|vnd)?/i)
  if (sepMatch && sepMatch[1]) {
    const digits = sepMatch[1].replace(/[.,]/g, '')
    const val = parseInt(digits, 10)
    if (!isNaN(val) && val > 0) {
      return { amount: val, isDeposit }
    }
  }

  // 2. Numbers with k / nghìn / ngàn: e.g. 200k, 200 nghìn, 1500k
  const kMatch = clean.match(/([0-9]+(?:[.,][0-9]+)?)\s*(?:k|nghìn|ngàn)\b/i)
  if (kMatch && kMatch[1]) {
    const num = parseFloat(kMatch[1].replace(',', '.'))
    if (!isNaN(num) && num > 0) {
      return { amount: Math.round(num * 1000), isDeposit }
    }
  }

  // 3. Numbers with tr / triệu: e.g. 2.79tr, 2 triệu
  const trMatch = clean.match(/([0-9]+(?:[.,][0-9]+)?)\s*(?:tr|triệu)\b/i)
  if (trMatch && trMatch[1]) {
    const num = parseFloat(trMatch[1].replace(',', '.'))
    if (!isNaN(num) && num > 0) {
      return { amount: Math.round(num * 1000000), isDeposit }
    }
  }

  // 4. Standalone numbers with đ/vnd: e.g. 50000đ, 250000 vnđ
  const plainMatch = clean.match(/([0-9]{4,10})\s*(?:₫|đ|vnd)\b/i)
  if (plainMatch && plainMatch[1]) {
    const val = parseInt(plainMatch[1], 10)
    if (!isNaN(val) && val > 0) {
      return { amount: val, isDeposit }
    }
  }

  return null
}

function formatOrderTotal(order: OrderOutcome): string {
  if (order.value_vnd != null) {
    return new Intl.NumberFormat('vi-VN').format(order.value_vnd) + ' ₫'
  }

  const candidates = [
    getOrderAmountEvidence(order),
    selectedRow.value?.insight?.lead_quality?.evidence,
    getOrderConfirmationEvidence(order),
  ].filter(Boolean) as string[]

  let depositAmount: number | null = null

  for (const text of candidates) {
    const parsed = parseMoneyText(text)
    if (parsed) {
      if (!parsed.isDeposit) {
        const formatted = new Intl.NumberFormat('vi-VN').format(parsed.amount) + ' ₫'
        return `${t('sq_order_total_unknown')} ${t('sq_order_detected_amount', { amount: formatted })}`
      } else if (depositAmount == null) {
        depositAmount = parsed.amount
      }
    }
  }

  if (depositAmount != null) {
    const formatted = new Intl.NumberFormat('vi-VN').format(depositAmount) + ' ₫'
    return `${t('sq_order_total_unknown')} (${formatted} cọc)`
  }

  return t('sq_order_total_unknown')
}

function openResolve(row: Row) {
  resolveTarget.value = row
  resolveNote.value = ''
  resolveDialog.value = true
}

async function resolveConversation() {
  const target = resolveTarget.value
  if (!target?.waiting || !resolveNote.value.trim()) return
  resolving.value = true
  const targetTenant = tenantId.value
  try {
    await api.post(`/tenants/${targetTenant}/service-quality/${target.conversation_id}/resolve`, {
      through_message_id: target.waiting.last_customer_id,
      note: resolveNote.value.trim(),
    })
    if (tenantId.value !== targetTenant) return
    resolveDialog.value = false
    showSnack(t('sq_resolve_success'), 'success')
    await loadReport(true, reportScope.value)
  } catch (error: any) {
    if (tenantId.value !== targetTenant) return
    const conflict = error?.response?.status === 409
    showSnack(error?.response?.data?.error || t('sq_resolve_error'), 'error')
    if (conflict) {
      resolveDialog.value = false
      await loadReport(true, reportScope.value)
    }
  } finally {
    resolving.value = false
  }
}

async function reanalyseStaleInsights() {
  if (!staleInsightCount.value || reanalysingStale.value) return
  reanalysingStale.value = true
  const targetTenant = tenantId.value
  const groups = [...staleInsightGroups.value.entries()]
  const requestedCount = groups.reduce((total, [, ids]) => total + ids.length, 0)
  try {
    const requests = groups.map(([jobId, conversationIds]) =>
      api.post(`/tenants/${targetTenant}/jobs/${jobId}/reanalyse-stale`, { conversation_ids: conversationIds }),
    )
    await Promise.all(requests)
    if (tenantId.value !== targetTenant) return
    showSnack(t('sq_reanalyse_started', { count: requestedCount }), 'success')
  } catch (error: any) {
    if (tenantId.value !== targetTenant) return
    showSnack(error?.response?.data?.error || t('sq_reanalyse_error'), 'error')
  } finally {
    reanalysingStale.value = false
  }
}

const reanalysingRow = ref(false)

async function reanalyseCurrentRow() {
  if (!selectedRow.value || reanalysingRow.value) return
  reanalysingRow.value = true
  const targetConversationId = selectedRow.value.conversation_id
  const targetTenant = tenantId.value
  try {
    const { data } = await api.post(`/tenants/${targetTenant}/service-quality/${targetConversationId}/reanalyse`, {
      job_id: selectedRow.value.insight_job_id,
    })
    if (tenantId.value === targetTenant && selectedRow.value?.conversation_id === targetConversationId) {
      selectedRow.value.insight = data.insight
      selectedRow.value.insight_job_id = data.insight_job_id
      selectedRow.value.insight_at = data.insight_at
      selectedRow.value.insight_stale = data.insight_stale

      if (report.value) {
        report.value = {
          ...report.value,
          rows: report.value.rows.map(row => row.conversation_id === targetConversationId
            ? { ...row, insight: data.insight, insight_job_id: data.insight_job_id, insight_at: data.insight_at, insight_stale: data.insight_stale }
            : row),
        }
      }
    }
    showSnack(t('sq_reanalyse_success'), 'success')
  } catch (error: any) {
    if (tenantId.value === targetTenant) {
      showSnack(error?.response?.data?.error || t('sq_reanalyse_failed'), 'error')
    }
  } finally {
    reanalysingRow.value = false
  }
}

function openPolicyDialog() {
  if (report.value) policyForm.value = { ...report.value.policy }
  policyDialog.value = true
}

async function savePolicy() {
  if (!policyValid.value) return
  savingPolicy.value = true
  const targetTenant = tenantId.value
  try {
    await api.put(`/tenants/${targetTenant}/service-quality/policy`, policyForm.value)
    if (tenantId.value !== targetTenant) return
    policyDialog.value = false
    showSnack(t('sq_policy_success'), 'success')
    await loadReport(true, reportScope.value)
  } catch (error: any) {
    if (tenantId.value !== targetTenant) return
    showSnack(error?.response?.data?.error || t('sq_policy_error'), 'error')
  } finally {
    savingPolicy.value = false
  }
}

function messageLink(row: Row) {
  return { name: 'messages', params: { tenantId: tenantId.value }, query: { conv: row.conversation_id, channel_id: row.channel_id } }
}

function formatDuration(seconds: number | null | undefined): string {
  if (seconds == null || !Number.isFinite(seconds)) return '—'
  const total = Math.max(0, Math.round(seconds))
  const unit = (name: string, count: number) => t(`sq_${name}`, { count: count.toLocaleString(numberLocale.value) })
  if (total < 60) return unit('seconds', total)
  const minutes = Math.floor(total / 60)
  const remainingSeconds = total % 60
  if (minutes < 60) return remainingSeconds ? `${unit('minutes', minutes)} ${unit('seconds', remainingSeconds)}` : unit('minutes', minutes)
  const hours = Math.floor(minutes / 60)
  const remainingMinutes = minutes % 60
  return remainingMinutes ? `${unit('hours', hours)} ${unit('minutes', remainingMinutes)}` : unit('hours', hours)
}

function formatDateTime(value: string) {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString(numberLocale.value, { dateStyle: 'short', timeStyle: 'short', timeZone: report.value?.policy.timezone || 'Asia/Ho_Chi_Minh' })
}

function statusLabel(status: ServiceQualityStatus) {
  return ({ answered: t('sq_answered'), waiting: t('sq_waiting'), overdue: t('sq_overdue'), resolved: t('sq_resolved'), no_request: t('sq_no_request') } as Record<string, string>)[status] || status
}

function statusColor(status: ServiceQualityStatus) {
  return ({ answered: 'success', waiting: 'warning', overdue: 'error', resolved: 'teal', no_request: 'grey' } as Record<string, string>)[status] || 'grey'
}

function qualityVerdictLabel(verdict: string) {
  return ({ PASS: t('sq_quality_pass'), FAIL: t('sq_quality_fail'), SKIP: t('sq_quality_skip') } as Record<string, string>)[verdict] || verdict
}

function qualityVerdictColor(verdict: string) {
  return ({ PASS: 'success', FAIL: 'error', SKIP: 'grey' } as Record<string, string>)[verdict] || 'info'
}

function qualityScoreColor(score: number) {
  if (score >= 80) return 'success'
  if (score >= 50) return 'warning'
  return 'error'
}

function qualitySeverityLabel(severity: string) {
  return severity === 'NGHIEM_TRONG' ? t('sq_quality_critical') : t('sq_quality_improve')
}

function qualityViolationColor(severity: string) {
  return severity === 'NGHIEM_TRONG' ? 'error' : 'warning'
}

function sentimentLabel(sentiment: string) {
  return ({ positive: t('sq_positive'), neutral: t('sq_neutral'), negative: t('sq_negative'), mixed: t('sq_mixed'), unknown: t('sq_unknown_label') } as Record<string, string>)[sentiment] || sentiment
}

function leadLabel(level: string) {
  return ({ converted: t('sq_lead_converted'), high: t('sq_lead_high'), medium: t('sq_lead_medium'), low: t('sq_lead_low'), spam: t('sq_spam'), unknown: t('sq_unknown_label') } as Record<string, string>)[level] || level
}

function leadAlertType(level: string): 'success' | 'info' | 'warning' | 'error' {
  return ({ converted: 'success', high: 'success', medium: 'info', low: 'warning', spam: 'error', unknown: 'info' } as Record<string, any>)[level] || 'info'
}

function displayAggregateLabel(kind: string, label: string) {
  if (kind === 'lead') return leadLabel(label)
  if (kind === 'feedback') {
    const [category, sentiment] = label.split(' · ')
    return `${category} · ${sentimentLabel(sentiment)}`
  }
  return label
}

function syncColor(page: Page) {
  if (!page.is_active || page.last_sync_status === 'error') return 'error'
  if (!page.last_sync_at || page.last_sync_status === 'syncing') return 'warning'
  if (Date.now() - new Date(page.last_sync_at).getTime() > 30 * 60_000) return 'warning'
  return 'success'
}

function syncLabel(status: string) {
  return ({ success: t('sq_sync_success'), syncing: t('sq_syncing'), error: t('sq_sync_error'), pending: t('sq_sync_pending') } as Record<string, string>)[status] || status || t('sq_sync_unknown')
}

function showSnack(message: string, color: string) {
  snackText.value = message
  snackColor.value = color
  snackbar.value = true
}

watch(tenantId, () => {
  requestSequence++
  activeController?.abort()
  report.value = null
  pageCatalog.value = []
  detailDialog.value = false
  resolveDialog.value = false
  policyDialog.value = false
  classifyDrawerOpen.value = false
  selectedRow.value = null
  resolveTarget.value = null
  channelId.value = ''
  statusFilter.value = 'all'
  allTime.value = false
  dateFrom.value = localDate(-6)
  dateTo.value = localDate()
  detailController?.abort()
  loadReport(true)
})

onMounted(() => {
  loadReport(true)
  ensureEvidenceChannels()
  refreshTimer = window.setInterval(() => {
    if (autoRefreshEnabled.value && !scopeChanged.value && !detailDialog.value && !document.hidden) loadReport(false)
  }, 60_000)
})

onBeforeUnmount(() => {
  requestSequence++
  activeController?.abort()
  detailController?.abort()
  if (refreshTimer) window.clearInterval(refreshTimer)
})
</script>

<style scoped>
/* Parts are sized by the width of the page, not of the window: the assistant's
   panel can take a third of it (DESIGN.md). */
.service-quality-page {
  --sq-gap: 20px;
  container: quality / inline-size;
  display: flex;
  flex-direction: column;
  gap: var(--sq-gap);
  max-width: 1680px;
  margin: 0 auto;
  letter-spacing: normal;
}
.service-quality-page > :first-child { margin-bottom: 0; }
.sq-part { min-width: 0; border-radius: var(--cqa-radius); scroll-margin-top: calc(var(--v-layout-top, 0px) + 64px); outline: none; }
.sq-part:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 4px; }
.sq-pair { display: grid; grid-template-columns: minmax(0, 1fr); gap: var(--sq-gap); }

/* ---------- Filters and numbers ---------- */
.sq-filters { display: flex; flex-wrap: wrap; align-items: center; gap: 12px; padding: 18px 20px 14px; }
.sq-filters :deep(.v-field) { border-radius: 10px; font-size: .875rem; }
.sq-filters :deep(.v-switch .v-label) { font-size: .875rem; letter-spacing: normal; }
.sq-channel-select { flex: 1 1 220px; max-width: 320px; }
.sq-date-input { flex: 0 1 170px; min-width: 150px; }
.sq-all-time-switch { flex: none; margin-inline: 4px; }
.sq-apply-btn { height: 40px; letter-spacing: normal; }
.sq-filters__meta { display: flex; flex: 1 1 360px; align-items: center; justify-content: space-between; gap: 4px 10px; min-width: 0; color: var(--cqa-muted); font-size: .75rem; line-height: 1.45; }
.sq-filters__meta > span { flex: 0 1 auto; min-width: 0; }
.sq-notices { display: flex; flex: none; align-items: center; gap: 2px; margin-inline-start: auto; }
.sq-notice { width: min(560px, calc(100vw - 32px)); border-radius: var(--cqa-radius) !important; }
.sq-notice :deep(.v-alert) { white-space: normal; }
.sq-figures { border-top: 1px solid var(--cqa-line); }
.sq-overview__note { display: flex; align-items: center; gap: 8px; margin: 0; padding: 0 20px 16px; font-size: .8125rem; line-height: 1.45; }

/* ---------- Where the numbers come from ---------- */
.sq-sources.v-card { min-height: 0; }
.sq-sources__list { display: grid; align-content: start; gap: 2px; margin: 0 -8px; padding: 0; overflow-y: auto; max-height: 380px; list-style: none; }
.sq-source { display: flex; align-items: center; gap: 12px; min-width: 0; padding: 9px 8px; border-radius: 12px; transition: background-color .18s ease; }
.sq-source__icon {
  display: grid; place-items: center; flex: none; width: 36px; height: 36px; border-radius: 11px;
  background: rgba(var(--tone), .12); color: color-mix(in srgb, rgb(var(--tone)) 78%, rgb(var(--v-theme-on-surface)));
}
.sq-source__words { flex: 1; min-width: 0; line-height: 1.4; }
.sq-source__words strong { display: block; font-size: .875rem; font-weight: 600; overflow-wrap: anywhere; }
.sq-source__words span { color: var(--cqa-muted); font-size: .75rem; font-variant-numeric: tabular-nums; }
@media (hover: hover) { .sq-source:hover { background: var(--cqa-tint); } }
.sq-wait.v-card { padding: 12px; }
.sq-wait :deep(.v-skeleton-loader) { background: transparent; }

/* ---------- Conversations ---------- */
.conversation-insight-cell,
.conversation-actions-cell,
.quality-analysis-status-cell { white-space: nowrap; }
.quality-analysis-panel-title { min-width: 0; }

@media (min-width: 600px) {
  .conversation-table :deep(table > tbody > tr:not(.v-data-table-rows-no-data)) { height: 58px; }
  .conversation-customer-cell { max-width: 260px; }
  /* States and times keep to one line, so a smaller card makes them smaller, not taller. */
  @container quality (max-width: 1299px) {
    .conversation-customer-cell { max-width: 180px; }
    .conversation-table.sq-table.v-table :deep(table > tbody > tr > td) { font-size: .8125rem; }
    .conversation-table.sq-table.v-table :deep(table > :is(thead, tbody) > tr > :is(th, td):not(:first-child, :last-child)) { padding-inline: 8px; }
    .conversation-table :deep(.tone-pill) { padding: 2px 8px; font-size: .6875rem; }
    .conversation-actions-cell { gap: 0 !important; }
    .conversation-actions-cell :deep(.v-btn) { width: 36px; height: 36px; }
  }
  @container quality (max-width: 1080px) { .conversation-customer-cell { max-width: 160px; } }
  .conversation-customer-text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
}

/* ---------- One conversation in detail ---------- */
.sq-detail__title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sq-detail__history { margin: 0 0 14px; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; }
.sq-block:not(:first-child) { margin-top: 20px; }
.sq-block > h3 { margin: 0 0 8px; font-size: .875rem; font-weight: 700; line-height: 1.4; }
.sq-block > p { margin: 0; line-height: 1.6; }
.sq-block :deep(.tone-pill) { flex: 0 1 auto; white-space: normal; text-align: start; }
.sq-block__none { color: var(--cqa-muted); }
.sq-facts { display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
.sq-facts > li, .sq-order { padding: 12px 14px; border-radius: 12px; background: var(--cqa-tint); }
.sq-facts > li { display: flex; gap: 12px; }
.sq-facts .v-icon { flex: none; margin-top: 2px; color: var(--cqa-muted); }
.sq-facts strong { display: block; font-weight: 600; }
.sq-facts strong .cqa-pill { margin-inline-start: 4px; }
.sq-facts div { min-width: 0; overflow-wrap: anywhere; }
.sq-facts div > span { color: var(--cqa-muted); font-size: .8125rem; }
.sq-order + .sq-order { margin-top: 10px; }
.order-evidence { white-space: pre-wrap; overflow-wrap: anywhere; }
.quality-analysis-detail-item + .quality-analysis-detail-item { margin-top: 16px; }
.quality-analysis-evidence { margin: 10px 0 6px; }
.quality-analysis-panels :deep(.v-expansion-panel-title__overlay) { border-radius: inherit; }

.sq-classify-btn :deep(.v-btn__content) { display: inline-flex; align-items: center; }
.sq-source-badge { font-weight: 600; letter-spacing: 0; }

/* ---------- Widths ---------- */
@container quality (min-width: 860px) {
  .sq-pair { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  /* As tall as the charts beside it; a long list of pages scrolls inside. */
  .sq-sources.v-card { height: 0; min-height: 100%; }
  .sq-sources__list { flex: 1; max-height: none; min-height: 0; }
}
@media (max-width: 599.98px) {
  .service-quality-page { --sq-gap: 16px; }
  .sq-filters { padding: 14px 14px 10px; }
  .sq-channel-select { flex-basis: 100%; min-width: 100%; max-width: 100%; }
  .sq-date-input { flex: 1 1 max(11rem, calc(50% - 6px)); max-width: 100%; }
  .sq-all-time-switch { flex-basis: 100%; }
  .sq-apply-btn { width: 100%; }
  .sq-overview__note { padding: 0 14px 14px; }

  /* One soft block per conversation: who and what to do, its state, then what the AI found.
     The names on the left come from the app's own tables-as-cards (styles/mobile.css). */
  .conversation-table.sq-table.v-table :deep(tbody tr:not(.v-data-table-rows-no-data)) { display: grid; grid-template-columns: minmax(0, 1fr) auto; }
  .conversation-table.sq-table.v-table :deep(tbody td) { grid-column: 1 / -1; min-height: 30px; padding: 3px 0 !important; }
  .conversation-table.sq-table.v-table :deep(tbody td:is(:nth-child(1), :nth-child(2), :nth-child(7))::before) { display: none; }
  .conversation-table.sq-table.v-table :deep(tbody td:nth-child(1)) { grid-area: 1 / 1; display: block; text-align: start; }
  .conversation-table.sq-table.v-table :deep(tbody td:nth-child(7)) { grid-area: 1 / 2; align-items: flex-start; }
  .conversation-table.sq-table.v-table :deep(tbody td:nth-child(2)) { grid-area: 2 / 1; justify-content: flex-start; }
  .conversation-table.sq-table.v-table :deep(tbody td:nth-child(3)) { grid-area: 2 / 1 / auto / -1; justify-self: end; gap: 6px; }
  .conversation-table.sq-table.v-table :deep(tbody td:nth-child(3)::before) { flex: none; max-width: none; }
  .conversation-table.sq-table.v-table :deep(tbody td:nth-child(-n+3) > *) { max-width: 100%; }
  .conversation-customer-text { white-space: normal; }
  .conversation-actions-cell { margin: -2px -8px 0 0; }
  .conversation-insight-cell { flex-wrap: wrap; justify-content: flex-end; }
}
@media (prefers-reduced-motion: reduce) {
  .sq-source { transition: none; }
}
</style>
