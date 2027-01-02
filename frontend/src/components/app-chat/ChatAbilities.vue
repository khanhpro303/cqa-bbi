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
        <li v-for="({ name, icon }, index) in group.tools" :key="name" :data-guide="index === 0 && group === groups.at(-1) ? 'chat-abilities' : undefined">
          <v-icon size="16" aria-hidden="true">{{ icon }}</v-icon>{{ name }}
        </li>
      </ul>
    </section>
    <section v-if="pages.length" data-testid="chat-abilities-pages">
      <h3>{{ t('apc_can_pages') }}</h3>
      <dl>
        <div v-for="page in pages" :key="page.module">
          <dt>{{ t(`apc_m_${page.module}`) }}</dt>
          <dd>{{ page.names.join(', ') }}</dd>
        </div>
      </dl>
    </section>
    <section v-if="chat.abilities?.voice" data-testid="chat-abilities-voice">
      <h3>{{ t('apc_can_voice') }}</h3>
      <p>{{ t('apc_can_voice_text') }}</p>
    </section>
    <section v-if="chat.abilities?.telegram" data-testid="chat-abilities-telegram">
      <h3 class="chat-abilities__brand"><img :src="TELEGRAM_LOGO_URL" alt="" width="18" height="18" />{{ t('apc_tg') }}</h3>
      <p>{{ t('apc_tg_can') }} <button type="button" @click="chat.view = 'telegram'">{{ t('apc_tg_see') }}</button></p>
    </section>
    <section v-if="blocked.length" data-testid="chat-abilities-blocked">
      <h3>{{ t('apc_can_blocked') }}</h3>
      <dl>
        <div v-for="group in blocked" :key="group.why">
          <dt>{{ group.names.join(', ') }}</dt>
          <dd>{{ t(`apc_why_${group.why}`) }}</dd>
        </div>
      </dl>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppChatStore } from '../../stores/appChat'
import { TELEGRAM_LOGO_URL } from '../../utils/notificationProvider'
import { chatToolLabel, chatToolLogo } from './words'

const { t, te } = useI18n()
const chat = useAppChatStore()
/** Pages it only looks at; the others are listed with what it does there. */
const looked = computed(() => (chat.abilities?.pages ?? []).filter(page => te(`apc_m_${page}`) && !chat.abilities?.actions?.some(a => a.module === page)))
const groups = computed(() => [
  { key: 'apc_can_read', icon: 'mdi-magnify', writes: false },
  { key: 'apc_can_write', icon: 'mdi-hand-back-right-outline', writes: true },
].map(group => ({ ...group, tools: [...new Map((chat.abilities?.tools ?? []).filter(tool => tool.writes === group.writes && tool.name !== 'app_do')
  .map(tool => [chatToolLabel(tool.name, { t, te }), chatToolLogo(tool.name) ?? group.icon] as const)
  .concat(group.writes ? [] : looked.value.map(page => [t('apc_can_see', { page: t(`apc_m_${page}`) }), group.icon] as const)))].map(([name, icon]) => ({ name, icon })) }))
  .filter(group => group.tools.length))

/** Things under the same heading, in the order they come. */
function under<T>(list: T[], heading: (item: T) => string, name: (item: T) => string) {
  const found = new Map<string, string[]>()
  for (const item of list) found.set(heading(item), [...(found.get(heading(item)) ?? []), name(item)])
  return [...found]
}
const pages = computed(() => under(chat.abilities?.actions ?? [], a => a.module, a => t(te(`apc_can_a_${a.name}`) ? `apc_can_a_${a.name}` : `apc_a_${a.name}`)).map(([module, names]) => ({ module, names })))
const blocked = computed(() => under(chat.abilities?.orders_blocked ?? [], b => b.why, b => chatToolLabel(b.tool, { t, te })).map(([why, names]) => ({ why, names })))
</script>

<style scoped>
.chat-abilities { flex: 1; min-height: 0; padding: 14px 18px 20px; overflow-y: auto; overscroll-behavior: contain; font-size: 0.875rem; }
p { margin: 0; color: var(--cqa-muted); }
h3 { margin: 18px 0 8px; font-size: 0.875rem; font-weight: 650; }
.chat-abilities__brand { display: flex; align-items: center; gap: 8px; }
.chat-abilities__brand img { border-radius: 50%; }
button { padding: 0; border: 0; background: none; color: var(--chat-link); font: inherit; font-weight: 600; cursor: pointer; }
ul { display: grid; gap: 2px; margin: 0; padding: 0; list-style: none; }
li { display: flex; align-items: center; gap: 10px; min-height: 32px; }
dl { display: grid; gap: 10px; margin: 0; }
dt { font-weight: 600; }
dd { margin: 2px 0 0; color: var(--cqa-muted); overflow-wrap: anywhere; }
li .v-icon { flex: none; color: var(--cqa-muted); }
</style>
