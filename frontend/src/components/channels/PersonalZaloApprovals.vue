<template>
  <v-card variant="outlined" rounded="xl" class="approval-card mb-4">
    <header class="approval-header">
      <div class="approval-emblem" aria-hidden="true">
        <v-icon size="24" icon="mdi-shield-account-outline" />
      </div>
      <div class="approval-intro">
        <h2
          :id="`${reviewId}-heading`"
          ref="reviewHeading"
          tabindex="-1"
          class="text-subtitle-1 font-weight-bold"
        >
          {{ t('personal_zalo_approval_title') }}
        </h2>
        <p class="text-body-2 text-medium-emphasis">{{ t('personal_zalo_approval_hint') }}</p>
      </div>
      <v-btn
        icon="mdi-refresh"
        variant="tonal"
        size="small"
        :loading="loading"
        :aria-label="t('refresh')"
        @click="loadApprovals"
      />
    </header>

    <div class="approval-body">
      <v-tabs
        :model-value="status"
        :aria-labelledby="`${reviewId}-heading`"
        color="primary"
        density="compact"
        class="approval-tabs"
        @update:model-value="selectStatus"
      >
        <v-tab
          v-for="tab in statuses"
          :id="`${reviewId}-${tab}`"
          :key="tab"
          :value="tab"
          :aria-controls="`${reviewId}-panel`"
          class="text-none"
        >
          {{ t(`personal_zalo_approval_${tab}`) }}
        </v-tab>
      </v-tabs>

      <section
        :id="`${reviewId}-panel`"
        role="tabpanel"
        tabindex="0"
        :aria-labelledby="`${reviewId}-${status}`"
        :aria-busy="loading"
      >
        <v-alert v-if="decisionError" type="error" variant="tonal" density="compact" class="mb-3">
          {{ decisionError }}
        </v-alert>
        <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">
          {{ loadError }}
        </v-alert>
        <v-progress-linear :active="loading" indeterminate color="primary" height="2" />
        <ul v-if="items.length" role="list" class="approval-list">
          <li v-for="item in items" :key="`${item.thread_type}:${item.thread_id}`" class="approval-row">
            <div class="approval-identity">
              <div class="approval-avatar" aria-hidden="true">
                <v-icon :icon="item.thread_type === 'group' ? 'mdi-account-group-outline' : 'mdi-account-outline'" size="20" />
              </div>
              <div class="approval-details">
                <div class="text-body-2 font-weight-bold">{{ item.display_name || item.thread_id }}</div>
                <div class="text-caption text-medium-emphasis">
                  {{ t(item.thread_type === 'group' ? 'personal_zalo_approval_group' : 'personal_zalo_approval_user') }}
                  <template v-if="item.display_name"> · {{ item.thread_id }}</template>
                </div>
              </div>
            </div>
            <time :datetime="item.first_seen_at" class="approval-date text-caption text-medium-emphasis">
              {{ dateTimeFormat.format(new Date(item.first_seen_at)) }}
            </time>
            <div class="approval-actions">
              <v-btn
                v-if="item.status !== 'approved'"
                size="small"
                variant="flat"
                class="approval-approve text-none"
                :loading="actionKey === decisionKey(item, 'approved')"
                :disabled="Boolean(actionKey)"
                @click="decide(item, 'approved')"
              >{{ t('personal_zalo_approval_approve') }}</v-btn>
              <v-btn
                v-if="item.status !== 'rejected'"
                size="small"
                variant="text"
                class="text-none"
                :loading="actionKey === decisionKey(item, 'rejected')"
                :disabled="Boolean(actionKey)"
                @click="decide(item, 'rejected')"
              >{{ t('personal_zalo_approval_reject') }}</v-btn>
            </div>
          </li>
        </ul>
        <div v-else-if="!loadError" class="approval-empty text-body-2 text-medium-emphasis">
          <v-icon v-if="!loading" icon="mdi-inbox-outline" size="26" aria-hidden="true" />
          {{ t(loading ? 'loading' : 'personal_zalo_approval_empty') }}
        </div>
      </section>

      <footer v-if="items.length || pageCount > 1" class="approval-footer">
        <span role="status" class="text-caption text-medium-emphasis">
          {{ items.length ? visibleRange : '' }}
        </span>
        <v-pagination
          v-if="pageCount > 1"
          v-model="page"
          :length="pageCount"
          :total-visible="5"
          :aria-label="t('personal_zalo_approval_pagination')"
          :page-aria-label="t('personal_zalo_approval_page', { page: '{0}' })"
          :current-page-aria-label="t('personal_zalo_approval_current_page', { page: '{0}' })"
          :previous-aria-label="t('back')"
          :next-aria-label="t('next')"
          density="compact"
        />
      </footer>
    </div>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import { useTenantEventRefresh } from '../../composables/useTenantEvents'

type Decision = 'approved' | 'rejected'
type ApprovalStatus = 'pending' | Decision
interface Approval {
  thread_type: 'user' | 'group'
  thread_id: string
  display_name: string
  status: ApprovalStatus
  first_seen_at: string
}

const props = defineProps<{ tenantId: string; channelId: string; focusReview?: boolean }>()
const emit = defineEmits<{ reviewFocused: [] }>()
const { t, locale } = useI18n()
const reviewHeading = ref<HTMLHeadingElement | null>(null)
const reviewId = useId()
const statuses = ['pending', 'approved', 'rejected'] as const
const status = ref<ApprovalStatus>('pending')
const items = ref<Approval[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 10
const offset = computed(() => (page.value - 1) * pageSize)
const pageCount = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const dateTimeFormat = computed(() => new Intl.DateTimeFormat(locale.value, {
  dateStyle: 'short',
  timeStyle: 'short',
}))
const numberFormat = computed(() => new Intl.NumberFormat(locale.value))
const visibleRange = computed(() => t('personal_zalo_approval_range', {
  start: numberFormat.value.format(offset.value + 1),
  end: numberFormat.value.format(offset.value + items.value.length),
  total: numberFormat.value.format(total.value),
}))
const loading = ref(false)
const loadError = ref('')
const decisionError = ref('')
const actionKey = ref('')
let latestRequest = 0
const endpoint = () => `/tenants/${props.tenantId}/channels/${props.channelId}/personal-zalo/approvals`

function selectStatus(value: unknown) {
  if (value !== 'pending' && value !== 'approved' && value !== 'rejected') return
  if (value === status.value) return
  status.value = value
  page.value = 1
  total.value = 0
  decisionError.value = ''
}

async function loadApprovals() {
  const request = ++latestRequest
  const requestedStatus = status.value
  const requestedPage = page.value
  loading.value = true
  loadError.value = ''
  try {
    const { data } = await api.get<{ items: Approval[]; total: number }>(endpoint(), {
      params: { status: requestedStatus, limit: pageSize, offset: offset.value },
    })
    if (request !== latestRequest || requestedStatus !== status.value || requestedPage !== page.value) return

    // New rows can arrive between the server's count and list queries.
    const minimumTotal = data.items.length ? offset.value + data.items.length : 0
    total.value = Math.max(data.total, minimumTotal)
    if (requestedPage > pageCount.value) {
      page.value = pageCount.value
      return
    }
    items.value = data.items
  } catch {
    if (request === latestRequest && requestedStatus === status.value && requestedPage === page.value) {
      loadError.value = t('personal_zalo_approval_load_error')
    }
  } finally {
    if (request === latestRequest) loading.value = false
  }
}

function decisionKey(item: Approval, decision: Decision) {
  return `${item.thread_type}:${item.thread_id}:${decision}`
}

async function decide(item: Approval, decision: Decision) {
  if (actionKey.value || item.status === decision) return
  actionKey.value = decisionKey(item, decision)
  decisionError.value = ''
  try {
    await api.put(`${endpoint()}/${item.thread_type}/${encodeURIComponent(item.thread_id)}`, {
      status: decision, expected_status: item.status,
    })
    await loadApprovals()
  } catch (err) {
    if ((err as { response?: { status?: number } }).response?.status === 409) {
      decisionError.value = t('personal_zalo_approval_stale')
      await loadApprovals()
    } else {
      decisionError.value = t('personal_zalo_approval_update_error')
    }
  } finally {
    actionKey.value = ''
  }
}

watch([status, page], () => {
  items.value = []
  void loadApprovals()
}, { immediate: true })
watch([() => props.focusReview, reviewHeading], ([focus, heading]) => {
  if (!focus || !heading) return
  selectStatus('pending')
  page.value = 1
  heading.focus()
  heading.scrollIntoView({ block: 'center' })
  emit('reviewFocused')
}, { flush: 'post' })
useTenantEventRefresh(() => props.tenantId, 'personal_zalo_approvals_updated', loadApprovals)
onUnmounted(() => { latestRequest++ })
</script>

<style scoped>
.approval-card {
  --approval-border: rgba(var(--v-theme-on-surface), 0.12);

  border-color: var(--approval-border);
}

.approval-header {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--approval-border);
}

.approval-emblem,
.approval-avatar {
  display: grid;
  flex: none;
  place-items: center;
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.09);
}

.approval-emblem {
  width: 42px;
  height: 42px;
  border-radius: 12px;
}

.approval-intro {
  flex: 1;
  min-width: 0;
}

.approval-intro h2 {
  margin-bottom: 2px;
}

.approval-body {
  padding: 0 20px 12px;
}

.approval-tabs {
  margin-bottom: 10px;
  border-bottom: 1px solid var(--approval-border);
}

.approval-list,
.approval-empty {
  border: 1px solid var(--approval-border);
  border-radius: 12px;
}

.approval-list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.approval-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 12px;
  padding: 8px 12px;
}

.approval-row + .approval-row {
  border-top: 1px solid var(--approval-border);
}

.approval-identity {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.approval-avatar {
  width: 34px;
  height: 34px;
  border-radius: 10px;
}

.approval-details {
  min-width: 0;
  overflow-wrap: anywhere;
}

.approval-date {
  font-variant-numeric: tabular-nums;
}

.approval-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 4px;
}

.approval-approve {
  color: rgb(var(--v-theme-on-surface));
  background: rgba(var(--v-theme-success), 0.14);
}

.approval-empty {
  display: grid;
  min-height: 100px;
  place-content: center;
  justify-items: center;
  gap: 8px;
  padding: 12px;
  text-align: center;
}

.approval-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 6px 12px;
  margin-top: 10px;
}

.approval-footer nav {
  max-width: 100%;
  margin-inline-start: auto;
}

@media (max-width: 600px) {
  .approval-header {
    padding: 12px;
  }

  .approval-body {
    padding-inline: 12px;
  }

  .approval-row {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 6px 10px;
  }

  .approval-identity {
    grid-column: 1 / -1;
  }

  .approval-footer :deep(.v-pagination__item),
  .approval-footer :deep(.v-pagination__prev),
  .approval-footer :deep(.v-pagination__next) {
    margin-inline: 1px;
  }
}
</style>
