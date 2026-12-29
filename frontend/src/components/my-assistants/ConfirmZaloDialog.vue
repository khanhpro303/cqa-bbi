<template>
  <v-dialog :model-value="!!chatId" max-width="480" persistent>
    <v-card>
      <v-card-title>{{ $t('ma_zalo_title') }}</v-card-title>
      <v-card-text>
        <div v-if="loading" class="text-center pa-4"><v-progress-circular indeterminate color="primary" /></div>
        <v-alert v-else-if="error" type="error" variant="tonal" density="compact" data-testid="zalo-error">{{ $t(error, { account }) }}</v-alert>
        <v-alert v-else-if="chat?.confirmed_at" type="success" variant="tonal" density="compact" data-testid="zalo-confirmed">{{ $t('ma_zalo_confirmed') }}</v-alert>
        <template v-else-if="chat">
          <p>{{ $t('ma_zalo_ask', { channel: chat.channel, account }) }}</p>
          <p class="mt-3 font-weight-bold">{{ $t('ma_zalo_warn') }}</p>
          <p class="mt-3 text-body-2 text-medium-emphasis">{{ $t('ma_zalo_effect') }}</p>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" data-testid="zalo-close" @click="$emit('close')">{{ $t(asking ? 'ma_zalo_not_mine' : 'at_close') }}</v-btn>
        <v-btn v-if="asking" color="primary" variant="flat" :loading="saving" data-testid="zalo-confirm" @click="confirm">{{ $t('ma_zalo_mine') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import api from '../../api'
import { useAuthStore } from '../../stores/auth'

// A Zalo account that messaged the bot for this person's assistants, which
// they confirm once as theirs. The bot sends the link to that chat only.
const props = defineProps<{ tenantId: string, chatId: string }>()
defineEmits<{ close: [] }>()

const auth = useAuthStore()
const account = computed(() => auth.user?.email || '')
const chat = ref<{ channel: string, confirmed_at: string | null } | null>(null)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const asking = computed(() => !!chat.value && !chat.value.confirmed_at && !error.value)

function path() { return `/tenants/${props.tenantId}/my-assistants/chats/${encodeURIComponent(props.chatId)}` }
function fail(e: any) { error.value = [403, 404].includes(e?.response?.status) ? 'ma_zalo_not_found' : 'ma_zalo_failed' }

watch(() => props.chatId, async id => {
  chat.value = null
  error.value = ''
  if (!id) return
  loading.value = true
  try {
    chat.value = (await api.get(path())).data
  } catch (e) {
    fail(e)
  } finally {
    loading.value = false
  }
}, { immediate: true })

async function confirm() {
  saving.value = true
  try {
    chat.value = (await api.post(`${path()}/confirm`)).data
  } catch (e) {
    fail(e)
  } finally {
    saving.value = false
  }
}
</script>
