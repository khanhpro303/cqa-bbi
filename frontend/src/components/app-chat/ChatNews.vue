<!-- An agent reported something in a chat that is not on screen, or a scheduled message did not go out: who, what, and the way there. -->
<template>
  <div class="chat-news" role="status" data-testid="chat-news">
    <button type="button" class="chat-news__open" data-testid="chat-news-open" @click="emit('open', news.id)">
      <v-icon size="18" aria-hidden="true">{{ ofScheduled(news.kind) ? 'mdi-clock-alert-outline' : 'mdi-robot-outline' }}</v-icon>
      <span>{{ words }}<small v-if="others">{{ t('apc_news_more', { n: others }) }}</small></span>
    </button>
    <button type="button" class="chat-news__close" :aria-label="t('apc_news_close')" :title="t('apc_news_close')" data-testid="chat-news-close" @click="emit('close')"><v-icon size="16">mdi-close</v-icon></button>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ofScheduled, type ChatNews } from './types'

const props = defineProps<{ news: ChatNews; others: number }>()
const emit = defineEmits<{ open: [chatId: string]; close: [] }>()
const { t } = useI18n()
const words = computed(() => {
  const { kind, agent, work, title } = props.news
  return kind && (agent || ofScheduled(kind)) ? t(`apc_news_${kind}`, { agent, work }) : t('apc_news_hidden', { title: title || t('apc_untitled') })
})
</script>

<style scoped>
button { padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
.chat-news { display: flex; align-items: flex-start; gap: 4px; font-size: 0.875rem; line-height: 1.4; }
.chat-news__open { display: flex; flex: 1; align-items: flex-start; gap: 8px; min-width: 0; min-height: 32px; padding: 6px 0; text-align: start; }
.chat-news__open span { display: -webkit-box; min-width: 0; overflow: hidden; overflow-wrap: anywhere; -webkit-box-orient: vertical; -webkit-line-clamp: 3; }
.chat-news__open small { display: block; color: var(--cqa-muted); font-size: 0.78125rem; }
.chat-news__open:hover span { text-decoration: underline; text-underline-offset: 2px; }
.chat-news .v-icon { flex: none; margin-top: 1px; }
.chat-news__open .v-icon { color: rgb(var(--v-theme-primary)); }
.chat-news__close { display: grid; flex: none; place-items: center; width: 28px; height: 28px; margin-top: 2px; border-radius: 8px; color: var(--cqa-muted); }
.chat-news__close:hover { background: var(--cqa-tint); }
button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; border-radius: 6px; }
@media (pointer: coarse) { .chat-news__open { min-height: 40px; } .chat-news__close { width: 40px; height: 40px; margin-top: 0; } }
</style>
