<template>
  <div data-testid="panel-models">
    <div class="d-flex align-start flex-wrap ga-3 mb-4">
      <h2 v-if="credentials || tasksOnly" id="ai-task-provider-priorities-title" class="text-h6 font-weight-bold flex-grow-1">{{ $t('tm_priority_title') }}</h2>
      <div v-else class="text-body-2 text-medium-emphasis flex-grow-1" style="min-width: 260px">
        {{ $t('tm_intro') }}
        <router-link :to="`/${tenantId}/settings`" data-testid="tm-keys-link">{{ $t('tm_keys_link') }}</router-link>.
      </div>
      <v-btn variant="text" size="small" prepend-icon="mdi-refresh" :loading="loadingAny" data-testid="tm-reload" @click="loadAll">{{ $t('tm_reload') }}</v-btn>
    </div>

    <!-- Default model -->
    <v-card v-if="!tasksOnly" class="pa-4 pa-sm-5 mb-5" data-testid="tm-default">
      <div class="text-subtitle-1 font-weight-bold mb-1">{{ $t('tm_default_title') }}</div>
      <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('tm_default_desc') }}</div>
      <v-row dense>
        <v-col cols="12" md="5" class="mb-1 mb-md-0">
          <v-select
            :model-value="defaultDraft.provider"
            :label="$t('tm_provider')"
            :items="defaultProviderItems"
            variant="outlined"
            density="compact"
            hide-details="auto"
            :disabled="!canEdit || savingDefault"
            data-testid="tm-default-provider"
            @update:model-value="selectDefaultProvider($event)"
          >
            <template #selection="{ item }">
              <div class="d-flex align-center ga-2 text-truncate">
                <AIProviderIcon :provider="item.value" :size="18" variant="mark" />
                <span class="text-truncate">{{ item.title }}</span>
              </div>
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="undefined">
                <template #prepend>
                  <AIProviderIcon :provider="item.value" :size="18" variant="mark" class="mr-3" />
                </template>
                <v-list-item-title>{{ item.title }}</v-list-item-title>
              </v-list-item>
            </template>
          </v-select>
        </v-col>
        <v-col cols="12" md="7">
          <v-combobox
            :model-value="defaultDraft.model"
            :label="$t('tm_model')"
            :items="modelItems(defaultDraft.provider, false)"
            item-title="title"
            item-value="value"
            :return-object="false"
            :loading="isCatalogLoading(defaultDraft.provider)"
            :disabled="!canEdit || savingDefault"
            :hint="providerHint(defaultDraft.provider, false)"
            variant="outlined"
            persistent-hint
            density="compact"
            clearable
            data-testid="tm-default-model"
            @update:model-value="defaultDraft.model = $event ?? ''"
          >
            <template v-if="defaultDraft.model.trim()" #prepend-inner>
              <AIModelIcon :model="defaultDraft.model" :provider="defaultDraft.provider" :size="16" class="mr-1" />
            </template>
            <template #subheader="{ props: subheaderProps }">
              <v-list-subheader>
                <span class="d-inline-flex align-center ga-2">
                  <AIProviderIcon v-if="isKnownBrand(subheaderTitle(subheaderProps))" :provider="subheaderTitle(subheaderProps)" :size="15" variant="mark" />
                  <span>{{ subheaderTitle(subheaderProps) }}</span>
                </span>
              </v-list-subheader>
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="undefined">
                <template #prepend>
                  <AIModelIcon :model="comboboxItemModel(item)" :provider="defaultDraft.provider" :size="18" class="mr-3" />
                </template>
                <v-list-item-title>{{ comboboxItemTitle(item) }}</v-list-item-title>
              </v-list-item>
            </template>
          </v-combobox>
        </v-col>
      </v-row>
      <div v-if="canEdit" class="d-flex align-center flex-wrap ga-3 mt-3">
        <v-btn
          color="primary"
          variant="tonal"
          :loading="savingDefault"
          :disabled="!defaultChanged || !canSaveDefault"
          data-testid="tm-default-save"
          @click="saveDefault"
        >{{ $t('tm_default_save') }}</v-btn>
        <span v-if="defaultDraft.provider && !creds.apiKeys[defaultDraft.provider]" class="text-caption text-error">
          {{ $t('tm_no_key', { provider: providerName(defaultDraft.provider) }) }}
        </span>
      </div>
    </v-card>

    <v-alert
      v-if="taskSettingsError || defaultSettingsError"
      type="error"
      variant="tonal"
      class="mb-4"
      data-testid="ai-task-settings-error"
    >
      <div>{{ taskSettingsError || defaultSettingsError }}</div>
      <v-btn variant="text" size="small" class="mt-1 px-0" @click="loadTaskAISettings">{{ $t('tm_reload') }}</v-btn>
    </v-alert>

    <v-progress-linear v-if="loadingTaskSettings" indeterminate color="primary" class="mb-4" />

    <div data-testid="ai-task-model-settings">
      <!-- Around the chatbot -->
      <div v-if="!tasksOnly" class="text-h6 font-weight-bold mb-1" data-testid="tm-section-chatbot">{{ $t('tm_section_chatbot') }}</div>
      <div v-if="!tasksOnly" class="text-body-2 text-medium-emphasis mb-3">{{ $t('tm_section_chatbot_desc') }}</div>

      <v-card v-if="!tasksOnly" class="pa-4 pa-sm-5 mb-4" data-testid="ai-flow-model-settings">
        <div class="d-flex justify-space-between align-center flex-wrap ga-2 mb-1">
          <div class="text-subtitle-1 font-weight-bold">{{ $t('tm_flows_title') }}</div>
        </div>
        <div class="text-body-2 text-medium-emphasis mb-4">{{ $t('tm_flows_desc') }}</div>

        <v-alert v-if="flowSettingsError" type="error" variant="tonal" class="mb-4" data-testid="ai-flow-settings-error">
          {{ flowSettingsError }}
        </v-alert>
        <v-progress-linear v-if="loadingFlowSettings" indeterminate color="primary" class="mb-4" />

        <v-row v-else-if="hasFlowSettings">
          <v-col v-for="role in flowRoles" :key="role" cols="12" lg="6">
            <v-card variant="outlined" class="pa-4 h-100 d-flex flex-column" :data-testid="`ai-flow-${role}`">
              <div class="d-flex align-start justify-space-between ga-2 mb-1">
                <div class="text-subtitle-2 font-weight-bold">{{ flowRoleLabel(role) }}</div>
                <v-chip size="small" :color="flowSettings[role]?.managed ? 'success' : 'warning'" variant="tonal">
                  {{ flowSettings[role]?.managed ? $t('tm_flow_managed') : $t('tm_flow_readonly') }}
                </v-chip>
              </div>
              <div class="text-caption text-medium-emphasis mb-3 text-truncate">
                {{ flowSettings[role]?.name || flowSettings[role]?.flow_id || $t('tm_flow_missing') }}
              </div>
              <v-alert v-if="flowSettings[role]?.management_problem" type="warning" variant="tonal" density="compact" class="mb-3">
                {{ flowSettings[role]?.management_problem }}
              </v-alert>
              <v-alert v-if="(flowSettings[role]?.shared_roles?.length || 0) > 1" type="info" variant="tonal" density="compact" class="mb-3">
                {{ $t('tm_flow_shared', { roles: sharedFlowRoles(flowSettings[role]!) }) }}
              </v-alert>
              <v-autocomplete
                v-model="flowSelections[role]"
                :label="$t('tm_flow_model')"
                :items="flowModelOptions(flowSettings[role])"
                item-title="title"
                return-object
                :disabled="!canEdit || !flowSettings[role]?.managed || !!savingFlowRole"
                :loading="savingFlowRole === role"
                variant="outlined"
                density="compact"
                persistent-hint
                :hint="flowSelectionHint(role)"
                class="mb-3"
              >
                <template v-if="flowSelections[role]?.provider || flowSelections[role]?.name" #prepend-inner>
                  <span class="d-inline-flex align-center ga-1 mr-1">
                    <AIProviderIcon v-if="flowSelections[role]?.provider" :provider="flowSelections[role]!.provider" :size="16" variant="mark" />
                    <AIModelIcon
                      v-if="flowSelections[role]?.name && (!flowSelections[role]?.provider || normalizeAIModelBrand(flowSelections[role]!.name, flowSelections[role]!.provider) !== normalizeAIProvider(flowSelections[role]!.provider))"
                      :model="flowSelections[role]!.name"
                      :provider="flowSelections[role]!.provider"
                      :size="16"
                    />
                  </span>
                </template>
                <template #item="{ props: itemProps, item }">
                  <v-list-item v-bind="itemProps" :title="undefined">
                    <v-list-item-title>
                      <span class="d-inline-flex align-center ga-2">
                        <AIModelIcon :model="item.name" :provider="item.provider" :size="16" />
                        <span>{{ item.name }}</span>
                        <template v-if="item.provider">
                          <span class="text-medium-emphasis">·</span>
                          <AIProviderIcon :provider="item.provider" :size="16" variant="mark" />
                          <span class="text-medium-emphasis">{{ item.provider }}</span>
                        </template>
                      </span>
                    </v-list-item-title>
                  </v-list-item>
                </template>
              </v-autocomplete>
              <v-btn
                v-if="canEdit"
                color="primary"
                variant="tonal"
                class="align-self-start mt-auto"
                :loading="savingFlowRole === role"
                :disabled="!canSaveFlow(role) || !!savingFlowRole"
                :data-testid="`save-ai-flow-${role}`"
                @click="saveFlowAISetting(role)"
              >{{ $t('tm_flow_sync') }}</v-btn>
            </v-card>
          </v-col>
        </v-row>
        <div v-else-if="!flowSettingsError" class="text-body-2 text-medium-emphasis">{{ $t('tm_flow_missing') }}</div>
      </v-card>

      <v-card v-if="!tasksOnly && agents?.length" class="pa-4 pa-sm-5 mb-4" data-testid="tm-agents">
        <div class="text-subtitle-1 font-weight-bold mb-1">{{ $t('tm_agents_title') }}</div>
        <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('tm_agents_desc') }}</div>
        <div style="overflow-x: auto; -webkit-overflow-scrolling: touch;">
          <v-table density="compact" hover style="min-width: 560px;">
            <thead>
              <tr>
                <th>{{ $t('ag_col_agent') }}</th>
                <th>{{ $t('ag_col_runtime') }}</th>
                <th>{{ $t('tm_agents_col_model') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="a in agents" :key="a.id" :data-testid="`tm-agent-${a.key}`">
                <td class="py-2">
                  <v-btn
                    variant="text"
                    size="small"
                    class="px-0 text-none"
                    :data-testid="`tm-agent-open-${a.key}`"
                    @click="emit('open-agent', a.id)"
                  >{{ a.name }}</v-btn>
                  <div v-if="!a.is_active" class="text-caption text-medium-emphasis">{{ $t('ag_inactive') }}</div>
                </td>
                <td class="text-no-wrap">{{ a.runtime === 'native' ? $t('ag_runtime_native') : 'Langflow' }}</td>
                <td>
                  <template v-if="a.runtime === 'native'">
                    <span class="d-inline-flex align-center flex-wrap ga-1 text-body-2">
                      <span v-if="a.provider" class="d-inline-flex align-center ga-1">
                        <AIProviderIcon :provider="a.provider" :size="16" variant="mark" />
                        <span>{{ a.provider }}</span>
                      </span>
                      <span v-if="a.provider && a.model" class="text-medium-emphasis">{{ ' / ' }}</span>
                      <span v-if="a.model" class="d-inline-flex align-center ga-1">
                        <AIModelIcon :model="a.model" :provider="a.provider" :size="16" />
                        <span :title="a.model">{{ modelDisplayName(a.provider, a.model) }}</span>
                      </span>
                      <span v-if="!a.provider && !a.model">—</span>
                    </span>
                  </template>
                  <template v-else>
                    <div class="text-body-2">{{ agentFlowLabel(a) }}</div>
                    <div class="text-caption text-medium-emphasis">{{ $t('tm_agents_langflow_note') }}</div>
                  </template>
                </td>
              </tr>
            </tbody>
          </v-table>
        </div>
      </v-card>

      <div v-if="taskSections.length" class="text-body-2 text-medium-emphasis mb-3">{{ $t('tm_priority_desc') }}</div>

      <template v-for="section in taskSections" :key="section.id">
        <template v-if="section.id === 'other'">
          <div class="text-h6 font-weight-bold mb-1 mt-6" data-testid="tm-section-other">{{ $t('tm_section_other') }}</div>
          <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('tm_section_other_desc') }}</div>
        </template>
        <v-card
          v-for="group in section.groups"
          :key="group.name"
          class="pa-4 pa-sm-5 mb-4"
          :data-testid="`tm-group-${group.name}`"
        >
          <div class="text-subtitle-1 font-weight-bold mb-3">{{ section.id === 'chatbot' ? $t('tm_chatbot_tasks') : group.name }}</div>
          <div
            v-for="(task, index) in group.tasks"
            :key="task.key"
            :data-testid="`ai-task-${task.key}`"
          >
            <v-divider v-if="index > 0" class="my-3" />
            <v-row dense align="start" class="task-priority-editor">
              <v-col cols="12" md="3" class="mb-2 mb-md-0">
                <div class="text-body-2 font-weight-medium">{{ task.label }}</div>
                <div class="d-flex align-center flex-wrap ga-1 mt-1">
                  <span class="text-caption text-medium-emphasis">{{ task.capability === 'vision' ? $t('tm_cap_vision') : $t('tm_cap_text') }}</span>
                  <v-chip v-if="!task.provider" size="x-small" color="primary" variant="tonal">{{ $t('tm_inherits') }}</v-chip>
                  <v-chip v-if="isTaskChanged(task)" size="x-small" color="warning" variant="tonal">{{ $t('tm_unsaved') }}</v-chip>
                </div>
              </v-col>
              <v-col cols="12" md="9">
                <div
                  v-for="(choice, priorityIndex) in taskPriorityEntries(task)"
                  :key="choice.provider || 'tenant-default'"
                  class="task-priority-row"
                  :class="{
                    'task-priority-row--dragging': draggedPriority?.taskKey === task.key && draggedPriority.index === priorityIndex,
                    'task-priority-row--single': !task.fallbacks.length,
                  }"
                  :data-priority-provider="choice.provider || 'tenant-default'"
                  :data-testid="`ai-task-${task.key}-priority-${priorityIndex + 1}`"
                  @dragover="allowPriorityDrop($event, task, priorityIndex)"
                  @drop="dropPriority(task, priorityIndex)"
                >
                  <div class="task-priority-number" :aria-label="$t('tm_priority_n', { n: priorityIndex + 1 })">{{ priorityIndex + 1 }}</div>
                  <v-icon
                    v-if="task.fallbacks.length"
                    class="task-priority-handle"
                    :class="{ 'task-priority-handle--disabled': !canDragPriority(task, priorityIndex) }"
                    :aria-label="$t('tm_drag_priority')"
                    :draggable="canEdit && !savingTaskSettings && canDragPriority(task, priorityIndex)"
                    size="20"
                    @dragstart="startPriorityDrag($event, task, priorityIndex)"
                    @dragend="draggedPriority = null"
                  >mdi-drag</v-icon>
                  <div class="task-priority-fields">
                    <v-select
                      :model-value="choice.provider"
                      :label="$t('tm_provider')"
                      :items="priorityProviderOptions(task, priorityIndex)"
                      variant="outlined"
                      density="compact"
                      hide-details="auto"
                      :disabled="!canEdit || savingTaskSettings"
                      @update:model-value="selectPriorityProvider(task, priorityIndex, $event)"
                    >
                      <template #selection="{ item }">
                        <div class="d-flex align-center ga-2 text-truncate">
                          <AIProviderIcon v-if="item.value" :provider="item.value" :size="18" variant="mark" />
                          <span class="text-truncate">{{ item.title }}</span>
                        </div>
                      </template>
                      <template #item="{ props: itemProps, item }">
                        <v-list-item v-bind="itemProps" :title="undefined">
                          <template v-if="item.value" #prepend>
                            <AIProviderIcon :provider="item.value" :size="18" variant="mark" class="mr-3" />
                          </template>
                          <v-list-item-title>{{ item.title }}</v-list-item-title>
                        </v-list-item>
                      </template>
                    </v-select>
                    <v-combobox
                      :model-value="choice.model"
                      :label="$t('tm_model')"
                      :items="modelItems(choice.provider, task.capability === 'vision')"
                      item-title="title"
                      item-value="value"
                      :return-object="false"
                      :loading="isCatalogLoading(choice.provider)"
                      :disabled="!canEdit || !choice.provider || savingTaskSettings"
                      :placeholder="choice.provider ? $t('tm_model_placeholder') : defaultSettingsError ? $t('tm_use_default') : defaultLabel"
                      :hint="priorityModelHint(choice.provider, task.capability)"
                      :error="!!choice.provider && !choice.model.trim()"
                      variant="outlined"
                      persistent-hint
                      density="compact"
                      clearable
                      @update:model-value="setPriorityModel(task, priorityIndex, $event ?? '')"
                    >
                      <template v-if="choice.model.trim()" #prepend-inner>
                        <AIModelIcon :model="choice.model" :provider="choice.provider" :size="16" class="mr-1" />
                      </template>
                      <template #subheader="{ props: subheaderProps }">
                        <v-list-subheader>
                          <span class="d-inline-flex align-center ga-2">
                            <AIProviderIcon v-if="isKnownBrand(subheaderTitle(subheaderProps))" :provider="subheaderTitle(subheaderProps)" :size="15" variant="mark" />
                            <span>{{ subheaderTitle(subheaderProps) }}</span>
                          </span>
                        </v-list-subheader>
                      </template>
                      <template #item="{ props: itemProps, item }">
                        <v-list-item v-bind="itemProps" :title="undefined">
                          <template #prepend>
                            <AIModelIcon :model="comboboxItemModel(item)" :provider="choice.provider" :size="18" class="mr-3" />
                          </template>
                          <v-list-item-title>{{ comboboxItemTitle(item) }}</v-list-item-title>
                        </v-list-item>
                      </template>
                    </v-combobox>
                  </div>
                  <div v-if="canEdit && task.fallbacks.length" class="task-priority-actions">
                    <v-btn
                      icon="mdi-arrow-up"
                      size="x-small"
                      variant="text"
                      :aria-label="$t('tm_move_up')"
                      :disabled="savingTaskSettings || !canMovePriority(task, priorityIndex, priorityIndex - 1)"
                      data-priority-move="up"
                      @click="moveTaskPriorityAndFocus($event, task, priorityIndex, priorityIndex - 1)"
                    />
                    <v-btn
                      icon="mdi-arrow-down"
                      size="x-small"
                      variant="text"
                      :aria-label="$t('tm_move_down')"
                      :disabled="savingTaskSettings || !canMovePriority(task, priorityIndex, priorityIndex + 1)"
                      data-priority-move="down"
                      @click="moveTaskPriorityAndFocus($event, task, priorityIndex, priorityIndex + 1)"
                    />
                    <v-btn
                      v-if="priorityIndex > 0"
                      icon="mdi-close"
                      size="x-small"
                      variant="text"
                      color="error"
                      :aria-label="$t('tm_remove_fallback')"
                      :disabled="savingTaskSettings"
                      @click="removeTaskFallback(task, priorityIndex - 1)"
                    />
                  </div>
                </div>
                <v-alert
                  v-if="hasDuplicateTaskProvider(task)"
                  type="warning"
                  variant="tonal"
                  density="compact"
                  class="mt-2"
                  :data-testid="`ai-task-${task.key}-duplicate-provider`"
                >{{ $t('tm_duplicate_provider') }}</v-alert>
                <v-btn
                  v-if="canEdit && canAddTaskFallback(task)"
                  variant="text"
                  size="small"
                  prepend-icon="mdi-plus"
                  class="mt-1"
                  :disabled="savingTaskSettings"
                  :data-testid="`ai-task-${task.key}-add-fallback`"
                  @click="addTaskFallback(task)"
                >{{ $t('tm_add_fallback') }}</v-btn>
              </v-col>
            </v-row>
          </div>
        </v-card>
      </template>

      <div v-if="canEdit && (taskChanges.length || hasInvalidTaskSettings)" class="tm-save-dock">
        <v-card class="tm-save-bar d-flex align-center flex-wrap ga-3 px-4 py-3 px-sm-5" elevation="4">
          <v-btn
            color="primary"
            variant="flat"
            :loading="savingTaskSettings"
            :disabled="hasInvalidTaskSettings || !taskChanges.length"
            data-testid="save-ai-task-settings"
            @click="saveTaskAISettings"
          >{{ taskChanges.length ? $t('tm_save_n', { n: taskChanges.length }) : $t('tm_save') }}</v-btn>
          <span v-if="hasInvalidTaskSettings" class="d-inline-flex align-center ga-1 text-caption text-error font-weight-medium">
            <v-icon size="16">mdi-alert-circle-outline</v-icon>
            <span>{{ $t(hasDuplicateTaskSettings ? 'tm_duplicate_provider' : 'tm_model_required') }}</span>
          </span>
        </v-card>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AIProviderIcon from '../AIProviderIcon.vue'
import AIModelIcon from '../AIModelIcon.vue'
import { normalizeAIModelBrand, normalizeAIProvider } from '../../utils/aiProvider'
import type { Agent } from './types'
import {
  type AIProvider,
  type ProviderCredentials,
  defaultModelByProvider,
  ensureModelCatalog,
  isAIProvider,
  isKeyedProvider,
  isModelCatalogLoading,
  modelDisplayName,
  modelOptionsFor,
  parseProviderCredentials,
  providerOptions,
  useAIModelCatalog,
} from '../../composables/aiModelCatalog'

const props = defineProps<{
  tenantId: string
  canEdit: boolean
  agents?: Agent[]
  tasksOnly?: boolean
  credentials?: ProviderCredentials
}>()
const emit = defineEmits<{
  (e: 'notify', text: string, color?: string): void
  (e: 'open-agent', id: string): void
}>()

const { t } = useI18n()
const catalog = useAIModelCatalog()

type TaskAISetting = {
  key: string
  label: string
  group: string
  capability: 'text' | 'vision'
  provider: AIProvider | ''
  model: string
  fallbacks: TaskModelChoice[]
}
type TaskModelChoice = { provider: AIProvider | ''; model: string }
type FlowRole = 'internal' | 'public'
type FlowModelOption = { title?: string; name: string; provider: string }
type FlowAISetting = {
  role: FlowRole
  flow_id: string
  name: string
  model: string
  provider: string
  options: FlowModelOption[]
  source: string
  managed: boolean
  management_problem?: string
  shared_roles?: FlowRole[]
}

// The task registry's "Chatbot" group is the part around the chatbot; every
// other group (analysis, ERP, knowledge base, ...) is "other business work".
const CHATBOT_GROUP = 'Chatbot'

const creds = props.credentials ?? reactive<ProviderCredentials>(parseProviderCredentials({}))
const loadingCreds = ref(false)

// ---- default model ----
const defaultSaved = reactive<{ provider: AIProvider; model: string }>({ provider: 'claude', model: '' })
const defaultDraft = reactive<{ provider: AIProvider; model: string }>({ provider: 'claude', model: '' })
const savingDefault = ref(false)
let defaultSettingsSyncToken = 0
let taskSettingsLoadToken = 0
let displayedDefaultTenant = props.tenantId
const defaultLabel = computed(() => [defaultSaved.provider, defaultSaved.model].filter(Boolean).join(' / '))
const defaultChanged = computed(() => defaultDraft.provider !== defaultSaved.provider || defaultDraft.model.trim() !== defaultSaved.model)
const canSaveDefault = computed(() => !!creds.apiKeys[defaultDraft.provider] && !!defaultDraft.model.trim() &&
  (defaultDraft.provider !== '9router' || !!creds.baseURLs['9router']))
const defaultProviderItems = computed(() => providerOptions.map(option => ({
  title: creds.apiKeys[option.value] ? option.title : `${option.title} (${t('tm_no_key_short')})`,
  value: option.value,
})))

function subheaderTitle(props: Record<string, unknown>) {
  return typeof props.title === 'string' ? props.title : ''
}

function comboboxItemModel(item: unknown): string {
  if (typeof item === 'string') return item
  if (!item || typeof item !== 'object') return ''
  const record = item as { value?: unknown; title?: unknown; raw?: { value?: unknown; title?: unknown } }
  const val = record.value ?? record.raw?.value ?? record.title ?? record.raw?.title
  return typeof val === 'string' ? val : ''
}

function comboboxItemTitle(item: unknown): string {
  if (typeof item === 'string') return item
  if (!item || typeof item !== 'object') return ''
  const record = item as { title?: unknown; value?: unknown; raw?: { title?: unknown; value?: unknown } }
  const label = record.title ?? record.raw?.title ?? record.value ?? record.raw?.value
  return typeof label === 'string' ? label : ''
}

function isKnownBrand(label?: string | null) {
  return normalizeAIProvider(label) !== 'other'
}

function providerName(provider: AIProvider | '') {
  return providerOptions.find(option => option.value === provider)?.title || provider
}

function selectDefaultProvider(provider: AIProvider) {
  if (provider === defaultDraft.provider) return
  defaultDraft.provider = provider
  defaultDraft.model = provider === defaultSaved.provider
    ? defaultSaved.model
    : provider === 'openrouter' ? creds.openRouterModel : defaultModelByProvider[provider]
  ensureCatalog(provider)
}

async function saveDefault() {
  if (!defaultChanged.value || !canSaveDefault.value || savingDefault.value) return
  const requestedTenant = props.tenantId
  const syncToken = ++defaultSettingsSyncToken
  const provider = defaultDraft.provider
  const model = defaultDraft.model.trim()
  savingDefault.value = true
  try {
    await api.put(`/tenants/${requestedTenant}/settings/ai`, {
      provider,
      model,
      model_only: true,
    })
    if (syncToken !== defaultSettingsSyncToken || requestedTenant !== props.tenantId) return
    displayedDefaultTenant = requestedTenant
    defaultSaved.provider = provider
    defaultSaved.model = model
    defaultDraft.model = model
    creds.defaultProvider = provider
    creds.defaultModel = model
    if (provider === 'openrouter') creds.openRouterModel = model
    emit('notify', t('tm_default_saved'), 'success')
  } catch (err: any) {
    if (syncToken !== defaultSettingsSyncToken || requestedTenant !== props.tenantId) return
    const failure = err.response?.data
    emit('notify', failure?.details || failure?.error || t('tm_default_save_failed'), 'error')
  } finally {
    if (syncToken === defaultSettingsSyncToken && requestedTenant === props.tenantId) savingDefault.value = false
  }
}

// ---- model suggestions ----
function modelItems(provider: AIProvider | '', vision: boolean) {
  return modelOptionsFor(provider, vision, t('nine_router_other_models'))
}

function isCatalogLoading(provider: AIProvider | '') {
  return isModelCatalogLoading(provider)
}

const hasSavedNineRouter = computed(() => !!creds.apiKeys['9router'] && !!creds.baseURLs['9router'])

function ensureCatalog(provider: AIProvider | '') {
  // Claude/Gemini/OpenAI list their models only for a saved key.
  if (isKeyedProvider(provider) && !creds.apiKeys[provider]) return
  ensureModelCatalog(props.tenantId, provider, { nineRouterSaved: hasSavedNineRouter.value })
}

function providerHint(provider: AIProvider | '', vision: boolean) {
  if (!provider) return ''
  if (provider === '9router') {
    if (!hasSavedNineRouter.value) return t('tm_nine_router_not_saved')
    if (catalog.nineRouterStatus === 'error') return t('nine_router_models_failed')
    return t(vision ? 'nine_router_vision_hint' : 'nine_router_model_hint')
  }
  if (!creds.apiKeys[provider]) return t('tm_no_key', { provider: providerName(provider) })
  if (provider === 'openrouter' && catalog.openRouterStatus === 'error') return t('openrouter_load_failed')
  if (isKeyedProvider(provider)) {
    const list = catalog.providers[provider]
    if (list.reason === 'invalid_api_key') return t('tm_models_key_rejected', { provider: providerName(provider) })
    if (list.status === 'error' || list.reason === 'provider_error' || list.reason === 'decrypt_failed') {
      return t(list.models.length ? 'tm_models_stale' : 'tm_models_builtin', { provider: providerName(provider) })
    }
  }
  return vision ? t('tm_hint_vision') : t('tm_hint_text')
}

// ---- per-task models ----
const taskAISettings = ref<TaskAISetting[]>([])
const savedTaskModels = ref(new Map<string, { provider: AIProvider | ''; model: string; fallbacks: TaskModelChoice[] }>())
const loadingTaskSettings = ref(false)
const savingTaskSettings = ref(false)
const taskSettingsError = ref('')
const defaultSettingsError = ref('')
const draggedPriority = ref<{ taskKey: string; index: number } | null>(null)

const taskSections = computed(() => {
  const groups = [...new Set(taskAISettings.value.map(task => task.group))]
  const byGroup = (name: string) => ({ name, tasks: taskAISettings.value.filter(task => task.group === name) })
  return [
    { id: 'chatbot', groups: groups.filter(name => name === CHATBOT_GROUP).map(byGroup) },
    { id: 'other', groups: groups.filter(name => name !== CHATBOT_GROUP).map(byGroup) },
  ].filter(section => section.groups.length)
})

function taskPriorityEntries(task: TaskAISetting): TaskModelChoice[] {
  return [{ provider: task.provider, model: task.model }, ...task.fallbacks]
}

function normalizedFallbacks(task: TaskAISetting): TaskModelChoice[] {
  return task.fallbacks.map(choice => ({ provider: choice.provider, model: choice.model.trim() }))
}

function isTaskMissingModel(task: TaskAISetting) {
  return taskPriorityEntries(task).some(choice => !!choice.provider && !choice.model.trim())
}

function hasDuplicateTaskProvider(task: TaskAISetting) {
  const providers = taskPriorityEntries(task).map(choice => choice.provider).filter(Boolean)
  if (!task.provider) providers.push(defaultSaved.provider)
  return new Set(providers).size !== providers.length
}

const hasMissingTaskModel = computed(() => taskAISettings.value.some(isTaskMissingModel))
const hasDuplicateTaskSettings = computed(() => taskAISettings.value.some(hasDuplicateTaskProvider))
const hasInvalidTaskSettings = computed(() => hasMissingTaskModel.value || hasDuplicateTaskSettings.value)
const taskChanges = computed(() => taskAISettings.value.flatMap(task => {
  const model = task.provider ? task.model.trim() : ''
  const fallbacks = normalizedFallbacks(task)
  const saved = savedTaskModels.value.get(task.key)
  return task.provider === saved?.provider && model === saved?.model && JSON.stringify(fallbacks) === JSON.stringify(saved?.fallbacks || [])
    ? []
    : [{ key: task.key, provider: task.provider, model, fallbacks }]
}))

function isTaskChanged(task: TaskAISetting) {
  return taskChanges.value.some(change => change.key === task.key)
}

function selectTaskProvider(task: TaskAISetting, provider: AIProvider | '') {
  if (!provider) {
    if (task.fallbacks.some(choice => choice.provider === defaultSaved.provider)) return
    task.provider = ''
    task.model = ''
    return
  }
  if (task.provider !== provider) {
    const saved = savedTaskModels.value.get(task.key)
    task.provider = provider
    task.model = saved?.provider === provider ? saved.model : defaultModelByProvider[provider]
  }
  ensureCatalog(provider)
}

function priorityProviderOptions(task: TaskAISetting, priorityIndex: number) {
  const current = taskPriorityEntries(task)[priorityIndex]?.provider
  const used = new Set(taskPriorityEntries(task).map((choice, index) => index === priorityIndex ? '' : choice.provider))
  if (!task.provider && priorityIndex > 0) used.add(defaultSaved.provider)
  const options = providerOptions.filter(option => option.value === current || !used.has(option.value))
  if (priorityIndex !== 0) return options
  return [{
    title: t('tm_use_default'),
    value: '',
    props: { disabled: task.fallbacks.some(choice => choice.provider === defaultSaved.provider) },
  }, ...options]
}

function selectPriorityProvider(task: TaskAISetting, priorityIndex: number, provider: AIProvider | '') {
  if (priorityIndex === 0) {
    selectTaskProvider(task, provider)
    return
  }
  if (!provider) return
  const choice = task.fallbacks[priorityIndex - 1]
  if (!choice || choice.provider === provider) return
  choice.provider = provider
  choice.model = defaultModelByProvider[provider]
  ensureCatalog(provider)
}

function setPriorityModel(task: TaskAISetting, priorityIndex: number, model: string) {
  if (priorityIndex === 0) task.model = model
  else if (task.fallbacks[priorityIndex - 1]) task.fallbacks[priorityIndex - 1].model = model
}

function priorityModelHint(provider: AIProvider | '', capability: TaskAISetting['capability']) {
  if (!provider) {
    if (defaultSettingsError.value) return t('tm_use_default')
    return t('tm_using_default', { model: defaultLabel.value || t('tm_default_title') })
  }
  return providerHint(provider, capability === 'vision')
}

function canAddTaskFallback(task: TaskAISetting) {
  const providers = new Set(taskPriorityEntries(task).map(choice => choice.provider).filter(Boolean))
  if (!task.provider) providers.add(defaultSaved.provider)
  return providers.size < providerOptions.length
}

function addTaskFallback(task: TaskAISetting) {
  const used = new Set(taskPriorityEntries(task).map(choice => choice.provider))
  if (!task.provider) used.add(defaultSaved.provider)
  const provider = providerOptions.find(option => !used.has(option.value))?.value
  if (!provider) return
  task.fallbacks.push({ provider, model: defaultModelByProvider[provider] })
  ensureCatalog(provider)
}

function removeTaskFallback(task: TaskAISetting, fallbackIndex: number) {
  task.fallbacks.splice(fallbackIndex, 1)
}

function canMovePriority(task: TaskAISetting, from: number, to: number) {
  const count = task.fallbacks.length + 1
  if (from < 0 || from >= count || to < 0 || to >= count || from === to) return false
  // An inherited tenant default has no standalone provider/model pair, so it
  // cannot become a fallback row.
  return !!task.provider || (from !== 0 && to !== 0)
}

function canDragPriority(task: TaskAISetting, priorityIndex: number) {
  return taskPriorityEntries(task).some((_, target) => canMovePriority(task, priorityIndex, target))
}

function moveTaskPriority(task: TaskAISetting, from: number, to: number) {
  if (!canMovePriority(task, from, to)) return
  const entries = taskPriorityEntries(task).map(choice => ({ ...choice }))
  const [moved] = entries.splice(from, 1)
  entries.splice(to, 0, moved)
  task.provider = entries[0].provider
  task.model = entries[0].model
  task.fallbacks = entries.slice(1)
}

async function moveTaskPriorityAndFocus(event: MouseEvent, task: TaskAISetting, from: number, to: number) {
  const providerKey = taskPriorityEntries(task)[from]?.provider || 'tenant-default'
  const editor = (event.currentTarget as HTMLElement | null)?.closest('.task-priority-editor')
  if (!canMovePriority(task, from, to)) return
  moveTaskPriority(task, from, to)
  await nextTick()
  const row = editor?.querySelector<HTMLElement>(`[data-priority-provider="${providerKey}"]`)
  const preferred = to === 0 ? 'down' : to === task.fallbacks.length ? 'up' : (to < from ? 'up' : 'down')
  const button = row?.querySelector<HTMLButtonElement>(`[data-priority-move="${preferred}"]:not([disabled])`)
    || row?.querySelector<HTMLButtonElement>('[data-priority-move]:not([disabled])')
  button?.focus()
}

function startPriorityDrag(event: DragEvent, task: TaskAISetting, priorityIndex: number) {
  if (!canDragPriority(task, priorityIndex)) {
    event.preventDefault()
    return
  }
  draggedPriority.value = { taskKey: task.key, index: priorityIndex }
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData('text/plain', `${task.key}:${priorityIndex}`)
  }
}

function allowPriorityDrop(event: DragEvent, task: TaskAISetting, priorityIndex: number) {
  const dragged = draggedPriority.value
  if (!dragged || dragged.taskKey !== task.key || !canMovePriority(task, dragged.index, priorityIndex)) return
  event.preventDefault()
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
}

function dropPriority(task: TaskAISetting, priorityIndex: number) {
  const dragged = draggedPriority.value
  draggedPriority.value = null
  if (!dragged || dragged.taskKey !== task.key) return
  moveTaskPriority(task, dragged.index, priorityIndex)
}

function applyDefaultAISettings(data: any) {
  if (savingDefault.value || !isAIProvider(data?.default_provider)) return
  const preserveDraft = displayedDefaultTenant === props.tenantId && defaultChanged.value
  defaultSaved.provider = data.default_provider
  defaultSaved.model = typeof data?.default_model === 'string' ? data.default_model : ''
  if (!preserveDraft) {
    defaultDraft.provider = defaultSaved.provider
    defaultDraft.model = defaultSaved.model
  }
  displayedDefaultTenant = props.tenantId
  defaultSettingsError.value = ''
}

function applyTaskAISettings(data: any, includeDefault: boolean) {
  if (includeDefault) applyDefaultAISettings(data)
  taskAISettings.value = Array.isArray(data?.tasks)
    ? data.tasks.map((task: any) => ({
        key: String(task.key || ''),
        label: String(task.label || task.key || ''),
        group: String(task.group || t('tm_group_misc')),
        capability: task.capability === 'vision' ? 'vision' : 'text',
        provider: isAIProvider(task.provider) ? task.provider : '',
        model: typeof task.model === 'string' ? task.model : '',
        fallbacks: Array.isArray(task.fallbacks)
          ? task.fallbacks
              .filter((choice: any) => isAIProvider(choice?.provider))
              .map((choice: any) => ({ provider: choice.provider, model: typeof choice.model === 'string' ? choice.model : '' }))
          : [],
      })).filter((task: TaskAISetting) => task.key)
    : []
  savedTaskModels.value = new Map(taskAISettings.value.map(({ key, provider, model, fallbacks }) => [key, {
    provider,
    model,
    fallbacks: fallbacks.map(choice => ({ ...choice })),
  }]))
}

async function loadTaskAISettings() {
  const requestedTenant = props.tenantId
  const loadToken = ++taskSettingsLoadToken
  const defaultSyncToken = savingDefault.value ? 0 : ++defaultSettingsSyncToken
  loadingTaskSettings.value = true
  taskSettingsError.value = ''
  try {
    const { data } = await api.get(`/tenants/${requestedTenant}/settings/ai/tasks`)
    if (loadToken !== taskSettingsLoadToken || requestedTenant !== props.tenantId) return
    const includeDefault = defaultSyncToken !== 0 && defaultSyncToken === defaultSettingsSyncToken
    applyTaskAISettings(data, includeDefault)
    ensureTaskCatalogs()
  } catch (err: any) {
    if (loadToken !== taskSettingsLoadToken || requestedTenant !== props.tenantId) return
    taskSettingsError.value = err.response?.data?.error || t('tm_tasks_load_failed')
  } finally {
    if (loadToken === taskSettingsLoadToken) loadingTaskSettings.value = false
  }
}

async function refreshDefaultAISettings() {
  if (savingDefault.value) return
  const requestedTenant = props.tenantId
  const syncToken = ++defaultSettingsSyncToken
  try {
    const { data } = await api.get(`/tenants/${requestedTenant}/settings/ai/tasks`)
    if (syncToken !== defaultSettingsSyncToken || requestedTenant !== props.tenantId || savingDefault.value) return
    applyDefaultAISettings(data)
    defaultSettingsError.value = ''
    ensureCatalog(defaultSaved.provider)
  } catch {
    if (syncToken === defaultSettingsSyncToken && requestedTenant === props.tenantId && !savingDefault.value) {
      defaultSettingsError.value = t('tm_tasks_load_failed')
    }
  }
}

async function saveTaskAISettings() {
  if (hasInvalidTaskSettings.value || !taskChanges.value.length || savingTaskSettings.value) return
  savingTaskSettings.value = true
  taskSettingsError.value = ''
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/settings/ai/tasks`, { tasks: taskChanges.value })
    applyTaskAISettings(data, false)
    ensureTaskCatalogs()
    emit('notify', t('tm_saved'), 'success')
  } catch (err: any) {
    taskSettingsError.value = err.response?.data?.details || err.response?.data?.error || t('tm_tasks_save_failed')
  } finally {
    savingTaskSettings.value = false
  }
}

// ---- Langflow chatbot flows ----
const flowRoles: FlowRole[] = ['internal', 'public']
const flowSettings = reactive<Record<FlowRole, FlowAISetting | null>>({ internal: null, public: null })
const flowSelections = reactive<Record<FlowRole, FlowModelOption | null>>({ internal: null, public: null })
const loadingFlowSettings = ref(false)
const savingFlowRole = ref<FlowRole | ''>('')
const flowSettingsError = ref('')
const hasFlowSettings = computed(() => flowRoles.some(role => flowSettings[role]))

function flowRoleLabel(role: FlowRole) {
  return role === 'internal' ? t('tm_flow_internal') : t('tm_flow_public')
}

function sharedFlowRoles(flow: FlowAISetting) {
  return (flow.shared_roles || []).map(flowRoleLabel).join(` ${t('tm_and')} `)
}

function flowModelOptions(flow: FlowAISetting | null) {
  if (!flow) return []
  const options = [...(Array.isArray(flow.options) ? flow.options : [])]
  if (flow.model && !options.some(option => option.name === flow.model && option.provider === flow.provider)) {
    options.unshift({ name: flow.model, provider: flow.provider })
  }
  return options.map(option => ({ ...option, title: option.provider ? `${option.name} · ${option.provider}` : option.name }))
}

function flowSelectionHint(role: FlowRole) {
  const flow = flowSettings[role]
  if (!flow) return t('tm_flow_missing')
  if (!flow.managed) return flow.management_problem || t('tm_flow_not_managed')
  return t('tm_flow_current', { model: flow.provider ? `${flow.model} · ${flow.provider}` : flow.model })
}

function canSaveFlow(role: FlowRole) {
  const flow = flowSettings[role]
  const selection = flowSelections[role]
  return !!flow?.managed && !!selection?.name && (selection.name !== flow.model || selection.provider !== flow.provider)
}

function applyFlowAISettings(data: any) {
  for (const role of flowRoles) {
    const value = data?.flows?.[role]
    if (!value || typeof value !== 'object') {
      flowSettings[role] = null
      flowSelections[role] = null
      continue
    }
    const flow: FlowAISetting = {
      role,
      flow_id: String(value.flow_id || ''),
      name: String(value.name || ''),
      model: String(value.model || ''),
      provider: String(value.provider || ''),
      options: Array.isArray(value.options) ? value.options : [],
      source: String(value.source || ''),
      managed: value.managed === true,
      management_problem: typeof value.management_problem === 'string' ? value.management_problem : undefined,
      shared_roles: Array.isArray(value.shared_roles)
        ? value.shared_roles.filter((item: unknown): item is FlowRole => item === 'internal' || item === 'public')
        : [],
    }
    flowSettings[role] = flow
    flowSelections[role] = flowModelOptions(flow).find(option => option.name === flow.model && option.provider === flow.provider) || null
  }
}

async function loadFlowAISettings() {
  if (loadingFlowSettings.value) return
  loadingFlowSettings.value = true
  flowSettingsError.value = ''
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/settings/ai/flows`)
    applyFlowAISettings(data)
  } catch (err: any) {
    flowSettingsError.value = err.response?.data?.message || err.response?.data?.error || t('tm_flows_load_failed')
  } finally {
    loadingFlowSettings.value = false
  }
}

async function saveFlowAISetting(role: FlowRole) {
  const selection = flowSelections[role]
  if (!selection || !canSaveFlow(role) || savingFlowRole.value) return
  savingFlowRole.value = role
  flowSettingsError.value = ''
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/settings/ai/flows/${role}`, {
      model: selection.name,
      provider: selection.provider,
    })
    const updatedRoles: FlowRole[] = Array.isArray(data?.updated_roles) ? data.updated_roles : [role]
    await loadFlowAISettings()
    emit('notify', t('tm_flow_synced', { roles: updatedRoles.map(flowRoleLabel).join(` ${t('tm_and')} `) }), 'success')
  } catch (err: any) {
    flowSettingsError.value = err.response?.data?.message || err.response?.data?.error || t('tm_flow_sync_failed')
  } finally {
    savingFlowRole.value = ''
  }
}

// A Langflow agent runs on its own flow, or on the AI Engine flow of its tier.
function agentFlowLabel(a: Agent) {
  if (a.langflow_flow_id) return t('tm_agents_own_flow', { id: a.langflow_flow_id })
  const name = (role: FlowRole) => flowSettings[role]?.name || flowSettings[role]?.flow_id || flowRoleLabel(role)
  if (a.audience === 'customer') return name('public')
  if (a.audience === 'staff') return name('internal')
  return `${name('public')} · ${name('internal')}`
}

// ---- loading ----
async function loadCredentials() {
  loadingCreds.value = true
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/settings`)
    Object.assign(creds, parseProviderCredentials(data?.settings))
  } catch {
    // Without saved settings every provider shows "no key".
  } finally {
    loadingCreds.value = false
  }
}

const loadingAny = computed(() => loadingCreds.value || loadingTaskSettings.value || loadingFlowSettings.value)

function ensureTaskCatalogs() {
  const used = new Set<AIProvider | ''>([defaultDraft.provider])
  for (const task of taskAISettings.value) {
    for (const choice of taskPriorityEntries(task)) used.add(choice.provider)
  }
  for (const agent of props.agents || []) {
    if (agent.runtime === 'native' && isAIProvider(agent.provider)) used.add(agent.provider)
  }
  for (const provider of used) ensureCatalog(provider)
}

async function loadAll() {
  const requests = [loadTaskAISettings()]
  if (!props.credentials) requests.push(loadCredentials())
  if (!props.tasksOnly) requests.push(loadFlowAISettings())
  await Promise.all(requests)
  ensureTaskCatalogs()
}

watch([() => props.credentials?.defaultProvider, () => props.credentials?.defaultModel], ([provider, model]) => {
  if (!provider || model === undefined) return
  // The credentials view can derive a model for legacy settings. Re-read the
  // task endpoint because it reports the same effective default used at runtime.
  refreshDefaultAISettings()
})

watch(() => props.tenantId, (next, prev) => {
  if (next && next !== prev) {
    ++defaultSettingsSyncToken
    savingDefault.value = false
    loadAll()
  }
})

onMounted(loadAll)

defineExpose({
  taskAISettings, defaultDraft, defaultSaved, creds, flowSettings, flowSelections, taskSections,
  selectTaskProvider, selectPriorityProvider, setPriorityModel, addTaskFallback, removeTaskFallback, moveTaskPriority,
  loadTaskAISettings, saveTaskAISettings, selectDefaultProvider, saveDefault, saveFlowAISetting, modelItems, agentFlowLabel, providerHint,
})
</script>

<style scoped>
.tm-save-dock {
  position: sticky;
  bottom: 0;
  z-index: 4;
  padding-top: 4px;
  padding-bottom: 12px;
  background: linear-gradient(
    to bottom,
    rgba(var(--v-theme-background), 0) 0%,
    rgb(var(--v-theme-background)) 26px
  );
}

.tm-save-bar {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

.task-priority-row {
  display: grid;
  grid-template-columns: 28px 24px minmax(0, 1fr);
  align-items: start;
  gap: 8px;
  padding: 8px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  background: rgb(var(--v-theme-surface));
  transition: opacity 120ms ease, border-color 120ms ease;
}

.task-priority-row + .task-priority-row {
  margin-top: 8px;
}

.task-priority-row--single {
  grid-template-columns: 28px minmax(0, 1fr);
}

.task-priority-row--dragging {
  opacity: 0.55;
  border-color: rgb(var(--v-theme-primary));
}

.task-priority-number {
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  color: rgb(var(--v-theme-on-primary));
  background: rgb(var(--v-theme-primary));
  font-size: 0.75rem;
  font-weight: 700;
}

.task-priority-handle {
  margin-top: 4px;
  cursor: grab;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.task-priority-handle--disabled {
  cursor: default;
  opacity: 0.35;
}

.task-priority-fields {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 14rem), 1fr));
  align-items: start;
  gap: 8px;
  min-width: 0;
}

.task-priority-actions {
  display: flex;
  align-items: center;
  grid-column: 3;
  justify-self: end;
  padding-top: 2px;
}
</style>
