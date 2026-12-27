<template>
  <div class="chat-history" data-testid="chat-history">
    <v-text-field v-model="query" :placeholder="t('apc_find')" :aria-label="t('apc_find')" prepend-inner-icon="mdi-magnify" density="compact" variant="outlined" hide-details clearable />
    <div ref="box" class="chat-history__list" :aria-busy="loading">
      <p v-if="failed" class="cqa-empty" role="alert">{{ t('apc_history_failed') }}<v-btn variant="tonal" size="small" @click="load()">{{ t('apc_retry') }}</v-btn></p>
      <p v-else-if="!loading && !chats.length" class="cqa-empty">{{ t(asked ? 'apc_history_none' : 'apc_history_empty') }}</p>
      <section v-for="group in groups" :key="group.key">
        <h3>{{ t(group.key) }}</h3>
        <ul>
          <li v-for="item in group.chats" :key="item.id" :data-chat="item.id" :class="{ 'is-current': item.id === chat.chat?.id }">
            <form v-if="renaming === item.id" @submit.prevent="rename(item)">
              <v-text-field v-model="title" :aria-label="t('apc_rename')" density="compact" variant="outlined" hide-details autofocus maxlength="120" @keydown.esc.stop="renamed(item)" />
              <v-btn type="submit" color="primary" variant="flat" size="small" :disabled="!title.trim()">{{ t('apc_save') }}</v-btn>
            </form>
            <template v-else>
              <button type="button" class="chat-history__open" data-testid="chat-history-item" @click="chat.openChat(item.id)">
                <span>{{ item.title || t('apc_untitled') }}</span>
                <i v-if="chat.news.some(n => n.id === item.id)" class="chat-history__new" role="img" :aria-label="t('apc_has_news')" :title="t('apc_has_news')" data-testid="chat-history-new" />
                <small><img v-if="item.telegram" :src="TELEGRAM_LOGO_URL" :alt="t('apc_tg_chat')" :title="t('apc_tg_chat')" width="13" height="13" data-testid="chat-history-telegram" />{{ dayAndTime(item.updated_at, locale) }}</small>
              </button>
              <v-btn icon variant="text" size="small" :aria-label="t('apc_rename')" :title="t('apc_rename')" @click="renaming = item.id; title = item.title"><v-icon size="17">mdi-pencil-outline</v-icon></v-btn>
              <v-btn icon variant="text" size="small" :aria-label="t('apc_delete')" :title="t('apc_delete')" data-testid="chat-delete" @click="emit('remove', item)"><v-icon size="17">mdi-delete-outline</v-icon></v-btn>
            </template>
          </li>
        </ul>
      </section>
      <v-btn v-if="more" block variant="text" size="small" :loading="loading" @click="load(true)">{{ t('apc_more') }}</v-btn>
      <v-skeleton-loader v-if="loading && !chats.length" type="list-item-two-line@4" color="transparent" />
    </div>
    <p v-if="problem" class="chat-history__problem" role="alert">{{ t('apc_failed') }}</p>
    <p class="chat-history__private"><v-icon size="14" aria-hidden="true">mdi-lock-outline</v-icon>{{ t('apc_private') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAfterTyping } from '../../composables/useAfterTyping'
import { useAppChatStore } from '../../stores/appChat'
import { TELEGRAM_LOGO_URL } from '../../utils/notificationProvider'
import type { Chat } from './types'
import { dayAndTime } from './words'

const emit = defineEmits<{ remove: [chat: Chat] }>()
const { t, locale } = useI18n()
const chat = useAppChatStore()

const box = useTemplateRef('box')
const query = ref('')
const asked = ref('')
const chats = ref<Chat[]>([])
const more = ref(false)
const loading = ref(false)
const failed = ref(false)
const renaming = ref('')
const title = ref('')
const problem = ref(false)
let latest = 0

async function load(next = false) {
  const now = ++latest
  loading.value = true
  failed.value = false
  if (!next) asked.value = (query.value ?? '').trim()
  try {
    const found = await chat.findChats(asked.value, next ? chats.value.at(-1)?.updated_at : '')
    if (now !== latest) return
    chats.value = next ? [...chats.value, ...found.chats.filter(c => !chats.value.some(old => old.id === c.id))] : found.chats
    more.value = found.more
  } catch {
    if (now === latest) failed.value = true
  } finally {
    if (now === latest) loading.value = false
  }
}
void load()
useAfterTyping([query], () => { void load() })

/** A report moves its chat to the top. */
watch(() => chat.news.map(n => n.id + n.news_at).join(), (now, before) => { if (now.length > before.length && !renaming.value && chats.value.length <= 40) void load() })

/** The chat on screen may get its name while the list is open. */
watch(() => chat.chat, now => {
  if (now?.title) chats.value = chats.value.map(c => (c.id === now.id ? { ...c, title: now.title } : c))
})

const groups = computed(() => {
  const today = new Date().setHours(0, 0, 0, 0), week = today - 6 * 86_400_000
  const by = (from: number, to: number) => chats.value.filter(c => { const at = Date.parse(c.updated_at); return at >= from && at < to })
  return [
    { key: 'apc_today', chats: by(today, Infinity) },
    { key: 'apc_week', chats: by(week, today) },
    { key: 'apc_older', chats: by(-Infinity, week) },
  ].filter(group => group.chats.length)
})

async function rename(item: Chat) {
  const name = title.value.trim()
  if (!name) return
  problem.value = false
  try {
    await chat.rename(item.id, name)
    chats.value = chats.value.map(c => (c.id === item.id ? { ...c, title: name } : c))
    renamed(item)
  } catch { problem.value = true }
}
/** The field is gone: the focus goes to the chat it was about. */
function renamed(item: Chat) {
  renaming.value = ''
  void nextTick(() => box.value?.querySelector<HTMLElement>(`[data-chat="${item.id}"] button`)?.focus())
}
defineExpose({ reload: () => load() })
</script>

<style scoped>
:where(button:not(.v-btn)) { padding: 0; border: 0; background: none; color: inherit; font: inherit; }
.chat-history { display: flex; flex: 1; flex-direction: column; gap: 10px; min-height: 0; padding: 12px 12px 10px; }
.chat-history > .v-text-field { flex: none; }
.chat-history__list { flex: 1; min-height: 0; overflow-y: auto; overscroll-behavior: contain; }
h3 { margin: 10px 8px 4px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 600; }
ul { margin: 0; padding: 0; list-style: none; }
li { display: flex; align-items: center; border-radius: 12px; }
li:hover, li:focus-within { background: var(--cqa-tint); }
li.is-current { background: rgba(var(--v-theme-primary), 0.08); }
li form { display: flex; flex: 1; align-items: center; gap: 8px; padding: 6px; }
li > .v-btn { flex: none; color: var(--cqa-muted); }
.chat-history__open { display: grid; flex: 1; gap: 1px; min-width: 0; min-height: 48px; padding: 7px 10px; align-content: center; text-align: start; cursor: pointer; }
.chat-history__open span { overflow: hidden; font-size: 0.9063rem; text-overflow: ellipsis; white-space: nowrap; }
.chat-history__open small img { margin-right: 5px; border-radius: 50%; vertical-align: -2px; }
.chat-history__open small { color: var(--cqa-muted); font-size: 0.75rem; }
.chat-history__open:has(.chat-history__new) { grid-template-columns: 1fr auto; column-gap: 10px; }
.chat-history__open:has(.chat-history__new) > span { font-weight: 650; }
.chat-history__new { grid-row: 1 / span 2; grid-column: 2; align-self: center; width: 9px; height: 9px; border-radius: 50%; background: rgb(var(--v-theme-primary)); }
.chat-history__open:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); border-radius: 12px; }
.chat-history__private, .chat-history__problem { display: flex; align-items: center; gap: 6px; margin: 0; padding: 0 6px; color: var(--cqa-muted); font-size: 0.75rem; }
.chat-history__problem { color: var(--chat-error); }
@media (pointer: coarse) {
  li > .v-btn { width: 40px; height: 40px; }
  li form .v-btn { height: 40px; }
}
.cqa-empty { display: grid; justify-items: center; gap: 10px; }
</style>
