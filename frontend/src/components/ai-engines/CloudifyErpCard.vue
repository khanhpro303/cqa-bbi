<template>
  <v-card class="engine-card mb-6" data-testid="cloudify-erp-card">
    <div class="card-heading">
      <div class="heading-icon" aria-hidden="true">
        <v-icon color="primary">mdi-database-sync-outline</v-icon>
      </div>
      <div class="flex-grow-1">
        <div class="text-subtitle-1 font-weight-bold">{{ t('erp_config_title') }}</div>
        <div class="text-body-2 text-medium-emphasis mt-1">{{ t('erpCard.description') }}</div>
      </div>
      <v-chip size="small" variant="tonal" :color="connectionReady ? 'success' : 'default'">
        {{ t(connectionReady ? 'erpCard.configured' : 'erpCard.incomplete') }}
      </v-chip>
    </div>

    <section class="section-block" aria-labelledby="erp-connection-heading">
      <div class="section-heading">
        <div>
          <h3 id="erp-connection-heading" class="text-subtitle-2 font-weight-bold">{{ t('erpCard.connection') }}</h3>
          <p class="text-caption text-medium-emphasis mt-1">{{ t('erpCard.connectionHint') }}</p>
        </div>
      </div>
      <v-row dense class="mt-2">
        <v-col cols="12" md="6">
          <v-text-field
            v-model="erp.url"
            :readonly="!isOwner"
            :label="t('erp_url_label')"
            placeholder="https://bbiapi.cloudify.vn"
            clearable
            density="comfortable"
            autocomplete="url"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            v-model="erp.dbName"
            :readonly="!isOwner"
            :label="t('erp_db_label')"
            :hint="t('erp_db_hint')"
            persistent-hint
            placeholder="demobienla"
            clearable
            density="comfortable"
            autocomplete="off"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            v-model="erp.username"
            :readonly="!isOwner"
            :label="t('erp_username_label')"
            clearable
            density="comfortable"
            autocomplete="username"
          />
        </v-col>
        <v-col cols="12" md="6">
          <v-text-field
            v-model="erp.password"
            :readonly="!isOwner"
            :label="t('erp_password_label')"
            :hint="isOwner && !erp.password ? t('erpCard.emptyPassword') : undefined"
            persistent-hint
            type="password"
            placeholder="••••••••"
            clearable
            density="comfortable"
            autocomplete="new-password"
          />
        </v-col>
      </v-row>
      <v-btn
        v-if="isOwner"
        data-testid="erp-test"
        variant="outlined"
        prepend-icon="mdi-connection"
        :loading="testing"
        :disabled="!erp.password"
        @click="emit('test')"
      >
        {{ t('erp_connection_test') }}
      </v-btn>
      <ConnectionNotice :notice="notice" name="Cloudify" :save-label="t('save')" class="mt-4" />
    </section>

    <v-divider />

    <button
      type="button"
      class="advanced-toggle"
      data-testid="erp-advanced-toggle"
      :aria-expanded="showAdvanced"
      aria-controls="erp-advanced-settings"
      @click="showAdvanced = !showAdvanced"
    >
      <span class="d-flex align-center ga-3">
        <v-icon size="20" color="primary">mdi-tune-variant</v-icon>
        <span>
          <span class="d-block text-subtitle-2 font-weight-bold text-left">{{ t('erpCard.advanced') }}</span>
          <span class="d-block text-caption text-medium-emphasis text-left">{{ t('erpCard.advancedHint') }}</span>
        </span>
      </span>
      <v-icon>{{ showAdvanced ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
    </button>

    <div v-if="showAdvanced" id="erp-advanced-settings" class="advanced-content">
      <section class="section-block pt-0" aria-labelledby="erp-credentials-heading">
        <div class="section-heading">
          <div>
            <h3 id="erp-credentials-heading" class="text-subtitle-2 font-weight-bold">{{ t('erp_agent_credentials') }}</h3>
            <p class="text-caption text-medium-emphasis mt-1">{{ t('erp_agent_token_hint') }}</p>
          </div>
        </div>
        <div class="credential-grid mt-3">
          <v-text-field
            :model-value="gatewayUrl"
            :label="t('erpCard.gateway')"
            readonly
            append-inner-icon="mdi-content-copy"
            density="comfortable"
            variant="outlined"
            @click:append-inner="emitCopy(gatewayUrl, t('erpCard.gatewayCopied'))"
          />
          <v-text-field
            v-if="isOwner"
            type="password"
            :model-value="erp.publicAgentToken"
            :label="t('erpCard.publicToken')"
            readonly
            append-inner-icon="mdi-content-copy"
            density="comfortable"
            variant="outlined"
            @click:append-inner="emitCopy(erp.publicAgentToken, t('erpCard.publicTokenCopied'))"
          />
          <v-text-field
            v-if="isOwner"
            type="password"
            :model-value="erp.privateAgentToken"
            :label="t('erpCard.privateToken')"
            readonly
            append-inner-icon="mdi-content-copy"
            density="comfortable"
            variant="outlined"
            @click:append-inner="emitCopy(erp.privateAgentToken, t('erpCard.privateTokenCopied'))"
          />
        </div>
      </section>

      <v-divider />

      <section class="section-block pb-0" aria-labelledby="erp-permissions-heading">
        <div class="section-heading">
          <div>
            <h3 id="erp-permissions-heading" class="text-subtitle-2 font-weight-bold">{{ t('erpCard.permissions') }}</h3>
            <p class="text-caption text-medium-emphasis mt-1">{{ t('erpCard.permissionsHint') }}</p>
          </div>
          <v-chip size="small" variant="tonal">
            {{ t('erpCard.enabledCount', { count: enabledCount, total: privateEndpoints.length }) }}
          </v-chip>
        </div>

        <div class="resource-grid mt-4">
          <v-card
            v-for="ep in privateEndpoints"
            :key="ep.resource"
            variant="outlined"
            class="resource-card"
            :class="{ 'resource-card--enabled': ep.is_enabled }"
            :data-testid="`erp-resource-${ep.resource}`"
          >
            <div class="resource-header">
              <div class="min-width-0">
                <div class="font-weight-medium text-body-2">{{ resourceLabels[ep.resource] || ep.resource }}</div>
                <div class="text-caption text-medium-emphasis">{{ t('erpCard.resourceAccess') }}</div>
              </div>
              <v-switch
                v-model="ep.is_enabled"
                color="primary"
                density="compact"
                hide-details
                :disabled="!canEdit"
                :aria-label="t('erpCard.toggleResource', { resource: resourceLabels[ep.resource] || ep.resource })"
              />
            </div>

            <v-select
              v-model="ep.scope_type"
              :items="scopeOptions"
              :label="t('erpCard.scope')"
              density="comfortable"
              variant="outlined"
              hide-details
              :readonly="!canEdit"
              :disabled="!ep.is_enabled"
            />

            <template v-if="supportsCatalogFilters(ep)">
              <v-select
                v-model="ep.product_groups_arr"
                :items="listTenNhomVthh"
                multiple
                chips
                closable-chips
                :label="t('erpCard.productGroups')"
                :placeholder="t('erpCard.chooseGroups')"
                density="comfortable"
                variant="outlined"
                hide-details
                :readonly="!canEdit"
                :disabled="!ep.is_enabled"
              />
              <v-checkbox
                v-model="ep.all_brands"
                :label="t('erp_endpoint_all_brands')"
                density="compact"
                hide-details
                :disabled="!canEdit || !ep.is_enabled"
                @update:model-value="selectAllBrands(ep, $event)"
              />
              <v-select
                v-if="!ep.all_brands"
                v-model="ep.brands_arr"
                :items="listNhanHieu"
                multiple
                chips
                closable-chips
                :label="t('erp_endpoint_brands')"
                :placeholder="t('erpCard.chooseBrands')"
                density="comfortable"
                variant="outlined"
                hide-details
                :readonly="!canEdit"
                :disabled="!ep.is_enabled"
              />
            </template>
          </v-card>
        </div>
      </section>
    </div>

    <div v-if="canEdit" class="card-actions">
      <v-btn data-testid="erp-save" color="primary" :loading="saving" prepend-icon="mdi-content-save-outline" @click="emit('save')">
        {{ t('save') }}
      </v-btn>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ConnectionNotice as ConnectionNoticeState } from '../../composables/connectionNotice'
import ConnectionNotice from '../ConnectionNotice.vue'

interface ERPSettings {
  url: string
  dbName: string
  username: string
  password: string
  publicAgentToken: string
  privateAgentToken: string
}

interface EndpointSettings {
  resource: string
  is_enabled: boolean
  scope_type: string
  product_groups_arr: string[]
  brands_arr: string[]
  all_brands: boolean
}

interface SelectOption { title: string; value: string }

const props = defineProps<{
  erp: ERPSettings
  privateEndpoints: EndpointSettings[]
  listTenNhomVthh: string[]
  listNhanHieu: string[]
  gatewayUrl: string
  isOwner: boolean
  canEdit: boolean
  saving: boolean
  testing: boolean
  notice: ConnectionNoticeState | null
  resourceLabels: Record<string, string>
  scopeOptions: SelectOption[]
}>()

const emit = defineEmits<{
  save: []
  test: []
  copy: [text: string, message: string]
}>()

const { t } = useI18n({
  useScope: 'local',
  inheritLocale: true,
  messages: {
    vi: { erpCard: {
      description: 'Kết nối Cloudify và kiểm soát chính xác dữ liệu mà trợ lý nội bộ được phép dùng.',
      emptyPassword: 'Để trống khi lưu sẽ xóa mật khẩu đã lưu. Nhập mật khẩu để kiểm tra kết nối.',
      configured: 'Đã nhập kết nối', incomplete: 'Chưa đủ thông tin',
      connection: 'Kết nối Cloudify', connectionHint: 'Thông tin đăng nhập chỉ chủ sở hữu mới có thể thay đổi.',
      advanced: 'Quyền và thông tin tích hợp', advancedHint: 'Gateway, token và phạm vi truy cập của trợ lý nội bộ.',
      gateway: 'CQA Secure Gateway', publicToken: 'Token chatbot khách hàng', privateToken: 'Token trợ lý nội bộ',
      gatewayCopied: 'Đã sao chép URL gateway', publicTokenCopied: 'Đã sao chép token chatbot khách hàng', privateTokenCopied: 'Đã sao chép token trợ lý nội bộ',
      permissions: 'Quyền dữ liệu của trợ lý nội bộ', permissionsHint: 'Bật từng tài nguyên và giới hạn phạm vi dữ liệu được phép tra cứu hoặc cập nhật.',
      enabledCount: '{count}/{total} tài nguyên đang bật', resourceAccess: 'Quyền truy cập', toggleResource: 'Cho phép truy cập {resource}',
      scope: 'Phạm vi dữ liệu', productGroups: 'Nhóm sản phẩm (VTHH)', chooseGroups: 'Chọn nhóm sản phẩm', chooseBrands: 'Chọn nhãn hiệu',
    } },
    en: { erpCard: {
      description: 'Connect Cloudify and precisely control the data available to internal assistants.',
      emptyPassword: 'Saving an empty password removes the stored password. Enter a password to test the connection.',
      configured: 'Connection entered', incomplete: 'Setup incomplete',
      connection: 'Cloudify connection', connectionHint: 'Only the workspace owner can change sign-in details.',
      advanced: 'Integration access and credentials', advancedHint: 'Gateway, tokens, and internal assistant data access.',
      gateway: 'CQA Secure Gateway', publicToken: 'Customer chatbot token', privateToken: 'Internal assistant token',
      gatewayCopied: 'Gateway URL copied', publicTokenCopied: 'Customer chatbot token copied', privateTokenCopied: 'Internal assistant token copied',
      permissions: 'Internal assistant data access', permissionsHint: 'Enable each resource and limit the data it may read or update.',
      enabledCount: '{count}/{total} resources enabled', resourceAccess: 'Resource access', toggleResource: 'Allow access to {resource}',
      scope: 'Data scope', productGroups: 'Product groups (VTHH)', chooseGroups: 'Choose product groups', chooseBrands: 'Choose brands',
    } },
  },
})

const showAdvanced = ref(false)
const connectionReady = computed(() => Boolean(props.erp.url && props.erp.username && props.erp.dbName && props.erp.password))
const enabledCount = computed(() => props.privateEndpoints.filter(endpoint => endpoint.is_enabled).length)

function supportsCatalogFilters(endpoint: EndpointSettings) {
  return endpoint.resource === 'products' || endpoint.resource === 'inventory'
}

function selectAllBrands(endpoint: EndpointSettings, selected: boolean | null) {
  endpoint.all_brands = Boolean(selected)
  if (selected) endpoint.brands_arr = []
}

function emitCopy(text: string, message: string) {
  if (text) emit('copy', text, message)
}

defineExpose({ showAdvanced, selectAllBrands })
</script>

<style scoped>
.engine-card p, .engine-card h3 { margin: 0; }
.engine-card {
  padding: 20px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.card-heading,
.section-heading,
.resource-header,
.card-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}
.card-heading,
.section-heading {
  justify-content: space-between;
}
.heading-icon {
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  flex: 0 0 40px;
  border-radius: 10px;
  background: rgba(var(--v-theme-primary), 0.1);
}
.section-block {
  padding: 24px 0;
}
.advanced-toggle {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 16px 0;
  color: inherit;
  cursor: pointer;
  background: transparent;
  border: 0;
  text-align: inherit;
}
.advanced-toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 4px;
  border-radius: 8px;
}
.advanced-content {
  padding-bottom: 20px;
}
.credential-grid,
.resource-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(210px, 100%), 1fr));
  gap: 12px;
}
.resource-grid {
  grid-template-columns: repeat(auto-fit, minmax(min(310px, 100%), 1fr));
}
.resource-card {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 16px;
  transition: border-color 160ms ease, background-color 160ms ease;
}
.resource-card--enabled {
  border-color: rgba(var(--v-theme-primary), 0.42);
  background: rgba(var(--v-theme-primary), 0.025);
}
.resource-header :deep(.v-switch) { flex: 0 0 auto; }
.resource-header {
  justify-content: space-between;
}
.min-width-0 {
  min-width: 0;
}
.card-actions {
  justify-content: flex-end;
  padding-top: 20px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
@media (max-width: 960px) {
  .credential-grid { grid-template-columns: 1fr; }
}
@media (max-width: 720px) {
  .engine-card { padding: 16px; }
  .card-heading { align-items: flex-start; flex-wrap: wrap; }
  .card-heading .v-chip { margin-left: 52px; }
  .section-heading { align-items: flex-start; flex-direction: column; }
  .resource-grid { grid-template-columns: 1fr; }
  .card-actions :deep(.v-btn) { width: 100%; }
}
</style>
