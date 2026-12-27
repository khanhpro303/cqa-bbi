<!-- The chat on Telegram: the person makes a bot of their own, and it answers them alone. -->
<template>
  <div class="chat-telegram" data-testid="chat-telegram">
    <v-skeleton-loader v-if="!status && !failed" type="avatar, article" color="transparent" />
    <p v-else-if="!status" class="cqa-empty" role="alert">{{ t('apc_failed') }}<v-btn variant="tonal" size="small" @click="load">{{ t('apc_retry') }}</v-btn></p>

    <template v-else>
      <header>
        <img :src="TELEGRAM_LOGO_URL" alt="" width="56" height="56" />
        <h3>{{ bot?.paired ? bot.name : t('apc_tg_title') }}</h3>
        <p v-if="bot?.paired"><span class="cqa-pill" :class="bot.problem || !status.allowed ? 'is-warning' : 'is-success'">{{ t(bot.problem || !status.allowed ? 'apc_tg_paused' : 'apc_tg_on') }}</span></p>
        <p v-else>{{ t('apc_tg_text') }}</p>
      </header>

      <p v-if="!status.allowed" class="chat-telegram__alert" role="alert">{{ t('apc_err_telegram_not_allowed') }}</p>
      <p v-else-if="bot?.problem" class="chat-telegram__alert" role="alert">{{ t(`apc_tg_problem_${bot.problem}`) }}</p>

      <template v-if="bot?.paired">
        <dl>
          <div><dt>{{ t('apc_tg_bot') }}</dt><dd>@{{ bot.username }}</dd></div>
          <div><dt>{{ t('apc_tg_account') }}</dt><dd>{{ bot.account }}</dd></div>
        </dl>
        <v-btn color="primary" variant="flat" block :href="bot.link" target="_blank" rel="noopener noreferrer" append-icon="mdi-open-in-new" data-testid="telegram-open">{{ t('apc_tg_open') }}</v-btn>
        <section>
          <h4>{{ t('apc_tg_commands') }}</h4>
          <ul>
            <li v-for="command in ['moi', 'lichsu', 'dung', 'trogiup']" :key="command"><code>/{{ command }}</code>{{ t(`apc_tg_do_${command}`) }}</li>
          </ul>
        </section>
      </template>

      <ol v-else-if="status.allowed">
        <li :class="{ 'is-done': bot }">
          <i aria-hidden="true"><v-icon v-if="bot" size="16">mdi-check</v-icon><template v-else>1</template></i>
          <div>
            <h4>{{ t('apc_tg_make') }}</h4>
            <template v-if="!bot">
              <p>{{ t('apc_tg_make_text') }}</p>
              <v-btn variant="tonal" size="small" href="https://t.me/BotFather" target="_blank" rel="noopener noreferrer" append-icon="mdi-open-in-new" data-testid="telegram-botfather">{{ t('apc_tg_make_open') }}</v-btn>
            </template>
          </div>
        </li>
        <li :class="{ 'is-done': bot }">
          <i aria-hidden="true"><v-icon v-if="bot" size="16">mdi-check</v-icon><template v-else>2</template></i>
          <div>
            <h4>{{ t('apc_tg_token') }}</h4>
            <p v-if="bot">{{ bot.name }} · @{{ bot.username }}</p>
            <form v-else @submit.prevent="connect">
              <!-- The bot answers to whoever has this: it is not shown, nor kept by the browser. -->
              <v-text-field v-model="token" type="password" name="telegram-bot-token" :label="t('apc_tg_token_label')" placeholder="123456789:AA…" density="compact" variant="outlined" hide-details autocomplete="off" spellcheck="false" data-testid="telegram-token" />
              <v-btn type="submit" color="primary" variant="flat" :loading="working" :disabled="!token.trim()" data-testid="telegram-connect">{{ t('apc_tg_connect') }}</v-btn>
            </form>
          </div>
        </li>
        <li :class="{ 'is-next': !bot }">
          <i aria-hidden="true">3</i>
          <div>
            <h4>{{ t('apc_tg_start') }}</h4>
            <template v-if="bot && !late">
              <p>{{ t('apc_tg_start_text') }}</p>
              <v-btn color="primary" variant="flat" block :href="bot.link" target="_blank" rel="noopener noreferrer" append-icon="mdi-open-in-new" data-testid="telegram-start">{{ t('apc_tg_start_open', { bot: `@${bot.username}` }) }}</v-btn>
              <p class="chat-telegram__wait" role="status"><span class="cqa-pill is-info is-live">{{ t('apc_tg_waiting') }}</span></p>
            </template>
            <template v-else-if="bot">
              <p>{{ t('apc_tg_late') }}</p>
              <v-btn variant="tonal" size="small" :loading="working" data-testid="telegram-renew" @click="change(chat.renewTelegram)">{{ t('apc_tg_renew') }}</v-btn>
            </template>
          </div>
        </li>
      </ol>

      <p v-if="problem" class="chat-telegram__problem" role="alert"><v-icon size="16" aria-hidden="true">mdi-alert-circle-outline</v-icon>{{ chatError(problem, { t, te }) }}</p>
      <p class="chat-telegram__note"><v-icon size="14" aria-hidden="true">mdi-lock-outline</v-icon>{{ t('apc_tg_private') }}</p>

      <div v-if="bot" class="chat-telegram__end">
        <template v-if="ending">
          <p>{{ t('apc_tg_end_ask') }}</p>
          <v-btn variant="text" size="small" @click="ending = false">{{ t('apc_cancel') }}</v-btn>
          <v-btn color="error" variant="flat" size="small" :loading="working" data-testid="telegram-end-confirm" @click="end">{{ t('apc_tg_end') }}</v-btn>
        </template>
        <v-btn v-else variant="text" size="small" color="error" data-testid="telegram-end" @click="ending = true">{{ t('apc_tg_end') }}</v-btn>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { chatErrorCode, useAppChatStore } from '../../stores/appChat'
import { TELEGRAM_LOGO_URL } from '../../utils/notificationProvider'
import type { TelegramStatus } from './types'
import { chatError } from './words'

const { t, te } = useI18n()
const chat = useAppChatStore()

const status = ref<TelegramStatus | null>(null)
const bot = computed(() => status.value?.bot)
const failed = ref(false)
const working = ref(false)
const problem = ref('')
const token = ref('')
const ending = ref(false)

const now = ref(Date.now())
/** The link was not opened in time. */
const late = computed(() => !!bot.value && !bot.value.paired && (!bot.value.until || Date.parse(bot.value.until) <= now.value))

async function load() {
  failed.value = false
  try { status.value = await chat.telegramStatus() } catch { failed.value = true }
}
void load()

async function change(act: () => Promise<TelegramStatus>) {
  if (working.value) return
  working.value = true
  problem.value = ''
  try {
    status.value = await act()
    token.value = ''
    now.value = Date.now()
  } catch (error) { problem.value = chatErrorCode(error) } finally { working.value = false }
}
const connect = () => (token.value.trim() ? change(() => chat.connectTelegram(token.value)) : undefined)
async function end() {
  await change(chat.disconnectTelegram)
  ending.value = false
}

// The bot is opened elsewhere: look until it was.
const timer = setInterval(async () => {
  now.value = Date.now()
  if (!bot.value || bot.value.paired || late.value || working.value || document.hidden) return
  try {
    const seen = await chat.telegramStatus()
    if (!working.value) status.value = seen
  } catch { /* Asked again soon. */ }
}, 3000)
onBeforeUnmount(() => clearInterval(timer))
</script>

<style scoped>
.chat-telegram { display: flex; flex: 1; flex-direction: column; gap: 16px; min-height: 0; padding: 22px 18px 18px; overflow-y: auto; overscroll-behavior: contain; font-size: 0.9063rem; }
.chat-telegram > * { flex: none; }
p, h3, h4 { margin: 0; }
header { display: grid; justify-items: center; gap: 6px; text-align: center; }
header img { margin-bottom: 6px; border-radius: 50%; box-shadow: 0 10px 28px -8px rgba(42, 171, 238, 0.65); }
h3 { font-size: 1.125rem; font-weight: 650; line-height: 1.35; overflow-wrap: anywhere; }
header p { max-width: 42ch; color: var(--cqa-muted); font-size: 0.875rem; }
h4 { font-size: 0.9063rem; font-weight: 650; }

ol { display: grid; margin: 4px 0 0; padding: 0; list-style: none; }
ol > li { position: relative; display: grid; grid-template-columns: 28px 1fr; gap: 12px; padding-bottom: 20px; }
ol > li:last-child { padding-bottom: 0; }
/* The line from one step to the next. */
ol > li:not(:last-child)::before { position: absolute; top: 32px; bottom: 4px; left: 13px; width: 2px; border-radius: 1px; background: var(--cqa-line); content: ''; }
ol i { display: grid; place-items: center; width: 28px; height: 28px; border-radius: 50%; background: rgba(var(--v-theme-primary), 0.12); color: var(--chat-link); font-size: 0.8125rem; font-style: normal; font-weight: 650; }
.is-done i { background: rgba(var(--v-theme-success), 0.16); color: rgb(var(--v-theme-success)); }
.is-next { opacity: 0.55; }
ol > li > div { display: grid; justify-items: start; gap: 8px; min-width: 0; padding-top: 3px; }
ol p { color: var(--cqa-muted); font-size: 0.875rem; overflow-wrap: anywhere; }
form { display: flex; flex-wrap: wrap; gap: 8px; width: 100%; }
form .v-text-field { flex: 1 1 180px; }
form .v-btn { height: 40px; }

dl { display: grid; gap: 1px; margin: 0; overflow: hidden; border: 1px solid var(--cqa-line); border-radius: 14px; background: var(--cqa-line); }
dl > div { display: flex; justify-content: space-between; gap: 16px; padding: 11px 14px; background: rgb(var(--v-theme-surface)); }
dt { flex: none; color: var(--cqa-muted); }
dd { min-width: 0; margin: 0; font-weight: 600; text-align: end; overflow-wrap: anywhere; }
section { display: grid; gap: 8px; }
ul { display: grid; gap: 8px; margin: 0; padding: 0; list-style: none; }
ul li { display: flex; align-items: baseline; gap: 10px; color: var(--cqa-muted); font-size: 0.875rem; }
code { min-width: 82px; padding: 2px 8px; border-radius: 8px; background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); font-size: 0.8125rem; }

.chat-telegram__alert { padding: 10px 14px; border-radius: 12px; background: rgba(var(--v-theme-warning), 0.14); }
.chat-telegram__problem { display: flex; align-items: flex-start; gap: 6px; color: var(--chat-error); font-size: 0.8438rem; }
.chat-telegram__problem .v-icon { margin-top: 2px; }
.chat-telegram__note { display: flex; align-items: flex-start; gap: 6px; margin-top: auto; padding-top: 6px; color: var(--cqa-muted); font-size: 0.75rem; }
.chat-telegram__note .v-icon { margin-top: 1px; }
.chat-telegram__end { display: flex; align-items: center; justify-content: flex-end; flex-wrap: wrap; gap: 6px; }
.chat-telegram__end p { flex: 1 1 180px; font-size: 0.8438rem; }
.v-btn { letter-spacing: normal; }
@media (pointer: coarse) { .v-btn { min-height: 40px; } }
</style>
