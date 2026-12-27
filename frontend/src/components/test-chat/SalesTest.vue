<!--
  Trying a Sales agent: the tester is the customer in this chat, and the person in
  charge in a second one. That one opens by itself when the bot asks, with the question
  arriving in it as it would on their Zalo; the answer then goes back to the customer.
-->
<template>
  <div class="sales-test">
    <SalesSetup v-if="!state" :tenant-id="tenantId" :test="test" />

    <template v-else>
      <div class="role-bar">
        <div v-if="!roomy && managerLog.length" class="role-switch" role="group" :aria-label="t('tc_roles')">
          <button type="button" :aria-pressed="side === 'customer'" @click="show('customer')">{{ t('tc_role_customer') }}</button>
          <button type="button" :aria-pressed="side === 'manager'" data-testid="tc-to-manager" @click="show('manager')">
            {{ t('tc_role_manager') }}<span v-if="unread" class="role-new">{{ unread }}</span>
          </button>
        </div>
        <p v-else class="role-name"><v-icon size="18" aria-hidden="true">mdi-account-outline</v-icon><span>{{ $t('sc_customer_side') }}: {{ state.mission.customer_code }} {{ state.mission.customer_name }}</span></p>
        <button type="button" class="role-tool" :aria-expanded="details" data-testid="sc-details" @click="details = !details">
          <span class="cqa-state" :style="{ '--tone': `var(--v-theme-${statusColor})` }" data-testid="sc-status">{{ statusText }}</span>
          <v-icon size="18" aria-hidden="true">{{ details ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
          <span class="d-sr-only">{{ $t('sc_state_title') }}</span>
        </button>
        <v-btn icon="mdi-restart" variant="text" size="small" :aria-label="$t('sc_end')" :title="$t('sc_end')" data-testid="sc-end" @click="test.end()" />
      </div>

      <div v-if="details" class="sales-details">
        <h3>{{ $t('sc_state_title') }}</h3>
        <p class="sales-who">{{ $t('sc_customer_side') }}: {{ state.mission.customer_code }} {{ state.mission.customer_name }}</p>
        <div v-if="liveGrant" class="sales-grant" data-testid="sc-live-grant">
          <p :class="{ 'text-warning': !grantUsable(liveGrant) }"><v-icon size="16" aria-hidden="true">{{ grantIcon(liveGrant) }}</v-icon>{{ grantText(liveGrant) }}</p>
          <p v-if="preloaded.length" data-testid="sc-preloaded"><v-icon size="16" aria-hidden="true">mdi-account-search-outline</v-icon>{{ $t('sc_preloaded', { list: preloaded.map(toolName).join(', ') }) }}</p>
        </div>
        <SalesMissionState :state="state" />
        <p v-if="usage" class="sales-cost">{{ $t('sc_cost', { cost: usage.cost_usd.toFixed(4), model: usage.model || '—' }) }}</p>
      </div>

      <div v-show="roomy || side === 'customer'" class="sales-chat" data-testid="sc-chat">
        <TestPhone
          ref="customer" v-model="input" testid="sc" :platform="skin" :title="groupName || agentName" :bot-name="agentName" :group="!!groupName"
          :subtitle="groupName ? t('tc_in_group', { name: agentName }) : t('tc_online')" :lines="messages" :typing="typing === 'customer'"
          :placeholder="t(skin === 'messenger' ? 'tc_write_messenger' : 'tc_write_zalo', { name: groupName || agentName })"
          :busy="busy" :error="chatError" :hint="state.mission.status === 'awaiting_confirm' ? t('sc_hint_confirm') : ''"
          @send="test.send()"
        >
          <template #empty>
            <p class="phone-empty">{{ $t('sc_chat_empty') }}</p>
            <v-btn variant="tonal" color="primary" size="small" class="text-none" prepend-icon="mdi-message-arrow-right-outline" :loading="opening" data-testid="sc-open-now" @click="test.openFirst()">{{ $t('sc_open_now') }}</v-btn>
          </template>
        </TestPhone>

        <!-- With no room beside it, the message comes the way a phone tells of one. -->
        <div role="status"><Transition name="push">
          <button v-if="!roomy && pushed && pushing" type="button" class="phone-push" data-testid="tc-push" @click="show('manager')">
            <ChannelAvatar channel-type="zalo_oa" size="36" class="phone-push__app" aria-hidden="true" />
            <span class="phone-push__text">
              <small>Zalo · {{ t('tc_role_manager') }}</small>
              <strong>{{ pushed.label }}</strong>
              <span>{{ pushed.text }}</span>
            </span>
          </button>
        </Transition></div>
      </div>

      <Transition name="beside" :css="roomy">
        <aside v-if="roomy ? managerOpen && store.visible : side === 'manager'" class="manager-chat" :class="{ 'is-beside': roomy }" :aria-label="$t('sc_manager_side')" data-testid="sc-manager">
          <div v-if="roomy" class="manager-bar">
            <v-icon size="18" aria-hidden="true">mdi-account-tie-outline</v-icon>
            <span>{{ $t('sc_manager_side') }}</span>
            <v-btn icon="mdi-minus" variant="text" size="x-small" :aria-label="t('tc_manager_fold')" :title="t('tc_manager_fold')" @click="managerOpen = false" />
          </div>
          <!-- The person in charge is asked over Zalo, whatever app the customer writes from. -->
          <TestPhone
            ref="manager" v-model="answerText" testid="sc-answer" platform="zalo" :title="agentName" :subtitle="t('tc_manager_zalo')" provider="zalo_oa" :lines="managerLog" :typing="typing === 'manager'"
            :placeholder="pendingQuestion ? $t('sc_answer_placeholder') : t('tc_manager_wait')" :closed="!pendingQuestion" :busy="busy" :error="answerError"
            :hint="pendingQuestion ? $t('sc_waiting_question', { code: pendingQuestion.code }) : ''" @send="test.answer()"
          >
            <template #empty><p class="phone-empty">{{ $t('sc_no_question') }}</p></template>
          </TestPhone>
        </aside>
      </Transition>
      <Transition name="head">
        <button v-if="roomy && !managerOpen && store.visible" type="button" class="manager-head" :aria-label="unread ? t('tc_manager_open_new', { n: unread }) : t('tc_manager_open')" :title="t('tc_manager_open')" data-testid="tc-manager-head" @click="show('manager')">
          <v-icon size="24">mdi-account-tie-outline</v-icon><span v-if="unread" class="role-new">{{ unread }}</span>
        </button>
      </Transition>
      <span v-if="flight && roomy" :key="flight" class="flight" :class="`is-${flight}`" aria-hidden="true"><v-icon size="16">mdi-message-text</v-icon></span>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onActivated, onBeforeUnmount, onDeactivated, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useTestChatStore, type TestSkin } from '../../stores/testChat'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import SalesMissionState from './SalesMissionState.vue'
import SalesSetup from './SalesSetup.vue'
import TestPhone from './TestPhone.vue'
import { useGrantWords } from './grantWords'
import { useSalesConsole } from './useSalesConsole'

const props = defineProps<{
  tenantId: string
  skin: TestSkin
  /** The page leaves room for a second chat beside the panel. */
  roomy: boolean
}>()
const { t, te } = useI18n()
const store = useTestChatStore()
const { grantText, grantIcon, grantUsable, toolName } = useGrantWords()

const test = useSalesConsole(props.tenantId, t)
const { state, messages, managerLog, input, answerText, opening, busy, chatError, answerError, usage, typing, flight, agentName, pendingQuestion, playGroupId, liveGrant, preloaded } = test

const statusText = computed(() => {
  const key = `sm_status_${state.value?.mission.status}`
  return te(key) ? t(key) : state.value?.mission.status ?? ''
})
const statusColor = computed(() => ({ active: 'primary', awaiting_confirm: 'info', won: 'success', needs_manager: 'warning' } as Record<string, string>)[state.value?.mission.status ?? ''] || 'on-surface')
const groupName = computed(() => (playGroupId.value && liveGrant.value ? liveGrant.value.name || t('sc_role_group', { name: playGroupId.value }) : ''))
const details = ref(false)

// ---------- The chat of the person in charge ----------
const customer = useTemplateRef('customer')
const manager = useTemplateRef('manager')
/** Beside the panel, when there is room. */
const managerOpen = ref(false)
/** Which of the two is on screen, when there is not. */
const side = ref<'customer' | 'manager'>('customer')
const read = ref(0)
const incoming = computed(() => managerLog.value.filter(line => line.from === 'bot').length)
const unread = computed(() => Math.max(0, incoming.value - read.value))
const pushed = computed(() => (unread.value ? managerLog.value.filter(line => line.from === 'bot').at(-1) : undefined))
const reading = computed(() => store.visible && (props.roomy ? managerOpen.value : side.value === 'manager'))
watch([reading, incoming], ([open, count]) => { if (open) read.value = count })
/** The push message leaves after a while, as on a phone; the count beside the role stays. */
const pushing = ref(false)
watch(() => pushed.value?.id, (id, _, onCleanup) => {
  pushing.value = !!id
  const timer = setTimeout(() => { pushing.value = false }, 8000)
  onCleanup(() => clearTimeout(timer))
})

const touch = () => window.matchMedia?.('(pointer: coarse)').matches
function show(who: 'customer' | 'manager') {
  side.value = who
  if (who === 'manager') managerOpen.value = true
  if (!touch()) void nextTick(() => (who === 'manager' ? manager : customer).value?.focus())
}
// The question is on its way: its window opens to receive it.
watch(flight, now => {
  if (now === 'out') managerOpen.value = true
})
// On one screen, go back with the answer to see what the customer got, or why nothing.
watch(() => [flight.value === 'back', messages.value.length], ([back, count], [, before]) => {
  if (back || count! > before!) side.value = 'customer'
})
/** The page beside the panel stays in use: only a person already in the panel is moved within it. */
const here = () => document.activeElement === document.body || !!document.activeElement?.closest('.test-chat')
watch(() => !!pendingQuestion.value, async asked => {
  if (touch() || !props.roomy || !here()) return
  await nextTick()
  // The turn of the other one, unless the tester is in the middle of a message.
  if (asked && !input.value) manager.value?.focus()
  else if (!asked && state.value) customer.value?.focus()
})
watch(() => state.value?.mission.id, id => {
  managerOpen.value = details.value = false
  side.value = 'customer'
  read.value = 0
  if (id && !touch()) void nextTick(() => customer.value?.focus())
})

// ---------- Room for others ----------
const onScreen = ref(true)
watch(() => onScreen.value && store.visible && props.roomy && managerOpen.value, value => { store.beside = value })
onActivated(() => { onScreen.value = true })
onDeactivated(() => { onScreen.value = false })
onBeforeUnmount(() => { store.beside = false })

onMounted(test.loadOptions)
watch(() => store.asked, () => { if (!state.value) void test.loadOptions() })

defineExpose({ test })
</script>

<style scoped>
.sales-test { display: flex; flex: 1 1 0; flex-direction: column; min-height: 0; }
.role-bar { display: flex; flex: none; align-items: center; gap: 6px; min-height: 44px; padding: 4px 6px 4px 14px; border-bottom: 1px solid var(--cqa-line); }
.role-name { display: flex; flex: 1; align-items: center; gap: 6px; min-width: 0; margin: 0; font-size: 0.8125rem; font-weight: 600; }
.role-name span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.role-switch { display: flex; flex: 1; gap: 2px; min-width: 0; padding: 3px; border-radius: 10px; background: var(--cqa-tint); }
.role-switch button { flex: 1; min-height: 32px; padding: 0 8px; border: 0; border-radius: 8px; background: none; color: var(--cqa-muted); font: inherit; font-size: 0.8125rem; font-weight: 600; cursor: pointer; }
.role-switch button[aria-pressed='true'] { background: rgb(var(--v-theme-surface)); color: inherit; box-shadow: 0 1px 3px rgba(15, 23, 42, 0.16); }
.v-theme--dark .role-switch button[aria-pressed='true'] { background: rgba(255, 255, 255, 0.14); }
.role-tool { display: inline-flex; flex: none; align-items: center; gap: 2px; min-height: 32px; padding: 0 6px 0 10px; border: 0; border-radius: 8px; background: none; color: inherit; font: inherit; font-size: 0.8125rem; font-weight: 600; cursor: pointer; }
.role-tool:hover { background: var(--cqa-tint); }
:is(.role-switch button, .role-tool, .phone-push, .manager-head):focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.role-new { display: inline-grid; place-items: center; min-width: 18px; height: 18px; margin-inline-start: 6px; padding-inline: 5px; border-radius: 9px; background: rgb(var(--v-theme-error)); color: rgb(var(--v-theme-on-error)); font-size: 0.6875rem; font-weight: 700; }

.sales-details { flex: 0 1 auto; max-height: 55%; padding: 12px 16px; overflow-y: auto; border-bottom: 1px solid var(--cqa-line); background: var(--cqa-tint); }
.sales-details h3 { margin: 0 0 8px; font-size: 0.875rem; font-weight: 650; }
.sales-who { margin: 0 0 8px; font-size: 0.8125rem; font-weight: 600; }
.sales-grant p { display: flex; align-items: flex-start; gap: 6px; margin: 0 0 8px; font-size: 0.8125rem; line-height: 1.45; }
.sales-grant .v-icon { flex: none; margin-top: 1px; }
.sales-cost { margin: 8px 0 0; color: var(--cqa-muted); font-size: 0.75rem; }

.sales-chat { position: relative; display: flex; flex: 1 1 0; flex-direction: column; min-height: 0; }
.phone-empty { max-width: 300px; margin: 0; font-size: 0.875rem; line-height: 1.5; text-align: center; }

/* ---------- The second chat ---------- */
.manager-chat { display: flex; flex: 1 1 0; flex-direction: column; min-height: 0; }
.manager-chat.is-beside {
  position: absolute; top: 50%; right: calc(100% + 16px); z-index: 1; width: 372px; height: min(620px, 100% - 48px); overflow: hidden; translate: 0 -50%;
  border: 1px solid var(--cqa-line); border-radius: 20px; background: rgb(var(--v-theme-surface)); box-shadow: 0 2px 8px rgba(15, 23, 42, 0.12), 0 32px 64px -20px rgba(15, 23, 42, 0.5);
}
.manager-bar { display: flex; flex: none; align-items: center; gap: 8px; min-height: 40px; padding: 4px 8px 4px 14px; font-size: 0.8125rem; font-weight: 650; }
.manager-bar span { flex: 1; min-width: 0; }
.manager-head {
  position: absolute; top: 132px; right: calc(100% + 14px); z-index: 1; display: grid; place-items: center; width: 52px; height: 52px; border: 0; border-radius: 50%; cursor: pointer;
  background: linear-gradient(135deg, #0062e6, #0a56c9); color: #fff; box-shadow: 0 10px 24px -8px rgba(0, 70, 170, 0.7);
}
.manager-head .role-new { position: absolute; top: -3px; right: -3px; box-shadow: 0 0 0 2px rgb(var(--v-theme-background)); }

.phone-push {
  position: absolute; inset: 64px 8px auto; z-index: 3; display: flex; align-items: flex-start; gap: 12px; padding: 12px; border: 1px solid var(--cqa-line); border-radius: 18px; cursor: pointer;
  background: color-mix(in srgb, rgb(var(--v-theme-surface)) 92%, transparent); backdrop-filter: blur(14px); color: inherit; font: inherit; text-align: start; box-shadow: 0 18px 40px -14px rgba(15, 23, 42, 0.5);
}
.phone-push__app { flex: none; }
.phone-push__text { display: grid; min-width: 0; font-size: 0.875rem; line-height: 1.4; }
.phone-push__text small { color: var(--cqa-muted); font-size: 0.75rem; }
.phone-push__text strong { font-weight: 650; }
.phone-push__text > span { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow-wrap: anywhere; }

@media (pointer: coarse) {
  .role-switch button, .role-tool { min-height: 40px; }
  .role-bar > .v-btn, .manager-bar .v-btn { width: 44px; height: 44px; }
}

/* A message crossing from one chat to the other. */
.flight {
  position: absolute; bottom: 30%; left: 0; z-index: 4; display: grid; place-items: center; width: 34px; height: 34px; border-radius: 50% 50% 50% 8px; pointer-events: none;
  background: linear-gradient(135deg, #0062e6, #0a56c9); color: #fff; box-shadow: 0 0 0 6px rgba(0, 98, 230, 0.18), 0 10px 24px -6px rgba(0, 70, 170, 0.7); opacity: 0;
}
@media (prefers-reduced-motion: no-preference) {
  .flight.is-out { animation: fly-out 0.65s cubic-bezier(0.45, 0, 0.2, 1); }
  .flight.is-back { animation: fly-back 0.65s cubic-bezier(0.45, 0, 0.2, 1); }
  .beside-enter-active { transition: opacity 0.25s ease, transform 0.5s cubic-bezier(0.2, 1.25, 0.35, 1); transform-origin: 100% 60%; }
  .beside-leave-active { transition: opacity 0.18s ease, transform 0.2s ease; transform-origin: 100% 20%; }
  .beside-enter-from { opacity: 0; transform: translateX(120px) scale(0.6); }
  .beside-leave-to { opacity: 0; transform: translateX(60px) scale(0.7); }
  .push-enter-active { transition: opacity 0.2s ease, transform 0.45s cubic-bezier(0.2, 1.2, 0.35, 1); }
  .push-leave-active { transition: opacity 0.15s ease, transform 0.2s ease; }
  .push-enter-from, .push-leave-to { opacity: 0; transform: translateY(-60%); }
  .head-enter-active, .head-leave-active { transition: opacity 0.2s ease, scale 0.25s cubic-bezier(0.2, 1.3, 0.35, 1); }
  .head-enter-from, .head-leave-to { opacity: 0; scale: 0.5; }
}
@keyframes fly-out { 0% { opacity: 0; transform: translate(180px, 40px) scale(0.6); } 20% { opacity: 1; } 55% { transform: translate(-20px, -50px) scale(1.15); } 85% { opacity: 1; } 100% { opacity: 0; transform: translate(-230px, 10px) scale(0.7); } }
@keyframes fly-back { 0% { opacity: 0; transform: translate(-230px, 10px) scale(0.6); } 20% { opacity: 1; } 55% { transform: translate(-20px, -50px) scale(1.15); } 85% { opacity: 1; } 100% { opacity: 0; transform: translate(150px, 20px) scale(0.7); } }
</style>
