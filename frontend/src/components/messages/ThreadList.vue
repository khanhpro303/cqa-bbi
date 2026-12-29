<!--
  The threads beside a conversation: what the person gave to agents here, what waits for
  them first. Of the threads of colleagues only that they are there and how far they are,
  so nobody asks an agent for the same thing twice.
-->
<template>
  <div class="threads">
    <div v-if="!loaded" class="threads-ghosts" role="status"><span v-for="n in 3" :key="n" aria-hidden="true" /><span class="d-sr-only">{{ t('loading') }}</span></div>

    <div v-else-if="!threads.length" class="threads-empty">
      <div class="threads-empty__scene" aria-hidden="true">
        <i class="is-customer" /><i class="is-chip"><v-icon size="13">mdi-source-branch</v-icon></i>
        <svg viewBox="0 0 220 132"><path d="M112 50H168Q182 50 182 64V74Q182 88 168 88H150" pathLength="1" /></svg>
        <i class="is-agent"><b /><b /></i>
      </div>
      <h3>{{ t('msg_threads_empty') }}</h3>
      <p>{{ t('msg_threads_empty_text') }}</p>
      <v-btn color="primary" variant="flat" prepend-icon="mdi-source-branch-plus" class="text-none" data-testid="thread-new" @click="emit('begin')">{{ t('msg_thread_new') }}</v-btn>
    </div>

    <template v-else>
      <v-btn color="primary" variant="tonal" block prepend-icon="mdi-source-branch-plus" class="text-none threads-new" data-testid="thread-new" @click="emit('begin')">{{ t('msg_thread_new') }}</v-btn>
      <TransitionGroup name="card" tag="ul" class="threads-list">
        <li v-for="thread in sorted" :key="thread.id">
          <component :is="thread.mine ? 'button' : 'div'" :type="thread.mine ? 'button' : undefined" class="thread-card" :class="[`is-${thread.state}`, { 'cqa-glow': thread.mine, 'is-news': thread.news }]" :data-testid="thread.mine ? 'thread-card' : 'thread-card-other'" @pointermove="thread.mine && glow($event)" @click="thread.mine && emit('open', thread.id)">
            <AgentTile v-if="thread.mine" :name="thread.agent_names[0] ?? ''" :status="tileStatus(thread.state)" :size="36" />
            <IdentityAvatar v-else :name="thread.owner?.name" :size="36" />
            <span class="thread-card__body">
              <span class="thread-card__top">
                <strong>{{ thread.mine ? thread.title || t('msg_work_one') : t('msg_work_of', { name: thread.owner?.name || '' }) }}</strong>
                <i v-if="thread.news" class="thread-card__news"><span class="d-sr-only">{{ t('msg_work_news') }}</span></i>
                <time :datetime="thread.updated_at" :title="exactTime(thread.updated_at, locale)">{{ shortTimeAgo(thread.updated_at, locale) }}</time>
              </span>
              <span v-if="thread.last_text" class="thread-card__text">{{ plainAnswer(thread.last_text) }}</span>
              <span class="thread-card__foot">
                <span class="cqa-pill" :class="WORK_TONE[thread.state]">{{ t(`msg_work_${thread.state}`) }}</span>
                <span v-if="thread.agent_names.length" class="thread-card__agents">{{ thread.agent_names.join(', ') }}</span>
                <span v-if="thread.sent_at" class="thread-card__sent" :title="exactTime(thread.sent_at, locale)"><v-icon size="13" aria-hidden="true">mdi-check-all</v-icon>{{ t('msg_thread_sent') }}</span>
              </span>
            </span>
          </component>
        </li>
      </TransitionGroup>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WorkThread } from '../../stores/conversations'
import { glow } from '../../utils/glow'
import AgentTile from '../agent-tasks/AgentTile.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import { exactTime, shortTimeAgo } from './messageTime'
import { plainAnswer } from './sendWords'
import { atWork, tileStatus, WORK_TONE } from './workState'

const props = defineProps<{ threads: readonly WorkThread[]; loaded: boolean }>()
const emit = defineEmits<{ open: [id: string]; begin: [] }>()
const { t, locale } = useI18n()

const rank = (thread: WorkThread) => (!thread.mine ? 3 : thread.state === 'waiting' ? 0 : atWork(thread.state) ? 1 : 2)
const sorted = computed(() => [...props.threads].sort((a, b) => rank(a) - rank(b) || b.updated_at.localeCompare(a.updated_at)))
</script>

<style scoped>
.threads { display: grid; align-content: start; gap: 12px; }
.threads-list { position: relative; display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
.thread-card { display: flex; gap: 12px; inline-size: 100%; padding: 12px; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); color: inherit; font: inherit; text-align: start; transition: border-color 0.2s ease, transform 0.25s cubic-bezier(0.2, 0.8, 0.2, 1), box-shadow 0.25s ease; }
button.thread-card { cursor: pointer; }
@media (hover: hover) { button.thread-card:hover { border-color: rgba(var(--v-theme-primary), 0.4); transform: translateY(-1px); box-shadow: 0 10px 24px -18px rgba(15, 23, 42, 0.55); } }
.thread-card:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.thread-card.is-waiting { border-color: rgba(var(--v-theme-warning), 0.55); }
div.thread-card { border-style: dashed; background: none; }
.thread-card__body { display: grid; flex: 1; gap: 4px; min-inline-size: 0; }
.thread-card__top { display: flex; align-items: baseline; gap: 8px; }
.thread-card__top strong { flex: 1; min-inline-size: 0; overflow: hidden; font-size: 0.9063rem; font-weight: 600; line-height: 1.4; text-overflow: ellipsis; white-space: nowrap; }
.is-news .thread-card__top strong { font-weight: 700; }
.thread-card__news { flex: none; align-self: center; inline-size: 8px; block-size: 8px; border-radius: 50%; background: rgb(var(--v-theme-primary)); }
time { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.thread-card__text { display: -webkit-box; overflow: hidden; color: var(--cqa-muted); font-size: 0.8438rem; line-height: 1.45; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow-wrap: anywhere; }
.thread-card__foot { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; margin-block-start: 2px; color: var(--cqa-muted); font-size: 0.75rem; }
.thread-card__foot .cqa-pill { min-height: 20px; padding: 1px 8px; font-size: 0.6875rem; }
.thread-card__agents { min-inline-size: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.thread-card__sent { display: inline-flex; align-items: center; gap: 4px; margin-inline-start: auto; color: color-mix(in srgb, rgb(var(--v-theme-success)) 62%, rgb(var(--v-theme-on-surface))); }

/* A message, its thread, the agent at the other end: what this place is for, drawn small. */
.threads-empty { display: grid; justify-items: center; gap: 8px; padding: 28px 12px 20px; text-align: center; }
.threads-empty h3 { margin: 10px 0 0; font-size: 1rem; font-weight: 650; line-height: 1.4; }
.threads-empty p { max-inline-size: 34ch; margin: 0 0 12px; color: var(--cqa-muted); font-size: 0.875rem; line-height: 1.5; text-wrap: pretty; }
.threads-empty__scene { position: relative; inline-size: 220px; block-size: 132px; }
.threads-empty__scene i { position: absolute; }
.threads-empty__scene .is-customer { inset: 0 auto auto 0; inline-size: 118px; block-size: 34px; border-radius: 4px 14px 14px; background: rgba(var(--v-theme-info), 0.16); }
.threads-empty__scene .is-chip { inset: 40px auto auto 82px; display: grid; place-items: center; inline-size: 30px; block-size: 20px; border: 1px solid rgb(var(--v-theme-primary)); border-radius: 10px; background: rgb(var(--v-theme-surface)); color: rgb(var(--v-theme-primary)); }
.threads-empty__scene .is-agent { inset: auto auto 8px 22px; display: grid; align-content: center; gap: 7px; inline-size: 128px; block-size: 52px; padding: 0 14px; border: 1px solid var(--cqa-line); border-radius: 12px; background: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float); }
.threads-empty__scene b { block-size: 6px; border-radius: 3px; background: rgba(var(--v-theme-on-surface), 0.14); }
.threads-empty__scene b:last-child { inline-size: 60%; background: rgba(var(--v-theme-on-surface), 0.08); }
.threads-empty__scene svg { position: absolute; inset: 0; }
.threads-empty__scene path { fill: none; stroke: rgb(var(--v-theme-primary)); stroke-dasharray: 1; stroke-linecap: round; stroke-width: 1.75; }

.threads-ghosts { display: grid; gap: 8px; }
.threads-ghosts > span:not(.d-sr-only) { block-size: 92px; border-radius: 14px; background: rgba(var(--v-theme-on-surface), 0.06); }

.card-move { transition: transform 0.42s cubic-bezier(0.2, 0.8, 0.2, 1); }
.card-enter-active { transition: opacity 0.3s ease, transform 0.42s cubic-bezier(0.2, 0.8, 0.2, 1); }
.card-enter-from { opacity: 0; transform: translateY(-10px); }
.card-leave-active { position: absolute; inset-inline: 0; opacity: 0; }
@media (prefers-reduced-motion: no-preference) {
  .threads-empty__scene path { animation: thread-draw 0.9s 0.25s cubic-bezier(0.4, 0.1, 0.2, 1) backwards; }
  .threads-empty__scene .is-agent { animation: thread-land 0.45s 0.85s cubic-bezier(0.2, 0.8, 0.2, 1) backwards; }
  .threads-ghosts > span { animation: threads-ghost 1.1s ease-in-out infinite alternate; }
}
@keyframes thread-draw { from { stroke-dashoffset: 1; } }
@keyframes thread-land { from { opacity: 0; transform: translateX(16px); } }
@keyframes threads-ghost { to { opacity: 0.45; } }
@media (prefers-reduced-motion: reduce) { .thread-card, .card-move, .card-enter-active { transition: none; } }
</style>
