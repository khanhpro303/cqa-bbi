<template>
  <v-progress-linear v-if="loading" indeterminate color="primary" :aria-label="$t('loading')" />
  <v-alert v-else-if="loadError" type="error" variant="tonal">
    {{ $t('mcp_bot_tools_load_failed') }}
    <template #append>
      <v-btn variant="text" @click="loadTools">{{ $t('retry') }}</v-btn>
    </template>
  </v-alert>
  <v-card v-else-if="selectedBot" class="pa-4 pa-sm-5">
    <v-select
      v-model="selectedMode"
      :label="$t('mcp_bot_tools_select_bot')"
      :items="botItems"
      variant="outlined"
      density="comfortable"
      hide-details
      class="mcp-bot-selector"
      data-testid="mcp-bot-select"
    />
    <p class="text-body-2 text-medium-emphasis mt-3 mb-4">
      {{ $t('mcp_bot_tools_hint') }}
    </p>

    <v-sheet
      v-for="tool in selectedBot.tools"
      :key="`${selectedBot.mode}/${tool.name}`"
      border
      rounded="lg"
      class="pa-3 px-4 mb-2"
    >
      <v-switch
        :model-value="tool.enabled"
        :label="$t(`ag_tool_${tool.name}`)"
        color="primary"
        density="compact"
        hide-details
        :loading="saving.has(`${selectedBot.mode}/${tool.name}`)"
        :disabled="!props.canEdit || saving.has(`${selectedBot.mode}/${tool.name}`)"
        :data-testid="`mcp-bot-tool-${tool.name}`"
        @update:model-value="enabled => saveTool(selectedBot!, tool, Boolean(enabled))"
      />
      <p class="text-body-2 text-medium-emphasis">{{ $t(`ag_tool_help_${tool.name}`) }}</p>
      <v-alert
        v-if="saveErrors.has(`${selectedBot.mode}/${tool.name}`)"
        type="error"
        variant="tonal"
        density="compact"
        class="mt-2"
      >{{ $t('mcp_bot_tools_save_failed') }}</v-alert>
    </v-sheet>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'

interface ToolPolicy {
  name: string
  enabled: boolean
}

interface BotPolicy {
  mode: string
  tools: ToolPolicy[]
}

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const { t } = useI18n()
const endpoint = `/tenants/${props.tenantId}/mcp/bot-tools`
const bots = ref<BotPolicy[]>([])
const selectedMode = ref('')
const selectedBot = computed(() => bots.value.find(bot => bot.mode === selectedMode.value))
const botItems = computed(() => bots.value.map(bot => ({ title: t(`mcp_bot_name_${bot.mode}`), value: bot.mode })))
const loading = ref(true)
const loadError = ref(false)
const saving = ref(new Set<string>())
const saveErrors = ref(new Set<string>())

onMounted(loadTools)

async function loadTools() {
  loading.value = true
  loadError.value = false
  try {
    const { data } = await api.get<{ bots: BotPolicy[] }>(endpoint)
    bots.value = data.bots
    selectedMode.value = bots.value[0]?.mode ?? ''
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

async function saveTool(bot: BotPolicy, tool: ToolPolicy, enabled: boolean) {
  const key = `${bot.mode}/${tool.name}`
  if (saving.value.has(key) || tool.enabled === enabled) return

  const previous = tool.enabled
  tool.enabled = enabled
  saving.value.add(key)
  saveErrors.value.delete(key)
  try {
    const { data } = await api.put<ToolPolicy>(`${endpoint}/${key}`, { enabled })
    tool.enabled = data.enabled
  } catch {
    tool.enabled = previous
    saveErrors.value.add(key)
  } finally {
    saving.value.delete(key)
  }
}
</script>

<style scoped>
.mcp-bot-selector {
  max-width: 360px;
}
</style>
