<script setup lang="ts">
/** People who are not a customer yet: some wait for a code to be assigned, some still have to scan their QR. */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { glow } from '../../utils/glow'
import { relativeTime } from '../agent-sessions/sessionFormat'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { foldSearchText } from '../chat-memory/labels'
import CopyText from '../CopyText.vue'
import StatusTiles, { type StatusTile } from '../StatusTiles.vue'

type Waiting = 'pending_approval' | 'pending_verify'
export interface PendingCustomer {
  id: string
  status: string
  name: string
  avatar?: string
  phone_number?: string
  zalo_user_id?: string
  verify_token?: string
  created_at: string
  updated_at: string
}

const props = defineProps<{ customers: PendingCustomer[]; loading: boolean; canEdit: boolean }>()
const emit = defineEmits<{ approve: [customer: PendingCustomer]; qr: [customer: PendingCustomer]; delete: [id: string]; invite: []; refresh: [] }>()
const { t, locale } = useI18n()

/** Even rows of one, two, three or four cards. */
const pageSize = 12
const day = 86_400_000
const looks: { value: Waiting; icon: string; tone: 'warning' | 'info' }[] = [
  { value: 'pending_approval', icon: 'mdi-account-check-outline', tone: 'warning' },
  { value: 'pending_verify', icon: 'mdi-qrcode-scan', tone: 'info' },
]

const status = ref<Waiting | 'all'>('all')
const search = ref<string | null>('')
const page = ref(1)

const found = computed(() => {
  const words = foldSearchText(search.value)
  const now = Date.now()
  return looks.flatMap(look => props.customers.filter(customer => customer.status === look.value).map(customer => {
    const since = look.value === 'pending_approval' ? customer.updated_at : customer.created_at
    return { customer, look, since, late: now - Date.parse(since) > day }
  })).filter(({ customer }) => !words ||
    foldSearchText([customer.name, customer.phone_number, customer.zalo_user_id, customer.verify_token].join(' ')).includes(words))
})
const tiles = computed<StatusTile<Waiting | 'all'>[]>(() => [
  { value: 'all', label: t('crm_approvals_all'), icon: 'mdi-account-clock-outline', count: found.value.length },
  ...looks.map(look => ({ ...look, label: t(`crm_approvals_${look.value}`), count: found.value.filter(item => item.look === look).length })),
])
const matches = computed(() => found.value.filter(item => status.value === 'all' || item.look.value === status.value))
const pageCount = computed(() => Math.max(1, Math.ceil(matches.value.length / pageSize)))
const shown = computed(() => matches.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const range = computed(() => ({
  from: (page.value - 1) * pageSize + 1, to: Math.min(page.value * pageSize, matches.value.length), total: matches.value.length,
}))
const filtered = computed(() => status.value !== 'all' || !!search.value?.trim())
watch([status, search], () => { page.value = 1 })
watch(pageCount, count => { page.value = Math.min(page.value, count) })

function clearFilters() {
  search.value = ''
  status.value = 'all'
}
const exactTime = (iso: string) => new Date(iso).toLocaleString(locale.value)
</script>

<template>
  <v-card class="cqa-floating approvals" tag="section" :aria-label="t('crm_approvals')">
    <v-progress-linear v-if="loading" indeterminate color="primary" height="2" class="busy" />
    <StatusTiles v-model="status" :items="tiles" :label="t('crm_approvals_status')" testid="approvals-status" />

    <div class="cqa-tools">
      <v-text-field v-model="search" data-testid="approvals-search" prepend-inner-icon="mdi-magnify" clearable single-line hide-details
        density="compact" :placeholder="t('crm_approvals_search')" :aria-label="t('crm_approvals_search')" />
      <v-btn variant="outlined" prepend-icon="mdi-refresh" class="cqa-tool-icon text-none" :loading="loading" @click="emit('refresh')">
        {{ t('crm_cloudify_refresh') }}
      </v-btn>
    </div>

    <TransitionGroup v-if="shown.length" tag="ul" name="person" class="people" appear :aria-busy="loading">
      <li v-for="({ customer, look, since, late }, index) in shown" :key="customer.id" class="person cqa-glow" data-testid="approvals-person"
        :style="{ '--index': index, '--glow-tone': `var(--v-theme-${look.tone})` }" @pointermove="glow">
        <div class="head">
          <IdentityAvatar customer :name="customer.name" :src="customer.avatar" size="48" />
          <div class="who">
            <strong>{{ customer.name || customer.phone_number }}</strong>
            <span class="since" :class="{ 'is-late': late && look.value === 'pending_approval' }" :title="exactTime(since)">
              {{ t(`crm_approvals_since_${look.value}`, { time: relativeTime(since, locale).toLowerCase() }) }}
            </span>
          </div>
          <v-btn v-if="canEdit" icon="mdi-delete-outline" size="small" density="comfortable" variant="text" class="remove"
            :aria-label="t('crm_approvals_delete', { name: customer.name })" :title="t('crm_approvals_delete', { name: customer.name })"
            data-testid="approvals-delete" @click="emit('delete', customer.id)" />
        </div>
        <dl>
          <div>
            <dt>{{ t('crm_approvals_phone') }}</dt>
            <dd :class="{ missing: !customer.phone_number }">{{ customer.phone_number || t('crm_approvals_no_phone') }}</dd>
          </div>
          <div v-if="look.value === 'pending_approval'">
            <dt>{{ t('crm_approvals_zalo_id') }}</dt>
            <dd><CopyText v-if="customer.zalo_user_id" :text="customer.zalo_user_id" :label="t('crm_approvals_copy_id', { name: customer.name })" /></dd>
          </div>
          <div v-else>
            <dt>{{ t('crm_approvals_verify') }}</dt>
            <dd><CopyText :text="`verify ${customer.verify_token}`" :label="t('crm_approvals_copy_verify', { name: customer.name })" /></dd>
          </div>
        </dl>
        <div v-if="canEdit || look.value === 'pending_verify'" class="act">
          <span class="cqa-pill" :class="`is-${look.tone}`"><v-icon size="14" aria-hidden="true">{{ look.icon }}</v-icon>{{ t(`crm_approvals_${look.value}`) }}</span>
          <v-btn v-if="look.value === 'pending_approval'" color="primary" variant="flat" size="small" class="text-none" prepend-icon="mdi-check"
            data-testid="approvals-approve" @click="emit('approve', customer)">
            {{ t('crm_approvals_approve') }}
          </v-btn>
          <v-btn v-else variant="outlined" size="small" class="text-none" prepend-icon="mdi-qrcode" data-testid="approvals-qr" @click="emit('qr', customer)">
            {{ t('crm_approvals_qr') }}
          </v-btn>
        </div>
      </li>
    </TransitionGroup>
    <v-skeleton-loader v-else-if="loading" type="list-item-avatar-two-line@5" />
    <div v-else class="cqa-empty" data-testid="approvals-empty">
      <v-icon size="34" aria-hidden="true">{{ filtered ? 'mdi-account-search-outline' : 'mdi-check-all' }}</v-icon>
      <span>{{ t(filtered ? 'crm_cloudify_no_match' : 'crm_approvals_empty') }}</span>
      <v-btn v-if="filtered" size="small" variant="tonal" class="text-none" @click="clearFilters">{{ t('crm_cloudify_clear_filters') }}</v-btn>
      <v-btn v-else-if="canEdit" size="small" variant="tonal" class="text-none" prepend-icon="mdi-account-plus" @click="emit('invite')">
        {{ t('crm_approvals_invite') }}
      </v-btn>
    </div>

    <footer v-if="matches.length" class="cqa-foot">
      <span role="status">{{ t('crm_approvals_range', range) }}</span>
      <v-pagination v-if="pageCount > 1" v-model="page" :length="pageCount" :total-visible="5" density="compact" size="small" active-color="primary" />
    </footer>
  </v-card>
</template>

<style scoped>
.approvals { overflow: clip; }
.busy { position: absolute; inset: 0 0 auto; z-index: 3; }
.people { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 300px), 1fr)); gap: 12px; margin: 0; padding: 4px 20px 20px; list-style: none; }
.person {
  display: flex; flex-direction: column; gap: 14px; min-width: 0; padding: 14px; border: 1px solid var(--cqa-line); border-radius: 14px;
  transition: border-color .2s ease, box-shadow .25s ease, transform .25s cubic-bezier(.2, .8, .2, 1);
}
@media (hover: hover) {
  .person:hover { border-color: rgba(var(--glow-tone), .5); box-shadow: 0 10px 24px -16px rgba(var(--glow-tone), .9); transform: translateY(-2px); }
}
/* Above the light of .cqa-glow. */
.person > * { position: relative; }
.head { display: flex; align-items: center; gap: 12px; }
.who { flex: 1; min-width: 0; }
.who strong { display: block; font-size: .9375rem; font-weight: 650; line-height: 1.35; overflow-wrap: anywhere; }
.since { display: block; font-size: .78125rem; color: var(--cqa-muted); }
.since.is-late { color: color-mix(in srgb, rgb(var(--v-theme-warning)) 55%, rgb(var(--v-theme-on-surface))); font-weight: 600; }
.remove { align-self: flex-start; color: var(--cqa-muted); }
.remove:hover, .remove:focus-visible { color: rgb(var(--v-theme-error)); }
dl { display: grid; gap: 8px; margin: 0; }
dl > div { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: 28px; font-size: .8125rem; }
dt { flex: none; color: var(--cqa-muted); }
dd { min-width: 0; margin: 0; font-weight: 600; font-variant-numeric: tabular-nums; }
.missing { font-weight: 400; color: var(--cqa-muted); }
.act { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; margin-top: auto; padding-top: 12px; border-top: 1px solid var(--cqa-line); }
.act .v-btn { height: 32px; letter-spacing: normal; }
.act .v-btn--variant-outlined { border-color: rgba(var(--v-theme-on-surface), .2); }

.person-enter-active { transition: opacity .28s ease, transform .28s cubic-bezier(.2, .8, .2, 1); transition-delay: calc(var(--index) * 22ms); }
.person-enter-from { opacity: 0; transform: translateY(10px); }
/* The old page goes at once: two pages at a time would stretch the card. */
.person-leave-active { display: none; }
@media (max-width: 599.98px) { .people { padding: 0 14px 14px; } }
@media (prefers-reduced-motion: reduce) { .person, .person-enter-active { transition: none; transform: none !important; } }
</style>
