<!--
  Files to send: dropped here or picked, checked at once, then listed with how
  each one is doing. The parent sends them and reports back through `states`.
-->
<template>
  <div>
    <button ref="box" type="button" class="drop" :class="{ 'is-over': over, 'is-small': modelValue.length }" :disabled="disabled" data-testid="kb-file-drop"
      @click="input?.click()" @dragenter.prevent="over = !disabled" @dragover.prevent="over = !disabled" @dragleave="over = false" @drop.prevent="drop">
      <span class="drop-icon" aria-hidden="true"><v-icon icon="mdi-tray-arrow-up" size="24" /></span>
      <span class="min-w-0">
        <strong>{{ $t(modelValue.length ? (multiple ? 'kb_drop_more' : 'kb_drop_change') : multiple ? 'kb_drop_title' : 'kb_drop_title_one') }}</strong>
        <small>{{ hint }}</small>
      </span>
    </button>
    <input ref="input" type="file" hidden :accept="accept.join(',')" :multiple="multiple" data-testid="kb-file-input" @change="pick">

    <p v-if="refused.length" class="refused cqa-state is-error" role="alert">
      <span v-for="line in refused" :key="line">{{ line }}</span>
    </p>

    <ul v-if="modelValue.length" class="files" :aria-label="$t('kb_files')">
      <li v-for="(file, i) in modelValue" :key="`${file.name}/${file.size}/${file.lastModified}`" data-testid="kb-file">
        <span class="file-icon" :style="{ '--file': fileKind(file.name).color }" aria-hidden="true"><v-icon :icon="fileKind(file.name).icon" size="20" /></span>
        <span class="file-text">
          <span class="file-name">{{ file.name }}</span>
          <span v-if="states?.get(file)?.error" class="cqa-state is-error" role="alert">{{ states.get(file)!.error }}</span>
          <span v-else class="file-size">{{ formatSize(file.size) }}</span>
        </span>
        <v-progress-circular v-if="states?.get(file)?.state === 'sending'" indeterminate size="20" width="2" color="primary" :aria-label="$t('kb_file_sending')" />
        <v-icon v-else-if="states?.get(file)?.state === 'done'" icon="mdi-check-circle" color="success" size="20" :aria-label="$t('kb_file_done')" />
        <v-btn v-else icon="mdi-close" size="small" density="comfortable" variant="text" :disabled="disabled" :aria-label="`${$t('kb_file_remove')}: ${file.name}`" @click="remove(i)" />
      </li>
    </ul>
  </div>
</template>

<script lang="ts">
export interface FileState { state: 'sending' | 'done' | 'failed'; error?: string }
</script>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatSize } from './agent-tasks/types'
import { fileKind } from './knowledgeFiles'

const props = withDefaults(defineProps<{
  modelValue: File[]
  /** File endings, such as ".pdf". */
  accept: string[]
  maxMb: number
  multiple?: boolean
  disabled?: boolean
  states?: Map<File, FileState>
}>(), { multiple: true })
const emit = defineEmits<{ 'update:modelValue': [files: File[]] }>()

const { t } = useI18n()
const box = useTemplateRef<HTMLElement>('box')
const input = useTemplateRef<HTMLInputElement>('input')
const over = ref(false)
const refused = ref<string[]>([])
const hint = computed(() => t('kb_drop_hint', { types: props.accept.map(type => type.slice(1).toUpperCase()).join(', '), mb: props.maxMb }))

const same = (a: File, b: File) => a.name === b.name && a.size === b.size && a.lastModified === b.lastModified

function add(list: FileList | null | undefined) {
  const next = props.multiple ? [...props.modelValue] : []
  refused.value = []
  for (const file of Array.from(list ?? [])) {
    if (!props.accept.some(type => file.name.toLowerCase().endsWith(type.toLowerCase()))) refused.value.push(t('kb_file_type', { name: file.name }))
    else if (file.size > props.maxMb * 1024 ** 2) refused.value.push(t('kb_file_size', { name: file.name, mb: props.maxMb }))
    else if (!next.some(one => same(one, file)) && (props.multiple || !next.length)) next.push(file)
  }
  if (next.length) emit('update:modelValue', next)
}
function pick() {
  add(input.value?.files)
  // The same file can be picked again after it was removed.
  if (input.value) input.value.value = ''
}
function drop(event: DragEvent) {
  over.value = false
  if (!props.disabled) add(event.dataTransfer?.files)
}
function remove(index: number) {
  emit('update:modelValue', props.modelValue.filter((_, i) => i !== index))
  // The button that was pressed is gone with its file.
  void nextTick(() => box.value?.focus())
}

// A file let go beside the box would open in place of the app.
const keep = (event: DragEvent) => { if (event.dataTransfer?.types.includes('Files')) event.preventDefault() }
onMounted(() => { for (const type of ['dragover', 'drop'] as const) window.addEventListener(type, keep) })
onBeforeUnmount(() => { for (const type of ['dragover', 'drop'] as const) window.removeEventListener(type, keep) })
</script>

<style scoped>
.drop {
  display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; width: 100%; min-height: 168px; padding: 24px;
  border: 1.5px dashed rgba(var(--v-theme-on-surface), .22); border-radius: var(--cqa-radius); background: var(--cqa-tint);
  color: inherit; font: inherit; text-align: center; cursor: pointer; transition: border-color .15s ease, background-color .15s ease;
}
.drop:disabled { cursor: default; opacity: .6; }
.drop:hover:enabled, .drop.is-over { border-color: rgb(var(--v-theme-primary)); background: rgba(var(--v-theme-primary), .05); }
.drop:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.drop > * { pointer-events: none; }
.drop-icon {
  display: grid; place-items: center; flex: none; width: 48px; height: 48px; border-radius: 14px;
  background: rgba(var(--v-theme-primary), .1); color: rgb(var(--v-theme-primary)); transition: transform .25s cubic-bezier(.2, .8, .2, 1);
}
.drop.is-over .drop-icon { transform: translateY(-4px); }
.drop strong { display: block; font-size: .9375rem; font-weight: 650; }
.drop small { display: block; margin-top: 4px; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.45; }
/* With files below, it steps back to one row. */
.drop.is-small { flex-direction: row; justify-content: flex-start; min-height: 0; padding: 12px 14px; text-align: start; }
.drop.is-small .drop-icon { width: 38px; height: 38px; border-radius: 11px; }
.drop.is-small small { margin-top: 0; }
.refused { display: grid; gap: 2px; margin: 10px 0 0; font-size: .8125rem; overflow-wrap: anywhere; }
.files { display: grid; max-height: 232px; margin: 12px 0 0; padding: 0; overflow-y: auto; border: 1px solid var(--cqa-line); border-radius: var(--cqa-radius-inner); list-style: none; }
.files li { display: flex; align-items: center; gap: 12px; min-width: 0; min-height: 52px; padding: 7px 10px 7px 12px; }
.files li + li { border-top: 1px solid var(--cqa-line); }
.file-icon { display: grid; place-items: center; flex: none; width: 34px; height: 34px; border-radius: 10px; background: color-mix(in srgb, var(--file) 13%, transparent); color: var(--file); }
.file-text { display: grid; flex: 1; min-width: 0; line-height: 1.4; }
.file-name { overflow: hidden; font-weight: 550; text-overflow: ellipsis; white-space: nowrap; }
.file-text > :last-child { font-size: .8125rem; }
.file-size { color: var(--cqa-muted); font-variant-numeric: tabular-nums; }
@media (prefers-reduced-motion: reduce) { .drop, .drop-icon { transition: none; } }
</style>
