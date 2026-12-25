<template>
  <LogHistory
    :title="$t('activity_logs')" path="activity-logs" :filters="filters"
    :columns="[$t('action'), $t('user'), $t('detail')]"
    :timestamp="(log: ActivityLog) => log.created_at" :row-label="title"
  >
    <template #filters>
      <v-select :model-value="filterAction" :items="actionOptions" :label="$t('action')" density="compact" clearable hide-details
        :list-props="{ density: 'compact' }" @update:model-value="filterBy" />
    </template>
    <template #cells="{ log }">
      <td class="activity-action">
        <span class="activity-label" :class="`is-${tone(log)}`">
          <span class="activity-icon" aria-hidden="true"><v-icon size="18">{{ areaOf(log.action).icon }}</v-icon></span>
          <span class="activity-name">
            <b>{{ title(log) }}</b>
            <small>{{ $t(areaOf(log.action).label) }}</small>
          </span>
        </span>
      </td>
      <td class="activity-user"><LogActor :user-id="log.user_id" :email="log.user_email" :users="userStore.users" /></td>
      <td class="activity-preview">
        <b v-if="story(log).subject">{{ story(log).subject }}</b>
        <span v-if="story(log).text">{{ story(log).text }}</span>
        <span v-if="story(log).error" class="log-error">{{ story(log).error }}</span>
        <span v-if="!story(log).subject && !story(log).text && !story(log).error">—</span>
      </td>
    </template>
    <template #details="{ log }">
      <template v-if="story(log).error">
        <strong>{{ $t('error') }}</strong>
        <p class="log-error">{{ story(log).error }}</p>
      </template>
      <template v-if="story(log).subject || story(log).text">
        <strong>{{ $t('detail') }}</strong>
        <p v-if="story(log).subject"><b>{{ story(log).subject }}</b></p>
        <p v-if="story(log).text">{{ story(log).text }}</p>
      </template>
      <!-- What support needs: the entry exactly as it was written. -->
      <div class="activity-raw">
        <strong>{{ $t('al_technical') }}</strong>
        <dl>
          <dt>{{ $t('al_code') }}</dt><dd>{{ log.action }}</dd>
          <template v-if="log.user_email && log.user_email !== 'system'"><dt>{{ $t('user') }}</dt><dd>{{ log.user_email }}</dd></template>
          <template v-if="log.resource_id"><dt>{{ $t('al_object') }}</dt><dd>{{ log.resource_id }}</dd></template>
          <template v-if="log.detail && log.detail !== story(log).text"><dt>{{ $t('al_raw_detail') }}</dt><dd>{{ log.detail }}</dd></template>
          <template v-if="log.error_message && log.error_message !== story(log).error"><dt>{{ $t('al_raw_error') }}</dt><dd>{{ log.error_message }}</dd></template>
        </dl>
      </div>
    </template>
  </LogHistory>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import LogHistory from '../components/LogHistory.vue'
import LogActor from '../components/activity-logs/LogActor.vue'
import { AREA_GROUPS, areaOf, eventTitle, eventTone, type ActivityLog, type Tone } from '../components/activity-logs/events'
import { tellStory } from '../components/activity-logs/story'
import { useUserStore } from '../stores/users'

const { t, te, locale } = useI18n()
const route = useRoute()
const userStore = useUserStore()

// Names and photos only: without them an entry still shows the email.
watch(() => route.params.tenantId as string, tenantId => {
  if (tenantId) userStore.fetchUsers(tenantId).catch(() => {})
}, { immediate: true })

const filterAction = ref<string | null>('')
const filters = computed((): Record<string, string> => filterAction.value ? { action: filterAction.value } : {})
const actionOptions = computed(() => [
  { title: t('all'), value: '' },
  ...AREA_GROUPS.flatMap(group => [
    { title: t(group.label), value: group.label, type: 'subheader' },
    ...group.areas.map(area => ({ title: t(area.label), value: area.value, props: { prependIcon: area.icon } })),
  ]),
])

// A letter typed in the select picks the first match, and that can be a heading.
function filterBy(value: string | null) {
  if (!AREA_GROUPS.some(group => group.label === value)) filterAction.value = value
}

const person = (id: string) => {
  const user = userStore.users.find(item => item.user_id === id)
  return user?.name || user?.email || ''
}
const story = (log: ActivityLog) => tellStory(log, { t, te, person, locale: locale.value })
const tone = (log: ActivityLog): Tone => story(log).tone ?? eventTone(log)
// A run that failed is also logged as completed.
const title = (log: ActivityLog) => log.action === 'job.run.completed' && tone(log) === 'error' ? t('al_run_error') : eventTitle(log.action, { t, te })
</script>

<style scoped>
/* The words need the room; the time and the arrow keep their own width. */
.log-history :deep(th:nth-child(2)) { width: 27%; }
.log-history :deep(th:nth-child(3)) { width: 22%; }
.activity-label { --tone: var(--v-theme-info); display: flex; align-items: center; gap: 10px; min-width: 0; }
.activity-label.is-success { --tone: var(--v-theme-success); }
.activity-label.is-warning { --tone: var(--v-theme-warning); }
.activity-label.is-error { --tone: var(--v-theme-error); }
.activity-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: rgba(var(--tone), .12);
  color: color-mix(in srgb, rgb(var(--tone)) 70%, rgb(var(--v-theme-on-surface)));
}
.is-quiet .activity-icon { background: rgba(var(--v-theme-on-surface), .06); color: var(--cqa-muted); }
.activity-name { min-width: 0; }
.activity-name b { display: block; font-weight: 600; }
.activity-name small { display: block; color: var(--cqa-muted); font-size: .75rem; }
.activity-preview > * { display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
.activity-preview b { -webkit-line-clamp: 1; font-weight: 550; }
.activity-preview b + span:not(.log-error) { color: var(--cqa-muted); }
.activity-raw { margin-top: 14px; padding: 12px 14px; border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); background: rgb(var(--v-theme-surface)); }
.activity-raw dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 4px 14px; margin: 0; font-size: .8125rem; }
.activity-raw dt { color: var(--cqa-muted); }
.activity-raw dd { margin: 0; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: .75rem; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; }
@container logs (max-width: 800px) {
  .activity-action { grid-area: 1 / 1; }
  .activity-user { grid-area: 1 / 2; max-width: 220px; }
  .activity-preview { grid-area: 2 / 1 / auto / 3; }
}
@container logs (max-width: 500px) {
  .activity-user { grid-area: 2 / 1; max-width: none; }
  .activity-user :deep(small) { display: none; }
  .activity-preview { grid-area: 3 / 1 / auto / -1; }
  .activity-raw dl { grid-template-columns: minmax(0, 1fr); gap: 2px; }
  .activity-raw dd + dt { margin-top: 6px; }
}
</style>
