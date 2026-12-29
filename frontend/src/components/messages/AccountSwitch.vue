<!--
  Whose Zalo the words go out with, and the way to the person's other ones that are in
  the same group. Each of them has a conversation of its own: choosing one leads there.
-->
<template>
  <v-menu v-if="accounts.length > 1 || (accounts.length && !shut)" location="top start">
    <template #activator="{ props: menu }">
      <button v-bind="menu" type="button" class="account" :class="{ 'is-shut': shut }" :title="t('msg_account_change')" data-testid="account-switch">
        <img :src="ZALO_LOGO_URL" alt="" width="14" height="14"><span>{{ shut ? t('msg_account_other') : label }}</span><v-icon size="14" aria-hidden="true">mdi-chevron-down</v-icon>
      </button>
    </template>
    <v-list density="compact" :aria-label="t('msg_account_change')">
      <v-list-item v-for="account in accounts" :key="account.conversation_id" :title="nameOf(account)" :subtitle="account.sender_name" data-testid="account-option" @click="emit('pick', account.conversation_id)">
        <template #prepend><img class="account-logo" :src="ZALO_LOGO_URL" alt="" width="22" height="22"></template>
      </v-list-item>
    </v-list>
  </v-menu>
  <button v-else-if="accounts[0]" type="button" class="account is-shut" :title="accounts[0].sender_name" data-testid="account-switch" @click="emit('pick', accounts[0].conversation_id)">
    <img :src="ZALO_LOGO_URL" alt="" width="14" height="14"><span>{{ t('msg_account_with', { account: nameOf(accounts[0]) }) }}</span>
  </button>
  <span v-else class="account is-only" data-testid="account-label"><img :src="ZALO_LOGO_URL" alt="" width="14" height="14"><span>{{ label }}</span></span>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { OtherAccount } from '../../stores/conversations'
import { ZALO_LOGO_URL, zaloAccountLabel } from '../../utils/channel'

defineProps<{
  accounts: OtherAccount[]
  /** Whose account this one is. */
  label?: string
  /** Nothing can be written with this one: the others are the way out. */
  shut?: boolean
}>()
const emit = defineEmits<{ pick: [conversationId: string] }>()
const { t } = useI18n()
const nameOf = (account: OtherAccount) => zaloAccountLabel(account.account, '', t)
</script>

<style scoped>
.account { display: inline-flex; flex: none; align-items: center; gap: 5px; min-block-size: 24px; max-inline-size: 60%; padding: 2px 8px; border: 0; border-radius: 12px; background: var(--cqa-tint); color: rgb(var(--v-theme-on-surface)); font: inherit; font-weight: 600; }
.account span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.account img { flex: none; border-radius: 3px; }
button.account { cursor: pointer; transition: background-color 0.2s ease; }
button.account:hover { background: rgba(var(--v-theme-on-surface), 0.1); }
button.account:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 2px; }
.account.is-shut { max-inline-size: none; margin-inline-start: auto; }
.account-logo { margin-inline-end: 12px; border-radius: 5px; }
@media (pointer: coarse) { button.account { min-block-size: 40px; border-radius: 20px; } }
@media (prefers-reduced-motion: reduce) { button.account { transition: none; } }
</style>
