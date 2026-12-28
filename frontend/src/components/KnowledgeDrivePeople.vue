<!--
  Whom the Google guard checks: everyone of the workspace with their avatar, and
  whether they linked a Google account. Those who did not come first, because
  only their tags count.
-->
<template>
  <div class="people">
    <div class="people-head">
      <p class="people-sum" data-testid="kd-people-sum">
        <strong>{{ linked }}/{{ people.length }}</strong> {{ $t('kd_people_linked') }}
        <span class="people-bar" aria-hidden="true"><i :style="{ width: `${(linked / people.length) * 100}%` }" /></span>
      </p>
      <ViewModeToggle v-model="shown" :label="$t('kd_guard')" :options="options" data-testid="kd-people-filter" />
    </div>
    <ul v-if="onPage.length" class="people-grid" :style="pages > 1 ? { '--slots': PER_PAGE } : undefined">
      <li v-for="person in onPage" :key="person.user_id" class="person" data-testid="kd-person">
        <span class="face">
          <IdentityAvatar :name="person.name || person.email" :src="person.avatar" size="42" />
          <span class="face-badge" :class="{ 'is-off': !person.google_linked }" aria-hidden="true">
            <img v-if="person.google_linked" src="/assets/brand/google-logo.svg" alt="">
            <v-icon v-else icon="mdi-link-variant-off" size="11" />
          </span>
        </span>
        <span class="who">
          <b :title="person.email">{{ person.name || person.email }}</b>
          <small v-if="person.department || person.name">{{ person.department || person.email }}</small>
        </span>
        <span class="cqa-pill" :class="person.google_linked ? 'is-success' : 'is-quiet'">{{ $t(person.google_linked ? 'kd_people_on' : 'kd_people_off') }}</span>
      </li>
    </ul>
    <p v-else class="nobody">{{ $t('kd_people_none') }}</p>
    <v-pagination v-if="pages > 1" v-model="page" :length="pages" :total-visible="5" density="compact" size="small" class="mt-2" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from './channels/IdentityAvatar.vue'
import ViewModeToggle from './ViewModeToggle.vue'

export interface DrivePerson { user_id: string; name: string; email: string; department: string; google_linked: boolean; avatar?: string }

const props = defineProps<{ people: DrivePerson[] }>()
const { t } = useI18n()

const PER_PAGE = 6
const shown = ref<'all' | 'off' | 'on'>('all')
const page = ref(1)

const linked = computed(() => props.people.filter((person) => person.google_linked).length)
const options = computed(() => [
  { value: 'all' as const, label: `${t('kd_people_all')} ${props.people.length}` },
  { value: 'off' as const, label: `${t('kd_people_off')} ${props.people.length - linked.value}` },
  { value: 'on' as const, label: `${t('kd_people_on')} ${linked.value}` },
])
const matches = computed(() => (shown.value === 'all'
  ? [...props.people].sort((a, b) => Number(a.google_linked) - Number(b.google_linked))
  : props.people.filter((person) => person.google_linked === (shown.value === 'on'))))
const pages = computed(() => Math.max(1, Math.ceil(matches.value.length / PER_PAGE)))
const onPage = computed(() => matches.value.slice((page.value - 1) * PER_PAGE, page.value * PER_PAGE))

watch(shown, () => { page.value = 1 })
watch(pages, (count) => { if (page.value > count) page.value = count })
</script>

<style scoped>
.people { container: drive-people / inline-size; }
.people-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px 16px; margin-bottom: 12px; }
.people-sum { flex: 1 1 190px; margin: 0; color: var(--cqa-muted); font-size: .8125rem; font-variant-numeric: tabular-nums; }
.people-sum strong { color: rgb(var(--v-theme-on-surface)); font-size: 1rem; font-weight: 700; }
.people-bar { display: block; max-width: 220px; height: 5px; margin-top: 6px; overflow: hidden; border-radius: 3px; background: rgba(var(--v-theme-on-surface), .08); }
.people-bar i { display: block; height: 100%; border-radius: inherit; background: rgb(var(--v-theme-success)); transition: width .4s cubic-bezier(.2, .8, .2, 1); }

/* With more than one page, a short last page keeps the height of a full one. */
.people-grid {
  --row: 64px; --columns: 2;
  display: grid; grid-template-columns: repeat(var(--columns), minmax(0, 1fr)); grid-auto-rows: minmax(var(--row), auto); align-content: start; gap: 8px;
  min-height: calc(var(--slots, 0) / var(--columns) * (var(--row) + 8px) - 8px);
  margin: 0; padding: 0; list-style: none;
}
.person {
  display: flex; align-items: center; gap: 12px; min-width: 0; padding: 8px 12px;
  border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); background: rgb(var(--v-theme-surface));
  transition: border-color .2s ease, box-shadow .2s ease;
}
.person:hover { border-color: rgba(var(--v-theme-primary), .35); box-shadow: var(--cqa-shadow-float); }
.face { position: relative; flex: none; line-height: 0; }
.face-badge {
  position: absolute; right: -3px; bottom: -3px; display: grid; place-items: center; width: 19px; height: 19px;
  border: 2px solid rgb(var(--v-theme-surface)); border-radius: 50%; background: #fff;
}
.face-badge img { width: 11px; height: 11px; }
.face-badge.is-off { background: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 14%, rgb(var(--v-theme-surface))); color: var(--cqa-muted); }
.who { flex: 1; min-width: 0; }
.who b, .who small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.who b { font-size: .875rem; font-weight: 600; line-height: 1.4; }
.who small { color: var(--cqa-muted); font-size: .78125rem; }
.person > .cqa-pill { flex: none; }
.nobody { margin: 0; padding: 20px 0; color: var(--cqa-muted); font-size: .875rem; text-align: center; }

@container drive-people (max-width: 560px) { .people-grid { --row: 60px; --columns: 1; } }
@media (prefers-reduced-motion: reduce) { .person, .people-bar i { transition: none; } }
</style>
