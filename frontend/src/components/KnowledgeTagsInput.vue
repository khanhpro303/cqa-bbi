<template>
  <div>
  <v-combobox
    :model-value="modelValue"
    :items="suggestions"
    :label="$t('kb_tags_label')"
    :hint="$t('kb_tags_hint')"
    :disabled="disabled"
    :error-messages="problem ? $t(problem, { max: limit }) : undefined"
    :delimiters="[',']"
    persistent-hint
    multiple
    chips
    closable-chips
    clearable
    density="compact"
    :variant="variant"
    data-testid="kb-tags-input"
    @update:model-value="update"
  />
  <div v-if="lookalikes.length" class="lookalikes" role="status">
    <button v-for="{ tag, known: other } in lookalikes" :key="tag" type="button" class="cqa-state is-warning"
      :disabled="disabled" data-testid="kb-tags-lookalike" @click="update(modelValue.map(one => one === tag ? other : one))">
      <v-icon icon="mdi-swap-horizontal" size="16" aria-hidden="true" />{{ $t('kb_tags_lookalike', { tag, known: other }) }}
    </button>
  </div>
  <div v-if="quick.length" class="picks" role="group" :aria-label="$t('kb_tags_picks')">
    <span>{{ $t('kb_tags_picks') }}</span>
    <button v-for="tag in quick" :key="tag" type="button" :disabled="disabled" data-testid="kb-tags-pick" @click="update([...modelValue, tag])">
      <v-icon icon="mdi-plus" size="14" aria-hidden="true" />{{ tag }}
    </button>
  </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { foldSearchText } from './chat-memory/labels'

const props = withDefaults(defineProps<{
  modelValue: string[]
  known?: string[]
  /** Tags offered as one-press choices under the field. */
  picks?: string[]
  /** Most tags a document takes. Given, the tags are checked as the server does. */
  limit?: number
  disabled?: boolean
  variant?: 'outlined' | 'filled' | 'underlined' | 'plain' | 'solo' | 'solo-inverted' | 'solo-filled'
}>(), { known: () => [], picks: () => [], limit: undefined, disabled: false, variant: 'filled' })
const emit = defineEmits<{ 'update:modelValue': [tags: string[]] }>()

const suggestions = computed(() => props.known.filter((tag) => !props.modelValue.includes(tag)))
const quick = computed(() => props.picks.filter((tag) => !props.modelValue.includes(tag)))
const problem = computed(() => props.limit === undefined ? '' : tagsProblem(props.modelValue, props.limit))
// "bao hanh" beside "bảo hành" would hide the document from the assistants that look for the second.
const lookalikes = computed(() => props.limit === undefined ? [] : props.modelValue.flatMap((tag) => {
  const known = props.known.includes(tag) ? undefined : props.known.find((other) => foldSearchText(other) === foldSearchText(tag))
  return known && !props.modelValue.includes(known) ? [{ tag, known }] : []
}))

// Same normal form as the server (knowledge.NormalizeTag), so a tag typed
// with different case or spacing does not appear twice.
function update(value: unknown) {
  const list = Array.isArray(value) ? value : []
  const out: string[] = []
  for (const raw of list) {
    const tag = normalizeTag(String(raw ?? ''))
    if (tag && !out.includes(tag)) out.push(tag)
  }
  emit('update:modelValue', out)
}
</script>

<script lang="ts">
export function normalizeTag(tag: string): string {
  return tag.normalize('NFC').trim().split(/\s+/).join(' ').toLowerCase()
}

// Same rule as tagExpr and MaxDocumentTags in backend/knowledge/tags.go.
const VALID_TAG = /^[\p{L}\p{N}][\p{L}\p{N} _.-]{0,47}$/u
export const MAX_DOCUMENT_TAGS = 20

/** The message for tags the server would refuse, or '' when they are fine. */
export function tagsProblem(tags: string[], limit = MAX_DOCUMENT_TAGS): '' | 'kb_tags_invalid' | 'kb_tags_too_many' {
  if (!tags.every((tag) => VALID_TAG.test(tag))) return 'kb_tags_invalid'
  return tags.length > limit ? 'kb_tags_too_many' : ''
}
</script>

<style scoped>
.lookalikes { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 8px; }
.lookalikes button {
  display: inline-flex; align-items: center; gap: 6px; min-height: 30px; padding: 4px 11px; border: 0; border-radius: 10px;
  background: rgba(var(--tone), .14); font: inherit; font-size: .8125rem; font-weight: 600; text-align: start; cursor: pointer;
}
.lookalikes button:hover:enabled { background: rgba(var(--tone), .22); }
.picks { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: 10px; }
.picks > span { margin-inline-end: 2px; color: var(--cqa-muted); font-size: .8125rem; }
.picks button {
  display: inline-flex; align-items: center; gap: 3px; min-height: 28px; padding: 3px 11px 3px 8px; cursor: pointer;
  border: 1px solid rgba(var(--v-theme-on-surface), .16); border-radius: 14px; background: rgb(var(--v-theme-surface)); color: inherit; font: inherit; font-size: .8125rem;
  transition: border-color .15s ease, background-color .15s ease;
}
.picks button:hover:enabled { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .06); }
.lookalikes button:focus-visible, .picks button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.lookalikes button:disabled, .picks button:disabled { cursor: default; opacity: .6; }
</style>
