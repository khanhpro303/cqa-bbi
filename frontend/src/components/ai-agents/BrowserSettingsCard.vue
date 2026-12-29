<template>
  <v-card
    :inert="saving"
    :elevation="compact ? 0 : 1"
    :variant="compact ? 'flat' : undefined"
    class="browser-settings-card"
    :class="compact ? 'browser-settings-card--compact' : 'pa-4 pa-sm-5 mb-6'"
    data-testid="browser-settings"
  >
    <div class="d-flex align-center flex-wrap ga-3 mb-2">
      <div>
        <div v-if="!compact" class="text-subtitle-1 font-weight-bold">
          <v-icon start size="small">mdi-web</v-icon>
          Trình duyệt tự động
        </div>
        <div class="text-body-2 text-medium-emphasis mt-1">
          {{ compact
            ? 'Thay đổi áp dụng cho mọi agent. Xóa website sẽ thu hồi quyền truy cập của các agent trên website đó.'
            : 'Giới hạn website và thao tác mà các agent được phép thực hiện qua Playwright MCP.' }}
        </div>
      </div>
      <v-spacer />
      <v-switch v-model="settings.enabled" color="primary" hide-details label="Bật Browser MCP" :disabled="readonly || loadFailed || loading || saving" />
    </div>

    <v-alert v-if="error" :type="unavailable ? 'info' : 'error'" variant="tonal" density="compact" class="my-3" data-testid="browser-settings-error">
      {{ error }}
    </v-alert>
    <v-progress-linear v-if="loading" indeterminate color="primary" class="my-3" />

    <template v-if="!loading && !loadFailed">
      <BrowserSteelCard
        v-if="settings.steel"
        :tenant-id="tenantId"
        :has-key="settings.steel.has_key"
        :required="settings.steel.required"
        :readonly="readonly"
        @notify="(text, color) => emit('notify', text, color)"
        @key-changed="settings.steel.has_key = $event"
        @logins-changed="emit('logins-changed')"
      />
      <div v-if="settings.health" class="d-flex flex-wrap ga-2 my-4" data-testid="browser-health">
        <v-chip size="small" variant="tonal" color="success">Đang chạy {{ settings.health.active }}/{{ settings.health.capacity }}</v-chip>
        <v-chip size="small" variant="tonal">Chờ duyệt {{ settings.health.parked }}/{{ settings.health.parked_capacity }}</v-chip>
      </div>
      <v-alert v-else type="warning" variant="tonal" density="compact" class="my-4" data-testid="browser-runner-offline">
        Runner trình duyệt đang offline hoặc chưa phản hồi. Có thể lưu cấu hình khi đang tắt; muốn bật Browser MCP cần runner hoạt động.
      </v-alert>

      <v-row dense class="mt-2">
        <v-col cols="12" sm="6">
          <v-text-field
            v-model.number="settings.max_tokens"
            type="number"
            min="1000"
            max="40000"
            step="1000"
            label="Giới hạn token mỗi task"
            :readonly="readonly"
            :error-messages="fieldErrors.max_tokens"
          />
        </v-col>
        <v-col cols="12" sm="6">
          <v-text-field
            v-model.number="settings.max_seconds"
            type="number"
            min="30"
            max="600"
            step="30"
            label="Thời gian chạy tối đa (giây)"
            :readonly="readonly"
            :error-messages="fieldErrors.max_seconds"
          />
        </v-col>
      </v-row>

      <v-switch
        v-model="settings.open_sites"
        color="primary"
        inset
        hide-details="auto"
        class="mt-1"
        label="Cho phép người giao việc nhập website bất kỳ"
        hint="Website do người giao việc nhập được mở ngay. Khi agent cần sang website khác, tác vụ dừng chờ người duyệt. Mỗi thao tác bấm hoặc gõ vẫn cần duyệt."
        persistent-hint
        :disabled="readonly || saving"
        data-testid="browser-open-sites"
      />
      <v-alert
        v-if="settings.open_sites && settings.health && !settings.health.task_origins"
        type="warning"
        variant="tonal"
        density="compact"
        class="mt-3"
        data-testid="browser-open-sites-runner"
      >
        Runner hiện tại chưa hỗ trợ mở website theo từng tác vụ. Hãy cập nhật browser-mcp-runner trước khi bật.
      </v-alert>

      <div class="d-flex align-center flex-wrap ga-2 mt-4 mb-3">
        <div class="font-weight-medium">{{ settings.open_sites ? 'Website dùng sẵn (không bắt buộc)' : 'Website được phép' }}</div>
        <v-spacer />
        <v-btn v-if="!readonly" size="small" variant="tonal" prepend-icon="mdi-plus" @click="addSite">Thêm website</v-btn>
      </div>

      <v-alert v-if="settings.sites.length === 0 && !settings.open_sites" type="info" variant="tonal" density="compact">
        {{ settings.steel?.has_key || settings.steel?.required
          ? 'Thêm ít nhất một trang bắt đầu an toàn.'
          : 'Thêm ít nhất một trang bắt đầu an toàn. Domain của mọi URL phải có trong allowlist khi triển khai runner.' }}
      </v-alert>

      <v-card
        v-for="(site, siteIndex) in settings.sites"
        :key="site.key"
        variant="outlined"
        elevation="0"
        class="pa-3 mb-3 browser-site"
        :data-testid="`browser-site-${siteIndex}`"
      >
        <div class="d-flex align-start ga-2">
          <v-text-field
            v-model.trim="site.entry_url"
            label="Trang bắt đầu"
            placeholder="https://portal.example.com/reports"
            hint="Dùng URL HTTPS an toàn khi mở bằng GET. Có thể gồm query hoặc hash."
            persistent-hint
            :readonly="readonly"
            :error-messages="fieldErrors[`site_${siteIndex}`]"
            class="flex-grow-1"
          />
          <v-btn v-if="!readonly" icon="mdi-delete-outline" variant="text" color="error" aria-label="Xóa website" @click="settings.sites.splice(siteIndex, 1)" />
        </div>

        <div class="text-caption text-medium-emphasis mb-2">
          Khai báo từng URL chính xác, gồm cả trang SSO hoặc URL có query/hash sau chuyển hướng.
        </div>
        <div v-for="(page, pageIndex) in site.pages" :key="page.key" class="action-row">
          <v-text-field
            v-model.trim="page.url"
            label="URL được thao tác"
            :readonly="readonly"
            :error-messages="fieldErrors[`page_${siteIndex}_${pageIndex}`]"
          />
          <v-select
            v-model="page.tools"
            :items="BROWSER_ACTIONS"
            item-title="title"
            item-value="value"
            multiple
            chips
            closable-chips
            label="Thao tác"
            :readonly="readonly"
            :error-messages="fieldErrors[`tools_${siteIndex}_${pageIndex}`]"
          />
          <v-btn v-if="!readonly" icon="mdi-close" variant="text" aria-label="Xóa URL thao tác" @click="site.pages.splice(pageIndex, 1)" />
        </div>
        <v-btn v-if="!readonly" size="small" variant="text" prepend-icon="mdi-plus" @click="addPage(site)">Thêm URL thao tác</v-btn>
      </v-card>

      <div v-if="!readonly" class="d-flex justify-end">
        <v-btn color="primary" :loading="saving" :disabled="unavailable || blocked || saving" @click="save">Lưu cấu hình trình duyệt</v-btn>
      </div>
    </template>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import api from '../../api'
import BrowserSteelCard from './BrowserSteelCard.vue'
import {
  BROWSER_ACTIONS, browserError, isExactHTTPSURL,
  type BrowserHealth, type BrowserTenantSettings,
} from './browserTypes'

interface ActionPageDraft { key: number; url: string; tools: string[] }
interface SiteDraft { key: number; entry_url: string; pages: ActionPageDraft[] }
interface TenantDraft {
  version: string
  enabled: boolean
  max_tokens: number
  max_seconds: number
  open_sites: boolean
  sites: SiteDraft[]
  health: BrowserHealth | null
  steel: BrowserTenantSettings['steel']
}

const props = defineProps<{ tenantId: string; readonly?: boolean; compact?: boolean; blocked?: boolean }>()
const emit = defineEmits<{
  notify: [text: string, color: string]
  saved: [previousVersion: string, policy: BrowserTenantSettings]
  'logins-changed': []
}>()
const loading = ref(false)
const saving = ref(false)
const unavailable = ref(false)
const loadFailed = ref(false)
const error = ref('')
const fieldErrors = ref<Record<string, string>>({})
let nextKey = 1

const settings = ref<TenantDraft>({
  version: '', enabled: false, max_tokens: 40000, max_seconds: 600, open_sites: false, sites: [], health: null, steel: null,
})

const snapshot = ref('')
// Version and runner health can change without any edit to the policy.
const draft = computed(() => {
  const { enabled, max_tokens, max_seconds, open_sites, sites } = settings.value
  return JSON.stringify([enabled, max_tokens, max_seconds, open_sites, sites])
})
const dirty = computed(() => !!snapshot.value && snapshot.value !== draft.value)

function fromAPI(data: BrowserTenantSettings): TenantDraft {
  return {
    version: data.version,
    enabled: !!data.enabled,
    max_tokens: data.max_tokens || 40000,
    max_seconds: data.max_seconds || 600,
    open_sites: !!data.open_sites,
    health: data.health || null,
    steel: data.steel || null,
    sites: (data.sites || []).map(site => ({
      key: nextKey++,
      entry_url: site.entry_url,
      pages: Object.entries(site.actions || {}).map(([url, tools]) => ({ key: nextKey++, url, tools: [...tools] })),
    })),
  }
}

function toAPI(): BrowserTenantSettings {
  return {
    version: settings.value.version,
    enabled: settings.value.enabled,
    max_tokens: Number(settings.value.max_tokens),
    max_seconds: Number(settings.value.max_seconds),
    open_sites: settings.value.open_sites,
    sites: settings.value.sites.map(site => ({
      entry_url: site.entry_url.trim(),
      actions: Object.fromEntries(site.pages.map(page => [page.url.trim(), [...new Set(page.tools)]])),
    })),
  }
}

function addSite() {
  settings.value.sites.push({ key: nextKey++, entry_url: '', pages: [] })
}

function addPage(site: SiteDraft) {
  site.pages.push({ key: nextKey++, url: site.entry_url, tools: [] })
}

function validate(): boolean {
  const errors: Record<string, string> = {}
  const allowedActions = new Set(BROWSER_ACTIONS.map(action => action.value))
  const maxTokens = Number(settings.value.max_tokens)
  const maxSeconds = Number(settings.value.max_seconds)
  if (!Number.isInteger(maxTokens) || maxTokens < 1000 || maxTokens > 40000) {
    errors.max_tokens = 'Nhập số nguyên từ 1.000 đến 40.000.'
  }
  if (!Number.isInteger(maxSeconds) || maxSeconds < 30 || maxSeconds > 600) {
    errors.max_seconds = 'Nhập số nguyên từ 30 đến 600 giây.'
  }
  const entries = new Set<string>()
  settings.value.sites.forEach((site, siteIndex) => {
    if (!isExactHTTPSURL(site.entry_url)) errors[`site_${siteIndex}`] = 'URL phải là HTTPS đầy đủ và chính xác.'
    else if (entries.has(site.entry_url)) errors[`site_${siteIndex}`] = 'Trang bắt đầu đã được khai báo.'
    entries.add(site.entry_url)
    const pages = new Set<string>()
    site.pages.forEach((page, pageIndex) => {
      if (!isExactHTTPSURL(page.url)) errors[`page_${siteIndex}_${pageIndex}`] = 'URL thao tác phải là HTTPS đầy đủ.'
      else if (pages.has(page.url)) errors[`page_${siteIndex}_${pageIndex}`] = 'URL thao tác bị trùng.'
      pages.add(page.url)
      if (!page.tools.length) errors[`tools_${siteIndex}_${pageIndex}`] = 'Chọn ít nhất một thao tác.'
      else if (page.tools.some(tool => !allowedActions.has(tool as typeof BROWSER_ACTIONS[number]['value']))) {
        errors[`tools_${siteIndex}_${pageIndex}`] = 'Có thao tác không được Browser MCP hỗ trợ.'
      }
    })
  })
  if (settings.value.enabled && settings.value.sites.length === 0 && !settings.value.open_sites) errors.sites = 'Cần ít nhất một website để bật Browser MCP.'
  if (settings.value.enabled && settings.value.steel?.required && !settings.value.steel.has_key) errors.sites = 'Lưu API key Steel trước khi bật Browser MCP.'
  fieldErrors.value = errors
  error.value = errors.sites || ''
  return Object.keys(errors).length === 0
}

async function load() {
  loading.value = true
  unavailable.value = false
  loadFailed.value = false
  error.value = ''
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/browser-tasks/settings`)
    settings.value = fromAPI(data)
    snapshot.value = draft.value
  } catch (cause: any) {
    unavailable.value = cause?.response?.status === 404
    loadFailed.value = true
    error.value = browserError(cause, 'Không tải được cấu hình Browser MCP.')
  } finally {
    loading.value = false
  }
}

async function save() {
  if (props.readonly || props.blocked || saving.value || loading.value || loadFailed.value || !validate()) return
  const previousVersion = settings.value.version
  saving.value = true
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/browser-tasks/settings`, toAPI())
    settings.value = fromAPI(data)
    snapshot.value = draft.value
    emit('notify', 'Đã lưu cấu hình Browser MCP.', 'success')
    emit('saved', previousVersion, data)
  } catch (cause: any) {
    error.value = browserError(cause, 'Không lưu được cấu hình Browser MCP.')
  } finally {
    saving.value = false
  }
}

// A grant save advances the same policy version, even with this form open.
function grantSaved(previous: string, version: string) {
  if (settings.value.version === previous) settings.value.version = version
}

onMounted(load)
watch(() => props.tenantId, load)
defineExpose({ dirty, loading, saving, grantSaved, settings, load, save, validate, addSite, addPage, fieldErrors, unavailable, loadFailed })
</script>

<style scoped>
.browser-site { border-color: rgba(var(--v-border-color), .2); }
.browser-settings-card--compact {
  background: transparent;
  padding: 4px;
}
.browser-settings-card :deep(.v-btn:not(.v-btn--icon)) { max-width: 100%; height: auto; min-height: 36px; }
.browser-settings-card :deep(.v-btn__content) {
  white-space: normal;
}
.action-row {
  display: grid;
  grid-template-columns: minmax(0, 1.3fr) minmax(0, 1fr) auto;
  align-items: start;
  gap: 8px;
}
@media (max-width: 700px) {
  .action-row { grid-template-columns: 1fr; }
}
</style>
