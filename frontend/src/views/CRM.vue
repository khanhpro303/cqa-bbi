<template>
  <div>
    <div class="d-flex align-center flex-wrap ga-2 mb-6">
      <h1 class="text-h5 font-weight-bold">{{ $t('nav_crm') }}</h1>
      <v-spacer class="d-none d-sm-block" />
      
      <!-- Action buttons depending on active tab -->
      <template v-if="canEditCRM && currentTab === 'campaigns'">
        <v-btn
          color="primary"
          prepend-icon="mdi-bullhorn-outline"
          @click="startCreateCampaign"
        >
          {{ $t('campaign_create') }}
        </v-btn>
      </template>
      <template v-else-if="canEditCRM && currentTab === 'groups'">
        <v-btn
          v-if="isOwnerOrAdmin"
          ref="managedGroupsBulkButton"
          color="indigo"
          variant="tonal"
          prepend-icon="mdi-playlist-check"
          class="text-none"
          data-testid="open-managed-groups"
          aria-haspopup="dialog"
          @click="openManagedGroupsDialog($event)"
        >
          {{ t('crm_managed_groups_action') }}
        </v-btn>
        <v-btn color="primary" prepend-icon="mdi-plus-box" @click="openCreateGroupDialog()">
          Thêm nhóm mới
        </v-btn>
      </template>
      <v-btn v-else-if="canEditCRM && currentTab !== 'order_tracking' && currentTab !== 'promotions'" color="teal" prepend-icon="mdi-account-plus" @click="openInviteDialog">
        Tạo mã kích hoạt khách
      </v-btn>
    </div>

    <!-- Navigation Tabs -->
    <v-tabs v-model="currentTab" color="primary" class="mb-4" show-arrows>
      <v-tab v-if="canViewCRM" value="groups">
        <v-icon start>mdi-account-group</v-icon>
        {{ $t('crm_groups') }}
      </v-tab>
      <v-tab v-if="canViewCRM" value="customers">
        <v-icon start>mdi-account-check</v-icon>
        {{ $t('crm_customers') }}
      </v-tab>
      <v-tab v-if="canViewCRM" value="cloudify_customers">
        <v-icon start>mdi-database-outline</v-icon>
        {{ $t('crm_cloudify_customers') }}
      </v-tab>
      <v-tab v-if="canViewOrders" value="order_tracking">
        <v-icon start>mdi-package-variant-closed-check</v-icon>
        {{ $t('crm_order_tracking') }}
      </v-tab>
      <v-tab v-if="canViewCRM" value="approvals">
        <v-icon start>mdi-account-clock</v-icon>
        {{ $t('crm_approvals') }}
        <v-chip v-if="pendingApprovalCount > 0" color="error" size="x-small" class="ml-2 font-weight-bold">
          {{ pendingApprovalCount }}
        </v-chip>
      </v-tab>
      <v-tab v-if="canViewCRM" value="promotions">
        <v-icon start>mdi-ticket-percent-outline</v-icon>
        {{ $t('crm_promotions') }}
      </v-tab>
      <v-tab v-if="canViewCRM" value="campaigns">
        <v-icon start>mdi-bullhorn-outline</v-icon>
        {{ $t('crm_campaigns') }}
      </v-tab>
    </v-tabs>

    <!-- Tab Contents -->
    <v-window v-model="currentTab">
      
      <!-- TAB 1: CRM GROUPS (GMF) -->
      <v-window-item v-if="canViewCRM" value="groups" class="pt-2">
        <v-card v-if="showPersonalRoster" :loading="loadingPersonalRoster" class="personal-roster-card mb-4">
          <div class="personal-roster-header">
            <div class="personal-roster-heading">
              <div class="personal-roster-icon" aria-hidden="true">
                <v-icon color="primary" size="18">mdi-account-group-outline</v-icon>
              </div>
              <div class="personal-roster-title-wrap">
                <h2 class="personal-roster-title">Nhóm Zalo cá nhân chưa gắn mã khách</h2>
                <v-chip
                  v-if="!loadingPersonalRoster && !personalRosterError"
                  size="small"
                  :color="personalRosterGroups.length ? 'primary' : (personalRosterSearch ? 'grey' : 'success')"
                  variant="tonal"
                  class="personal-roster-count font-weight-bold"
                >
                  {{ personalRosterGroups.length }}
                </v-chip>
              </div>
            </div>

            <div class="personal-roster-controls">
              <v-text-field
                v-model="personalRosterSearch"
                placeholder="Tìm theo tên hoặc ID nhóm"
                aria-label="Tìm theo tên hoặc ID nhóm"
                prepend-inner-icon="mdi-magnify"
                variant="outlined"
                density="compact"
                single-line
                clearable
                hide-details
                maxlength="128"
                class="personal-roster-search"
              />
              <v-btn
                size="small"
                color="primary"
                variant="tonal"
                prepend-icon="mdi-playlist-check"
                class="flex-shrink-0"
                data-testid="crm-open-bulk-link"
                @click="openBulkLink"
              >
                Gắn mã hàng loạt
              </v-btn>
              <v-btn
                :icon="personalRosterExpanded ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                size="small"
                variant="text"
                density="comfortable"
                color="medium-emphasis"
                class="flex-shrink-0"
                :aria-expanded="personalRosterExpanded"
                :aria-label="personalRosterExpanded ? 'Thu gọn danh sách' : 'Mở rộng danh sách'"
                @click="personalRosterExpanded = !personalRosterExpanded"
              />
            </div>
          </div>

          <div v-show="personalRosterExpanded">
            <v-divider />

            <div v-if="personalRosterError" class="personal-roster-state personal-roster-state--error" role="alert">
              <v-icon size="18" color="error" class="flex-shrink-0">mdi-alert-circle-outline</v-icon>
              <span>Không thể tải danh sách nhóm Zalo cá nhân.</span>
            </div>

            <div v-else-if="loadingPersonalRoster && personalRosterGroups.length === 0" class="personal-roster-state">
              <v-progress-circular indeterminate size="18" width="2" color="primary" class="flex-shrink-0" />
              <span>Đang tải danh sách nhóm Zalo cá nhân...</span>
            </div>

            <div v-else-if="!loadingPersonalRoster && personalRosterGroups.length === 0" class="personal-roster-state">
              <v-icon
                size="18"
                :color="personalRosterSearch ? 'medium-emphasis' : 'success'"
                class="flex-shrink-0"
              >
                {{ personalRosterSearch ? 'mdi-magnify-close' : 'mdi-check-circle-outline' }}
              </v-icon>
              <span>
                {{ personalRosterSearch ? 'Không tìm thấy nhóm phù hợp.' : 'Chưa có nhóm Zalo cá nhân cần gắn mã khách.' }}
              </span>
            </div>

            <v-list
              v-else-if="personalRosterGroups.length"
              density="compact"
              prepend-gap="12"
              class="personal-roster-list py-0"
            >
              <v-list-item
                v-for="group in personalRosterGroups"
                :key="group.zalo_group_id"
                :title="group.name"
                :subtitle="group.channel_name"
                class="personal-roster-item"
              >
                <template #prepend>
                  <div class="personal-roster-avatar" aria-hidden="true">
                    <v-icon size="16" color="primary">mdi-message-text-outline</v-icon>
                  </div>
                </template>
                <template #title>
                  <span class="personal-roster-item-name" :title="group.name">{{ group.name }}</span>
                </template>
                <template #subtitle>
                  <div class="personal-roster-meta">
                    <span v-if="group.channel_name" class="personal-roster-channel" :title="group.channel_name">
                      <v-icon size="13" class="personal-roster-meta-icon">mdi-account-outline</v-icon>
                      <span class="text-truncate">{{ group.channel_name }}</span>
                    </span>
                    <span v-if="group.channel_name" class="personal-roster-meta-sep" aria-hidden="true">·</span>
                    <code class="personal-roster-id" :title="`ID nhóm: ${group.zalo_group_id}`">ID: {{ group.zalo_group_id }}</code>
                  </div>
                </template>
                <template #append>
                  <v-btn
                    variant="tonal"
                    color="primary"
                    size="small"
                    prepend-icon="mdi-tag-plus-outline"
                    class="personal-roster-action text-none font-weight-medium"
                    :aria-label="`Phân loại nhóm ${group.name}`"
                    @click="openCreateGroupDialog(group)"
                  >
                    Phân loại nhóm
                  </v-btn>
                </template>
              </v-list-item>
            </v-list>

            <template v-if="personalRosterGroups.length === 50">
              <v-divider />
              <div class="personal-roster-footer">
                <v-icon size="15" class="flex-shrink-0">mdi-information-outline</v-icon>
                <span>Hiển thị tối đa 50 nhóm. Tìm theo tên hoặc ID để xem nhóm khác.</span>
              </div>
            </template>
          </div>
        </v-card>
        <v-card :loading="loadingGroups">
          <div class="d-flex align-center flex-wrap ga-3 px-3 pt-3">
            <div class="d-flex flex-wrap ga-2" role="group" aria-label="Trạng thái nhóm CRM">
              <v-btn
                size="small"
                variant="outlined"
                active-color="primary"
                prepend-icon="mdi-account-group"
                :active="groupView === 'active'"
                :aria-pressed="groupView === 'active'"
                @click="groupView = 'active'"
              >
                Đang hoạt động
              </v-btn>
              <v-btn
                size="small"
                variant="outlined"
                active-color="primary"
                prepend-icon="mdi-archive-outline"
                :active="groupView === 'archived'"
                :aria-pressed="groupView === 'archived'"
                @click="groupView = 'archived'"
              >
                Đã lưu trữ
              </v-btn>
            </div>
            <span v-if="groupView === 'archived'" class="text-caption text-grey-darken-1">
              Nhóm đã lưu trữ: bot không trả lời, lịch gửi chiến dịch tạm dừng. Thành viên, cấu hình và lịch sử chat, đơn hàng vẫn được giữ.
            </span>
          </div>
          <div class="crm-groups-table-container">
            <v-table density="compact" class="crm-groups-table">
              <thead>
                <tr>
                  <th scope="col" class="crm-col-name">Tên nhóm</th>
                  <th scope="col" class="crm-col-desc">Mô tả</th>
                  <th scope="col" class="crm-col-members">Thành viên</th>
                  <th scope="col" class="crm-col-date">{{ groupView === 'archived' ? 'Ngày lưu trữ' : 'Ngày tạo' }}</th>
                  <th scope="col" class="crm-col-actions text-right">Hành động</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="g in tableGroups" :key="g.id">
                  <td class="crm-col-name py-2">
                    <div class="crm-group-title-row">
                      <span class="font-weight-bold text-primary crm-group-name text-truncate" :title="g.name">{{ g.name }}</span>
                      <v-chip v-if="g.zalo_group_id" size="x-small" color="success" class="font-weight-bold flex-shrink-0" variant="flat"
                        role="img" :aria-label="isPersonalZaloGroup(g) ? 'Đã liên kết Zalo cá nhân' : 'Đã liên kết Zalo GMF'">
                        <v-icon size="12">mdi-message-text-outline</v-icon>
                        <span class="crm-group-zalo-label ms-1">{{ isPersonalZaloGroup(g) ? 'Zalo cá nhân' : 'Zalo GMF' }}</span>
                      </v-chip>
                      <v-chip v-if="g.channel" size="x-small" color="blue-grey" class="font-weight-bold crm-group-account" variant="outlined" :title="g.channel.name">
                        <span class="text-truncate">{{ isPersonalZaloGroup(g) ? g.channel.name : `OA: ${g.channel.name}` }}</span>
                      </v-chip>
                      <v-chip
                        v-if="g.needs_management"
                        size="x-small"
                        :color="g.needs_management_explicit ? 'primary' : 'deep-purple'"
                        variant="tonal"
                        prepend-icon="mdi-briefcase-account-outline"
                        class="font-weight-bold flex-shrink-0"
                        :title="t(g.needs_management_explicit ? 'crm_managed_group_direct_hint' : 'crm_managed_group_inherited_hint')"
                        :aria-label="`${t('kiotviet_needs_management')}: ${t(g.needs_management_explicit ? 'crm_managed_groups_direct' : 'crm_managed_groups_inherited')}`"
                      >
                        {{ t('kiotviet_needs_management') }}
                        <span v-if="!g.needs_management_explicit" class="ms-1">· {{ t('crm_managed_groups_inherited') }}</span>
                      </v-chip>
                      <v-dialog v-if="groupCodes(g).length" max-width="440" scrollable :aria-labelledby="`crm-group-codes-${g.id}`">
                        <template #activator="{ props: activatorProps }">
                          <v-btn v-bind="activatorProps" size="x-small" color="indigo" variant="tonal" rounded="pill"
                            class="crm-group-codes text-none"
                            :aria-label="`Xem ${groupCodes(g).length} mã khách hàng của ${g.name}`">
                            <span class="crm-group-code-preview text-truncate">{{ groupCodes(g)[0] }}</span>
                            <span v-if="groupCodes(g).length > 1" class="ms-1 font-weight-bold">+{{ groupCodes(g).length - 1 }}</span>
                          </v-btn>
                        </template>
                        <template #default="{ isActive }">
                          <v-card>
                            <v-card-title :id="`crm-group-codes-${g.id}`">Mã khách hàng</v-card-title>
                            <v-card-text tabindex="0">
                              <p class="mb-2 font-weight-medium">{{ g.name }}</p>
                              <ul class="crm-group-code-list ps-4">
                                <li v-for="code in groupCodes(g)" :key="code">{{ code }}</li>
                              </ul>
                            </v-card-text>
                            <v-card-actions class="justify-end">
                              <v-btn @click="isActive.value = false">Đóng</v-btn>
                            </v-card-actions>
                          </v-card>
                        </template>
                      </v-dialog>
                      <v-chip v-else-if="g.bot_internal" size="x-small" color="orange-darken-2" variant="tonal" prepend-icon="mdi-shield-account">
                        Nội bộ
                      </v-chip>
                      <v-chip v-else size="x-small" color="grey-darken-1" variant="tonal" prepend-icon="mdi-robot-off-outline">
                        Chưa phân loại · Bot tắt
                      </v-chip>
                    </div>
                  </td>
                  <td class="crm-col-desc text-body-2 text-grey-darken-1 py-2">
                    <div class="crm-desc-text" :title="g.description || undefined">
                      {{ g.description || '—' }}
                    </div>
                  </td>
                  <td class="crm-col-members py-2">
                    <div v-if="isPersonalZaloGroup(g) && groupView === 'active'" class="d-flex flex-nowrap ga-1 align-center">
                      <v-btn
                        size="small"
                        :color="personalMemberCountColor(g.id)"
                        variant="tonal"
                        class="crm-personal-member-button text-none"
                        :loading="personalMemberCountLoading(g.id)"
                        :disabled="personalMemberCountLoading(g.id)"
                        :aria-label="personalMemberCountLabel(g)"
                        :title="personalMemberCountLabel(g)"
                        aria-haspopup="dialog"
                        @click="openPersonalMembersDialog(g, $event)"
                      >
                        <v-icon start size="15">mdi-account-group-outline</v-icon>
                        <span v-if="personalMemberCounts[g.id]?.total !== null && personalMemberCounts[g.id]?.total !== undefined">
                          {{ personalMemberCounts[g.id].total }} thành viên
                        </span>
                        <span v-else-if="personalMemberCounts[g.id]?.status === 'unavailable'">Chưa lấy được</span>
                        <span v-else>Đang tải</span>
                        <v-icon v-if="personalMemberCounts[g.id]?.status === 'stale'" end size="14">mdi-clock-alert-outline</v-icon>
                      </v-btn>
                    </div>
                    <div v-else-if="isPersonalZaloGroup(g)" class="d-flex flex-nowrap ga-1 align-center">
                      <v-chip
                        size="small"
                        color="grey"
                        variant="tonal"
                        :aria-label="`Dữ liệu thành viên ngừng đồng bộ khi nhóm ${g.name} được lưu trữ`"
                      >
                        <v-icon start size="14">mdi-archive-outline</v-icon>
                        Không đồng bộ
                      </v-chip>
                    </div>
                    <div v-else class="d-flex flex-nowrap ga-1 align-center">
                      <v-chip
                        size="small"
                        color="blue"
                        variant="tonal"
                        class="crm-member-chip"
                        :title="`${g.employees ? g.employees.length : 0} Nhân viên`"
                        :aria-label="`${g.employees ? g.employees.length : 0} Nhân viên`"
                      >
                        <v-icon start size="14">mdi-badge-account-outline</v-icon>
                        <span>{{ g.employees ? g.employees.length : 0 }}&nbsp;</span>
                        <span class="crm-member-label-full">Nhân viên</span>
                        <span class="crm-member-label-short">NV</span>
                      </v-chip>
                      <v-chip
                        size="small"
                        color="teal"
                        variant="tonal"
                        class="crm-member-chip"
                        :title="`${g.customers ? g.customers.length : 0} Khách hàng`"
                        :aria-label="`${g.customers ? g.customers.length : 0} Khách hàng`"
                      >
                        <v-icon start size="14">mdi-account-star-outline</v-icon>
                        <span>{{ g.customers ? g.customers.length : 0 }}&nbsp;</span>
                        <span class="crm-member-label-full">Khách hàng</span>
                        <span class="crm-member-label-short">KH</span>
                      </v-chip>
                    </div>
                  </td>
                  <td class="crm-col-date text-caption py-2">{{ new Date(groupView === 'archived' && g.archived_at ? g.archived_at : g.created_at).toLocaleDateString() }}</td>
                  <td class="crm-col-actions py-2">
                    <div v-if="groupView === 'archived'" class="crm-group-actions d-flex align-center justify-end flex-nowrap ga-1">
                      <v-btn icon="mdi-archive-arrow-up-outline" size="small" density="comfortable" variant="text" color="success" :loading="groupBusyId === g.id" @click="restoreGroup(g)" title="Khôi phục nhóm" />
                      <v-btn v-if="isOwner" icon="mdi-delete-forever" size="small" density="comfortable" variant="text" color="error" @click="openPurgeDialog(g)" title="Xoá vĩnh viễn" />
                    </div>
                    <div v-else class="crm-group-actions d-flex align-center justify-end flex-nowrap ga-1">
                      <v-btn v-if="!isPersonalZaloGroup(g) && g.zalo_group_link" icon="mdi-qrcode" size="small" density="comfortable" variant="text" color="success" @click="showGroupQR(g)" title="QR / Link nhóm Zalo" />
                      <v-btn v-if="!isPersonalZaloGroup(g)" icon="mdi-account-cog" size="small" density="comfortable" variant="text" color="teal" @click="openManageMembersDialog(g)" title="Quản lý thành viên" />
                      <v-btn
                        v-if="canEditCRM && isOwnerOrAdmin && (g.zalo_group_id || g.needs_management_explicit)"
                        :icon="g.needs_management_explicit ? 'mdi-briefcase-minus-outline' : 'mdi-briefcase-plus-outline'"
                        size="small"
                        density="comfortable"
                        variant="text"
                        :color="g.needs_management_explicit ? 'warning' : 'primary'"
                        :title="t(g.needs_management_explicit ? 'crm_managed_group_quick_remove_action' : 'crm_managed_group_quick_action', { group: g.name })"
                        :aria-label="t(g.needs_management_explicit ? 'crm_managed_group_quick_remove_action' : 'crm_managed_group_quick_action', { group: g.name })"
                        aria-haspopup="dialog"
                        @click="openManagedGroupsDialog($event, g.id)"
                      />
                      <v-btn
                        v-if="g.zalo_group_id && (!g.bot_internal || g.owner_count)"
                        :icon="g.owner_count ? 'mdi-account-tie' : 'mdi-account-tie-outline'"
                        size="small"
                        density="comfortable"
                        variant="text"
                        :color="g.owner_count ? 'primary' : 'grey-darken-1'"
                        :title="g.owner_count ? `Chủ nhóm: ${g.owner_count} người (nhóm nhận đơn không giá)` : 'Chủ nhóm (gửi đơn có giá riêng cho chủ)'"
                        :aria-label="`Chủ nhóm của ${g.name}`"
                        aria-haspopup="dialog"
                        data-testid="crm-group-owners-btn"
                        @click="openOwnersDialog(g)"
                      />
                      <v-btn icon="mdi-shield-lock-outline" size="small" density="comfortable" variant="text" color="indigo" @click="openGroupPermissionsDialog(g)" title="Phân quyền Endpoint & Sơ đồ live" />
                      <v-btn icon="mdi-pencil" size="small" density="comfortable" variant="text" color="blue" @click="openEditGroupDialog(g)" title="Sửa nhóm" />
                      <v-btn v-if="isOwner && g.zalo_group_id && !isPersonalZaloGroup(g)" icon="mdi-broom" size="small" density="comfortable" variant="text" color="orange-darken-2" :loading="clearingSessionId === g.id" @click="clearGroupSession(g)" title="Xoá sạch cache phiên chat của nhóm GMF" />
                      <v-btn icon="mdi-archive-arrow-down-outline" size="small" density="comfortable" variant="text" color="error" :loading="groupBusyId === g.id" @click="archiveGroup(g)" title="Lưu trữ nhóm (thay cho xoá)" />
                    </div>
                  </td>
                </tr>
                <tr v-if="tableGroups.length === 0 && !loadingGroups">
                  <td colspan="5" class="text-center py-8 text-grey text-body-2">
                    <v-icon size="40" color="grey-lighten-1" class="mb-2">mdi-account-group-outline</v-icon>
                    <div>{{ groupView === 'archived' ? 'Chưa có nhóm nào được lưu trữ.' : 'Chưa có nhóm CRM nào được tạo.' }}</div>
                  </td>
                </tr>
              </tbody>
            </v-table>
          </div>
        </v-card>
      </v-window-item>

      <!-- TAB 2: ACTIVE ZALO CUSTOMERS -->
      <v-window-item v-if="canViewCRM" value="customers" class="pt-2">
        <v-card tag="section" :loading="loadingManagedUnverified" class="mb-3" aria-labelledby="crm-managed-unverified-title">
          <div class="d-flex align-center ga-2 px-3 py-2">
            <v-icon size="18" color="primary" class="flex-shrink-0" aria-hidden="true">mdi-account-question-outline</v-icon>
            <h2 id="crm-managed-unverified-title" class="managed-unverified-title">
              {{ t('crm_managed_unverified_title') }}
            </h2>
            <v-chip
              v-if="!loadingManagedUnverified && !managedUnverifiedError"
              size="x-small"
              :color="managedUnverifiedCustomers.length ? 'primary' : undefined"
              variant="tonal"
              class="font-weight-bold flex-shrink-0"
            >
              {{ managedUnverifiedCustomers.length }}
            </v-chip>
          </div>
          <v-divider v-if="managedUnverifiedCustomers.length" />
          <v-list v-if="managedUnverifiedCustomers.length" lines="two" class="py-0">
            <v-list-item v-for="profile in managedUnverifiedCustomers" :key="profile.id" class="py-2">
              <template #prepend>
                <v-avatar size="36" color="warning-lighten-4">
                  <v-icon color="warning-darken-2" size="20">mdi-account-question-outline</v-icon>
                </v-avatar>
              </template>
              <template #title>
                <div class="d-flex align-center flex-wrap ga-1">
                  <span class="font-weight-bold">{{ profile.name || profile.zalo_user_id }}</span>
                  <v-chip color="primary" size="x-small" variant="tonal" prepend-icon="mdi-briefcase-account-outline">
                    {{ t('kiotviet_needs_management') }}
                  </v-chip>
                  <v-chip color="warning" size="x-small" variant="tonal" prepend-icon="mdi-account-alert-outline">
                    {{ t('crm_unverified') }}
                  </v-chip>
                </div>
              </template>
              <template #subtitle>
                <div class="d-flex flex-wrap align-center ga-1 mt-1">
                  <code class="text-caption">{{ profile.zalo_user_id }}</code>
                  <v-chip v-for="group in profile.groups" :key="group.id" size="x-small" color="indigo" variant="outlined">
                    {{ group.name }}
                  </v-chip>
                </div>
              </template>
            </v-list-item>
          </v-list>
          <v-alert v-else-if="managedUnverifiedError && !loadingManagedUnverified" type="error" variant="tonal" density="compact" class="mx-3 mb-3">
            {{ t('crm_managed_unverified_error') }}
          </v-alert>
        </v-card>
        <v-card :loading="loadingCustomers">
          <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
          <v-table density="comfortable">
            <thead>
              <tr>
                <th>Ảnh</th>
                <th>Tên Zalo</th>
                <th>SĐT liên kết</th>
                <th>Mã KH</th>
                <th>Zalo User ID</th>
                <th>Ngày liên kết</th>
                <th>Hành động</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="c in approvedCustomers" :key="c.id">
                <td>
                  <v-avatar size="32" color="teal-lighten-4">
                    <v-img v-if="c.avatar" :src="c.avatar" />
                    <v-icon v-else color="teal" size="20">mdi-account</v-icon>
                  </v-avatar>
                </td>
                <td>
                  <div class="font-weight-bold">{{ c.name }}</div>
                  <div v-if="c.needs_management || c.managed_via_group" class="d-flex flex-wrap align-center ga-1 mt-1">
                    <v-chip
                      color="primary"
                      size="x-small"
                      variant="tonal"
                      prepend-icon="mdi-briefcase-account-outline"
                      :title="c.managed_via_group && !c.needs_management ? t('crm_managed_customer_inherited_hint') : undefined"
                    >
                      {{ t('kiotviet_needs_management') }}
                    </v-chip>
                    <v-chip
                      v-if="c.managed_via_group"
                      color="deep-purple"
                      size="x-small"
                      variant="outlined"
                      :title="t('crm_managed_customer_inherited_hint')"
                    >
                      {{ t('crm_managed_customer_inherited') }}
                    </v-chip>
                    <v-chip v-if="c.kiotviet_branch_id" color="indigo" size="x-small" variant="outlined">
                      {{ t('kiotviet_branch_badge', { name: c.kiotviet_branch_name || c.kiotviet_branch_code || c.kiotviet_branch_id }) }}
                    </v-chip>
                  </div>
                </td>
                <td>{{ c.phone_number || '—' }}</td>
                <td>
                  <v-chip v-for="code in customerCodesOf(c)" :key="code" color="success" size="small" variant="flat" class="font-weight-black mr-1 mb-1">
                    {{ code }}
                  </v-chip>
                </td>
                <td>
                  <code class="text-caption bg-grey-lighten-3 px-1 rounded">{{ c.zalo_user_id }}</code>
                </td>
                <td class="text-caption">{{ new Date(c.updated_at).toLocaleString() }}</td>
                <td>
                  <v-btn
                    v-if="isOwnerOrAdmin && canEditCRM"
                    icon="mdi-store-account-outline"
                    size="small"
                    color="indigo"
                    variant="text"
                    :title="t('kiotviet_customer_action')"
                    :aria-label="t('kiotviet_customer_action')"
                    class="mr-1"
                    @click="openCustomerKiotViet(c)"
                  />
                  <v-btn v-if="authStore.canEdit('crm')" icon="mdi-robot" size="small" color="primary" variant="text" @click="openAIAnalysis(c)" title="Phân tích AI" class="mr-1" />
                  <v-btn icon="mdi-delete" size="small" color="error" variant="text" @click="deleteCustomer(c.id)" title="Xóa khách hàng" />
                </td>
              </tr>
              <tr v-if="approvedCustomers.length === 0 && !loadingCustomers">
                <td colspan="7" class="text-center py-8 text-medium-emphasis text-body-2">
                  <v-icon size="40" color="grey-lighten-1" class="mb-2" aria-hidden="true">mdi-account-off-outline</v-icon>
                  <div>Chưa có khách hàng Zalo nào được kích hoạt.</div>
                </td>
              </tr>
            </tbody>
          </v-table>
          </div>
        </v-card>
      </v-window-item>

      <!-- TAB 2.5: CLOUDIFY CUSTOMERS -->
      <v-window-item v-if="canViewCRM" value="cloudify_customers" class="pt-2">
        <v-card :loading="loadingCloudifyCustomers" class="cloudify-card">
          <div class="cloudify-toolbar">
            <div class="cloudify-toolbar-filters">
              <v-text-field
                v-model="cloudifySearch"
                prepend-inner-icon="mdi-magnify"
                placeholder="Tìm mã KH, tên, SĐT, địa chỉ..."
                aria-label="Tìm kiếm khách hàng Cloudify"
                single-line
                clearable
                hide-details
                variant="outlined"
                density="compact"
                class="cloudify-search"
              />
              <v-select
                v-model="cloudifyStatusFilter"
                :items="cloudifyStatusOptions"
                item-title="title"
                item-value="value"
                aria-label="Lọc theo trạng thái liên kết"
                density="compact"
                variant="outlined"
                hide-details
                class="cloudify-status-filter"
              />
            </div>

            <v-btn
              color="teal"
              prepend-icon="mdi-refresh"
              variant="tonal"
              :loading="loadingCloudifyCustomers"
              class="cloudify-toolbar-btn text-none font-weight-medium"
              @click="fetchCloudifyCustomers"
            >
              Lấy lại dữ liệu
            </v-btn>
          </div>
          <v-divider />

          <div class="cloudify-table-wrap">
            <v-table density="comfortable" hover class="cloudify-table">
              <thead>
                <tr>
                  <th scope="col" class="cloudify-col-code">Mã KH</th>
                  <th scope="col" class="cloudify-col-name">Tên KH</th>
                  <th scope="col" class="cloudify-col-address">Địa chỉ</th>
                  <th scope="col" class="cloudify-col-region">Tỉnh/thành</th>
                  <th scope="col" class="cloudify-col-phone">SĐT Cloudify</th>
                  <th scope="col" class="cloudify-col-phone">SĐT CQA</th>
                  <th scope="col" class="cloudify-col-status">Trạng thái</th>
                  <th scope="col" class="cloudify-col-verify">Verify</th>
                  <th v-if="canEditCRM" scope="col" class="cloudify-col-actions text-right">Hành động</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="c in paginatedCloudifyCustomers" :key="c.customer_code">
                  <td class="cloudify-col-code">
                    <v-chip
                      color="success"
                      size="small"
                      variant="flat"
                      class="cloudify-code-chip font-weight-bold"
                    >
                      {{ c.customer_code }}
                    </v-chip>
                  </td>
                  <td class="cloudify-col-name">
                    <span v-if="c.name" class="font-weight-semibold cloudify-name-text">{{ c.name }}</span>
                    <span v-else class="text-medium-emphasis">—</span>
                  </td>
                  <td class="cloudify-col-address">
                    <div v-if="c.address" class="cloudify-address-text text-medium-emphasis">
                      {{ c.address }}
                    </div>
                    <span v-else class="text-medium-emphasis">—</span>
                  </td>
                  <td class="cloudify-col-region">
                    <v-chip
                      v-if="c.province"
                      size="small"
                      density="comfortable"
                      color="blue-grey"
                      variant="outlined"
                      class="cloudify-region-chip"
                      :title="c.region || undefined"
                    >
                      {{ c.province }}
                    </v-chip>
                    <span v-else class="text-medium-emphasis">—</span>
                  </td>
                  <td class="cloudify-col-phone cloudify-phone-num">
                    <span v-if="c.cloudify_phone">{{ c.cloudify_phone }}</span>
                    <span v-else class="text-medium-emphasis">—</span>
                  </td>
                  <td class="cloudify-col-phone cloudify-phone-num">
                    <span v-if="c.cqa_phone" class="font-weight-semibold text-teal">{{ c.cqa_phone }}</span>
                    <span v-else class="text-medium-emphasis">—</span>
                  </td>
                  <td class="cloudify-col-status">
                    <v-chip
                      v-if="c.zalo_user_id"
                      color="success"
                      size="small"
                      density="comfortable"
                      variant="tonal"
                      class="cloudify-status-chip font-weight-medium"
                    >
                      Đã liên kết
                    </v-chip>
                    <v-chip
                      v-else-if="c.cqa_phone"
                      color="warning"
                      size="small"
                      density="comfortable"
                      variant="tonal"
                      class="cloudify-status-chip font-weight-medium"
                    >
                      Chờ quét QR
                    </v-chip>
                    <v-chip
                      v-else
                      color="grey"
                      size="small"
                      density="comfortable"
                      variant="tonal"
                      class="cloudify-status-chip font-weight-medium"
                    >
                      Chưa thiết lập
                    </v-chip>
                  </td>
                  <td class="cloudify-col-verify">
                    <div v-if="c.verify_token" class="cloudify-verify-wrap">
                      <code class="cloudify-verify-code">verify {{ c.verify_token }}</code>
                      <v-btn
                        icon="mdi-qrcode"
                        size="small"
                        density="comfortable"
                        color="teal"
                        variant="tonal"
                        class="cloudify-qr-btn"
                        aria-label="Xem mã QR kích hoạt"
                        title="Xem mã QR kích hoạt"
                        @click="showCloudifyQR(c)"
                      />
                    </div>
                    <span v-else class="text-medium-emphasis">—</span>
                  </td>
                  <td v-if="canEditCRM" class="cloudify-col-actions text-right">
                    <v-btn
                      size="small"
                      color="teal"
                      variant="tonal"
                      prepend-icon="mdi-cellphone-link"
                      class="cloudify-action-btn text-none font-weight-medium"
                      :aria-label="`${c.cqa_phone ? 'Đổi SĐT' : 'Gán SĐT'} cho ${c.name || c.customer_code}`"
                      @click="openAssignPhoneDialog(c)"
                    >
                      {{ c.cqa_phone ? 'Đổi SĐT' : 'Gán SĐT' }}
                    </v-btn>
                  </td>
                </tr>
                <tr v-if="filteredCloudifyCustomers.length === 0 && !loadingCloudifyCustomers">
                  <td :colspan="canEditCRM ? 9 : 8" class="text-center py-8 text-medium-emphasis text-body-2">
                    <v-icon size="40" color="grey-lighten-1" class="mb-2">mdi-account-search-outline</v-icon>
                    <div>{{ cloudifySearch || cloudifyStatusFilter !== 'all' ? 'Không tìm thấy khách hàng phù hợp.' : 'Chưa có dữ liệu khách hàng Cloudify.' }}</div>
                  </td>
                </tr>
              </tbody>
            </v-table>
          </div>
          <v-divider />
          <div class="cloudify-footer">
            <div class="text-caption text-medium-emphasis">
              <template v-if="filteredCloudifyCustomers.length === 0">
                Hiển thị 0 / {{ cloudifyCustomers.length }} khách hàng
              </template>
              <template v-else-if="cloudifyPageCount > 1">
                Hiển thị {{ cloudifyRangeStart }}–{{ cloudifyRangeEnd }} / {{ filteredCloudifyCustomers.length }} khách hàng
              </template>
              <template v-else>
                Hiển thị {{ paginatedCloudifyCustomers.length }} / {{ filteredCloudifyCustomers.length }} khách hàng
              </template>
            </div>
            <v-pagination
              v-if="cloudifyPageCount > 1"
              v-model="cloudifyPage"
              :length="cloudifyPageCount"
              :total-visible="5"
              density="comfortable"
              size="small"
              active-color="teal"
              class="cloudify-pagination"
            />
          </div>
        </v-card>
      </v-window-item>


      <!-- TAB 3: CUSTOMER APPROVALS -->
      <v-window-item v-if="canViewCRM" value="approvals" class="pt-2">
        <v-card :loading="loadingCustomers" class="mb-6">
          <v-card-title class="text-subtitle-1 font-weight-bold pb-0">Chờ phê duyệt mã khách hàng</v-card-title>
          <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
          <v-table density="comfortable">
            <thead>
              <tr>
                <th>Ảnh</th>
                <th>Tên khách hàng</th>
                <th>SĐT</th>
                <th>Zalo User ID</th>
                <th>Thời gian gửi</th>
                <th>Thao tác</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="c in pendingApprovalCustomers" :key="c.id">
                <td>
                  <v-avatar size="32" color="warning-lighten-4">
                    <v-img v-if="c.avatar" :src="c.avatar" />
                    <v-icon v-else color="warning" size="20">mdi-account</v-icon>
                  </v-avatar>
                </td>
                <td>
                  <div class="font-weight-bold">{{ c.name }}</div>
                </td>
                <td>{{ c.phone_number || '—' }}</td>
                <td>
                  <code class="text-caption bg-grey-lighten-3 px-1 rounded">{{ c.zalo_user_id }}</code>
                </td>
                <td class="text-caption">{{ new Date(c.updated_at).toLocaleString() }}</td>
                <td>
                  <v-btn color="success" size="small" prepend-icon="mdi-check" class="text-none" @click="openApproveDialog(c)">
                    Duyệt & Gán mã
                  </v-btn>
                  <v-btn icon="mdi-delete" size="small" color="error" variant="text" class="ml-2" @click="deleteCustomer(c.id)" />
                </td>
              </tr>
              <tr v-if="pendingApprovalCustomers.length === 0 && !loadingCustomers">
                <td colspan="6" class="text-center py-6 text-grey text-body-2">
                  Không có yêu cầu phê duyệt nào.
                </td>
              </tr>
            </tbody>
          </v-table>
          </div>
        </v-card>

        <v-card :loading="loadingCustomers">
          <v-card-title class="text-subtitle-1 font-weight-bold pb-0">Yêu cầu liên kết chờ quét QR</v-card-title>
          <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
          <v-table density="comfortable">
            <thead>
              <tr>
                <th>Tên khách hàng</th>
                <th>SĐT liên kết</th>
                <th>Mã Verify</th>
                <th>Thời gian tạo</th>
                <th>Thao tác</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="c in pendingVerifyCustomers" :key="c.id">
                <td>
                  <div class="font-weight-bold">{{ c.name }}</div>
                </td>
                <td>{{ c.phone_number || '—' }}</td>
                <td>
                  <v-chip size="small" color="teal" variant="flat" class="font-weight-bold">
                    verify {{ c.verify_token }}
                  </v-chip>
                </td>
                <td class="text-caption">{{ new Date(c.created_at).toLocaleString() }}</td>
                <td>
                  <v-btn icon="mdi-qrcode" size="small" color="teal" variant="text" @click="showPendingQR(c)" title="Xem mã QR" />
                  <v-btn icon="mdi-delete" size="small" color="error" variant="text" class="ml-2" @click="deleteCustomer(c.id)" />
                </td>
              </tr>
              <tr v-if="pendingVerifyCustomers.length === 0 && !loadingCustomers">
                <td colspan="5" class="text-center py-6 text-grey text-body-2">
                  Không có yêu cầu liên kết chờ quét QR nào.
                </td>
              </tr>
            </tbody>
          </v-table>
          </div>
        </v-card>
      </v-window-item>

      <v-window-item v-if="canViewOrders" value="order_tracking" class="pt-2">
        <CRMOrderTracking
          v-if="currentTab === 'order_tracking'"
          :key="tenantId"
          :tenant-id="tenantId"
          :can-attach-evidence="authStore.canEdit('orders')"
        />
      </v-window-item>

      <!-- TAB: B2B PROMOTIONS (Khuyến mãi B2B) -->
      <v-window-item v-if="canViewCRM" value="promotions" class="pt-2">
        <CRMPromotions
          v-if="currentTab === 'promotions'"
          :key="`${tenantId}:${route.query.promotion_source || 'mini_app'}`"
          :tenant-id="tenantId"
          :initial-source="route.query.promotion_source === 'web_dealer' ? 'web_dealer' : 'mini_app'"
          :customer-codes="customerCodes"
          :can-manage="isOwnerOrAdmin"
          :can-view-jobs="authStore.canView('jobs')"
        />
      </v-window-item>

      <!-- TAB 5: CRM CAMPAIGNS (Chiến dịch CRM) -->
      <v-window-item v-if="canViewCRM" value="campaigns" class="pt-2">
        <v-tabs v-model="campaignSubtab" color="primary" class="mb-4">
          <v-tab value="dashboard">
            <v-icon start>mdi-view-dashboard-outline</v-icon>
            Dashboard
          </v-tab>
          <v-tab value="management">
            <v-icon start>mdi-format-list-bulleted</v-icon>
            Quản lý chiến dịch
          </v-tab>
        </v-tabs>

        <v-window v-model="campaignSubtab">
          <v-window-item value="dashboard" class="pt-2">
            <CampaignDashboard ref="campaignDashboardRef" />
          </v-window-item>
          <v-window-item value="management" class="pt-2">
            <CampaignList
              ref="campaignListRef"
              @notify="showSnack"
              @changed="campaignDashboardRef?.reload()"
            />
          </v-window-item>
        </v-window>
      </v-window-item>
    </v-window>

    <!-- Dialog 1: Tạo/Sửa nhóm -->
    <v-dialog v-model="purgeDialog" max-width="520">
      <v-card v-if="purgeTarget">
        <v-card-title class="text-h6">Xoá vĩnh viễn nhóm "{{ purgeTarget.name }}"</v-card-title>
        <v-card-text class="text-body-2">
          <p class="mb-2">Thao tác này xoá hẳn nhóm cùng liên kết thành viên, danh sách mã KH, phân quyền ERP và các lượt gửi chiến dịch của nhóm. Không khôi phục được.</p>
          <p class="mb-2">Lịch sử chat, tóm tắt, hồ sơ khách và đơn hàng vẫn được giữ theo mã KH.</p>
          <v-checkbox
            v-if="purgeTarget.zalo_group_id && !isPersonalZaloGroup(purgeTarget)"
            v-model="purgeDissolveZalo"
            color="error"
            density="compact"
            hide-details
            label="Giải tán luôn nhóm Zalo thật (mọi thành viên bị đưa ra, không hoàn tác được)"
          />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="purgeDialog = false">Huỷ</v-btn>
          <v-btn color="error" variant="flat" :loading="groupBusyId === purgeTarget.id" @click="purgeGroup">Xoá vĩnh viễn</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="groupDialog" max-width="500">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold">
          {{ isEditGroup ? 'Cập nhật nhóm CRM' : selectedRosterGroup ? 'Phân loại nhóm Zalo cá nhân' : 'Tạo nhóm CRM mới' }}
        </v-card-title>
        <v-card-text class="px-6 py-2">
          <v-form ref="groupFormRef">
            <v-select
              v-if="!isEditGroup && !selectedRosterGroup"
              v-model="groupSource"
              :items="groupSourceOptions"
              label="Nguồn nhóm Zalo"
              class="mb-3"
              data-testid="crm-group-source"
            />

            <v-autocomplete
              v-if="!isEditGroup && groupSource === 'personal' && !selectedRosterGroup"
              v-model="personalConversationID"
              v-model:search="personalGroupSearch"
              :items="personalGroupItems"
              :rules="[v => !!v || 'Vui lòng chọn nhóm đã đồng bộ']"
              :loading="loadingPersonalGroups"
              :error-messages="personalGroupLoadError"
              label="Nhóm Zalo cá nhân đã đồng bộ *"
              no-data-text="Không tìm thấy nhóm chưa liên kết"
              no-filter
              class="mb-3"
              data-testid="crm-personal-group-conversation"
              @update:model-value="selectPersonalGroup"
            />

            <v-text-field v-model="groupForm.name" label="Tên nhóm *" :rules="[v => !!v || 'Tên nhóm là bắt buộc']" class="mb-3" />
            <v-textarea v-model="groupForm.description" label="Mô tả nhóm" class="mb-3" rows="3" />

            <v-checkbox
              v-model="groupForm.bot_internal"
              :disabled="editingGroupInternalBlocked"
              label="Nhóm nội bộ"
              hint="Chỉ nhân viên đã xác thực được dùng chatbot trong nhóm này."
              persistent-hint
              class="mb-3"
              data-testid="crm-group-bot-internal"
            />

            <v-alert
              v-if="editingGroupHasCustomerLinks"
              type="info"
              variant="tonal"
              density="compact"
              class="mb-3"
              data-testid="crm-group-internal-members-warning"
            >
              <div>Gỡ toàn bộ khách hàng và chủ nhóm trước khi chuyển sang nhóm nội bộ. Thao tác bên dưới chỉ gỡ liên kết CRM, không mời khách rời nhóm Zalo.</div>
              <div v-for="customer in editingGroupCustomerLinks" :key="customer.id" class="d-flex align-center justify-space-between mt-2">
                <span>{{ customer.name || customer.zalo_user_id || customer.id }}</span>
                <v-btn
                  size="small"
                  variant="tonal"
                  color="warning"
                  :title="`Gỡ liên kết CRM của ${customer.name || customer.id}`"
                  :loading="unlinkingEditingCustomerId === customer.id"
                  @click="unlinkEditingGroupCustomer(customer)"
                >Gỡ liên kết CRM</v-btn>
              </div>
              <div v-if="editingGroupOwnerCount" class="mt-2">Nhóm còn {{ editingGroupOwnerCount }} chủ nhóm. Gỡ trong mục Chủ nhóm trước khi chuyển loại.</div>
            </v-alert>

            <v-alert
              v-if="groupForm.bot_internal && groupForm.customer_codes.length"
              type="warning"
              variant="tonal"
              density="compact"
              class="mb-3"
              data-testid="crm-group-internal-code-warning"
            >
              Các mã khách đang chọn sẽ được gỡ khi lưu nhóm nội bộ.
            </v-alert>

            <!-- Multiple codes mean one customer group serves multiple shops. -->
            <v-autocomplete
              v-model="groupForm.customer_codes"
              :disabled="groupForm.bot_internal"
              :items="customerCodes"
              label="Mã khách hàng phục vụ"
              placeholder="Tìm và chọn 1 hoặc nhiều mã khách hàng..."
              :loading="loadingCodes"
              hint="Để trống nếu nhóm chưa được phân loại."
              persistent-hint
              class="mb-3"
              variant="outlined"
              density="comfortable"
              multiple
              chips
              closable-chips
              no-data-text="Không tìm thấy mã khách hàng nào"
              data-testid="crm-group-customer-codes"
            />
            
            <!-- Zalo OA Account Selector (only for creating new group) -->
            <v-select
              v-if="!isEditGroup && groupSource === 'oa'"
              v-model="groupForm.channel_id"
              :items="zaloOAChannels"
              item-title="name"
              item-value="id"
              label="Tài khoản Zalo OA *"
              :rules="[v => !!v || 'Tài khoản Zalo OA là bắt buộc']"
              class="mb-3"
              @update:model-value="onChannelSelected"
            />

            <!-- GMF Package Selector (only for creating new group) -->
            <v-select
              v-if="!isEditGroup && groupSource === 'oa'"
              v-model="groupForm.asset_id"
              :items="gmfPackages"
              item-title="displayName"
              item-value="asset_id"
              label="Gói dịch vụ Zalo GMF (Tự động chọn nếu trống)"
              :loading="loadingPackages"
              class="mb-3"
              clearable
              hint="Chọn gói để tạo nhóm chat thực tế trên Zalo OA"
              persistent-hint
            />
          </v-form>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" @click="groupDialog = false">Hủy</v-btn>
          <v-btn color="primary" :loading="savingGroup" @click="saveGroup">Lưu lại</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog 2: Quản lý thành viên nhóm (GMF) -->
    <v-dialog v-model="membersDialog" max-width="650">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold d-flex align-center">
          <v-icon start color="primary">mdi-account-multiple-plus</v-icon>
          Thành viên nhóm: <span class="text-primary ml-1">{{ activeGroup?.name }}</span>
        </v-card-title>
        
        <v-card-text class="px-6 py-2">
          <v-tabs v-model="memberTab" color="teal" class="mb-4">
            <v-tab value="employees">Nhân viên phụ trách ({{ activeGroup?.employees?.length || 0 }})</v-tab>
            <v-tab v-if="!activeGroup?.bot_internal" value="customers">Khách hàng thuộc nhóm ({{ loadingLiveMembers ? '...' : liveCustomers.length + crmCustomersWithoutZaloMatch.length }})</v-tab>
            <v-tab v-if="!activeGroup?.bot_internal" value="pending">Chờ duyệt tham gia ({{ loadingPendingInvites ? '...' : pendingInvites.length }})</v-tab>
          </v-tabs>

          <v-window v-model="memberTab">
            <!-- Sub-tab: Nhân viên -->
            <v-window-item value="employees">
              <div class="text-caption font-weight-bold mb-2 text-grey-darken-2">Chọn nhân viên thêm vào nhóm:</div>
              <div class="d-flex align-center ga-2 mb-4">
                <v-autocomplete
                  v-model="selectedEmployeeToAdd"
                  :items="availableEmployees"
                  item-title="name"
                  item-value="id"
                  placeholder="Tìm và chọn nhân viên..."
                  density="comfortable"
                  variant="outlined"
                  hide-details
                  return-object
                  class="flex-grow-1"
                />
                <v-btn color="teal" height="48" :disabled="!selectedEmployeeToAdd" @click="addGroupEmployee">Thêm</v-btn>
              </div>

              <v-list density="compact" max-height="300" class="overflow-y-auto border rounded">
                <v-list-item v-for="emp in activeGroup?.employees" :key="emp.id">
                  <template #prepend>
                    <v-icon color="primary">mdi-account-tie</v-icon>
                  </template>
                  <v-list-item-title class="font-weight-bold">{{ emp.name }}</v-list-item-title>
                  <v-list-item-subtitle>Zalo ID: {{ emp.zalo_user_id }}</v-list-item-subtitle>
                  <template #append>
                    <v-btn icon="mdi-close" size="small" variant="text" color="error" @click="removeGroupEmployee(emp.id)" />
                  </template>
                </v-list-item>
                <div v-if="!activeGroup?.employees?.length" class="text-center py-6 text-grey text-caption">
                  Chưa có nhân viên nào trong nhóm.
                </div>
              </v-list>
            </v-window-item>

            <!-- Sub-tab: Khách hàng -->
            <v-window-item v-if="!activeGroup?.bot_internal" value="customers">
              <div class="text-caption font-weight-bold mb-2 text-grey-darken-2">Chọn khách hàng thêm vào nhóm:</div>
              <div class="d-flex align-center ga-2 mb-4">
                <v-autocomplete
                  v-model="selectedCustomerToAdd"
                  :items="availableCustomers"
                  item-title="name"
                  item-value="id"
                  placeholder="Tìm và chọn khách hàng..."
                  density="comfortable"
                  variant="outlined"
                  hide-details
                  return-object
                  class="flex-grow-1"
                />
                <v-btn color="teal" height="48" :disabled="!selectedCustomerToAdd" @click="addGroupCustomer">Thêm</v-btn>
              </div>

              <!-- Loading spinner -->
              <div v-if="loadingLiveMembers" class="text-center py-6">
                <v-progress-circular indeterminate color="teal" />
                <div class="text-caption text-grey mt-2">Đang tải thành viên từ Zalo...</div>
              </div>

              <v-list v-else density="compact" max-height="300" class="overflow-y-auto border rounded">
                <v-list-item v-for="cust in liveCustomers" :key="cust.zalo_user_id">
                  <template #prepend>
                    <v-avatar size="24" class="mr-2">
                      <v-img v-if="cust.avatar" :src="cust.avatar" />
                      <v-icon v-else color="teal">mdi-account</v-icon>
                    </v-avatar>
                  </template>
                  <v-list-item-title class="font-weight-bold">
                    {{ cust.name }} 
                    <v-chip v-if="cust.customer_code" size="x-small" color="success" class="ml-2">{{ cust.customer_code }}</v-chip>
                    <v-chip v-else size="x-small" color="warning" class="ml-2">Chưa đồng bộ CRM</v-chip>
                  </v-list-item-title>
                  <v-list-item-subtitle>Zalo ID: {{ cust.zalo_user_id }}</v-list-item-subtitle>
                  <template #append>
                    <v-btn
                       v-if="activeGroup?.zalo_group_link"
                       icon="mdi-send"
                       size="small"
                       variant="text"
                       color="teal"
                       class="mr-2"
                       @click="inviteCustomerToZaloGroup(cust.id)"
                       :disabled="!cust.id"
                       title="Gửi tin nhắn mời vào nhóm Zalo"
                    />
                    <v-btn icon="mdi-close" size="small" variant="text" color="error" @click="removeGroupCustomer(cust.id, cust.zalo_user_id)" />
                  </template>
                </v-list-item>
                <v-list-item v-for="cust in crmCustomersWithoutZaloMatch" :key="cust.id">
                  <v-list-item-title class="font-weight-bold">
                    {{ cust.name }}
                    <v-chip size="x-small" color="teal" class="ml-2">Đã thêm vào CRM</v-chip>
                  </v-list-item-title>
                  <template #append>
                    <v-btn
                      v-if="activeGroup?.zalo_group_link && cust.zalo_user_id"
                      icon="mdi-send"
                      size="small"
                      variant="text"
                      color="teal"
                      @click="inviteCustomerToZaloGroup(cust.id)"
                      title="Gửi tin nhắn mời vào nhóm Zalo"
                    />
                  </template>
                </v-list-item>
                <div v-if="!liveCustomers.length && !crmCustomersWithoutZaloMatch.length" class="text-center py-6 text-grey text-caption">
                  Chưa có khách hàng nào trong nhóm.
                </div>
              </v-list>
            </v-window-item>

            <!-- Sub-tab: Chờ duyệt tham gia -->
            <v-window-item v-if="!activeGroup?.bot_internal" value="pending">
              <!-- Loading spinner -->
              <div v-if="loadingPendingInvites" class="text-center py-6">
                <v-progress-circular indeterminate color="warning" />
                <div class="text-caption text-grey mt-2">Đang tải danh sách chờ duyệt từ Zalo...</div>
              </div>

              <div v-else>
                <v-list density="compact" max-height="300" class="overflow-y-auto border rounded">
                  <v-list-item v-for="invitee in pendingInvites" :key="invitee.user_id">
                    <template #prepend>
                      <v-avatar size="24" class="mr-2" color="amber-lighten-4">
                        <v-icon color="amber-darken-2" size="16">mdi-account-clock</v-icon>
                      </v-avatar>
                    </template>
                    <v-list-item-title class="font-weight-bold text-warning-darken-2">
                      {{ invitee.name }}
                    </v-list-item-title>
                    <v-list-item-subtitle>Zalo ID: {{ invitee.user_id }}</v-list-item-subtitle>
                    <template #append>
                      <v-btn
                        color="success"
                        size="small"
                        variant="flat"
                        class="text-none font-weight-bold mr-2 px-2"
                        prepend-icon="mdi-check"
                        :loading="processingInvite === invitee.user_id + '_accept'"
                        :disabled="!!processingInvite"
                        @click="acceptGroupInvite(invitee.user_id)"
                      >
                        Đồng ý
                      </v-btn>
                      <v-btn
                        color="error"
                        size="small"
                        variant="flat"
                        class="text-none font-weight-bold px-2"
                        prepend-icon="mdi-close"
                        :loading="processingInvite === invitee.user_id + '_reject'"
                        :disabled="!!processingInvite"
                        @click="rejectGroupInvite(invitee.user_id)"
                      >
                        Từ chối
                      </v-btn>
                    </template>
                  </v-list-item>
                  <div v-if="!pendingInvites.length" class="text-center py-6 text-grey text-caption">
                    Không có yêu cầu tham gia nào đang chờ duyệt.
                  </div>
                </v-list>
              </div>
            </v-window-item>
          </v-window>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn color="teal" @click="membersDialog = false">Đóng</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog: Thành viên nhóm Zalo cá nhân (chỉ đọc) -->
    <v-dialog v-model="personalMembersDialog" max-width="680" scrollable aria-labelledby="personal-zalo-members-title">
      <v-card>
        <v-card-title id="personal-zalo-members-title" class="px-6 pt-6 pb-2 font-weight-bold d-flex align-center">
          <v-icon start color="primary">mdi-account-group-outline</v-icon>
          Thành viên Zalo: <span class="text-primary ml-1">{{ activePersonalGroup?.name }}</span>
        </v-card-title>
        <v-card-text class="px-6 py-3">
          <div v-if="loadingPersonalMembers" class="text-center py-8" role="status">
            <v-progress-circular indeterminate color="primary" />
            <div class="text-caption text-grey mt-2">Đang đối chiếu thành viên với CRM...</div>
          </div>
          <template v-else-if="personalMembersDetail">
            <v-alert
              v-if="personalMembersDetail.status === 'partial'"
              type="warning"
              variant="tonal"
              density="compact"
              class="mb-4"
            >
              {{ personalMembersDetail.members.length
                ? 'Zalo chỉ trả một phần danh sách. Các số nhận diện bên dưới được tính trên phần đã đọc được.'
                : 'Chưa tải đủ danh sách thành viên để nhận diện nhân viên và khách hàng.' }}
            </v-alert>
            <v-alert
              v-else-if="personalMembersDetail.status === 'stale'"
              type="warning"
              variant="tonal"
              density="compact"
              class="mb-4"
            >
              Đây là tổng gần nhất. Cần tài khoản Zalo kết nối lại để tải danh sách và nhận diện từng người.
            </v-alert>
            <v-alert
              v-else-if="personalMembersDetail.status === 'unavailable'"
              type="info"
              variant="tonal"
              density="compact"
              class="mb-4"
            >
              Chưa lấy được dữ liệu thành viên từ tài khoản Zalo đang liên kết.
            </v-alert>

            <div class="personal-member-summary mb-4">
              <v-chip color="indigo" variant="tonal">
                <v-icon start>mdi-account-group-outline</v-icon>
                {{ personalMembersDetail.total ?? '—' }} Tổng
              </v-chip>
              <template v-if="personalMembersDetail.status === 'ready' || (personalMembersDetail.status === 'partial' && personalMembersDetail.members.length > 0)">
                <v-chip color="blue" variant="tonal">
                  <v-icon start>mdi-badge-account-outline</v-icon>
                  {{ personalMembersDetail.staff_count }} Nhân viên
                </v-chip>
                <v-chip color="teal" variant="tonal">
                  <v-icon start>mdi-account-star-outline</v-icon>
                  {{ personalMembersDetail.customer_count }} Khách hàng
                </v-chip>
                <v-chip color="grey-darken-1" variant="tonal">
                  <v-icon start>mdi-account-question-outline</v-icon>
                  {{ personalMembersDetail.unverified_count }} Chưa xác minh
                </v-chip>
              </template>
            </div>

            <v-list
              v-if="(personalMembersDetail.status === 'ready' || personalMembersDetail.status === 'partial') && personalMembersDetail.members.length"
              density="compact"
              max-height="380"
              class="overflow-y-auto border rounded"
              aria-label="Danh sách thành viên Zalo đã đọc được"
            >
              <v-list-item v-for="member in personalMembersDetail.members" :key="member.id">
                <template #prepend>
                  <v-avatar size="32" aria-hidden="true">
                    <v-img v-if="member.role === 'staff' && member.avatar" :src="member.avatar" alt="" cover referrerpolicy="no-referrer">
                      <template #error>
                        <div class="d-flex align-center justify-center fill-height">
                          <v-icon color="blue">mdi-badge-account-outline</v-icon>
                        </div>
                      </template>
                    </v-img>
                    <v-icon v-else :color="personalMemberRoleColor(member.role)">{{ personalMemberRoleIcon(member.role) }}</v-icon>
                  </v-avatar>
                </template>
                <v-list-item-title class="font-weight-medium">{{ member.name || 'Chưa có tên Zalo' }}</v-list-item-title>
                <template #append>
                  <v-chip size="x-small" :color="personalMemberRoleColor(member.role)" variant="tonal">
                    {{ personalMemberRoleLabel(member.role) }}
                  </v-chip>
                </template>
              </v-list-item>
            </v-list>
            <div
              v-else-if="personalMembersDetail.status === 'ready' || personalMembersDetail.status === 'partial'"
              class="text-center py-6 text-grey text-caption"
            >
              Chưa có hồ sơ thành viên nào để hiển thị.
            </div>
            <div v-if="personalMembersDetail.captured_at" class="text-caption text-grey mt-3">
              Cập nhật: {{ new Date(personalMembersDetail.captured_at).toLocaleString() }}
            </div>
          </template>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn color="primary" @click="closePersonalMembersDialog">Đóng</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog 3: Tạo mã kích hoạt khách mới -->
    <v-dialog v-model="inviteDialog" max-width="450">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold">Tạo mã kích hoạt khách hàng</v-card-title>
        <v-card-text class="px-6 py-2">
          <v-form ref="inviteFormRef">
            <v-text-field v-model="inviteForm.name" label="Tên khách hàng gợi nhớ *" :rules="[v => !!v || 'Bắt buộc nhập']" class="mb-3" />
            <v-text-field v-model="inviteForm.phone_number" label="Số điện thoại liên kết" hint="Ví dụ: 0987654321" persistent-hint class="mb-3" />
            
            <!-- Zalo OA Selector Dropdown for Invite -->
            <v-select
              v-model="inviteForm.channel"
              :items="zaloOAChannels"
              item-title="name"
              item-value="id"
              return-object
              label="Chọn Zalo OA nhận xác thực *"
              :rules="[v => !!v || 'Vui lòng chọn Zalo OA']"
              variant="outlined"
              density="comfortable"
              hide-details
            />
          </v-form>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" @click="inviteDialog = false">Hủy</v-btn>
          <v-btn color="teal" :loading="creatingInvite" @click="createInvite">Tạo mã liên kết</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog 4: Duyệt & Gán mã khách hàng -->
    <v-dialog v-model="approveDialog" max-width="480">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold">Phê duyệt & Phân mã khách hàng</v-card-title>
        <v-card-text class="px-6 py-2">
          <div class="d-flex align-center bg-grey-lighten-4 pa-3 rounded mb-4">
            <v-avatar size="40" class="mr-3">
              <v-img v-if="customerToApprove?.avatar" :src="customerToApprove.avatar" />
              <v-icon v-else color="teal">mdi-account</v-icon>
            </v-avatar>
            <div>
              <div class="font-weight-bold">{{ customerToApprove?.name }}</div>
              <div class="text-caption text-grey">Zalo ID: {{ customerToApprove?.zalo_user_id }}</div>
            </div>
          </div>

          <v-form ref="approveFormRef">
            <!-- Searchable Dropdown for Postgres ma_khach_hang. Multiple →
                 khách làm chủ nhiều cửa hàng (nhiều mã KH), quản lý chung. -->
            <v-autocomplete
              v-model="approveForm.customer_codes"
              :items="customerCodes"
              label="Chọn mã khách hàng (Từ Cloudify) *"
              placeholder="Chọn 1 hoặc nhiều mã (chủ nhiều cửa hàng)..."
              :rules="[v => (Array.isArray(v) && v.length > 0) || 'Vui lòng chọn ít nhất 1 mã khách hàng']"
              :loading="loadingCodes"
              class="mb-4"
              variant="outlined"
              multiple
              chips
              closable-chips
              no-data-text="Không tìm thấy mã khách hàng nào"
            />

            <!-- Select groups to add customer to -->
            <v-select
              v-model="approveForm.group_ids"
              :items="approvableCustomerGroups"
              item-title="name"
              item-value="id"
              label="Gán vào các nhóm CRM (Tùy chọn)"
              multiple
              chips
              variant="outlined"
              density="comfortable"
            />
          </v-form>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" @click="approveDialog = false">Hủy</v-btn>
          <v-btn color="success" :loading="approvingCustomer" @click="approveCustomer">Xác nhận duyệt</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog 4.5: Gán SĐT thủ công -->
    <v-dialog v-model="assignPhoneDialog" max-width="480">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold text-h6 d-flex align-center">
          <span>Gán số điện thoại khách hàng</span>
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" density="comfortable" aria-label="Đóng" @click="assignPhoneDialog = false" />
        </v-card-title>
        <v-card-text class="px-6 py-2">
          <div class="assign-customer-banner pa-3 rounded-lg mb-4">
            <div class="text-caption text-medium-emphasis mb-1">Khách hàng:</div>
            <div class="font-weight-bold text-primary">
              {{ assignForm.name ? `${assignForm.name} (${assignForm.customer_code})` : assignForm.customer_code }}
            </div>
          </div>
          <v-form ref="assignFormRef" @submit.prevent="assignCustomerPhone">
            <v-text-field
              v-model="assignForm.phone_number"
              label="Số điện thoại liên kết (CQA) *"
              hint="Ví dụ: 0987654321"
              persistent-hint
              :rules="[v => !!(v && v.trim()) || 'Vui lòng nhập số điện thoại', v => /^[0-9]{9,11}$/.test((v || '').trim()) || 'Số điện thoại không hợp lệ']"
              variant="outlined"
              density="comfortable"
            />
          </v-form>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn variant="text" class="text-none font-weight-medium" @click="assignPhoneDialog = false">Hủy</v-btn>
          <v-btn color="teal" variant="flat" class="text-none font-weight-medium px-4" :loading="assigningPhone" @click="assignCustomerPhone">Xác nhận</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>


    <!-- Dialog 5: QR Code hiển thị mã verify cho khách hàng -->
    <v-dialog v-model="qrDialog" max-width="460">
      <v-card class="text-center">
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold text-h6 justify-center">QR kích hoạt khách hàng</v-card-title>
        <v-card-text class="px-6 py-2">
          <div class="text-body-1 font-weight-bold mb-1 text-teal">{{ activeInvite?.name }}</div>
          <div class="text-caption text-grey-darken-1 mb-4">
            Khách hàng quét mã QR dưới đây bằng app Zalo để nhắn tin cú pháp kích hoạt.
          </div>

          <!-- Zalo OA Selector Dropdown -->
          <v-select
            v-model="selectedQrOA"
            :items="zaloOAChannels"
            item-title="name"
            item-value="id"
            return-object
            label="Chọn Zalo OA nhận xác thực *"
            density="compact"
            variant="outlined"
            class="mb-4 text-left"
            hide-details
          />

          <!-- QR code container -->
          <div class="d-flex justify-center mb-4">
            <v-card variant="outlined" class="pa-2" style="border-color: #008fe5 !important;">
              <v-img
                v-if="selectedQrOA"
                :src="`https://api.qrserver.com/v1/create-qr-code/?size=200x200&data=${encodeURIComponent('https://zalo.me/' + selectedQrOA.external_id)}`"
                width="200"
                height="200"
              />
              <div v-else class="pa-6 text-caption text-grey">Chưa cấu hình Zalo OA hoạt động</div>
            </v-card>
          </div>

          <!-- Instruction code card -->
          <v-card color="teal-lighten-5" class="pa-4 mb-4" variant="flat">
            <div class="text-caption text-grey-darken-2 mb-1">Cú pháp tin nhắn gửi OA:</div>
            <div class="text-h5 font-weight-black text-teal" style="letter-spacing: 1px;">
              verify {{ activeInvite?.verify_token }}
            </div>
          </v-card>

          <v-divider class="mb-4" />

          <div class="text-left text-body-2">
            <div class="font-weight-bold mb-1">Hướng dẫn cho khách hàng:</div>
            <ol class="pl-4">
              <li class="mb-1">Quét mã QR bằng ứng dụng Zalo để vào mục chat với OA.</li>
              <li class="mb-1">Nhắn đúng cú pháp: <strong>verify {{ activeInvite?.verify_token }}</strong> và gửi đi.</li>
              <li>Tài khoản sẽ được gửi yêu cầu xác thực tự động về hệ thống CQA.</li>
            </ol>
          </div>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2 justify-center">
          <v-btn color="teal" variant="flat" class="px-6 text-none font-weight-medium" @click="qrDialog = false; fetchCustomers()">Hoàn tất</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog 6: QR Code hiển thị link nhóm GMF -->
    <v-dialog v-model="groupQrDialog" max-width="450">
      <v-card class="text-center">
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold text-h6 justify-center">QR Nhóm Chat Zalo</v-card-title>
        <v-card-text class="px-6 py-2">
          <div class="text-body-1 font-weight-bold mb-1 text-success">{{ activeGroupQR?.name }}</div>
          <div class="text-caption text-grey-darken-1 mb-4">
            Quét mã QR dưới đây bằng ứng dụng Zalo để tham gia nhóm chat hỗ trợ.
          </div>

          <!-- QR code container -->
          <div class="d-flex justify-center mb-4">
            <v-card variant="outlined" class="pa-2" style="border-color: #4caf50 !important;">
              <v-img
                v-if="activeGroupQR?.zalo_group_link"
                :src="`https://api.qrserver.com/v1/create-qr-code/?size=200x200&data=${encodeURIComponent(activeGroupQR.zalo_group_link)}`"
                width="200"
                height="200"
              />
            </v-card>
          </div>

          <v-card color="green-lighten-5" class="pa-3 mb-4" variant="flat">
            <div class="text-caption text-grey-darken-2 mb-1">Đường dẫn tham gia:</div>
            <a :href="activeGroupQR?.zalo_group_link" target="_blank" class="text-body-2 font-weight-bold text-success text-decoration-none">
              {{ activeGroupQR?.zalo_group_link }}
            </a>
          </v-card>
        </v-card-text>
        <v-card-actions class="px-6 pb-6 pt-2 justify-center">
          <v-btn color="success" variant="elevated" class="px-6" @click="groupQrDialog = false">Đóng</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog 7: Phân quyền Endpoint & Sơ đồ tương tác dữ liệu live -->
    <v-dialog v-model="permsDialog" max-width="1100">
      <v-card>
        <v-card-title class="px-6 pt-6 pb-2 font-weight-bold d-flex align-center">
          <v-icon start color="indigo">mdi-shield-lock-outline</v-icon>
          {{ $t('crm_group_perms_title') }} <span class="text-indigo ml-1">{{ activeGroupForPerms?.name }}</span>
        </v-card-title>

        <v-card-text class="px-6 py-2">
          <v-row class="align-stretch">
            <!-- Top: Table of endpoints -->
            <v-col cols="12" class="d-flex flex-column">
              <div class="text-subtitle-2 mb-2 font-weight-bold">{{ $t('erp_endpoints_title') }}</div>
              <v-card variant="outlined" class="rounded-lg scopes-card pa-1 flex-grow-1 d-flex flex-column justify-space-between">
                <div>
                  <v-table density="compact">
                    <thead>
                      <tr>
                        <th style="width:26%">{{ $t('erp_endpoint_resource') }}</th>
                        <th style="width:10%" class="text-center">{{ $t('erp_endpoint_enabled') }}</th>
                        <th style="width:18%">{{ $t('erp_endpoint_scope') }}</th>
                        <th style="width:23%">{{ $t('erp_endpoint_groups') }}</th>
                        <th style="width:23%">{{ $t('erp_endpoint_brands') }}</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="ep in groupEndpoints" :key="ep.resource">
                        <td class="text-caption font-weight-bold">{{ resourceLabel(ep.resource) }}</td>
                        <td class="text-center">
                          <v-switch
                            v-model="ep.is_enabled"
                            color="primary"
                            density="compact"
                            hide-details
                            :disabled="!canEditGroupBotERP"
                          />
                        </td>
                        <td>
                          <v-select
                            v-model="ep.scope_type"
                            :items="scopeOptions"
                            density="compact"
                            variant="plain"
                            hide-details
                            disabled
                            style="font-size:0.75rem"
                          />
                        </td>
                        <td>
                          <v-select
                            v-if="ep.resource === 'products' || ep.resource === 'inventory'"
                            v-model="ep.product_groups_arr"
                            :items="listTenNhomVthh"
                            multiple
                            density="compact"
                            variant="plain"
                            hide-details
                            :disabled="!ep.is_enabled || !canEditGroupBotERP"
                            placeholder="Chọn nhóm..."
                            style="font-size:0.75rem; min-width: 90px;"
                          >
                            <template #selection="{ index }">
                              <span
                                v-if="index === 0"
                                class="text-truncate"
                                :title="ep.product_groups_arr.join(', ')"
                                style="max-width: 100%; display: inline-block;"
                              >
                                <v-chip
                                  size="x-small"
                                  color="indigo-lighten-1"
                                  variant="flat"
                                  class="ma-0 font-weight-bold"
                                >
                                  {{ ep.product_groups_arr.length > 1 ? `(${ep.product_groups_arr.length})` : ep.product_groups_arr[0] }}
                                </v-chip>
                              </span>
                            </template>
                          </v-select>
                          <span v-else class="text-caption text-grey">—</span>
                        </td>
                        <td>
                          <template v-if="ep.resource === 'products' || ep.resource === 'inventory'">
                            <v-checkbox
                              v-model="ep.all_brands"
                              density="compact"
                              hide-details
                              :disabled="!ep.is_enabled || !canEditGroupBotERP"
                              :label="$t('erp_endpoint_all_brands')"
                              class="brand-all-checkbox"
                              @update:model-value="(v: boolean | null) => { if (v) ep.brands_arr = [] }"
                            />
                            <v-select
                              v-if="!ep.all_brands"
                              v-model="ep.brands_arr"
                              :items="listNhanHieu"
                              multiple
                              density="compact"
                              variant="plain"
                              hide-details
                              :disabled="!ep.is_enabled || !canEditGroupBotERP"
                              placeholder="Chọn nhãn hiệu..."
                              class="brand-select"
                              style="font-size:0.75rem; min-width: 90px;"
                            >
                              <template #selection="{ index }">
                                <span
                                  v-if="index === 0"
                                  class="text-truncate"
                                  :title="ep.brands_arr.join(', ')"
                                  style="max-width: 100%;"
                                >
                                  <v-chip
                                    size="x-small"
                                    color="teal-lighten-1"
                                    variant="flat"
                                    class="ma-0 font-weight-bold"
                                  >
                                    {{ ep.brands_arr.length > 1 ? `(${ep.brands_arr.length})` : ep.brands_arr[0] }}
                                  </v-chip>
                                </span>
                              </template>
                            </v-select>
                          </template>
                          <span v-else class="text-caption text-grey">—</span>
                        </td>
                      </tr>
                    </tbody>
                  </v-table>
                </div>
                <div class="pa-3 d-flex align-center ga-2">
                  <v-btn v-if="canEditGroupBotERP" size="small" color="primary" variant="tonal" :loading="savingGroupEndpoints" @click="saveGroupEndpoints">
                    <v-icon start size="small">mdi-content-save</v-icon>
                    {{ $t('erp_save_endpoints') }}
                  </v-btn>
                  <v-progress-circular v-if="loadingGroupEndpoints" indeterminate size="16" width="2" color="primary" />
                </div>
              </v-card>
            </v-col>

            <!-- Bottom: Sơ đồ tương tác dữ liệu Live -->
            <v-col cols="12" class="d-flex flex-column">
              <div class="text-subtitle-2 mb-2 font-weight-bold">{{ $t('crm_live_flow_title') }}</div>
              <div class="erp-visual-graph pa-6 rounded-lg d-flex flex-column justify-center align-center border flex-grow-1" style="min-height: 250px;">
                <div class="d-flex flex-row justify-space-between align-center w-100 my-auto">
                  <!-- Node Left: CRM Group -->
                  <div class="graph-node graph-node-card pa-3 text-center rounded-xl elevation-2 border-2" :style="{ width: '130px', borderColor: '#3f51b5' }">
                    <v-icon color="primary" size="small" class="mb-1">mdi-account-group</v-icon>
                    <div class="text-caption font-weight-bold text-truncate" style="max-width: 110px;">{{ activeGroupForPerms?.name }}</div>
                    <div class="text-grey text-caption" style="font-size: 0.6rem !important">{{ $t('crm_groups') }}</div>
                  </div>

                  <!-- Path Left-to-Center -->
                  <div class="graph-arrow flex-grow-1 mx-2 position-relative text-center d-flex align-center justify-center">
                    <div class="arrow-line animated-flow"></div>
                    <v-icon class="arrow-tip" color="indigo" size="20">mdi-chevron-right</v-icon>
                  </div>

                  <!-- Node Center: CQA Gateway Checks -->
                  <div class="graph-node graph-node-card pa-3 text-center rounded-xl elevation-2 border-2" :style="{ width: '160px', borderColor: '#4caf50' }">
                    <v-icon color="success" size="small" class="mb-1">mdi-shield-check-outline</v-icon>
                    <div class="text-caption font-weight-bold" style="font-size: 0.7rem !important">Gateway (Group Scopes)</div>
                    <div class="mt-1 d-flex justify-center ga-1 flex-wrap">
                      <v-chip size="x-small" :color="isGroupEndpointEnabled('products') ? 'success' : 'grey-lighten-2'">Prod</v-chip>
                      <v-chip size="x-small" :color="isGroupEndpointEnabled('inventory') ? 'success' : 'grey-lighten-2'">Stock</v-chip>
                      <v-chip size="x-small" :color="isGroupEndpointEnabled('orders') ? 'success' : 'grey-lighten-2'">Ord</v-chip>
                      <v-chip size="x-small" :color="isGroupEndpointEnabled('customers') ? 'success' : 'grey-lighten-2'">Cust</v-chip>
                      <v-chip size="x-small" :color="isGroupEndpointEnabled('debt') ? 'success' : 'grey-lighten-2'">Debt</v-chip>
                    </div>
                  </div>

                  <!-- Path Center-to-Right -->
                  <div class="graph-arrow flex-grow-1 mx-2 position-relative text-center d-flex align-center justify-center">
                    <div class="arrow-line" :class="{ 'animated-flow-success': hasAnyGroupEndpointEnabled() }"></div>
                    <v-icon class="arrow-tip" :color="hasAnyGroupEndpointEnabled() ? 'success' : 'grey'" size="20">mdi-chevron-right</v-icon>
                  </div>

                  <!-- Node Right: Cloudify ERP -->
                  <div class="graph-node graph-node-card pa-3 text-center rounded-xl elevation-2 border-2" :style="{ width: '120px', borderColor: hasAnyGroupEndpointEnabled() ? '#ff9800' : '#9e9e9e' }">
                    <v-icon :color="hasAnyGroupEndpointEnabled() ? 'warning' : 'grey'" size="small" class="mb-1">mdi-server-network</v-icon>
                    <div class="text-caption font-weight-bold" :class="{ 'text-grey': !hasAnyGroupEndpointEnabled() }">Cloudify ERP</div>
                    <div class="text-grey text-caption text-truncate" style="font-size: 0.6rem !important; max-width: 100px;" v-if="isGroupEndpointEnabled('products') && getGroupProductGroups('products')" :title="`Sản phẩm: ${getGroupProductGroups('products')}`">
                      Lọc SP: {{ getGroupProductGroups('products') }}
                    </div>
                    <div class="text-grey text-caption text-truncate" style="font-size: 0.6rem !important; max-width: 100px;" v-if="isGroupEndpointEnabled('inventory') && getGroupProductGroups('inventory')" :title="`Tồn kho: ${getGroupProductGroups('inventory')}`">
                      Lọc Kho: {{ getGroupProductGroups('inventory') }}
                    </div>
                    <div class="text-grey text-caption text-truncate" style="font-size: 0.6rem !important; max-width: 100px;" v-if="isGroupEndpointEnabled('products') && getGroupBrands('products')" :title="`Nhãn hiệu SP: ${getGroupBrands('products')}`">
                      NH SP: {{ getGroupBrands('products') }}
                    </div>
                    <div class="text-grey text-caption text-truncate" style="font-size: 0.6rem !important; max-width: 100px;" v-if="isGroupEndpointEnabled('inventory') && getGroupBrands('inventory')" :title="`Nhãn hiệu Kho: ${getGroupBrands('inventory')}`">
                      NH Kho: {{ getGroupBrands('inventory') }}
                    </div>
                  </div>
                </div>
              </div>
            </v-col>
          </v-row>
        </v-card-text>

        <v-card-actions class="px-6 pb-6 pt-2">
          <v-spacer />
          <v-btn color="indigo" variant="elevated" @click="permsDialog = false">{{ $t('mcp_close') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Dialog for AI Customer Analysis -->
    <v-dialog v-model="aiAnalysisDialog" max-width="800" scrollable>
      <v-card class="rounded-xl overflow-hidden border border-teal-lighten-4">
        <v-card-title class="text-white px-6 py-4 d-flex align-center" style="background: linear-gradient(135deg, #00897B, #004D40);">
          <v-icon start size="28" class="mr-2">mdi-robot-outline</v-icon>
          <div class="text-h6 font-weight-bold">
            {{ $t('crm_ai_analysis_title') }} - {{ selectedCustomer?.name }}
          </div>
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" color="white" size="small" @click="aiAnalysisDialog = false" />
        </v-card-title>

        <v-divider />

        <v-card-text class="pa-6 bg-grey-lighten-5" style="max-height: 550px;">
          <!-- Loading state -->
          <div v-if="loadingAnalysis" class="d-flex flex-column align-center justify-center py-12">
            <v-progress-circular indeterminate color="teal" size="64" width="6" class="mb-4" />
            <div class="text-subtitle-1 font-weight-medium text-teal-darken-2 mb-1">
              Đang phân tích lịch sử trò chuyện...
            </div>
            <div class="text-caption text-grey-darken-1">
              AI đang tổng hợp và đánh giá dữ liệu từ Astra DB. Quá trình này có thể mất vài giây.
            </div>
          </div>

          <!-- Analysis result -->
          <div v-else-if="analysisResult">
            <!-- Customer profile card inside analysis -->
            <v-card variant="outlined" color="teal-lighten-4" class="mb-6 bg-white rounded-lg pa-4 border border-teal-lighten-3">
              <v-row align="center">
                <v-col cols="auto">
                  <v-avatar size="48" color="teal-lighten-5">
                    <v-img v-if="selectedCustomer?.avatar" :src="selectedCustomer.avatar" />
                    <v-icon v-else color="teal" size="28">mdi-account</v-icon>
                  </v-avatar>
                </v-col>
                <v-col>
                  <div class="font-weight-black text-teal-darken-3 text-subtitle-1">{{ selectedCustomer?.name }}</div>
                  <div class="text-caption text-grey-darken-1">
                    Zalo ID: <code>{{ selectedCustomer?.zalo_user_id }}</code> | SĐT: {{ selectedCustomer?.phone_number || 'Chưa liên kết' }}
                  </div>
                </v-col>
                <v-col cols="auto" v-if="analysisModel">
                  <v-chip size="small" color="teal-darken-2" variant="tonal" class="font-weight-bold">
                    <span class="d-inline-flex align-center ga-1">
                      <span v-if="analysisProvider" class="d-inline-flex align-center ga-1">
                        <AIProviderIcon :provider="analysisProvider" :size="15" variant="mark" />
                        <span>{{ analysisProvider }}</span>
                      </span>
                      <span v-if="analysisProvider && analysisModel">{{ ' / ' }}</span>
                      <span v-if="analysisModel" class="d-inline-flex align-center ga-1">
                        <AIModelIcon :model="analysisModel" :provider="analysisProvider" :size="15" />
                        <span>{{ analysisModel }}</span>
                      </span>
                    </span>
                  </v-chip>
                </v-col>
              </v-row>
            </v-card>

            <!-- Rendered Markdown style analysis text -->
            <div class="markdown-body text-body-1 text-grey-darken-3 px-2 line-height-relaxed" v-html="formattedAnalysis"></div>
          </div>

          <!-- Error / Empty state -->
          <div v-else class="d-flex flex-column align-center justify-center py-12 text-center">
            <v-icon color="grey-lighten-1" size="64" class="mb-4">mdi-alert-circle-outline</v-icon>
            <div class="text-subtitle-1 font-weight-bold text-grey-darken-2 mb-1">
              Không tìm thấy dữ liệu phân tích
            </div>
            <div class="text-body-2 text-grey-darken-1 max-width-500">
              Khách hàng này chưa có hội thoại nào được đồng bộ vào Astra DB hoặc cấu hình AI đang gặp lỗi.
            </div>
          </div>
        </v-card-text>

        <v-divider />

        <v-card-actions class="px-6 py-4 bg-white d-flex align-center">
          <v-btn
            v-if="analysisResult"
            prepend-icon="mdi-content-copy"
            variant="outlined"
            color="teal"
            @click="copyAnalysis"
          >
            Sao chép báo cáo
          </v-btn>
          <v-spacer />
          <v-btn
            prepend-icon="mdi-refresh"
            variant="tonal"
            color="teal-darken-2"
            :loading="loadingAnalysis"
            @click="fetchAnalysis"
            class="mr-2"
          >
            Phân tích lại
          </v-btn>
          <v-btn color="teal" variant="elevated" @click="aiAnalysisDialog = false">
            Đóng
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>

    <ProductGroupRequiredModal
      v-model="groupFilterModal"
      :resources="missingGroupResources"
    />

    <PersonalZaloBulkLinkDialog
      v-if="bulkLinkDialog"
      v-model="bulkLinkDialog"
      :tenant-id="tenantId"
      :customer-codes="customerCodes"
      @linked="onBulkLinked"
    />

    <CustomerKiotVietDialog
      v-model="customerKiotVietDialog"
      :tenant-id="tenantId"
      :customer="customerForKiotViet"
      @saved="onCustomerKiotVietSaved"
    />

    <CRMGroupOwnersDialog
      v-model="ownersDialog"
      :tenant-id="tenantId"
      :group="ownersGroup"
      @saved="onOwnersSaved"
    />

    <ManagedGroupsDialog
      v-model="managedGroupsDialog"
      :tenant-id="tenantId"
      :groups="groups"
      :group-id="managedGroupId"
      @saved="onManagedGroupsSaved"
      @after-leave="restoreManagedGroupsFocus"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted, nextTick, useTemplateRef } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useUserStore } from '../stores/users'
import { useChannelStore } from '../stores/channels'
import { useAuthStore } from '../stores/auth'
import api from '../api'
import { useTenantEventRefresh } from '../composables/useTenantEvents'
import ProductGroupRequiredModal from '../components/erp-permissions/ProductGroupRequiredModal.vue'
import CampaignList from '../components/crm-campaigns/CampaignList.vue'
import CampaignDashboard from '../components/crm-campaigns/CampaignDashboard.vue'
import CRMOrderTracking from '../components/CRMOrderTracking.vue'
import CRMPromotions from '../components/crm/CRMPromotions.vue'
import PersonalZaloBulkLinkDialog from '../components/crm/PersonalZaloBulkLinkDialog.vue'
import CustomerKiotVietDialog from '../components/crm/CustomerKiotVietDialog.vue'
import ManagedGroupsDialog from '../components/crm/ManagedGroupsDialog.vue'
import CRMGroupOwnersDialog from '../components/crm/CRMGroupOwnersDialog.vue'
import AIProviderIcon from '../components/AIProviderIcon.vue'
import AIModelIcon from '../components/AIModelIcon.vue'
import { findEndpointsMissingGroups, findEndpointsMissingBrands } from '../utils/erp-permission-validation'

const route = useRoute()
const { t } = useI18n()
const userStore = useUserStore()
const authStore = useAuthStore()
const channelStore = useChannelStore()
const tenantId = computed(() => route.params.tenantId as string)

const isOwnerOrAdmin = computed(() => {
  return authStore.tenantPerms?.role === 'owner' || authStore.tenantPerms?.role === 'admin'
})
const canEditGroupBotERP = computed(() => isOwnerOrAdmin.value && authStore.canEdit('ai_engines'))

// Owner-only: the "clear session cache" button on each GMF group row is
// reserved for the app owner, since it force-resets live bot conversations.
const isOwner = computed(() => authStore.tenantPerms?.role === 'owner')

const canViewCRM = computed(() => authStore.canView('crm'))
const canViewOrders = computed(() => authStore.canView('orders'))
const canEditCRM = computed(() => authStore.canEdit('crm'))
const crmTabs = ['groups', 'customers', 'cloudify_customers', 'approvals', 'promotions', 'campaigns']
const accessibleTabs = computed(() => [
  ...(canViewCRM.value ? crmTabs : []),
  ...(canViewOrders.value ? ['order_tracking'] : []),
])
const currentTab = ref('')
watch([() => route.query.tab, accessibleTabs], ([tab, tabs]) => {
  if (typeof tab === 'string' && tabs.includes(tab)) {
    currentTab.value = tab
  } else if (!tabs.includes(currentTab.value)) {
    currentTab.value = tabs[0] ?? ''
  }
}, { immediate: true })
const memberTab = ref('employees')

// Chiến dịch CRM — subtab: 'dashboard' | 'management'
const campaignSubtab = ref<'dashboard' | 'management'>('dashboard')

// CRM Campaigns (Chiến dịch CRM) — list ref drives the create dialog from header.
const campaignListRef = ref<InstanceType<typeof CampaignList> | null>(null)
const campaignDashboardRef = ref<InstanceType<typeof CampaignDashboard> | null>(null)

// Open the create-campaign dialog from the header button regardless of which
// campaign sub-tab is active. The dialog lives on CampaignList (the "management"
// window-item), so switch there first; after saving the user lands on the list.
async function startCreateCampaign() {
  if (campaignSubtab.value !== 'management') {
    campaignSubtab.value = 'management'
    await nextTick()
  }
  campaignListRef.value?.openCreate()
}

// CRM Groups State
const groups = ref<any[]>([])
const loadingGroups = ref(false)
const groupDialog = ref(false)
const savingGroup = ref(false)
const isEditGroup = ref(false)
const groupForm = ref({ id: '', name: '', description: '', asset_id: '', channel_id: '', customer_codes: [] as string[], bot_internal: false })
type SyncedPersonalGroup = { id: string; name: string; channel_id: string; channel_name: string }
type PersonalRosterGroup = Omit<SyncedPersonalGroup, 'id'> & { zalo_group_id: string }
const selectedRosterGroup = ref<PersonalRosterGroup | null>(null)
const personalRosterGroups = ref<PersonalRosterGroup[]>([])
const personalRosterSearch = ref('')
const personalRosterError = ref(false)
const loadingPersonalRoster = ref(false)
const personalRosterRevision = ref(0)
const personalRosterExpanded = ref(true)
const groupSource = ref<'oa' | 'personal'>('oa')
const personalConversationID = ref<string | null>(null)
const selectedPersonalGroup = ref<SyncedPersonalGroup | null>(null)
const personalGroupSearch = ref('')
const personalGroups = ref<SyncedPersonalGroup[]>([])
const loadingPersonalGroups = ref(false)
const personalGroupLoadError = ref('')
const groupSourceOptions = computed(() => [
  { title: 'Tạo nhóm mới bằng Zalo OA', value: 'oa' },
  ...(hasPersonalZaloChannel.value ? [{ title: 'Liên kết nhóm Zalo cá nhân đã đồng bộ', value: 'personal' }] : []),
])

const personalGroupItems = computed(() => {
  const selected = selectedPersonalGroup.value
  const groups = selected && !personalGroups.value.some(group => group.id === selected.id)
    ? [selected, ...personalGroups.value]
    : personalGroups.value
  return groups.map(group => ({ value: group.id, title: `${group.name} · ${group.channel_name}` }))
})

watch([groupDialog, isEditGroup, groupSource, personalGroupSearch, tenantId], ([open, editing, source, search, tenant], _, onCleanup) => {
  if (!open || editing || source !== 'personal' || selectedRosterGroup.value) {
    loadingPersonalGroups.value = false
    return
  }
  const controller = new AbortController()
  const selectedTitle = personalGroupItems.value.find(item => item.value === personalConversationID.value)?.title
  const query = search?.trim() === selectedTitle ? '' : search?.trim()
  loadingPersonalGroups.value = true
  personalGroupLoadError.value = ''
  const timer = setTimeout(async () => {
    try {
      const { data } = await api.get<SyncedPersonalGroup[]>(`/tenants/${tenant}/crm/groups/personal-zalo-conversations`, {
        params: { search: query || undefined },
        signal: controller.signal,
      })
      if (!controller.signal.aborted) personalGroups.value = data
    } catch {
      if (!controller.signal.aborted) {
        personalGroups.value = []
        personalGroupLoadError.value = 'Không thể tải nhóm Zalo cá nhân đã đồng bộ'
      }
    } finally {
      if (!controller.signal.aborted) loadingPersonalGroups.value = false
    }
  }, query ? 250 : 0)
  onCleanup(() => {
    clearTimeout(timer)
    controller.abort()
  })
})

function selectPersonalGroup(id: string | null) {
  const group = personalGroups.value.find(candidate => candidate.id === id)
  if (!group) {
    if (!id) selectedPersonalGroup.value = null
    return
  }
  if (!groupForm.value.name || groupForm.value.name === selectedPersonalGroup.value?.name) {
    groupForm.value.name = group.name
  }
  selectedPersonalGroup.value = group
}

function isPersonalZaloGroup(group: { channel?: { channel_type?: string } }) {
  return group.channel?.channel_type === 'personal_zalo_import'
}

type PersonalMemberStatus = 'ready' | 'partial' | 'stale' | 'unavailable'
type PersonalMemberRole = 'staff' | 'customer' | 'unverified'
type PersonalMemberCount = {
  group_id: string
  total: number | null
  captured_at?: string
  status: PersonalMemberStatus
}
type PersonalMemberDetail = PersonalMemberCount & {
  staff_count: number
  customer_count: number
  unverified_count: number
  members: Array<{ id: string; name: string; role: PersonalMemberRole; avatar?: string }>
}

const personalMemberCounts = ref<Record<string, PersonalMemberCount>>({})
const personalMemberCountRequests = ref<string[]>([])
const personalMembersDialog = ref(false)
const activePersonalGroup = ref<any>(null)
const personalMembersDetail = ref<PersonalMemberDetail | null>(null)
const loadingPersonalMembers = ref(false)
let personalMemberCountsRequest = 0
let personalMembersRequest = 0
let personalMembersTrigger: HTMLElement | null = null

function personalMemberCountLoading(groupID: string) {
  return personalMemberCountRequests.value.includes(groupID)
}

function personalMemberCountColor(groupID: string) {
  const status = personalMemberCounts.value[groupID]?.status
  if (status === 'stale') return 'warning'
  if (status === 'unavailable') return 'grey'
  return 'indigo'
}

function personalMemberCountLabel(group: any) {
  const count = personalMemberCounts.value[group.id]
  if (personalMemberCountLoading(group.id) || !count) return `Đang tải tổng thành viên Zalo của ${group.name}`
  if (count.status === 'unavailable') return `Chưa lấy được thành viên Zalo của ${group.name}`
  const total = count.total === null ? 'Chưa rõ số' : `${count.total} thành viên Zalo`
  if (count.status === 'stale') return `${total} của ${group.name}, dữ liệu gần nhất`
  return `Xem ${total} của ${group.name}`
}

function personalMemberRoleLabel(role: PersonalMemberRole) {
  if (role === 'staff') return 'Nhân viên'
  if (role === 'customer') return 'Khách hàng'
  return 'Chưa xác minh'
}

function personalMemberRoleColor(role: PersonalMemberRole) {
  if (role === 'staff') return 'blue'
  if (role === 'customer') return 'teal'
  return 'grey-darken-1'
}

function personalMemberRoleIcon(role: PersonalMemberRole) {
  if (role === 'staff') return 'mdi-badge-account-outline'
  if (role === 'customer') return 'mdi-account-star-outline'
  return 'mdi-account-question-outline'
}

async function openPersonalMembersDialog(group: any, event?: MouseEvent) {
  const request = ++personalMembersRequest
  const tenant = tenantId.value
  personalMembersTrigger = event?.currentTarget instanceof HTMLElement ? event.currentTarget : null
  activePersonalGroup.value = group
  personalMembersDetail.value = null
  loadingPersonalMembers.value = true
  personalMembersDialog.value = true
  try {
    const { data } = await api.get<PersonalMemberDetail>(`/tenants/${tenant}/crm/groups/${group.id}/personal-members`)
    if (request !== personalMembersRequest || !personalMembersDialog.value || tenantId.value !== tenant || activePersonalGroup.value?.id !== group.id) return
    personalMembersDetail.value = { ...data, members: Array.isArray(data?.members) ? data.members : [] }
  } catch {
    if (request !== personalMembersRequest || !personalMembersDialog.value || tenantId.value !== tenant || activePersonalGroup.value?.id !== group.id) return
    personalMembersDetail.value = {
      group_id: group.id, total: personalMemberCounts.value[group.id]?.total ?? null,
      captured_at: personalMemberCounts.value[group.id]?.captured_at, status: 'unavailable',
      staff_count: 0, customer_count: 0, unverified_count: 0, members: [],
    }
  } finally {
    if (request === personalMembersRequest && activePersonalGroup.value?.id === group.id) loadingPersonalMembers.value = false
  }
}

function closePersonalMembersDialog() {
  personalMembersDialog.value = false
}

watch(personalMembersDialog, async open => {
  if (open) return
  personalMembersRequest++
  loadingPersonalMembers.value = false
  await nextTick()
  if (personalMembersTrigger?.isConnected) personalMembersTrigger.focus()
  personalMembersTrigger = null
})

// groupCodes / customerCodesOf read the multi-code arrays returned by the API,
// falling back to the legacy single customer_code field for older rows.
const groupCodes = (g: any): string[] => (g?.customer_codes?.length ? g.customer_codes : (g?.customer_code ? [g.customer_code] : []))
const customerCodesOf = (c: any): string[] => (c?.customer_codes?.length ? c.customer_codes : (c?.customer_code ? [c.customer_code] : []))
const groupFormRef = ref<any>(null)

// GMF Packages State
const gmfPackages = ref<any[]>([])
const loadingPackages = ref(false)
const groupQrDialog = ref(false)
const activeGroupQR = ref<any>(null)

// Product Groups list
const listTenNhomVthh = ref<string[]>([])
// Brand (nhãn hiệu) list — distinct brands from the product cache
const listNhanHieu = ref<string[]>([])

// Group Members management (GMF)
const activeGroup = ref<any>(null)
const membersDialog = ref(false)
const selectedEmployeeToAdd = ref<any>(null)
const selectedCustomerToAdd = ref<any>(null)
const liveEmployees = ref<any[]>([])
const liveCustomers = ref<any[]>([])
const loadingLiveMembers = ref(false)
const pendingInvites = ref<any[]>([])
const loadingPendingInvites = ref(false)
const processingInvite = ref<string | null>(null)

// Zalo Customers State
const customers = ref<any[]>([])
const loadingCustomers = ref(false)
type ManagedUnverifiedCustomer = {
  id: string
  name?: string
  zalo_user_id: string
  groups: Array<{ id: string; name: string }>
}
const managedUnverifiedCustomers = ref<ManagedUnverifiedCustomer[]>([])
const loadingManagedUnverified = ref(false)
const managedUnverifiedError = ref(false)
const managedGroupsDialog = ref(false)
const managedGroupId = ref<string | null>(null)
const managedGroupsBulkButton = useTemplateRef<{ $el: HTMLElement }>('managedGroupsBulkButton')
let managedGroupsTrigger: HTMLElement | null = null
const customerKiotVietDialog = ref(false)
const customerForKiotViet = ref<{
  id: string
  name?: string
  needs_management?: boolean
  managed_via_group?: boolean
  kiotviet_branch_id?: number
  kiotviet_branch_name?: string
  kiotviet_branch_code?: string
} | null>(null)

watch(tenantId, () => {
  managedGroupsDialog.value = false
  customerKiotVietDialog.value = false
  customerForKiotViet.value = null
  managedUnverifiedCustomers.value = []
  managedUnverifiedError.value = false
  customers.value = []
  groups.value = []
  if (canViewCRM.value) void Promise.all([fetchGroups(true), fetchCustomers()])
})

function openCustomerKiotViet(customer: any) {
  customerForKiotViet.value = customer
  customerKiotVietDialog.value = true
}

async function onCustomerKiotVietSaved(updated: any) {
  const index = customers.value.findIndex(customer => customer.id === updated.id)
  if (index >= 0) customers.value[index] = { ...customers.value[index], ...updated }
  customerForKiotViet.value = null
  showSnack(t('kiotviet_customer_saved'), 'success')
  await Promise.all([fetchGroups(true), fetchCustomers()])
}

async function onManagedGroupsSaved(result: { updated: number; pending_roster: number }) {
  const pending = result.pending_roster > 0
  showSnack(t(pending ? 'crm_managed_groups_saved_pending' : 'crm_managed_groups_saved', {
    updated: result.updated,
    pending: result.pending_roster,
  }), pending ? 'warning' : 'success')
  await Promise.all([fetchGroups(true), fetchCustomers()])
}

function openManagedGroupsDialog(event: Event, groupId: string | null = null) {
  managedGroupsTrigger = event.currentTarget instanceof HTMLElement ? event.currentTarget : null
  managedGroupId.value = groupId
  managedGroupsDialog.value = true
}

function restoreManagedGroupsFocus() {
  if (managedGroupsDialog.value) return
  const trigger = managedGroupsTrigger?.isConnected ? managedGroupsTrigger : managedGroupsBulkButton.value?.$el
  trigger?.focus({ preventScroll: true })
  managedGroupsTrigger = null
}

const inviteDialog = ref(false)
const creatingInvite = ref(false)
const inviteForm = ref({ name: '', phone_number: '', channel: null as any })
const inviteFormRef = ref<any>(null)

// Cloudify Customers State
const cloudifyCustomers = ref<any[]>([])
const loadingCloudifyCustomers = ref(false)
const cloudifySearch = ref('')
const cloudifyStatusFilter = ref<'all' | 'linked' | 'pending_qr' | 'unconfigured'>('all')
const cloudifyStatusOptions = [
  { title: 'Tất cả trạng thái', value: 'all' },
  { title: 'Đã liên kết', value: 'linked' },
  { title: 'Chờ quét QR', value: 'pending_qr' },
  { title: 'Chưa thiết lập', value: 'unconfigured' },
]
const cloudifyPage = ref(1)
const cloudifyPerPage = ref(10)
const assignPhoneDialog = ref(false)
const assigningPhone = ref(false)
const assignForm = ref({ customer_code: '', name: '', phone_number: '' })
const assignFormRef = ref<any>(null)


// QR Dialog
const activeInvite = ref<any>(null)
const qrDialog = ref(false)
const selectedQrOA = ref<any>(null)

// Approvals state
const approveDialog = ref(false)
const customerToApprove = ref<any>(null)
const customerCodes = ref<string[]>([])
const loadingCodes = ref(false)
const approvingCustomer = ref(false)
const approveForm = ref({ customer_codes: [] as string[], group_ids: [] as string[] })
const approveFormRef = ref<any>(null)

// Notification snackbar
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')

// Computed Zalo OA active channel
const activeZaloOA = computed(() => {
  return channelStore.channels.find((c: any) => c.channel_type === 'zalo_oa' && c.is_active)
})

const zaloOAChannels = computed(() => {
  return channelStore.channels.filter((c: any) => c.channel_type === 'zalo_oa' && c.is_active)
})
const hasPersonalZaloChannel = computed(() => channelStore.channels.some(channel => channel.channel_type === 'personal_zalo_import' && channel.is_active))
const showPersonalRoster = computed(() => isOwnerOrAdmin.value && hasPersonalZaloChannel.value && groupView.value === 'active')

const approvedCustomers = computed(() => {
  return customers.value.filter(c => c.status === 'approved')
})

const pendingApprovalCustomers = computed(() => {
  return customers.value.filter(c => c.status === 'pending_approval')
})

const pendingVerifyCustomers = computed(() => {
  return customers.value.filter(c => c.status === 'pending_verify')
})

const pendingApprovalCount = computed(() => {
  return pendingApprovalCustomers.value.length
})

// Available members to add to active group
const whitelistStaff = ref<any[]>([])
async function fetchWhitelistStaff(channelId?: string) {
  try {
    const url = channelId 
      ? `/tenants/${tenantId.value}/zalo-whitelist?channel_id=${channelId}`
      : `/tenants/${tenantId.value}/zalo-whitelist`
    const { data } = await api.get(url)
    whitelistStaff.value = data || []
  } catch (err) {
    console.error('Failed to fetch Zalo whitelist', err)
  }
}

const availableEmployees = computed(() => {
  if (!activeGroup.value || !whitelistStaff.value) return []
  const existingIds = new Set(activeGroup.value.employees?.map((e: any) => e.id) || [])
  return whitelistStaff.value.filter((s: any) => s.status === 'active' && !existingIds.has(s.id))
})

const liveCustomerZaloIds = computed(() => new Set(liveCustomers.value.map(c => c.zalo_user_id).filter(Boolean)))
const crmCustomersWithoutZaloMatch = computed<any[]>(() =>
  (activeGroup.value?.customers || []).filter((c: any) => !liveCustomerZaloIds.value.has(c.zalo_user_id)),
)

const availableCustomers = computed(() => {
  if (!activeGroup.value || activeGroup.value.bot_internal || !customers.value) return []
  const groupSet = new Set(groupCodes(activeGroup.value).map(code => String(code).trim()))
  if (groupSet.size === 0) return []
  const linkedIds = new Set((activeGroup.value.customers || []).map((customer: any) => customer.id))
  return approvedCustomers.value.filter(c =>
    !linkedIds.has(c.id) &&
    [...groupSet].every(code => customerCodesOf(c).some(owned => String(owned).trim() === code))
  )
})

const editingGroup = computed(() => isEditGroup.value
  ? groups.value.find(group => group.id === groupForm.value.id)
  : null)
const editingGroupCustomerLinks = computed<any[]>(() => editingGroup.value?.customers || [])
const editingGroupOwnerCount = computed(() => Number(editingGroup.value?.owner_count || 0))
const editingGroupHasCustomerLinks = computed(() => {
  return editingGroupCustomerLinks.value.length > 0 || editingGroupOwnerCount.value > 0
})
const editingGroupInternalBlocked = computed(() => editingGroupHasCustomerLinks.value && !editingGroup.value?.bot_internal)
const unlinkingEditingCustomerId = ref('')

const approvableCustomerGroups = computed(() => {
  const owned = new Set(approveForm.value.customer_codes.map(code => String(code).trim()))
  return groups.value.filter(group => {
    if (group.bot_internal) return false
    const required = groupCodes(group).map(code => String(code).trim())
    return required.length > 0 && required.every(code => owned.has(code))
  })
})

watch(approvableCustomerGroups, eligible => {
  const ids = new Set(eligible.map(group => group.id))
  approveForm.value.group_ids = approveForm.value.group_ids.filter(id => ids.has(id))
})

function getCloudifyCustomerStatus(c: any): 'linked' | 'pending_qr' | 'unconfigured' {
  if (c?.zalo_user_id) return 'linked'
  if (c?.cqa_phone) return 'pending_qr'
  return 'unconfigured'
}

const filteredCloudifyCustomers = computed(() => {
  const query = (cloudifySearch.value || '').trim().toLowerCase()
  return cloudifyCustomers.value.filter(c => {
    if (cloudifyStatusFilter.value !== 'all' && getCloudifyCustomerStatus(c) !== cloudifyStatusFilter.value) {
      return false
    }
    if (!query) return true
    return (
      (c.customer_code && String(c.customer_code).toLowerCase().includes(query)) ||
      (c.name && String(c.name).toLowerCase().includes(query)) ||
      (c.address && String(c.address).toLowerCase().includes(query)) ||
      (c.region && String(c.region).toLowerCase().includes(query)) ||
      (c.province && String(c.province).toLowerCase().includes(query)) ||
      (c.cloudify_phone && String(c.cloudify_phone).includes(query)) ||
      (c.cqa_phone && String(c.cqa_phone).includes(query)) ||
      (c.verify_token && String(c.verify_token).toLowerCase().includes(query))
    )
  })
})

const cloudifyPageCount = computed(() => {
  return Math.ceil(filteredCloudifyCustomers.value.length / cloudifyPerPage.value)
})

const paginatedCloudifyCustomers = computed(() => {
  const start = (cloudifyPage.value - 1) * cloudifyPerPage.value
  const end = start + cloudifyPerPage.value
  return filteredCloudifyCustomers.value.slice(start, end)
})

const cloudifyRangeStart = computed(() => {
  if (filteredCloudifyCustomers.value.length === 0) return 0
  return (cloudifyPage.value - 1) * cloudifyPerPage.value + 1
})

const cloudifyRangeEnd = computed(() => {
  return Math.min(cloudifyPage.value * cloudifyPerPage.value, filteredCloudifyCustomers.value.length)
})

watch([cloudifySearch, cloudifyStatusFilter], () => {
  cloudifyPage.value = 1
})

watch(cloudifyPageCount, (count) => {
  if (count > 0 && cloudifyPage.value > count) {
    cloudifyPage.value = count
  }
})

onMounted(async () => {
  if (!canViewCRM.value) return
  window.addEventListener('crm-data-updated', fetchCustomers)
  await userStore.fetchUsers(tenantId.value)
  if (authStore.canView('channels')) await channelStore.fetchChannels(tenantId.value)
  await fetchWhitelistStaff()
  await fetchGroups()
  await fetchCustomers()
  await fetchCustomerCodes()
  await fetchCloudifyCustomers()
  await fetchListTenNhomVthh()
  await fetchListNhanHieu()
  if (zaloOAChannels.value.length > 0) {
    await fetchGmfPackages(zaloOAChannels.value[0].id)
  } else {
    await fetchGmfPackages()
  }
})

onUnmounted(() => {
  window.removeEventListener('crm-data-updated', fetchCustomers)
})

useTenantEventRefresh(() => tenantId.value, 'crm_group_members_updated', async () => {
  if (!canViewCRM.value) return
  const group = activeGroup.value
  const requests = [fetchGroups(true)]
  if (membersDialog.value && group?.zalo_group_id) {
    requests.push(fetchLiveMembers(group.id, true), fetchPendingInvites(group.id, true))
  }
  await Promise.all(requests)
})

useTenantEventRefresh(() => tenantId.value, 'crm_personal_zalo_groups_updated', async () => {
  personalRosterRevision.value++
})

// Load Groups from Backend
let groupListRequest = 0

// Gắn mã hàng loạt: many existing personal Zalo groups at once.
const bulkLinkDialog = ref(false)
function openBulkLink() {
  if (!customerCodes.value.length) void fetchCustomerCodes()
  bulkLinkDialog.value = true
}
function onBulkLinked(count: number) {
  personalRosterRevision.value++
  void fetchGroups(true)
  showSnack(`Đã gắn mã KH cho ${count} nhóm Zalo`, 'success')
}

async function fetchGroups(background = false) {
  const request = ++groupListRequest
  if (!background) loadingGroups.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/groups`)
    if (request !== groupListRequest) return
    groups.value = data || []
    if (membersDialog.value) {
      const updatedGroup = groups.value.find(group => group.id === activeGroup.value?.id)
      if (updatedGroup) activeGroup.value = updatedGroup
    }
    if (groupView.value === 'archived') {
      const res = await api.get(`/tenants/${tenantId.value}/crm/groups`, { params: { archived: 1 } })
      if (request === groupListRequest) archivedGroups.value = res.data || []
    }
  } catch (err) {
    if (!background) showSnack('Không thể tải danh sách nhóm CRM', 'error')
  } finally {
    if (!background) loadingGroups.value = false
  }
}

// Load verified and pending managed Zalo customer projections together so the
// customer tab cannot show mixed tenant data after a route switch.
let customerListRequest = 0
async function fetchCustomers() {
  const request = ++customerListRequest
  const tenant = tenantId.value
  loadingCustomers.value = true
  loadingManagedUnverified.value = true
  const [customersResult, pendingResult] = await Promise.allSettled([
    api.get(`/tenants/${tenant}/crm/customers`),
    api.get<{ customers?: ManagedUnverifiedCustomer[] }>(`/tenants/${tenant}/crm/customers/managed-unverified`),
  ])
  if (request !== customerListRequest || tenantId.value !== tenant) return
  if (customersResult.status === 'fulfilled') {
    customers.value = customersResult.value.data || []
  } else {
    showSnack('Không thể tải danh sách khách hàng Zalo', 'error')
  }
  if (pendingResult.status === 'fulfilled') {
    managedUnverifiedCustomers.value = Array.isArray(pendingResult.value.data?.customers)
      ? pendingResult.value.data.customers
      : []
  } else {
    managedUnverifiedCustomers.value = []
  }
  managedUnverifiedError.value = pendingResult.status === 'rejected'
  loadingCustomers.value = false
  loadingManagedUnverified.value = false
}

// Load PostgreSQL customer codes
async function fetchCustomerCodes() {
  loadingCodes.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/customer-profiles`)
    customerCodes.value = data || []
  } catch (err) {
    showSnack('Không thể kết nối tải mã khách hàng Postgres', 'warning')
  } finally {
    loadingCodes.value = false
  }
}

// Load Cloudify Customers from Backend
async function fetchCloudifyCustomers() {
  loadingCloudifyCustomers.value = true
  cloudifyPage.value = 1
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/cloudify-customers`)
    cloudifyCustomers.value = data || []
  } catch (err) {
    showSnack('Không thể tải danh sách khách hàng Cloudify', 'error')
  } finally {
    loadingCloudifyCustomers.value = false
  }
}

function openAssignPhoneDialog(c: any) {
  assignForm.value = {
    customer_code: c.customer_code,
    name: c.name || '',
    phone_number: c.cqa_phone || c.cloudify_phone || ''
  }
  assignPhoneDialog.value = true
}

async function assignCustomerPhone() {
  if (!canEditCRM.value || !assignFormRef.value || assigningPhone.value) return

  assigningPhone.value = true
  try {
    assignForm.value.phone_number = (assignForm.value.phone_number || '').trim()
    const { valid } = await assignFormRef.value.validate()
    if (!valid) return

    const form = assignForm.value
    await api.post(`/tenants/${tenantId.value}/crm/cloudify-customers/assign-phone`, {
      ...form,
      name: form.name.trim() || form.customer_code,
    })
    showSnack('Gán số điện thoại khách hàng thành công', 'success')
    assignPhoneDialog.value = false
    await fetchCloudifyCustomers()
    await fetchCustomers()
  } catch (err: any) {
    showSnack(err.response?.data?.error || 'Lỗi khi gán số điện thoại', 'error')
  } finally {
    assigningPhone.value = false
  }
}

function openInviteDialog() {
  inviteForm.value = {
    name: '',
    phone_number: '',
    channel: activeZaloOA.value || null
  }
  inviteDialog.value = true
}

function openQrDialog(inviteData: any, selectedChannel?: any) {
  activeInvite.value = inviteData
  if (selectedChannel) {
    selectedQrOA.value = selectedChannel
  } else {
    selectedQrOA.value = activeZaloOA.value || null
  }
  qrDialog.value = true
}


function showCloudifyQR(c: any) {
  openQrDialog({
    name: c.name || c.customer_code,
    verify_token: c.verify_token
  })
}


async function fetchGmfPackages(channelId?: string) {
  loadingPackages.value = true
  try {
    const url = channelId 
      ? `/tenants/${tenantId.value}/crm/gmf-packages?channel_id=${channelId}`
      : `/tenants/${tenantId.value}/crm/gmf-packages`
    const { data } = await api.get(url)
    gmfPackages.value = (data || []).map((pkg: any) => ({
      ...pkg,
      displayName: `${pkg.asset_type} (${pkg.used_group}/${pkg.total_group} nhóm)`
    }))
    // Auto select first package with available quota if not set yet
    if (!isEditGroup.value && !groupForm.value.asset_id && data && data.length > 0) {
      const available = data.find((pkg: any) => pkg.used_group < pkg.total_group)
      if (available) {
        groupForm.value.asset_id = available.asset_id
      }
    }
  } catch (err) {
    console.error('Failed to fetch GMF packages', err)
    gmfPackages.value = []
  } finally {
    loadingPackages.value = false
  }
}

function showGroupQR(g: any) {
  activeGroupQR.value = g
  groupQrDialog.value = true
}

async function inviteCustomerToZaloGroup(customerId: string) {
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${activeGroup.value.id}/invite-customer`, {
      customer_id: customerId
    })
    showSnack('Đã gửi tin nhắn mời khách hàng tham gia nhóm Zalo', 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || 'Lỗi gửi tin nhắn mời', 'error')
  }
}

// Group Actions
function openCreateGroupDialog(rosterGroup: PersonalRosterGroup | null = null) {
  isEditGroup.value = false
  selectedRosterGroup.value = rosterGroup
  const firstOA = zaloOAChannels.value[0]
  const defaultChannelId = firstOA ? firstOA.id : ''
  groupSource.value = rosterGroup || (!firstOA && hasPersonalZaloChannel.value) ? 'personal' : 'oa'
  personalConversationID.value = null
  selectedPersonalGroup.value = null
  personalGroupSearch.value = ''
  personalGroups.value = []
  groupForm.value = { id: '', name: rosterGroup?.name || '', description: '', asset_id: '', channel_id: defaultChannelId, customer_codes: [], bot_internal: false }
  if (defaultChannelId && groupSource.value === 'oa') {
    fetchGmfPackages(defaultChannelId)
  } else {
    gmfPackages.value = []
  }
  groupDialog.value = true
}

function onChannelSelected(channelId: string) {
  groupForm.value.asset_id = '' // Reset asset_id
  if (channelId) {
    fetchGmfPackages(channelId)
  } else {
    gmfPackages.value = []
  }
}

function openEditGroupDialog(g: any) {
  isEditGroup.value = true
  selectedRosterGroup.value = null
  groupForm.value = { id: g.id, name: g.name, description: g.description, asset_id: g.zalo_asset_id || '', channel_id: g.channel_id || '', customer_codes: groupCodes(g), bot_internal: !!g.bot_internal }
  groupDialog.value = true
}

async function saveGroup() {
  const { valid } = await groupFormRef.value?.validate() || {}
  if (!valid) return

  savingGroup.value = true
  try {
    const botInternal = groupForm.value.bot_internal
    const submittedCustomerCodes = botInternal ? [] : [...groupForm.value.customer_codes]
    if (isEditGroup.value) {
      await api.put(`/tenants/${tenantId.value}/crm/groups/${groupForm.value.id}`, {
        name: groupForm.value.name,
        description: groupForm.value.description,
        customer_codes: submittedCustomerCodes,
        bot_internal: botInternal
      })
      showSnack('Đã cập nhật nhóm thành công', 'success')
    } else if (groupSource.value === 'personal') {
      await api.post(`/tenants/${tenantId.value}/crm/groups`, {
        name: groupForm.value.name,
        description: groupForm.value.description,
        customer_codes: submittedCustomerCodes,
        bot_internal: botInternal,
        ...(selectedRosterGroup.value ? {
          personal_zalo_group_id: selectedRosterGroup.value.zalo_group_id,
          channel_id: selectedRosterGroup.value.channel_id,
        } : { personal_conversation_id: personalConversationID.value }),
      })
      personalRosterRevision.value++
      showSnack('Đã liên kết nhóm Zalo cá nhân', 'success')
    } else {
      await api.post(`/tenants/${tenantId.value}/crm/groups`, {
        name: groupForm.value.name,
        description: groupForm.value.description,
        asset_id: groupForm.value.asset_id,
        channel_id: groupForm.value.channel_id,
        customer_codes: submittedCustomerCodes,
        bot_internal: botInternal
      })
      showSnack('Đã tạo nhóm mới thành công', 'success')
    }
    groupDialog.value = false
    await fetchGroups()
  } catch (err: any) {
    showSnack(err.response?.data?.details || err.response?.data?.error || 'Có lỗi xảy ra', 'error')
  } finally {
    savingGroup.value = false
  }
}

// Archive replaces delete: the group leaves every bot lookup but keeps its
// members, settings and history, and can be restored.
const groupView = ref<'active' | 'archived'>('active')
const archivedGroups = ref<any[]>([])
// Pickers elsewhere on the page keep using `groups` (active only).
const tableGroups = computed(() => (groupView.value === 'archived' ? archivedGroups.value : groups.value))
const personalMemberGroupKey = computed(() => groups.value
  .filter(group => isPersonalZaloGroup(group) && group.zalo_group_id)
  .map(group => group.id)
  .sort()
  .join(','))
const gmfManagedRefreshKey = computed(() => groups.value
  .filter(group => !isPersonalZaloGroup(group) && group.zalo_group_id && group.channel)
  .map(group => group.id)
  .sort()
  .join(','))
const groupBusyId = ref<string | null>(null)
const purgeDialog = ref(false)
const purgeTarget = ref<any>(null)
const purgeDissolveZalo = ref(false)

watch(groupView, () => fetchGroups())

let gmfManagedRefreshRequest = 0
watch([tenantId, currentTab, gmfManagedRefreshKey], async ([tenant, tab, groupKey], _, onCleanup) => {
  const request = ++gmfManagedRefreshRequest
  let cancelled = false
  onCleanup(() => { cancelled = true })
  if (!tenant || tab !== 'groups' || !groupKey) return
  const ids = groupKey.split(',')
  const batches: string[][] = []
  for (let index = 0; index < ids.length; index += 20) batches.push(ids.slice(index, index + 20))
  const responses = await Promise.allSettled(batches.map(groupIds => api.post(
    `/tenants/${tenant}/crm/groups/management/refresh`,
    { group_ids: groupIds },
  )))
  if (cancelled || request !== gmfManagedRefreshRequest || tenantId.value !== tenant || currentTab.value !== 'groups') return
  if (!responses.some(response => response.status === 'fulfilled')) return
  await Promise.all([fetchGroups(true), fetchCustomers()])
}, { immediate: true })

watch([tenantId, personalMemberGroupKey], async ([tenant, groupKey], previous, onCleanup) => {
  const request = ++personalMemberCountsRequest
  const ids = groupKey ? groupKey.split(',') : []
  let cancelled = false
  onCleanup(() => { cancelled = true })
  if (previous && tenant !== previous[0]) {
    personalMembersRequest++
    personalMembersTrigger = null
    personalMembersDialog.value = false
    activePersonalGroup.value = null
    personalMembersDetail.value = null
    loadingPersonalMembers.value = false
    personalMemberCounts.value = {}
  }
  personalMemberCountRequests.value = [...ids]
  if (!tenant || ids.length === 0) return
  const batches: string[][] = []
  for (let index = 0; index < ids.length; index += 20) batches.push(ids.slice(index, index + 20))
  try {
    const responses = await Promise.allSettled(batches.map(batch => api.get<{ groups?: PersonalMemberCount[] }>(
      `/tenants/${tenant}/crm/groups/personal/member-counts`, { params: { ids: batch.join(',') } },
    )))
    if (cancelled || request !== personalMemberCountsRequest || tenantId.value !== tenant) return
    const counts: Record<string, PersonalMemberCount> = {}
    responses.forEach((response, index) => {
      if (response.status === 'fulfilled') {
        const returned = new Set<string>()
        for (const count of response.value.data?.groups || []) {
          if (batches[index].includes(count.group_id)) {
            counts[count.group_id] = count
            returned.add(count.group_id)
          }
        }
        for (const id of batches[index]) {
          if (!returned.has(id)) counts[id] = { group_id: id, total: null, status: 'unavailable' }
        }
      } else {
        for (const id of batches[index]) {
          const previousCount = personalMemberCounts.value[id]
          counts[id] = previousCount?.total !== null && previousCount?.total !== undefined
            ? { ...previousCount, status: 'stale' }
            : { group_id: id, total: null, status: 'unavailable' }
        }
      }
    })
    for (const id of ids) counts[id] ||= { group_id: id, total: null, status: 'unavailable' }
    personalMemberCounts.value = counts
    // Fresh personal membership can change inherited management flags. The
    // watcher key contains IDs only, so this flag-only refresh cannot loop.
    await fetchGroups(true)
  } catch {
    if (cancelled || request !== personalMemberCountsRequest || tenantId.value !== tenant) return
    personalMemberCounts.value = Object.fromEntries(ids.map(id => [id, { group_id: id, total: null, status: 'unavailable' }]))
  } finally {
    if (!cancelled && request === personalMemberCountsRequest) personalMemberCountRequests.value = []
  }
}, { immediate: true })

watch(personalRosterSearch, (search) => {
  if (search?.trim()) personalRosterExpanded.value = true
})

watch([showPersonalRoster, currentTab, tenantId, personalRosterSearch, personalRosterRevision],
  ([show, tab, tenant, search], previous, onCleanup) => {
    if (!show || tenant !== previous?.[2]) personalRosterGroups.value = []
    if (!show || tab !== 'groups' || !tenant) return
    const controller = new AbortController()
    const query = search?.trim()
    loadingPersonalRoster.value = true
    personalRosterError.value = false
    const timer = setTimeout(async () => {
      try {
        const { data } = await api.get<PersonalRosterGroup[]>(`/tenants/${tenant}/crm/groups/personal-zalo-conversations`, {
          params: { roster: 1, search: query || undefined },
          signal: controller.signal,
        })
        if (!controller.signal.aborted) personalRosterGroups.value = data
      } catch {
        if (!controller.signal.aborted) personalRosterError.value = true
      } finally {
        if (!controller.signal.aborted) loadingPersonalRoster.value = false
      }
    }, query ? 250 : 0)
    onCleanup(() => {
      clearTimeout(timer)
      controller.abort()
    })
  }, { immediate: true })

function groupErrorText(err: any, fallback: string) {
  return err?.response?.data?.details || err?.response?.data?.error || fallback
}

async function archiveGroup(g: any) {
  if (!confirm(`Lưu trữ nhóm "${g.name}"?\n\nBot sẽ ngừng trả lời trong nhóm, lịch gửi chiến dịch của nhóm tạm dừng, giỏ hàng đang mở bị huỷ. Thành viên, cấu hình và lịch sử chat, đơn hàng được giữ nguyên; nhóm Zalo không bị giải tán. Có thể khôi phục bất cứ lúc nào.`)) return
  groupBusyId.value = g.id
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${g.id}/archive`)
    showSnack('Đã lưu trữ nhóm', 'success')
    await fetchGroups()
  } catch (err: any) {
    showSnack(groupErrorText(err, 'Lỗi khi lưu trữ nhóm'), 'error')
  } finally {
    groupBusyId.value = null
  }
}

async function restoreGroup(g: any) {
  groupBusyId.value = g.id
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${g.id}/restore`)
    showSnack(`Đã khôi phục nhóm "${g.name}"`, 'success')
    await fetchGroups()
  } catch (err: any) {
    showSnack(groupErrorText(err, 'Lỗi khi khôi phục nhóm'), 'error')
  } finally {
    groupBusyId.value = null
  }
}

function openPurgeDialog(g: any) {
  purgeTarget.value = g
  purgeDissolveZalo.value = false
  purgeDialog.value = true
}

async function purgeGroup() {
  const g = purgeTarget.value
  if (!g) return
  groupBusyId.value = g.id
  try {
    await api.delete(`/tenants/${tenantId.value}/crm/groups/${g.id}`, {
      params: purgeDissolveZalo.value ? { dissolve_zalo: 'true' } : undefined
    })
    showSnack(purgeDissolveZalo.value ? 'Đã xoá vĩnh viễn nhóm và giải tán nhóm Zalo' : 'Đã xoá vĩnh viễn nhóm', 'success')
    purgeDialog.value = false
    await fetchGroups()
  } catch (err: any) {
    showSnack(groupErrorText(err, 'Lỗi khi xoá nhóm'), 'error')
  } finally {
    groupBusyId.value = null
  }
}

// Tracks which group row's clear-session request is in flight (owner-only).
const clearingSessionId = ref<string | null>(null)

async function clearGroupSession(g: any) {
  if (!confirm(`Xoá sạch cache phiên chat của nhóm "${g.name}"? Cuộc hội thoại đang chạy của bot sẽ được đặt lại về trạng thái sạch.`)) return
  clearingSessionId.value = g.id
  try {
    const { data } = await api.post(`/tenants/${tenantId.value}/crm/groups/${g.id}/clear-session`)
    const cleared = data?.cleared ?? 0
    showSnack(cleared > 0 ? `Đã xoá ${cleared} khoá phiên của nhóm GMF` : 'Nhóm không còn phiên nào để xoá', 'success')
  } catch (err: any) {
    const code = err.response?.data?.error
    const msg = code === 'group_not_linked_to_zalo'
      ? 'Nhóm chưa liên kết Zalo GMF nên không có phiên để xoá'
      : 'Lỗi khi xoá cache phiên của nhóm'
    showSnack(msg, 'error')
  } finally {
    clearingSessionId.value = null
  }
}

// Manage Group Members (GMF)
let liveMembersRequest = 0
let pendingInvitesRequest = 0

async function fetchLiveMembers(groupId: string, background = false) {
  const request = ++liveMembersRequest
  if (!background) loadingLiveMembers.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/groups/${groupId}/members`)
    if (request !== liveMembersRequest || !membersDialog.value || activeGroup.value?.id !== groupId) return
    liveEmployees.value = data.employees || []
    liveCustomers.value = data.customers || []
  } catch (err: any) {
    if (background || request !== liveMembersRequest || activeGroup.value?.id !== groupId) return
    const errMsg = err.response?.data?.details || err.response?.data?.error || 'Không thể tải danh sách thành viên live từ Zalo'
    showSnack(errMsg, 'error')
    liveEmployees.value = []
    liveCustomers.value = []
  } finally {
    if (!background && activeGroup.value?.id === groupId) loadingLiveMembers.value = false
  }
}

function openManageMembersDialog(g: any) {
  activeGroup.value = g
  selectedEmployeeToAdd.value = null
  selectedCustomerToAdd.value = null
  memberTab.value = 'employees'
  liveEmployees.value = []
  liveCustomers.value = []
  pendingInvites.value = []
  membersDialog.value = true
  fetchWhitelistStaff(g.channel_id)
  if (g.zalo_group_id) {
    fetchLiveMembers(g.id)
    if (!g.bot_internal) fetchPendingInvites(g.id)
  } else {
    loadingLiveMembers.value = false
    loadingPendingInvites.value = false
  }
}

async function fetchPendingInvites(groupId: string, background = false) {
  const request = ++pendingInvitesRequest
  if (!background) loadingPendingInvites.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/groups/${groupId}/pending-invites`)
    if (request !== pendingInvitesRequest || !membersDialog.value || activeGroup.value?.id !== groupId) return
    pendingInvites.value = data || []
  } catch (err: any) {
    if (background || request !== pendingInvitesRequest || activeGroup.value?.id !== groupId) return
    const errMsg = err.response?.data?.details || err.response?.data?.error || 'Không thể tải danh sách chờ duyệt từ Zalo'
    showSnack(errMsg, 'error')
    pendingInvites.value = []
  } finally {
    if (!background && activeGroup.value?.id === groupId) loadingPendingInvites.value = false
  }
}

async function acceptGroupInvite(zaloUserID: string) {
  if (!activeGroup.value) return
  processingInvite.value = zaloUserID + '_accept'
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${activeGroup.value.id}/accept-invite`, {
      member_user_ids: [zaloUserID]
    })
    showSnack('Đã đồng ý yêu cầu tham gia', 'success')
    await fetchPendingInvites(activeGroup.value.id)
    await fetchLiveMembers(activeGroup.value.id)
    await fetchGroups()
  } catch (err: any) {
    showSnack(err.response?.data?.details || 'Lỗi khi phê duyệt yêu cầu', 'error')
  } finally {
    processingInvite.value = null
  }
}

async function rejectGroupInvite(zaloUserID: string) {
  if (!activeGroup.value) return
  processingInvite.value = zaloUserID + '_reject'
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${activeGroup.value.id}/reject-invite`, {
      member_user_ids: [zaloUserID]
    })
    showSnack('Đã từ chối yêu cầu tham gia', 'success')
    await fetchPendingInvites(activeGroup.value.id)
  } catch (err: any) {
    showSnack(err.response?.data?.details || 'Lỗi khi từ chối yêu cầu', 'error')
  } finally {
    processingInvite.value = null
  }
}

async function addGroupEmployee() {
  if (!selectedEmployeeToAdd.value || !activeGroup.value) return
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${activeGroup.value.id}/members`, {
      employee_ids: [selectedEmployeeToAdd.value.id]
    })
    
    // Update local state
    if (!activeGroup.value.employees) activeGroup.value.employees = []
    activeGroup.value.employees.push(selectedEmployeeToAdd.value)
    selectedEmployeeToAdd.value = null
    showSnack('Đã thêm nhân viên vào nhóm', 'success')
    await fetchWhitelistStaff(activeGroup.value.channel_id)
    await fetchGroups() // reload values
    await fetchLiveMembers(activeGroup.value.id)
  } catch (err) {
    showSnack('Lỗi thêm nhân viên', 'error')
  }
}

async function removeGroupEmployee(empID: string) {
  try {
    await api.delete(`/tenants/${tenantId.value}/crm/groups/${activeGroup.value.id}/members`, {
      data: { employee_ids: [empID] }
    })
    activeGroup.value.employees = activeGroup.value.employees.filter((e: any) => e.id !== empID)
    showSnack('Đã gỡ nhân viên khỏi nhóm', 'success')
    await fetchWhitelistStaff(activeGroup.value.channel_id)
    await fetchGroups()
    await fetchLiveMembers(activeGroup.value.id)
  } catch (err) {
    showSnack('Lỗi khi gỡ nhân viên', 'error')
  }
}

async function addGroupCustomer() {
  if (!selectedCustomerToAdd.value || !activeGroup.value) return
  const groupId = activeGroup.value.id
  try {
    await api.post(`/tenants/${tenantId.value}/crm/groups/${groupId}/members`, {
      customer_ids: [selectedCustomerToAdd.value.id],
      crm_only: liveCustomerZaloIds.value.has(selectedCustomerToAdd.value.zalo_user_id),
    })
    if (activeGroup.value?.id === groupId) selectedCustomerToAdd.value = null
    showSnack('Đã thêm khách hàng vào nhóm CRM', 'success')
    await fetchGroups(true)
    if (membersDialog.value && activeGroup.value?.id === groupId && activeGroup.value.zalo_group_id) {
      await fetchLiveMembers(groupId, true)
    }
  } catch (err) {
    showSnack('Lỗi thêm khách hàng', 'error')
  }
}

async function unlinkEditingGroupCustomer(customer: any) {
  const group = editingGroup.value
  if (!group || !customer?.id) return
  if (!confirm(`Chỉ gỡ liên kết CRM của ${customer.name || customer.id} khỏi ${group.name}? Khách vẫn ở trong nhóm Zalo.`)) return
  unlinkingEditingCustomerId.value = customer.id
  try {
    await api.delete(`/tenants/${tenantId.value}/crm/groups/${group.id}/members`, {
      data: { customer_ids: [customer.id], crm_only: true },
    })
    group.customers = (group.customers || []).filter((item: any) => item.id !== customer.id)
    showSnack('Đã gỡ liên kết CRM. Thành viên vẫn ở trong nhóm Zalo.', 'success')
  } catch (err) {
    showSnack('Lỗi khi gỡ liên kết CRM', 'error')
  } finally {
    unlinkingEditingCustomerId.value = ''
  }
}

async function removeGroupCustomer(custID: string, zaloUserID?: string) {
  try {
    const payload: any = {}
    if (custID) {
      payload.customer_ids = [custID]
    } else if (zaloUserID) {
      payload.zalo_user_ids = [zaloUserID]
    } else {
      return
    }
    await api.delete(`/tenants/${tenantId.value}/crm/groups/${activeGroup.value.id}/members`, {
      data: payload
    })
    if (custID) {
      activeGroup.value.customers = (activeGroup.value.customers || []).filter((c: any) => c.id !== custID)
    }
    showSnack('Đã gỡ khách hàng khỏi nhóm', 'success')
    await fetchGroups()
    await fetchLiveMembers(activeGroup.value.id)
  } catch (err) {
    showSnack('Lỗi khi gỡ khách hàng', 'error')
  }
}

// Invite Customer (Create verify token)
async function createInvite() {
  const { valid } = await inviteFormRef.value?.validate() || {}
  if (!valid) return

  creatingInvite.value = true
  try {
    const { data } = await api.post(`/tenants/${tenantId.value}/crm/customers/invite`, {
      name: inviteForm.value.name,
      phone_number: inviteForm.value.phone_number
    })
    inviteDialog.value = false
    openQrDialog(data, inviteForm.value.channel)
    await fetchCustomers()
  } catch (err) {
    showSnack('Lỗi tạo mã xác thực', 'error')
  } finally {
    creatingInvite.value = false
  }
}

function showPendingQR(c: any) {
  openQrDialog(c)
}

// Approve Customer & Assign ma_khach_hang
function openApproveDialog(c: any) {
  customerToApprove.value = c
  approveForm.value = { customer_codes: customerCodesOf(c), group_ids: [] }
  approveDialog.value = true
}

async function approveCustomer() {
  const { valid } = await approveFormRef.value?.validate() || {}
  if (!valid) return

  approvingCustomer.value = true
  try {
    const eligible = new Set(approvableCustomerGroups.value.map(group => group.id))
    const groupIds = approveForm.value.group_ids.filter(id => eligible.has(id))
    approveForm.value.group_ids = groupIds
    await api.post(`/tenants/${tenantId.value}/crm/customers/${customerToApprove.value.id}/approve`, {
      customer_codes: approveForm.value.customer_codes,
      group_ids: groupIds
    })
    showSnack(`Đã duyệt khách hàng với mã ${approveForm.value.customer_codes.join(', ')}`, 'success')
    approveDialog.value = false
    await fetchCustomers()
    await fetchGroups() // reload groups members counts
  } catch (err) {
    showSnack('Lỗi phê duyệt khách hàng', 'error')
  } finally {
    approvingCustomer.value = false
  }
}

async function deleteCustomer(id: string) {
  if (!confirm('Bạn có chắc muốn hủy liên kết/xóa khách hàng này?')) return
  try {
    await api.delete(`/tenants/${tenantId.value}/crm/customers/${id}`)
    showSnack('Đã xóa khách hàng thành công', 'success')
    await fetchCustomers()
    await fetchGroups()
  } catch (err) {
    showSnack('Lỗi khi xóa khách hàng', 'error')
  }
}

function showSnack(text: string, color: string) {
  snackText.value = text
  snackColor.value = color
  snack.value = true
}

// CRM Group ERP endpoint permissions management
const permsDialog = ref(false)
const activeGroupForPerms = ref<any>(null)
const groupEndpoints = ref<any[]>([])
const loadingGroupEndpoints = ref(false)
const savingGroupEndpoints = ref(false)
const groupFilterModal = ref(false)
const missingGroupResources = ref<string[]>([])

// AI Customer Analysis Dialog State & Methods
const aiAnalysisDialog = ref(false)
const selectedCustomer = ref<any>(null)
const analysisResult = ref('')
const analysisModel = ref('')
const analysisProvider = ref('')
const loadingAnalysis = ref(false)

function openAIAnalysis(customer: any) {
  selectedCustomer.value = customer
  analysisResult.value = ''
  analysisModel.value = ''
  analysisProvider.value = ''
  aiAnalysisDialog.value = true
  fetchAnalysis()
}

async function fetchAnalysis() {
  if (!selectedCustomer.value) return
  loadingAnalysis.value = true
  try {
    const { data } = await api.post(`/tenants/${tenantId.value}/crm/customers/${selectedCustomer.value.id}/ai-analysis`)
    analysisResult.value = data.analysis || ''
    analysisModel.value = data.model || ''
    analysisProvider.value = data.provider || ''
  } catch (err: any) {
    analysisResult.value = ''
    showSnack(err.response?.data?.error || 'Phân tích thất bại', 'error')
  } finally {
    loadingAnalysis.value = false
  }
}

const formattedAnalysis = computed(() => {
  if (!analysisResult.value) return ''
  let text = analysisResult.value
  
  // Escape HTML first to prevent XSS
  text = text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    
  // Replace headings: ### -> h6, ## -> h5, # -> h4
  text = text.replace(/^### (.*?)$/gm, '<h6 class="text-subtitle-1 font-weight-bold mt-4 mb-2 text-teal-darken-3">$1</h6>')
  text = text.replace(/^## (.*?)$/gm, '<h5 class="text-h6 font-weight-bold mt-4 mb-2 text-teal-darken-3">$1</h5>')
  text = text.replace(/^# (.*?)$/gm, '<h4 class="text-h5 font-weight-bold mt-4 mb-2 text-teal-darken-4">$1</h4>')
  
  // Replace bold: **text** -> <strong>text</strong>
  text = text.replace(/\*\*(.*?)\*\*/g, '<strong class="font-weight-black text-teal-darken-4">$1</strong>')
  
  // Replace bullet points: - item or * item -> <li>
  text = text.replace(/^[-\*] (.*?)$/gm, '<li class="ml-4 mb-1">$1</li>')
  
  // Replace paragraph break
  text = text.replace(/\n/g, '<br>')
  
  return text
})

function copyAnalysis() {
  if (!analysisResult.value) return
  navigator.clipboard.writeText(analysisResult.value)
  showSnack('Đã sao chép báo cáo vào clipboard', 'success')
}

const scopeOptions = [
  { title: 'Tất cả', value: 'all' },
  { title: 'Của họ (OWN)', value: 'own' },
  { title: 'Phân công (ASSIGNED)', value: 'assigned' },
]

const resourceLabels: Record<string, string> = {
  products: '🛍 Sản phẩm',
  inventory: '📦 Tồn kho',
  orders: '📋 Đơn hàng',
  customers: '👥 Khách hàng',
  debt: '💰 Công nợ',
  order_create: '🛒 Tạo đơn (chatbot)',
  order_update: '✏️ Sửa đơn (chatbot)',
  order_cancel: '🚫 Huỷ đơn (chatbot)',
}

function resourceLabel(r: string): string {
  return resourceLabels[r] || r
}

const ownersDialog = ref(false)
const ownersGroup = ref<{ id: string; name: string } | null>(null)
function openOwnersDialog(g: any) {
  ownersGroup.value = { id: g.id, name: g.name }
  ownersDialog.value = true
}
function onOwnersSaved(groupId: string, count: number) {
  const group = groups.value.find((g: any) => g.id === groupId)
  if (group) group.owner_count = count
  showSnack(count ? `Đã lưu ${count} chủ nhóm. Nhóm sẽ nhận đơn không giá.` : 'Đã bỏ chủ nhóm. Nhóm sẽ thấy giá như trước.', 'success')
}

async function openGroupPermissionsDialog(g: any) {
  activeGroupForPerms.value = g
  permsDialog.value = true
  await loadGroupEndpoints(g.id)
}

async function fetchListTenNhomVthh() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/list-ten-nhom-vthh`)
    listTenNhomVthh.value = data || []
  } catch (err: any) {
    const errMsg = err.response?.data?.message || 'Không thể tải danh sách nhóm sản phẩm'
    showSnack(errMsg, 'error')
  }
}

async function fetchListNhanHieu() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/list-nhan-hieu`)
    listNhanHieu.value = data || []
  } catch (err: any) {
    // A not-yet-synced cache is non-fatal here — the brand selector just shows
    // no options; surfacing the backend message helps the admin run the sync.
    const errMsg = err.response?.data?.message || 'Không thể tải danh sách nhãn hiệu'
    showSnack(errMsg, 'error')
  }
}

async function loadGroupEndpoints(groupId: string) {
  loadingGroupEndpoints.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/groups/${groupId}/erp/endpoints`)
    groupEndpoints.value = (data.endpoints || []).map((ep: any) => {
      const groupsArr = ep.product_groups
        ? ep.product_groups.split(',').map((g: string) => g.trim()).filter((g: string) => g)
        : []
      const brandsArr = ep.brands
        ? ep.brands.split(',').map((b: string) => b.trim()).filter((b: string) => b)
        : []
      return {
        ...ep,
        scope_type: 'own', // Enforce 'own' scope for GMF groups
        product_groups_arr: groupsArr,
        brands_arr: brandsArr,
        // Default a not-yet-configured resource to "all brands" (no restriction).
        all_brands: ep.all_brands ?? true,
      }
    })
  } catch (err) {
    showSnack(t('crm_load_perms_error'), 'error')
  } finally {
    loadingGroupEndpoints.value = false
  }
}

async function saveGroupEndpoints() {
  if (!canEditGroupBotERP.value) return
  // Block save when an enabled product/inventory endpoint has no VTHH filter.
  const missing = findEndpointsMissingGroups(groupEndpoints.value)
  if (missing.length > 0) {
    missingGroupResources.value = missing
    groupFilterModal.value = true
    return
  }

  // Block save when an enabled product/inventory endpoint made no brand choice
  // (neither "all brands" nor a specific list). Runtime still treats empty as
  // "all", so this requirement is enforced only here at save time.
  const missingBrands = findEndpointsMissingBrands(groupEndpoints.value)
  if (missingBrands.length > 0) {
    showSnack(
      t('erp_brands_required', { resources: missingBrands.map(resourceLabel).join(', ') }),
      'error',
    )
    return
  }

  savingGroupEndpoints.value = true
  try {
    const payload = groupEndpoints.value.map((ep: any) => {
      const epCopy = { ...ep }
      if (epCopy.product_groups_arr) {
        epCopy.product_groups = epCopy.product_groups_arr.join(',')
        delete epCopy.product_groups_arr
      }
      // Serialize brands; "all brands" stores an empty list (runtime = no filter).
      epCopy.brands = epCopy.all_brands ? '' : (epCopy.brands_arr || []).join(',')
      delete epCopy.brands_arr
      return epCopy
    })
    await api.put(`/tenants/${tenantId.value}/crm/groups/${activeGroupForPerms.value.id}/erp/endpoints`, {
      endpoints: payload
    })
    showSnack(t('crm_save_perms_success'), 'success')
    // Reload endpoints from database to sync frontend state and Live Diagram visual state
    await loadGroupEndpoints(activeGroupForPerms.value.id)
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('error'), 'error')
  } finally {
    savingGroupEndpoints.value = false
  }
}

function isGroupEndpointEnabled(resource: string): boolean {
  const ep = groupEndpoints.value.find(e => e.resource === resource)
  return ep ? ep.is_enabled : false
}

function hasAnyGroupEndpointEnabled(): boolean {
  return groupEndpoints.value.some(e => e.is_enabled)
}

function getGroupProductGroups(resource: string): string {
  const ep = groupEndpoints.value.find(e => e.resource === resource)
  if (!ep) return ''
  if (ep.product_groups_arr) {
    return ep.product_groups_arr.join(', ')
  }
  return ep.product_groups || ''
}

function getGroupBrands(resource: string): string {
  const ep = groupEndpoints.value.find(e => e.resource === resource)
  if (!ep) return ''
  if (ep.all_brands) return t('erp_endpoint_all_brands')
  if (ep.brands_arr && ep.brands_arr.length) return ep.brands_arr.join(', ')
  return ep.brands || ''
}
</script>

<style scoped>
.managed-unverified-title {
  margin: 0;
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.4;
}

.personal-roster-card {
  overflow: hidden;
}

.personal-roster-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px 16px;
  padding: 12px 16px;
}

.personal-roster-heading {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex: 1 1 260px;
}

.personal-roster-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 8px;
  background: rgba(var(--v-theme-primary), 0.1);
  flex-shrink: 0;
}

.personal-roster-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  min-width: 0;
}

.personal-roster-title {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: normal;
  color: rgba(var(--v-theme-on-surface), 0.9);
}

.personal-roster-count {
  font-size: 0.75rem;
  height: 22px;
  padding: 0 8px;
}

.personal-roster-controls {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 0 1 500px;
  min-width: 240px;
  max-width: 100%;
}

.personal-roster-search :deep(.v-field) {
  font-size: 0.875rem;
  border-radius: 8px;
}

.personal-roster-search :deep(.v-field__input) {
  font-size: 0.875rem;
  line-height: 1.5;
}

.personal-roster-search :deep(input::placeholder) {
  font-size: 0.875rem;
  opacity: 0.7;
}

.personal-roster-search :deep(.v-field__prepend-inner .v-icon) {
  font-size: 18px;
  opacity: 0.65;
}

.personal-roster-state {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 14px 16px;
  font-size: 0.875rem;
  line-height: 1.45;
  color: rgba(var(--v-theme-on-surface), 0.65);
}

.personal-roster-state--error {
  color: rgb(var(--v-theme-error));
  background: rgba(var(--v-theme-error), 0.06);
}

.personal-roster-list {
  max-height: 312px;
  overflow-y: auto;
  background: transparent;
}

.personal-roster-list :deep(.v-list-item) {
  min-height: 54px;
  padding: 9px 16px;
  grid-template-columns: auto minmax(0, 1fr) auto;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.personal-roster-list :deep(.v-list-item:last-child) {
  border-bottom: none;
}

.personal-roster-list :deep(.v-list-item__content) {
  min-width: 0;
}

.personal-roster-list :deep(.v-list-item__prepend > .v-list-item__spacer) {
  width: 12px;
}

.personal-roster-list :deep(.v-list-item__append) {
  margin-inline-start: 12px;
}

.personal-roster-list :deep(.v-list-item__append > .v-list-item__spacer) {
  display: none;
}

.personal-roster-avatar {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  background: rgba(var(--v-theme-primary), 0.08);
  flex-shrink: 0;
}

.personal-roster-list :deep(.v-list-item-title) {
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.35;
  letter-spacing: normal;
  color: rgba(var(--v-theme-on-surface), 0.9);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.personal-roster-item-name {
  display: inline;
}

.personal-roster-list :deep(.v-list-item-subtitle) {
  display: block;
  font-size: 0.75rem;
  font-weight: 400;
  line-height: 1.4;
  letter-spacing: normal;
  opacity: 1;
  color: rgba(var(--v-theme-on-surface), 0.64);
  margin-top: 2px;
}

.personal-roster-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 6px;
  min-width: 0;
}

.personal-roster-channel {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  max-width: 100%;
}

.personal-roster-meta-icon {
  flex-shrink: 0;
  opacity: 0.75;
}

.personal-roster-meta-sep {
  opacity: 0.5;
}

.personal-roster-id {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.71875rem;
  line-height: 1.35;
  padding: 1px 6px;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  color: rgba(var(--v-theme-on-surface), 0.72);
}

.personal-roster-action {
  height: 30px !important;
  padding: 0 12px !important;
  font-size: 0.8125rem;
  letter-spacing: normal;
  white-space: nowrap;
  flex-shrink: 0;
}

.personal-roster-footer {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 16px;
  font-size: 0.75rem;
  line-height: 1.4;
  color: rgba(var(--v-theme-on-surface), 0.65);
  background: rgba(var(--v-theme-on-surface), 0.02);
}

@media (max-width: 640px) {
  .personal-roster-header {
    padding: 12px;
  }

  .personal-roster-controls {
    flex: 1 1 100%;
    min-width: 0;
  }

  .personal-roster-list :deep(.v-list-item) {
    padding: 9px 12px;
  }

  .personal-roster-list :deep(.v-list-item-title) {
    white-space: normal;
    display: -webkit-box;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow-wrap: anywhere;
  }

  .personal-roster-action {
    padding: 0 10px !important;
    font-size: 0.75rem;
  }
}

.v-table {
  border-radius: 4px;
}

.crm-groups-table-container {
  container-type: inline-size;
  container-name: crm-groups;
}

.crm-groups-table :deep(thead th) {
  white-space: nowrap;
}

.crm-groups-table :deep(th),
.crm-groups-table :deep(td) {
  padding-inline: 12px;
}

.crm-groups-table :deep(th:first-child),
.crm-groups-table :deep(td:first-child) {
  padding-inline-start: 16px;
}

.crm-groups-table :deep(th:last-child),
.crm-groups-table :deep(td:last-child) {
  padding-inline-end: 16px;
}

.crm-col-name {
  min-width: 300px;
}

.crm-group-title-row {
  container-type: inline-size;
  display: flex;
  align-items: center;
  gap: 6px;
}

.crm-group-name {
  min-width: 0;
  line-height: 1.35;
}

.crm-group-account {
  max-width: min(25%, 8rem);
}

.crm-group-account :deep(.v-chip__content) {
  min-width: 0;
}

.crm-group-codes {
  flex-shrink: 0;
  min-width: 0;
  padding-inline: 8px;
}

.crm-group-code-preview {
  max-width: clamp(3rem, 20cqi, 8rem);
}

.crm-group-code-list {
  overflow-wrap: anywhere;
}

@container (max-width: 360px) {
  .crm-group-zalo-label {
    display: none;
  }
}

.crm-col-desc {
  width: 22%;
  min-width: 170px;
  max-width: 300px;
}

.crm-desc-text {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  overflow-wrap: anywhere;
  line-height: 1.4;
}

.crm-col-members,
.crm-col-date,
.crm-col-actions {
  width: 1%;
  white-space: nowrap;
}

.crm-member-chip {
  flex-shrink: 0;
}

.crm-personal-member-button {
  min-width: 0;
  white-space: nowrap;
}

.personal-member-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.crm-member-label-full {
  display: none;
}

.crm-member-label-short {
  display: inline;
}

@container crm-groups (min-width: 1120px) {
  .crm-member-label-full {
    display: inline;
  }

  .crm-member-label-short {
    display: none;
  }
}
.v-list-item {
  border-bottom: 1px solid rgba(0, 0, 0, 0.05);
}
.brand-all-checkbox :deep(.v-label) {
  font-size: 0.7rem;
  opacity: 0.9;
}
/* Center the brand chip inside the plain select so it doesn't hug the underline */
.brand-select :deep(.v-field__input) {
  align-items: center;
  padding-top: 2px;
  padding-bottom: 2px;
  min-height: 28px;
}
.brand-select :deep(.v-field__input > .text-truncate) {
  display: inline-flex;
  align-items: center;
}

.scopes-card {
  background-color: #fafafa;
  border-color: #e0e0e0 !important;
}
.v-theme--dark .scopes-card {
  background-color: #252525;
  border-color: #333333 !important;
}
.erp-visual-graph {
  background-color: #f8fafc;
  border-color: #e2e8f0 !important;
  transition: all 0.3s ease;
}
.v-theme--dark .erp-visual-graph {
  background-color: #1a1a1a;
  border-color: #333333 !important;
}
.graph-node {
  transition: all 0.3s ease;
  z-index: 2;
}
.graph-node:hover {
  transform: translateY(-2px);
}
.graph-node-card {
  background-color: #ffffff;
}
.v-theme--dark .graph-node-card {
  background-color: #242424;
}
.graph-arrow {
  position: relative;
  height: 3px;
}
.arrow-line {
  height: 3px;
  background: #cbd5e1;
  width: 100%;
  position: absolute;
  top: 50%;
  left: 0;
  transform: translateY(-50%);
}
.v-theme--dark .arrow-line {
  background: #334155;
}
.animated-flow {
  background: linear-gradient(90deg, #3f51b5, #cbd5e1);
  background-size: 200% 100%;
  animation: dataflow 1.5s linear infinite;
}
.v-theme--dark .animated-flow {
  background: linear-gradient(90deg, #334155 0%, #818cf8 40%, #ffffff 50%, #818cf8 60%, #334155 100%);
}
.animated-flow-success {
  background: linear-gradient(90deg, #4caf50, #cbd5e1);
  background-size: 200% 100%;
  animation: dataflow 1.5s linear infinite;
}
.v-theme--dark .animated-flow-success {
  background: linear-gradient(90deg, #334155 0%, #4caf50 40%, #a7f3d0 50%, #4caf50 60%, #334155 100%);
}
.arrow-tip {
  position: absolute;
  right: -6px;
  top: 50%;
  transform: translateY(-50%);
  margin-top: -1px;
  z-index: 1;
  display: flex !important;
  align-items: center;
  justify-content: center;
}
.graph-arrow-label {
  background-color: #ffffff;
}
.v-theme--dark .graph-arrow-label {
  background-color: #1a1a1a;
}

.cloudify-card {
  overflow: hidden;
}

.cloudify-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 14px 16px;
}

.cloudify-toolbar-filters {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  flex: 1 1 320px;
  min-width: 0;
}

.cloudify-search {
  flex: 1 1 240px;
  max-width: 340px;
  min-width: 200px;
}

.cloudify-status-filter {
  flex: 0 1 190px;
  min-width: 165px;
}

.cloudify-search :deep(.v-field),
.cloudify-status-filter :deep(.v-field) {
  font-size: 0.875rem;
  border-radius: 8px;
}

.cloudify-search :deep(.v-field__input),
.cloudify-status-filter :deep(.v-field__input) {
  font-size: 0.875rem;
  line-height: 1.5;
}

.cloudify-search :deep(input::placeholder) {
  font-size: 0.875rem;
  opacity: 0.7;
}

.cloudify-search :deep(.v-field__prepend-inner .v-icon) {
  font-size: 18px;
  opacity: 0.65;
}

.cloudify-toolbar-btn {
  height: 38px !important;
  padding: 0 16px !important;
  font-size: 0.875rem !important;
  font-weight: 500;
  letter-spacing: normal;
  white-space: nowrap;
  flex-shrink: 0;
}

.cloudify-table-wrap {
  overflow-x: auto;
  -webkit-overflow-scrolling: touch;
}

.cloudify-table :deep(table) {
  width: 100%;
}

.cloudify-table :deep(thead th) {
  white-space: nowrap;
  font-size: 0.8125rem;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.72);
  background: rgba(var(--v-theme-on-surface), 0.025);
  letter-spacing: normal;
}

.cloudify-table :deep(th),
.cloudify-table :deep(td) {
  padding: 10px 12px;
  vertical-align: middle;
  font-size: 0.875rem;
}

.cloudify-table :deep(tbody tr > td) {
  height: auto;
}

.cloudify-table :deep(th:first-child),
.cloudify-table :deep(td:first-child) {
  padding-inline-start: 16px;
}

.cloudify-table :deep(th:last-child),
.cloudify-table :deep(td:last-child) {
  padding-inline-end: 16px;
}

.cloudify-col-code,
.cloudify-col-region,
.cloudify-col-phone,
.cloudify-col-status,
.cloudify-col-verify,
.cloudify-col-actions {
  width: 1%;
  white-space: nowrap;
}

.cloudify-code-chip {
  width: max-content;
  max-width: 260px;
  height: auto !important;
  min-height: 24px;
  padding: 3px 10px !important;
  font-size: 0.75rem;
  line-height: 1.35;
  letter-spacing: normal;
  white-space: normal;
  overflow: visible;
}

.cloudify-code-chip :deep(.v-chip__content) {
  white-space: normal;
  overflow: visible;
  text-overflow: unset;
  overflow-wrap: break-word;
}

.cloudify-col-name {
  min-width: 160px;
}

.cloudify-name-text {
  display: block;
  line-height: 1.4;
  overflow-wrap: break-word;
}

.cloudify-col-address {
  min-width: 220px;
}

.cloudify-address-text {
  font-size: 0.8125rem;
  line-height: 1.45;
  white-space: normal;
  overflow-wrap: break-word;
}

.cloudify-phone-num {
  font-variant-numeric: tabular-nums;
}

.cloudify-region-chip,
.cloudify-status-chip {
  max-width: none;
  white-space: nowrap;
  letter-spacing: normal;
}

.cloudify-region-chip :deep(.v-chip__content),
.cloudify-status-chip :deep(.v-chip__content) {
  overflow: visible;
  text-overflow: unset;
}

.cloudify-verify-wrap {
  display: inline-flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  white-space: nowrap;
}

.cloudify-verify-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.75rem;
  font-weight: 600;
  line-height: 1.3;
  padding: 3px 8px;
  border-radius: 6px;
  background: rgba(0, 150, 136, 0.1);
  color: #00796b;
  white-space: nowrap;
}

.v-theme--dark .cloudify-verify-code {
  background: rgba(77, 182, 172, 0.16);
  color: #80cbc4;
}

.cloudify-qr-btn {
  flex-shrink: 0;
}

.cloudify-action-btn {
  height: 30px !important;
  padding: 0 12px !important;
  font-size: 0.8125rem !important;
  font-weight: 500;
  letter-spacing: normal;
  white-space: nowrap;
}

.cloudify-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  padding: 10px 16px;
}

.cloudify-pagination :deep(.v-btn) {
  font-size: 0.8125rem;
  font-weight: 500;
  letter-spacing: normal;
}

.assign-customer-banner {
  background: rgba(var(--v-theme-on-surface), 0.04);
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

@media (max-width: 640px) {
  .cloudify-toolbar {
    padding: 12px;
  }

  .cloudify-search,
  .cloudify-status-filter,
  .cloudify-toolbar-btn {
    flex: 1 1 100%;
    max-width: 100%;
    min-width: 0;
  }

  .cloudify-footer {
    padding: 10px 12px;
  }
}

@keyframes dataflow {
  0% { background-position: 100% 0; }
  100% { background-position: -100% 0; }
}
</style>
