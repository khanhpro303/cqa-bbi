<template>
  <div>
    <ModuleHero scene="users" :title="$t('nav_users')">
      <template #actions>
        <v-btn v-if="currentTab === 'users'" color="primary" prepend-icon="mdi-account-plus" data-guide="users-create" @click="inviteDialog = true">
          {{ $t('create_user') }}
        </v-btn>
        <v-btn v-else color="teal" prepend-icon="mdi-plus" @click="whitelistDialog = true; whitelistForm = { name: '', zalo_user_id: '', mode: 'qr', selectedOA: activeZaloOAs.length > 0 ? activeZaloOAs[0].external_id : '', user_id: '' }">
          {{ $t('users_add_whitelist_btn') }}
        </v-btn>
      </template>
    </ModuleHero>

    <v-tabs v-model="currentTab" color="primary" class="mb-4" show-arrows>
      <v-tab value="users">{{ $t('users_system_tab') }}</v-tab>
      <v-tab value="whitelist" data-guide="users-zalo">{{ $t('users_whitelist_tab') }}</v-tab>
    </v-tabs>

    <v-window v-model="currentTab">
      <v-window-item value="users" class="pt-2">
        <v-card>
          <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
            <v-table density="compact" class="users-table" style="min-width: 780px;">
            <thead>
              <tr>
                <th>{{ $t('display_name') }}</th>
                <th>{{ $t('email') }}</th>
                <th>{{ $t('role') }}</th>
                <th style="min-width: 240px;">{{ $t('users_whitelist_mapping_col') }}</th>
                <th class="text-end">{{ $t('actions') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="u in userStore.users" :key="u.user_id">
                <td>
                  <div class="d-flex align-center ga-3">
                    <IdentityAvatar :name="u.name || u.email" :src="systemUserAvatar(u.user_id)" size="32" />
                    <span>{{ u.name }}</span>
                  </div>
                </td>
                <td>{{ u.email }}</td>
                <td>
                  <v-select
                    :model-value="u.role"
                    :items="roleOptions"
                    density="compact"
                    variant="plain"
                    hide-details
                    style="max-width: 140px"
                    :disabled="!isOwner || u.user_id === authStore.user?.id"
                    @update:model-value="changeRole(u.user_id, $event)"
                  />
                </td>
                <td>
                  <v-autocomplete
                    v-if="canManageMembers"
                    :model-value="mappedWhitelistIdsForUser(u.user_id)"
                    :items="whitelistOptionsForUser(u.user_id)"
                    item-title="title"
                    item-value="id"
                    :custom-filter="filterWhitelistOption"
                    :placeholder="$t('users_whitelist_pick_staff')"
                    :no-data-text="$t('users_whitelist_empty')"
                    :menu-props="{ minWidth: 300, maxWidth: 400, maxHeight: 320 }"
                    multiple
                    chips
                    closable-chips
                    clear-on-select
                    single-line
                    density="compact"
                    variant="plain"
                    hide-details
                    class="users-inline-picker users-inline-picker--multi"
                    :loading="Boolean(savingUserWhitelist[u.user_id])"
                    :disabled="Boolean(savingUserWhitelist[u.user_id])"
                    :data-testid="`user-whitelist-select-${u.user_id}`"
                    @update:model-value="ids => updateUserWhitelistMappings(u.user_id, ids)"
                  >
                    <template #chip="{ props: chipProps, item: chipItem }">
                      <v-chip v-bind="chipProps" size="small" variant="tonal" color="teal" class="users-mapping-chip">
                        <template #prepend>
                          <IdentityAvatar :name="chipItem.name" :src="chipItem.avatar" size="18" class="mr-1" />
                        </template>
                        {{ chipItem.name }}
                      </v-chip>
                    </template>
                    <template #item="{ props: itemProps, item: listItem }">
                      <v-list-item v-bind="itemProps" :disabled="listItem.disabled" :title="undefined" density="comfortable">
                        <template #prepend>
                          <IdentityAvatar :name="listItem.name" :src="listItem.avatar" size="28" class="mr-3" />
                        </template>
                        <v-list-item-title class="text-body-2 font-weight-medium">{{ listItem.name }}</v-list-item-title>
                        <v-list-item-subtitle class="text-caption">
                          <span v-if="listItem.channelName">OA: {{ listItem.channelName }}</span>
                          <span v-if="listItem.status !== 'active'">{{ listItem.channelName ? ' · ' : '' }}{{ $t(listItem.status === 'revoked' ? 'users_whitelist_status_revoked' : 'users_whitelist_status_pending') }}</span>
                          <span v-if="listItem.mappedOtherUser">{{ (listItem.channelName || listItem.status !== 'active') ? ' · ' : '' }}{{ $t('users_whitelist_mapped_other', { name: listItem.mappedOtherUser }) }}</span>
                        </v-list-item-subtitle>
                        <template v-if="mappedWhitelistIdsForUser(u.user_id).includes(listItem.id)" #append>
                          <v-icon size="18" color="teal">mdi-check</v-icon>
                        </template>
                      </v-list-item>
                    </template>
                  </v-autocomplete>
                  <div v-else class="d-flex flex-wrap ga-1">
                    <v-chip v-for="w in mappedWhitelistItemsForUser(u.user_id)" :key="w.id" size="small" variant="tonal" color="teal">
                      <template #prepend>
                        <IdentityAvatar :name="w.name" :src="w.avatar" size="18" class="mr-1" />
                      </template>
                      {{ w.name }}
                    </v-chip>
                    <span v-if="mappedWhitelistItemsForUser(u.user_id).length === 0" class="text-medium-emphasis">—</span>
                  </div>
                </td>
                <td class="cqa-actions-cell">
                  <div class="cqa-row-actions">
                  <v-btn
                    v-if="canManageMembers"
                    icon="mdi-clipboard-account-outline"
                    size="small"
                    variant="text"
                    title="Cấu hình giao việc"
                    :data-testid="`staff-task-settings-${u.user_id}`"
                    @click="openStaffTaskSettings(u)"
                  />
                  <v-btn
                    v-if="canManageMembers && (u.role === 'member' || (isOwner && u.role === 'admin')) && u.user_id !== authStore.user?.id"
                    icon="mdi-shield-edit"
                    size="small"
                    variant="text"
                    :data-testid="`user-permissions-${u.user_id}`"
                    @click="openPermissions(u)"
                    title="Phân quyền"
                  />
                  <v-btn
                    v-if="canResetPassword(u)"
                    icon="mdi-lock-reset"
                    size="small"
                    variant="text"
                    @click="openResetPassword(u)"
                    title="Đặt lại mật khẩu"
                  />
                  <v-btn
                    v-if="isOwner && u.user_id !== authStore.user?.id"
                    icon="mdi-delete"
                    size="small"
                    color="error"
                    variant="text"
                    @click="confirmRemove(u)"
                  />
                  </div>
                </td>
              </tr>
            </tbody>
            </v-table>
          </div>
        </v-card>
      </v-window-item>

      <v-window-item value="whitelist" class="pt-2">
        <v-alert v-if="activeZaloOAs.length === 0" type="warning" variant="tonal" class="mb-4">
          {{ $t('users_no_active_zalo_oa_alert') }}
        </v-alert>
        <v-alert v-if="personalZaloChannels.length" type="info" variant="tonal" density="compact" icon="mdi-account-switch-outline" class="mb-4">
          {{ $t('users_whitelist_personal_zalo_note', { section: $t('personal_zalo_identity_title') }) }}
          <div class="d-flex flex-wrap ga-2 mt-2">
            <v-btn v-for="channel in personalZaloChannels" :key="channel.id" size="small" variant="tonal"
              :to="{ name: 'channel-detail', params: { tenantId, channelId: channel.id }, hash: '#personal-zalo-staff' }">
              <ChannelLabel :channel-id="channel.id" :channel-type="channel.channel_type" :name="channel.name"
                :avatar-url="channel.avatar_url" size="20" />
            </v-btn>
          </div>
        </v-alert>

        <v-card>
          <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
            <v-table density="compact" class="users-table" style="min-width: 860px;">
            <thead>
              <tr>
                <th>{{ $t('users_whitelist_col_avatar') }}</th>
                <th>{{ $t('users_whitelist_col_name') }}</th>
                <th>{{ $t('users_whitelist_col_zalo_id') }}</th>
                <th style="min-width: 210px;">{{ $t('users_whitelist_col_system_user') }}</th>
                <th>{{ $t('users_whitelist_col_status') }}</th>
                <th>{{ $t('users_whitelist_col_created') }}</th>
                <th class="text-end">{{ $t('users_whitelist_col_actions') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in whitelist" :key="item.id">
                <td>
                  <IdentityAvatar :name="item.name" :src="item.avatar" size="32" />
                </td>
                <td>
                  <div class="font-weight-bold">{{ item.name }}</div>
                  <div v-if="item.channel?.name" class="text-caption text-grey">
                    <ChannelLabel :channel-id="item.channel.id || item.channel_id" :channel-type="item.channel.channel_type" :name="item.channel.name" size="16" />
                  </div>
                </td>
                <td>
                  <code class="text-caption bg-grey-lighten-3 px-1 rounded">{{ item.zalo_user_id || '—' }}</code>
                </td>
                <td>
                  <v-autocomplete
                    v-if="canManageMembers"
                    :model-value="item.user_id || null"
                    :items="systemUserOptions"
                    item-title="title"
                    item-value="value"
                    :custom-filter="filterSystemUserOption"
                    :placeholder="$t('users_whitelist_select_system_user')"
                    :no-data-text="$t('users_whitelist_no_system_users')"
                    :menu-props="{ minWidth: 300, maxWidth: 380, maxHeight: 320 }"
                    clearable
                    single-line
                    density="compact"
                    variant="plain"
                    hide-details
                    class="users-inline-picker users-inline-picker--single"
                    :loading="Boolean(savingWhitelistUser[item.id])"
                    :disabled="Boolean(savingWhitelistUser[item.id])"
                    :data-testid="`whitelist-user-select-${item.id}`"
                    @update:model-value="val => mapWhitelistSystemUser(item, val)"
                  >
                    <template v-if="item.user_id" #prepend-inner>
                      <IdentityAvatar :name="systemUserLabel(item)" :src="systemUserAvatar(item.user_id)" size="24" class="mr-2" />
                    </template>
                    <template #item="{ props: itemProps, item: listItem }">
                      <v-list-item v-bind="itemProps" :title="undefined" density="comfortable">
                        <template #prepend>
                          <IdentityAvatar :name="listItem.name" :src="systemUserAvatar(listItem.value)" size="28" class="mr-3" />
                        </template>
                        <v-list-item-title class="d-flex align-center ga-2 text-body-2 font-weight-medium">
                          <span class="text-truncate">{{ listItem.name }}</span>
                          <v-chip v-if="listItem.role" size="x-small" variant="tonal" class="text-uppercase flex-shrink-0">
                            {{ listItem.role }}
                          </v-chip>
                        </v-list-item-title>
                        <v-list-item-subtitle v-if="listItem.email" class="text-caption">{{ listItem.email }}</v-list-item-subtitle>
                        <template v-if="item.user_id === listItem.value" #append>
                          <v-icon size="18" color="primary">mdi-check</v-icon>
                        </template>
                      </v-list-item>
                    </template>
                  </v-autocomplete>
                  <span v-else-if="item.user_id" class="d-inline-flex align-center ga-2 text-body-2">
                    <IdentityAvatar :name="systemUserLabel(item)" :src="systemUserAvatar(item.user_id)" size="24" />
                    {{ systemUserLabel(item) || item.user_id }}
                  </span>
                  <span v-else class="text-medium-emphasis">—</span>
                </td>
                <td>
                  <v-chip size="x-small" :color="item.status === 'active' ? 'success' : 'warning'" variant="tonal">
                    {{ item.status === 'active' ? $t('users_whitelist_status_linked') : $t(item.status === 'revoked' ? 'users_whitelist_status_revoked' : 'users_whitelist_status_pending') }}
                  </v-chip>
                </td>
                <td>{{ new Date(item.created_at).toLocaleString() }}</td>
                <td class="cqa-actions-cell">
                  <div class="cqa-row-actions">
                  <v-btn
                    v-if="item.status === 'pending'"
                    icon="mdi-qrcode"
                    size="small"
                    color="teal"
                    variant="text"
                    @click="showPendingQR(item)"
                    :title="$t('users_whitelist_tooltip_qr')"
                  />
                  <v-btn
                    icon="mdi-delete"
                    size="small"
                    color="error"
                    variant="text"
                    @click="deleteWhitelist(item.id)"
                    :title="$t('users_whitelist_tooltip_delete')"
                  />
                  </div>
                </td>
              </tr>
              <tr v-if="whitelist.length === 0">
                <td colspan="7" class="text-center py-8 text-grey text-body-2">
                  <v-icon size="40" color="grey-lighten-1" class="mb-2">mdi-shield-account-outline</v-icon>
                  <div>{{ $t('users_whitelist_empty') }}</div>
                  <div class="text-caption text-grey-darken-1 mt-1" style="max-width: 600px; margin: 0 auto;">
                    {{ $t('users_whitelist_empty_desc') }}
                  </div>
                </td>
              </tr>
            </tbody>
            </v-table>
          </div>
        </v-card>
      </v-window-item>
    </v-window>

    <!-- Create user dialog -->
    <v-dialog v-model="inviteDialog" max-width="450">
      <v-card>
        <v-card-title>{{ $t('create_user') }}</v-card-title>
        <v-card-text>
          <v-form ref="createFormRef">
            <v-text-field v-model="inviteForm.name" :label="$t('display_name')" class="mb-2" :rules="[v => !!v || $t('validation_required')]" />
            <v-text-field v-model="inviteForm.email" label="Email" type="email" class="mb-2" :rules="[v => !!v || $t('validation_required'), v => /.+@.+\..+/.test(v) || 'Email invalid']" />
            <v-text-field v-model="inviteForm.password" :label="$t('password')" type="password" class="mb-2" :rules="[v => !!v || $t('validation_required'), v => v.length >= 6 || $t('password_too_short')]" />
            <v-select v-model="inviteForm.role" :items="inviteRoleOptions" :label="$t('role')" class="mb-2" />

            <div v-if="inviteForm.role === 'member' || isOwner" class="mt-2">
              <div class="text-subtitle-2 mb-2">{{ $t('permissions') }}</div>
              <p v-if="inviteForm.role === 'admin'" class="text-body-2 text-medium-emphasis mb-3">{{ $t('users_admin_ai_grants') }}</p>
              <v-select
                v-if="inviteForm.role === 'member'"
                :model-value="matchingPreset(inviteForm.permissions)"
                :items="presetOptions"
                label="Mẫu phân quyền"
                density="compact"
                class="mb-2"
                data-testid="invite-preset"
                @update:model-value="applyPreset(inviteForm.permissions, $event)"
              />
              <v-table density="compact">
                <thead><tr><th>{{ $t('feature') }}</th><th>{{ $t('view') }}</th><th>{{ $t('edit') }}</th></tr></thead>
                <tbody>
                  <tr v-for="feat in permissionFeatures(inviteForm.role)" :key="feat.key">
                    <td class="text-body-2" :title="feat.hint">{{ feat.label }}</td>
                    <td><v-checkbox-btn :aria-label="`${feat.label} — ${$t('view')}`" :model-value="inviteForm.permissions[feat.key].includes('r')" @update:model-value="setPermission(inviteForm.permissions, feat.key, 'r', $event === true)" density="compact" /></td>
                    <td><v-checkbox-btn :aria-label="`${feat.label} — ${$t('edit')}`" :model-value="inviteForm.permissions[feat.key].includes('w')" @update:model-value="setPermission(inviteForm.permissions, feat.key, 'w', $event === true)" density="compact" /></td>
                  </tr>
                </tbody>
              </v-table>
            </div>
          </v-form>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="inviteDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" :loading="inviting" @click="doInvite">{{ $t('create_user') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Add Whitelist Staff Dialog -->
    <v-dialog v-model="whitelistDialog" max-width="500">
      <v-card class="pa-4">
        <v-card-title class="font-weight-bold">{{ $t('users_whitelist_add_title') }}</v-card-title>
        <v-card-text>
          <v-form ref="whitelistFormRef">
            <v-text-field
              v-model="whitelistForm.name"
              :label="$t('users_whitelist_field_name')"
              :hint="$t('users_whitelist_field_name_hint')"
              persistent-hint
              class="mb-4"
              :rules="[v => !!v || $t('validation_required')]"
            />

            <v-autocomplete
              v-model="whitelistForm.user_id"
              :items="systemUserOptions"
              item-title="title"
              item-value="value"
              :custom-filter="filterSystemUserOption"
              :label="$t('users_whitelist_system_user_optional')"
              :placeholder="$t('users_whitelist_select_system_user')"
              :hint="$t('users_whitelist_system_user_hint')"
              :menu-props="{ maxWidth: 440, maxHeight: 300 }"
              persistent-hint
              clearable
              variant="outlined"
              class="mb-4"
              data-testid="whitelist-create-user-select"
            >
              <template #item="{ props: itemProps, item: listItem }">
                <v-list-item v-bind="itemProps" :title="undefined" density="comfortable">
                  <template #prepend>
                    <IdentityAvatar :name="listItem.name" :src="systemUserAvatar(listItem.value)" size="28" class="mr-3" />
                  </template>
                  <v-list-item-title class="d-flex align-center ga-2 text-body-2 font-weight-medium">
                    <span class="text-truncate">{{ listItem.name }}</span>
                    <v-chip v-if="listItem.role" size="x-small" variant="tonal" class="text-uppercase flex-shrink-0">
                      {{ listItem.role }}
                    </v-chip>
                  </v-list-item-title>
                  <v-list-item-subtitle v-if="listItem.email" class="text-caption">{{ listItem.email }}</v-list-item-subtitle>
                </v-list-item>
              </template>
            </v-autocomplete>

            <v-radio-group v-model="whitelistForm.mode" inline class="mb-2">
              <v-radio :label="$t('users_whitelist_radio_qr')" value="qr" color="teal" />
              <v-radio :label="$t('users_whitelist_radio_direct')" value="direct" color="teal" />
            </v-radio-group>

            <v-expand-transition>
              <div>
                <ChannelSelect
                  v-if="activeZaloOAs.length > 1"
                  v-model="whitelistForm.selectedOA"
                  :items="activeZaloOAs"
                  item-title="name"
                  item-value="external_id"
                  item-channel-id="id"
                  :label="$t('users_whitelist_select_oa')"
                  class="mb-2"
                />
                
                <div v-if="whitelistForm.mode === 'direct'">
                  <v-text-field
                    v-model="whitelistForm.zalo_user_id"
                    :label="$t('users_whitelist_field_zalo_id')"
                    :hint="$t('users_whitelist_field_zalo_id_hint')"
                    persistent-hint
                    class="mb-2"
                    :rules="[v => !!v || $t('validation_required')]"
                  />
                </div>
                <div v-else>
                  <div class="text-caption text-grey-darken-1 mb-2">
                    {{ $t('users_whitelist_qr_instruction') }}
                  </div>
                </div>
              </div>
            </v-expand-transition>
          </v-form>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="whitelistDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="teal" :loading="creatingWhitelist" @click="addWhitelist">
            {{ whitelistForm.mode === 'qr' ? $t('users_whitelist_btn_create_link') : $t('users_whitelist_btn_add_direct') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- QR Code / Instruction Verification Dialog -->
    <v-dialog v-model="qrDialog" max-width="480">
      <v-card class="pa-6 text-center">
        <v-card-title class="font-weight-bold text-h6 justify-center">{{ $t('users_whitelist_qr_dialog_title') }}</v-card-title>
        <v-card-text>
          <div class="text-body-1 font-weight-bold mb-1 text-teal">{{ $t('users_whitelist_qr_employee', { name: activeInvite?.name }) }}</div>
          <div class="text-body-2 text-grey-darken-1 mb-4">
            {{ $t('users_whitelist_qr_desc') }}
          </div>

          <!-- QR code container -->
          <div class="d-flex justify-center mb-4">
            <v-card variant="outlined" class="pa-2" style="border-color: #008fe5 !important;">
              <v-img
                v-if="whitelistForm.selectedOA || (activeZaloOAs.length > 0)"
                :src="`https://api.qrserver.com/v1/create-qr-code/?size=200x200&data=${encodeURIComponent('https://zalo.me/' + (whitelistForm.selectedOA || activeZaloOAs[0].external_id))}`"
                width="200"
                height="200"
              />
              <div v-else class="pa-6 text-caption text-grey">{{ $t('users_whitelist_no_oa_selected') }}</div>
            </v-card>
          </div>

          <!-- Instruction code card -->
          <v-card color="teal-lighten-5" class="pa-4 mb-4" variant="flat">
            <div class="text-caption text-grey-darken-2 mb-1">{{ $t('users_whitelist_syntax_title') }}</div>
            <div class="text-h5 font-weight-black text-teal" style="letter-spacing: 1px;">
              verify {{ activeInvite?.verify_token }}
            </div>
          </v-card>

          <v-divider class="mb-4" />

          <div class="text-left text-body-2">
            <div class="font-weight-bold mb-1">{{ $t('users_whitelist_steps_title') }}</div>
            <ol class="pl-4">
              <li class="mb-1">{{ $t('users_whitelist_step_1') }}</li>
              <li>{{ $t('users_whitelist_step_2') }}</li>
              <li>{{ $t('users_whitelist_step_3') }}</li>
            </ol>
          </div>
        </v-card-text>
        <v-card-actions class="justify-center">
          <v-btn color="teal" variant="elevated" class="px-6" @click="qrDialog = false; fetchWhitelist()">{{ $t('users_whitelist_btn_complete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Remove confirm -->
    <v-dialog v-model="removeDialog" max-width="400">
      <v-card>
        <v-card-title>{{ $t('confirm') }}</v-card-title>
        <v-card-text>{{ $t('confirm_remove_user') }} <strong>{{ removeTarget?.email }}</strong>?</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="removeDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" @click="doRemove">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Permissions edit dialog -->
    <v-dialog v-model="permDialog" max-width="450">
      <v-card>
        <v-card-title>{{ $t('permissions') }} — {{ permTarget?.name }}</v-card-title>
        <v-card-text>
          <p v-if="permTarget?.role === 'admin'" class="text-body-2 text-medium-emphasis mb-3">{{ $t('users_admin_ai_grants') }}</p>
          <v-select
            v-if="permTarget?.role === 'member'"
            :model-value="matchingPreset(editPerms)"
            :items="presetOptions"
            label="Mẫu phân quyền"
            density="compact"
            class="mb-2"
            data-testid="edit-preset"
            @update:model-value="applyPreset(editPerms, $event)"
          />
          <v-table density="compact">
            <thead><tr><th>{{ $t('feature') }}</th><th>{{ $t('view') }}</th><th>{{ $t('edit') }}</th></tr></thead>
            <tbody>
              <tr v-for="feat in permissionFeatures(permTarget?.role)" :key="feat.key" :data-testid="`permission-${feat.key}`">
                <td class="text-body-2" :title="feat.hint">{{ feat.label }}</td>
                <td><v-checkbox-btn :aria-label="`${feat.label} — ${$t('view')}`" :model-value="editPerms[feat.key].includes('r')" @update:model-value="setPermission(editPerms, feat.key, 'r', $event === true)" density="compact" /></td>
                <td><v-checkbox-btn :aria-label="`${feat.label} — ${$t('edit')}`" :model-value="editPerms[feat.key].includes('w')" @update:model-value="setPermission(editPerms, feat.key, 'w', $event === true)" density="compact" /></td>
              </tr>
            </tbody>
          </v-table>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="permDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" :loading="savingPerms" data-testid="save-user-permissions" @click="savePermissions">{{ $t('save_settings') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Reset password dialog -->
    <v-dialog v-model="resetDialog" max-width="400">
      <v-card>
        <v-card-title>{{ $t('users_reset_password_title', { name: resetTarget?.name }) }}</v-card-title>
        <v-card-text>
          <v-text-field
            v-model="resetPassword"
            :label="$t('users_reset_password_field')"
            type="password"
            :rules="[v => !!v || $t('validation_required'), v => v.length >= 8 || $t('validation_min_chars', { min: 8 })]"
          />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn @click="resetDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" :loading="resettingPassword" @click="doResetPassword">{{ $t('users_reset_password_btn') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>
    <InternalWorkStaffDialog
      v-model="staffTaskDialog"
      :tenant-id="tenantId"
      :user="staffTaskTarget"
      :users="userStore.users"
      @saved="showSnack('Đã lưu cấu hình giao việc.', 'success')"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useUserStore, type TenantUser } from '../stores/users'
import { PERMISSION_GROUPS, PERMISSION_PRESETS, DEFAULT_MEMBER_PRESET, matchingPreset, parsePermissions, presetPermissions } from '../utils/memberPermissions'
import { useChannelStore } from '../stores/channels'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useI18n } from 'vue-i18n'
import { useTenantEvents } from '../composables/useTenantEvents'
import { buildSystemUserOptions, matchesFoldedSearch, type SystemUserOption } from '../components/chat-memory/labels'
import { safeAvatarUrl } from '../utils/avatar'
import ChannelLabel from '../components/channels/ChannelLabel.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import InternalWorkStaffDialog from '../components/users/InternalWorkStaffDialog.vue'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

const { t } = useI18n()

const route = useRoute()
const userStore = useUserStore()
const authStore = useAuthStore()
// Mirrors the backend: only owners change roles or remove users; admins may
// edit members' permissions and reset members' passwords.
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')
const canManageMembers = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
function canResetPassword(u: TenantUser): boolean {
  if (u.user_id === authStore.user?.id) return false
  return isOwner.value || (canManageMembers.value && u.role === 'member' &&
    !PERMISSION_GROUPS.some(group => group.protected && parsePermissions(u.permissions)[group.key]))
}
const channelStore = useChannelStore()
const tenantId = computed(() => route.params.tenantId as string)

const currentTab = ref('users')
watch(() => route.query?.tab, (tab) => { if (tab === 'users' || tab === 'whitelist') currentTab.value = tab }, { immediate: true })

// Whitelist state
const whitelist = ref<any[]>([])
const loadingWhitelist = ref(false)
let whitelistRequest = 0
const whitelistDialog = ref(false)
const creatingWhitelist = ref(false)
const whitelistForm = ref({ name: '', zalo_user_id: '', mode: 'qr', selectedOA: '', user_id: '' })
const activeInvite = ref<any>(null)
const qrDialog = ref(false)
const whitelistFormRef = ref<any>(null)
const savingWhitelistUser = ref<Record<string, boolean>>({})
const savingUserWhitelist = ref<Record<string, boolean>>({})
const staffTaskDialog = ref(false)
const staffTaskTarget = ref<TenantUser | null>(null)

function openStaffTaskSettings(user: TenantUser) {
  staffTaskTarget.value = user
  staffTaskDialog.value = true
}

const systemUserOptions = computed(() => buildSystemUserOptions(userStore.users))

function filterSystemUserOption(_value: string, queryText: string, item?: { raw?: SystemUserOption }): boolean {
  const raw = item?.raw ?? (item as unknown as SystemUserOption | undefined)
  if (!raw) return false
  return matchesFoldedSearch(queryText, [raw.name, raw.email, raw.role])
}

function mappedWhitelistItemsForUser(userId: string) {
  return whitelist.value.filter(w => w.user_id === userId)
}

// Their own avatar, else their linked Zalo photo: the API decides. The signed-in
// user can change theirs while this page is open.
function systemUserAvatar(userId: string): string {
  if (userId === authStore.user?.id) return authStore.user.avatar || ''
  return userStore.users.find(user => user.user_id === userId)?.avatar || ''
}

// The name the "system users" tab shows, so the initials and color match there and here.
function systemUserLabel(item: { user_id?: string, user_name?: string, user_email?: string }): string {
  return systemUserOptions.value.find(option => option.value === item.user_id)?.name || item.user_name || item.user_email || ''
}

function mappedWhitelistIdsForUser(userId: string): string[] {
  return mappedWhitelistItemsForUser(userId).map(w => w.id)
}

type WhitelistPickerOption = {
  id: string
  name: string
  title: string
  avatar: string
  status: string
  channelName: string
  zaloUserId: string
  mappedOtherUser: string
  disabled: boolean
}

function whitelistOptionsForUser(userId: string): WhitelistPickerOption[] {
  return whitelist.value.map(w => ({
    id: w.id,
    name: w.name,
    title: w.channel?.name ? `${w.name} (${w.channel.name})` : w.name,
    avatar: safeAvatarUrl(w.avatar),
    status: w.status,
    channelName: w.channel?.name || '',
    zaloUserId: w.zalo_user_id || '',
    mappedOtherUser: w.user_id && w.user_id !== userId
      ? (w.user_name || w.user_email || userStore.users.find(u => u.user_id === w.user_id)?.name || w.user_id)
      : '',
    disabled: Boolean(w.user_id && w.user_id !== userId),
  }))
}

function filterWhitelistOption(_value: string, queryText: string, item?: { raw?: WhitelistPickerOption }): boolean {
  const raw = item?.raw ?? (item as unknown as WhitelistPickerOption | undefined)
  if (!raw) return false
  return matchesFoldedSearch(queryText, [raw.name, raw.channelName, raw.zaloUserId, raw.mappedOtherUser])
}

// Computed active Zalo OAs
const activeZaloOAs = computed(() => {
  return channelStore.channels.filter((c: any) => c.channel_type === 'zalo_oa' && c.is_active)
})
// Personal Zalo IDs differ from OA IDs: staff are linked per channel there.
const personalZaloChannels = computed(() =>
  channelStore.channels.filter((c: any) => c.channel_type === 'personal_zalo_import' && c.is_active))

const roleOptions = [
  { title: 'Owner', value: 'owner' },
  { title: 'Admin', value: 'admin' },
  { title: 'Member', value: 'member' },
]

const inviteDialog = ref(false)
const inviting = ref(false)
const inviteForm = ref({ name: '', email: '', password: '', role: 'member', permissions: presetPermissions(DEFAULT_MEMBER_PRESET) as Record<string, string> })
// Only owners create admins (the backend enforces it too).
const inviteRoleOptions = computed(() => isOwner.value ? roleOptions.filter(r => r.value !== 'owner') : roleOptions.filter(r => r.value === 'member'))
const presetOptions = [
  ...PERMISSION_PRESETS.map(p => ({ title: p.label, value: p.key })),
  { title: 'Tùy chỉnh', value: '' },
]
function applyPreset(target: Record<string, string>, key: string | null) {
  const perms = key ? presetPermissions(key) : null
  if (!perms) return
  for (const group of PERMISSION_GROUPS) {
    if (!group.protected) target[group.key] = perms[group.key] || ''
  }
}
const createFormRef = ref<any>(null)
function permissionFeatures(role: string | undefined) {
  if (role !== 'member' && role !== 'admin') return []
  return PERMISSION_GROUPS.filter(group => group.protected ? isOwner.value : role === 'member')
}

function editablePermissions(role: string, permissions: Record<string, string>) {
  return Object.fromEntries(permissionFeatures(role).map(group => [group.key, permissions[group.key] || '']))
}

function setPermission(permissions: Record<string, string>, key: string, action: 'r' | 'w', enabled: boolean) {
  if (action === 'w') permissions[key] = enabled ? 'rw' : permissions[key]?.includes('r') ? 'r' : ''
  else permissions[key] = enabled ? (permissions[key]?.includes('w') ? 'rw' : 'r') : ''
}

const removeDialog = ref(false)
const removeTarget = ref<TenantUser | null>(null)

const permDialog = ref(false)
const permTarget = ref<TenantUser | null>(null)
const editPerms = ref<Record<string, string>>({})
const savingPerms = ref(false)

const resetDialog = ref(false)
const resetTarget = ref<TenantUser | null>(null)
const resetPassword = ref('')
const resettingPassword = ref(false)

const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')

onMounted(async () => {
  await Promise.all([
    userStore.fetchUsers(tenantId.value),
    channelStore.fetchChannels(tenantId.value),
    fetchWhitelist(),
  ])
})

watch(tenantId, async next => {
  if (!next) return
  await Promise.all([
    userStore.fetchUsers(next),
    channelStore.fetchChannels(next),
    fetchWhitelist(),
  ])
})

// Refresh the list on whitelist changes and catch up on events missed during a disconnect.
useTenantEvents(() => tenantId.value, async (event) => {
  if (event !== 'zalo_whitelist_updated') return
  const wasPending = activeInvite.value?.status === 'pending' ? activeInvite.value.id : null
  await refreshLinks()
  if (wasPending && whitelist.value.some((w) => w.id === wasPending && w.status === 'active')) {
    qrDialog.value = false
    activeInvite.value = null
    showSnack(t('users_whitelist_toast_linked_live'), 'success')
  }
}, () => { void refreshLinks() })

// A Zalo link also gives a user their default avatar, the signed-in one included.
function refreshLinks() {
  return Promise.allSettled([fetchWhitelist(true), userStore.fetchUsers(tenantId.value), authStore.fetchProfile()])
}

async function fetchWhitelist(silent = false) {
  const tenant = tenantId.value
  const request = ++whitelistRequest
  if (!silent) loadingWhitelist.value = true
  try {
    const { data } = await api.get(`/tenants/${tenant}/zalo-whitelist`)
    if (request === whitelistRequest && tenant === tenantId.value) whitelist.value = data
  } catch {
    if (request === whitelistRequest && tenant === tenantId.value) {
      showSnack(t('users_whitelist_toast_load_err'), 'error')
    }
  } finally {
    if (request === whitelistRequest) loadingWhitelist.value = false
  }
}

async function addWhitelist() {
  const { valid } = await whitelistFormRef.value?.validate() || {}
  if (!valid) return

  // Auto-select first Zalo OA if select field not filled
  if (!whitelistForm.value.selectedOA && activeZaloOAs.value.length > 0) {
    whitelistForm.value.selectedOA = activeZaloOAs.value[0].external_id
  }

  const selectedChannel = activeZaloOAs.value.find(oa => oa.external_id === whitelistForm.value.selectedOA)
  const channelId = selectedChannel ? selectedChannel.id : ''

  creatingWhitelist.value = true
  try {
    if (whitelistForm.value.mode === 'direct') {
      await api.post(`/tenants/${tenantId.value}/zalo-whitelist`, {
        zalo_user_id: whitelistForm.value.zalo_user_id,
        name: whitelistForm.value.name,
        channel_id: channelId,
        user_id: whitelistForm.value.user_id || undefined,
      })
      whitelistDialog.value = false
      showSnack(t('users_whitelist_toast_add_direct_success'), 'success')
      await fetchWhitelist()
    } else {
      // QR verification mode
      const { data } = await api.post(`/tenants/${tenantId.value}/zalo-whitelist/invite`, {
        name: whitelistForm.value.name,
        channel_id: channelId,
        user_id: whitelistForm.value.user_id || undefined,
      })
      activeInvite.value = data
      
      whitelistDialog.value = false
      qrDialog.value = true
      await fetchWhitelist()
    }
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('error'), 'error')
  } finally {
    creatingWhitelist.value = false
  }
}

async function mapWhitelistSystemUser(item: any, nextUserId: string | null) {
  const userId = (nextUserId || '').trim()
  if (userId === (item.user_id || '')) return
  savingWhitelistUser.value = { ...savingWhitelistUser.value, [item.id]: true }
  try {
    const { data } = await api.put(`/tenants/${tenantId.value}/zalo-whitelist/${item.id}/user`, {
      user_id: userId,
    })
    const idx = whitelist.value.findIndex(w => w.id === item.id)
    if (idx !== -1) {
      whitelist.value[idx] = { ...whitelist.value[idx], ...data }
    }
    showSnack(t(userId ? 'users_whitelist_map_saved' : 'users_whitelist_unmapped'), 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('users_whitelist_map_failed'), 'error')
  } finally {
    const next = { ...savingWhitelistUser.value }
    delete next[item.id]
    savingWhitelistUser.value = next
  }
}

async function updateUserWhitelistMappings(userId: string, nextIds: string[]) {
  const currentIds = mappedWhitelistIdsForUser(userId)
  const added = nextIds.filter(id => !currentIds.includes(id))
  const removed = currentIds.filter(id => !nextIds.includes(id))
  if (added.length === 0 && removed.length === 0) return
  savingUserWhitelist.value = { ...savingUserWhitelist.value, [userId]: true }
  try {
    for (const id of added) {
      const { data } = await api.put(`/tenants/${tenantId.value}/zalo-whitelist/${id}/user`, { user_id: userId })
      const idx = whitelist.value.findIndex(w => w.id === id)
      if (idx !== -1) whitelist.value[idx] = { ...whitelist.value[idx], ...data }
    }
    for (const id of removed) {
      const { data } = await api.put(`/tenants/${tenantId.value}/zalo-whitelist/${id}/user`, { user_id: '' })
      const idx = whitelist.value.findIndex(w => w.id === id)
      if (idx !== -1) whitelist.value[idx] = { ...whitelist.value[idx], ...data }
    }
    showSnack(t('users_whitelist_map_saved'), 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || t('users_whitelist_map_failed'), 'error')
    await fetchWhitelist(true)
  } finally {
    const next = { ...savingUserWhitelist.value }
    delete next[userId]
    savingUserWhitelist.value = next
  }
}

async function deleteWhitelist(id: string) {
  if (!confirm(t('users_whitelist_confirm_delete'))) return
  try {
    await api.delete(`/tenants/${tenantId.value}/zalo-whitelist/${id}`)
    showSnack(t('users_whitelist_toast_delete_success'), 'success')
    await fetchWhitelist()
  } catch (err) {
    showSnack(t('users_whitelist_toast_delete_error'), 'error')
  }
}

function showPendingQR(item: any) {
  activeInvite.value = item
  // Select the channel of the invited item if it exists
  const channel = activeZaloOAs.value.find(oa => oa.id === item.channel_id)
  if (channel) {
    whitelistForm.value.selectedOA = channel.external_id
  } else if (!whitelistForm.value.selectedOA && activeZaloOAs.value.length > 0) {
    whitelistForm.value.selectedOA = activeZaloOAs.value[0].external_id
  }
  qrDialog.value = true
}

async function doInvite() {
  const { valid } = await createFormRef.value?.validate() || {}
  if (!valid) return

  inviting.value = true
  try {
    const payload = {
      ...inviteForm.value,
      permissions: JSON.stringify(editablePermissions(inviteForm.value.role, inviteForm.value.permissions)),
    }
    await userStore.inviteUser(tenantId.value, payload)
    inviteDialog.value = false
    inviteForm.value = { name: '', email: '', password: '', role: 'member', permissions: presetPermissions(DEFAULT_MEMBER_PRESET) as Record<string, string> }
    showSnack('User created', 'success')
  } catch (err: any) {
    showSnack(friendlyError(err), 'error')
  } finally {
    inviting.value = false
  }
}

async function changeRole(userId: string, role: string) {
  try {
    await userStore.updateRole(tenantId.value, userId, role)
    showSnack('Role updated', 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || 'Error', 'error')
    userStore.fetchUsers(tenantId.value) // reload to revert
  }
}

function confirmRemove(u: TenantUser) {
  removeTarget.value = u
  removeDialog.value = true
}

async function doRemove() {
  if (!removeTarget.value) return
  try {
    const removedId = removeTarget.value.user_id
    await userStore.removeUser(tenantId.value, removedId)
    whitelist.value = whitelist.value.map(w => w.user_id === removedId ? { ...w, user_id: '', user_name: '', user_email: '' } : w)
    removeDialog.value = false
    showSnack('User removed', 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || 'Error', 'error')
  }
}

function openPermissions(u: TenantUser) {
  permTarget.value = u
  editPerms.value = parsePermissions(u.permissions)
  permDialog.value = true
}

async function savePermissions() {
  if (!permTarget.value) return
  savingPerms.value = true
  try {
    const target = permTarget.value
    await userStore.updateRole(tenantId.value, target.user_id, target.role,
      JSON.stringify(editablePermissions(target.role, editPerms.value)))
    permDialog.value = false
    showSnack('Permissions updated', 'success')
  } catch (err: any) {
    showSnack(err.response?.data?.error || 'Error', 'error')
  } finally {
    savingPerms.value = false
  }
}

function openResetPassword(u: TenantUser) {
  resetTarget.value = u
  resetPassword.value = ''
  resetDialog.value = true
}

async function doResetPassword() {
  if (!resetTarget.value || resetPassword.value.length < 8) return
  resettingPassword.value = true
  try {
    await api.put(`/tenants/${tenantId.value}/users/${resetTarget.value.user_id}/reset-password`, {
      password: resetPassword.value,
    })
    resetDialog.value = false
    showSnack(t('users_reset_password_success'), 'success')
  } catch (err: any) {
    showSnack(friendlyError(err), 'error')
  } finally {
    resettingPassword.value = false
  }
}

function friendlyError(err: any): string {
  const key = err?.response?.data?.error
  const msg = err?.response?.data?.message
  if (msg) return msg
  const map: Record<string, string> = {
    weak_password: 'Mật khẩu phải có ít nhất 8 ký tự, 1 chữ hoa và 1 chữ số',
    email_already_exists: 'Email đã tồn tại',
    invalid_request: 'Vui lòng kiểm tra lại thông tin',
    password_reset_failed: 'Không thể đặt lại mật khẩu',
  }
  return map[key] || key || 'Có lỗi xảy ra'
}

function showSnack(text: string, color: string) {
  snackText.value = text
  snackColor.value = color
  snack.value = true
}

defineExpose({
  currentTab,
  whitelist,
  whitelistForm,
  whitelistFormRef,
  addWhitelist,
  fetchWhitelist,
  mapWhitelistSystemUser,
  updateUserWhitelistMappings,
  whitelistOptionsForUser,
  mappedWhitelistIdsForUser,
})
</script>

<style scoped>
.users-table :deep(tbody td) {
  height: auto;
  min-height: 48px;
  padding-top: 6px !important;
  padding-bottom: 6px !important;
  vertical-align: middle;
}

.users-inline-picker {
  width: 100%;
  min-width: 190px;
  max-width: 260px;
}

.users-inline-picker--multi {
  min-width: 230px;
  max-width: 360px;
}

.users-inline-picker :deep(.v-field) {
  --v-input-control-height: 32px;
  --v-field-padding-start: 0px;
  --v-field-padding-end: 0px;
  font-size: 0.875rem;
  border-radius: 8px;
  padding-inline: 8px 4px;
  border: 1px solid transparent;
  background-color: transparent;
  transition: background-color 150ms ease-out, border-color 150ms ease-out, box-shadow 150ms ease-out;
}

.users-inline-picker :deep(.v-field__input) {
  min-height: 32px;
  padding-top: 2px;
  padding-bottom: 2px;
  font-size: 0.875rem;
  line-height: 1.4;
  gap: 4px;
  align-items: center;
}

.users-inline-picker :deep(.v-field__append-inner),
.users-inline-picker :deep(.v-field__clearable) {
  align-items: center;
  padding-top: 0;
  padding-bottom: 0;
}

.users-inline-picker :deep(.v-field__clearable) {
  opacity: 0;
  transition: opacity 150ms ease-out;
}

.users-inline-picker :deep(.v-field__prepend-inner) {
  align-items: center;
  padding-top: 0;
}

.users-inline-picker :deep(.v-field:hover .v-field__clearable),
.users-inline-picker :deep(.v-field--focused .v-field__clearable) {
  opacity: 0.78;
}

.users-inline-picker :deep(.v-field__clearable .v-icon),
.users-inline-picker :deep(.v-autocomplete__menu-icon) {
  font-size: 18px;
  opacity: 0.55;
}

.users-inline-picker :deep(input::placeholder) {
  font-size: 0.875rem;
  opacity: 0.55;
}

.users-inline-picker :deep(.v-field:hover) {
  background-color: rgba(var(--v-theme-on-surface), 0.04);
  border-color: rgba(var(--v-theme-on-surface), 0.12);
}

.users-inline-picker :deep(.v-field--focused),
.users-inline-picker :deep(.v-field--focused:hover) {
  background-color: rgb(var(--v-theme-surface));
  border-color: rgba(var(--v-theme-primary), 0.72);
  box-shadow: 0 0 0 2px rgba(var(--v-theme-primary), 0.12);
}

.users-inline-picker--multi :deep(.v-field--dirty:not(.v-field--focused) input) {
  position: absolute;
  width: 0;
  min-width: 0;
  opacity: 0;
  pointer-events: none;
}

.users-mapping-chip {
  margin-block: 1px;
}

</style>
