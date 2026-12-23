<template>
  <!-- Asked before AI Agents is turned on or off, on every page that has the
       switch: it names the channels whose bot starts or stops with it. -->
  <v-dialog :model-value="modelValue" max-width="520" @update:model-value="v => emit('update:modelValue', v)">
    <v-card class="cqa-dialog" data-testid="agent-switch-dialog">
      <v-card-title>
        <v-icon :color="turnOn ? 'success' : 'error'">{{ turnOn ? 'mdi-account-network' : 'mdi-account-network-outline' }}</v-icon>
        {{ $t(turnOn ? 'ag_switch_confirm_on_title' : 'ag_switch_confirm_off_title') }}
      </v-card-title>
      <v-card-text>
        <p>{{ $t(turnOn ? 'ag_switch_confirm_on' : 'ag_switch_confirm_off') }}</p>
        <p v-if="turnOn && firstTime" class="mt-2">{{ $t('ag_switch_confirm_first') }}</p>
        <div class="mt-3" data-testid="agent-switch-channels">
          <div v-if="channels.length" class="font-weight-medium mb-1">
            {{ $t(turnOn ? 'ag_switch_channels_on' : 'ag_switch_channels_off') }}
          </div>
          <div v-if="channels.length" class="d-flex flex-wrap ga-1">
            <v-chip v-for="channel in channels" :key="channel.id" size="small" variant="tonal">
              <ChannelLabel :channel-id="channel.id" :channel-type="channel.channel_type" :name="channel.name">
                {{ channel.bot === 'internbot' ? `${channel.name} (Internbot)` : channel.name }}
              </ChannelLabel>
            </v-chip>
          </div>
          <span v-else-if="chatbotStore.isLoading(tenantId)" class="text-body-2 text-medium-emphasis">{{ $t('loading') }}</span>
          <span v-else class="text-body-2 text-medium-emphasis">
            {{ $t(chatbotStore.hasError(tenantId) ? 'ag_switch_channels_failed' : 'ag_switch_channels_none') }}
          </span>
        </div>
        <v-alert v-if="turnOn && silentTeams.length" type="warning" variant="tonal" density="compact" class="mt-3">
          {{ $t('ag_switch_confirm_silent', { teams: silentTeams.join(', ') }) }}
        </v-alert>
      </v-card-text>
      <v-card-actions class="justify-end">
        <v-btn variant="outlined" @click="emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn>
        <v-btn :color="turnOn ? 'success' : 'error'" variant="flat" :loading="busy" data-testid="agent-switch-confirm" @click="emit('confirm')">
          {{ $t(turnOn ? 'ag_switch_confirm_on_button' : 'ag_switch_confirm_off_button') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useChatbotStore } from '../../stores/chatbot'
import ChannelLabel from '../channels/ChannelLabel.vue'

const props = withDefaults(defineProps<{
  modelValue: boolean
  tenantId: string
  turnOn: boolean
  busy?: boolean
  firstTime?: boolean
  silentTeams?: string[]
}>(), { busy: false, firstTime: false, silentTeams: () => [] })

const emit = defineEmits<{ 'update:modelValue': [value: boolean]; confirm: [] }>()

const chatbotStore = useChatbotStore()
const channels = computed(() => chatbotStore.botChannels(props.tenantId))

// Channel switches may have changed on another page since the last load.
watch(() => props.modelValue, (open) => {
  if (open) void chatbotStore.fetchStatus(props.tenantId)
}, { immediate: true })
</script>
