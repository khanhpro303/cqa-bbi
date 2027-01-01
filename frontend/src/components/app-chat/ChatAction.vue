<!-- Something the assistant prepared. It happens only when the person presses the button. -->
<template>
  <section class="chat-action" :class="{ 'cqa-ask': status === 'pending', 'is-open': status === 'pending' }" :aria-label="title" data-testid="chat-action">
    <header>
      <v-icon size="18" aria-hidden="true">mdi-clipboard-check-outline</v-icon>
      <strong>{{ title }}</strong>
      <span class="cqa-pill" :class="tones[status]">{{ t(`apc_act_${status}`) }}</span>
    </header>
    <p v-if="action.card.subject" class="chat-action__subject">{{ action.card.subject }}</p>
    <dl v-if="action.card.fields?.length">
      <div v-for="field in action.card.fields" :key="field.key">
        <dt>{{ label(field.key) }}</dt>
        <dd>{{ value(field) }}</dd>
      </div>
    </dl>
    <p v-if="action.card.body" v-ascii-reveal class="chat-action__body" tabindex="0">{{ action.card.body }}</p>
    <p v-if="effect && status === 'pending'" class="chat-action__note">{{ effect }}</p>
    <p v-if="note" class="chat-action__note" :class="{ 'is-problem': status === 'failed' || (problem && status === 'pending') }" role="status">{{ note }}</p>
    <footer v-if="status === 'pending'">
      <small>{{ t('apc_act_until', { time: clock(action.expires_at, locale) }) }}</small>
      <v-btn variant="text" size="small" :disabled="working" data-testid="chat-action-dismiss" @click="run(chat.dismiss)">{{ t('apc_act_dismiss') }}</v-btn>
      <v-btn :color="deletes ? 'error' : 'primary'" variant="flat" size="small" :loading="working" data-testid="chat-action-confirm" @click="run(chat.confirm)">{{ doing }}</v-btn>
    </footer>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useChatHere } from '../../stores/appChat'
import type { ActionStatus, ChatAction } from './types'
import { chatError, chatToolLabel, clock } from './words'
import { vAsciiReveal } from '../../utils/asciiReveal'

const props = defineProps<{ action: ChatAction }>()
const { t, te, locale } = useI18n()
const chat = useChatHere()
const working = ref(false)
const problem = ref('')

// The server refuses a card that is out of time; here its buttons go away then.
const now = ref(Date.now())
const timer = setInterval(() => { now.value = Date.now() }, 10_000)
onBeforeUnmount(() => clearInterval(timer))
const status = computed<ActionStatus>(() =>
  props.action.status === 'pending' && new Date(props.action.expires_at).getTime() <= now.value ? 'expired' : props.action.status)

const tones: Record<ActionStatus, string> = {
  pending: 'is-warning', executing: 'is-info is-live', done: 'is-success', failed: 'is-error', unknown: 'is-warning', dismissed: 'is-quiet', expired: 'is-quiet',
}
const title = computed(() => {
  const key = `apc_a_${props.action.card.title || props.action.card.action}`
  return te(key) ? t(key) : chatToolLabel(props.action.tool, { t, te })
})
/** What the person should know before they press. */
const effect = computed(() => (te(`apc_e_${props.action.card.action}`) ? t(`apc_e_${props.action.card.action}`) : ''))
const deletes = computed(() => !!props.action.card.action?.endsWith('_delete'))
const doing = computed(() => t(te(`apc_do_${props.action.tool}`) ? `apc_do_${props.action.tool}` : 'apc_do_other'))
const note = computed(() => {
  // Only while it can still be pressed: a card that turned out to be done says so.
  if (problem.value && status.value === 'pending') return chatError(problem.value, { t, te })
  if (props.action.result && ['done', 'failed', 'unknown'].includes(status.value)) return props.action.result
  if (status.value === 'unknown' || status.value === 'expired') return t(`apc_act_${status.value}_text`)
  return ''
})

function label(key: string): string {
  if (props.action.card.action && te(`apc_pf_${key}`)) return t(`apc_pf_${key}`)
  return te(`apc_f_${key}`) ? t(`apc_f_${key}`) : key
}
function value({ key, value: raw, coded }: { key: string; value: string; coded?: boolean }): string {
  if (coded) return te(`apc_v_${key}_${raw}`) ? t(`apc_v_${key}_${raw}`) : te(`apc_v_${raw}`) ? t(`apc_v_${raw}`) : raw
  if (key === 'tools' && raw !== 'none') return raw.split(',').map(tool => chatToolLabel(tool.trim(), { t, te })).join(', ')
  if (key === 'assistant_action') return te(`apc_v_work_${raw}`) ? t(`apc_v_work_${raw}`) : raw
  // Only these fields hold a code; elsewhere "none" or "now" is what someone wrote.
  if (['group', 'current_group', 'tools', 'teammates', 'active', 'guards', 'reminder_channel', 'reminder_change', 'due_change', 'pickup_notice', 'readers'].includes(key) && te(`apc_v_${raw}`)) return t(`apc_v_${raw}`)
  return raw
}

async function run(act: (id: string) => Promise<string>) {
  if (working.value) return
  working.value = true
  problem.value = ''
  try { problem.value = await act(props.action.id) } finally { working.value = false }
}
</script>

<style scoped>
.chat-action { padding: 12px 14px; border: 1px solid var(--cqa-line); border-radius: 14px; font-size: 0.875rem; }
.chat-action.is-open { box-shadow: 0 0 0 3px rgba(var(--v-theme-warning), 0.14); }
header { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 8px; }
header strong { flex: 1; min-width: 120px; font-weight: 650; }
.chat-action__subject { margin: 6px 0 0; overflow-wrap: anywhere; }
dl { display: grid; gap: 6px; margin: 10px 0 0; }
dl > div { display: grid; grid-template-columns: minmax(84px, 32%) 1fr; gap: 10px; }
dt { color: var(--cqa-muted); }
dd { margin: 0; overflow-wrap: anywhere; white-space: pre-line; }
.chat-action__body { max-height: 260px; margin: 10px 0 0; padding: 10px 12px; overflow: auto; border-radius: 10px; background: var(--cqa-tint); overflow-wrap: anywhere; white-space: pre-wrap; }
.chat-action__note { margin: 10px 0 0; overflow-wrap: anywhere; white-space: pre-line; }
.chat-action__note.is-problem { color: var(--chat-error); }
footer { display: flex; align-items: center; justify-content: flex-end; flex-wrap: wrap; gap: 6px; margin-top: 12px; }
footer small { flex: 1; min-width: 110px; color: var(--cqa-muted); }
footer .v-btn { letter-spacing: normal; }
@media (pointer: coarse) { footer .v-btn { height: 40px; } }
</style>
