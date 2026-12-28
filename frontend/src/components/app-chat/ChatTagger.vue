<!-- The agents to tag, above the field where "@" was typed. The field keeps the focus. -->
<template>
  <div v-if="tag && (found.length || empty)" ref="box" class="chat-tagger" :style="{ maxHeight: `${room}px` }" data-testid="chat-tagger" @mousedown.prevent>
    <p v-if="empty" class="chat-tagger__none">{{ t('apc_tag_none') }}</p>
    <ul v-else :id="listId" ref="list" role="listbox" :aria-label="t('apc_tag')">
      <template v-for="(agent, i) in found" :key="agent.id">
        <li v-if="agent.personal !== found[i - 1]?.personal" class="chat-tagger__group" role="presentation">{{ t(agent.personal ? 'apc_tag_mine' : 'apc_tag_company') }}</li>
        <li :id="`${listId}-${i}`" role="option" :aria-selected="i === active" data-testid="chat-tag-option" @click="pick(agent)" @pointermove="active = i">
          <v-icon size="18" aria-hidden="true">{{ agent.personal ? 'mdi-robot-happy-outline' : 'mdi-robot-outline' }}</v-icon>
          <span><strong>{{ agent.name }}</strong><small v-if="agent.description">{{ agent.description }}</small></span>
        </li>
      </template>
    </ul>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useChatHere } from '../../stores/appChat'
import { agentsLike, tagAt, type Tag } from './tagging'
import type { ChatAgent, ChatMention } from './types'

const props = defineProps<{ /** Who is tagged already, when the field is not the one of the chat. */ mentions?: ChatMention[] }>()
const emit = defineEmits<{ pick: [agent: ChatAgent, tag: Tag] }>()
const { t } = useI18n()
const chat = useChatHere()
const listId = useId()
const list = useTemplateRef('list')
const box = useTemplateRef('box')
const tag = ref<Tag | null>(null)
const active = ref(0)
/** How high it may be: it stands on the field, and the keyboard of a phone leaves little above that. */
const HIGHEST = 264
const room = ref(HIGHEST)
function fit() {
  const foot = box.value?.parentElement, panel = foot?.parentElement
  if (foot && panel) room.value = Math.min(HIGHEST, Math.max(100, foot.getBoundingClientRect().top - Math.max(panel.getBoundingClientRect().top, window.visualViewport?.offsetTop ?? 0) - 8))
}
const size = new ResizeObserver(fit) // the keyboard may come after the list
watch(box, there => {
  size.disconnect()
  if (there?.parentElement?.parentElement) size.observe(there.parentElement.parentElement)
  fit()
}, { flush: 'post' })
onBeforeUnmount(() => size.disconnect())
/** Closed with Escape: this "@" stays a letter. */
let closed = -1

const found = computed(() => (tag.value && chat.agents ? agentsLike(chat.agents, tag.value.query) : []))
const empty = computed(() => chat.agents?.length === 0 && tag.value?.query === '')
const option = computed(() => (tag.value && found.value[active.value] ? `${listId}-${active.value}` : undefined))

/** Reads the field: the keyboards that build words out of keys have not told v-model yet. */
function look({ value, selectionStart, selectionEnd }: HTMLTextAreaElement) {
  const now = selectionStart === selectionEnd ? tagAt(value, selectionStart, props.mentions ?? chat.writing.mentions) : null
  if (now?.from !== closed) closed = -1
  if (now && !tag.value) void chat.loadAgents()
  if (now?.query !== tag.value?.query) active.value = 0
  tag.value = now && now.from !== closed ? now : null
}
function hide() { tag.value = null }
function pick(agent: ChatAgent) {
  if (tag.value) emit('pick', agent, tag.value)
  hide()
}
/** True when the key was for the list. */
function onKey(event: KeyboardEvent): boolean {
  if (!tag.value || !(found.value.length || empty.value) || event.isComposing) return false
  if (event.key === 'Escape') { closed = tag.value.from; hide() }
  else if (!found.value.length) return false
  else if (event.key === 'ArrowDown') active.value = (active.value + 1) % found.value.length
  else if (event.key === 'ArrowUp') active.value = (active.value + found.value.length - 1) % found.value.length
  else if ((event.key === 'Enter' && !event.shiftKey) || event.key === 'Tab') pick(found.value[active.value]!)
  else return false
  event.preventDefault()
  event.stopPropagation()
  return true
}
watch(active, () => { void nextTick(() => list.value?.querySelector('[aria-selected=true]')?.scrollIntoView?.({ block: 'nearest' })) })
defineExpose({ look, hide, onKey, listId, option, isOpen: computed(() => !!tag.value && found.value.length > 0) })
</script>

<style scoped>
.chat-tagger { position: absolute; right: 12px; bottom: calc(100% - 2px); left: 12px; z-index: 3; padding: 6px; overflow-y: auto; border: 1px solid var(--cqa-line); border-radius: 16px; background: rgb(var(--v-theme-surface)); box-shadow: var(--cqa-shadow-float); }
ul { margin: 0; padding: 0; list-style: none; }
li { display: flex; align-items: center; gap: 10px; min-height: 44px; padding: 6px 10px; border-radius: 10px; cursor: pointer; }
li[aria-selected=true] { background: rgba(var(--v-theme-primary), 0.1); }
li span { display: grid; min-width: 0; }
li strong, li small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
li strong { font-size: 0.9063rem; font-weight: 600; }
li small { color: var(--cqa-muted); font-size: 0.78125rem; }
li .v-icon { flex: none; color: rgb(var(--v-theme-primary)); }
.chat-tagger__group { min-height: 0; padding: 6px 10px 2px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 600; cursor: default; }
.chat-tagger__none { margin: 0; padding: 8px 10px; color: var(--cqa-muted); font-size: 0.875rem; }
</style>
