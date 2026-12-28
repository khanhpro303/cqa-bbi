<!--
  The round button with the mascot. Rest the pointer on it and the mascot steps
  out onto the page and says hello; a click opens the chat.
-->
<template>
  <div class="chat-launcher" :class="{ 'is-out': out, 'is-stacked': stacked }">
    <Transition name="say">
      <ChatNews v-if="news && !out" class="chat-launcher__news" :news="news" :others="others ?? 0" @open="emit('news', $event)" @close="emit('hush')" />
    </Transition>
    <!-- Not the news: it is there to be pressed, and goes when the mascot steps out. -->
    <div data-testid="chat-launcher" @pointerenter="arrive" @pointerleave="depart">
      <Transition name="mascot">
        <div v-if="out" class="chat-launcher__scene">
          <Transition name="say">
            <div v-if="words" class="chat-launcher__say">{{ words }}</div>
          </Transition>
          <MascotStage class="chat-launcher__stage" :name="mascot" :first="['enter', 'greet']" @ready="speak" />
          <span class="chat-launcher__touch" @click="emit('open')" />
        </div>
      </Transition>
      <button ref="button" type="button" class="chat-launcher__button" :aria-label="label" data-guide="assistant" data-testid="chat-open" @click="emit('open')">
        <IdentityAvatar :src="`mascot:${mascot}`" :size="48" />
        <span v-if="unread || working" class="chat-launcher__dot" :class="{ 'is-working': working }" />
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import ChatNews from './ChatNews.vue'
import MascotStage from './MascotStage.vue'
import type { ChatNews as News } from './types'

const props = defineProps<{
  mascot: string
  /** First name of the person, for the greeting. */
  person: string
  /** No mascot steps out. */
  plain: boolean
  unread: boolean
  /** The newest report of an agent to tell of, and how many other chats have one. */
  news?: News
  others?: number
  working: boolean
  /** The robot of the test chat stands right above. */
  stacked?: boolean
  /** An open file has the room of the chat. */
  covered: boolean
  /** Asked once each time it steps out: true for the long greeting of the day. */
  firstGreeting: () => boolean
}>()
const emit = defineEmits<{ open: []; news: [chatId: string]; hush: [] }>()

/** The pointer must mean it: passing by wakes nobody. */
const ARRIVE = 280
const DEPART = 320

const { t } = useI18n()
const button = useTemplateRef('button')
const out = ref(false)
const words = ref('')
let waiting = 0
let turn = 0

const label = computed(() => t(props.covered ? 'apc_back_to_chat' : props.working ? 'apc_open_working' : props.unread ? 'apc_open_new' : 'apc_open'))

function arrive(event: PointerEvent) {
  clearTimeout(waiting)
  if (event.pointerType !== 'mouse' || props.plain || out.value) return
  waiting = window.setTimeout(() => { out.value = true }, ARRIVE)
}
function depart() {
  clearTimeout(waiting)
  waiting = window.setTimeout(() => { out.value = false; words.value = '' }, DEPART)
}
/** Speaks once it stands there. */
function speak() {
  if (!out.value) return
  if (props.working) words.value = t('apc_say_working')
  else if (props.news) words.value = t('apc_say_news')
  else if (props.unread) words.value = t('apc_say_new')
  else if (props.person && props.firstGreeting()) words.value = t('apc_say_hello', { name: props.person })
  else words.value = t(`apc_say_${(turn++ % 3) + 1}`)
}
onBeforeUnmount(() => clearTimeout(waiting))
defineExpose({ focus: () => button.value?.focus() })
</script>

<style scoped>
.chat-launcher {
  position: fixed;
  /* Beside whatever stands on the right (--cqa-side), and beside the open lane of the Messages page (--cqa-lane); above a page's own foot, the guide's button and the reply box of that page (--cqa-lift). */
  right: calc(var(--cqa-side, 0px) + var(--cqa-lane, 0px) + 20px);
  bottom: calc(max(88px, var(--cqa-lift, 0px)) + env(safe-area-inset-bottom));
  z-index: 1100;
  font-family: var(--cqa-font);
  transition: right 0.2s cubic-bezier(0.4, 0, 0.2, 1), bottom 0.28s cubic-bezier(0.4, 0, 0.2, 1);
}
.chat-launcher__button {
  position: relative;
  display: grid;
  place-items: center;
  width: 56px;
  height: 56px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 0 0 1px var(--cqa-line), 0 2px 6px rgba(15, 23, 42, 0.14), 0 14px 30px -12px rgba(15, 23, 42, 0.45);
  cursor: pointer;
  transition: transform 0.28s cubic-bezier(0.2, 0.9, 0.3, 1.3), box-shadow 0.2s;
}
.chat-launcher__button:hover, .is-out .chat-launcher__button { transform: scale(1.06); }
.chat-launcher__button:active { transform: scale(0.96); }
.chat-launcher__button:focus-visible { outline: 3px solid rgb(var(--v-theme-primary)); outline-offset: 3px; }
.chat-launcher__dot {
  position: absolute;
  top: 1px;
  right: 1px;
  width: 14px;
  height: 14px;
  border: 2px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
}
.chat-launcher__dot.is-working { background: rgb(var(--v-theme-info)); animation: chat-beat 1.6s ease-in-out infinite; }
@keyframes chat-beat { 50% { transform: scale(0.7); opacity: 0.6; } }

.chat-launcher__news {
  position: absolute;
  right: 0;
  bottom: calc(100% + 12px);
  width: min(300px, calc(100vw - 40px));
  padding: 6px 8px 6px 14px;
  border: 1px solid var(--cqa-line);
  border-radius: 16px 16px 4px 16px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.08), 0 14px 28px -14px rgba(15, 23, 42, 0.4);
}
.is-stacked .chat-launcher__news { bottom: calc(100% + 76px); }
.chat-launcher__scene { position: absolute; right: -20px; bottom: 46px; width: 244px; padding-bottom: 8px; pointer-events: none; }
/* Only the mascot itself takes the mouse; the page around it stays in reach. */
.chat-launcher__touch { position: absolute; right: 66px; bottom: 0; width: 112px; height: 168px; pointer-events: auto; cursor: pointer; }
.chat-launcher__stage { width: 244px; height: 244px; filter: drop-shadow(0 10px 14px rgba(15, 23, 42, 0.16)); }
.chat-launcher__say {
  position: absolute;
  right: 66px;
  bottom: calc(100% - 62px);
  z-index: 1;
  width: max-content;
  max-width: 230px;
  padding: 9px 14px;
  border: 1px solid var(--cqa-line);
  border-radius: 16px 16px 4px 16px;
  background: rgb(var(--v-theme-surface));
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.08), 0 14px 28px -14px rgba(15, 23, 42, 0.4);
  font-size: 0.875rem;
  line-height: 1.4;
}
.mascot-leave-active { transition: opacity 0.22s ease, transform 0.22s ease; }
.mascot-leave-to { opacity: 0; transform: translate(26px, 8px); }
.say-enter-active { transition: opacity 0.24s ease, transform 0.32s cubic-bezier(0.2, 0.9, 0.3, 1.3); transform-origin: 100% 100%; }
.say-enter-from { opacity: 0; transform: scale(0.7); }
@media (prefers-reduced-motion: reduce) {
  .chat-launcher, .chat-launcher__button, .mascot-leave-active, .say-enter-active { transition: none; }
  .chat-launcher__dot.is-working { animation: none; }
}
@media print { .chat-launcher { display: none; } }
</style>
