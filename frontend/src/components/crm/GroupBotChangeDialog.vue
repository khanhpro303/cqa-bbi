<script setup lang="ts">
// Hands a CRM group to another of the workspace's Zalo accounts in it. What
// stops or needs a look is shown before anything changes.
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import GroupBotPicker from './GroupBotPicker.vue'
import { onlyBot, type GroupBot } from './groupBots'

const props = defineProps<{
  tenantId: string
  group: { id: string; name: string; channel_id: string; channel?: { name?: string } }
  bots: GroupBot[]
}>()
const open = defineModel<boolean>({ required: true })
const emit = defineEmits<{ changed: [bot: string] }>()

interface Preview {
  unknown_staff: string[]
  campaigns: string[]
  jobs: string[]
  hidden_jobs: number // the person may not see their names
  open_orders: number
  open_works: number
  unconfirmed: boolean
}

const { t } = useI18n()
const chosen = ref('')
const preview = ref<Preview | null>(null)
const error = ref('')
const saving = ref(false)

// A group goes only to an account that is surely in it now.
const choices = computed(() => props.bots.map(bot => bot.channel_id === props.group.channel_id ? bot :
  { ...bot, can_serve: bot.can_serve && bot.status === 'ready' }))
const others = computed(() => choices.value.filter(bot => bot.channel_id !== props.group.channel_id))
const able = computed(() => others.value.some(bot => bot.channel_id === chosen.value && bot.can_serve))
const request = computed(() => ({ channel_id: chosen.value, from_channel_id: props.group.channel_id }))
const nameOf = (id: string) => props.bots.find(bot => bot.channel_id === id)?.channel_name || ''
const effects = computed(() => {
  const found = preview.value
  if (!found) return []
  const from = props.group.channel?.name || ''
  const to = nameOf(chosen.value)
  return [
    found.unknown_staff.length && t('crm_bot_change_staff', { bot: to, names: found.unknown_staff.join(', ') }),
    found.unconfirmed && t('crm_bot_change_unconfirmed', { bot: to }),
    found.campaigns.length && t('crm_bot_change_campaigns', { bot: from, names: found.campaigns.join(', ') }),
    found.jobs.length && t('crm_bot_change_jobs', { names: found.jobs.join(', ') }),
    found.hidden_jobs && t('crm_bot_change_hidden_jobs', { count: found.hidden_jobs }),
    found.open_orders && t('crm_bot_change_orders', { count: found.open_orders }),
    found.open_works && t('crm_bot_change_works', { count: found.open_works }),
  ].filter((text): text is string => !!text)
})

function message(err: any) {
  return err?.response?.data?.details || t('crm_bot_change_failed')
}

watch(() => open.value && props.group.id, shown => {
  if (shown) chosen.value = onlyBot(others.value)
}, { immediate: true })

// Checked again whenever the page reads the group again: a colleague may have
// changed the bot, even back and forth.
watch([open, chosen, able, () => props.group], async ([shown, , ready], _, onCleanup) => {
  preview.value = null
  error.value = ''
  if (!shown || !ready) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const { data } = await api.get<Preview>(`/tenants/${props.tenantId}/crm/groups/${props.group.id}/bot-change`, {
      params: request.value, signal: controller.signal,
    })
    if (!controller.signal.aborted) preview.value = data
  } catch (err) {
    if (!controller.signal.aborted) error.value = message(err)
  }
}, { immediate: true })

async function save() {
  saving.value = true
  error.value = ''
  try {
    const { data } = await api.put<{ channel_name: string }>(
      `/tenants/${props.tenantId}/crm/groups/${props.group.id}/bot`, request.value)
    open.value = false
    emit('changed', data.channel_name)
  } catch (err) {
    error.value = message(err)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="560" scrollable :persistent="saving" aria-labelledby="crm-bot-change-title">
    <v-card class="cqa-dialog" data-testid="crm-bot-change">
      <v-card-title id="crm-bot-change-title">
        <v-icon>mdi-swap-horizontal</v-icon>
        <span>{{ t('crm_bot_change_title') }} <span class="text-primary">{{ group.name }}</span></span>
      </v-card-title>
      <v-card-text>
        <GroupBotPicker v-model="chosen" :bots="choices" :tenant-id="tenantId" :current="group.channel_id" />
        <p v-if="!others.some(bot => bot.can_serve)" class="mt-3 mb-0">{{ t('crm_bot_change_only') }}</p>
        <p v-if="able && !preview && !error" class="mt-4 mb-0" role="status">{{ t('crm_bot_change_checking') }}</p>
        <div v-if="preview" class="mt-4" data-testid="crm-bot-change-effects">
          <p class="mb-0">{{ t('crm_bot_change_kept') }}</p>
          <v-alert v-if="effects.length" type="warning" variant="tonal" density="compact" class="mt-3">
            <ul class="ps-4 text-high-emphasis"><li v-for="effect in effects" :key="effect">{{ effect }}</li></ul>
          </v-alert>
        </div>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-4">{{ error }}</v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="open = false">{{ t('crm_bot_change_cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="!preview || saving" data-testid="crm-bot-change-submit" @click="save">
          {{ chosen ? t('crm_bot_change_submit', { bot: nameOf(chosen) }) : t('crm_bot_change') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
