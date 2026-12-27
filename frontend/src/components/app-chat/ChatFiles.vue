<!-- Files of a question: on their way in the field, or in the message they came with. -->
<template>
  <ul v-if="files.length" class="chat-files" :aria-label="t('apc_files')">
    <li v-for="(file, i) in files" :key="file.id || `${file.name}-${i}`" data-testid="chat-file">
      <v-icon size="17" aria-hidden="true">{{ artifactIcon({ name: file.name, contentType: file.content_type }) }}</v-icon>
      <button v-if="file.id && !removable" type="button" class="chat-files__name" :title="t('apc_file_open', { name: file.name })" @click="emit('open', file)">{{ file.name }}</button>
      <span v-else class="chat-files__name" :title="file.name">{{ file.name }}</span>
      <small>{{ formatSize(file.size) }}</small>
      <button v-if="removable" type="button" class="chat-files__remove" :aria-label="t('apc_attach_remove', { name: file.name })" :title="t('apc_attach_remove', { name: file.name })" data-testid="chat-file-remove" @click="emit('remove', i)"><v-icon size="15">mdi-close</v-icon></button>
    </li>
  </ul>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { artifactIcon, formatSize } from '../artifacts/artifactKinds'
import type { ChatFile } from './types'

defineProps<{ files: ChatFile[]; removable?: boolean }>()
const emit = defineEmits<{ open: [file: ChatFile]; remove: [index: number] }>()
const { t } = useI18n()
</script>

<style scoped>
button { padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
.chat-files { display: flex; flex-wrap: wrap; gap: 6px; max-width: 100%; margin: 0; padding: 0; list-style: none; }
li { display: flex; align-items: center; gap: 6px; min-width: 0; max-width: 100%; min-height: 32px; padding: 4px 10px; border: 1px solid var(--cqa-line); border-radius: 10px; background: rgb(var(--v-theme-surface)); font-size: 0.8438rem; }
li .v-icon { flex: none; color: var(--cqa-muted); }
.chat-files__name { max-width: 220px; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
button.chat-files__name { color: var(--chat-link); font-weight: 600; }
button.chat-files__name:hover { text-decoration: underline; }
li small { flex: none; color: var(--cqa-muted); font-size: 0.75rem; }
.chat-files__remove { display: grid; flex: none; place-items: center; width: 22px; height: 22px; margin-inline-end: -5px; border-radius: 6px; }
.chat-files__remove:hover { background: var(--cqa-tint); }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 6px; }
@media (pointer: coarse) {
  li { min-height: 40px; }
  button.chat-files__name { min-height: 40px; }
  .chat-files__remove { width: 40px; height: 40px; margin-block: -4px; }
}
</style>
