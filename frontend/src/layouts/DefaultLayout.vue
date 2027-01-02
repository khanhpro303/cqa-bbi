<template>
  <!-- Mobile app bar -->
  <v-app-bar v-if="!mdAndUp" density="compact" color="primary" flat>
    <v-app-bar-nav-icon data-guide="menu profile" @click="drawer = !drawer" />
    <v-app-bar-title class="text-body-2 font-weight-bold d-flex align-center text-truncate" style="min-width: 0">
      <span class="text-truncate">BBI CRM</span>
      <v-chip
        v-if="currentTenantName"
        size="x-small"
        color="white"
        variant="outlined"
        class="ml-2 font-weight-medium text-truncate"
        style="max-width: 140px;"
        @click="drawer = true"
      >
        {{ currentTenantName }}
      </v-chip>
    </v-app-bar-title>
    <v-btn v-if="tenantId && testChat.modes.length" icon size="small" :aria-label="$t('tc_open')" data-guide="test-chat" data-testid="test-chat-open" @click="testChat.openOn(route)">
      <v-badge color="surface" icon="mdi-message-flash" offset-x="2" offset-y="2" location="bottom end">
        <IdentityAvatar src="mascot:robot" size="26" />
      </v-badge>
    </v-btn>
    <v-btn v-if="tenantId && authStore.tenantPerms.role" icon size="small" class="mr-1" :aria-label="$t(chat.alert ? 'apc_open_new' : 'apc_open')" data-guide="assistant" data-testid="chat-open-bar" @click="appChat?.open()">
      <v-badge :model-value="chat.alert" dot color="warning">
        <IdentityAvatar :src="`mascot:${mascotOf(authStore.user?.avatar)}`" size="30" />
      </v-badge>
    </v-btn>
    <AIProviderNotice v-if="tenantId && !mdAndUp" bell :tenant-id="tenantId" />
    <ApprovalBell
      v-if="tenantId && !mdAndUp"
      :key="`${tenantId}-${canReviewPersonalZalo}`"
      :tenant-id="tenantId"
      :oa-count="pendingCustomers.length"
      :personal="canReviewPersonalZalo"
      @review-oa="openGlobalApproveModal"
    />
    <CampaignWarningBell />
  </v-app-bar>

  <v-navigation-drawer
    v-model="drawer"
    :rail="mdAndUp && rail"
    :permanent="mdAndUp"
    :temporary="!mdAndUp"
    :color="isDark ? undefined : 'white'"
    class="app-sidebar border-e"
  >
    <!-- Logo: back to the company list -->
    <div class="sidebar-brand" :class="{ 'sidebar-brand--rail': isRail }">
      <RouterLink to="/" class="sidebar-brand__link" :aria-label="$t('manage_tenants')" :title="$t('manage_tenants')" @click="onNavClick">
        <img :src="logoUrl" class="sidebar-brand__logo" alt="" />
        <span v-if="!isRail" class="text-subtitle-2 font-weight-bold text-primary sidebar-brand__name">BBI CRM Agent</span>
      </RouterLink>
      <v-btn v-if="mdAndUp && !rail" icon="mdi-chevron-left" variant="text" size="small" @click="rail = true" />
    </div>

    <v-divider />

    <!-- Company switcher -->
    <v-list-item v-if="tenantId && !isRail" class="px-4 py-1" density="compact">
      <v-select
        v-model="currentTenantId"
        :items="tenantSelectItems"
        item-title="name"
        item-value="id"
        density="compact"
        variant="outlined"
        hide-details
        class="text-body-2"
        @update:model-value="onTenantSelect"
      />
    </v-list-item>

    <!-- Create Tenant Dialog (from sidebar) -->
    <v-dialog v-model="sidebarCreateDialog" max-width="500">
      <v-card>
        <v-card-title>Thêm công ty</v-card-title>
        <v-card-text>
          <v-text-field v-model="sidebarForm.name" label="Tên công ty" class="mb-4" />
          <v-text-field v-model="sidebarForm.slug" label="Slug" hint="URL-friendly, vd: my-company" persistent-hint />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="sidebarCreateDialog = false">Hủy</v-btn>
          <v-btn color="primary" :loading="sidebarCreating" :disabled="!sidebarForm.name || !sidebarForm.slug" @click="createFromSidebar">Tạo</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <v-list-item v-if="tenantId && isRail" class="px-2 py-1" density="compact">
      <v-avatar size="28" color="secondary" style="cursor: pointer" @click="router.push('/')">
        <span class="text-white text-caption">{{ currentTenantInitial }}</span>
      </v-avatar>
    </v-list-item>

    <v-divider v-if="tenantId" class="mb-1" />

    <!-- Nav items -->
    <NavMenu :items="navItems" :path="route.path" :phone="!mdAndUp" :shown="drawer" :rail="isRail" @pick="onNavClick" />

    <template #append>
      <v-divider />
      <div class="pa-3">
        <!-- Theme toggle -->
        <v-btn
          :icon="isDark ? 'mdi-weather-sunny' : 'mdi-weather-night'"
          variant="text"
          size="small"
          @click="toggleColorMode"
        />

        <!-- Campaign warning bell -->
        <CampaignWarningBell />

        <!-- Language -->
        <LanguageSwitcher v-if="!isRail" />

        <!-- Docs + Version -->
        <div v-if="!isRail" class="mt-2 d-flex align-center">
          <v-btn size="small" variant="text" href="https://khanhpro303.github.io/cqa-bbi/guide/introduction.html" target="_blank" prepend-icon="mdi-file-document" class="text-none">Docs</v-btn>
          <v-spacer />
          <v-chip size="small" variant="tonal" :color="updateInfo?.has_update ? 'warning' : 'success'" href="https://khanhpro303.github.io/cqa-bbi/changelog.html" target="_blank" style="cursor: pointer;">
            <v-icon start size="10" icon="mdi-circle" />
            {{ displayVersion }}
          </v-chip>
        </div>

        <!-- User info with clickable avatar for profile -->
        <div v-if="!isRail" class="mt-2 d-flex align-center" data-guide="profile">
          <button type="button" class="sidebar-user" aria-haspopup="dialog" :title="$t('user_profile')" data-testid="open-profile" @click="profileDialog = true">
            <IdentityAvatar :name="userLabel" :src="authStore.user?.avatar" size="32" />
            <span class="text-body-2 text-truncate">{{ userLabel }}</span>
          </button>
          <v-btn icon="mdi-logout" variant="text" size="small" @click="handleLogout" />
        </div>

        <!-- Avatar when rail mode (clickable for profile) -->
        <button v-if="isRail" type="button" class="sidebar-user is-rail mt-2" data-guide="profile" aria-haspopup="dialog" :aria-label="$t('user_profile')" :title="$t('user_profile')" @click="profileDialog = true">
          <IdentityAvatar :name="userLabel" :src="authStore.user?.avatar" size="28" />
        </button>

        <v-btn v-if="isRail" icon="mdi-logout" variant="text" size="small" class="mt-2" :aria-label="$t('logout')" :title="$t('logout')" @click="handleLogout" />

        <!-- Expand rail -->
        <v-btn
          v-if="mdAndUp && rail"
          icon="mdi-chevron-right"
          variant="text"
          size="small"
          class="mt-2"
          @click="rail = false"
        />
      </div>
    </template>
  </v-navigation-drawer>

  <v-main class="bg-background">
    <!-- A page that fills the window (route meta `fill`) scrolls inside its own panes, not as a whole. -->
    <v-container fluid class="pa-4 pa-md-6" :class="{ 'page-fill': route.meta?.fill }" data-guide="page">
      <!-- Company setup: its steps and its close button all need this permission. -->
      <OnboardingWizard v-if="authStore.canEdit('settings')" />

      <!-- Update notification banner -->
      <v-alert
        v-if="updateInfo && updateInfo.has_update && !isUpdateDismissed"
        type="info"
        variant="tonal"
        class="mb-4"
        closable
        @click:close="dismissUpdate"
      >
        <div class="d-flex align-center flex-wrap">
          <span class="text-body-2">Có phiên bản mới: <a href="https://khanhpro303.github.io/cqa-bbi/changelog.html" target="_blank" class="text-primary font-weight-bold">{{ updateInfo.latest }}</a></span>
          <span class="text-caption text-grey mx-2">|</span>
          <span class="text-caption text-grey">Hiện tại: {{ displayVersion }}</span>
          <span class="text-caption text-grey mx-2">|</span>
          <span class="text-caption"><a href="https://khanhpro303.github.io/cqa-bbi/guide/installation.html#tu-%C4%91ong-cap-nhat-tuy-chon" target="_blank" class="text-primary">Cài Watchtower</a> để tự động cập nhật.</span>
        </div>
        <div class="d-flex align-center flex-wrap mt-2 ga-1">
          <span class="text-caption text-grey">Cập nhật thủ công:</span>
          <code class="text-caption pa-1 rounded update-cmd-code" style="user-select: all; word-break: break-all; max-width: 100%;">cd /opt/cqa && docker compose pull && docker compose up -d</code>
          <v-btn icon="mdi-content-copy" size="x-small" variant="text" color="primary" @click="copyUpdateCmd" />
        </div>
      </v-alert>

      <AIProviderNotice v-if="mdAndUp && tenantId" :tenant-id="tenantId" />

      <!-- Customers of the Zalo OA who wait for approval; a phone has both as an icon in the top bar -->
      <NoticeBar v-if="mdAndUp && pendingCustomers.length" :text="$t('zalo_oa_approval_notice', { count: pendingCustomers.length })" :count="pendingCustomers.length" data-testid="zalo-oa-notice">
        <v-btn color="warning" variant="flat" class="text-none cqa-notice__way" :aria-label="$t('zalo_oa_approval_open')" @click="openGlobalApproveModal">
          <span class="cqa-notice-long">{{ $t('zalo_oa_approval_open') }}</span>
          <span class="cqa-notice-short">{{ $t('notice_review') }}</span>
        </v-btn>
      </NoticeBar>

      <PersonalZaloApprovalNotice v-if="mdAndUp && tenantId && canReviewPersonalZalo" :key="tenantId" :tenant-id="tenantId" />

      <slot />
    </v-container>
  </v-main>

  <!-- An agent's artifact (report, sheet) opened from any page -->
  <ArtifactPanel />

  <!-- The assistant: a mascot in the corner, a panel on the right -->
  <AppChat v-if="tenantId" ref="appChat" :tenant-id="tenantId" :menu="navItems" />

  <!-- Trying the bots, in the look of Zalo or Messenger -->
  <TestChat v-if="tenantId" :key="`test-${tenantId}`" :tenant-id="tenantId" />

  <GuideHost
    v-if="tenantId && guide.view !== 'closed'"
    :key="tenantId"
    :menu="navItems"
    :base="`/${tenantId}`"
    @later="showSnack($t('guide_later_hint'), 'info')"
  />

  <!-- The link the bot sends on Zalo to anyone who may train the second brain, on a page they all have -->
  <ConfirmZaloDialog v-if="tenantId" :tenant-id="tenantId" :chat-id="zaloChat" @close="router.replace({ query: { ...route.query, confirm_zalo: undefined } })" />
  <NoteDraftDialog v-if="tenantId && noteDraft" :tenant-id="tenantId" :draft-id="noteDraft" @close="router.replace({ query: { ...route.query, note_draft: undefined } })" />

  <ProfileDialog v-model="profileDialog" :has-company="!!tenantId" @guide="openGuide" @notify="showSnack" />

  <!-- Global Approval Modal -->
  <v-dialog v-model="globalApproveDialog" max-width="550">
    <v-card class="pa-4 rounded-xl">
      <v-card-title class="font-weight-bold d-flex align-center pb-2">
        <v-icon start color="warning" class="bell-ring-animation">mdi-bell-ring</v-icon>
        Duyệt yêu cầu khách hàng Zalo
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" @click="closeGlobalApproveModal" />
      </v-card-title>
      
      <v-divider class="mb-4" />

      <v-card-text class="pa-1">
        <div v-if="pendingCustomers.length === 0" class="text-center py-6 text-grey">
          Không còn yêu cầu phê duyệt nào.
        </div>
        <p v-else class="text-body-2 mb-3">{{ $t('zalo_oa_approval_why') }}</p>
        
        <v-expansion-panels v-if="pendingCustomers.length" variant="accordion" class="border rounded-lg">
          <v-expansion-panel
            v-for="c in pendingCustomers"
            :key="c.id"
            class="elevation-0"
          >
            <v-expansion-panel-title class="py-3">
              <template #default>
                <div class="d-flex align-center justify-space-between w-100 ga-2" style="min-width: 0;">
                  <IdentityAvatar :name="c.name" :src="c.avatar" size="36" class="mr-2" />
                  <div class="text-left flex-grow-1 text-truncate" style="min-width: 0;">
                    <div class="font-weight-bold text-subtitle-2 text-truncate">{{ c.name }}</div>
                    <div class="text-caption text-grey text-truncate">SĐT: {{ c.phone_number || '—' }}</div>
                  </div>
                  <v-chip size="x-small" color="warning" variant="flat" class="font-weight-bold flex-shrink-0">
                    Chờ duyệt
                  </v-chip>
                </div>
              </template>
            </v-expansion-panel-title>
            
            <v-expansion-panel-text>
              <div class="pt-2">
                <div class="text-caption text-grey-darken-1 mb-4">
                  Zalo ID: <code class="bg-grey-lighten-3 px-1 rounded">{{ c.zalo_user_id }}</code>
                  <span class="mx-1">•</span>
                  Yêu cầu lúc: {{ formatTime(c.updated_at, locale) }}
                </div>

                <v-form :ref="el => { if (el) globalApproveFormRefs[c.id] = el }">
                  <!-- Searchable Dropdown for Postgres ma_khach_hang -->
                  <v-autocomplete
                    v-model="globalApproveForms[c.id].customer_code"
                    :items="globalCustomerCodes"
                    label="Chọn mã khách hàng (Từ Cloudify) *"
                    :rules="[v => !!v || 'Vui lòng chọn mã khách hàng']"
                    :loading="loadingGlobalCodes"
                    class="mb-3"
                    variant="outlined"
                    density="comfortable"
                    no-data-text="Không tìm thấy mã khách hàng nào"
                  />

                  <!-- Select groups to add customer to -->
                  <v-select
                    v-model="globalApproveForms[c.id].group_ids"
                    :items="globalGroups"
                    item-title="name"
                    item-value="id"
                    label="Gán vào các nhóm CRM (Tùy chọn)"
                    multiple
                    chips
                    variant="outlined"
                    density="comfortable"
                    class="mb-4"
                  />
                </v-form>

                <v-divider class="mb-4" />

                <div class="d-flex justify-end ga-2">
                  <v-btn
                    color="error"
                    variant="text"
                    size="small"
                    prepend-icon="mdi-delete"
                    class="text-none font-weight-bold"
                    :loading="submittingApproveId === c.id"
                    @click="deleteGlobalCustomer(c.id)"
                  >
                    Từ chối / Xóa
                  </v-btn>
                  <v-btn
                    color="success"
                    size="small"
                    prepend-icon="mdi-check"
                    class="text-none font-weight-bold"
                    :loading="submittingApproveId === c.id"
                    @click="submitGlobalApprove(c.id)"
                  >
                    Xác nhận duyệt
                  </v-btn>
                </div>
              </div>
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
      </v-card-text>
    </v-card>
  </v-dialog>

  <v-snackbar v-model="snackbar" :color="snackColor" timeout="3000">{{ snackText }}</v-snackbar>
</template>

<script setup lang="ts">
import { ref, computed, defineAsyncComponent, watch, nextTick, onMounted, onUnmounted, useTemplateRef } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { clearTenantCache, permissionDeniedMsg, clearPermissionDeniedMsg } from '../router'
import { rememberTenantPaths } from '../router/tenant-paths'
import { useDisplay } from 'vuetify'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useAIStatusStore } from '../stores/aiStatus'
import { useCampaignWarningsStore } from '../stores/campaignWarnings'
import { useChannelStore } from '../stores/channels'
import { useAppChatStore } from '../stores/appChat'
import { useGuideStore } from '../stores/guide'
import { useTestChatStore } from '../stores/testChat'
import { useArtifactRail } from '../composables/useArtifactRail'
import { useColorMode } from '../composables/useColorMode'
import { mascotOf } from '../utils/avatar'
import { formatTime } from '../components/agent-sessions/sessionFormat'
import AppChat from '../components/app-chat/AppChat.vue'
import ArtifactPanel from '../components/artifacts/ArtifactPanel.vue'
import LanguageSwitcher from '../components/LanguageSwitcher.vue'
import NavMenu, { type NavItem } from '../components/NavMenu.vue'
import NoticeBar from '../components/NoticeBar.vue'
import OnboardingWizard from '../components/OnboardingWizard.vue'
import AIProviderNotice from '../components/AIProviderNotice.vue'
import CampaignWarningBell from '../components/CampaignWarningBell.vue'
import ConfirmZaloDialog from '../components/my-assistants/ConfirmZaloDialog.vue'
import NoteDraftDialog from '../components/app-chat/NoteDraftDialog.vue'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import ApprovalBell from '../components/ApprovalBell.vue'
import PersonalZaloApprovalNotice from '../components/channels/PersonalZaloApprovalNotice.vue'
import api from '../api'
import ProfileDialog from '../components/profile/ProfileDialog.vue'

const GuideHost = defineAsyncComponent(() => import('../components/guide/GuideHost.vue'))
const TestChat = defineAsyncComponent(() => import('../components/test-chat/TestChat.vue'))

const logoUrl = '/assets/brand/icons/icon-192.png?v=3'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const campaignWarningsStore = useCampaignWarningsStore()
const aiStatus = useAIStatusStore()
const channelStore = useChannelStore()
const guide = useGuideStore()
const chat = useAppChatStore()
const testChat = useTestChatStore()
const appChat = useTemplateRef('appChat')
const { isDark, toggleColorMode } = useColorMode()
const { mdAndUp } = useDisplay()
const { t, locale } = useI18n()

const drawer = ref(mdAndUp.value)
// A menu taller than the screen opens with the current page in view.
watch(drawer, async (open) => {
  if (!open || mdAndUp.value) return
  await nextTick()
  setTimeout(() => {
    document.querySelector('.app-sidebar .v-list-item--active')?.scrollIntoView({ block: 'nearest' })
  }, 250)
})
const rail = ref(false)
const isRail = computed(() => mdAndUp.value && rail.value)

const tenantId = computed(() => route.params.tenantId as string)
const canReviewPersonalZalo = computed(() => {
  const role = authStore.tenantPerms?.role
  return role === 'owner' || role === 'admin'
})

// Tenant switcher
interface TenantItem { id: string; name: string; slug: string }
const tenants = ref<TenantItem[]>([])
const currentTenantId = ref('')

const currentTenantInitial = computed(() => {
  const t = tenants.value.find(t => t.id === currentTenantId.value)
  return t ? t.name.charAt(0).toUpperCase() : '?'
})

const currentTenantName = computed(() => {
  const t = tenants.value.find(t => t.id === currentTenantId.value)
  return t ? t.name : ''
})

// An open artifact, chat or test chat folds the side menu to its rail (useArtifactRail).
const artifactPanel = useArtifactRail(rail)
// An artifact belongs to what the page showed when it opened (a page, a
// tab, a selected run or task): moving elsewhere closes it.
watch(() => route.fullPath, () => artifactPanel.close())

// Show permission denied toast when redirected by router guard
watch(() => route.path, () => {
  if (permissionDeniedMsg) {
    showSnack(permissionDeniedMsg, 'error')
    clearPermissionDeniedMsg()
  }
})

watch(tenantId, async (id) => {
  if (id) {
    currentTenantId.value = id
    if (!tenants.value.length) {
      try {
        const { data } = await api.get('/tenants')
        rememberTenantPaths(data)
        tenants.value = data
      } catch { /* ignore */ }
    }
  }
}, { immediate: true })

const CREATE_TENANT_ID = '__create__'
const MANAGE_TENANT_ID = '__manage__'

const tenantSelectItems = computed(() => {
  const items = [...tenants.value]
  if (authStore.user?.is_admin) {
    items.push({ id: CREATE_TENANT_ID, name: `+ ${t('create_tenant')}`, slug: '' })
  }
  items.push({ id: MANAGE_TENANT_ID, name: t('manage_tenants'), slug: '' })
  return items
})

function onTenantSelect(newId: string) {
  if (newId === CREATE_TENANT_ID) {
    currentTenantId.value = tenantId.value
    sidebarForm.value = { name: '', slug: '' }
    sidebarCreateDialog.value = true
    return
  }
  if (newId === MANAGE_TENANT_ID) {
    currentTenantId.value = tenantId.value
    router.push('/')
    return
  }
  if (newId && newId !== tenantId.value) {
    router.push(`/${newId}`)
  }
}

const sidebarCreateDialog = ref(false)
const sidebarCreating = ref(false)
const sidebarForm = ref({ name: '', slug: '' })

watch(() => sidebarForm.value.name, (name) => {
  sidebarForm.value.slug = name
    .toLowerCase()
    .normalize('NFD').replace(/[\u0300-\u036f]/g, '')
    .replace(/đ/g, 'd').replace(/Đ/g, 'd')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')
})

async function createFromSidebar() {
  sidebarCreating.value = true
  try {
    const { data } = await api.post('/tenants', { name: sidebarForm.value.name, slug: sidebarForm.value.slug })
    tenants.value.push(data)
    sidebarCreateDialog.value = false
    router.push(`/${data.id}`)
  } catch { /* ignore */ } finally {
    sidebarCreating.value = false
  }
}

// Profile dialog
const profileDialog = ref(false)
const snackbar = ref(false)
const snackText = ref('')
const snackColor = ref('success')

// Version update check
const updateInfo = ref<any>(null)
const displayVersion = computed(() => {
  const cur = updateInfo.value?.current?.trim()
  if (!cur || cur === 'dev') return 'v1'
  // If it's a git commit hash or long hex string, display 'v1' instead of a raw hash
  if (/^[0-9a-f]{7,}$/i.test(cur)) return 'v1'
  return cur.startsWith('v') ? cur : `v${cur}`
})
const isUpdateDismissed = computed(() => {
  if (!updateInfo.value?.latest) return true
  return localStorage.getItem('cqa_dismissed_version') === updateInfo.value.latest
})
function dismissUpdate() {
  if (updateInfo.value?.latest) localStorage.setItem('cqa_dismissed_version', updateInfo.value.latest)
}
function copyUpdateCmd() {
  navigator.clipboard.writeText('cd /opt/cqa && docker compose pull && docker compose up -d')
}
onMounted(async () => {
  // Check cached version info (max 1 hour)
  const cached = localStorage.getItem('cqa_version_check')
  if (cached) {
    try {
      const { data, ts } = JSON.parse(cached)
      if (Date.now() - ts < 3600000) { updateInfo.value = data; return }
    } catch { /* ignore */ }
  }
  try {
    const { data } = await api.get('/version/check')
    updateInfo.value = data
    localStorage.setItem('cqa_version_check', JSON.stringify({ data, ts: Date.now() }))
  } catch { /* ignore */ }
})

// Back from linking an account. Facebook also has a tab on the settings page.
watch(() => [route.query.google_link, route.name !== 'settings' && route.query.facebook_link], (results) => {
  if (results.some((result) => typeof result === 'string')) profileDialog.value = true
}, { immediate: true })

const zaloChat = computed(() => String(route.query.confirm_zalo || ''))
const noteDraft = computed(() => String(route.query.note_draft || ''))

function openGuide() {
  profileDialog.value = false
  // On a phone the profile box was reached through the open menu.
  if (!mdAndUp.value) drawer.value = false
  guide.open()
}
// The steps belong to one company and one set of permissions.
watch(tenantId, (_id, previous) => { if (previous) guide.close() })
// A new user gets the guide once, on the home page of their company. Links into
// other pages (a task from Zalo, say) are left alone, and what a link asks here
// comes first.
watch(() => route.name === 'dashboard' && !!authStore.tenantPerms.role && authStore.user?.guide_seen === false && !profileDialog.value && !zaloChat.value && !noteDraft.value, (isNew) => {
  if (isNew && guide.view === 'closed') guide.open()
}, { immediate: true })

const navItems = computed<NavItem[]>(() => {
  if (!tenantId.value) return []
  const base = `/${tenantId.value}`
  type NavEntry = NavItem & { perm: string | null; readPerm?: string; anyPerm?: string[] }
  const all: NavEntry[] = [
    { icon: 'mdi-view-dashboard', label: 'nav_home', route: base, exact: true, section: '', perm: null },
    { icon: 'mdi-connection', label: 'nav_channels', route: `${base}/channels`, exact: false, section: 'customers', perm: 'channels' },
    { icon: 'mdi-forum', label: 'nav_messages', route: `${base}/messages`, exact: false, section: 'customers', perm: 'messages' },
    { icon: 'mdi-headset', label: 'nav_service_quality', route: `${base}/service-quality`, exact: false, section: 'customers', perm: 'service_quality' },
    { icon: 'mdi-account-heart-outline', label: 'nav_chat_memory', route: `${base}/chat-memory`, exact: false, section: 'customers', perm: null },
    { icon: 'mdi-bookmark-multiple-outline', label: 'nav_agent_memory', route: `${base}/agent-memory`, exact: false, section: 'ai', perm: null },
    { icon: 'mdi-file-chart-outline', label: 'nav_ops_reports', route: `${base}/ops-reports`, exact: false, section: 'records', perm: 'reports' },
    { icon: 'mdi-robot', label: 'nav_jobs', route: `${base}/jobs`, exact: false, section: 'ai', perm: 'jobs' },
    { icon: 'mdi-text-box-search', label: 'activity_logs', route: `${base}/activity-logs`, exact: false, section: 'records', perm: 'logs' },
    { icon: 'mdi-currency-usd', label: 'cost_logs', route: `${base}/cost-logs`, exact: false, section: 'records', perm: 'logs' },
    { icon: 'mdi-bell-ring', label: 'nav_notification_logs', route: `${base}/notifications`, exact: false, section: 'records', perm: null, anyPerm: ['jobs', 'logs'] },
    { icon: 'mdi-api', label: 'nav_mcp', route: `${base}/mcp`, exact: false, section: 'system', perm: 'settings' },
    { icon: 'mdi-brain', label: 'nav_ai_engines', route: `${base}/ai-engines`, exact: false, section: 'ai', perm: 'ai_engines' },
    { icon: 'mdi-account-network-outline', label: 'nav_ai_agents', route: `${base}/ai-agents`, exact: false, section: 'ai', perm: null, anyPerm: ['ai_agent_management', 'sales_agent_management'] },
    { icon: 'mdi-robot-happy-outline', label: 'nav_my_assistants', route: `${base}/my-assistants`, exact: false, section: 'ai', perm: 'personal_assistants' },
    { icon: 'mdi-flag-checkered', label: 'ag_tab_missions', route: `${base}/sales-missions`, exact: false, section: 'ai', perm: 'sales_missions' },
    { icon: 'mdi-lightbulb-on-outline', label: 'nav_recommendations', route: `${base}/recommendations`, exact: false, section: 'ai', perm: 'ai_agents' },
    { icon: 'mdi-book-open-variant', label: 'nav_knowledge', route: `${base}/knowledge`, exact: false, section: 'ai', perm: 'knowledge' },
    { icon: 'mdi-account-box-multiple', label: 'nav_crm', route: `${base}/crm`, exact: false, section: 'customers', perm: null, anyPerm: ['crm', 'orders'] },
    { icon: 'mdi-truck-fast-outline', label: 'nav_dropship', route: `${base}/dropship`, exact: false, section: 'customers', perm: 'dropship' },
    { icon: 'mdi-account-group', label: 'nav_users', route: `${base}/users`, exact: false, section: 'system', perm: 'settings' },
    { icon: 'mdi-cog', label: 'nav_settings', route: `${base}/settings`, exact: false, section: 'system', perm: null, anyPerm: ['settings', 'ai_configuration'] },
  ]
  return all.filter(item =>
    (!item.perm || authStore.canView(item.perm)) &&
    (!item.readPerm || authStore.canView(item.readPerm)) &&
    (!item.anyPerm || item.anyPerm.some(p => authStore.canView(p))))
})

const userLabel = computed(() => authStore.user?.name || authStore.user?.email || '')

function onNavClick() {
  // Close drawer on mobile after navigation
  if (!mdAndUp.value) {
    drawer.value = false
  }
}

async function handleLogout() {
  await authStore.logout()
  clearTenantCache()
  window.location.href = '/login'
}

function showSnack(text: string, color: string) {
  snackText.value = text
  snackColor.value = color
  snackbar.value = true
}

// Global Customer Approval Banner & Modal State
const pendingCustomers = ref<any[]>([])
const pollingInterval = ref<any>(null)
const globalApproveDialog = ref(false)
const globalCustomerCodes = ref<string[]>([])
const globalGroups = ref<any[]>([])
const loadingGlobalCodes = ref(false)
const loadingGlobalGroups = ref(false)
const submittingApproveId = ref<string | null>(null)
const globalApproveForms = ref<Record<string, { customer_code: string; group_ids: string[] }>>({})
const globalApproveFormRefs = ref<Record<string, any>>({})

async function fetchPendingCustomers() {
  if (!tenantId.value) {
    pendingCustomers.value = []
    return
  }
  if (authStore.canView('crm')) {
    try {
      const { data } = await api.get(`/tenants/${tenantId.value}/crm/customers`, { params: { status: 'pending_approval' } })
      if (Array.isArray(data)) {
        pendingCustomers.value = data.filter((c: any) => c.status === 'pending_approval')
      } else {
        pendingCustomers.value = []
      }
    } catch (err) {
      console.error('Failed to fetch pending customers', err)
    }
  } else {
    pendingCustomers.value = []
  }
}

function startPolling() {
  stopPolling()
  fetchPendingCustomers()
  pollingInterval.value = window.setInterval(pollPendingCustomers, 10000)
}

// Tabs in the background do not ask; the next poll after they are shown does.
function pollPendingCustomers() {
  if (!document.hidden) void fetchPendingCustomers()
}

function stopPolling() {
  if (pollingInterval.value) {
    window.clearInterval(pollingInterval.value)
    pollingInterval.value = null
  }
}

watch(tenantId, (newId) => {
  if (newId) {
    startPolling()
  } else {
    stopPolling()
    pendingCustomers.value = []
  }
}, { immediate: true })

watch([tenantId, () => campaignWarningsStore.canView], ([id, canView]) => {
  if (id && canView) void campaignWarningsStore.fetchWarnings(id)
  else campaignWarningsStore.setCampaigns('', [])
}, { immediate: true })

// Whether an AI provider is failing, for those who can do something about it.
const aiStatusEvery = 120_000
const aiStatusTimer = window.setInterval(() => { if (!document.hidden && tenantId.value) void aiStatus.refresh(tenantId.value) }, aiStatusEvery)
watch([tenantId, () => aiStatus.canView], ([id]) => { void aiStatus.refresh(id) }, { immediate: true })

// Every page draws channel photos from this list (useChannelDirectory).
watch([tenantId, () => authStore.canView('channels')], ([id, canView]) => {
  if (id && canView) channelStore.ensureChannels(id).catch(() => { /* Channels then show their type icon. */ })
}, { immediate: true })

watch(pendingCustomers, (newCustomers) => {
  if (Array.isArray(newCustomers)) {
    newCustomers.forEach((c) => {
      if (!globalApproveForms.value[c.id]) {
        globalApproveForms.value[c.id] = {
          customer_code: '',
          group_ids: []
        }
      }
    })
  }
}, { deep: true, immediate: true })

onUnmounted(() => {
  window.clearInterval(aiStatusTimer)
  stopPolling()
  guide.close()
})

async function openGlobalApproveModal() {
  globalApproveDialog.value = true
  await Promise.all([
    fetchGlobalCustomerCodes(),
    fetchGlobalGroups()
  ])
}

function closeGlobalApproveModal() {
  globalApproveDialog.value = false
}

async function fetchGlobalCustomerCodes() {
  loadingGlobalCodes.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/customer-profiles`)
    globalCustomerCodes.value = data || []
  } catch (err) {
    console.error('Failed to fetch customer codes', err)
  } finally {
    loadingGlobalCodes.value = false
  }
}

async function fetchGlobalGroups() {
  loadingGlobalGroups.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/crm/groups`)
    globalGroups.value = data || []
  } catch (err) {
    console.error('Failed to fetch groups', err)
  } finally {
    loadingGlobalGroups.value = false
  }
}

async function submitGlobalApprove(customerId: string) {
  const formRef = globalApproveFormRefs.value[customerId]
  const { valid } = await formRef?.validate() || {}
  if (!valid) return

  const formData = globalApproveForms.value[customerId]
  submittingApproveId.value = customerId
  try {
    await api.post(`/tenants/${tenantId.value}/crm/customers/${customerId}/approve`, {
      customer_code: formData.customer_code,
      group_ids: formData.group_ids
    })
    
    showSnack('Đã phê duyệt khách hàng thành công', 'success')
    window.dispatchEvent(new CustomEvent('crm-data-updated'))
    
    await fetchPendingCustomers()
    
    delete globalApproveForms.value[customerId]
    delete globalApproveFormRefs.value[customerId]
    
  } catch (err: any) {
    showSnack(err.response?.data?.error || 'Lỗi phê duyệt khách hàng', 'error')
  } finally {
    submittingApproveId.value = null
  }
}

async function deleteGlobalCustomer(customerId: string) {
  if (!confirm('Bạn có chắc chắn muốn từ chối và xóa yêu cầu phê duyệt này?')) return

  submittingApproveId.value = customerId
  try {
    await api.delete(`/tenants/${tenantId.value}/crm/customers/${customerId}`)
    showSnack('Đã xóa yêu cầu thành công', 'success')
    window.dispatchEvent(new CustomEvent('crm-data-updated'))
    
    await fetchPendingCustomers()
    
    delete globalApproveForms.value[customerId]
    delete globalApproveFormRefs.value[customerId]
    
  } catch (err) {
    showSnack('Lỗi khi từ chối yêu cầu', 'error')
  } finally {
    submittingApproveId.value = null
  }
}
</script>

<style scoped>
.sidebar-brand {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 56px;
  padding: 6px 8px;
}

.sidebar-brand__link {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 8px;
  min-width: 0;
  min-height: 44px;
  padding: 0 8px;
  border-radius: 8px;
  text-decoration: none;
  transition: background-color 150ms ease;
}

.sidebar-brand--rail .sidebar-brand__link {
  justify-content: center;
  padding: 0;
}

.sidebar-brand__link:hover {
  background: rgba(var(--v-theme-primary), 0.08);
}

.sidebar-brand__link:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
}

.sidebar-brand__logo {
  flex: none;
  width: 28px;
  height: 28px;
  object-fit: contain;
}

.sidebar-brand__name {
  line-height: 1.3;
}

.app-sidebar.v-navigation-drawer--rail :deep(.v-list--nav) {
  padding-inline: 4px;
}

/* Center the icon in the actual item width, including when a scrollbar takes space. */
.app-sidebar.v-navigation-drawer--rail :deep(.v-list-item--nav) {
  --v-list-prepend-gap: 0px;
  grid-template-columns: max-content 0 0;
  justify-content: center;
  padding-inline: 0;
}

.app-sidebar :deep(.v-navigation-drawer__content) {
  --sidebar-scroll-thumb: var(--app-scrollbar-thumb, rgba(var(--v-theme-on-surface), 0.16));
  overscroll-behavior: contain;
}

.app-sidebar :deep(.v-navigation-drawer__content:is(:hover, :focus-within)) {
  --sidebar-scroll-thumb: var(--app-scrollbar-thumb-emphasis, rgba(var(--v-theme-on-surface), 0.24));
}

.app-sidebar :deep(.v-navigation-drawer__content::-webkit-scrollbar-thumb) {
  background-color: var(--sidebar-scroll-thumb);
}

.app-sidebar :deep(.v-navigation-drawer__content::-webkit-scrollbar-thumb:hover) {
  background-color: var(--app-scrollbar-thumb-hover, rgba(var(--v-theme-on-surface), 0.34));
}

.app-sidebar :deep(.v-navigation-drawer__content::-webkit-scrollbar-thumb:active) {
  background-color: var(--app-scrollbar-thumb-active, rgba(var(--v-theme-on-surface), 0.5));
}

@supports not selector(::-webkit-scrollbar) {
  .app-sidebar :deep(.v-navigation-drawer__content) {
    scrollbar-width: thin;
    scrollbar-color: var(--sidebar-scroll-thumb) transparent;
  }
}

.sidebar-user {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 8px;
  min-width: 0;
  min-height: 44px;
  padding: 0 8px;
  border: 0;
  border-radius: 8px;
  background: none;
  color: inherit;
  text-align: start;
  cursor: pointer;
  transition: background-color 150ms ease;
}
.sidebar-user:hover { background: rgba(var(--v-theme-primary), 0.08); }
.sidebar-user:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); }
.sidebar-user.is-rail { min-height: 0; padding: 1px; border-radius: 50%; }

.update-cmd-code {
  background: rgba(var(--v-theme-on-surface), 0.08);
  color: rgb(var(--v-theme-on-surface));
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

/* The page gets exactly the room the notices above it leave, so it never needs a scroll of its own.
   A page of tabs asks for it with `is-fill` while the one that needs it is open (Phiên agent);
   on a phone only for the screen of an open run, as its tabs and title scroll away with the list. */
.page-fill, .v-container:has(> .is-fill) {
  display: flex;
  flex-direction: column;
  block-size: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
}
.page-fill > :deep(*), .v-container:has(> .is-fill) > :deep(*) { flex-shrink: 0; }
@media (max-width: 839.98px) { .v-container:has(> .is-fill:not(.is-screen)) { display: block; block-size: auto; } }
/* On a phone an open conversation or run is a screen of its own: what waits elsewhere comes back with the list. */
.v-container:has(> .is-screen) > :deep(:not(.is-screen)) { display: none !important; }

.bell-ring-animation {
  animation: bell-ring 1.5s 3;
  transform-origin: top center;
  display: inline-block;
}

@media (prefers-reduced-motion: reduce) {
  .bell-ring-animation { animation: none; }
}

@keyframes bell-ring {
  0% { transform: rotate(0); }
  10% { transform: rotate(15deg); }
  20% { transform: rotate(-10deg); }
  30% { transform: rotate(12deg); }
  40% { transform: rotate(-8deg); }
  50% { transform: rotate(6deg); }
  60% { transform: rotate(-4deg); }
  70% { transform: rotate(2deg); }
  80% { transform: rotate(-1deg); }
  90% { transform: rotate(1deg); }
  100% { transform: rotate(0); }
}
</style>
