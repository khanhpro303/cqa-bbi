<template>
  <div class="promo-workspace">
    <v-btn-toggle
      v-model="selectedSource"
      mandatory
      density="compact"
      variant="outlined"
      color="primary"
      class="promo-source-toggle mb-4"
      :disabled="syncing || configOpen || configLoading || saving"
      aria-label="Chọn nguồn chương trình khuyến mãi"
      @update:model-value="changeSource"
    >
      <v-btn value="mini_app" class="text-none">Mini App</v-btn>
      <v-btn value="web_dealer" class="text-none">Web Dealer</v-btn>
    </v-btn-toggle>

    <!-- Hero / Workspace Status & Actions -->
    <v-card variant="outlined" class="promo-hero-card mb-4" :loading="loading || syncing">
      <div class="promo-hero-top">
        <div class="promo-hero-identity">
          <div class="promo-hero-icon" aria-hidden="true">
            <v-icon color="primary" size="22">mdi-ticket-percent-outline</v-icon>
          </div>
          <div class="promo-hero-heading">
            <div class="d-flex align-center flex-wrap ga-2">
              <h2 class="text-h6 font-weight-bold promo-title">Khuyến mãi B2B</h2>
              <v-chip
                v-if="catalog"
                size="small"
                variant="tonal"
                :color="status[catalog.state].color"
                class="font-weight-medium"
              >
                <v-icon start size="14">{{ status[catalog.state].icon }}</v-icon>
                {{ status[catalog.state].label }}
              </v-chip>
              <v-chip
                v-if="catalog?.job"
                size="x-small"
                variant="tonal"
                :color="catalog.job.is_active ? 'teal' : 'grey'"
                class="font-weight-medium"
              >
                <v-icon start size="12">{{ catalog.job.is_active ? 'mdi-clock-outline' : 'mdi-hand-pointing-right' }}</v-icon>
                {{ catalog.job.is_active ? 'Tự động mỗi 10 phút' : 'Đồng bộ thủ công' }}
              </v-chip>
            </div>
            <p class="text-caption text-medium-emphasis mt-1 mb-0 promo-subtitle">
              Nguồn {{ sourceLabel }} · Đồng bộ thành công {{ catalog?.last_success_at ? formatDate(catalog.last_success_at) : 'chưa có' }}
            </p>
          </div>
        </div>

        <div class="promo-hero-actions">
          <v-btn
            v-if="canViewJobs && catalog?.job?.id"
            size="small"
            variant="text"
            prepend-icon="mdi-history"
            :to="{ name: 'job-detail', params: { tenantId, jobId: catalog.job.id } }"
          >
            Lịch sử đồng bộ
          </v-btn>
          <v-btn
            v-if="canManage"
            size="small"
            variant="outlined"
            prepend-icon="mdi-cog-outline"
            :disabled="syncing"
            @click="openConfig()"
          >
            Cấu hình
          </v-btn>
          <v-btn
            v-if="canManage && catalog && catalog.state !== 'unconfigured'"
            size="small"
            color="primary"
            variant="flat"
            prepend-icon="mdi-sync"
            :loading="syncing"
            @click="syncNow"
          >
            Đồng bộ ngay
          </v-btn>
          <v-btn
            icon="mdi-refresh"
            aria-label="Tải lại khuyến mãi B2B"
            title="Tải lại khuyến mãi B2B"
            size="small"
            variant="tonal"
            :disabled="loading || syncing"
            @click="loadCatalog"
          />
        </div>
      </div>

      <!-- Compact Operational KPI Strip -->
      <template v-if="showCatalogControls">
        <v-divider />
        <div class="promo-kpi-strip">
          <button
            v-if="canManage"
            type="button"
            class="promo-kpi-item promo-kpi-item--interactive"
            :class="{ 'promo-kpi-item--active': viewScope === 'approved' }"
            @click="toggleScope('approved')"
          >
            <div class="promo-kpi-icon promo-kpi-icon--success" aria-hidden="true">
              <v-icon size="18" color="success">mdi-check-decagram-outline</v-icon>
            </div>
            <div class="promo-kpi-content">
              <span class="promo-kpi-value">{{ formatNumber(approvedCount) }}</span>
              <span class="promo-kpi-label">{{ isWebDealer ? 'Chương trình đồng bộ' : 'Đã duyệt & áp dụng' }}</span>
            </div>
          </button>
          <div v-else class="promo-kpi-item">
            <div class="promo-kpi-icon promo-kpi-icon--success" aria-hidden="true">
              <v-icon size="18" color="success">mdi-check-decagram-outline</v-icon>
            </div>
            <div class="promo-kpi-content">
              <span class="promo-kpi-value">{{ formatNumber(approvedCount) }}</span>
              <span class="promo-kpi-label">Đã duyệt & áp dụng</span>
            </div>
          </div>

          <button
            v-if="canManage && !isWebDealer"
            type="button"
            class="promo-kpi-item promo-kpi-item--interactive"
            :class="{ 'promo-kpi-item--active': viewScope === 'pending' }"
            @click="toggleScope('pending')"
          >
            <div
              class="promo-kpi-icon"
              :class="pendingCount > 0 ? 'promo-kpi-icon--warning' : 'promo-kpi-icon--muted'"
              aria-hidden="true"
            >
              <v-icon size="18" :color="pendingCount > 0 ? 'warning' : 'medium-emphasis'">mdi-clock-outline</v-icon>
            </div>
            <div class="promo-kpi-content">
              <span class="promo-kpi-value">{{ formatNumber(pendingCount) }}</span>
              <span class="promo-kpi-label">Chờ duyệt đại lý</span>
            </div>
          </button>

          <div class="promo-kpi-item">
            <div class="promo-kpi-icon promo-kpi-icon--info" aria-hidden="true">
              <v-icon size="18" color="info">mdi-gift-outline</v-icon>
            </div>
            <div class="promo-kpi-content">
              <span class="promo-kpi-value">{{ formatNumber(totalConditionsCount) }}</span>
              <span class="promo-kpi-label">Thể lệ khuyến mãi</span>
            </div>
          </div>
        </div>
      </template>
    </v-card>

    <!-- Feedback & State Alerts -->
    <v-alert
      v-if="operation"
      :type="operation.type"
      variant="tonal"
      density="compact"
      closable
      class="mb-4"
      @click:close="operation = null"
    >
      {{ operation.message }}
    </v-alert>

    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-4">
      <div class="d-flex align-center justify-space-between flex-wrap ga-2">
        <span>Không thể tải danh sách khuyến mãi B2B.</span>
        <v-btn size="small" variant="text" color="error" @click="loadCatalog">Thử lại</v-btn>
      </div>
    </v-alert>

    <template v-else-if="catalog">
      <v-alert
        v-if="catalog.state !== 'current'"
        :type="status[catalog.state].alert"
        variant="tonal"
        density="compact"
        class="mb-4"
      >
        {{ status[catalog.state].message }}
      </v-alert>

      <v-alert v-if="isWebDealer && catalog.incomplete_count" type="warning" variant="tonal" density="compact" class="mb-4">
        {{ formatNumber(catalog.incomplete_count) }} chương trình có thể lệ thiếu hoặc không hợp lệ. Kiểm tra cấu hình trên Web Dealer để dùng khi tư vấn.
      </v-alert>

      <!-- Filter & View Scope Toolbar -->
      <v-card v-if="showCatalogControls" variant="outlined" class="promo-toolbar-card mb-5">
        <div class="promo-toolbar">
          <v-form class="promo-filters" @submit.prevent="applyFilters">
            <v-text-field
              v-model="search"
              label="Tên chương trình, sản phẩm hoặc SKU"
              prepend-inner-icon="mdi-magnify"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              maxlength="128"
            />
            <v-combobox
              v-model="customerCode"
              :items="customerCodes"
              label="Mã khách hàng"
              prepend-inner-icon="mdi-store-outline"
              density="compact"
              variant="outlined"
              hide-details
              clearable
              maxlength="100"
            />
            <div class="promo-filter-actions">
              <v-btn type="submit" color="primary" variant="tonal" prepend-icon="mdi-filter-outline">
                Lọc
              </v-btn>
              <v-btn
                v-if="hasActiveFilters"
                size="small"
                variant="text"
                @click="clearFilters"
              >
                Xóa lọc
              </v-btn>
            </div>
          </v-form>

          <v-btn-toggle
            v-if="canManage && !isWebDealer"
            v-model="viewScope"
            mandatory
            density="compact"
            variant="outlined"
            color="primary"
            class="promo-scope-toggle"
            aria-label="Chọn nhóm chương trình hiển thị"
          >
            <v-btn value="all" size="small" class="text-none">
              Tất cả
            </v-btn>
            <v-btn value="pending" size="small" class="text-none">
              Chờ duyệt ({{ formatNumber(pendingCount) }})
            </v-btn>
            <v-btn value="approved" size="small" class="text-none">
              Đã duyệt ({{ formatNumber(approvedCount) }})
            </v-btn>
          </v-btn-toggle>
        </div>
      </v-card>

      <!-- Program Groups -->
      <template v-if="!loading">
        <section
          v-for="group in visibleProgramGroups"
          :key="group.pending ? 'pending' : 'approved'"
          class="promo-section mb-6"
        >
          <div class="promo-section-header">
            <div class="d-flex align-center flex-wrap ga-2">
              <v-icon
                size="18"
                :color="group.pending ? 'warning' : 'success'"
              >
                {{ group.pending ? 'mdi-clock-outline' : 'mdi-check-decagram-outline' }}
              </v-icon>
              <h3 class="text-subtitle-1 font-weight-bold mb-0">{{ group.title }}</h3>
              <v-chip
                size="x-small"
                variant="tonal"
                :color="group.pending ? (group.programs.length ? 'warning' : 'grey') : 'success'"
                class="font-weight-bold promo-count-chip"
              >
                {{ formatNumber(group.programs.length) }}
              </v-chip>
            </div>
            <p class="text-caption text-medium-emphasis mb-0 promo-section-caption">
              {{ group.pending
                ? 'Chương trình mới từ CDP cần chọn đại lý trước khi AI tư vấn.'
                : isWebDealer
                  ? 'AI tư vấn theo thể lệ Web Dealer, thời gian hiệu lực và đúng phạm vi đại lý từ nguồn.'
                  : 'AI chỉ tư vấn các chương trình đã duyệt, còn hiệu lực và đúng phạm vi đại lý.' }}
            </p>
          </div>

          <v-alert
            v-if="group.pending && catalog.discovery_limited"
            type="warning"
            variant="tonal"
            density="compact"
            class="mb-3"
          >
            Danh sách chờ duyệt chưa đầy đủ vì số chương trình CDP vượt giới hạn đồng bộ.
          </v-alert>

          <ul v-if="group.programs.length" class="promo-grid" :aria-label="group.title">
            <li
              v-for="program in group.programs"
              :key="program.program_code"
              class="promo-card"
              :class="cardModifier(program, group.pending)"
            >
              <!-- Card Header -->
              <div class="promo-card-header">
                <div class="promo-card-title-block">
                  <div class="d-flex align-center flex-wrap ga-2">
                    <h4 class="text-body-1 font-weight-bold promo-card-title">
                      {{ program.program_name }}
                    </h4>
                  </div>
                  <div class="d-flex align-center flex-wrap ga-1 mt-1">
                    <code class="promo-code-pill">{{ program.program_code }}</code>
                    <v-chip
                      v-if="group.pending && program.source_status === 'inactive'"
                      size="x-small"
                      variant="tonal"
                      color="grey-darken-1"
                    >
                      Chưa bật trên CDP
                    </v-chip>
                    <v-chip
                      v-else-if="isUpcoming(program.starts_at)"
                      size="x-small"
                      variant="tonal"
                      color="info"
                    >
                      Sắp áp dụng
                    </v-chip>
                    <v-chip
                      v-else-if="!group.pending"
                      size="x-small"
                      variant="tonal"
                      color="success"
                    >
                      Đang hiệu lực
                    </v-chip>
                  </div>
                </div>

                <div class="promo-card-action">
                  <v-btn
                    v-if="group.pending && program.conditions?.length"
                    size="small"
                    color="primary"
                    variant="tonal"
                    prepend-icon="mdi-check-decagram-outline"
                    :disabled="catalog.state !== 'current' || syncing || configLoading"
                    @click="openConfig(program)"
                  >
                    Duyệt cho đại lý
                  </v-btn>
                  <v-btn
                    v-else-if="!group.pending && canManage && !isWebDealer"
                    icon="mdi-pencil-outline"
                    size="small"
                    variant="text"
                    color="medium-emphasis"
                    :aria-label="`Sửa phạm vi ${program.program_code}`"
                    :title="`Sửa phạm vi ${program.program_code}`"
                    :disabled="syncing || configLoading"
                    @click="openConfig(undefined, program.program_code)"
                  />
                </div>
              </div>

              <!-- Card Metadata Strip -->
              <div class="promo-card-meta">
                <div class="promo-meta-row">
                  <v-icon size="15" class="promo-meta-icon">mdi-calendar-range</v-icon>
                  <span class="promo-meta-text promo-tabular">
                    {{ formatValidity(program) }}
                  </span>
                </div>
                <div v-if="!filters.customerCode && program.audience" class="promo-meta-row">
                  <v-icon size="15" class="promo-meta-icon">mdi-store-outline</v-icon>
                  <span class="promo-meta-text">
                    {{ program.audience.all_customers
                      ? 'Tất cả đại lý đã xác minh'
                      : program.audience_unmapped
                        ? 'Không có đại lý đủ điều kiện'
                        : program.audience.customer_codes?.length
                          ? `Đại lý ${program.audience.customer_codes.join(', ')}`
                          : 'Đại lý theo danh sách áp dụng' }}
                  </span>
                </div>
                <div v-if="isWebDealer && program.audience_unmapped" class="promo-meta-row">
                  <v-icon size="15" color="warning" class="promo-meta-icon">mdi-account-alert-outline</v-icon>
                  <span class="promo-meta-text text-warning">Chưa ánh xạ được mã khách hàng từ Web Dealer</span>
                </div>
                <div
                  v-if="program.audience && (program.audience.pool_buy_skus || program.audience.repeat_gifts)"
                  class="d-flex flex-wrap ga-1 mt-1"
                >
                  <v-chip v-if="program.audience.pool_buy_skus" size="x-small" variant="outlined" color="teal">
                    Cộng dồn SKU mua
                  </v-chip>
                  <v-chip v-if="program.audience.repeat_gifts" size="x-small" variant="outlined" color="indigo">
                    Nhân quà theo bội số
                  </v-chip>
                </div>
                <div v-if="isWebDealer && (program.usage_mode === 'once' || program.warn_if_used || program.exclude_other_promotions || program.multiply_gift_quantity || program.multiply_discount_quantity)" class="d-flex flex-wrap ga-1 mt-1">
                  <v-chip v-if="program.usage_mode === 'once'" size="x-small" variant="outlined">Một lần mỗi đại lý</v-chip>
                  <v-chip v-if="program.warn_if_used" size="x-small" variant="outlined" color="warning">Kiểm tra đã sử dụng</v-chip>
                  <v-chip v-if="program.exclude_other_promotions" size="x-small" variant="outlined" color="warning">Không cộng dồn CTKM</v-chip>
                  <v-chip v-if="program.multiply_gift_quantity" size="x-small" variant="outlined" color="indigo">Nhân quà theo bội số</v-chip>
                  <v-chip v-if="program.multiply_discount_quantity" size="x-small" variant="outlined" color="teal">Nhân lượng giảm theo bội số</v-chip>
                </div>
              </div>

              <!-- Structured Conditions -->
              <div class="promo-conditions-section">
                <ul v-if="program.conditions?.length" class="promo-conditions" aria-label="Điều kiện áp dụng">
                  <li
                    v-for="(condition, index) in program.conditions"
                    :key="index"
                    class="promo-condition-row"
                  >
                    <div class="promo-condition-trigger">
                      <code v-if="condition.condition_code" class="promo-condition-code">
                        {{ condition.condition_code }}
                      </code>
                      <span v-if="condition.buy_quantity || condition.buy_skus?.length || condition.buy_slots?.length">
                        {{ describePurchase(condition, program.sku_names) }}
                      </span>
                      <span v-if="condition.min_invoice_amount" class="promo-tabular">
                        {{ condition.buy_quantity || condition.buy_skus?.length ? ' · Đơn từ ' : 'Đơn từ ' }}{{ formatMoney(condition.min_invoice_amount) }}
                      </span>
                    </div>

                    <div
                      v-if="hasReward(condition)"
                      class="promo-condition-reward"
                    >
                      <span v-if="condition.gift_quantity && condition.gift_skus?.length === 1" class="font-weight-medium promo-reward-text">
                        → Tặng {{ formatNumber(condition.gift_quantity) }} × {{ formatSKUs(condition.gift_skus, program.sku_names) }}
                      </span>
                      <span v-else-if="condition.gift_skus?.length" class="font-weight-medium promo-reward-text">
                        → Quà tặng {{ formatSKUs(condition.gift_skus, program.sku_names) }}
                        <template v-if="condition.gift_quantity"> · Số lượng theo thể lệ {{ formatNumber(condition.gift_quantity) }}</template>
                      </span>
                      <span v-else-if="condition.gift_quantity" class="font-weight-medium promo-reward-text">
                        → Tặng {{ formatNumber(condition.gift_quantity) }} món
                      </span>
                      <span v-if="condition.discount_value" class="font-weight-medium promo-reward-text promo-tabular">
                        → Giảm {{ condition.discount_type === 'percent' ? `${formatNumber(condition.discount_value)}%` : formatMoney(condition.discount_value) }}
                        <template v-if="condition.discount_quantity"> cho tối đa {{ formatNumber(condition.discount_quantity) }} món</template>
                        <template v-if="condition.discount_skus?.length"> thuộc {{ formatSKUs(condition.discount_skus, program.sku_names) }}</template>
                      </span>
                      <span v-if="condition.discount_percent_by_sku && Object.keys(condition.discount_percent_by_sku).length" class="font-weight-medium promo-reward-text">
                        → Giảm theo lựa chọn {{ describeDiscounts(condition, program.sku_names) }}
                      </span>
                      <v-chip v-if="condition.gift_stock_state === 'unavailable'" size="x-small" color="error" variant="tonal">
                        Quà đang hết hàng
                      </v-chip>
                      <v-chip v-else-if="condition.gift_stock_state === 'unknown'" size="x-small" color="warning" variant="tonal">
                        Chưa xác minh tồn quà
                      </v-chip>
                      <v-chip
                        v-if="condition.requires_confirmation"
                        size="x-small"
                        color="warning"
                        variant="tonal"
                        class="flex-shrink-0"
                      >
                        Cần xác nhận
                      </v-chip>
                    </div>
                  </li>
                </ul>
                <p v-else class="promo-incomplete-rule text-caption text-medium-emphasis mb-0">
                  <v-icon size="14" class="mr-1">mdi-information-outline</v-icon>
                  Chưa có thể lệ đủ để duyệt.
                </p>
              </div>
            </li>
          </ul>

          <v-card
            v-else-if="catalog.state === 'current' && !(group.pending && catalog.discovery_limited)"
            variant="outlined"
            class="promo-empty-state"
            role="status"
          >
            <v-icon size="32" color="medium-emphasis" class="mb-2">
              {{ group.pending ? 'mdi-check-all' : 'mdi-tag-off-outline' }}
            </v-icon>
            <p class="text-body-2 text-medium-emphasis mb-0">
              {{ group.pending ? 'Chưa có chương trình mới cần duyệt.' : 'Chưa có chương trình phù hợp.' }}
            </p>
            <v-btn
              v-if="hasActiveFilters && !group.pending"
              size="small"
              variant="text"
              color="primary"
              class="mt-2"
              @click="clearFilters"
            >
              Xóa bộ lọc
            </v-btn>
          </v-card>
        </section>
      </template>

      <!-- Initial loading skeleton -->
      <div v-else-if="!catalog.programs.length && !(catalog.pending_programs?.length)" class="promo-grid">
        <v-card v-for="n in 2" :key="n" variant="outlined" class="pa-4">
          <v-skeleton-loader type="heading, text, list-item-two-line" />
        </v-card>
      </div>
    </template>

    <!-- Initial loading skeleton before catalog arrives -->
    <div v-else-if="loading" class="promo-grid">
      <v-card v-for="n in 2" :key="n" variant="outlined" class="pa-4">
        <v-skeleton-loader type="heading, text, list-item-two-line" />
      </v-card>
    </div>

    <!-- Config & Approval Dialog -->
    <v-dialog
      v-if="canManage"
      v-model="configOpen"
      max-width="760"
      scrollable
      :persistent="saving"
      aria-labelledby="promotion-config-title"
    >
      <v-card :loading="configLoading">
        <v-card-title id="promotion-config-title" tag="h3" class="d-flex align-center justify-space-between px-6 pt-5 pb-3">
          <span class="d-flex align-center ga-2 text-h6 font-weight-bold">
            <v-icon color="primary" size="22">
              {{ reviewProgram ? 'mdi-check-decagram-outline' : 'mdi-cog-outline' }}
            </v-icon>
            <span>{{ reviewProgram ? 'Duyệt chương trình cho đại lý' : `Cấu hình nguồn ${sourceLabel}` }}</span>
          </span>
          <v-btn
            icon="mdi-close"
            variant="text"
            size="small"
            density="comfortable"
            aria-label="Đóng hộp thoại"
            :disabled="saving"
            @click="configOpen = false"
          />
        </v-card-title>
        <v-divider />

        <v-card-text class="px-6 py-4">
          <v-alert v-if="configError" type="error" variant="tonal" density="compact" class="mb-4">
            {{ configError }}
          </v-alert>

          <template v-if="configLoaded">
            <v-alert v-if="!configured" type="warning" variant="tonal" density="compact" class="mb-4">
              CQA chưa cấu hình kết nối chỉ đọc tới {{ sourceLabel }}.
            </v-alert>

            <v-sheet v-if="!reviewProgram" border rounded="lg" class="pa-3 px-4 mb-4 promo-schedule-box">
              <v-switch
                v-model="scheduleEnabled"
                label="Tự động đồng bộ mỗi 10 phút"
                color="primary"
                density="compact"
                hide-details
                :disabled="saving || (!configured && !scheduleEnabled)"
              />
            </v-sheet>

            <v-sheet v-if="reviewProgram" border rounded="lg" class="pa-4 mb-4 promo-review-preview">
              <div class="d-flex align-center flex-wrap ga-2">
                <span class="text-body-1 font-weight-bold">{{ reviewProgram.program_name }}</span>
                <code class="promo-code-pill">{{ reviewProgram.program_code }}</code>
              </div>
              <p class="text-caption text-medium-emphasis mt-1 mb-0 promo-tabular">
                {{ formatValidity(reviewProgram) }}
                · {{ formatNumber(reviewProgram.conditions?.length ?? 0) }} thể lệ áp dụng
              </p>
            </v-sheet>

            <p v-if="!isWebDealer && !reviewProgram && !drafts.length" class="text-body-2 text-medium-emphasis my-3">
              Chọn chương trình trong danh sách Chờ duyệt để thêm phạm vi áp dụng.
            </p>

            <div v-if="!isWebDealer" class="d-flex flex-column ga-3">
              <v-sheet
                v-for="draft in visibleDrafts"
                :key="draft.programCode"
                border
                rounded="lg"
                class="pa-4 promo-approval"
                :class="{ 'promo-approval--focused': focusedProgramCode === draft.programCode }"
              >
                <div v-if="!reviewProgram" class="d-flex align-center flex-wrap ga-2 mb-2">
                  <span class="text-body-2 font-weight-bold">{{ draft.programName || draft.programCode }}</span>
                  <code v-if="draft.programName" class="promo-code-pill">{{ draft.programCode }}</code>
                  <v-spacer />
                  <v-btn
                    icon="mdi-close"
                    :aria-label="`Bỏ duyệt ${draft.programCode}`"
                    title="Bỏ duyệt"
                    size="small"
                    variant="text"
                    color="error"
                    :disabled="saving"
                    @click="drafts = drafts.filter(item => item.programCode !== draft.programCode)"
                  />
                </div>
                <v-checkbox
                  v-model="draft.allCustomers"
                  label="Áp dụng cho tất cả đại lý đã xác minh"
                  density="compact"
                  hide-details
                  :disabled="saving"
                />
                <v-text-field
                  v-if="!draft.allCustomers"
                  v-model="draft.customerCodes"
                  label="Mã khách hàng áp dụng"
                  density="compact"
                  variant="outlined"
                  hint="Phân cách bằng dấu phẩy"
                  persistent-hint
                  class="mt-2 mb-1"
                  :disabled="saving"
                />
                <v-checkbox
                  v-model="draft.poolBuySKUs"
                  label="Cộng số lượng mua giữa các SKU đủ điều kiện"
                  density="compact"
                  hide-details
                  :disabled="saving"
                />
                <v-checkbox
                  v-model="draft.repeatGifts"
                  label="Nhân số quà theo bội số lượng mua"
                  density="compact"
                  hide-details
                  :disabled="saving"
                />
              </v-sheet>
            </div>
          </template>
        </v-card-text>

        <v-divider />
        <v-card-actions class="px-6 py-3">
          <v-spacer />
          <v-btn :disabled="saving" @click="configOpen = false">Đóng</v-btn>
          <v-btn v-if="configConflict" color="primary" variant="flat" @click="reloadAfterConflict">
            Tải lại danh sách
          </v-btn>
          <v-btn
            v-else
            color="primary"
            variant="flat"
            :loading="saving"
            :disabled="!configLoaded || (isWebDealer && scheduleEnabled === savedScheduleEnabled)"
            @click="saveConfig"
          >
            {{ reviewProgram ? 'Lưu phê duyệt' : 'Lưu cấu hình' }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { isAxiosError } from 'axios'
import api from '../../api'

type PromotionSource = 'mini_app' | 'web_dealer'
type CatalogState = 'not_ready' | 'unconfigured' | 'pending' | 'current' | 'stale' | 'unavailable'
type ViewScope = 'all' | 'pending' | 'approved'
type Approval = {
  program_code: string
  all_customers: boolean
  customer_codes: string[]
  pool_buy_skus?: boolean
  repeat_gifts: boolean
}
type Condition = {
  kind?: string
  condition_code?: string
  buy_quantity?: number
  buy_skus?: string[]
  buy_slots?: string[][]
  buy_quantity_pooled?: boolean
  gift_quantity?: number
  gift_skus?: string[]
  min_invoice_amount?: number
  discount_type?: string
  discount_value?: number
  discount_quantity?: number
  discount_skus?: string[]
  discount_percent_by_sku?: Record<string, number>
  gift_stock_state?: 'available' | 'unavailable' | 'unknown'
  requires_confirmation?: boolean
}
type Program = {
  source?: PromotionSource
  source_id?: string
  program_code: string
  program_name: string
  starts_at?: string
  ends_at?: string
  conditions: Condition[]
  source_status?: 'active' | 'inactive'
  scope?: string
  usage_mode?: string
  warn_if_used?: boolean
  multiply_gift_quantity?: boolean
  multiply_discount_quantity?: boolean
  exclude_other_promotions?: boolean
  audience_unmapped?: boolean
  audience?: Approval
  sku_names?: Record<string, string>
}
type Job = { id: string; is_active: boolean }
type Catalog = {
  state: CatalogState
  last_success_at?: string
  programs: Program[]
  pending_programs?: Program[]
  discovery_limited?: boolean
  incomplete_count?: number
  job?: Job
}
type Config = { configured: boolean; approvals: Approval[]; approval_revision?: number; job?: Job }
type Draft = {
  programCode: string
  programName?: string
  allCustomers: boolean
  customerCodes: string
  poolBuySKUs: boolean
  repeatGifts: boolean
}

const props = defineProps<{
  tenantId: string
  initialSource?: PromotionSource
  customerCodes: string[]
  canManage: boolean
  canViewJobs: boolean
}>()

const status = computed<Record<CatalogState, { label: string; color: string; icon: string; alert: 'info' | 'warning'; message: string }>>(() => ({
  not_ready: {
    label: 'Nguồn chưa sẵn sàng',
    color: 'warning',
    icon: 'mdi-database-alert-outline',
    alert: 'warning',
    message: 'Web Dealer chưa có cấu trúc dữ liệu khuyến mãi sẵn sàng để đồng bộ.',
  },
  unconfigured: {
    label: 'Chưa cấu hình',
    color: 'grey',
    icon: 'mdi-cog-outline',
    alert: 'info',
    message: `Cần cấu hình kết nối chỉ đọc tới ${sourceLabel.value}.`,
  },
  pending: {
    label: 'Chờ đồng bộ',
    color: 'info',
    icon: 'mdi-clock-outline',
    alert: 'info',
    message: `Đang chờ lần đồng bộ đầu tiên từ ${sourceLabel.value}.`,
  },
  current: {
    label: 'Đã đồng bộ',
    color: 'success',
    icon: 'mdi-check-circle-outline',
    alert: 'info',
    message: '',
  },
  stale: {
    label: 'Dữ liệu cũ',
    color: 'warning',
    icon: 'mdi-alert-circle-outline',
    alert: 'warning',
    message: 'Danh sách dưới đây từ lần đồng bộ thành công gần nhất. Cần xác nhận với nhân viên trước khi áp dụng.',
  },
  unavailable: {
    label: 'Chưa có dữ liệu',
    color: 'warning',
    icon: 'mdi-alert-circle-outline',
    alert: 'warning',
    message: `Chưa lấy được dữ liệu khuyến mãi từ ${sourceLabel.value}.`,
  },
}))

const catalog = ref<Catalog | null>(null)
const selectedSource = ref<PromotionSource>(props.initialSource ?? 'mini_app')
const isWebDealer = computed(() => selectedSource.value === 'web_dealer')
const sourceLabel = computed(() => isWebDealer.value ? 'Web Dealer' : 'Mini App (CDP)')
const viewScope = ref<ViewScope>('all')
const search = ref<string | null>('')
const customerCode = ref<string | null>('')
const filters = ref({ search: '', customerCode: '' })

const showCatalogControls = computed(() => catalog.value?.state === 'current' || catalog.value?.state === 'stale' ||
  (catalog.value?.state === 'not_ready' && Boolean(catalog.value.programs.length)))
const approvedCount = computed(() => catalog.value?.programs.length ?? 0)
const pendingCount = computed(() => catalog.value?.pending_programs?.length ?? 0)
const totalConditionsCount = computed(() => {
  const current = catalog.value
  if (!current) return 0
  const approvedConditions = current.programs.reduce((sum, item) => sum + (item.conditions?.length ?? 0), 0)
  const pendingConditions = props.canManage
    ? (current.pending_programs ?? []).reduce((sum, item) => sum + (item.conditions?.length ?? 0), 0)
    : 0
  return approvedConditions + pendingConditions
})
const hasActiveFilters = computed(() => Boolean(filters.value.search || filters.value.customerCode || search.value?.trim() || customerCode.value?.trim()))

const programGroups = computed(() => {
  const current = catalog.value
  if (current?.state !== 'current' && current?.state !== 'stale' && !(current?.state === 'not_ready' && current.programs.length)) return []
  const approved = {
    title: isWebDealer.value
      ? (current.state === 'current' ? 'Chương trình từ Web Dealer' : 'Web Dealer · lần đồng bộ gần nhất')
      : (current.state === 'stale' ? 'Đã duyệt · lần đồng bộ gần nhất' : 'Đã duyệt và đang áp dụng'),
    pending: false,
    programs: current.programs,
  }
  if (!props.canManage || isWebDealer.value) return [approved]
  return [{ title: 'Chờ duyệt', pending: true, programs: current.pending_programs ?? [] }, approved]
})

const visibleProgramGroups = computed(() => {
  if (!props.canManage || viewScope.value === 'all') return programGroups.value
  return programGroups.value.filter(group => (viewScope.value === 'pending' ? group.pending : !group.pending))
})

const loading = ref(false)
const syncing = ref(false)
const loadError = ref(false)
const operation = ref<{ message: string; type: 'success' | 'error' } | null>(null)

const configOpen = ref(false)
const configLoading = ref(false)
const configLoaded = ref(false)
const configError = ref('')
const configConflict = ref(false)
const configured = ref(false)
const scheduleEnabled = ref(false)
const savedScheduleEnabled = ref(false)
const approvalRevision = ref<number>()
const saving = ref(false)
const drafts = ref<Draft[]>([])
const reviewProgram = ref<Program>()
const focusedProgramCode = ref<string>()
const visibleDrafts = computed(() => reviewProgram.value
  ? drafts.value.filter(draft => draft.programCode === reviewProgram.value?.program_code)
  : drafts.value)

let listRequest: AbortController | undefined
let listPolling: number | undefined
let disposed = false

const dateFormat = new Intl.DateTimeFormat('vi-VN', { dateStyle: 'short', timeStyle: 'short', timeZone: 'Asia/Ho_Chi_Minh' })
const numberFormat = new Intl.NumberFormat('vi-VN')
const moneyFormat = new Intl.NumberFormat('vi-VN', { style: 'currency', currency: 'VND' })
const hasDateBound = (iso?: string) => Boolean(iso && Date.parse(iso) > Date.UTC(1971, 0, 1))
const formatDate = (iso: string) => dateFormat.format(new Date(iso))
const formatNumber = (value: number) => numberFormat.format(value)
const formatMoney = (value: number) => moneyFormat.format(value)
const formatSKUs = (skus: string[], names?: Record<string, string>) =>
  skus.map(sku => names?.[sku] ? `${names[sku]} (${sku})` : sku).join(', ')
const endpoint = () => `/tenants/${props.tenantId}/crm/promotions`
const sourceParams = () => isWebDealer.value ? { source: 'web_dealer' } : {}
const formatValidity = (program: Program) => {
  const starts = hasDateBound(program.starts_at) ? formatDate(program.starts_at!) : 'không giới hạn đầu'
  const ends = hasDateBound(program.ends_at) ? formatDate(program.ends_at!) : 'không giới hạn cuối'
  return `Hiệu lực ${starts} – ${ends}`
}
const isUpcoming = (startsAt?: string) => hasDateBound(startsAt) && Date.parse(startsAt!) > Date.now()
const hasReward = (condition: Condition) =>
  Boolean(condition.gift_quantity || condition.gift_skus?.length || condition.discount_value ||
    Object.keys(condition.discount_percent_by_sku ?? {}).length || condition.requires_confirmation)

function cardModifier(program: Program, pending: boolean) {
  if (pending) {
    if (program.source_status === 'inactive' || !program.conditions?.length) return 'promo-card--muted'
    return 'promo-card--pending'
  }
  return 'promo-card--approved'
}

function toggleScope(scope: 'pending' | 'approved') {
  viewScope.value = viewScope.value === scope ? 'all' : scope
}

function describePurchase(condition: Condition, names?: Record<string, string>) {
  if (condition.buy_slots?.length) {
    return `Mua đủ bộ ${condition.buy_slots.map((slot, index) => `nhóm ${index + 1}: ${formatSKUs(slot, names)}`).join(' · ')}`
  }
  const skus = condition.buy_skus ?? []
  const products = formatSKUs(skus, names)
  if (!condition.buy_quantity) return `Hàng mua ${products}`
  const quantity = formatNumber(condition.buy_quantity)
  if (skus.length === 1) return `Mua ${quantity} × ${products}`
  if (condition.buy_quantity_pooled) return `Mua ${quantity} món trong nhóm ${products}`
  if (isWebDealer.value) return `Mua đủ ${quantity} món trên cùng một SKU trong nhóm ${products}`
  return `Ngưỡng mua ${quantity} món${products ? ` · SKU theo thể lệ ${products}` : ''}`
}

function describeDiscounts(condition: Condition, names?: Record<string, string>) {
  return Object.entries(condition.discount_percent_by_sku ?? {})
    .map(([sku, percent]) => `${names?.[sku] ? `${names[sku]} (${sku})` : sku} ${formatNumber(percent)}%`)
    .join(', ')
}

function changeSource() {
  catalog.value = null
  operation.value = null
  viewScope.value = 'all'
  void loadCatalog()
}

onMounted(() => {
  void loadCatalog()
  listPolling = window.setInterval(reloadIfVisible, 60_000)
  window.addEventListener('focus', reloadIfVisible)
})
onUnmounted(() => {
  disposed = true
  window.clearInterval(listPolling)
  window.removeEventListener('focus', reloadIfVisible)
  listRequest?.abort()
})

function reloadIfVisible() {
  if (!loading.value && !syncing.value && !saving.value && document.visibilityState === 'visible') void loadCatalog()
}

async function loadCatalog() {
  if (disposed) return
  listRequest?.abort()
  const request = new AbortController()
  listRequest = request
  loading.value = true
  loadError.value = false
  try {
    const { data } = await api.get<Catalog>(endpoint(), {
      params: {
        search: filters.value.search || undefined,
        customer_code: filters.value.customerCode || undefined,
        ...sourceParams(),
      },
      signal: request.signal,
    })
    if (!request.signal.aborted) catalog.value = data
  } catch {
    if (!request.signal.aborted) loadError.value = true
  } finally {
    if (!request.signal.aborted) loading.value = false
  }
}

function applyFilters() {
  filters.value = { search: search.value?.trim() || '', customerCode: customerCode.value?.trim() || '' }
  void loadCatalog()
}

function clearFilters() {
  search.value = ''
  customerCode.value = ''
  filters.value = { search: '', customerCode: '' }
  void loadCatalog()
}

async function syncNow() {
  if (syncing.value) return
  syncing.value = true
  operation.value = null
  try {
    const { data } = isWebDealer.value
      ? await api.post<{ program_count: number }>(`${endpoint()}/sync`, undefined, { params: sourceParams() })
      : await api.post<{ program_count: number }>(`${endpoint()}/sync`)
    operation.value = { type: 'success', message: `Đã đồng bộ ${formatNumber(data.program_count)} chương trình.` }
  } catch (error) {
    const code = isAxiosError(error) ? error.response?.data?.error : undefined
    let message = 'Đồng bộ khuyến mãi chưa thành công.'
    if (code === 'running') message = 'Đang có lần đồng bộ chạy. Vui lòng thử lại sau.'
    if (code === 'source_not_ready') message = 'Web Dealer chưa có cấu trúc dữ liệu khuyến mãi sẵn sàng để đồng bộ.'
    operation.value = { type: 'error', message }
  } finally {
    await loadCatalog()
    syncing.value = false
  }
}

async function openConfig(program?: Program, focusCode?: string) {
  if (configLoading.value) return
  reviewProgram.value = program
  focusedProgramCode.value = focusCode
  configOpen.value = true
  configLoaded.value = false
  configError.value = ''
  configConflict.value = false
  configLoading.value = true
  try {
    const { data } = isWebDealer.value
      ? await api.get<Config>(`${endpoint()}/config`, { params: sourceParams() })
      : await api.get<Config>(`${endpoint()}/config`)
    configured.value = data.configured
    scheduleEnabled.value = savedScheduleEnabled.value = data.job?.is_active ?? false
    approvalRevision.value = data.approval_revision
    if (program && data.approvals?.some(approval => approval.program_code === program.program_code)) {
      configConflict.value = true
      configError.value = 'Chương trình vừa được duyệt. Tải lại danh sách để xem phạm vi áp dụng.'
      return
    }
    const programNames = new Map(catalog.value?.programs.map(item => [item.program_code, item.program_name]))
    if (program) programNames.set(program.program_code, program.program_name)
    drafts.value = (data.approvals ?? []).map(approval => ({
      programCode: approval.program_code,
      programName: programNames.get(approval.program_code),
      allCustomers: approval.all_customers,
      customerCodes: approval.customer_codes?.join(', ') || '',
      poolBuySKUs: approval.pool_buy_skus ?? false,
      repeatGifts: approval.repeat_gifts,
    }))
    if (program) {
      drafts.value.push({ programCode: program.program_code, programName: program.program_name, allCustomers: false, customerCodes: '', poolBuySKUs: false, repeatGifts: false })
    }
    configLoaded.value = true
  } catch {
    configError.value = 'Không thể tải cấu hình khuyến mãi B2B.'
  } finally {
    configLoading.value = false
  }
}

function reloadAfterConflict() {
  configOpen.value = false
  void loadCatalog()
}

async function saveConfig() {
  if (saving.value || !configLoaded.value || (isWebDealer.value && scheduleEnabled.value === savedScheduleEnabled.value)) return
  const approvals = drafts.value.map(draft => ({
    program_code: draft.programCode,
    all_customers: draft.allCustomers,
    customer_codes: draft.allCustomers ? [] : [...new Set(draft.customerCodes.split(',').map(code => code.trim().toUpperCase()).filter(Boolean))],
    pool_buy_skus: draft.poolBuySKUs,
    repeat_gifts: draft.repeatGifts,
  }))
  if (approvals.some(approval => !approval.all_customers && !approval.customer_codes.length)) {
    configError.value = 'Chọn đối tượng áp dụng cho từng chương trình.'
    return
  }
  saving.value = true
  configError.value = ''
  try {
    const payload = {
      approvals,
      ...(!reviewProgram.value && scheduleEnabled.value !== savedScheduleEnabled.value
        ? { schedule_enabled: scheduleEnabled.value }
        : {}),
      ...(approvalRevision.value === undefined ? {} : { approval_revision: approvalRevision.value }),
    }
    if (isWebDealer.value) await api.put(`${endpoint()}/config`, payload, { params: sourceParams() })
    else await api.put(`${endpoint()}/config`, payload)
    configOpen.value = false
    operation.value = { message: reviewProgram.value ? 'Đã lưu phạm vi tư vấn cho đại lý.' : 'Đã lưu cấu hình khuyến mãi B2B.', type: 'success' }
    await loadCatalog()
  } catch (error) {
    const code = isAxiosError(error) ? error.response?.data?.error : undefined
    configConflict.value = code === 'approvals_changed' || code === 'promotion_not_discovered'
    configError.value = code === 'promotion_not_discovered'
      ? 'Chương trình chưa có trong bản đồng bộ mới nhất. Tải lại danh sách hoặc đồng bộ từ CDP rồi thử lại.'
      : code === 'approvals_changed'
        ? 'Phạm vi duyệt vừa thay đổi. Tải lại danh sách rồi chọn lại phạm vi áp dụng.'
        : 'Không thể lưu cấu hình khuyến mãi B2B. Kiểm tra đối tượng áp dụng.'
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.promo-workspace {
  display: flex;
  flex-direction: column;
}

.promo-source-toggle {
  align-self: flex-start;
}

.promo-hero-card {
  overflow: hidden;
}

.promo-hero-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px;
  padding: 16px 20px;
}

.promo-hero-identity {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  min-width: 0;
}

.promo-hero-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  flex-shrink: 0;
  border-radius: 10px;
  background: rgba(var(--v-theme-primary), 0.1);
}

.promo-hero-heading {
  min-width: 0;
}

.promo-title {
  text-wrap: balance;
  line-height: 1.3;
}

.promo-subtitle {
  text-wrap: pretty;
}

.promo-hero-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.promo-kpi-strip {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 1px;
  background: rgba(var(--v-border-color), var(--v-border-opacity));
}

.promo-kpi-item {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 20px;
  background: rgb(var(--v-theme-surface));
  text-align: left;
  border: 0;
  transition-property: background-color;
  transition-duration: 150ms;
  transition-timing-function: ease-out;
}

.promo-kpi-item--interactive {
  cursor: pointer;
}

.promo-kpi-item--interactive:hover {
  background: rgba(var(--v-theme-on-surface), 0.03);
}

.promo-kpi-item--interactive:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.promo-kpi-item--active {
  background: rgba(var(--v-theme-primary), 0.06);
}

.promo-kpi-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  border-radius: 8px;
}

.promo-kpi-icon--success {
  background: rgba(var(--v-theme-success), 0.12);
}

.promo-kpi-icon--warning {
  background: rgba(var(--v-theme-warning), 0.14);
}

.promo-kpi-icon--info {
  background: rgba(var(--v-theme-info), 0.12);
}

.promo-kpi-icon--muted {
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.promo-kpi-content {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.promo-kpi-value {
  font-size: 1.125rem;
  font-weight: 700;
  line-height: 1.2;
  font-variant-numeric: tabular-nums;
}

.promo-kpi-label {
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.68);
}

.promo-toolbar-card {
  padding: 12px 16px;
}

.promo-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
}

.promo-filters {
  display: grid;
  grid-template-columns: minmax(220px, 2fr) minmax(160px, 1fr) auto;
  align-items: center;
  flex: 1 1 540px;
  gap: 10px;
}

.promo-filter-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}

.promo-scope-toggle {
  flex-shrink: 0;
}

.promo-section-header {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px 16px;
  margin-bottom: 12px;
}

.promo-section-caption {
  text-wrap: pretty;
}

.promo-count-chip {
  font-variant-numeric: tabular-nums;
}

.promo-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 440px), 1fr));
  gap: 16px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.promo-card {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px;
  border-radius: 12px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-left-width: 4px;
  background: rgb(var(--v-theme-surface));
  overflow-wrap: anywhere;
  transition-property: border-color, box-shadow;
  transition-duration: 150ms;
  transition-timing-function: ease-out;
}

.promo-card:hover {
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.05);
}

.promo-card--approved {
  border-left-color: rgb(var(--v-theme-success));
}

.promo-card--pending {
  border-left-color: rgb(var(--v-theme-warning));
}

.promo-card--muted {
  border-left-color: rgba(var(--v-theme-on-surface), 0.28);
}

.promo-card-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.promo-card-title-block {
  min-width: 0;
  flex: 1 1 auto;
}

.promo-card-title {
  text-wrap: balance;
  line-height: 1.35;
}

.promo-card-action {
  flex-shrink: 0;
}

.promo-code-pill {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.75rem;
  font-weight: 600;
  line-height: 1.3;
  padding: 2px 7px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.07);
  color: rgba(var(--v-theme-on-surface), 0.85);
}

.promo-card-meta {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.promo-meta-row {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.72);
  line-height: 1.4;
}

.promo-meta-icon {
  flex-shrink: 0;
  margin-top: 2px;
  opacity: 0.8;
}

.promo-meta-text {
  text-wrap: pretty;
}

.promo-tabular {
  font-variant-numeric: tabular-nums;
}

.promo-conditions-section {
  padding-top: 10px;
  border-top: 1px dashed rgba(var(--v-border-color), var(--v-border-opacity));
}

.promo-conditions {
  display: flex;
  flex-direction: column;
  gap: 8px;
  list-style: none;
  margin: 0;
  padding: 0;
}

.promo-condition-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 8px 10px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.03);
  font-size: 0.84375rem;
  line-height: 1.45;
}

.promo-condition-trigger {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px;
}

.promo-condition-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.72rem;
  padding: 1px 6px;
  border-radius: 5px;
  background: rgba(var(--v-theme-on-surface), 0.08);
  color: rgba(var(--v-theme-on-surface), 0.72);
}

.promo-condition-reward {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  color: rgb(var(--v-theme-primary));
}

.promo-reward-text {
  text-wrap: pretty;
}

.promo-incomplete-rule {
  display: flex;
  align-items: center;
}

.promo-empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  padding: 28px 16px;
  border-style: dashed;
}

.promo-schedule-box,
.promo-review-preview {
  background: rgba(var(--v-theme-on-surface), 0.025);
}

.promo-approval {
  overflow-wrap: anywhere;
}

.promo-approval--focused {
  border-color: rgb(var(--v-theme-primary)) !important;
  box-shadow: 0 0 0 1px rgba(var(--v-theme-primary), 0.35);
}

@media (max-width: 760px) {
  .promo-hero-top {
    padding: 14px 16px;
  }

  .promo-kpi-item {
    padding: 10px 16px;
  }

  .promo-filters {
    grid-template-columns: 1fr;
    flex-basis: 100%;
  }

  .promo-scope-toggle {
    width: 100%;
    display: grid;
    grid-template-columns: repeat(3, 1fr);
  }
}
</style>
