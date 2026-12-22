<template>
  <div>
    <header class="tenants-head">
      <div class="tenants-head__text">
        <h1 class="text-h5 font-weight-bold">{{ $t('manage_tenants') }}</h1>
        <p v-if="tenantStore.tenants.length" class="text-body-2 text-medium-emphasis">{{ $t('tenants_hint') }}</p>
      </div>
      <v-text-field
        v-if="tenantStore.tenants.length > SEARCH_FROM"
        v-model="search"
        class="tenants-head__search"
        :label="$t('tenant_search')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        bg-color="surface"
        clearable
        hide-details
      />
      <v-btn v-if="isAdmin()" color="primary" prepend-icon="mdi-plus" @click="showDialog = true">{{ $t('create_tenant') }}</v-btn>
    </header>

    <v-alert v-if="loadFailed" type="error" variant="tonal" class="mb-4">
      {{ $t('tenants_load_failed') }}
      <template #append>
        <v-btn variant="text" size="small" @click="load">{{ $t('retry') }}</v-btn>
      </template>
    </v-alert>

    <div v-if="tenantStore.tenants.length" class="tenants-grid" :class="`tenants-grid--${cardSize}`">
      <TenantCard
        v-for="{ tenant, order } in shownTenants"
        :key="tenant.id"
        :tenant="tenant"
        :order="order"
        :size="cardSize"
        :can-delete="isAdmin()"
        @delete="confirmDelete(tenant)"
        @edit-banners="editingBannersId = tenant.id"
      />
    </div>
    <div v-else-if="loading" class="tenants-skeleton" role="status" :aria-label="$t('loading')" />
    <div v-else-if="!loadFailed" class="tenants-empty">
      <v-icon size="56" color="primary" aria-hidden="true">mdi-domain</v-icon>
      <h2 class="text-h6 font-weight-bold">{{ $t('tenants_empty_title') }}</h2>
      <p class="text-body-2 text-medium-emphasis">{{ $t(isAdmin() ? 'tenants_empty_admin' : 'tenants_empty_member') }}</p>
    </div>
    <p v-if="tenantStore.tenants.length && !shownTenants.length" class="text-center text-medium-emphasis mt-8">
      {{ $t('tenant_search_empty', { query: search }) }}
    </p>

    <BannerManager
      v-if="editingBanners"
      :key="editingBanners.id"
      :model-value="true"
      :tenant-id="editingBanners.id"
      :tenant-name="editingBanners.name"
      :images="editingBanners.banners || []"
      :offsets="editingBanners.banner_offsets"
      @update:model-value="editingBannersId = ''"
      @update:images="saveBanners"
    />

    <!-- Create Tenant Dialog -->
    <v-dialog v-model="showDialog" max-width="500">
      <v-card>
        <v-card-title>{{ $t('create_tenant') }}</v-card-title>
        <v-card-text>
          <v-form ref="createFormRef">
          <v-text-field
            v-model="form.name"
            :label="$t('tenant_name')"
            :rules="[v => !!v || $t('required'), v => v.length >= 2 || 'Tối thiểu 2 ký tự', v => v.length <= 100 || 'Tối đa 100 ký tự']"
            counter="100"
            class="mb-4"
          />
          <v-text-field
            v-model="form.slug"
            :label="'Slug'"
            :hint="$t('slug_hint')"
            persistent-hint
            :rules="[v => !!v || $t('required'), v => v.length >= 2 || 'Tối thiểu 2 ký tự', v => /^[a-z0-9-]+$/.test(v) || 'Chỉ chứa a-z, 0-9, dấu -']"
          />
          </v-form>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="showDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" :loading="creating" :disabled="!form.name || !form.slug" @click="createTenant">{{ $t('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <!-- Delete Tenant Dialog -->
    <v-dialog v-model="deleteDialog" max-width="480">
      <v-card>
        <v-card-title class="text-error">Xóa công ty</v-card-title>
        <v-card-text>
          <v-alert type="error" variant="tonal" class="mb-3">
            Tất cả dữ liệu của <strong>{{ deletingTenant?.name }}</strong> sẽ bị xóa vĩnh viễn: kênh chat, tin nhắn, công việc, kết quả đánh giá, nhật ký chi phí. Hành động này không thể hoàn tác.
          </v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="deleteDialog = false">Hủy</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" @click="doDelete">Xóa vĩnh viễn</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snackbar" :color="snackbarColor" :timeout="3000">{{ snackbarText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import TenantCard from '../components/tenants/TenantCard.vue'
import { useTenantStore } from '../stores/tenants'
import { useAuthStore } from '../stores/auth'
import type { TenantBanner } from '../components/dashboard/banners'
import { writeCachedBannerImages } from '../components/dashboard/dashboardCache'

const BannerManager = defineAsyncComponent(() => import('../components/dashboard/BannerManager.vue'))

const tenantStore = useTenantStore()
const authStore = useAuthStore()
const isAdmin = () => authStore.user?.is_admin === true

const showDialog = ref(false)
const creating = ref(false)
const form = ref({ name: '', slug: '' })
const createFormRef = ref<any>(null)
const snackbar = ref(false)
const snackbarText = ref('')
const snackbarColor = ref('success')

// Lowercase without Vietnamese diacritics
function plainText(text: string) {
  return text.trim().toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/đ/g, 'd')
}

// Auto-generate slug from name
watch(() => form.value.name, (name) => {
  form.value.slug = plainText(name)
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '')
})

const SEARCH_FROM = 6
const search = ref<string | null>('')
const loading = ref(true)
const loadFailed = ref(false)

// The fewer companies, the more room each one gets.
const cardSize = computed(() => {
  const count = tenantStore.tenants.length
  return count === 1 ? 'hero' : count === 2 ? 'large' : 'regular'
})

// `order` is the place in the full list, so searching never changes a card's photo.
const shownTenants = computed(() => {
  const query = plainText(search.value || '')
  return tenantStore.tenants
    .map((tenant, order) => ({ tenant, order }))
    .filter(({ tenant }) => plainText(`${tenant.name} ${tenant.slug}`).includes(query))
})

const editingBannersId = ref('')
const editingBanners = computed(() => tenantStore.tenants.find(tenant => tenant.id === editingBannersId.value))

function saveBanners(images: TenantBanner[]) {
  if (!editingBanners.value) return
  editingBanners.value.banners = images
  writeCachedBannerImages(editingBanners.value.id, images)
}

async function load() {
  loading.value = true
  loadFailed.value = false
  try {
    await tenantStore.fetchTenants()
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(load)

const deleteDialog = ref(false)
const deleting = ref(false)
const deletingTenant = ref<{ id: string; name: string } | null>(null)

function confirmDelete(tenant: { id: string; name: string }) {
  deletingTenant.value = tenant
  deleteDialog.value = true
}

async function doDelete() {
  if (!deletingTenant.value) return
  deleting.value = true
  try {
    await tenantStore.deleteTenant(deletingTenant.value.id)
    deleteDialog.value = false
    snackbarColor.value = 'success'
    snackbarText.value = 'Đã xóa công ty'
    snackbar.value = true
  } catch (e: any) {
    snackbarColor.value = 'error'
    snackbarText.value = e?.response?.data?.error || 'Lỗi xóa công ty'
    snackbar.value = true
  } finally {
    deleting.value = false
  }
}

async function createTenant() {
  const { valid } = await createFormRef.value?.validate() || {}
  if (!valid) return
  creating.value = true
  try {
    await tenantStore.createTenant(form.value.name, form.value.slug)
    showDialog.value = false
    form.value = { name: '', slug: '' }
    snackbarColor.value = 'success'
    snackbarText.value = 'Tạo công ty thành công!'
    snackbar.value = true
    await tenantStore.fetchTenants()
  } catch (e: any) {
    snackbarColor.value = 'error'
    const err = e?.response?.data?.error
    snackbarText.value = err === 'invalid_request' ? 'Vui lòng kiểm tra lại thông tin' : err === 'slug_already_exists' ? 'Slug đã tồn tại' : err === 'slug_reserved' ? 'Slug này trùng đường dẫn của hệ thống, hãy chọn tên khác' : err || 'Lỗi tạo công ty'
    snackbar.value = true
  } finally {
    creating.value = false
  }
}
</script>

<style scoped>
.tenants-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  margin-bottom: 24px;
}
.tenants-head__text { flex: 1 1 220px; min-width: 0; }
.tenants-head__text :is(h1, p),
.tenants-empty :is(h2, p) { margin-block: 0; }
.tenants-head__text p,
.tenants-empty p { margin-top: 4px; }
.tenants-empty h2 { margin-top: 16px; }
.tenants-head__search { flex: 0 1 260px; }

.tenants-grid { display: grid; gap: 24px; }
.tenants-grid--large { grid-template-columns: repeat(auto-fit, minmax(min(100%, 380px), 1fr)); }
.tenants-grid--regular { grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr)); }

.tenants-skeleton {
  height: clamp(300px, calc(100dvh - 180px), 760px);
  border-radius: 20px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  animation: tenants-pulse 1.4s ease-in-out infinite alternate;
}
@keyframes tenants-pulse { to { opacity: 0.5; } }

.tenants-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: clamp(48px, 12vh, 120px) 24px;
  text-align: center;
}

@media (max-width: 599px) {
  .tenants-head { margin-bottom: 16px; }
  .tenants-head__search { flex: 1 1 100%; order: 3; }
  .tenants-grid { gap: 16px; }
}
@media (prefers-reduced-motion: reduce) {
  .tenants-skeleton { animation: none; }
}
</style>
