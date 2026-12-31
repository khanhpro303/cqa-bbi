<template>
  <!-- The code of another work. Resting on it previews that work, pressing it
       opens it. A touch screen cannot rest: there the preview has the button. -->
  <v-menu
    v-model="peek"
    :open-on-click="false"
    :open-on-hover="canHover"
    :open-delay="180"
    :close-delay="180"
    :close-on-content-click="false"
    location="bottom start"
    offset="8"
    max-width="none"
    transition="related-peek"
  >
    <template #activator="{ props: hover }">
      <button
        v-bind="hover"
        type="button"
        class="related-link"
        :class="{ 'related-link--compact': compact }"
        :aria-label="t('iw_related_open', { ref: related.ref })"
        :aria-busy="opening ? 'true' : undefined"
        data-testid="related-work-link"
        @click.stop="press"
      >
        <v-icon :size="compact ? 12 : 14">mdi-content-duplicate</v-icon>
        <span v-if="compact">{{ t('iw_related') }}</span>
        <span class="related-ref">#{{ related.ref }}</span>
        <v-progress-circular v-if="opening" indeterminate size="12" width="2" />
        <v-icon v-else-if="!compact" size="14" class="related-go">mdi-arrow-top-right</v-icon>
      </button>
    </template>

    <v-card class="related-peek" elevation="8" rounded="lg" data-testid="related-work-peek">
      <div v-if="!work" class="related-loading" role="status" :aria-label="t('loading')">
        <span /><span /><span />
      </div>
      <template v-else>
        <div class="related-head">
          <v-chip size="x-small" variant="tonal" :color="caseStatusColor(work.status)">{{ t(`cc_status_${work.status}`) }}</v-chip>
          <span class="related-ref">#{{ related.ref }}</span>
          <span class="related-time">{{ formatTimeOnly(work.created_at) }} {{ formatDateOnly(work.created_at) }}</span>
        </div>
        <div class="related-title">{{ work.title }}</div>
        <p v-if="words" class="related-words">{{ words }}</p>
        <dl class="related-facts">
          <div>
            <dt>{{ t('cc_assignee') }}</dt>
            <dd>
              <IdentityAvatar v-if="work.assignee_name" :name="work.assignee_name" :src="work.assignee_avatar" size="20" />
              <span class="related-fact">{{ work.assignee_name || '—' }}</span>
            </dd>
          </div>
          <div v-if="work.source_group_name || work.channel_name">
            <dt>{{ t('iw_source') }}</dt>
            <dd><span class="related-fact">{{ work.source_group_name || work.channel_name }}</span></dd>
          </div>
        </dl>
        <!-- The menu takes Enter for itself, so the button keeps it. -->
        <v-btn block size="small" variant="tonal" color="primary" append-icon="mdi-arrow-top-right" data-testid="related-work-open" @click="open" @keydown.enter.stop>
          {{ t('iw_related_view') }}
        </v-btn>
      </template>
    </v-card>
  </v-menu>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { caseStatusColor, formatDateOnly, formatTimeOnly, type CustomerCase } from './labels'
import { splitRelatedWork, type RelatedWork } from './related-work'

const props = defineProps<{ tenantId: string; related: RelatedWork; compact?: boolean }>()
const emit = defineEmits<{
  open: [work: CustomerCase]
  /** Words for the page's own toast. */
  failed: [message: string]
}>()

const { t } = useI18n()
const peek = ref(false)
const opening = ref(false)
const work = ref<CustomerCase | null>(null)
const words = computed(() => splitRelatedWork(work.value?.detail).rest)
// A tap also raises mouseenter, so a touch screen opens only by tapping.
const canHover = window.matchMedia?.('(hover: hover) and (pointer: fine)').matches ?? false

// One request serves a hover and the press that follows it, and fails once for both.
let request: Promise<CustomerCase | null> | null = null
function load() {
  const mine = request ?? find(props.tenantId, props.related.ref).finally(() => { if (request === mine) request = null })
  return request = mine
}
async function find(tenantId: string, code: string): Promise<CustomerCase | null> {
  const current = () => tenantId === props.tenantId && code === props.related.ref
  try {
    const { data } = await api.get<{ data?: CustomerCase[] }>(`/tenants/${tenantId}/internal-work`, {
      params: { q: code, status: 'all', per_page: 20 },
    })
    if (!current()) return null
    // The search also matches titles; only the code itself counts.
    work.value = data?.data?.find(row => [row.receipt_code, row.work_ref, row.id].includes(code)) ?? null
    if (!work.value) fail(t('iw_related_missing', { ref: code }))
    return work.value
  } catch {
    if (current()) fail(t('iw_related_failed', { ref: code }))
    return null
  }
}
function fail(message: string) {
  peek.value = false
  emit('failed', message)
}

// Each look reads the work again: its status may have changed meanwhile.
watch(peek, shown => { if (shown) void load() })
watch([() => props.tenantId, () => props.related.ref], () => {
  request = null
  work.value = null
  peek.value = false
})

function press() {
  if (canHover) void open()
  else peek.value = true
}
async function open() {
  if (opening.value) return
  opening.value = true
  const found = work.value ?? await load()
  opening.value = false
  if (!found) return
  peek.value = false
  emit('open', found)
}
</script>

<style scoped>
.related-link {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: 5px;
  max-width: 100%;
  padding: 2px 8px;
  border: 0;
  border-radius: 999px;
  font: inherit;
  font-size: 0.8125rem;
  font-weight: 600;
  line-height: 1.5;
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.09);
  cursor: pointer;
  transition: background-color 160ms ease;
}
.related-link:hover, .related-link[aria-expanded='true'] { background: rgba(var(--v-theme-primary), 0.17); }
.related-link:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.related-link--compact { gap: 4px; padding: 1px 7px; font-size: 0.6875rem; }
@media (pointer: coarse) { .related-link { min-height: 28px; } }
.related-link > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.related-ref { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; font-weight: 600; }
.related-go { transition: transform 160ms ease; }
.related-link:hover .related-go { transform: translate(1px, -1px); }

.related-peek { width: min(340px, calc(100vw - 32px)); padding: 14px; }
.related-head { display: flex; align-items: center; gap: 8px; font-size: 0.75rem; }
.related-time { margin-inline-start: auto; font-variant-numeric: tabular-nums; color: rgba(var(--v-theme-on-surface), 0.62); }
.related-title { margin-top: 8px; font-size: 0.9375rem; font-weight: 600; line-height: 1.35; overflow-wrap: anywhere; }
.related-words {
  display: -webkit-box;
  margin: 4px 0 0;
  overflow: hidden;
  font-size: 0.8125rem;
  line-height: 1.45;
  white-space: pre-line;
  overflow-wrap: anywhere;
  color: rgba(var(--v-theme-on-surface), 0.72);
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 4;
}
.related-facts { display: grid; gap: 6px; margin: 12px 0; font-size: 0.8125rem; }
.related-facts > div { display: flex; align-items: center; gap: 8px; min-width: 0; }
.related-facts dt { flex: 0 0 96px; color: rgba(var(--v-theme-on-surface), 0.62); }
.related-facts dd { display: flex; align-items: center; gap: 6px; min-width: 0; margin: 0; font-weight: 500; }
.related-fact { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.related-loading { display: grid; gap: 10px; padding-block: 4px; }
.related-loading span { height: 12px; border-radius: 6px; background: rgba(var(--v-theme-on-surface), 0.1); animation: related-wait 1.1s ease-in-out infinite alternate; }
.related-loading span:nth-child(1) { width: 45%; }
.related-loading span:nth-child(3) { width: 70%; }
@keyframes related-wait { to { opacity: 0.4; } }
@media (prefers-reduced-motion: reduce) {
  .related-loading span { animation: none; }
  .related-go, .related-link { transition: none; }
}
</style>

<!-- The menu lives outside this component's root, so its motion is not scoped. -->
<style>
.related-peek-enter-active { transition: opacity 160ms ease-out, transform 200ms cubic-bezier(0.2, 0.9, 0.3, 1.1); transform-origin: top left; }
.related-peek-leave-active { transition: opacity 100ms ease-in; }
.related-peek-enter-from { opacity: 0; transform: translateY(-6px) scale(0.97); }
.related-peek-leave-to { opacity: 0; }
@media (prefers-reduced-motion: reduce) {
  .related-peek-enter-active, .related-peek-leave-active { transition: none; }
}
</style>
