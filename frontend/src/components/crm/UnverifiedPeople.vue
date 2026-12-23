<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { foldSearchText } from '../chat-memory/labels'
import { canLinkDirectly, type UnverifiedPerson } from './unverifiedPeople'

const props = defineProps<{
  people: UnverifiedPerson[]
  loading: boolean
  failed: boolean
  canLink: boolean
  canInvite: boolean
}>()
const emit = defineEmits<{ link: [person: UnverifiedPerson]; invite: [person: UnverifiedPerson]; retry: [] }>()
const { t } = useI18n()

const pageSize = 6
const stackSize = 5
const expanded = ref(false)
const search = ref<string | null>('')
const groupId = ref<string | null>(null)
const page = ref(1)

const collator = new Intl.Collator('vi', { numeric: true, sensitivity: 'base' })
// Whoever Zalo names comes first; a bare ID is the hardest to act on.
const sorted = computed(() => [...props.people].sort((a, b) =>
  Number(!a.name) - Number(!b.name) || collator.compare(a.name || a.zalo_user_id, b.name || b.zalo_user_id)))
const faces = computed(() => [...sorted.value].sort((a, b) => Number(!a.avatar) - Number(!b.avatar)).slice(0, stackSize))
const groups = computed(() => [...new Map(props.people.flatMap(person => person.groups).map(group => [group.id, group])).values()]
  .sort((a, b) => collator.compare(a.name, b.name)))
const matches = computed(() => {
  const terms = foldSearchText(search.value).split(/\s+/).filter(Boolean)
  return sorted.value.filter(person => {
    if (groupId.value && !person.groups.some(group => group.id === groupId.value)) return false
    const text = foldSearchText([person.name, person.zalo_user_id, ...person.groups.map(group => group.name)].join(' '))
    return terms.every(term => text.includes(term))
  })
})
const pageCount = computed(() => Math.max(1, Math.ceil(matches.value.length / pageSize)))
const shown = computed(() => matches.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const range = computed(() => ({
  from: matches.value.length ? (page.value - 1) * pageSize + 1 : 0,
  to: Math.min(page.value * pageSize, matches.value.length),
  total: matches.value.length,
}))
// Room for one full page, whatever the filter or the last page holds, so the
// content below never moves while someone browses.
const reserved = computed(() => {
  const slots = Math.max(1, Math.min(pageSize, props.people.length || pageSize))
  return { '--rows-1': slots, '--rows-2': Math.ceil(slots / 2), '--rows-3': Math.ceil(slots / 3) }
})

watch([search, groupId], () => { page.value = 1 })
watch(pageCount, count => { if (page.value > count) page.value = count })
watch(groups, list => { if (groupId.value && !list.some(group => group.id === groupId.value)) groupId.value = null })

const waiting = computed(() => props.loading && !props.people.length)
const broken = computed(() => props.failed && !props.people.length && !props.loading)
const displayName = (person: UnverifiedPerson) => person.name || t('crm_unverified_no_name')
</script>

<template>
  <v-card tag="section" class="cqa-floating people" aria-labelledby="crm-managed-unverified-title">
    <h2 id="crm-managed-unverified-title" class="heading">
      <button type="button" class="toggle" data-testid="unverified-toggle" :disabled="!people.length"
        :aria-expanded="people.length ? expanded : undefined" aria-controls="crm-unverified-people" @click="expanded = !expanded">
        <span class="tile" :class="{ done: !people.length && !waiting && !broken }" aria-hidden="true">
          <v-icon size="21">{{ people.length || waiting || broken ? 'mdi-account-question-outline' : 'mdi-account-check-outline' }}</v-icon>
        </span>
        <span class="heading-text">
          <span class="title">
            <template v-if="people.length">{{ t('crm_unverified_count', { count: people.length }) }}</template>
            <template v-else>{{ t('crm_managed_unverified_title') }}</template>
          </span>
          <span class="hint">{{ t(people.length || waiting || broken ? 'crm_unverified_hint' : 'crm_unverified_done') }}</span>
        </span>
        <span v-if="people.length" class="stack" aria-hidden="true">
          <IdentityAvatar v-for="person in faces" :key="person.id" customer :name="person.name || '?'" :src="person.avatar" />
          <span v-if="people.length > faces.length" class="more">+{{ people.length - faces.length }}</span>
        </span>
        <v-icon v-if="people.length" class="chevron" :class="{ open: expanded }" aria-hidden="true">mdi-chevron-down</v-icon>
      </button>
    </h2>
    <v-progress-linear v-if="waiting" indeterminate color="primary" height="2" />

    <v-alert v-if="broken" type="error" variant="tonal" density="compact" class="mx-5 mb-4">
      {{ t('crm_managed_unverified_error') }}
      <template #append>
        <v-btn size="small" variant="text" class="text-none" @click="emit('retry')">{{ t('refresh') }}</v-btn>
      </template>
    </v-alert>

    <v-expand-transition>
      <div v-if="expanded && people.length" id="crm-unverified-people" class="body">
        <div class="tools">
          <v-text-field v-model="search" data-testid="unverified-search" prepend-inner-icon="mdi-magnify" clearable single-line
            hide-details density="compact" :placeholder="t('crm_unverified_search')" :aria-label="t('crm_unverified_search')" />
          <v-select v-if="groups.length > 1" v-model="groupId" :items="groups" item-title="name" item-value="id" clearable
            single-line hide-details density="compact" prepend-inner-icon="mdi-account-group-outline"
            :placeholder="t('crm_unverified_all_groups')" :aria-label="t('crm_unverified_all_groups')" />
        </div>

        <div class="area" :style="reserved">
          <TransitionGroup v-if="shown.length" tag="ul" name="person" class="grid" appear>
            <li v-for="(person, index) in shown" :key="person.id" class="person" :style="{ '--index': index }">
              <IdentityAvatar customer class="face" :name="person.name || '?'" :src="person.avatar" />
              <div class="who">
                <span class="name" :class="{ unnamed: !person.name }" :title="`${displayName(person)} · Zalo ID ${person.zalo_user_id}`">
                  {{ displayName(person) }}
                </span>
                <span class="where" :title="person.groups.map(group => group.name).join('\n')">
                  <v-icon size="14" aria-hidden="true">mdi-account-group-outline</v-icon>
                  <span class="group-name">{{ person.groups[0]?.name }}</span>
                  <span v-if="person.groups.length > 1" class="extra">+{{ person.groups.length - 1 }}</span>
                </span>
              </div>
              <v-btn v-if="canLinkDirectly(person) ? canLink : canInvite" size="small" variant="tonal" color="primary"
                class="action text-none" :prepend-icon="canLinkDirectly(person) ? 'mdi-link-variant' : 'mdi-qrcode'"
                :aria-label="t(canLinkDirectly(person) ? 'crm_unverified_link_name' : 'crm_unverified_invite_name', { name: displayName(person) })"
                @click="canLinkDirectly(person) ? emit('link', person) : emit('invite', person)">
                {{ t(canLinkDirectly(person) ? 'crm_unverified_link' : 'crm_unverified_invite') }}
              </v-btn>
            </li>
          </TransitionGroup>
          <div v-else class="nobody">
            <v-icon size="30" class="mb-1" aria-hidden="true">mdi-account-search-outline</v-icon>
            {{ t('crm_unverified_no_match') }}
          </div>
        </div>

        <div class="foot">
          <span role="status">{{ t('crm_unverified_range', range) }}</span>
          <v-pagination v-model="page" :length="pageCount" :total-visible="5" density="compact" size="small" active-color="primary" />
        </div>
      </div>
    </v-expand-transition>
  </v-card>
</template>

<style scoped>
.people { container: people / inline-size; }
.heading { margin: 0; font: inherit; }
.toggle {
  display: flex; align-items: center; gap: 14px; width: 100%; padding: 14px 20px;
  border: 0; background: none; color: inherit; font: inherit; text-align: start; cursor: pointer;
  transition: background-color .18s ease;
}
.toggle:disabled { cursor: default; }
.toggle:not(:disabled):hover { background: var(--cqa-tint); }
.toggle:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -3px; border-radius: var(--cqa-radius); }
.tile {
  display: grid; place-items: center; flex: none; width: 40px; height: 40px; border-radius: 12px;
  color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .1);
}
.tile.done { color: rgb(var(--v-theme-success)); background: rgba(var(--v-theme-success), .12); }
.heading-text { flex: 1; min-width: 0; }
.title { display: block; font-size: 1rem; font-weight: 650; line-height: 1.4; }
.hint { display: block; margin-top: 1px; font-size: .8125rem; color: var(--cqa-muted); line-height: 1.45; }

.stack { --avatar-size: 32px; display: flex; flex: none; }
.stack > * {
  box-shadow: 0 0 0 2px rgb(var(--v-theme-surface));
  transition: margin .25s cubic-bezier(.2, .8, .2, 1);
}
.stack > * + * { margin-inline-start: -10px; }
.toggle:hover .stack > * + * { margin-inline-start: -5px; }
.more {
  display: grid; place-items: center; min-width: 32px; height: 32px; padding: 0 7px; border-radius: 16px;
  font-size: .75rem; font-weight: 650; font-variant-numeric: tabular-nums;
  background: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 9%, rgb(var(--v-theme-surface)));
}
.chevron { color: var(--cqa-muted); transition: transform .25s cubic-bezier(.2, .8, .2, 1); }
.chevron.open { transform: rotate(180deg); }

.tools { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 280px); gap: 12px; padding: 12px 20px 14px; }
.tools > :only-child { grid-column: 1 / -1; }
.tools :deep(.v-field) { border-radius: 10px; font-size: .875rem; }
.tools :deep(.v-select .v-field__input) { flex-wrap: nowrap; }
.tools :deep(.v-select__selection-text) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.area {
  --row: 72px; --gap: 10px; --columns: 3; --rows: var(--rows-3);
  height: calc(var(--rows) * (var(--row) + var(--gap)) - var(--gap));
  margin: 0 20px;
}
.grid {
  position: relative; display: grid; gap: var(--gap); margin: 0; padding: 0; list-style: none;
  grid-template-columns: repeat(var(--columns), minmax(0, 1fr)); grid-auto-rows: var(--row);
}
.person {
  display: flex; align-items: center; gap: 12px; min-width: 0; padding: 0 12px;
  border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); background: rgb(var(--v-theme-surface));
  transition: transform .2s ease, border-color .2s ease, box-shadow .2s ease;
}
.person:hover, .person:focus-within {
  transform: translateY(-2px); border-color: rgba(var(--v-theme-primary), .35); box-shadow: var(--cqa-shadow-float);
}
.face { --avatar-size: 44px; }
.who { flex: 1; min-width: 0; }
.name { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: .90625rem; font-weight: 600; line-height: 1.4; }
.unnamed { color: var(--cqa-muted); font-weight: 500; }
.where { display: flex; align-items: center; gap: 5px; margin-top: 2px; font-size: .78125rem; color: var(--cqa-muted); }
.group-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.extra { flex: none; padding: 0 6px; border-radius: 9px; font-weight: 600; background: rgba(var(--v-theme-on-surface), .07); }
.action { flex: none; letter-spacing: normal; }
.nobody { display: flex; flex-direction: column; align-items: center; justify-content: center; height: 100%; font-size: .875rem; color: var(--cqa-muted); }

.foot {
  display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-top: 14px; padding: 8px 14px 8px 20px;
  border-top: 1px solid var(--cqa-line); background: var(--cqa-tint);
  font-size: .8125rem; color: var(--cqa-muted); font-variant-numeric: tabular-nums;
}
.foot > span { white-space: nowrap; }

.person-enter-active { transition: opacity .28s ease, transform .28s cubic-bezier(.2, .8, .2, 1); transition-delay: calc(var(--index) * 28ms); }
.person-enter-from { opacity: 0; transform: translateY(10px) scale(.98); }
.person-move { transition: transform .3s cubic-bezier(.2, .8, .2, 1); }
/* The old page goes at once: two pages side by side would stretch the area. */
.person-leave-active { display: none; }

@container people (max-width: 1040px) { .area { --columns: 2; --rows: var(--rows-2); } }
@container people (max-width: 640px) {
  .area { --columns: 1; --rows: var(--rows-1); --row: 64px; --gap: 8px; margin: 0 12px; }
  .toggle { gap: 10px; padding: 14px; }
  .tile { display: none; }
  .stack { --avatar-size: 28px; }
  .stack > :nth-child(n + 4):not(.more) { display: none; }
  .stack .more { display: none; }
  .tools { grid-template-columns: minmax(0, 1fr); gap: 8px; padding: 12px; }
  .foot { padding: 8px 6px 8px 14px; }
}
@media (prefers-reduced-motion: reduce) {
  .people *, .people *::before { transition: none !important; animation: none !important; }
}
</style>
