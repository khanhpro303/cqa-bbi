<template>
  <v-menu
    v-if="hasHelp"
    v-model="open"
    location="bottom start"
    :offset="6"
    :close-on-content-click="false"
    max-width="320"
  >
    <template #activator="{ props: activator }">
      <v-btn
        v-bind="activator"
        icon="mdi-information-outline"
        variant="text"
        size="x-small"
        density="comfortable"
        class="tool-help-trigger"
        :color="open ? 'primary' : undefined"
        :aria-label="t('ag_tool_help_aria', { tool: label })"
        :data-testid="`tool-help-${name}`"
      />
    </template>
    <v-card class="tool-help-card" elevation="8" rounded="lg" :data-testid="`tool-help-card-${name}`">
      <div class="tool-help-title">
        <v-icon size="16" color="primary" class="mr-1">mdi-information-outline</v-icon>
        {{ label }}
      </div>
      <div class="tool-help-text">{{ t(helpKey) }}</div>
    </v-card>
  </v-menu>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { toolHelpKey, toolLabelKey } from './agentRules'

// ToolHelp is the info button beside an MCP tool. It opens a small popover,
// anchored at the button, that says in plain words what the tool lets the
// bot do. The wording lives in the i18n files (ag_tool_help_<name>) so every
// place that lists tools shows the same text.
const props = defineProps<{ name: string }>()
const { t, te } = useI18n()
const open = ref(false)

const helpKey = computed(() => toolHelpKey(props.name))
const hasHelp = computed(() => te(helpKey.value))
const label = computed(() => te(toolLabelKey(props.name)) ? t(toolLabelKey(props.name)) : props.name)
</script>

<style scoped>
.tool-help-trigger {
  color: rgba(var(--v-theme-on-surface), 0.55);
}
.tool-help-card {
  padding: 10px 14px 12px;
}
.tool-help-title {
  display: flex;
  align-items: center;
  font-size: 0.875rem;
  font-weight: 600;
  margin-bottom: 4px;
}
.tool-help-text {
  font-size: 0.84375rem;
  line-height: 1.5;
  color: rgba(var(--v-theme-on-surface), 0.8);
  white-space: pre-line;
}
</style>
