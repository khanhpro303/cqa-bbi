<template>
  <v-alert type="warning" variant="tonal" density="compact" class="mb-3 changed-default" data-testid="changed-default">
    <div class="font-weight-medium">{{ $t('task_prompt_new_default_title') }}</div>
    <div class="text-body-2 mb-2">{{ unused.length ? $t('task_prompt_unused', { markers: unused.join(', ') }) : $t('task_prompt_new_default_in_use') }} {{ $t('task_prompt_new_default_hint') }}</div>
    <div class="changes" tabindex="0" role="group" :aria-label="$t('task_prompt_new_default_title')">
      <div v-for="(line, i) in lines" :key="i" :class="`is-${line.kind}`">
        <template v-if="line.kind === 'gap'">… {{ $t('task_prompt_new_default_gap', { n: line.text }) }} …</template>
        <template v-else>{{ line.kind === 'add' ? '+ ' : line.kind === 'del' ? '− ' : '  ' }}{{ line.text }}</template>
      </div>
      <div v-if="!lines.some(line => line.kind === 'add' || line.kind === 'del')">{{ $t('task_prompt_new_default_layout') }}</div>
    </div>
    <div v-if="added.length" class="text-body-2 mt-2" data-testid="changed-default-added">{{ $t('task_prompt_new_default_added', { parts: added.join('; ') }) }}</div>
    <div v-if="!canWrite" class="text-body-2 mt-2">{{ $t('task_prompt_new_default_reader') }}</div>
    <div v-else-if="draft === 'mine'" class="d-flex flex-wrap ga-2 mt-3">
      <v-btn v-if="!unused.length" size="small" variant="flat" color="primary" :loading="saving" data-testid="changed-default-keep" @click="emit('keep')">
        {{ $t('task_prompt_new_default_keep') }}
      </v-btn>
      <v-btn ref="takeButton" size="small" variant="outlined" :disabled="saving" data-testid="changed-default-take" @click="take">
        {{ $t('task_prompt_new_default_take') }}
      </v-btn>
    </div>
    <div v-else class="d-flex align-center flex-wrap ga-2 mt-3">
      <span class="text-body-2" role="status">{{ draft === 'default' ? $t('task_prompt_new_default_taken') : missing.length ? $t('task_prompt_new_default_missing', { markers: missing.join(', ') }) : $t('task_prompt_new_default_typed') }}</span>
      <v-btn ref="backButton" size="small" variant="outlined" :disabled="saving" data-testid="changed-default-back" @click="back">
        {{ $t('task_prompt_new_default_back') }}
      </v-btn>
    </div>
  </v-alert>
</template>

<script setup lang="ts">
import { computed, nextTick, useTemplateRef } from 'vue'
import { diffLines } from '../ai-agents/agentRules'

// The default of a prompt changed after the company edited it: what changed
// between the two defaults, and the choice between them. draft says what the
// editor below holds: the company's text, the new default, or text typed since.
// unused are the markers the company's text lacks: a bot reads the default until
// they are back, so there is nothing to keep. missing are those the editor lacks.
const props = defineProps<{ before: string, after: string, canWrite: boolean, saving: boolean, draft: 'mine' | 'default' | 'typed', added: string[], unused: string[], missing: string[] }>()
const emit = defineEmits<{ keep: [], take: [], back: [] }>()

// Most of these texts are one long paragraph: compared by sentence, a change
// of a few words shows as one sentence instead of the whole text.
const bySentence = (text: string) => text.trim().replace(/((?:(?<!(?:^|\s)\d{1,2})\.|[;!?…])["”’)]?) +(?=[\p{Lu}\d{"“(-])/gu, '$1\n')
const lines = computed(() => diffLines(bySentence(props.before), bySentence(props.after), 1))

// Each button gives way to another: the keyboard stays where it was.
const takeButton = useTemplateRef<{ $el: HTMLElement }>('takeButton')
const backButton = useTemplateRef<{ $el: HTMLElement }>('backButton')
async function take() {
  emit('take')
  await nextTick()
  backButton.value?.$el.focus()
}
async function back() {
  emit('back')
  await nextTick()
  takeButton.value?.$el.focus()
}
</script>

<style scoped>
.changed-default :deep(.v-alert__content),
.changed-default :deep(.v-btn--variant-outlined) { color: rgb(var(--v-theme-on-surface)); }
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
.is-del { background: rgba(var(--v-theme-error), .12); }
.is-gap { color: rgba(var(--v-theme-on-surface), .7); font-style: italic; }
</style>
