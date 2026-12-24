<template>
  <div data-testid="task-attachments">
    <input ref="picker" type="file" multiple hidden :accept="ATTACH_EXTENSIONS.join(',')" data-testid="task-attach-input" @change="pick" />
    <div class="d-flex flex-wrap align-center ga-2">
      <v-btn size="small" variant="tonal" prepend-icon="mdi-paperclip" :disabled="disabled || files.length >= ATTACH_MAX_FILES"
        data-testid="task-attach" @click="picker?.click()">{{ $t('at_attach') }}</v-btn>
      <v-chip v-for="(file, i) in files" :key="`${file.name}-${file.size}-${file.lastModified}`" size="small" variant="outlined" closable :disabled="disabled"
        :prepend-icon="artifactIcon({ name: file.name })" :close-label="$t('at_attach_remove', { name: file.name })" :data-testid="`task-attached-${i}`"
        @click:close="remove(i)">
        <span class="ta-name text-truncate">{{ file.name }}</span>&nbsp;· {{ formatSize(file.size) }}
      </v-chip>
    </div>
    <div class="text-caption text-medium-emphasis mt-1">{{ $t('at_attach_hint') }}</div>
    <div v-if="error" class="text-caption text-error mt-1" role="alert" data-testid="task-attach-error">{{ error }}</div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { artifactIcon } from '../artifacts/artifactKinds'
import { ATTACH_EXTENSIONS, ATTACH_MAX_BYTES, ATTACH_MAX_FILES, ATTACH_MAX_TOTAL_BYTES } from './giveTask'
import { formatSize } from './types'

defineProps<{ disabled?: boolean }>()
const files = defineModel<File[]>({ required: true })
const { t } = useI18n()
const picker = ref<HTMLInputElement | null>(null)
const error = ref('')

// pick adds the files chosen, up to the first that cannot go along.
function pick(event: Event) {
  const input = event.target as HTMLInputElement
  const chosen = Array.from(input.files || [])
  input.value = '' // the same file can be chosen again
  error.value = ''
  const next = [...files.value]
  for (const file of chosen) {
    if (next.some(x => x.name === file.name && x.size === file.size && x.lastModified === file.lastModified)) continue
    const reason = refusal(file, next)
    if (reason) {
      error.value = t(`at_file_err_${reason}`, { name: file.name })
      break
    }
    next.push(file)
  }
  files.value = next
}

function refusal(file: File, others: File[]): string {
  const dot = file.name.lastIndexOf('.')
  if (dot < 0 || !ATTACH_EXTENSIONS.includes(file.name.slice(dot).toLowerCase())) return 'type'
  if (file.size > ATTACH_MAX_BYTES) return 'size'
  const total = others.reduce((sum, x) => sum + x.size, file.size)
  return others.length >= ATTACH_MAX_FILES || total > ATTACH_MAX_TOTAL_BYTES ? 'count' : ''
}

function remove(index: number) {
  error.value = ''
  files.value = files.value.filter((_, i) => i !== index)
}
</script>

<style scoped>
.ta-name { max-width: 220px; display: inline-block; }
</style>
