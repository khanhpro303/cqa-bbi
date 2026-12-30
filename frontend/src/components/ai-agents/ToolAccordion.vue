<!--
  The tools an agent or an assistant may be given: one panel per group, closed
  to a line that says what is chosen in it, so a long list stays short. The
  default slot takes further panels that are not lists of tools.
-->
<template>
  <v-expansion-panels v-model="open" multiple variant="accordion" class="cqa-panel" :data-testid="`${testId}-panels`">
    <v-expansion-panel v-for="group in groups" :key="group.group" :value="group.group" elevation="0" class="tool-panel" :data-testid="`${testId}-group-${group.group}`">
      <v-expansion-panel-title class="tool-panel-title">
        <span class="tool-panel-icon" :class="{ 'is-on': chosenIn(group).length }"><v-icon size="18">{{ TOOL_GROUP_ICONS[group.group] || 'mdi-toolbox-outline' }}</v-icon></span>
        <span class="tool-panel-name">
          <strong>
            <img v-if="providerLogo(groupLabel(group.group))" :src="providerLogo(groupLabel(group.group))" alt="" class="tool-logo">
            {{ groupLabel(group.group) }}
          </strong>
          <small :data-testid="`${testId}-group-summary-${group.group}`">{{ chosenIn(group).map(toolLabel).join(' · ') || t('ag_tools_group_none') }}</small>
        </span>
        <span class="cqa-pill" :class="chosenIn(group).length ? 'is-info' : 'is-quiet'" :data-testid="`${testId}-group-count-${group.group}`">{{ chosenIn(group).length }}/{{ group.names.length }}</span>
      </v-expansion-panel-title>
      <v-expansion-panel-text>
        <div v-if="hint(group) || canToggle(group)" class="group-head">
          <p>{{ hint(group) }}</p>
          <v-btn v-if="canToggle(group)" size="small" variant="tonal" :data-testid="`${testId}-group-toggle-${group.group}`" @click="toggleGroup(group)">{{ allOn(group) ? t('ag_tools_none') : t('ag_tools_all') }}</v-btn>
        </div>
        <div v-for="tool in group.tools" :key="tool.name" class="tool">
          <v-checkbox
            :model-value="selected.includes(tool.name)"
            :disabled="readonly || tool.locked || (tool.blocked && !selected.includes(tool.name))"
            :aria-describedby="`${helpId}-${tool.name}`"
            density="compact"
            hide-details
            color="primary"
            :class="{ 'is-locked': readonly || tool.locked }"
            :data-testid="`${testId}-${tool.name}`"
            @update:model-value="on => emit('set', [tool.name], !!on)"
          >
            <template #label>
              <span class="tool-label">
                <img v-if="providerLogo(toolLabel(tool.name))" :src="providerLogo(toolLabel(tool.name))" alt="" class="tool-logo">
                <span>{{ toolLabel(tool.name) }}</span>
                <span v-for="pill in tool.pills" :key="pill.text" class="cqa-pill" :class="`is-${pill.tone}`">{{ pill.text }}</span>
              </span>
            </template>
          </v-checkbox>
          <p :id="`${helpId}-${tool.name}`" class="tool-help" :data-testid="`${testId}-help-${tool.name}`">
            {{ toolHelp(tool.name) }}
            <code v-if="tool.code">{{ tool.code }}</code>
          </p>
        </div>
      </v-expansion-panel-text>
    </v-expansion-panel>
    <slot />
  </v-expansion-panels>
</template>

<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { TOOL_GROUP_ICONS, type ToolPanel } from './agentRules'
import { useToolText } from './toolText'
import { providerLogo } from '../../utils/providerLogo'

const props = withDefaults(defineProps<{
  groups: ToolPanel[]
  selected: readonly string[]
  // Leaves out each group's own line of explanation.
  plain?: boolean
  readonly?: boolean
  testId?: string
}>(), { testId: 'tool' })
// The groups that are open.
const open = defineModel<string[]>('open', { default: () => [] })
const emit = defineEmits<{ set: [names: string[], on: boolean] }>()
const { t } = useI18n()
const { toolLabel, toolHelp, groupLabel, groupHint } = useToolText()
const helpId = useId()

const chosenIn = (group: ToolPanel) => group.names.filter(name => props.selected.includes(name))
const hint = (group: ToolPanel) => props.plain ? '' : groupHint(group.group)
const canToggle = (group: ToolPanel) => !props.readonly && group.bulk.length > 0
const allOn = (group: ToolPanel) => group.bulk.every(name => props.selected.includes(name))
// Clearing a group leaves nothing in it, also what "select all" would not tick.
function toggleGroup(group: ToolPanel) {
  if (allOn(group)) emit('set', chosenIn(group), false)
  else emit('set', group.bulk, true)
}
</script>

<style>
/* Not scoped: panels in the slot belong to the page that puts them there. */
.tool-panel + .tool-panel { border-top: 1px solid var(--cqa-line); }
.tool-panel::after, .tool-panel > .v-expansion-panel__shadow { display: none; }
.v-expansion-panel.tool-panel > .tool-panel-title { gap: 12px; min-height: 56px; padding: 10px 14px; }
.tool-panel > .v-expansion-panel-text > .v-expansion-panel-text__wrapper { padding: 4px 14px 14px; }
.tool-panel-title > .cqa-pill { flex: none; font-variant-numeric: tabular-nums; }
.tool-panel-icon { display: grid; flex: none; place-items: center; width: 32px; height: 32px; border-radius: 10px; background: var(--cqa-tint); color: var(--cqa-muted); }
.tool-panel-icon.is-on { background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-primary)); }
.tool-panel-name { flex: 1; min-width: 0; }
.tool-panel-name strong { display: block; font-size: 0.875rem; font-weight: 600; line-height: 1.4; }
.tool-logo { flex: none; width: 16px; height: 16px; object-fit: contain; vertical-align: -3px; }
.tool-panel-name small { display: block; overflow: hidden; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; text-overflow: ellipsis; white-space: nowrap; }
</style>

<style scoped>
.group-head { display: flex; align-items: flex-start; gap: 12px; padding-bottom: 6px; }
.group-head p { flex: 1; margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.group-head .v-btn { flex: none; }
.tool { padding: 8px 0; border-top: 1px solid var(--cqa-line); }
.tool :deep(.v-selection-control) { min-height: 0; }
.tool :deep(.v-label) { opacity: 1; white-space: normal; }
/* Locked on, or shown to someone who may only look: keep it readable. */
.is-locked :deep(.v-selection-control--disabled) { opacity: 1; }
.tool-label { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 4px 6px; font-size: 0.875rem; font-weight: 550; line-height: 1.4; }
/* Under the name, past the checkbox. */
.tool-help { max-width: 68ch; margin: 0; padding-inline-start: 28px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.tool-help code { font-size: 0.75rem; opacity: 0.85; overflow-wrap: anywhere; }
</style>
