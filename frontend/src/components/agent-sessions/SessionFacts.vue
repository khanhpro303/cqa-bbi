<template>
  <!-- Context: who asked, from where, for which work; the rest one press away -->
  <div class="sf-facts" data-testid="session-facts">
    <SmoothFold v-for="part in parts" :key="part.key" :open="part.key === 'main' || more" keep>
      <dl class="sf-list">
        <div v-for="fact in part.facts" :key="fact.key" class="sf-fact">
          <dt>{{ fact.label }}</dt>
          <dd :data-testid="`fact-${fact.key}`">
            <template v-if="fact.key === 'works'">
              <v-chip
                v-for="work in session.works"
                :key="work.id"
                size="small"
                variant="tonal"
                :color="workMeta(work, tr).color"
                :prepend-icon="workMeta(work, tr).icon"
                :to="workLink(tenantId, work)"
                :data-testid="`session-work-${work.id}`"
              >
                <span class="sf-work">{{ workMeta(work, tr).label }}<template v-if="work.code"> #{{ work.code }}</template>: {{ work.title }}</span>
              </v-chip>
            </template>
            <template v-else-if="fact.key === 'requester'">
              <IdentityAvatar :name="fact.value" :src="session.requester?.avatar || requesterPhoto" size="26" />
              <span class="sf-value">{{ fact.value }}</span>
              <span v-if="fact.badge" class="cqa-pill is-quiet sf-kind">{{ fact.badge }}</span>
            </template>
            <template v-else-if="fact.key === 'group'">
              <IdentityAvatar v-if="groupPhoto" :name="fact.value" :src="groupPhoto" size="26" />
              <span v-else class="sf-group"><v-icon size="15">mdi-account-group</v-icon></span>
              <span class="sf-value">{{ fact.value }}</span>
            </template>
            <ChannelLabel v-else-if="fact.key === 'channel'" :channel-id="session.channel?.id" :channel-type="session.channel?.type" :name="fact.value" size="22" />
            <template v-else-if="fact.key === 'agent'">
              <AgentTile :name="agentName(session)" :size="24" />
              <a v-if="session.agent.id" href="#" class="sf-link sf-value" @click.prevent="$emit('open-agent', session.agent.id)">{{ fact.value }}</a>
              <span v-else class="sf-value">{{ fact.value }}</span>
            </template>
            <a v-else-if="fact.key === 'target'" :href="session.target?.url" target="_blank" rel="noopener noreferrer" class="sf-link">{{ fact.value }}</a>
            <template v-else>{{ fact.value }}</template>
          </dd>
        </div>
      </dl>
    </SmoothFold>
    <button type="button" class="sf-more" :aria-expanded="more" data-testid="session-facts-more" @click="more = !more">
      {{ $t('as_facts_more') }}<v-icon size="16" class="sf-chevron" :class="{ 'is-open': more }">mdi-chevron-down</v-icon>
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import ChannelLabel from '../channels/ChannelLabel.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import SmoothFold from './SmoothFold.vue'
import type { AgentSession } from './types'
import {
  agentName, formatCost, formatNumber, formatTime, personKind, personName, runtimeLabel, sessionDuration, sourceMeta, totalTokens,
  workLink, workMeta, type Translator,
} from './sessionFormat'

const props = defineProps<{
  tenantId: string
  session: AgentSession
  requesterPhoto?: string
  groupPhoto?: string
  tr: Translator
  locale: string
}>()
defineEmits<{ 'open-agent': [id: string] }>()

interface Fact { key: string, label: string, value: string, badge?: string }

const more = ref(false)
const parts = computed(() => {
  const s = props.session
  const t = props.tr.t
  const tokens = totalTokens(s)
  const main: Fact[] = [
    { key: 'requester', label: t('as_ctx_requester'), value: personName(s.requester), badge: personKind(s.requester, props.tr) },
    { key: 'group', label: t('as_ctx_group'), value: s.group?.name || s.group?.id || '' },
    { key: 'channel', label: t('as_ctx_channel'), value: s.channel?.name || s.channel?.id || '' },
    { key: 'customer', label: t('as_ctx_customer'), value: s.customer_code || '' },
    { key: 'works', label: t('as_ctx_works'), value: s.works?.length ? String(s.works.length) : '' },
  ]
  const rest: Fact[] = [
    { key: 'agent', label: t('as_ctx_agent'), value: [agentName(s), runtimeLabel(s.runtime)].filter(Boolean).join(', ') },
    { key: 'source', label: t('as_ctx_source'), value: sourceMeta(s.source, props.tr).label },
    { key: 'time', label: t('as_ctx_time'), value: [formatTime(s.started_at, props.locale), sessionDuration(s)].filter(Boolean).join(', ') },
    { key: 'setup', label: t('as_ctx_setup'), value: s.agent.setup?.slice(0, 8) || '' },
    { key: 'usage', label: t('as_ctx_usage'), value: tokens ? formatNumber(tokens, props.locale) : '' },
    { key: 'cost', label: t('as_ctx_cost'), value: formatCost(s.usage?.cost_usd) },
    { key: 'target', label: t('as_ctx_target'), value: s.target?.url || '' },
  ]
  return [{ key: 'main', facts: main }, { key: 'rest', facts: rest }]
    .map(part => ({ ...part, facts: part.facts.filter(fact => fact.value) }))
    .filter(part => part.facts.length)
})
</script>

<style scoped>
.sf-facts { margin-block-end: 18px; padding-block-end: 8px; border-block-end: 1px solid var(--cqa-line); }
.sf-list { display: flex; flex-wrap: wrap; gap: 12px 36px; margin: 0; padding-block-end: 10px; font-size: 0.8438rem; }
.sf-fact { min-inline-size: 0; max-inline-size: 100%; }
.sf-fact dt { margin-block-end: 3px; color: var(--cqa-muted); font-size: 0.75rem; }
.sf-fact dd { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; min-inline-size: 0; min-block-size: 26px; margin: 0; overflow-wrap: anywhere; }
.sf-value { min-inline-size: 0; font-weight: 500; }
.sf-kind { min-block-size: 20px; padding: 0 8px; font-size: 0.7188rem; }
.sf-group {
  display: grid;
  flex: none;
  place-items: center;
  inline-size: 26px;
  block-size: 26px;
  border-radius: 50%;
  background: color-mix(in srgb, rgb(var(--v-theme-primary)) 13%, rgb(var(--v-theme-surface)));
  color: color-mix(in srgb, rgb(var(--v-theme-primary)) 72%, rgb(var(--v-theme-on-surface)));
}
.sf-work { max-inline-size: 320px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sf-link { color: rgb(var(--v-theme-primary)); text-decoration: none; }
.sf-link:hover { text-decoration: underline; }
.sf-more {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-block-size: 28px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--cqa-muted);
  font: inherit;
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
}
.sf-more:hover { color: rgb(var(--v-theme-on-surface)); }
.sf-more:focus-visible { border-radius: 6px; outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.sf-chevron { transition: rotate 0.2s ease; }
.sf-chevron.is-open { rotate: 180deg; }
@media (pointer: coarse) { .sf-more { min-block-size: 44px; } }
@media (prefers-reduced-motion: reduce) { .sf-chevron { transition: none; } }
</style>
