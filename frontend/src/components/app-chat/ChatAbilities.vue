<!-- What the assistant can do for this person: their permissions in the company, in words. -->
<template>
  <div class="chat-abilities" data-testid="chat-abilities">
    <p>{{ t('apc_can_text') }}</p>
    <div v-if="!groups.length" data-guide="chat-abilities">
      <p v-if="chat.abilities" class="cqa-empty">{{ t('apc_can_none') }}</p>
      <v-skeleton-loader v-else type="list-item@6" color="transparent" />
    </div>
    <section v-for="group in groups" :key="group.key">
      <h3>{{ t(group.key) }}</h3>
      <ul>
        <!-- Highlight the first action requiring confirmation, or the first lookup for read-only access. -->
        <li v-for="(name, index) in group.names" :key="name" :data-guide="index === 0 && group === groups.at(-1) ? 'chat-abilities' : undefined">
          <v-icon size="16" aria-hidden="true">{{ group.icon }}</v-icon>{{ name }}
        </li>
      </ul>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppChatStore } from '../../stores/appChat'
import { chatToolLabel } from './words'

const { t, te } = useI18n()
const chat = useAppChatStore()
const groups = computed(() => [
  { key: 'apc_can_read', icon: 'mdi-magnify', writes: false },
  { key: 'apc_can_write', icon: 'mdi-hand-back-right-outline', writes: true },
].map(group => ({ ...group, names: [...new Set((chat.abilities?.tools ?? []).filter(tool => tool.writes === group.writes).map(tool => chatToolLabel(tool.name, { t, te })))] }))
  .filter(group => group.names.length))
</script>

<style scoped>
.chat-abilities { flex: 1; min-height: 0; padding: 14px 18px 20px; overflow-y: auto; overscroll-behavior: contain; font-size: 0.875rem; }
p { margin: 0; color: var(--cqa-muted); }
h3 { margin: 18px 0 8px; font-size: 0.875rem; font-weight: 650; }
ul { display: grid; gap: 2px; margin: 0; padding: 0; list-style: none; }
li { display: flex; align-items: center; gap: 10px; min-height: 32px; }
li .v-icon { flex: none; color: var(--cqa-muted); }
</style>
