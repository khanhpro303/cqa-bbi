<template>
  <v-card class="pa-4 pa-sm-6 mb-6" data-testid="task-prompts">
    <div class="text-subtitle-1 font-weight-bold mb-1">
      <v-icon start size="small">mdi-script-text-outline</v-icon>
      {{ $t('task_prompts_title') }}
    </div>
    <div class="text-body-2 text-medium-emphasis mb-3">{{ $t('task_prompts_desc') }}</div>
    <details class="scope-legend mb-4" data-testid="task-prompt-scope-legend">
      <summary class="text-body-2 font-weight-medium">{{ $t('task_prompt_scope_legend') }}</summary>
      <div v-for="scope in SCOPES" :key="scope" class="d-flex align-start ga-2 mb-1">
        <v-chip size="x-small" :color="scopeColor(scope)" variant="tonal" class="flex-shrink-0">{{ $t(`task_prompt_scope_${scope}`) }}</v-chip>
        <span class="text-caption text-medium-emphasis">{{ $t(`task_prompt_scope_${scope}_hint`) }}</span>
      </div>
    </details>

    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ loadError }}</v-alert>

    <div class="prompt-search mb-4">
      <v-text-field
        v-model="search"
        :label="$t('task_prompt_search')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        variant="outlined"
        hide-details
        clearable
        data-testid="task-prompt-search"
      />
      <v-btn v-if="canWrite" color="primary" variant="tonal" prepend-icon="mdi-plus" :disabled="!ruleGroupOptions.length || ruleBusy" data-testid="task-prompt-rule-add" @click="openRuleCreator">
        {{ $t('task_prompt_rule_add') }}
      </v-btn>
    </div>

    <v-expansion-panels v-model="openGroups" multiple variant="accordion" class="catalog">
      <v-expansion-panel v-for="group in groups" :key="group.key" :value="group.key" :data-testid="`task-prompt-group-${group.key}`">
        <v-expansion-panel-title>
          <v-icon :icon="groupIcons[group.key] || 'mdi-script-text-outline'" size="19" class="mr-3 text-medium-emphasis" />
          <span class="group-name">{{ $t(group.label) }}</span>
          <v-chip size="small" variant="tonal" class="ml-2">{{ group.total }}</v-chip>
          <v-chip v-if="group.customized" size="small" color="primary" variant="tonal" class="ml-1">
            {{ t('engine_custom_count', { count: group.customized }) }}
          </v-chip>
        </v-expansion-panel-title>
        <v-expansion-panel-text>
          <!-- Every bot answers with an agent: its own prompt is there. -->
          <div v-if="group.key === 'chatbot'" class="agent-notice" data-testid="agents-prompt-notice">
            <v-icon size="18">mdi-robot-outline</v-icon>
            <span>{{ t('ag_engine_prompts_note') }}</span>
            <v-btn v-if="canOpenAgents" size="small" variant="outlined" :to="`/${tenantId}/ai-agents`">{{ t('ag_engine_open_agents') }}</v-btn>
          </div>
          <template v-if="group.engine.length">
            <v-list density="compact" class="py-0 task-prompt-list">
              <v-list-item v-for="item in group.engine" :key="item.key" :data-testid="`engine-prompt-${item.key}`"
                @click="emit('open-engine-prompt', item.key)">
                <v-list-item-title class="d-flex align-center flex-wrap ga-2">
                  {{ item.title }}
                  <v-chip size="x-small" color="primary" variant="tonal">{{ t('engine_system_prompt') }}</v-chip>
                  <v-chip size="x-small" variant="tonal">{{ t(item.customized ? 'task_prompt_customized' : 'task_prompt_default') }}</v-chip>
                </v-list-item-title>
                <v-list-item-subtitle class="task-prompt-desc">{{ item.description }}</v-list-item-subtitle>
                <template #append><v-icon size="small">{{ item.readonly ? 'mdi-lock-outline' : 'mdi-pencil-outline' }}</v-icon></template>
              </v-list-item>
            </v-list>
            <v-divider class="my-3" />
          </template>
          <div v-if="sectionGroups.includes(group.key)" class="section-rules mb-2" :data-testid="`task-prompt-section-${group.key}`">
            <div class="d-flex align-center flex-wrap ga-2 mb-1">
              <span class="text-caption font-weight-medium">{{ $t('task_prompt_section_rules') }}</span>
              <span class="text-caption text-medium-emphasis">{{ $t(group.key === 'personal_zalo' ? 'task_prompt_section_rules_hint_pz' : 'task_prompt_section_rules_hint') }}</span>
              <v-spacer />
              <v-btn
                v-if="canWrite"
                size="x-small"
                variant="tonal"
                color="primary"
                prepend-icon="mdi-plus"
                :disabled="ruleBusy"
                :data-testid="`task-prompt-section-add-${group.key}`"
                @click="openSectionRuleCreator(group.key)"
              >{{ $t('task_prompt_section_rule_add') }}</v-btn>
            </div>
            <v-list v-if="group.sectionRules.length" density="compact" class="py-0">
              <v-list-item
                v-for="rule in group.sectionRules"
                :key="rule.id"
                class="rule-list-item"
                :data-testid="`task-prompt-rule-${rule.id}`"
                @click="openRuleEditor(rule)"
              >
                <v-list-item-title class="d-flex align-center flex-wrap ga-2">
                  {{ rule.title }}
                  <v-chip size="x-small" :color="rule.disabled ? 'grey' : 'primary'" variant="tonal">
                    {{ rule.disabled ? $t('task_prompt_rule_disabled') : $t('task_prompt_rule_custom') }}
                  </v-chip>
                  <v-chip size="x-small" :color="rule.tools?.length ? 'teal' : 'indigo'" variant="tonal" :data-testid="`task-prompt-rule-gate-${rule.id}`">
                    {{ rule.tools?.length ? $t('task_prompt_when_tools', { tools: toolLabels(rule.tools) }) : $t('task_prompt_every_agent') }}
                  </v-chip>
                  <v-chip v-if="!rule.tools?.length && rule.ai_tools?.length" size="x-small" color="purple" variant="tonal" :data-testid="`task-prompt-rule-ai-tools-${rule.id}`">
                    <v-icon start size="12">mdi-auto-fix</v-icon>
                    {{ $t('task_prompt_rule_ai_tools', { tools: toolLabels(rule.ai_tools) }) }}
                  </v-chip>
                </v-list-item-title>
                <v-list-item-subtitle class="task-prompt-desc rule-list-value">{{ rule.value }}</v-list-item-subtitle>
                <template #append><v-icon size="small">{{ canWrite ? 'mdi-pencil-outline' : 'mdi-eye-outline' }}</v-icon></template>
              </v-list-item>
            </v-list>
            <div v-else class="text-caption text-medium-emphasis">{{ $t('task_prompt_section_rules_empty') }}</div>
            <v-divider class="mt-2" />
          </div>
          <v-list density="compact" class="py-0 task-prompt-list">
            <template v-for="task in group.tasks" :key="task.prompt.key">
            <v-list-item :data-testid="`task-prompt-${task.prompt.key}`" @click="openEditor(task.prompt)">
              <v-list-item-title class="d-flex align-center flex-wrap ga-2">
                {{ task.prompt.title }}
                <v-chip size="x-small" :color="task.prompt.customized ? 'primary' : undefined" variant="tonal">
                  {{ task.prompt.customized ? $t('task_prompt_customized') : $t('task_prompt_default') }}
                </v-chip>
                <v-chip v-if="task.rules.length" size="x-small" color="primary" variant="tonal" :data-testid="`task-prompt-rule-count-${task.prompt.key}`">
                  {{ $t('task_prompt_rule_count', { count: task.rules.length }) }}
                </v-chip>
                <v-chip v-if="task.prompt.scope" size="x-small" :color="scopeColor(task.prompt.scope)" variant="tonal" :data-testid="`task-prompt-scope-${task.prompt.key}`">
                  {{ $t(`task_prompt_scope_${task.prompt.scope}`) }}
                </v-chip>
              </v-list-item-title>
              <v-list-item-subtitle class="task-prompt-desc">{{ task.prompt.description }}</v-list-item-subtitle>
              <v-list-item-subtitle v-if="task.prompt.scope === 'tool' && task.prompt.tools?.length" class="task-prompt-desc text-teal" :data-testid="`task-prompt-tools-${task.prompt.key}`">
                {{ $t('task_prompt_when_tools', { tools: toolLabels(task.prompt.tools) }) }}
              </v-list-item-subtitle>
              <template #append>
                <v-icon size="small">{{ canWrite ? 'mdi-pencil-outline' : 'mdi-eye-outline' }}</v-icon>
              </template>
            </v-list-item>
            <v-list-item
              v-for="rule in task.rules"
              :key="rule.id"
              class="rule-list-item ml-6"
              :data-testid="`task-prompt-rule-${rule.id}`"
              @click="openRuleEditor(rule)"
            >
              <v-list-item-title class="d-flex align-center flex-wrap ga-2">
                {{ rule.title }}
                <v-chip size="x-small" :color="rule.disabled ? 'grey' : 'primary'" variant="tonal">
                  {{ rule.disabled ? $t('task_prompt_rule_disabled') : $t('task_prompt_rule_custom') }}
                </v-chip>
              </v-list-item-title>
              <v-list-item-subtitle class="task-prompt-desc rule-list-value">{{ rule.value }}</v-list-item-subtitle>
              <template #append><v-icon size="small">{{ canWrite ? 'mdi-pencil-outline' : 'mdi-eye-outline' }}</v-icon></template>
            </v-list-item>
            </template>
          </v-list>
        </v-expansion-panel-text>
      </v-expansion-panel>
    </v-expansion-panels>
    <div v-if="search && !groups.length" class="text-body-2 text-medium-emphasis mt-2">{{ $t('task_prompt_search_empty') }}</div>

    <v-dialog v-model="editorOpen" max-width="900px" persistent scrollable>
      <v-card v-if="editing">
        <v-card-title class="d-flex align-center text-wrap">
          <v-icon start>mdi-script-text-outline</v-icon>
          {{ editing.title }}
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cancel')" :disabled="saving" @click="editorOpen = false" />
        </v-card-title>
        <v-card-text>
          <div v-if="!editing.run_when" class="text-body-2 text-medium-emphasis mb-3">{{ editing.description }}</div>
          <v-alert v-if="editing.run_when" type="info" variant="tonal" density="compact" class="mb-3">{{ $t('task_prompt_run_when', { condition: editing.run_when }) }}</v-alert>
          <div v-if="editing.required?.length" class="mb-3" data-testid="task-prompt-required">
            <span class="text-caption font-weight-medium mr-1">{{ $t('task_prompt_required') }}</span>
            <v-chip
              v-for="r in editing.required"
              :key="r"
              size="small"
              :color="draft.includes(r) ? 'success' : 'error'"
              variant="tonal"
              class="mr-1 required-marker"
            >
              <code>{{ r }}</code>
            </v-chip>
            <div class="text-caption text-medium-emphasis mt-1">{{ isMessage ? $t('task_prompt_message_required_hint') : $t('task_prompt_required_hint') }}</div>
          </div>
          <div v-if="isMessage && editing.placeholders?.length" class="mb-3" data-testid="task-prompt-placeholders">
            <div class="text-caption font-weight-medium mb-1">{{ $t('task_prompt_placeholders') }}</div>
            <div v-for="ph in editing.placeholders" :key="ph.name" class="d-flex align-center ga-2 mb-1">
              <v-chip size="small" variant="tonal" color="primary" class="placeholder-chip" @click="insertPlaceholder(ph.name)">
                <code>{{ '{' + ph.name + '}' }}</code>
              </v-chip>
              <span class="text-caption">{{ ph.description }}</span>
            </div>
            <div class="text-caption text-medium-emphasis">{{ $t('task_prompt_placeholders_hint') }}</div>
          </div>
          <v-textarea
            ref="textareaRef"
            v-model="draft"
            :label="isMessage ? $t('task_prompt_message_text') : $t('task_prompt_instructions')"
            :rows="isMessage ? 8 : 16"
            variant="outlined"
            :class="isMessage ? 'message-textarea' : 'prompt-textarea'"
            data-testid="task-prompt-textarea"
            :readonly="!canWrite"
          />
          <template v-if="isMessage">
            <div v-if="unknownPlaceholders.length" class="text-caption text-warning mb-2" data-testid="task-prompt-unknown">
              {{ $t('task_prompt_unknown_placeholders', { names: unknownPlaceholders.join(', ') }) }}
            </div>
            <div class="d-flex align-center mb-1">
              <span class="text-caption font-weight-medium">{{ $t('task_prompt_preview') }}</span>
              <v-spacer />
              <v-switch
                v-if="lineConditions.length"
                v-model="previewConditions"
                :label="$t('task_prompt_preview_condition')"
                density="compact"
                hide-details
                color="primary"
                data-testid="task-prompt-preview-switch"
              />
            </div>
            <pre class="message-preview pa-3 rounded" data-testid="task-prompt-preview">{{ preview }}</pre>
          </template>
          <template v-if="editing.format">
            <div class="text-caption font-weight-medium mb-1">{{ $t('task_prompt_fixed_format') }}</div>
            <pre class="fixed-format pa-3 rounded">{{ editing.format }}</pre>
            <div class="text-caption text-medium-emphasis mt-1">{{ $t('task_prompt_fixed_format_hint') }}</div>
          </template>
        </v-card-text>
        <v-card-actions class="flex-wrap ga-1">
          <v-btn v-if="canWrite" variant="text" :disabled="draft === editing.default" @click="draft = editing.default">
            {{ $t('task_prompt_reset') }}
          </v-btn>
          <v-btn variant="text" prepend-icon="mdi-eye-outline" data-testid="task-prompt-preview-open" @click="openFullPreview(editing.key)">
            {{ $t('task_prompt_full_preview') }}
          </v-btn>
          <v-spacer />
          <v-btn variant="outlined" :disabled="saving" @click="editorOpen = false">{{ $t('cancel') }}</v-btn>
          <v-btn v-if="canWrite" color="primary" variant="flat" :loading="saving" :disabled="!draft.trim() || missingRequired.length > 0" @click="saveDraft">
            {{ $t('save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="ruleEditorOpen" max-width="760px" persistent>
      <v-card>
        <v-card-title class="d-flex align-center text-wrap">
          <v-icon start>mdi-text-box-plus-outline</v-icon>
          {{ editingRule ? $t('task_prompt_rule_edit') : $t('task_prompt_rule_add') }}
          <v-spacer />
          <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cancel')" :disabled="ruleBusy" @click="ruleEditorOpen = false" />
        </v-card-title>
        <v-card-text>
          <v-btn-toggle v-model="ruleMode" mandatory density="comfortable" color="primary" variant="outlined" divided class="mb-2" :disabled="!canWrite" data-testid="task-prompt-rule-mode">
            <v-btn value="section" size="small" data-testid="task-prompt-rule-mode-section">{{ $t('task_prompt_rule_mode_section') }}</v-btn>
            <v-btn value="task" size="small" data-testid="task-prompt-rule-mode-task">{{ $t('task_prompt_rule_mode_task') }}</v-btn>
          </v-btn-toggle>
          <div class="text-body-2 text-medium-emphasis mb-4">{{ ruleMode === 'section' ? $t('task_prompt_rule_desc_section') : $t('task_prompt_rule_desc') }}</div>
          <v-select
            ref="ruleGroupSelectRef"
            v-model="ruleGroup"
            :items="ruleGroupOptions"
            item-title="title"
            item-value="value"
            :label="$t('task_prompt_rule_group')"
            :menu-props="ruleGroupMenuProps"
            :list-props="{ lines: false }"
            variant="outlined"
            density="comfortable"
            data-testid="task-prompt-rule-group"
            :disabled="!canWrite"
            @update:menu="onRuleSelectMenuToggle('group', $event)"
          >
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="undefined" density="comfortable" class="rule-select-option">
                <v-list-item-title class="text-body-2 rule-select-option-title">{{ item.title }}</v-list-item-title>
                <template v-if="ruleGroup === item.value" #append>
                  <v-icon size="18" color="primary" class="ml-3">mdi-check</v-icon>
                </template>
              </v-list-item>
            </template>
          </v-select>
          <v-autocomplete
            v-if="ruleMode === 'section'"
            v-model="ruleTools"
            :items="toolOptions"
            item-title="title"
            item-value="value"
            :label="$t('task_prompt_rule_tools')"
            :hint="$t('task_prompt_rule_tools_hint')"
            persistent-hint
            multiple
            chips
            closable-chips
            clearable
            variant="outlined"
            density="comfortable"
            class="mb-4"
            data-testid="task-prompt-rule-tools"
            :disabled="!canWrite"
          />
          <v-select
            v-if="ruleMode === 'task'"
            ref="ruleTaskSelectRef"
            v-model="ruleTaskKey"
            :items="ruleTaskOptions"
            item-title="title"
            item-value="value"
            :label="$t('task_prompt_rule_task')"
            :disabled="!ruleGroup || !canWrite"
            :menu-props="ruleTaskMenuProps"
            :list-props="{ lines: false }"
            variant="outlined"
            density="comfortable"
            data-testid="task-prompt-rule-task"
            @update:menu="onRuleSelectMenuToggle('task', $event)"
          >
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="undefined" :subtitle="undefined" density="comfortable" class="rule-select-option rule-task-option">
                <v-list-item-title class="text-body-2 font-weight-medium rule-select-option-title">{{ item.title }}</v-list-item-title>
                <v-list-item-subtitle v-if="item.subtitle" class="text-caption rule-task-option-subtitle mt-1">{{ item.subtitle }}</v-list-item-subtitle>
                <template v-if="ruleTaskKey === item.value" #append>
                  <v-icon size="18" color="primary" class="ml-3">mdi-check</v-icon>
                </template>
              </v-list-item>
            </template>
          </v-select>
          <div v-if="ruleMode === 'task'" class="text-caption text-medium-emphasis mb-3">{{ $t('task_prompt_rule_eligible_hint') }}</div>
          <v-alert v-if="ruleMode === 'section' && sectionTarget" type="info" variant="tonal" density="compact" class="mb-4" data-testid="task-prompt-rule-section-when">
            {{ sectionWhen }}
          </v-alert>
          <v-alert v-else-if="ruleTarget" type="info" variant="tonal" density="compact" class="mb-4" data-testid="task-prompt-rule-run-when">
            {{ $t('task_prompt_run_when', { condition: ruleTarget.run_when }) }}
          </v-alert>
          <v-alert v-else-if="legacyIneligibleTarget" type="warning" variant="tonal" density="compact" class="mb-4" data-testid="task-prompt-rule-ineligible">
            {{ $t('task_prompt_rule_legacy_ineligible') }}
          </v-alert>
          <v-text-field
            v-model="ruleTitle"
            :label="$t('task_prompt_rule_title')"
            :error-messages="ruleTitleLength > 120 ? [$t('task_prompt_rule_title_too_long')] : []"
            variant="outlined"
            data-testid="task-prompt-rule-title"
            :readonly="!canWrite"
          />
          <v-textarea
            v-model="ruleValue"
            :label="$t('task_prompt_rule_text')"
            :rows="10"
            auto-grow
            :max-rows="18"
            :error-messages="draftCharacterLength > ruleCharacterLimit ? [$t('task_prompt_rule_budget_exceeded', { total: draftCharacterLength, limit: ruleCharacterLimit })] : (ruleCharacterTotal > ruleCharacterLimit ? [$t('task_prompt_rule_budget_exceeded', { total: ruleCharacterTotal, limit: ruleCharacterLimit })] : [])"
            variant="outlined"
            class="prompt-textarea"
            data-testid="task-prompt-rule-text"
            :readonly="!canWrite"
          />
          <div class="d-flex flex-wrap align-center ga-3 mb-2">
            <v-switch v-model="ruleDisabled" :label="$t('task_prompt_rule_enabled')" :true-value="false" :false-value="true" color="primary" hide-details :disabled="!canWrite" data-testid="task-prompt-rule-enabled" />
            <v-text-field v-model.number="rulePosition" type="number" min="0" :label="$t('task_prompt_rule_position')" variant="outlined" density="compact" hide-details style="max-width: 180px" :readonly="!canWrite" data-testid="task-prompt-rule-position" />
          </div>
          <div class="text-caption" :class="ruleCharacterTotal > ruleCharacterLimit ? 'text-error' : 'text-medium-emphasis'" data-testid="task-prompt-rule-budget">
            {{ $t('task_prompt_rule_budget', { total: ruleCharacterTotal, limit: ruleCharacterLimit, tokens: ruleTokenEstimate }) }}
          </div>
          <v-progress-linear v-if="ruleRevisionsLoading" indeterminate color="primary" class="mt-4" />
          <div v-if="ruleRevisions.length" class="mt-5" data-testid="task-prompt-rule-history">
            <div class="text-caption font-weight-medium mb-1">{{ $t('task_prompt_rule_history') }}</div>
            <v-list density="compact" class="rule-history-list">
              <v-list-item v-for="revision in ruleRevisions" :key="revision.id" :data-testid="`task-prompt-rule-revision-${revision.id}`" @click="restoreRuleRevision(revision)">
                <v-list-item-title>{{ revision.rule.title }}</v-list-item-title>
                <v-list-item-subtitle>{{ formatRevisionTime(revision.created_at) }}</v-list-item-subtitle>
                <template #append><v-icon size="small">mdi-history</v-icon></template>
              </v-list-item>
            </v-list>
            <div class="text-caption text-medium-emphasis mt-1">{{ $t('task_prompt_rule_history_hint') }}</div>
          </div>
          <div v-else-if="ruleRevisionsError" class="text-caption text-error mt-3">{{ $t('task_prompt_rule_history_failed') }}</div>
        </v-card-text>
        <v-card-actions class="flex-wrap ga-1">
          <v-btn v-if="editingRule && canWrite" color="error" variant="text" :disabled="ruleBusy" data-testid="task-prompt-rule-delete" @click="deleteConfirmOpen = true">
            {{ $t('delete') }}
          </v-btn>
          <v-btn v-if="ruleTarget && ruleMode === 'task'" variant="text" prepend-icon="mdi-eye-outline" @click="openFullPreview(ruleTarget.key)">
            {{ $t('task_prompt_full_preview') }}
          </v-btn>
          <v-spacer />
          <v-btn variant="outlined" :disabled="ruleBusy" @click="ruleEditorOpen = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="savingRule" :disabled="!canSaveRule" data-testid="task-prompt-rule-save" @click="saveRule">
            {{ $t('save') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="previewOpen" max-width="900px" :aria-labelledby="previewTitleID">
      <v-card>
        <v-card-title :id="previewTitleID" class="d-flex align-center">
          <v-icon start>mdi-eye-outline</v-icon>{{ $t('task_prompt_full_preview') }}
          <v-spacer /><v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t('cancel')" @click="previewOpen = false" />
        </v-card-title>
        <v-card-text>
          <v-progress-linear v-if="previewLoading" indeterminate color="primary" class="mb-3" />
          <v-alert v-if="previewError" type="error" variant="tonal" density="compact" class="mb-3">{{ previewError }}</v-alert>
          <v-alert type="info" variant="tonal" density="compact" class="mb-3">{{ $t('task_prompt_preview_saved_hint') }}</v-alert>
          <pre v-if="previewText" class="fixed-format pa-3 rounded" data-testid="task-prompt-full-preview">{{ previewText }}</pre>
        </v-card-text>
        <v-card-actions>
          <v-btn v-if="canWrite && canOpenAgents" color="primary" variant="tonal" :to="`/${tenantId}/ai-agents`" prepend-icon="mdi-flask-outline">{{ $t('task_prompt_try_agents') }}</v-btn>
          <v-spacer /><v-btn variant="outlined" @click="previewOpen = false">{{ $t('cm_close') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="deleteConfirmOpen" max-width="480px" :persistent="deletingRule">
      <v-card>
        <v-card-title>{{ $t('task_prompt_rule_delete_title') }}</v-card-title>
        <v-card-text>{{ $t('task_prompt_rule_delete_confirm', { title: editingRule?.title || '' }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="outlined" :disabled="deletingRule" @click="deleteConfirmOpen = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deletingRule" data-testid="task-prompt-rule-delete-confirm" @click="deleteRule">
            {{ $t('delete') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack" :color="snackColor" timeout="2500">{{ snackText }}</v-snackbar>
  </v-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { foldText } from './ai-agents/agentRules'

export interface TaskPlaceholder {
  name: string
  description: string
  example?: string
  // The placeholder prints nothing; its line shows only when the condition holds.
  line?: boolean
}

export interface TaskPrompt {
  key: string
  group: string
  title: string
  description: string
  default: string
  format: string
  // Markers the code reads in the bot's answer; an edit must keep them.
  required?: string[]
  // 'message': text sent to people as is, with {name} placeholders.
  kind?: string
  placeholders?: TaskPlaceholder[]
  value: string
  customized: boolean
  rule_eligible?: boolean
  run_when?: string
  // How the prompt reaches the AI: shared | tool | standalone | message.
  scope?: string
  // Tools that unlock a 'tool' prompt.
  tools?: string[]
}

export interface CustomPromptRule {
  id: string
  group: string
  task_key: string
  title: string
  value: string
  disabled: boolean
  position: number
  // Section rules (no task_key): added when the agent has one of them; none = every agent.
  tools?: string[]
  // Section rules without tools: the tools the tenant's AI found the rule is
  // about (set by the server). An agent reading guides on demand gets the
  // rule with the first result of one of them; every agent still gets it.
  ai_tools?: string[]
}

interface PromptRuleRevision {
  id: string
  created_at: string
  rule: CustomPromptRule
}

// The two CRM system prompts are backed by the engine settings endpoint.
// They participate in search and grouping, never in task-specific rules or saves.
export interface EnginePrompt {
  key: 'crm_analysis' | 'messenger_insights'
  group: 'crm'
  title: string
  description: string
  value: string
  default: string
  hint: string
  readonly: boolean
}

const props = defineProps<{
  tenantId: string
  canOpenAgents?: boolean
  enginePrompts?: EnginePrompt[]
}>()
const emit = defineEmits<{ 'open-engine-prompt': [key: EnginePrompt['key']] }>()
const { t, locale } = useI18n()

const prompts = ref<TaskPrompt[]>([])
const rules = ref<CustomPromptRule[]>([])
const loadError = ref('')
const editorOpen = ref(false)
const editing = ref<TaskPrompt | null>(null)
const draft = ref('')
const saving = ref(false)
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
const ruleEditorOpen = ref(false)
const editingRule = ref<CustomPromptRule | null>(null)
const ruleGroup = ref('')
const ruleTaskKey = ref('')
// 'section': a rule of its own under the section, added to the answering
// agent's prompt; 'task': appended to one task prompt.
const ruleMode = ref<'section' | 'task'>('task')
const ruleTools = ref<string[]>([])
const sectionGroups = ref<string[]>([])
const toolNames = ref<string[]>([])
const SCOPES = ['shared', 'tool', 'standalone', 'message'] as const
const ruleTitle = ref('')
const ruleValue = ref('')
const ruleDisabled = ref(false)
const rulePosition = ref(0)
const savingRule = ref(false)
const deleteConfirmOpen = ref(false)
const deletingRule = ref(false)
const ruleRevisions = ref<PromptRuleRevision[]>([])
const ruleRevisionsLoading = ref(false)
const ruleRevisionsError = ref(false)
const canWrite = ref(false)
const ruleCharacterLimit = ref(4000)
const previewOpen = ref(false)
const previewLoading = ref(false)
const previewText = ref('')
const previewError = ref('')
const previewTaskKey = ref('')
const previewTitleID = useId()
let tenantRevision = 0
let ruleRevisionRequest = 0
let previewRequest = 0
let preserveRuleTaskOnNextGroupChange = false

const groupLabels: Record<string, string> = {
  chat_memory: 'task_prompt_group_chat_memory',
  chatbot: 'task_prompt_group_chatbot',
  erp: 'task_prompt_group_erp',
  complaints: 'task_prompt_group_complaints',
  personal_zalo: 'task_prompt_group_personal_zalo',
  knowledge: 'task_prompt_group_knowledge',
  alerts: 'task_prompt_group_alerts',
  internal_work: 'task_prompt_group_internal_work',
  reports: 'task_prompt_group_reports',
  crm: 'task_prompt_group_crm',
  reconciliation: 'task_prompt_group_reconciliation',
  sales: 'task_prompt_group_sales',
}

const groupIcons: Record<string, string> = {
  chatbot: 'mdi-robot-outline', crm: 'mdi-account-box-outline', chat_memory: 'mdi-message-text-outline',
  erp: 'mdi-database-search-outline', complaints: 'mdi-comment-alert-outline', personal_zalo: 'mdi-chat-outline',
  knowledge: 'mdi-book-open-outline', reports: 'mdi-chart-box-outline', alerts: 'mdi-bell-outline',
  internal_work: 'mdi-briefcase-outline', reconciliation: 'mdi-invoice-text-outline', sales: 'mdi-store-outline',
}

const search = ref<string | null>('')
const openGroups = ref<string[]>([])

function matches(p: TaskPrompt | CustomPromptRule | EnginePrompt, q: string) {
  const description = 'description' in p ? p.description : ''
  const key = 'key' in p ? p.key : p.task_key
  const group = groupLabels[p.group]
  return [p.title, description, key, group ? t(group) : p.group, p.value]
    .some(text => text && foldText(text).includes(q))
}

function scopeColor(scope?: string) {
  return ({ shared: 'indigo', tool: 'teal', standalone: 'grey', message: 'brown' } as Record<string, string>)[scope || ''] || 'grey'
}

function toolLabel(name: string) {
  const key = `ag_tool_${name}`
  const label = t(key)
  return label && label !== key ? label : name
}

function toolLabels(names: string[]) {
  return names.map(toolLabel).join(', ')
}

const toolOptions = computed(() => toolNames.value.map(value => ({ value, title: toolLabel(value) })))

const groups = computed(() => {
  const q = foldText(search.value || '')
  const order: string[] = []
  const byGroup: Record<string, Array<{ prompt: TaskPrompt, rules: CustomPromptRule[] }>> = {}
  const sectionByGroup: Record<string, CustomPromptRule[]> = {}
  const engineByGroup: Record<string, Array<EnginePrompt & { customized: boolean }>> = {}
  for (const item of props.enginePrompts || []) {
    if (q && !matches(item, q)) continue
    if (!engineByGroup[item.group]) {
      engineByGroup[item.group] = []
      byGroup[item.group] = []
      order.push(item.group)
    }
    engineByGroup[item.group].push({ ...item, customized: item.value.trim() !== item.default.trim() })
  }
  for (const rule of rules.value) {
    if (rule.task_key || (q && !matches(rule, q))) continue
    ;(sectionByGroup[rule.group] ||= []).push(rule)
  }
  for (const list of Object.values(sectionByGroup)) list.sort((a, b) => a.position - b.position)
  for (const prompt of prompts.value) {
    const taskRules = rules.value
      .filter(rule => rule.task_key === prompt.key)
      .sort((a, b) => a.position - b.position)
    if (q && !matches(prompt, q) && !taskRules.some(rule => matches(rule, q))) continue
    if (!byGroup[prompt.group]) {
      byGroup[prompt.group] = []
      order.push(prompt.group)
    }
    byGroup[prompt.group].push({ prompt, rules: taskRules })
  }
  for (const key of Object.keys(sectionByGroup)) {
    if (!byGroup[key]) {
      byGroup[key] = []
      order.push(key)
    }
  }
  // The chatbot's rules come first, then the group of the engine prompts.
  const listed = order.includes('chatbot') ? ['chatbot', ...order.filter(key => key !== 'chatbot')] : order
  return listed.map(key => ({
    engine: engineByGroup[key] || [],
    key, label: groupLabels[key] || key, tasks: byGroup[key], sectionRules: sectionByGroup[key] || [],
    total: byGroup[key].reduce((count, task) => count + 1 + task.rules.length, 0)
      + (sectionByGroup[key]?.length || 0) + (engineByGroup[key]?.length || 0),
    customized: byGroup[key].reduce((count, task) => count + (task.prompt.customized ? 1 : 0) + task.rules.length, 0)
      + (sectionByGroup[key]?.length || 0)
      + (engineByGroup[key]?.filter(item => item.customized).length || 0),
  }))
})

const DEFAULT_RULE_MENU_MAX_WIDTH = 712
type RuleSelectKind = 'group' | 'task'
const ruleGroupSelectRef = ref<any>(null)
const ruleTaskSelectRef = ref<any>(null)
const ruleMenuWidth = ref<Record<RuleSelectKind, number>>({
  group: DEFAULT_RULE_MENU_MAX_WIDTH,
  task: DEFAULT_RULE_MENU_MAX_WIDTH,
})
const ruleMenuOpen = ref<Record<RuleSelectKind, boolean>>({
  group: false,
  task: false,
})

const ruleGroupMenuProps = computed(() => ({
  maxWidth: ruleMenuWidth.value.group,
  maxHeight: 320,
}))

const ruleTaskMenuProps = computed(() => ({
  maxWidth: ruleMenuWidth.value.task,
  maxHeight: 360,
}))

function syncRuleSelectMenuWidth(kind: RuleSelectKind) {
  const selectRef = kind === 'group' ? ruleGroupSelectRef.value : ruleTaskSelectRef.value
  const rootEl = selectRef?.$el as HTMLElement | undefined
  const fieldEl = rootEl?.querySelector?.('.v-field') as HTMLElement | null | undefined
  const targetEl = fieldEl || rootEl
  const width = targetEl?.offsetWidth || Math.round(targetEl?.getBoundingClientRect?.().width || 0)
  if (width > 0) ruleMenuWidth.value[kind] = width
}

function syncOpenRuleMenuWidths() {
  if (ruleMenuOpen.value.group) syncRuleSelectMenuWidth('group')
  if (ruleMenuOpen.value.task) syncRuleSelectMenuWidth('task')
}

function onRuleSelectMenuToggle(kind: RuleSelectKind, open: boolean) {
  ruleMenuOpen.value[kind] = open
  if (open) syncRuleSelectMenuWidth(kind)
}

watch(() => ruleMenuOpen.value.group || ruleMenuOpen.value.task, (anyOpen) => {
  if (typeof window === 'undefined') return
  if (anyOpen) window.addEventListener('resize', syncOpenRuleMenuWidths, { passive: true })
  else window.removeEventListener('resize', syncOpenRuleMenuWidths)
})

onBeforeUnmount(() => {
  if (typeof window !== 'undefined') window.removeEventListener('resize', syncOpenRuleMenuWidths)
})

const ruleGroupOptions = computed(() => {
  const eligibleGroups = ruleMode.value === 'section'
    ? new Set(sectionGroups.value)
    : new Set(prompts.value.filter(p => p.rule_eligible === true).map(p => p.group))
  return [...eligibleGroups].map(value => ({ value, title: t(groupLabels[value] || value) }))
})

const sectionTarget = computed(() => ruleMode.value === 'section' && sectionGroups.value.includes(ruleGroup.value))
const sectionWhen = computed(() => {
  const where = ruleGroup.value === 'personal_zalo' ? t('task_prompt_section_where_pz') : t('task_prompt_section_where')
  return ruleTools.value.length
    ? t('task_prompt_section_when_tools', { where, tools: toolLabels(ruleTools.value) })
    : t('task_prompt_section_when_all', { where })
})
// The rules sharing the budget of the one being edited: the task's, or the section's.
function sameTarget(rule: CustomPromptRule) {
  return ruleMode.value === 'section'
    ? !rule.task_key && rule.group === ruleGroup.value
    : rule.task_key === ruleTaskKey.value
}

const ruleTaskOptions = computed(() => prompts.value
  .filter(p => p.group === ruleGroup.value && p.rule_eligible === true)
  .map(p => ({ value: p.key, title: p.title, subtitle: p.run_when || '' })))

const ruleTarget = computed(() => prompts.value.find(p =>
  p.key === ruleTaskKey.value && p.group === ruleGroup.value && p.rule_eligible === true,
))
const legacyIneligibleTarget = computed(() => editingRule.value && prompts.value.find(p =>
  p.key === ruleTaskKey.value && p.group === ruleGroup.value && p.rule_eligible !== true,
))
const ruleBusy = computed(() => savingRule.value || deletingRule.value)
const ruleTitleLength = computed(() => [...ruleTitle.value.trim()].length)
const ruleValueLength = computed(() => [...ruleValue.value.trim()].length)
const draftCharacterLength = computed(() => ruleTitleLength.value + ruleValueLength.value + 3)
const hasRuleTarget = computed(() => ruleMode.value === 'section' ? sectionTarget.value : Boolean(ruleTarget.value))
const ruleCharacterTotal = computed(() => {
  if (!hasRuleTarget.value) return 0
  const otherRules = rules.value.filter(rule => sameTarget(rule) && rule.id !== editingRule.value?.id && !rule.disabled)
  const total = otherRules.reduce((sum, rule) => sum + [...rule.title.trim()].length + [...rule.value.trim()].length + 3, 0)
  return ruleDisabled.value ? total : total + ruleTitleLength.value + ruleValueLength.value + 3
})
const ruleTokenEstimate = computed(() => {
  if (!hasRuleTarget.value) return 0
  const encoder = new TextEncoder()
  const otherRules = rules.value.filter(rule => sameTarget(rule) && rule.id !== editingRule.value?.id && !rule.disabled)
  const bytes = otherRules.reduce((sum, rule) => sum + encoder.encode(rule.title.trim()).length + encoder.encode(rule.value.trim()).length + 3, 0)
  const current = ruleDisabled.value ? 0 : encoder.encode(ruleTitle.value.trim()).length + encoder.encode(ruleValue.value.trim()).length + 3
  return Math.ceil((bytes + current) / 4)
})
const canSaveRule = computed(() => hasRuleTarget.value && !ruleBusy.value
  && canWrite.value
  && ruleTitleLength.value > 0 && ruleTitleLength.value <= 120
  && ruleValueLength.value > 0 && draftCharacterLength.value <= ruleCharacterLimit.value
  && (ruleDisabled.value || ruleCharacterTotal.value <= ruleCharacterLimit.value))

watch(ruleMode, () => {
  // An existing rule keeps its section, even one no longer offered.
  if (editingRule.value) return
  if (!ruleGroupOptions.value.some(g => g.value === ruleGroup.value)) ruleGroup.value = ruleGroupOptions.value[0]?.value || ''
})

watch(ruleGroup, () => {
  if (preserveRuleTaskOnNextGroupChange) {
    preserveRuleTaskOnNextGroupChange = false
    return
  }
  if (!ruleTaskOptions.value.some(p => p.value === ruleTaskKey.value)) ruleTaskKey.value = ''
})

watch(ruleEditorOpen, (open) => {
  if (!open) {
    ruleMenuOpen.value.group = false
    ruleMenuOpen.value.task = false
    ruleRevisionRequest++
    ruleRevisionsLoading.value = false
  }
})

watch(previewOpen, (open) => {
  if (!open) {
    previewRequest++
    previewLoading.value = false
  }
})

// Searching opens every group that has a match.
watch([search, groups], ([q], [prev]) => {
  if ((q || '').trim()) openGroups.value = groups.value.map(g => g.key)
  else if (prev) openGroups.value = []
})

const isMessage = computed(() => editing.value?.kind === 'message')
const textareaRef = ref<any>(null)
const previewConditions = ref(false)
const lineConditions = computed(() => (editing.value?.placeholders || []).filter(p => p.line).map(p => p.name))

// Mirrors engine.FillMessageTemplate: lines are picked first, then values go
// in one pass so a value is never read as template.
function fillMessageTemplate(template: string, vars: Record<string, string>, show: Record<string, boolean>) {
  const kept: string[] = []
  for (let line of template.split('\n')) {
    let keep = true
    for (const [name, on] of Object.entries(show)) {
      const token = `{${name}}`
      if (line.includes(token)) {
        keep = keep && on
        line = line.split(token).join('')
      }
    }
    if (keep) kept.push(line)
  }
  return kept.join('\n').replace(/\{([a-z0-9_]+)\}/g, (m, name: string) => (name in vars ? vars[name] : m))
}

const preview = computed(() => {
  const vars: Record<string, string> = {}
  const show: Record<string, boolean> = {}
  for (const p of editing.value?.placeholders || []) {
    if (p.line) show[p.name] = previewConditions.value
    else vars[p.name] = p.example || ''
  }
  return fillMessageTemplate(draft.value, vars, show)
})

const unknownPlaceholders = computed(() => {
  const known = new Set((editing.value?.placeholders || []).map(p => p.name))
  const found = [...draft.value.matchAll(/\{([a-z0-9_]+)\}/g)].map(m => m[1]).filter(n => !known.has(n))
  return [...new Set(found)].map(n => `{${n}}`)
})

function insertPlaceholder(name: string) {
  const token = `{${name}}`
  const el: HTMLTextAreaElement | undefined = textareaRef.value?.$el?.querySelector?.('textarea')
  const at = el && typeof el.selectionStart === 'number' ? el.selectionStart : draft.value.length
  draft.value = draft.value.slice(0, at) + token + draft.value.slice(el?.selectionEnd ?? at)
}

const missingRequired = computed(() => (editing.value?.required || []).filter(r => !draft.value.includes(r)))

async function load() {
  const revision = ++tenantRevision
  ruleRevisionRequest++
  previewRequest++
  const tenant = props.tenantId
  prompts.value = []
  rules.value = []
  sectionGroups.value = []
  toolNames.value = []
  editing.value = null
  editingRule.value = null
  editorOpen.value = false
  ruleEditorOpen.value = false
  deleteConfirmOpen.value = false
  saving.value = false
  savingRule.value = false
  deletingRule.value = false
  ruleRevisions.value = []
  ruleRevisionsLoading.value = false
  ruleRevisionsError.value = false
  canWrite.value = false
  ruleCharacterLimit.value = 4000
  previewOpen.value = false
  previewLoading.value = false
  previewText.value = ''
  previewError.value = ''
  previewTaskKey.value = ''
  snack.value = false
  loadError.value = ''
  if (!tenant) return
  try {
    const { data } = await api.get(`/tenants/${tenant}/settings/ai-prompts`)
    if (revision !== tenantRevision) return
    prompts.value = Array.isArray(data?.data) ? data.data : []
    rules.value = Array.isArray(data?.rules) ? data.rules.map((rule: CustomPromptRule) => ({
      ...rule, disabled: rule.disabled === true, position: Number.isFinite(rule.position) ? rule.position : 0,
    })) : []
    canWrite.value = data?.can_write === true
    sectionGroups.value = Array.isArray(data?.section_rule_groups) ? data.section_rule_groups : []
    toolNames.value = Array.isArray(data?.tools) ? data.tools : []
    if (Number.isFinite(data?.rule_character_limit) && data.rule_character_limit > 0) ruleCharacterLimit.value = data.rule_character_limit
  } catch {
    if (revision === tenantRevision) loadError.value = t('task_prompts_load_failed')
  }
}

function openRuleCreator() {
  openNewRule(sectionGroups.value.length ? 'section' : 'task', '')
}

function openSectionRuleCreator(group: string) {
  openNewRule('section', group)
}

function openNewRule(mode: 'section' | 'task', group: string) {
  if (!canWrite.value || ruleBusy.value) return
  ruleMode.value = mode
  if (!ruleGroupOptions.value.length) return
  editingRule.value = null
  preserveRuleTaskOnNextGroupChange = false
  ruleGroup.value = group && ruleGroupOptions.value.some(g => g.value === group) ? group : ruleGroupOptions.value[0]?.value || ''
  ruleTools.value = []
  ruleTaskKey.value = ''
  ruleTitle.value = ''
  ruleValue.value = ''
  ruleDisabled.value = false
  rulePosition.value = rules.value.reduce((max, rule) => Math.max(max, rule.position), -1) + 1
  ruleRevisions.value = []
  ruleRevisionsLoading.value = false
  ruleRevisionsError.value = false
  ruleEditorOpen.value = true
}

function openRuleEditor(item: CustomPromptRule) {
  if (ruleBusy.value) return
  const rule = rules.value.find(r => r.id === item.id)
  if (!rule) return
  editingRule.value = rule
  fillRuleDraft(rule)
  ruleRevisions.value = []
  ruleRevisionsError.value = false
  ruleEditorOpen.value = true
  if (canWrite.value) void loadRuleRevisions(rule.id)
}

async function loadRuleRevisions(ruleID: string) {
  const revision = tenantRevision
  const tenant = props.tenantId
  const request = ++ruleRevisionRequest
  ruleRevisionsLoading.value = true
  ruleRevisionsError.value = false
  try {
    const { data } = await api.get(`/tenants/${tenant}/settings/ai-prompt-rules/${ruleID}/revisions`)
    if (request !== ruleRevisionRequest || revision !== tenantRevision || tenant !== props.tenantId || editingRule.value?.id !== ruleID) return
    const revisions = Array.isArray(data?.data) ? data.data.filter((item: any) => item?.rule && typeof item.created_at === 'string') : []
    ruleRevisions.value = revisions
  } catch {
    if (request === ruleRevisionRequest && revision === tenantRevision && tenant === props.tenantId && editingRule.value?.id === ruleID) ruleRevisionsError.value = true
  } finally {
    if (request === ruleRevisionRequest && revision === tenantRevision && tenant === props.tenantId && editingRule.value?.id === ruleID) ruleRevisionsLoading.value = false
  }
}

function restoreRuleRevision(revision: PromptRuleRevision) {
  fillRuleDraft(revision.rule)
}

function fillRuleDraft(rule: CustomPromptRule) {
  ruleMode.value = rule.task_key ? 'task' : 'section'
  ruleTools.value = [...(rule.tools || [])]
  if (ruleGroup.value !== rule.group) preserveRuleTaskOnNextGroupChange = true
  ruleGroup.value = rule.group
  ruleTaskKey.value = rule.task_key
  ruleTitle.value = rule.title
  ruleValue.value = rule.value
  ruleDisabled.value = rule.disabled === true
  rulePosition.value = Number.isFinite(rule.position) ? rule.position : 0
}

function formatRevisionTime(value: string) {
  // With seconds: a version is chosen by its time.
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString(locale.value)
}

function ruleErrorMessage(error: any, fallback: string) {
  const code = error?.response?.data?.error
  if (code === 'invalid_prompt_rule') return t('task_prompt_rule_invalid')
  if (code === 'prompt_rule_task_ineligible') return t('task_prompt_rule_ineligible')
  if (code === 'prompt_too_long') return t('task_prompt_rule_too_long')
  return t(fallback)
}

async function saveRule() {
  if (!ruleEditorOpen.value || !canSaveRule.value) return
  const revision = tenantRevision
  const id = editingRule.value?.id
  const path = `/tenants/${props.tenantId}/settings/ai-prompt-rules`
  savingRule.value = true
  const section = ruleMode.value === 'section'
  const payload = {
    group: ruleGroup.value, task_key: section ? '' : ruleTaskKey.value, tools: section ? ruleTools.value : [],
    title: ruleTitle.value.trim(), value: ruleValue.value.trim(),
    disabled: ruleDisabled.value, position: Math.max(0, Math.trunc(Number(rulePosition.value) || 0)),
  }
  try {
    const response = id ? await api.put(`${path}/${id}`, payload) : await api.post(path, payload)
    if (revision !== tenantRevision) return
    const saved = response.data as CustomPromptRule
    const index = rules.value.findIndex(r => r.id === saved.id)
    if (index >= 0) rules.value[index] = saved
    else rules.value.push(saved)
    ruleEditorOpen.value = false
    snackText.value = t('task_prompt_rule_saved')
    snackColor.value = 'success'
  } catch (error: any) {
    if (revision !== tenantRevision) return
    snackText.value = ruleErrorMessage(error, 'task_prompt_rule_save_failed')
    snackColor.value = 'error'
  } finally {
    if (revision === tenantRevision) {
      savingRule.value = false
      snack.value = true
    }
  }
}

async function deleteRule() {
  const id = editingRule.value?.id
  if (!id || ruleBusy.value) return
  const revision = tenantRevision
  deletingRule.value = true
  try {
    await api.delete(`/tenants/${props.tenantId}/settings/ai-prompt-rules/${id}`)
    if (revision !== tenantRevision) return
    rules.value = rules.value.filter(r => r.id !== id)
    deleteConfirmOpen.value = false
    ruleEditorOpen.value = false
    snackText.value = t('task_prompt_rule_deleted')
    snackColor.value = 'success'
  } catch (error: any) {
    if (revision !== tenantRevision) return
    snackText.value = ruleErrorMessage(error, 'task_prompt_rule_delete_failed')
    snackColor.value = 'error'
  } finally {
    if (revision === tenantRevision) {
      deletingRule.value = false
      snack.value = true
    }
  }
}

function openEditor(p: TaskPrompt) {
  if (saving.value) return
  editing.value = p
  draft.value = p.value
  previewConditions.value = false
  editorOpen.value = true
}

async function openFullPreview(taskKey: string) {
  const revision = tenantRevision
  const tenant = props.tenantId
  const request = ++previewRequest
  previewOpen.value = true
  previewLoading.value = true
  previewText.value = ''
  previewError.value = ''
  previewTaskKey.value = taskKey
  try {
    const { data } = await api.get(`/tenants/${tenant}/settings/ai-prompts/${taskKey}/preview`)
    if (request !== previewRequest || revision !== tenantRevision || tenant !== props.tenantId || previewTaskKey.value !== taskKey) return
    previewText.value = typeof data?.prompt === 'string' ? data.prompt : ''
  } catch {
    if (request === previewRequest && revision === tenantRevision && tenant === props.tenantId && previewTaskKey.value === taskKey) previewError.value = t('task_prompt_preview_failed')
  } finally {
    if (request === previewRequest && revision === tenantRevision && tenant === props.tenantId && previewTaskKey.value === taskKey) previewLoading.value = false
  }
}

async function saveDraft() {
  if (!editing.value || saving.value) return
  const revision = tenantRevision
  saving.value = true
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/settings/ai-prompts/${editing.value.key}`, { value: draft.value })
    if (revision !== tenantRevision) return
    const i = prompts.value.findIndex(p => p.key === data.key)
    if (i >= 0) prompts.value[i] = data
    editorOpen.value = false
    snackText.value = t('task_prompt_saved')
    snackColor.value = 'success'
  } catch (e: any) {
    if (revision !== tenantRevision) return
    snackText.value = e?.response?.data?.error === 'prompt_missing_required'
      ? t('task_prompt_missing_required', { markers: (e.response.data.missing || []).join(', ') })
      : t('task_prompt_save_failed')
    snackColor.value = 'error'
  } finally {
    if (revision === tenantRevision) {
      saving.value = false
      snack.value = true
    }
  }
}

watch(() => props.tenantId, load, { immediate: true })

defineExpose({ prompts, openEditor, saveDraft, draft, editing, editorOpen, search, groups, missingRequired, openGroups,
  isMessage, preview, previewConditions, unknownPlaceholders, insertPlaceholder, rules, ruleGroupOptions, ruleTaskOptions,
  ruleEditorOpen, editingRule, ruleGroup, ruleTaskKey, ruleTitle, ruleValue, canSaveRule, openRuleCreator, openRuleEditor,
  ruleDisabled, rulePosition, ruleCharacterTotal, ruleCharacterLimit, ruleTokenEstimate, canWrite,
  saveRule, deleteRule, deleteConfirmOpen, previewOpen, previewText, previewLoading, openFullPreview,
  ruleRevisions, ruleRevisionsLoading, restoreRuleRevision, ruleMode, ruleTools, sectionGroups, openSectionRuleCreator,
  sectionWhen, toolOptions })
</script>

<style scoped>
.scope-legend summary { cursor: pointer; }
.scope-legend[open] summary { margin-bottom: 10px; }
.prompt-search, .agent-notice { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.prompt-search :deep(.v-input) { flex: 1 1 280px; min-width: 0; }
.agent-notice { padding: 12px; border-radius: 8px; background: rgba(var(--v-theme-on-surface), .045); font-size: 13px; }
.agent-notice span { flex: 1 1 240px; }
.catalog { border: 1px solid rgba(var(--v-border-color), .12); border-radius: 12px; overflow: hidden; }
.catalog :deep(.v-expansion-panel__shadow) { box-shadow: none; }
.catalog :deep(.v-expansion-panel-title) { min-height: 56px; padding: 12px 16px; }
.catalog :deep(.v-expansion-panel-title--active) { background: rgba(var(--v-theme-primary), .045); }
.catalog :deep(.v-list-item-title) { white-space: normal; line-height: 1.5; overflow-wrap: anywhere; }
.catalog :deep(.v-list-item) { padding: 12px 8px; }
.group-name { font-size: 14px; line-height: 1.5; font-weight: 600; }
@media (max-width: 600px) {
  .catalog :deep(.v-expansion-panel-text__wrapper) { padding: 0 8px 8px; }
  .catalog :deep(.v-expansion-panel-title) { padding: 12px 8px; flex-wrap: wrap; }
  .group-name { flex: 1 1 45%; }
  .catalog :deep(.v-chip__content) { max-width: 100%; white-space: normal; }
  .catalog :deep(.v-chip) { height: auto; min-height: 20px; }
}

.task-prompt-desc {
  white-space: normal;
  -webkit-line-clamp: unset;
}
.rule-select-option {
  padding-block: 10px;
}
.rule-task-option + .rule-task-option {
  border-top: 1px solid rgba(var(--v-border-color), 0.12);
}
.rule-select-option-title {
  white-space: normal;
  overflow: visible;
  text-overflow: unset;
  line-height: 1.35;
}
.rule-task-option-subtitle {
  display: block;
  white-space: normal;
  -webkit-line-clamp: unset;
  overflow: visible;
  line-height: 1.45;
  overflow-wrap: break-word;
}
.scope-legend {
  background: rgba(var(--v-theme-on-surface), .035);
  border-radius: 6px;
  padding: 8px 12px;
}
.section-rules {
  padding: 4px 0;
}
.rule-list-item {
  border-left: 2px solid rgba(var(--v-theme-primary), 0.25);
}
.rule-list-value {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
}
.rule-history-list {
  max-height: 220px;
  overflow-y: auto;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 6px;
}
.required-marker code {
  font-size: 12px;
}
.fixed-format {
  white-space: pre-wrap;
  font-size: 12px;
  background: rgba(128, 128, 128, 0.08);
  max-height: 260px;
  overflow: auto;
}
.placeholder-chip code {
  font-size: 12px;
}
.message-preview {
  white-space: pre-wrap;
  font-family: inherit;
  font-size: 13px;
  background: rgba(128, 128, 128, 0.08);
}
.message-textarea :deep(textarea) {
  font-size: 14px;
}
.prompt-textarea :deep(textarea) {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
}
</style>
