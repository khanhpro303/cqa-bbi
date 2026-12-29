<template>
  <v-alert type="warning" variant="tonal" density="compact" class="mb-3" data-testid="changed-default">
    <div class="font-weight-medium">{{ $t('task_prompt_new_default_title') }}</div>
    <div class="text-body-2 mb-2">{{ $t('task_prompt_new_default_hint') }}</div>
    <div class="changes" tabindex="0" role="group" :aria-label="$t('task_prompt_new_default_title')">
      <div v-for="(line, i) in lines" :key="i" :class="`is-${line.kind}`">
        <template v-if="line.kind === 'gap'">… {{ $t('ag_revision_gap', { n: line.text }) }} …</template>
        <template v-else>{{ line.kind === 'add' ? '+ ' : line.kind === 'del' ? '− ' : '  ' }}{{ line.text }}</template>
      </div>
    </div>
    <div v-if="canWrite" class="d-flex flex-wrap ga-2 mt-3">
      <v-btn size="small" variant="flat" color="primary" :loading="saving" :disabled="keepDisabled" data-testid="changed-default-keep" @click="emit('keep')">
        {{ $t('task_prompt_new_default_keep') }}
      </v-btn>
      <v-btn size="small" variant="outlined" :disabled="saving" data-testid="changed-default-take" @click="emit('take')">
        {{ $t('task_prompt_new_default_take') }}
      </v-btn>
    </div>
  </v-alert>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { diffLines } from '../ai-agents/agentRules'

// The default of a prompt changed after the company edited it: what changed
// between the two defaults, and the choice between them.
const props = defineProps<{ before: string, after: string, canWrite: boolean, saving: boolean, keepDisabled: boolean }>()
const emit = defineEmits<{ keep: [], take: [] }>()
const lines = computed(() => diffLines(props.before.trim(), props.after.trim(), 1))
</script>

<style scoped>
.changes {
  max-height: 240px;
  overflow: auto;
  padding: 8px 10px;
  border-radius: 6px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.is-add { background: rgba(var(--v-theme-success), .14); }
.is-del { background: rgba(var(--v-theme-error), .12); text-decoration: line-through; text-decoration-color: rgba(var(--v-theme-error), .5); }
.is-gap { color: rgba(var(--v-theme-on-surface), .6); font-style: italic; }
</style>
