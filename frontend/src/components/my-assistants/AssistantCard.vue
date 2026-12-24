<template>
  <!-- One assistant above the work it is given: what it is for, on what, for how much -->
  <article class="ac" :data-testid="`assistant-card-${assistant.id}`">
    <AgentTile :name="assistant.name" :size="48" :status="assistant.is_active ? work?.status : 'off'" />
    <div class="ac-body">
      <h2>{{ assistant.name }}</h2>
      <p class="ac-text">{{ assistant.description || assistant.system_prompt }}</p>
      <div class="ac-facts">
        <span><AIModelIcon :model="assistant.model" :provider="assistant.provider" :size="14" />{{ modelDisplayName(assistant.provider, assistant.model) }}</span>
        <span><v-icon size="14">mdi-wrench-outline</v-icon>{{ $t('ma_card_facts', { tools: assistant.tools.length, usd: assistant.budget_usd || budgetUsd }) }}</span>
        <span v-if="mates"><v-icon size="14">mdi-source-branch</v-icon>{{ $t('ma_card_team', { names: mates }) }}</span>
      </div>
      <button v-if="work" type="button" class="ac-work" :data-testid="`assistant-work-${assistant.id}`" @click="emit('open', work.root_id)">
        <span class="cqa-pill" :class="statusPill(work.status)">{{ $t(`at_status_${work.status}`) }}</span>
        <span class="text-truncate">{{ work.title }}</span><v-icon size="16">mdi-arrow-right</v-icon>
      </button>
      <p v-if="canEdit && !assistant.is_active" class="ac-off">{{ $t('ma_paused_hint') }}</p>
    </div>
    <div v-if="canEdit" class="cqa-row-actions">
      <v-btn variant="tonal" size="small" prepend-icon="mdi-pencil-outline" class="text-none" :data-testid="`assistant-edit-${assistant.id}`" @click="emit('edit')">{{ $t('ma_edit') }}</v-btn>
      <v-btn icon="mdi-delete-outline" variant="text" size="small" :aria-label="$t('ma_delete')" :title="$t('ma_delete')" :data-testid="`assistant-delete-${assistant.id}`" @click="emit('remove')" />
    </div>
  </article>
</template>

<script setup lang="ts">
import AIModelIcon from '../AIModelIcon.vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import { statusPill } from '../agent-tasks/types'
import { modelDisplayName } from '../../composables/aiModelCatalog'
import type { Assistant, AssistantWork } from './types'

defineProps<{
  assistant: Assistant
  work?: AssistantWork
  // The assistants it may give work to, by name.
  mates: string
  // What a task gets when the assistant has no cap of its own.
  budgetUsd: number
  canEdit: boolean
}>()
const emit = defineEmits<{ open: [rootId: string], edit: [], remove: [] }>()
</script>

<style scoped>
.ac { display: flex; align-items: flex-start; flex-wrap: wrap; gap: 12px 16px; padding: 6px 4px 0; }
.ac-body { flex: 1 1 280px; min-width: 0; }
.ac h2 { margin: 0; font-size: 1.25rem; font-weight: 650; line-height: 1.35; overflow-wrap: anywhere; }
.ac-text { display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; margin: 2px 0 0; font-size: .9rem; line-height: 1.55; color: var(--cqa-muted); overflow-wrap: anywhere; }
.ac-facts { display: flex; flex-wrap: wrap; gap: 4px 16px; margin-top: 8px; font-size: .79rem; color: var(--cqa-muted); }
.ac-facts > span { display: inline-flex; align-items: center; gap: 6px; }
.ac-work {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-width: 100%;
  margin-top: 12px;
  padding: 4px 10px 4px 4px;
  border: 1px solid var(--cqa-line);
  border-radius: 16px;
  background: rgb(var(--v-theme-surface));
  color: inherit;
  font: inherit;
  font-size: .82rem;
  cursor: pointer;
  transition: border-color .15s;
}
.ac-work .cqa-pill { flex: none; }
.ac-work:hover { border-color: rgba(var(--v-theme-primary), .5); }
.ac-work:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.ac-off { margin: 10px 0 0; font-size: .84rem; color: var(--cqa-muted); }
</style>
