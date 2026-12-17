<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { foldSearchText } from '../chat-memory/labels'

type Group = {
  id: string
  name: string
  customer_code?: string
  customer_codes?: string[]
  description?: string
  channel?: { name?: string; channel_type?: string }
  zalo_group_id?: string
  zalo_group_link?: string
  bot_internal?: boolean
  needs_management?: boolean
  needs_management_explicit?: boolean
  owner_count?: number
  employees?: unknown[]
  customers?: unknown[]
  archived_at?: string
  created_at?: string
}
const props = defineProps<{
  groups: Group[]
  archived: boolean
  loading: boolean
  codesOf: (group: Group) => string[]
  isPersonal: (group: Group) => boolean
  memberCounts: Record<string, { total: number | null }>
}>()
const { t, locale } = useI18n()
const search = ref<string | null>('')
const channel = ref('all')
const managed = ref(false)
const sort = ref('az')
const collapsed = ref(new Set<string>())
const selected = ref<string | null>(null)
const categories = [
  { key: 'customers', icon: 'mdi-account-group-outline', label: 'crm_directory_customers' },
  { key: 'internal', icon: 'mdi-shield-account-outline', label: 'crm_directory_internal' },
  { key: 'other', icon: 'mdi-folder-question-outline', label: 'crm_directory_other' },
]
const channels = computed(() => [
  { value: 'all', title: t('crm_directory_all') },
  { value: 'personal', title: t('crm_directory_personal') },
  { value: 'gmf', title: 'Zalo GMF' },
  { value: 'unlinked', title: t('crm_directory_unlinked') },
])
const sorts = computed(() => [
  { value: 'az', title: t('crm_directory_az') },
  { value: 'za', title: t('crm_directory_za') },
  { value: 'newest', title: t('crm_directory_newest') },
  { value: 'oldest', title: t('crm_directory_oldest') },
  ...(props.archived ? [] : [{ value: 'members', title: t('crm_directory_members') }]),
])
const collator = new Intl.Collator('vi', { numeric: true, sensitivity: 'base' })
const terms = computed(() => foldSearchText(search.value).split(/\s+/).filter(Boolean))
const filtered = computed(() => !!terms.value.length || managed.value || channel.value !== 'all')

// Keep the search index independent of live totals and keyboard input.
const rows = computed(() => props.groups.map(group => {
  const codes = props.codesOf(group)
  const source = !group.zalo_group_id ? 'unlinked' : props.isPersonal(group) ? 'personal' : 'gmf'
  const category = codes.length ? 'customers' : group.bot_internal ? 'internal' : 'other'
  const sourceLabel = channels.value.find(item => item.value === source)!.title
  const date = Date.parse((props.archived ? group.archived_at : group.created_at) || '')
  const text = foldSearchText([group.name, ...codes, group.channel?.name, sourceLabel,
    group.zalo_group_id, group.id, group.description].join(' '))
  return { group, codes, source, category, sourceLabel, date, text }
}))

const matches = computed(() => rows.value.filter(row =>
  (!managed.value || row.group.needs_management) &&
  (channel.value === 'all' || channel.value === row.source) &&
  terms.value.every(term => row.text.includes(term)),
))
function total(group: Group) {
  return props.isPersonal(group) ? props.memberCounts[group.id]?.total ?? -1
    : (group.employees?.length ?? 0) + (group.customers?.length ?? 0)
}
const sections = computed(() => {
  const sorted = [...matches.value].sort((a, b) => {
    if (sort.value === 'members') {
      const diff = total(b.group) - total(a.group)
      if (diff) return diff
    }
    if (sort.value === 'newest' || sort.value === 'oldest') {
      if (Number.isNaN(a.date) !== Number.isNaN(b.date)) return Number.isNaN(a.date) ? 1 : -1
      if (a.date !== b.date && !Number.isNaN(a.date)) return sort.value === 'newest' ? b.date - a.date : a.date - b.date
    }
    return collator.compare(a.group.name, b.group.name) * (sort.value === 'za' ? -1 : 1)
  })
  return categories.map(section => ({
    ...section, rows: sorted.filter(row => row.category === section.key),
  })).filter(section => section.rows.length)
})
const allClosed = computed(() => sections.value.every(section => collapsed.value.has(section.key)))

function resetFilters() {
  search.value = ''
  channel.value = 'all'
  managed.value = false
}
function toggleSection(key: string) {
  if (collapsed.value.has(key)) collapsed.value.delete(key)
  else collapsed.value.add(key)
}
watch([search, channel, managed, () => props.archived], () => {
  collapsed.value.clear()
  selected.value = null
  if (props.archived && sort.value === 'members') sort.value = 'az'
})
</script>

<template>
  <div class="directory" :aria-busy="loading">
    <div class="filters">
      <v-text-field v-model="search" data-testid="crm-group-search" class="directory-search"
        :placeholder="t('crm_directory_search')" :aria-label="t('crm_directory_search')"
        prepend-inner-icon="mdi-magnify" clearable single-line hide-details density="compact" />
      <v-select v-model="channel" :items="channels" data-testid="crm-group-channel"
        prepend-inner-icon="mdi-filter-variant" single-line :aria-label="t('crm_directory_channel')" hide-details density="compact" />
      <v-select v-model="sort" :items="sorts" prepend-inner-icon="mdi-sort" single-line :aria-label="t('crm_directory_sort')" data-testid="crm-group-sort"
        hide-details density="compact" />
      <v-btn data-testid="crm-group-managed" class="managed text-none"
        :title="t('kiotviet_needs_management')" :aria-label="t('kiotviet_needs_management')" :color="managed ? 'primary' : undefined"
        :variant="managed ? 'tonal' : 'outlined'" :aria-pressed="managed" @click="managed = !managed"
        prepend-icon="mdi-briefcase-account-outline">
        <span>{{ t('kiotviet_needs_management') }}</span>
      </v-btn>
    </div>
    <div class="list-meta">
      <span role="status">{{ matches.length }}<template v-if="filtered"> / {{ groups.length }}</template> {{ t('crm_directory_groups') }}</span>
      <v-btn v-if="filtered" data-testid="crm-group-reset" size="small" variant="text" color="primary"
        class="text-none" @click="resetFilters">{{ t('crm_directory_reset') }}</v-btn>
      <v-spacer />
      <v-btn v-if="sections.length" class="text-none" size="small" variant="text"
        :prepend-icon="allClosed ? 'mdi-unfold-more-horizontal' : 'mdi-unfold-less-horizontal'"
        @click="collapsed = allClosed ? new Set() : new Set(sections.map(s => s.key))">
        {{ t(allClosed ? 'crm_directory_expand' : 'crm_directory_collapse') }}
      </v-btn>
    </div>

    <section v-for="section in sections" :key="section.key" class="category">
      <h2>
        <button type="button" class="section-toggle" :data-section="section.key"
          :aria-expanded="!collapsed.has(section.key)" :aria-controls="'section-' + section.key"
          @click="toggleSection(section.key)">
          <v-icon size="20">{{ section.icon }}</v-icon>
          {{ t(section.label) }}
          <span class="count">{{ section.rows.length }}</span>
          <v-icon size="20" class="ms-auto">{{ collapsed.has(section.key) ? 'mdi-chevron-down' : 'mdi-chevron-up' }}</v-icon>
        </button>
      </h2>
      <div :id="'section-' + section.key">
        <template v-if="!collapsed.has(section.key)">
          <article v-for="{ group, codes, sourceLabel, date } in section.rows" :key="group.id"
            :data-group-id="group.id" :class="{ expanded: selected === group.id }">
            <div class="summary">
              <h3>
                <button type="button" class="group-toggle" :aria-expanded="selected === group.id"
                  :aria-controls="'details-' + group.id" @click="selected = selected === group.id ? null : group.id">
                  <v-icon size="20" class="chevron">{{ selected === group.id ? 'mdi-chevron-down' : 'mdi-chevron-right' }}</v-icon>
                  <span>
                    <span class="name">{{ group.name }}</span>
                    <span class="subtitle">{{ sourceLabel }}<template v-if="group.channel?.name"> · {{ group.channel.name }}</template></span>
                  </span>
                </button>
              </h3>
              <div v-if="codes.length || group.needs_management" class="badges">
                <v-dialog v-if="codes.length" max-width="440" scrollable :aria-labelledby="'crm-group-codes-' + group.id">
                  <template #activator="{ props: activatorProps }">
                    <v-btn v-bind="activatorProps" size="small" color="indigo" variant="tonal" class="crm-group-codes text-none"
                      :aria-label="t('crm_directory_view_codes', { count: codes.length, name: group.name })">
                      <span class="crm-group-code-preview text-truncate">{{ codes[0] }}</span>
                      <span v-if="codes.length > 1" class="ms-1 font-weight-bold">+{{ codes.length - 1 }}</span>
                    </v-btn>
                  </template>
                  <template #default="{ isActive }">
                    <v-card>
                      <v-card-title :id="'crm-group-codes-' + group.id">{{ t('crm_directory_code') }}</v-card-title>
                      <v-card-text tabindex="0" class="code-list">
                        <p class="mb-2 font-weight-medium">{{ group.name }}</p>
                        <ul class="ps-4"><li v-for="code in codes" :key="code">{{ code }}</li></ul>
                      </v-card-text>
                      <v-card-actions class="justify-end">
                        <v-btn @click="isActive.value = false">{{ t('crm_directory_close') }}</v-btn>
                      </v-card-actions>
                    </v-card>
                  </template>
                </v-dialog>
                <span v-if="group.needs_management" class="management"
                  :aria-label="t(group.needs_management_explicit ? 'crm_managed_group_direct_hint' : 'crm_managed_group_inherited_hint')"
                  :title="t(group.needs_management_explicit ? 'crm_managed_group_direct_hint' : 'crm_managed_group_inherited_hint')">
                  <v-icon size="15">mdi-briefcase-account-outline</v-icon>
                  {{ t('kiotviet_needs_management') }}<template v-if="!group.needs_management_explicit"> · {{ t('crm_directory_inherited') }}</template>
                </span>
              </div>
              <div class="members"><slot name="members" :group="group" /></div>
              <span v-if="Number.isFinite(date)" class="date">
                {{ t(archived ? 'crm_directory_archived_on' : 'crm_directory_created') }}
                <time :datetime="new Date(date).toISOString()">{{ new Date(date).toLocaleDateString(locale || 'vi') }}</time>
              </span>
            </div>
            <div :id="'details-' + group.id">
              <div v-if="selected === group.id" class="details">
                <div v-if="group.description || group.zalo_group_id" class="info">
                  <span v-if="group.description">{{ group.description }}</span>
                  <span v-if="group.zalo_group_id">{{ t('crm_directory_id') }} · <code>{{ group.zalo_group_id }}</code></span>
                </div>
                <div class="actions"><slot name="actions" :group="group" /></div>
              </div>
            </div>
          </article>
        </template>
      </div>
    </section>
    <div v-if="!matches.length && !loading" class="empty">
      <v-icon size="32" class="mb-2">{{ filtered ? 'mdi-magnify-close' : 'mdi-account-group-outline' }}</v-icon>
      <div>{{ t(filtered ? 'crm_directory_none' : archived ? 'crm_directory_empty_archive' : 'crm_directory_empty') }}</div>
    </div>
  </div>
</template>

<style scoped>
.directory {
  --line: rgba(var(--v-border-color), 0.09);
  --muted: rgba(var(--v-theme-on-surface), 0.68);
  --tint: rgba(var(--v-theme-on-surface), 0.035);
  color: rgba(var(--v-theme-on-surface), .88);
  container: directory / inline-size;
  padding: 0 0 6px;
  font-size: .875rem;
}
.v-theme--light .directory {
  --tint: #f6f7f9;
  --muted: #647084;
  color: #202938;
}
.filters {
  padding: 0 20px;
  display: grid;
  grid-template-columns: minmax(0, 1fr) 170px 202px auto;
  gap: 12px;
}
.filters > * { min-width: 0; }
.filters :deep(.v-field) { border-radius: 9px; font-size: .875rem; }
.filters :deep(.v-field__outline) { --v-field-border-opacity: .25; }
.managed { height: 40px; letter-spacing: normal; border-color: var(--line); }
.list-meta, .section-toggle, .group-toggle, .badges, .info, .actions, .management {
  display: flex;
  align-items: center;
}
.list-meta {
  margin: 8px 14px 8px 20px;
  min-height: 32px;
  color: var(--muted);
  font-size: .8125rem;
  font-variant-numeric: tabular-nums;
  flex-wrap: wrap;
}
.category {
  border-top: 1px solid var(--line);
  overflow: hidden;
}

h2, h3 { margin: 0; min-width: 0; }
.section-toggle, .group-toggle {
  appearance: none;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  font-family: inherit;
  width: 100%;
  text-align: start;
  gap: 10px;
  line-height: 1.45;
  font-size: .90625rem;
  font-weight: 600;
}
.section-toggle { background: var(--tint); padding: 12px 20px; font-weight: 650; }
.section-toggle :deep(.v-icon), .chevron { color: var(--muted); }
.section-toggle[data-section="customers"] .v-icon:first-child { color: rgb(var(--v-theme-primary)); }
.section-toggle[data-section="internal"] .v-icon:first-child { color: #657bb8; }
.section-toggle[data-section="other"] .v-icon:first-child { color: #bb7811; }
.section-toggle:hover, article:not(.expanded) .summary:hover { background-color: rgba(var(--v-theme-on-surface), .035); }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -3px; }
.count {
  background: rgba(var(--v-theme-on-surface), .07);
  padding: 2px 8px;
  border-radius: 12px;
  font-size: .75rem;
  font-variant-numeric: tabular-nums;
}
article + article { border-top: 1px solid var(--line); }
.summary {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(140px, 23%) 224px 92px;
  gap: 12px;
  align-items: center;
  padding: 0 22px 0 30px;
}
.group-toggle { padding: 13px 0; overflow-wrap: anywhere; }
.group-toggle > span { min-width: 0; }
.group-toggle::after { content: ""; position: absolute; inset: 0; }
.members, .badges { position: relative; width: fit-content; }
.group-toggle:hover .name { color: rgb(var(--v-theme-primary)); }
.directory-search :deep(input::placeholder) { opacity: .76; }
.filters :deep(.v-field__input) { font-size: .875rem; }
.filters :deep(.v-select .v-field__input) { flex-wrap: nowrap; }
.filters :deep(.v-select__selection-text) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.subtitle, .date {
  display: block;
  font-size: .8125rem;
  font-weight: 400;
  color: var(--muted);
}
.subtitle { margin-top: 3px; }
.date { grid-column: 4; text-align: end; font-size: .75rem; }
.date time { display: block; font-variant-numeric: tabular-nums; color: rgb(var(--v-theme-on-surface)); font-size: .8125rem; }
.badges, .actions, .info { flex-wrap: wrap; gap: 8px; }
.badges { min-width: 0; padding: 8px 0; }
.management { font-size: .75rem; gap: 4px; font-weight: 500; color: var(--muted); }
.crm-group-codes { max-width: 100%; letter-spacing: normal; }
.crm-group-codes :deep(.v-btn__content) { min-width: 0; }
.code-list, .info { overflow-wrap: anywhere; }
.members { grid-column: 3; justify-self: start; max-width: 100%; min-width: 0; }
.members :deep(.v-btn) { max-width: 100%; min-height: 36px; height: auto; letter-spacing: normal; font-size: .8125rem; padding: 4px 6px; }
.members :deep(.v-btn__content) { flex-wrap: wrap; row-gap: 4px; }
.expanded { box-shadow: inset 3px 0 rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .025); }
.expanded .chevron, .expanded .name { color: rgb(var(--v-theme-primary)); }
.details { padding: 0 22px 18px 60px; }
.info { color: var(--muted); justify-content: space-between; margin-bottom: 12px; }
.actions :deep(.v-btn), .list-meta :deep(.v-btn) { letter-spacing: normal; text-transform: none; }
.actions :deep(.v-btn) { font-size: .8125rem; min-height: 36px; padding-inline: 10px; }
.members :deep(.member-link) { color: var(--muted); }
.members :deep(.text-warning) { color: #986009 !important; }
.v-theme--dark .members :deep(.text-warning) { color: #ffbd56 !important; }
.members :deep(.member-link:hover) { color: rgb(var(--v-theme-primary)); }
.actions { gap: 4px; }
.empty { padding: 36px 8px; text-align: center; color: var(--muted); }
@container directory (max-width: 880px) {
  .filters { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; }
  .directory-search { grid-column: 1 / -1; }
  .summary { grid-template-columns: minmax(0, 1fr) 224px 86px; gap: 0 12px; }
  .badges { grid-row: 2; padding: 0 0 12px 30px; }
  .members { grid-column: 2; }
  .date { grid-column: 3; }
}
@container directory (max-width: 650px) {
  .filters { grid-template-columns: repeat(2, minmax(0, 1fr)) 40px; gap: 8px; }
  .managed { padding: 0; }
  .managed :deep(.v-btn__prepend) { margin: 0; }
  .managed :deep(.v-btn__content) { display: none; }
  .filters :deep(.v-select .v-field__prepend-inner) { display: none; }
  .filters :deep(.v-field__input) { font-size: .8125rem; }
  .filters :deep(.v-select .v-field) { padding-inline: 8px; }
  .filters :deep(.v-select .v-field__input) { padding-inline-start: 0; }
  .filters :deep(.v-select .v-field__append-inner) { padding-inline-start: 2px; }
  .summary { display: flex; flex-wrap: wrap; gap: 6px 10px; padding: 0 12px 10px; }
  .summary h3 { width: 100%; }
  .group-toggle { padding: 12px 0 0; gap: 6px; }
  .badges { padding: 0; }
  .badges { margin-inline-start: 26px; }
  .date { display: none; }
  .expanded .date { display: flex; gap: 6px; align-items: center; width: 100%; margin-inline-start: 26px; }
  .members { margin-inline-start: 20px; }
  .badges + .members { margin-inline-start: 0; }
  .members, .badges { max-width: calc(100% - 26px); }
  .details { padding: 12px; border-top: 1px solid var(--line); }
  .section-toggle { padding: 12px; font-size: .875rem; gap: 6px; }
  .actions { gap: 6px; }
}
@container directory (max-width: 450px) {
  .badges + .members { margin-inline-start: 20px; }
  .badges { width: 100%; }
}
@media (max-width: 640px) {
  .filters { padding: 0 12px; }
  .list-meta { margin-inline: 12px; }
}
</style>
