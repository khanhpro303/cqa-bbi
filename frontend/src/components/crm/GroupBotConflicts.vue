<script setup lang="ts" generic="Group extends { id: string; name: string; channel_id: string; channel?: { name?: string } }">
// Zalo groups that were linked twice, once for each bot in them. Shown above
// the group list until one CRM group per Zalo group is left.
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import ChannelLabel from '../channels/ChannelLabel.vue'
import type { GroupBots } from './groupBots'

const props = defineProps<{
  groups: Group[]
  bots: Record<string, GroupBots>
  codesOf: (group: Group) => string[]
  canArchive: boolean
  busy: string | null
}>()
const emit = defineEmits<{ keep: [group: Group, others: Group[]] }>()
const { t } = useI18n()

const conflicts = computed(() => {
  const listed = new Set<string>()
  return props.groups.flatMap(group => {
    const twins = props.bots[group.id]?.duplicates.map(twin => twin.id) || []
    if (!twins.length || listed.has(group.id)) return []
    const same = props.groups.filter(other => other === group || twins.includes(other.id))
    for (const { id } of same) listed.add(id)
    return same.length > 1 ? [same] : []
  })
})
</script>

<template>
  <v-alert v-if="conflicts.length" type="warning" variant="tonal" class="conflicts" data-testid="crm-bot-conflicts">
    <h2>{{ t('crm_bot_conflict_title', { count: conflicts.length }) }}</h2>
    <p class="mb-2">{{ t('crm_bot_conflict_hint') }}</p>
    <ul v-for="same in conflicts" :key="same[0]!.id">
      <li v-for="group in same" :key="group.id">
        <span class="who">
          <ChannelLabel :channel-id="group.channel_id" channel-type="personal_zalo_import" :name="group.channel?.name" size="20" />
          <span class="crm">{{ [group.name, ...codesOf(group)].join(' · ') }}</span>
        </span>
        <v-btn v-if="canArchive" size="small" variant="outlined" class="text-none" :disabled="same.some(({ id }) => id === busy)"
          :aria-label="t('crm_bot_conflict_keep_label', { name: group.name, bot: group.channel?.name || '' })"
          @click="emit('keep', group, same.filter(other => other !== group))">
          {{ t('crm_bot_conflict_keep') }}
        </v-btn>
      </li>
    </ul>
  </v-alert>
</template>

<style scoped>
.conflicts { margin: 0 22px 16px; border-radius: var(--cqa-radius-inner); }
.conflicts :is(h2, p, ul) { color: rgb(var(--v-theme-on-surface)); }
h2 { margin-bottom: 4px; font-size: 1rem; font-weight: 650; line-height: 1.4; }
ul { list-style: none; padding: 0; }
ul + ul { margin-top: 8px; padding-top: 8px; border-top: 1px solid var(--cqa-line); }
li { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 4px 0; }
.who { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 10px; min-width: 0; font-weight: 600; }
.crm { font-weight: 400; overflow-wrap: anywhere; }
@media (max-width: 640px) { .conflicts { margin-inline: 12px; } }
</style>
