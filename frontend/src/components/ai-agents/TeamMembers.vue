<template>
  <!-- The agents of a team in order: drag with a mouse, or the arrows anywhere -->
  <div class="cqa-panel team-members" :class="{ 'is-dragging': dragging }">
    <div v-if="!members.length" class="cqa-empty">
      <v-icon size="28" aria-hidden="true">mdi-robot-outline</v-icon>{{ $t('ag_team_no_members') }}
    </div>
    <TransitionGroup ref="list" tag="ol" name="member">
      <li
        v-for="(m, idx) in rows"
        :key="m.id"
        class="member"
        :class="{ 'is-off': m.off, 'is-held': dragging === m.id }"
        :data-testid="`member-${m.agent?.key || m.id}`"
      >
        <span v-if="!readonly" class="grip" :title="$t('ag_team_drag')" aria-hidden="true" @pointerdown="grab($event, m.id)"><v-icon size="18">mdi-drag-vertical</v-icon></span>
        <span class="place">{{ idx + 1 }}</span>
        <AgentTile :name="m.agent?.name" :size="36" :status="m.off ? 'off' : ''" />
        <div class="about">
          <strong>{{ m.agent?.name || $t('ag_team_member_missing') }}</strong>
          <span class="facts">
            <code>{{ m.agent?.key || m.id }}</code>
            <span v-if="m.agent && !sales">{{ $t(`ag_audience_${m.agent.audience}`) }}</span>
            <span v-if="!m.enabled || (m.agent && !m.agent.is_active)" class="cqa-pill is-quiet">{{ $t(m.agent && !m.agent.is_active ? 'ag_agent_off' : 'ag_team_member_off') }}</span>
            <span v-if="defaultAgentId === m.id" class="cqa-pill is-default"><v-icon size="12" aria-hidden="true">mdi-star</v-icon>{{ $t('ag_team_default_agent') }}</span>
          </span>
        </div>
        <div v-if="!readonly" class="acts">
          <v-btn
            :icon="defaultAgentId === m.id ? 'mdi-star' : 'mdi-star-outline'"
            size="small"
            variant="text"
            class="star"
            :class="{ 'is-default': defaultAgentId === m.id }"
            :color="defaultAgentId === m.id ? 'primary' : undefined"
            :aria-label="$t('ag_team_set_default')"
            :aria-pressed="defaultAgentId === m.id"
            :title="$t('ag_team_set_default')"
            @click="emit('default', defaultAgentId === m.id ? '' : m.id)"
          />
          <v-btn icon="mdi-arrow-up" size="small" variant="text" data-way="up" :disabled="idx === 0" :aria-label="$t('ag_move_up')" :title="$t('ag_move_up')" @click="step(idx, -1)" />
          <v-btn icon="mdi-arrow-down" size="small" variant="text" data-way="down" :disabled="idx === members.length - 1" :aria-label="$t('ag_move_down')" :title="$t('ag_move_down')" @click="step(idx, 1)" />
          <v-btn icon="mdi-close" size="small" variant="text" :aria-label="$t('ag_team_remove_member')" :title="$t('ag_team_remove_member')" @click="emit('remove', idx)" />
        </div>
        <v-switch
          :model-value="m.enabled"
          :disabled="readonly"
          density="compact"
          hide-details
          color="primary"
          class="switch"
          :aria-label="$t('ag_team_member_enabled')"
          @update:model-value="v => emit('toggle', idx, !!v)"
        />
      </li>
    </TransitionGroup>
    <p class="sr-only" aria-live="polite">{{ said }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import AgentTile from '../agent-tasks/AgentTile.vue'
import type { Agent, MemberInput } from './types'

const props = defineProps<{
  members: MemberInput[]
  /** Undefined for a member whose agent was deleted: saving fails until it is removed. */
  agentOf: (id: string) => Agent | undefined
  defaultAgentId: string
  readonly?: boolean
  /** Sales agents all serve customers, so there is no audience to tell. */
  sales?: boolean
}>()
const emit = defineEmits<{ move: [from: number, to: number], remove: [index: number], toggle: [index: number, on: boolean], default: [id: string] }>()
const { t } = useI18n()

const rows = computed(() => props.members.map(m => {
  const agent = props.agentOf(m.agent_id)
  return { id: m.agent_id, enabled: m.enabled, agent, off: !m.enabled || !agent?.is_active }
}))

const list = useTemplateRef<{ $el: HTMLElement }>('list')
const said = ref('')
/** The rows as they stand, without one that is still fading out. */
const standing = () => [...(list.value?.$el?.children ?? [])].filter(row => !row.classList.contains('member-leave-active'))

/** One place up or down, keeping the focus on the row that moved. */
async function step(idx: number, by: 1 | -1) {
  const to = idx + by
  const { agent, id } = rows.value[idx]!
  emit('move', idx, to)
  said.value = t('ag_team_moved', { name: agent?.name || id, n: to + 1, total: props.members.length })
  await nextTick()
  const row = standing()[to]
  const arrow = (way: string) => row?.querySelector<HTMLButtonElement>(`[data-way="${way}"]:not([disabled])`)
  const same = by < 0 ? 'up' : 'down'
  ;(arrow(same) || arrow(same === 'up' ? 'down' : 'up'))?.focus()
}

// Dragging with a mouse: the row changes places as the pointer passes the middle of
// the next one. The window listens, because Vue may move the held row in the page.
const dragging = ref('')
function grab(event: PointerEvent, id: string) {
  if (event.button !== 0 || event.pointerType === 'touch') return
  event.preventDefault()
  dragging.value = id
  window.addEventListener('pointermove', drag)
  window.addEventListener('pointerup', drop)
  window.addEventListener('pointercancel', drop)
}
function drag(event: PointerEvent) {
  // The button was let go outside the window.
  if (!event.buttons) return drop()
  const root = list.value?.$el
  if (!root) return
  const from = props.members.findIndex(m => m.agent_id === dragging.value)
  if (from < 0) return drop()
  // Offsets, not boxes: a row that still glides counts where it will stand.
  const y = event.clientY - root.getBoundingClientRect().top
  const middle = (row: Element) => (row as HTMLElement).offsetTop + (row as HTMLElement).offsetHeight / 2
  const all = standing(), next = all[from + 1], before = all[from - 1]
  if (next && y > middle(next)) emit('move', from, from + 1)
  else if (before && y < middle(before)) emit('move', from, from - 1)
}
function drop() {
  dragging.value = ''
  window.removeEventListener('pointermove', drag)
  window.removeEventListener('pointerup', drop)
  window.removeEventListener('pointercancel', drop)
}
onBeforeUnmount(drop)
</script>

<style scoped>
.team-members { position: relative; letter-spacing: normal; container: team-members / inline-size; }
.team-members ol { position: relative; margin: 0; padding: 0; list-style: none; }
.member {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px 10px 8px;
  background: rgb(var(--v-theme-surface));
  transition: background-color 0.2s ease, box-shadow 0.2s ease;
}
.member + .member { border-top: 1px solid var(--cqa-line); }
.member:hover { background: var(--cqa-tint); }
.is-dragging { user-select: none; cursor: grabbing; }
.member.is-held { position: relative; z-index: 1; background: color-mix(in srgb, rgb(var(--v-theme-primary)) 6%, rgb(var(--v-theme-surface))); box-shadow: 0 8px 24px -10px rgba(15, 23, 42, 0.45); }
.grip { display: none; flex: none; color: var(--cqa-muted); opacity: 0.55; cursor: grab; transition: opacity 0.15s ease; }
.member:hover .grip { opacity: 1; }
.is-dragging .grip { cursor: inherit; }
@media (hover: hover) and (pointer: fine) { .grip { display: grid; } }
.place { flex: none; width: 18px; color: var(--cqa-muted); font-size: 0.8125rem; font-weight: 600; font-variant-numeric: tabular-nums; text-align: center; }
.about { flex: 1; min-width: 0; }
.about strong { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.4; overflow-wrap: anywhere; }
.member.is-off .about strong { color: var(--cqa-muted); }
.facts { display: flex; flex-wrap: wrap; align-items: center; gap: 3px 8px; margin-top: 2px; color: var(--cqa-muted); font-size: 0.75rem; line-height: 1.5; }
.facts code { overflow-wrap: anywhere; }
.facts .cqa-pill { min-height: 20px; padding: 1px 8px; font-size: 0.6875rem; }
.cqa-pill.is-default { --tone: var(--v-theme-primary); gap: 4px; }
.acts { display: flex; flex: none; }
.star.is-default :deep(.v-icon) { animation: star-pop 0.32s cubic-bezier(0.3, 1.6, 0.5, 1); }
@keyframes star-pop { from { scale: 0.5; rotate: -40deg; } }
.switch { flex: none; }
.sr-only { position: absolute; width: 1px; height: 1px; margin: 0; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }

.member-move { transition: transform 0.28s cubic-bezier(0.2, 0.8, 0.2, 1); }
.member-enter-active { transition: opacity 0.24s ease, translate 0.24s ease; }
.member-leave-active { position: absolute; inset-inline: 0; transition: opacity 0.16s ease; }
.member-enter-from { opacity: 0; translate: 0 -10px; }
.member-leave-to { opacity: 0; }

/* Too narrow for one line: what can be done goes under the name. */
@container team-members (max-width: 560px) {
  .member { display: grid; grid-template-columns: auto auto minmax(0, 1fr) auto; column-gap: 10px; padding: 10px 12px; }
  .grip { display: none; }
  .acts { grid-row: 2; grid-column: 3 / -1; margin-inline-start: -8px; }
}
@media (prefers-reduced-motion: reduce) {
  .member, .grip, .member-move, .member-enter-active, .member-leave-active { transition: none; }
  .star.is-default :deep(.v-icon) { animation: none; }
}
</style>
