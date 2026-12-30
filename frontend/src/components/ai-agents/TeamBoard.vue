<template>
  <!-- The coordinator teams: what each says, who it lets answer and on which channels -->
  <div class="team-board">
    <div class="board-head">
      <p>{{ $t('ag_teams_intro') }}</p>
      <v-btn v-if="canCreate" color="primary" variant="flat" prepend-icon="mdi-plus" class="text-none" :disabled="!hasAgents" data-testid="team-create" @click="emit('create')">{{ $t('ag_create_team') }}</v-btn>
    </div>
    <v-alert v-if="agentsOff && teams.length" type="info" variant="tonal" density="compact" class="mb-4" data-testid="teams-off-note">{{ $t('ag_teams_off_note') }}</v-alert>

    <div v-if="loading && !loaded" class="teams" aria-hidden="true" data-testid="teams-loading">
      <div v-for="n in 2" :key="n" class="team cqa-floating is-loading"><v-skeleton-loader type="list-item-avatar-two-line, paragraph, list-item-two-line, chip@3" color="transparent" /></div>
    </div>
    <div v-else-if="loaded && !teams.length" class="cqa-floating board-empty">
      <div class="cqa-empty"><v-icon size="32" aria-hidden="true">mdi-account-group-outline</v-icon>{{ $t('ag_teams_empty') }}</div>
    </div>

    <TransitionGroup v-else tag="ul" name="team" class="teams" appear>
      <li v-for="({ team, members, isSales, warnSilent }, i) in cards" :key="team.id" class="team cqa-floating cqa-glow" :class="{ 'is-off': !team.is_active, 'is-sales': isSales }"
        :style="{ '--i': Math.min(i, 6) }" :data-testid="`team-card-${team.id}`" @pointermove="glow">
        <header class="team-head">
          <span class="mark" aria-hidden="true"><v-icon size="22">{{ isSales ? 'mdi-handshake-outline' : 'mdi-account-group-outline' }}</v-icon></span>
          <div class="title">
            <h3><button type="button" class="open" :aria-label="$t('ag_team_open', { name: team.name })" @click="emit('open', team)">{{ team.name }}</button></h3>
            <span v-if="team.is_default || isSales || !team.is_active" class="badges">
              <span v-if="team.is_default" class="cqa-pill is-default">{{ $t('ag_team_default_badge') }}</span>
              <span v-if="isSales" class="cqa-pill is-selling" :data-testid="`team-sales-${team.id}`">{{ $t('ag_team_sales_badge') }}</span>
              <span v-if="!team.is_active" class="cqa-pill is-quiet">{{ $t('ag_inactive') }}</span>
            </span>
          </div>
          <div class="acts">
            <v-btn v-if="canTest(team)" size="small" variant="tonal" color="primary" prepend-icon="mdi-play-circle-outline" class="text-none"
              :data-testid="`${isSales ? 'team-sales-test' : 'team-test'}-${team.id}`" @click="emit('test', team)">{{ $t('ag_test_open') }}</v-btn>
            <v-btn size="small" variant="outlined" class="text-none" :prepend-icon="canEdit(team) ? 'mdi-pencil-outline' : 'mdi-eye-outline'" :data-testid="`team-open-${team.id}`" @click="emit('open', team)">{{ canEdit(team) ? $t('edit') : $t('ag_view') }}</v-btn>
          </div>
        </header>

        <p class="voice"><v-icon size="16" aria-hidden="true">mdi-format-quote-open</v-icon><span>{{ team.persona_prompt || $t('ag_team_no_persona') }}</span></p>

        <div class="zone">
          <p v-if="isSales" class="zone-note"><v-icon size="18" aria-hidden="true">mdi-flag-checkered</v-icon>{{ $t('ag_team_sales_note') }}</p>
          <template v-else>
            <h4>{{ $t('ag_team_who_answers') }}</h4>
            <TeamRoutes :members="members" :default-agent-id="team.default_agent_id" :off="!team.is_active" />
          </template>
        </div>
        <p v-if="warnSilent" class="warn" role="note" :data-testid="`team-silent-alert-${team.id}`">
          <v-icon size="18" aria-hidden="true">mdi-alert-outline</v-icon>{{ $t('ag_team_silent_on_channels', { audiences: team.silent.map(a => $t(`ag_audience_${a}`).toLowerCase()).join(', '), n: team.channels.length }) }}
        </p>
        <p v-if="!isSales && !team.is_active && team.channels.length" class="warn is-calm" role="note" :data-testid="`team-off-note-${team.id}`">
          <v-icon size="18" aria-hidden="true">mdi-power-sleep</v-icon>{{ $t('ag_channel_team_inactive') }}
        </p>

        <div class="part">
          <h4>{{ $t('ag_team_members') }}</h4>
          <ol v-if="members.length" class="people">
            <li v-for="(m, at) in members" :key="m.agent.id" class="person" :class="{ 'is-off': !m.enabled || !m.agent.is_active }">
              <span class="place">{{ at + 1 }}</span>
              <AgentTile :name="m.agent.name" :size="24" :status="m.enabled && m.agent.is_active ? '' : 'off'" />
              <span class="name">{{ m.agent.name }}</span>
              <v-icon v-if="team.default_agent_id === m.agent.id" size="15" color="primary" role="img" :aria-label="$t('ag_team_default_agent')">mdi-star</v-icon>
              <small v-if="!m.agent.is_active">{{ $t('ag_agent_off') }}</small>
              <small v-else-if="!m.enabled">{{ $t('ag_team_member_off') }}</small>
              <small v-else-if="!isSales">{{ $t(`ag_audience_${m.agent.audience}`) }}</small>
            </li>
          </ol>
          <p v-else class="none is-warning">{{ $t('ag_team_no_members') }}</p>
        </div>

        <footer v-if="!isSales" class="team-foot">
          <div class="channels">
            <template v-if="team.channels.length">
              <span v-for="channel in team.channels.slice(0, SHOWN)" :key="channel.id" class="channel">
                <ChannelAvatar :channel-type="channel.channel_type" :channel-id="channel.id" :avatar-url="channelAvatarUrl(channel)" size="20" variant="bare" aria-hidden="true" />
                <span>{{ channel.name }}</span>
              </span>
              <span v-if="team.channels.length > SHOWN" class="channel is-more">{{ $t('ag_team_more_channels', { n: team.channels.length - SHOWN }) }}</span>
            </template>
            <span v-else class="none"><v-icon size="16" aria-hidden="true">mdi-connection</v-icon>{{ $t('ag_team_no_channels') }}</span>
          </div>
          <v-btn
            v-if="canCreate && !team.is_default && team.is_active"
            size="small"
            variant="text"
            color="primary"
            prepend-icon="mdi-star-outline"
            class="text-none"
            :loading="settingDefault === team.id"
            :disabled="!!settingDefault && settingDefault !== team.id"
            :data-testid="`team-make-default-${team.id}`"
            @click="emit('makeDefault', team)"
          >{{ $t('ag_team_make_default') }}</v-btn>
        </footer>
      </li>
    </TransitionGroup>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import TeamRoutes from './TeamRoutes.vue'
import { glow } from '../../utils/glow'
import type { MemberPick } from './agentRules'
import type { Agent, Team, TeamChannel } from './types'

const props = defineProps<{
  teams: Team[]
  loading: boolean
  /** The list came: only then is an empty one really empty. */
  loaded: boolean
  /** Agents AI is switched off for the workspace: no team answers. */
  agentsOff: boolean
  hasAgents: boolean
  /** May create ordinary teams and choose the default one. */
  canCreate: boolean
  canEdit: (team: Team) => boolean
  canTest: (team: Team) => boolean
  membersOf: (team: Team) => MemberPick<Agent>[]
  channelAvatarUrl: (channel: TeamChannel) => string
  /** The team being made the default. */
  settingDefault: string
}>()
const emit = defineEmits<{ create: [], open: [team: Team], test: [team: Team], makeDefault: [team: Team] }>()

/** Channels named on a card; the editor lists them all. */
const SHOWN = 6

const cards = computed(() => props.teams.map(team => {
  const isSales = team.kind === 'sales'
  return {
    team,
    isSales,
    members: props.membersOf(team),
    // The channels of a team that is off answer through the default team.
    warnSilent: team.is_active && !isSales && team.silent.length > 0 && team.channels.length > 0,
  }
}))
</script>

<style scoped>
.team-board { container: team-board / inline-size; font-family: var(--cqa-font); letter-spacing: normal; }
.board-head { display: flex; align-items: center; flex-wrap: wrap; gap: 10px 20px; margin-bottom: 16px; }
.board-head p { flex: 1 1 280px; margin: 0; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; }
.teams { display: grid; gap: 16px; margin: 0 0 24px; padding: 0; list-style: none; }
.team, .board-empty { margin: 0; background: rgb(var(--v-theme-surface)); }
.team {
  --mark: var(--v-theme-primary);
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
  padding: 18px 20px 0;
  transition: border-color 0.2s ease, box-shadow 0.25s ease;
}
.team.is-loading { min-height: 320px; padding: 8px 6px; }
.team.is-sales { --mark: 216, 67, 21; --glow-tone: 216, 67, 21; }
.team.is-off { --mark: var(--v-theme-on-surface); --glow-tone: var(--v-theme-on-surface); }

.team-head { display: flex; align-items: flex-start; flex-wrap: wrap; gap: 12px; }
.mark { display: grid; flex: none; place-items: center; width: 42px; height: 42px; border-radius: 13px; background: rgba(var(--mark), 0.1); color: rgb(var(--mark)); }
.is-off .mark { opacity: 0.6; }
.title { flex: 1 1 170px; min-width: 0; align-self: center; }
.title h3 { margin: 0; font-size: 1.0625rem; font-weight: 650; line-height: 1.35; letter-spacing: normal; }
.open { appearance: none; padding: 0; border: 0; background: none; color: inherit; font: inherit; text-align: start; overflow-wrap: anywhere; cursor: pointer; transition: color 0.15s ease; }
/* The name opens the team, and covers its card, so any spot does. */
.open::after { content: ''; position: absolute; inset: 0; z-index: 1; border-radius: inherit; }
.open:focus-visible { outline: none; }
.open:focus-visible::after { border-radius: calc(var(--cqa-radius) - 1px); outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -3px; }
.badges { display: flex; flex-wrap: wrap; gap: 4px 6px; margin-top: 4px; }
.badges .cqa-pill { min-height: 20px; padding: 1px 8px; font-size: 0.6875rem; }
.cqa-pill.is-default { --tone: var(--v-theme-primary); }
.cqa-pill.is-selling { --tone: 216, 67, 21; }
.acts { position: relative; z-index: 2; display: flex; flex: none; gap: 8px; }
.team-foot > .v-btn { position: relative; z-index: 2; flex: none; margin-inline-end: -8px; }

.voice { display: flex; gap: 6px; margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.voice > .v-icon { flex: none; margin-top: 2px; opacity: 0.6; }
.voice > span { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow-wrap: anywhere; white-space: pre-line; }

.team h4 { margin: 0 0 8px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 650; line-height: 1.4; letter-spacing: normal; }
.zone { padding: 12px 14px 14px; border-radius: var(--cqa-radius-inner); background: rgba(var(--v-theme-on-surface), 0.035); }
.zone-note { display: flex; gap: 10px; margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.zone-note > .v-icon { flex: none; color: rgb(var(--mark)); }
.warn { display: flex; align-items: flex-start; gap: 8px; margin: -4px 0 0; padding: 8px 12px; border-radius: 10px; background: rgba(var(--v-theme-warning), 0.11); font-size: 0.8125rem; line-height: 1.45; }
.warn > .v-icon { flex: none; color: rgb(var(--v-theme-warning)); }
.warn.is-calm { background: rgba(var(--v-theme-on-surface), 0.06); }
.warn.is-calm > .v-icon { color: var(--cqa-muted); }

.people { display: flex; flex-wrap: wrap; gap: 6px; margin: 0; padding: 0; list-style: none; }
.person { display: inline-flex; align-items: center; gap: 7px; min-width: 0; max-width: 100%; min-height: 34px; padding: 4px 12px 4px 10px; border: 1px solid var(--cqa-line); border-radius: 17px; font-size: 0.8125rem; line-height: 1.35; }
.person .v-icon { flex: none; }
.person .place { color: var(--cqa-muted); font-size: 0.75rem; font-weight: 600; font-variant-numeric: tabular-nums; }
.person .name { min-width: 0; font-weight: 550; overflow-wrap: anywhere; }
.person small { flex: none; color: var(--cqa-muted); font-size: 0.75rem; }
.person.is-off { border-style: dashed; }
.person.is-off .name { color: var(--cqa-muted); font-weight: 500; }

/* The last line stands at the bottom, so two cards side by side end alike. */
.team-foot { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px 12px; min-height: 52px; margin: auto -20px 0; padding: 10px 20px; border-top: 1px solid var(--cqa-line); }
.team.is-sales { padding-bottom: 18px; }
.channels { display: flex; flex: 1 1 200px; flex-wrap: wrap; gap: 6px 14px; min-width: 0; }
.channel { display: inline-flex; align-items: center; gap: 6px; min-width: 0; max-width: 100%; font-size: 0.8125rem; line-height: 1.35; }
.channel > span { min-width: 0; overflow-wrap: anywhere; }
.channel.is-more { color: var(--cqa-muted); }
.none { display: inline-flex; align-items: center; gap: 6px; margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; }
.none.is-warning { color: color-mix(in srgb, rgb(var(--v-theme-warning)) 62%, rgb(var(--v-theme-on-surface))); }

@media (hover: hover) {
  .team:hover { border-color: rgba(var(--mark), 0.32) !important; }
  .team:hover .open { color: rgb(var(--v-theme-primary)); }
  /* The first animation stays named, so leaving the card does not play it anew. */
  .team:not(.is-off):hover :deep(.line::before) { animation: cqa-lane 0.9s ease-out, cqa-lane-again 1.1s ease-out; }
}

.team-enter-active { transition: opacity 0.32s ease, transform 0.42s cubic-bezier(0.2, 0.8, 0.2, 1); transition-delay: calc(var(--i) * 45ms); }
.team-leave-active { transition: opacity 0.18s ease; }
.team-enter-from { opacity: 0; transform: translateY(14px); }
.team-leave-to { opacity: 0; }

@container team-board (min-width: 860px) { .teams { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@container team-board (max-width: 480px) {
  .team { padding: 16px 16px 0; }
  .team-head > .acts { flex-basis: 100%; }
  .team-head > .acts > .v-btn { flex: 1; height: 36px; }
  .team-foot { margin-inline: -16px; padding-inline: 16px; }
  .board-head > .v-btn { flex: 1 1 100%; }
}
@media (prefers-reduced-motion: reduce) {
  .team, .open, .team-enter-active, .team-leave-active { transition: none; }
  .team:hover :deep(.line::before) { animation: none !important; }
}
</style>
