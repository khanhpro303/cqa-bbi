<!--
  The messages an agent drafted, each as the customer will read it. Whoever approves
  takes some, changes their words, and first reads what the customer wrote meanwhile.
-->
<template>
  <ul class="replies" data-testid="task-replies">
    <li v-for="item in items" :key="item.key" class="reply" :class="{ 'is-off': off.includes(item.key) }" :data-testid="`task-reply-${item.key}`">
      <div class="reply-head">
        <v-checkbox-btn v-if="editable && items.length > 1" :model-value="!off.includes(item.key)" :disabled="disabled" density="compact" color="primary" class="reply-pick"
          :aria-label="t('at_reply_send_to', { name: item.name })" :data-testid="`task-reply-pick-${item.key}`" @update:model-value="pick(item.key, !!$event)" />
        <ChannelAvatar :channel-type="item.channel_type" size="22" :name="item.channel" />
        <span class="reply-who"><b>{{ item.name }}</b><span>{{ [item.channel, accountName(item)].filter(Boolean).join(' · ') }}</span></span>
        <!-- Beside this page: what is written here would be lost with it. -->
        <a :href="conversationPath(tenantId, item.conversation_id)" target="_blank" rel="noopener" class="reply-open" :aria-label="t('at_reply_open', { name: item.name })" :title="t('at_reply_open', { name: item.name })"><v-icon size="17">mdi-open-in-new</v-icon></a>
      </div>
      <p v-for="code in item.warnings" :key="code" class="reply-warning"><v-icon size="15" aria-hidden="true">mdi-alert-outline</v-icon>{{ t(`at_reply_warn_${code}`) }}</p>
      <p v-if="item.asked" class="reply-asked" :data-testid="`task-reply-asked-${item.key}`"><span>{{ item.asked.sender || item.name }}:</span> {{ item.asked.text }}</p>
      <div v-if="item.newer?.length" class="reply-newer" :data-testid="`task-reply-newer-${item.key}`">
        <b>{{ t('at_reply_newer') }}</b>
        <p v-if="item.more_newer">{{ t('at_reply_newer_more') }}</p>
        <p v-for="(message, i) in item.newer" :key="i"><span v-if="message.sender">{{ message.sender }}: </span>{{ message.text }}</p>
      </div>
      <v-textarea v-if="editable && !off.includes(item.key)" :model-value="textOf(item)" :disabled="disabled" :aria-label="t('at_reply_text', { name: item.name })" :counter="item.max_text" :error="tooLong(item)"
        rows="1" max-rows="10" auto-grow density="compact" variant="outlined" :hide-details="textOf(item).length < item.max_text * 0.8" :data-testid="`task-reply-text-${item.key}`"
        @update:model-value="write(item.key, $event)" />
      <p v-else-if="item.text" class="reply-text">{{ textOf(item) }}</p>
      <p v-for="file in item.files" :key="file" class="reply-file"><v-icon size="15" aria-hidden="true">mdi-paperclip</v-icon>{{ file }}</p>
    </li>
  </ul>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import { conversationPath, replyFits, type TaskReply } from './types'

const props = defineProps<{ tenantId: string; items: TaskReply[]; editable: boolean; disabled: boolean; /** They go out in the viewer's name. */ own: boolean }>()
/** What the approver wrote instead, by key; and the keys they leave out. */
const texts = defineModel<Record<string, string>>('texts', { required: true })
const off = defineModel<string[]>('off', { required: true })
const { t } = useI18n()

const textOf = (item: TaskReply) => texts.value[item.key] ?? item.text
const tooLong = (item: TaskReply) => !replyFits(item, textOf(item))
function write(key: string, text: string) { texts.value = { ...texts.value, [key]: text } }
function pick(key: string, on: boolean) { off.value = props.items.map(item => item.key).filter(k => (k === key ? !on : off.value.includes(k))) }
const accountName = (item: TaskReply) => (item.account === 'mine' ? t(props.own ? 'at_reply_account_mine' : 'at_reply_account_giver') : item.account === 'company' ? t('at_reply_account_company') : '')
</script>

<style scoped>
.replies { display: grid; gap: 10px; margin: 0; padding: 0; list-style: none; }
.reply { display: grid; gap: 8px; min-width: 0; padding: 10px 12px 12px; border: 1px solid var(--cqa-line); border-radius: 14px; background: rgb(var(--v-theme-surface)); transition: opacity .2s; }
.reply.is-off { opacity: .6; }
.reply-head { display: flex; align-items: center; gap: 8px; min-width: 0; }
.reply-pick { flex: none; margin-inline-start: -8px; }
.reply-who { display: grid; flex: 1; min-width: 0; line-height: 1.35; }
.reply-who b { overflow: hidden; font-size: .875rem; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.reply-who span { overflow: hidden; color: var(--cqa-muted); font-size: .75rem; text-overflow: ellipsis; white-space: nowrap; }
.reply-open { display: grid; flex: none; place-items: center; width: 32px; height: 32px; border-radius: 9px; color: var(--cqa-muted); text-decoration: none; }
.reply-open:hover { background: var(--cqa-tint); color: rgb(var(--v-theme-primary)); }
.reply-open:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); }
.reply p { margin: 0; overflow-wrap: anywhere; }
.reply-asked { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 4; font-size: .8125rem; line-height: 1.5; white-space: pre-line; }
.reply-asked span { color: var(--cqa-muted); }
.reply-text { white-space: pre-wrap; font-size: .875rem; line-height: 1.55; }
.reply-warning, .reply-file { display: flex; align-items: flex-start; gap: 6px; font-size: .8125rem; line-height: 1.45; }
.reply-warning { color: color-mix(in srgb, rgb(var(--v-theme-warning)) 70%, rgb(var(--v-theme-on-surface))); }
.reply-warning .v-icon, .reply-file .v-icon { flex: none; margin-top: 2px; }
.reply-file { color: var(--cqa-muted); }
.reply-newer { display: grid; gap: 3px; padding: 8px 10px; border-inline-start: 3px solid rgb(var(--v-theme-warning)); border-radius: 4px 10px 10px 4px; background: rgba(var(--v-theme-warning), .1); font-size: .8125rem; line-height: 1.5; }
.reply-newer b { font-weight: 650; }
.reply-newer p { white-space: pre-wrap; }
.reply-newer span { color: var(--cqa-muted); }
@media (pointer: coarse) { .reply-open { width: 42px; height: 42px; } }
@media (prefers-reduced-motion: reduce) { .reply { transition: none; } }
</style>
