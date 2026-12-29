<template>
  <v-dialog :model-value="modelValue" max-width="980" scrollable persistent @update:model-value="v => !v && requestClose()">
    <v-card class="agent-editor-card" data-testid="agent-editor">
      <v-card-title class="editor-header d-flex align-center">
        <div class="header-icon mr-3">
          <v-icon color="primary" size="20">mdi-robot-outline</v-icon>
        </div>
        <div class="d-flex align-center flex-wrap ga-2 min-w-0 flex-grow-1">
          <span class="editor-title text-truncate">{{ isNew ? $t('ag_new_agent') : (draft.name || draft.key) }}</span>
          <v-chip v-if="isSales" size="x-small" variant="tonal" color="deep-orange" data-testid="agent-sales-badge">
            {{ $t('ag_badge_sales') }}
          </v-chip>
        </div>
        <v-btn icon="mdi-close" variant="text" size="small" density="comfortable" class="ml-2 flex-shrink-0" :aria-label="$t('cancel')" @click="requestClose" />
      </v-card-title>

      <v-tabs v-if="!isNew" v-model="tab" color="primary" density="compact" class="px-6 flex-shrink-0">
        <v-tab value="config" data-testid="agent-tab-config">{{ $t('ag_tab_config') }}</v-tab>
        <v-tab value="revisions" data-testid="agent-tab-revisions">{{ $t('ag_tab_revisions') }}</v-tab>
      </v-tabs>
      <v-divider />

      <v-card-text class="editor-body">
        <div v-if="loading" class="d-flex justify-center py-12"><v-progress-circular indeterminate color="primary" /></div>

        <!-- Configuration -->
        <div v-else v-show="tab === 'config'" :inert="saving || deleting">
          <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">{{ loadError }}</v-alert>
          <v-alert v-if="readonly" type="info" variant="tonal" density="compact" class="mb-4">{{ $t('ag_readonly_hint') }}</v-alert>

          <div v-if="isNew && kindItems.length > 1" class="mb-4" data-testid="agent-kind">
            <div class="field-label mb-2">{{ $t('ag_kind_label') }}</div>
            <v-radio-group v-model="draft.kind" inline hide-details density="compact" :disabled="readonly">
              <v-radio v-for="k in kindItems" :key="k" :value="k" :label="$t(k === 'sales' ? 'ag_kind_sales' : 'ag_kind_normal')" :data-testid="`agent-kind-${k || 'normal'}`" />
            </v-radio-group>
            <div class="field-hint mt-1">{{ $t(isSales ? 'ag_kind_sales_hint' : 'ag_kind_normal_hint') }}</div>
          </div>
          <v-alert v-else-if="isSales" type="info" variant="tonal" density="compact" class="mb-4" icon="mdi-handshake-outline">
            {{ $t('ag_kind_sales_hint') }}
          </v-alert>

          <v-row class="field-row">
            <v-col cols="12" md="6">
              <v-text-field
                v-model="draft.name"
                :label="$t('ag_field_name')"
                :error-messages="errors.name"
                :readonly="readonly"
                counter="120"
                density="comfortable"
                variant="outlined"
                data-testid="agent-name"
                @update:model-value="onNameInput"
              />
            </v-col>
            <v-col cols="12" md="6">
              <v-text-field
                v-model="draft.key"
                :label="$t('ag_field_key')"
                :hint="isNew ? $t('ag_field_key_hint_new') : $t('ag_field_key_hint')"
                persistent-hint
                :error-messages="errors.key"
                :readonly="!isNew || readonly"
                density="comfortable"
                variant="outlined"
                class="font-mono-field"
                data-testid="agent-key"
                @update:model-value="keyTouched = true"
              />
            </v-col>
          </v-row>

          <v-textarea
            v-model="draft.description"
            :label="$t('ag_field_description')"
            :hint="$t('ag_field_description_hint')"
            persistent-hint
            :error-messages="errors.description"
            :readonly="readonly"
            rows="2"
            max-rows="4"
            auto-grow
            density="comfortable"
            variant="outlined"
            counter="2000"
            class="mt-2 mb-4"
          />

          <div class="audience-status-row">
            <div class="audience-col">
              <div class="field-label mb-2">{{ $t('ag_field_audience') }}</div>
              <v-btn-toggle
                v-model="draft.audience"
                mandatory
                variant="text"
                density="comfortable"
                class="segmented-toggle"
                :disabled="readonly || isSales"
                data-testid="agent-audience"
              >
                <v-btn
                  v-for="a in AUDIENCES"
                  :key="a"
                  :value="a"
                  rounded="md"
                  variant="text"
                  class="segmented-btn"
                  :class="{ 'segmented-btn--active': draft.audience === a }"
                >
                  <v-icon start size="16">{{ audienceIcon(a) }}</v-icon>
                  {{ $t(`ag_audience_${a}`) }}
                </v-btn>
              </v-btn-toggle>
              <div class="field-hint mt-2">{{ isSales ? $t('ag_sales_audience_locked') : $t(`ag_audience_${draft.audience}_hint`) }}</div>
              <div v-if="errors.audience" class="text-caption text-error mt-1">{{ errors.audience }}</div>
            </div>

            <div class="status-col">
              <div class="field-label mb-2">{{ $t('status') }}</div>
              <div class="status-pill" :class="{ 'status-pill--active': draft.is_active }">
                <v-switch
                  v-model="draft.is_active"
                  :label="draft.is_active ? $t('ag_active') : $t('ag_inactive')"
                  color="primary"
                  density="compact"
                  hide-details
                  inset
                  :disabled="readonly"
                  data-testid="agent-active"
                />
              </div>
            </div>
          </div>

          <div v-if="isSales" class="form-section" data-testid="agent-sales-frontier-section">
            <div class="section-title mb-3">
              <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-cellphone-message</v-icon>
              {{ $t('ag_sales_assignment_frontier_title') }}
            </div>
            <ChannelSelect
              v-model="draft.options.assignment_channel_id"
              :items="assignmentChannelItems"
              :label="$t('ag_sales_assignment_frontier')"
              :hint="$t('ag_sales_assignment_frontier_hint')"
              :no-data-text="$t('ag_sales_assignment_frontier_empty')"
              :loading="assignmentChannelsLoading"
              :readonly="readonly"
              :error-messages="errors['options.assignment_channel_id']"
              clearable
              persistent-hint
              density="comfortable"
              variant="outlined"
              data-testid="agent-sales-assignment-channel"
            />
          </div>

          <div class="form-section">
            <div class="d-flex align-center justify-space-between ga-2 mb-2">
              <div class="section-title mb-0">
                <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-text-box-outline</v-icon>
                {{ $t('ag_field_prompt') }}
              </div>
              <div class="d-flex align-center ga-2">
                <v-menu v-if="isSales && !readonly && promptTemplates.length">
                  <template #activator="{ props: menu }">
                    <v-btn v-bind="menu" size="small" variant="tonal" prepend-icon="mdi-text-box-outline" data-testid="agent-prompt-template">{{ $t('ag_use_template') }}</v-btn>
                  </template>
                  <v-list density="compact">
                    <v-list-item v-for="tpl in promptTemplates" :key="tpl.key" :title="tpl.title" @click="draft.system_prompt = tpl.text" />
                  </v-list>
                </v-menu>
                <span class="prompt-counter tabular">{{ promptLength.toLocaleString('vi-VN') }} / {{ MAX_PROMPT_CHARS.toLocaleString('vi-VN') }}</span>
              </div>
            </div>
            <v-textarea
              v-model="draft.system_prompt"
              :placeholder="$t('ag_field_prompt_placeholder')"
              :hint="draft.runtime === 'native' ? `${$t('ag_field_prompt_native_required')} ${$t('ag_field_prompt_hint')}` : $t('ag_field_prompt_hint')"
              persistent-hint
              :error-messages="errors.system_prompt"
              :readonly="readonly"
              rows="7"
              max-rows="18"
              auto-grow
              variant="outlined"
              class="prompt-field"
              data-testid="agent-prompt"
            />
          </div>

          <!-- Topics the agent reads on demand, each attached to its tools. -->
          <AgentGuidesEditor
            v-if="draftReady"
            ref="guidesEditor"
            v-model="draft.options.playbooks"
            :tenant-id="tenantId"
            :agent="{ kind: draft.kind, audience: draft.audience, tools: draft.tools }"
            :tool-items="guideToolItems"
            :builtin-guides="builtinGuides"
            :role-length="promptLength"
            :inline-guides="draft.options.inline_guides === true"
            :readonly="readonly"
            @notify="(text, color) => emit('notify', text, color)"
          />
          <div v-if="errors['options.playbooks']" class="text-error text-caption mt-2" data-testid="agent-guides-server-error">{{ errors['options.playbooks'] }}</div>

          <!-- Tools: one accordion panel per group, closed by default so the
               section stays short; each title says how many are ticked. -->
          <div class="form-section">
            <div class="d-flex align-center flex-wrap ga-2 mb-1">
              <div class="section-title mb-0">
                <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-tools</v-icon>
                {{ $t('ag_field_tools') }}
                <v-chip size="x-small" class="ml-2 tabular" variant="tonal" color="primary" data-testid="agent-tools-count">{{ selectedTools.length }}</v-chip>
              </div>
              <v-spacer />
              <div v-if="!readonly" class="d-flex align-center flex-wrap ga-2">
                <v-btn size="small" variant="tonal" density="comfortable" @click="selectAllTools">{{ $t('ag_tools_all_listed') }}</v-btn>
                <v-btn size="small" variant="outlined" density="comfortable" :disabled="selectedTools.length === 0" @click="clearTools">{{ $t('ag_tools_clear_listed') }}</v-btn>
              </div>
            </div>
            <div class="field-hint mb-1">{{ $t('ag_tools_hint') }}</div>
            <div class="field-hint mb-3 d-flex align-center flex-wrap ga-2">
              <span>{{ $t('ag_tools_prompt_hint', { count: sharedRules.length }) }}</span>
              <v-btn size="x-small" variant="tonal" color="primary" prepend-icon="mdi-eye-outline" v-if="canPreview && draftReady" data-testid="agent-prompt-preview" @click="promptPreviewOpen = true">
                {{ $t('ag_prompt_preview_open') }}
              </v-btn>
            </div>
            <v-alert v-if="errors.tools" type="error" variant="tonal" density="compact" class="mb-3">{{ errors.tools }}</v-alert>
            <v-alert v-if="selectedTools.length === 0" type="info" variant="tonal" density="compact" class="mb-3">{{ $t('ag_tools_empty') }}</v-alert>
            <!-- A sales agent reads the customer's history and suggestions through these tools -->
            <v-alert v-if="isSales && missingSalesContextTools.length" type="info" variant="tonal" density="compact" class="mb-3"
              icon="mdi-account-search-outline" data-testid="agent-sales-context-tip">
              <div>{{ $t('ag_sales_context_tip', { tools: missingSalesContextTools.map(toolLabel).join(', ') }) }}</div>
              <v-btn v-if="!readonly" size="small" variant="tonal" color="primary" class="mt-2" prepend-icon="mdi-check-all"
                data-testid="agent-sales-context-tick" @click="tickSalesContextTools">{{ $t('ag_sales_context_tick') }}</v-btn>
            </v-alert>
            <div class="d-flex align-center flex-wrap ga-2 mb-2">
              <v-text-field
                v-model="toolQuery"
                :placeholder="$t('ag_tools_search')"
                prepend-inner-icon="mdi-magnify"
                density="compact"
                variant="outlined"
                hide-details
                clearable
                class="tool-search"
                data-testid="tool-search"
              />
              <v-spacer />
              <v-btn
                v-if="!toolQuery"
                size="small"
                variant="text"
                density="comfortable"
                :prepend-icon="allPanelsOpen ? 'mdi-unfold-less-horizontal' : 'mdi-unfold-more-horizontal'"
                data-testid="tool-panels-toggle"
                @click="toggleAllPanels"
              >{{ allPanelsOpen ? $t('ag_tools_collapse_all') : $t('ag_tools_expand_all') }}</v-btn>
            </div>
            <v-expansion-panels
              v-model="panelsModel"
              multiple
              variant="accordion"
              class="tool-panels"
              data-testid="tool-panels"
            >
              <v-expansion-panel
                v-for="g in visibleGroups"
                :key="g.group"
                :value="g.group"
                elevation="0"
                class="tool-panel"
                :data-testid="`tool-group-${g.group}`"
              >
                <v-expansion-panel-title class="tool-panel-title">
                  <div class="d-flex align-center ga-3 flex-grow-1 min-w-0 mr-2">
                    <v-avatar size="30" rounded="lg" :color="groupSelectedCount(g.group) ? 'primary' : undefined" variant="tonal" class="tool-group-icon flex-shrink-0">
                      <v-icon size="17">{{ groupIcon(g.group) }}</v-icon>
                    </v-avatar>
                    <div class="min-w-0 flex-grow-1">
                      <div class="text-body-2 font-weight-bold">{{ groupLabel(g.group) }}</div>
                      <div class="tool-panel-summary text-truncate" :data-testid="`tool-group-summary-${g.group}`">{{ groupSummary(g.group) }}</div>
                    </div>
                    <v-chip
                      size="x-small"
                      variant="tonal"
                      :color="groupSelectedCount(g.group) ? 'primary' : undefined"
                      class="tabular flex-shrink-0"
                      :data-testid="`tool-group-count-${g.group}`"
                    >{{ groupSelectedCount(g.group) }}/{{ groupTotal(g.group) }}</v-chip>
                  </div>
                </v-expansion-panel-title>
                <v-expansion-panel-text>
                  <div v-if="groupHint(g.group) || (!readonly && groupNames(g.group).length)" class="d-flex align-start ga-3 mb-1">
                    <div class="field-hint flex-grow-1">{{ groupHint(g.group) }}</div>
                    <v-btn
                      v-if="!readonly && groupNames(g.group).length"
                      size="x-small"
                      variant="tonal"
                      class="flex-shrink-0"
                      :data-testid="`tool-group-toggle-${g.group}`"
                      @click="toggleGroup(g.group)"
                    >{{ groupAllSelected(g.group) ? $t('ag_tools_none') : $t('ag_tools_all') }}</v-btn>
                  </div>
                  <div class="tool-grid">
                    <div
                      v-for="t in g.tools"
                      :key="t.info.name"
                      class="tool-row"
                    >
                      <v-checkbox
                        :model-value="toolOn(t.info.name)"
                        :disabled="readonly || (!t.usable && !toolOn(t.info.name)) || (isSales && SALES_REQUIRED_TOOLS.includes(t.info.name))"
                        density="compact"
                        hide-details
                        color="primary"
                        class="tool-checkbox"
                        :class="{ 'tool-locked': isSales && SALES_REQUIRED_TOOLS.includes(t.info.name) }"
                        :data-testid="`tool-${t.info.name}`"
                        @update:model-value="v => setTool(t.info.name, !!v)"
                      >
                        <template #label>
                          <span class="tool-label">
                            <span class="tool-name">{{ toolLabel(t.info.name) }}</span>
                            <code class="tool-code">{{ toolCode(t.info.name) }}</code>
                            <v-chip v-if="t.info.writes" size="x-small" color="warning" variant="tonal">{{ $t('ag_tool_writes') }}</v-chip>
                            <v-chip v-if="t.info.tasks && t.info.group !== 'teamwork'" size="x-small" color="teal" variant="tonal">{{ $t('ag_tool_tasks') }}</v-chip>
                            <v-chip v-if="!t.usable" size="x-small" color="error" variant="tonal">{{ $t('ag_tool_not_for_audience') }}</v-chip>
                            <v-chip v-if="isSales && SALES_REQUIRED_TOOLS.includes(t.info.name)" size="x-small" color="deep-orange" variant="tonal">{{ $t('ag_sales_tools_required') }}</v-chip>
                          </span>
                        </template>
                      </v-checkbox>
                      <span class="tool-help"><ToolHelp :name="t.info.name" /></span>
                    </div>
                  </div>
                </v-expansion-panel-text>
              </v-expansion-panel>
              <!-- Browser grants have a separate scope and version, saved by the same
                   button. Bulk chat-tool selection never changes them, but search and
                   navigation include them. -->
              <v-expansion-panel v-if="canViewBrowserSettings" v-show="browserMatches" value="browser_mcp"
                elevation="0" class="tool-panel" data-testid="tool-group-browser">
                <v-expansion-panel-title class="tool-panel-title">
                  <div class="d-flex align-center ga-3 min-w-0 mr-2">
                    <v-avatar size="30" rounded="lg" variant="tonal" class="flex-shrink-0"><v-icon size="17">mdi-web</v-icon></v-avatar>
                    <div class="min-w-0">
                      <div class="text-body-2 font-weight-bold">{{ t('ag_browser_title') }}</div>
                      <div class="tool-panel-summary">{{ t('ag_browser_hint') }}</div>
                    </div>
                  </div>
                </v-expansion-panel-title>
                <v-expansion-panel-text eager>
                  <BrowserAgentSettings
                    v-if="draftReady"
                    ref="browserSettings"
                    :key="`${tenantId}:${agentId}`"
                    :tenant-id="tenantId"
                    :agent-id="agentId"
                    :runtime="draft.runtime"
                    :readonly="readonly"
                    @grant-saved="emit('grant-saved')"
                  />
                </v-expansion-panel-text>
              </v-expansion-panel>
            </v-expansion-panels>
            <div v-if="toolQuery && visibleGroups.length === 0 && !browserMatches" class="field-hint py-4 text-center" data-testid="tool-search-empty">
              {{ $t('ag_tools_search_empty', { q: toolQuery }) }}
            </div>
            <div v-if="errors['options.sepay_lookup']" class="text-error text-caption mt-2">{{ errors['options.sepay_lookup'] }}</div>
          </div>

          <!-- Runtime and flow -->
          <div class="form-section">
            <div class="section-title mb-3">
              <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-sitemap-outline</v-icon>
              {{ $t('ag_section_runtime') }}
            </div>
            <v-row dense>
              <v-col cols="12" md="4">
                <v-select
                  v-model="draft.runtime"
                  :items="runtimeItems"
                  :label="$t('ag_field_runtime')"
                  :error-messages="errors.runtime"
                  :readonly="readonly"
                  :hint="runtimes.includes('native') ? '' : $t('ag_runtime_native_missing')"
                  persistent-hint
                />
              </v-col>
              <v-col cols="12" md="8">
                <v-text-field
                  v-if="draft.runtime === 'langflow'"
                  v-model="draft.langflow_flow_id"
                  :label="$t('ag_field_flow')"
                  :placeholder="$t('ag_field_flow_placeholder')"
                  :hint="$t('ag_field_flow_hint')"
                  persistent-hint
                  :error-messages="errors.langflow_flow_id"
                  :readonly="readonly"
                  clearable
                  class="font-mono-field"
                  data-testid="agent-flow"
                />
              </v-col>
            </v-row>
            <v-row v-if="draft.runtime === 'native'" dense class="mt-2">
              <v-col cols="12" md="4">
                <v-select v-model="draft.provider" :items="providerItems" :label="$t('ag_field_provider')" :error-messages="errors.provider" :readonly="readonly">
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
              </v-col>
              <v-col cols="12" md="4">
                <v-combobox
                  :model-value="draft.model"
                  :items="modelItems"
                  item-title="title"
                  item-value="value"
                  :return-object="false"
                  :loading="modelsLoading"
                  :label="$t('ag_field_model')"
                  :hint="$t('ag_field_model_hint')"
                  :error-messages="errors.model"
                  :readonly="readonly"
                  class="font-mono-field"
                  data-testid="agent-model"
                  @update:model-value="draft.model = $event ?? ''"
                >
                  <template v-if="draft.model?.trim()" #prepend-inner>
                    <AIModelIcon :model="draft.model" :provider="draft.provider" :size="16" class="mr-1" />
                  </template>
                </v-combobox>
              </v-col>
              <v-col cols="6" md="2">
                <v-text-field
                  v-model.number="draft.options.max_tool_calls"
                  type="number"
                  min="0"
                  max="20"
                  :label="$t('ag_field_max_tool_calls')"
                  :hint="$t('ag_field_max_tool_calls_hint')"
                  persistent-hint
                  :error-messages="errors['options.max_tool_calls']"
                  :readonly="readonly"
                />
              </v-col>
              <v-col cols="6" md="2">
                <v-text-field
                  v-model.number="draft.options.temperature"
                  type="number"
                  min="0"
                  max="2"
                  step="0.1"
                  :label="$t('ag_field_temperature')"
                  :error-messages="errors['options.temperature']"
                  :readonly="readonly"
                />
              </v-col>
            </v-row>
          </div>

          <!-- Teamwork: the agents this one may give sub-tasks to on a given task -->
          <div v-if="!isSales" class="form-section" data-testid="agent-delegates-section">
            <div class="section-title mb-3">
              <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-source-branch</v-icon>{{ $t('ag_delegates_title') }}
            </div>
            <v-alert v-if="!runsTasks" type="info" variant="tonal" density="compact" class="mb-2">{{ $t('ag_delegates_not_eligible') }}</v-alert>
            <v-autocomplete
              v-else
              v-model="delegates"
              :items="delegateItems"
              :label="$t('ag_field_delegates')"
              :hint="$t('ag_field_delegates_hint')"
              persistent-hint
              multiple
              chips
              closable-chips
              :readonly="readonly"
              variant="outlined"
              density="comfortable"
              data-testid="agent-delegates"
            />
          </div>

          <!-- Knowledge tags -->
          <div class="form-section">
            <div class="section-title mb-3">
              <v-icon size="18" class="mr-2 text-medium-emphasis">mdi-tag-multiple-outline</v-icon>
              {{ $t('ag_field_tags') }}
            </div>
            <v-combobox
              v-model="draft.knowledge_tags"
              :items="tagItems"
              item-title="title"
              item-value="value"
              :return-object="false"
              multiple
              chips
              closable-chips
              density="comfortable"
              variant="outlined"
              :hint="knowledgeTags ? $t('ag_field_tags_hint_live') : $t('ag_field_tags_hint')"
              persistent-hint
              :error-messages="errors.knowledge_tags"
              :readonly="readonly"
              :placeholder="$t('ag_field_tags_placeholder')"
              data-testid="agent-tags"
            />
          </div>
        </div>

        <!-- Revisions -->
        <div v-if="!loading && tab === 'revisions'" data-testid="agent-revisions">
          <div v-if="revisionsLoading" class="d-flex justify-center py-8"><v-progress-circular indeterminate color="primary" /></div>
          <v-alert v-else-if="revisions.length === 0" type="info" variant="tonal">{{ $t('ag_revisions_empty') }}</v-alert>
          <v-row v-else>
            <v-col cols="12" md="4">
              <div class="field-hint mb-2">{{ $t('ag_revisions_hint') }}</div>
              <v-list density="compact" class="revision-list" nav>
                <v-list-item
                  v-for="(rev, idx) in revisions"
                  :key="rev.id"
                  :active="selectedRevision?.id === rev.id"
                  color="primary"
                  :data-testid="`revision-${idx}`"
                  @click="selectedRevision = rev"
                >
                  <v-list-item-title class="text-body-2">
                    {{ formatTime(rev.created_at) }}
                    <v-chip v-if="idx === 0" size="x-small" color="success" variant="tonal" class="ml-1">{{ $t('ag_revision_current') }}</v-chip>
                  </v-list-item-title>
                  <v-list-item-subtitle class="text-caption">
                    {{ editorName(rev.edited_by) }} · {{ $t('ag_chars', { n: (rev.system_prompt || '').length.toLocaleString('vi-VN') }) }}
                  </v-list-item-subtitle>
                </v-list-item>
              </v-list>
            </v-col>
            <v-col v-if="selectedRevision" cols="12" md="8">
              <div class="d-flex align-center flex-wrap ga-2 mb-2">
                <v-btn-toggle v-model="revisionView" mandatory density="compact" variant="text" class="segmented-toggle segmented-toggle--compact">
                  <v-btn value="diff" size="small" rounded="md" variant="text" class="segmented-btn" :class="{ 'segmented-btn--active': revisionView === 'diff' }">{{ $t('ag_revision_view_diff') }}</v-btn>
                  <v-btn value="full" size="small" rounded="md" variant="text" class="segmented-btn" :class="{ 'segmented-btn--active': revisionView === 'full' }">{{ $t('ag_revision_view_full') }}</v-btn>
                </v-btn-toggle>
                <span v-if="revisionView === 'diff'" class="text-caption">
                  <span class="text-success">+{{ revisionStats.added }}</span>
                  <span class="text-error ml-1">−{{ revisionStats.removed }}</span>
                  <span class="text-medium-emphasis ml-1">{{ $t('ag_revision_diff_hint') }}</span>
                </span>
                <v-spacer />
                <v-btn
                  v-if="!readonly"
                  size="small"
                  color="primary"
                  variant="tonal"
                  prepend-icon="mdi-backup-restore"
                  data-testid="revision-restore"
                  :disabled="selectedRevision.complete && !catalog.length"
                  @click="restoreRevision(selectedRevision)"
                >{{ $t('ag_revision_restore') }}</v-btn>
              </div>
              <div v-if="selectedRevision.name !== draft.name || selectedRevision.description !== draft.description" class="text-caption text-medium-emphasis mb-2">
                {{ $t('ag_field_name') }}: <strong>{{ selectedRevision.name }}</strong>
                <span v-if="selectedRevision.description"> · {{ selectedRevision.description }}</span>
              </div>
              <div v-if="!selectedRevision.complete" class="text-caption text-medium-emphasis mb-2" data-testid="revision-partial">{{ $t('ag_revision_partial') }}</div>
              <div v-else-if="revisionOtherFields.length" class="d-flex align-center flex-wrap ga-1 text-caption text-medium-emphasis mb-2" data-testid="revision-other-fields">
                {{ $t('ag_revision_also_differs') }}
                <v-chip v-for="field in revisionOtherFields" :key="field" size="x-small" variant="tonal">{{ $t(`ag_revision_field_${field}`) }}</v-chip>
              </div>
              <div v-if="revisionView === 'full'" class="prompt-view">{{ selectedRevision.system_prompt || '—' }}</div>
              <div v-else class="prompt-view diff-view">
                <div v-if="revisionStats.added + revisionStats.removed === 0" class="text-medium-emphasis">{{ $t('ag_revision_same') }}</div>
                <div v-for="(line, i) in revisionStats.added + revisionStats.removed ? revisionDiff : []" :key="i" :class="`diff-${line.kind}`">
                  <template v-if="line.kind === 'gap'">… {{ $t('ag_revision_gap', { n: line.text }) }} …</template>
                  <template v-else>{{ line.kind === 'add' ? '+ ' : line.kind === 'del' ? '− ' : '  ' }}{{ line.text }}</template>
                </div>
              </div>
            </v-col>
          </v-row>
        </div>
      </v-card-text>

      <v-divider />
      <v-card-actions class="editor-footer ga-3 flex-wrap">
        <v-tooltip v-if="!isNew && !readonly" :disabled="teamNames.length === 0" location="top">
          <template #activator="{ props: tip }">
            <span v-bind="tip">
              <v-btn
                color="error"
                variant="text"
                prepend-icon="mdi-delete-outline"
                :disabled="teamNames.length > 0 || saving || browserSaving"
                data-testid="agent-delete"
                @click="confirmDelete = true"
              >{{ $t('delete') }}</v-btn>
            </span>
          </template>
          {{ $t('ag_delete_in_team', { teams: teamNames.join(', ') }) }}
        </v-tooltip>
        <v-btn variant="text" prepend-icon="mdi-eye-outline" v-if="canPreview && draftReady" data-testid="agent-prompt-preview-footer" @click="promptPreviewOpen = true">{{ $t('ag_prompt_preview_open') }}</v-btn>
        <v-spacer />
        <v-btn variant="outlined" class="footer-btn" @click="requestClose">{{ readonly ? $t('ag_close') : $t('cancel') }}</v-btn>
        <v-btn v-if="!readonly" color="primary" variant="flat" class="footer-btn" :loading="saving" :disabled="!draftReady || browserSaving || browserTesting" data-testid="agent-save" @click="save()">{{ $t('save') }}</v-btn>
      </v-card-actions>
    </v-card>

    <PromptPreviewDialog
      v-if="promptPreviewOpen && draftReady"
      v-model="promptPreviewOpen"
      :tenant-id="tenantId"
      :agent-id="agentId"
      :agent="{ kind: draft.kind, audience: draft.audience, tools: draft.tools, system_prompt: draft.system_prompt,
                playbooks: draft.options.playbooks || {}, inline_guides: draft.options.inline_guides === true }"
    />

    <v-dialog v-model="confirmDelete" max-width="460">
      <v-card>
        <v-card-title class="text-h6">{{ $t('ag_delete_title') }}</v-card-title>
        <v-card-text>{{ $t('ag_delete_body', { name: draft.name }) }}</v-card-text>
        <v-card-actions class="justify-end ga-2 pa-4">
          <v-btn variant="outlined" @click="confirmDelete = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="agent-delete-confirm" @click="remove">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="confirmDiscard" max-width="420">
      <v-card>
        <v-card-title class="text-h6">{{ $t('ag_discard_title') }}</v-card-title>
        <v-card-text>{{ $t(saveAfterDiscard ? 'ag_browser_discard_body' : 'ag_discard_body') }}</v-card-text>
        <v-card-actions class="justify-end flex-wrap ga-2 pa-4">
          <v-btn variant="outlined" @click="confirmDiscard = false">{{ $t('ag_keep_editing') }}</v-btn>
          <v-btn color="error" variant="flat" data-testid="agent-discard"
            @click="confirmDiscard = false; saveAfterDiscard ? save(true) : close()">
            {{ $t(saveAfterDiscard ? 'ag_browser_save_only' : 'ag_discard') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import AIProviderIcon from '../AIProviderIcon.vue'
import AIModelIcon from '../AIModelIcon.vue'
import ChannelSelect from '../channels/ChannelSelect.vue'
import ToolHelp from './ToolHelp.vue'
import { type AIProvider, ensureModelCatalog, isAIProvider, isModelCatalogLoading, modelOptionsFor } from '../../composables/aiModelCatalog'
import PromptPreviewDialog from './PromptPreviewDialog.vue'
import BrowserAgentSettings from './BrowserAgentSettings.vue'
import AgentGuidesEditor from './AgentGuidesEditor.vue'
import { useAuthStore } from '../../stores/auth'
import { draftFromRevision, revisionDifferences } from './revisions'
import type { Agent, AgentKind, AgentRevision, BuiltinGuide, KnowledgeTag, ToolInfo, ToolRuleRef } from './types'
import { SALES_REQUIRED_TOOLS, SALES_TOOL_GROUP, emptyAgent, errorCodeOf, fieldErrorOf } from './types'
import {
  AGENT_KEY_PATTERN, AUDIENCES, FLOW_ID_PATTERN, MAX_PROMPT_CHARS,
  INTERNAL_FINANCE_GROUP, SEPAY_LOOKUP_TOOL, SEPAY_LOOKUP_TOOL_INFO,
  diffLines, diffStats, foldText, groupTools, normalizeTags, toolLabelKey, unusableTools,
} from './agentRules'
import { slugify } from '../../utils/slug'

const props = defineProps<{
  canPreview?: boolean
  modelValue: boolean
  tenantId: string
  // Empty for a new agent.
  agentId: string
  catalog: ToolInfo[]
  // AI Engine rules each tool adds to the agent's prompt, and those every agent reads.
  sharedRules?: ToolRuleRef[]
  // Built-in guides a topic with the same key extends.
  builtinGuides?: BuiltinGuide[]
  runtimes: string[]
  readonly?: boolean
  // Names of the teams the agent is in (it cannot be deleted while > 0).
  teamNames: string[]
  userNames?: Record<string, string>
  // Document tags in use; null when the server has no tag list yet.
  knowledgeTags?: KnowledgeTag[] | null
  // Kinds the user may create: '' (ordinary, ai_agents:w) and/or 'sales'
  // (sales_agents:w). Defaults to ordinary only.
  kinds?: AgentKind[]
  // The tenant's agents: the ones this agent may give sub-tasks to.
  teammates?: Agent[]
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [agent: Agent]
  deleted: [id: string]
  notify: [text: string, color: string]
  'grant-saved': []
}>()

const { t, te } = useI18n()
const authStore = useAuthStore()
const canViewBrowserSettings = computed(() =>
  ['owner', 'admin'].includes(authStore.tenantPerms.role) && authStore.canView('ai_agent_management'))

const tab = ref<'config' | 'revisions'>('config')
const draft = ref<Agent>(emptyAgent())
const snapshot = ref('')
const loading = ref(false)
const loadError = ref('')
const saving = ref(false)
const deleting = ref(false)
const confirmDelete = ref(false)
const confirmDiscard = ref(false)
const saveAfterDiscard = ref(false)
const browserSettings = ref<InstanceType<typeof BrowserAgentSettings> | null>(null)
const guidesEditor = ref<InstanceType<typeof AgentGuidesEditor> | null>(null)
const browserDirty = computed(() => !!browserSettings.value?.grantDirty)
const browserSaving = computed(() => !!browserSettings.value?.saving)
// A connection test can take a minute and a half. Closing is fine meanwhile.
const browserTesting = computed(() => !!browserSettings.value?.testing)
const keyTouched = ref(false)
const promptPreviewOpen = ref(false)
const sharedRules = computed(() => props.sharedRules || [])
const errors = ref<Record<string, string>>({})

const revisions = ref<AgentRevision[]>([])
const revisionsLoading = ref(false)
const revisionsLoaded = ref(false)
const selectedRevision = ref<AgentRevision | null>(null)
const revisionView = ref<'diff' | 'full'>('diff')
let loadRequest = 0
const loadedIdentity = ref('')

const isNew = computed(() => !props.agentId)
const editorIdentity = computed(() => `${props.tenantId}\u0000${props.agentId}`)
const draftReady = computed(() =>
  props.modelValue && !loading.value && !loadError.value && loadedIdentity.value === editorIdentity.value)
const isSales = computed(() => draft.value.kind === 'sales')
// Read tools that give a sales agent the customer's purchase history and
// product suggestions (also pre-loaded into its prompt when ticked).
const SALES_CONTEXT_TOOLS = ['customer_purchase_history', 'recommend_products']
const missingSalesContextTools = computed(() => SALES_CONTEXT_TOOLS.filter(n =>
  props.catalog.some(x => x.name === n) && !draft.value.tools.includes(n)))
function tickSalesContextTools() {
  draft.value.tools = [...draft.value.tools, ...missingSalesContextTools.value]
}
const kindItems = computed<AgentKind[]>(() => props.kinds?.length ? props.kinds : [''])
const promptLength = computed(() => [...(draft.value.system_prompt || '')].length)
// Sales mission tools belong to Sales agents only: other agents never see
// them, and a Sales agent always has the required ones.
const sepayEligible = computed(() => !isSales.value && draft.value.audience === 'staff')
// Agents that take tasks given on the app (backend Agent.CanRunTasks).
function canRunTasks(a: Pick<Agent, 'kind' | 'runtime' | 'audience' | 'is_active'>): boolean {
  return a.is_active && a.kind !== 'sales' && a.runtime === 'native' && a.audience !== 'customer'
}
const runsTasks = computed(() => canRunTasks({ ...draft.value, is_active: true }))
const delegateItems = computed(() => (props.teammates || [])
  .filter(a => a.id !== draft.value.id && (canRunTasks(a) || (draft.value.options.delegates || []).includes(a.id)))
  .map(a => ({ title: canRunTasks(a) ? a.name : `${a.name} (${t('ag_inactive').toLowerCase()})`, value: a.id })))
const delegates = computed<string[]>({
  get: () => draft.value.options.delegates || [],
  set: ids => { draft.value.options.delegates = ids },
})
watch(sepayEligible, eligible => {
  if (!eligible) delete draft.value.options.sepay_lookup
})
// Ticked tools, with SePay (kept in options.sepay_lookup) counted as one.
const selectedTools = computed(() => draft.value.options.sepay_lookup === true
  ? [...draft.value.tools, SEPAY_LOOKUP_TOOL] : draft.value.tools)
function toolOn(name: string): boolean {
  return name === SEPAY_LOOKUP_TOOL ? draft.value.options.sepay_lookup === true : draft.value.tools.includes(name)
}
function setTools(names: string[], on: boolean) {
  const erp = names.filter(n => n !== SEPAY_LOOKUP_TOOL)
  if (erp.length) {
    draft.value.tools = on
      ? [...new Set([...draft.value.tools, ...erp])]
      : draft.value.tools.filter(n => !erp.includes(n))
  }
  if (names.includes(SEPAY_LOOKUP_TOOL)) {
    if (on && sepayEligible.value) draft.value.options.sepay_lookup = true
    else delete draft.value.options.sepay_lookup
  }
}
function setTool(name: string, on: boolean) {
  setTools([name], on)
}
// Sales mission tools belong to Sales agents only: other agents never see
// them, and a Sales agent always has the required ones. A Sales agent never
// reads SePay, so it does not see that entry either.
const toolGroups = computed(() => groupTools(
  isSales.value ? props.catalog : [...props.catalog, SEPAY_LOOKUP_TOOL_INFO],
  selectedTools.value, draft.value.audience,
).filter(g => isSales.value || g.group !== SALES_TOOL_GROUP))

// Search narrows the panels to matching tools (by name, code or group, with
// or without diacritics) and opens every panel that still has one.
const toolQuery = ref<string | null>('')
const visibleGroups = computed(() => {
  const q = foldText(toolQuery.value || '')
  if (!q) return toolGroups.value
  return toolGroups.value.map(g => {
    if (foldText(groupLabel(g.group)).includes(q)) return g
    return { ...g, tools: g.tools.filter(x => foldText(`${toolLabel(x.info.name)} ${x.info.name}`).includes(q)) }
  }).filter(g => g.tools.length > 0)
})
const browserMatches = computed(() => canViewBrowserSettings.value &&
  foldText('Trình duyệt MCP Browser MCP Steel Playwright website').includes(foldText(toolQuery.value || '')))
const panelKeys = computed(() => [
  ...visibleGroups.value.map(g => g.group),
  ...(browserMatches.value ? ['browser_mcp'] : []),
])
const openPanels = ref<string[]>([])
const panelsModel = computed<string[]>({
  get: () => (toolQuery.value ? panelKeys.value : openPanels.value),
  set: v => { if (!toolQuery.value) openPanels.value = v },
})
const allPanelsOpen = computed(() => panelKeys.value.length > 0 && panelKeys.value.every(key => openPanels.value.includes(key)))
function toggleAllPanels() {
  openPanels.value = allPanelsOpen.value ? [] : [...panelKeys.value]
}
// The panel holds what stopped the save: open it and bring it into view.
async function showBrowserPanel() {
  tab.value = 'config'
  toolQuery.value = ''
  if (!openPanels.value.includes('browser_mcp')) openPanels.value = [...openPanels.value, 'browser_mcp']
  await nextTick()
  browserSettings.value?.$el?.scrollIntoView?.({ block: 'center' })
}
watch(() => [draft.value.kind, draft.value.tools.length] as const, () => applyKind(draft.value))
function applyKind(a: Agent) {
  if (a.kind === 'sales') {
    if (a.audience !== 'customer') a.audience = 'customer'
    const missing = SALES_REQUIRED_TOOLS.filter(n => !a.tools.includes(n))
    if (missing.length) a.tools = [...a.tools, ...missing]
  } else {
    delete a.options.assignment_channel_id
    const salesTools = props.catalog.filter(x => x.group === SALES_TOOL_GROUP).map(x => x.name)
    if (a.tools.some(n => salesTools.includes(n))) a.tools = a.tools.filter(n => !salesTools.includes(n))
  }
}

interface ContactChannel { id: string; name: string; channel_type: string }
const assignmentChannels = ref<ContactChannel[]>([])
const assignmentChannelsLoading = ref(false)
let assignmentChannelsRequest = 0
const assignmentChannelItems = computed(() => assignmentChannels.value
  .filter(channel => channel.channel_type === 'personal_zalo_import')
  .map(channel => ({ title: channel.name, value: channel.id, channel_type: channel.channel_type })))

watch(() => [isSales.value, props.tenantId, props.modelValue] as const, async ([sales, tenantId, open]) => {
  const request = ++assignmentChannelsRequest
  if (!sales || !open) return
  assignmentChannels.value = []
  assignmentChannelsLoading.value = true
  try {
    const { data } = await api.get(`/tenants/${tenantId}/sales-missions/options`)
    if (request !== assignmentChannelsRequest) return
    assignmentChannels.value = data.contact_channels || []
  } catch {
    if (request !== assignmentChannelsRequest) return
    assignmentChannels.value = []
  } finally {
    if (request === assignmentChannelsRequest) assignmentChannelsLoading.value = false
  }
}, { immediate: true })

interface SalesTemplate { key: string, title: string, field: string, text: string }
const templates = ref<SalesTemplate[]>([])
let templatesLoaded = false
const promptTemplates = computed(() => templates.value.filter(x => x.field === 'agent_prompt'))
watch(isSales, async on => {
  if (!on || templatesLoaded) return
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/sales-templates`)
    templates.value = data.templates || []
    templatesLoaded = true
  } catch {
    templates.value = []
  }
}, { immediate: true })
const runtimeItems = computed(() => {
  const items = [{ title: t('ag_runtime_langflow'), value: 'langflow', props: {} as Record<string, unknown> }]
  items.push({ title: t('ag_runtime_native'), value: 'native', props: { disabled: !props.runtimes.includes('native') } })
  return items
})
// Same vendors as the AI task model picker in Settings; the backend
// validates the pair, so a vendor it does not know is refused there.
const tagItems = computed(() => (props.knowledgeTags || []).map(x => ({
  title: t('ag_tag_item', { tag: x.tag, n: x.documents }),
  value: x.tag,
})))
const providerItems = [
  { title: 'OpenAI', value: 'openai' },
  { title: 'Claude', value: 'claude' },
  { title: 'Gemini', value: 'gemini' },
  { title: 'OpenRouter', value: 'openrouter' },
  { title: '9router', value: '9router' },
]

// Model suggestions for the chosen provider: Claude/Gemini/OpenAI from the
// provider's API with the saved key, else the built-in list; any id can be typed.
const agentProvider = computed<AIProvider | ''>(() => isAIProvider(draft.value.provider) ? draft.value.provider : '')
const modelItems = computed(() => modelOptionsFor(agentProvider.value, false, t('nine_router_other_models')))
const modelsLoading = computed(() => isModelCatalogLoading(agentProvider.value))
watch(() => [props.modelValue, draft.value.runtime, agentProvider.value] as const, ([open, runtime, provider]) => {
  if (open && runtime === 'native') ensureModelCatalog(props.tenantId, provider, { nineRouterSaved: true })
}, { immediate: true })

const revisionDiff = computed(() => selectedRevision.value
  ? diffLines(selectedRevision.value.system_prompt || '', draft.value.system_prompt || '')
  : [])
const revisionStats = computed(() => diffStats(revisionDiff.value))
const revisionOtherFields = computed(() => selectedRevision.value ? revisionDifferences(selectedRevision.value, draft.value) : [])

function serialize(a: Agent): string {
  return JSON.stringify({ ...a, tools: [...a.tools].sort(), knowledge_tags: [...a.knowledge_tags] })
}
const dirty = computed(() => snapshot.value !== '' && serialize(draft.value) !== snapshot.value)

function toolLabel(name: string): string {
  const key = toolLabelKey(name)
  return te(key) ? t(key) : name
}
// The agent's tools a topic can be attached to.
const guideToolItems = computed(() => draft.value.tools
  .filter(n => n !== 'read_agent_playbook')
  .map(n => ({ title: `${toolLabel(n)} (${n})`, value: n })))
function audienceIcon(audience: string): string {
  if (audience === 'staff') return 'mdi-badge-account-outline'
  if (audience === 'all') return 'mdi-account-multiple-outline'
  return 'mdi-account-outline'
}
function groupLabel(group: string): string {
  const key = `ag_group_${group}`
  return te(key) ? t(key) : group
}
function groupHint(group: string): string {
  const key = `ag_group_${group}_hint`
  return te(key) ? t(key) : ''
}

const GROUP_ICONS: Record<string, string> = {
  products: 'mdi-package-variant-closed',
  orders: 'mdi-cart-outline',
  customers: 'mdi-account-box-outline',
  debt: 'mdi-cash-clock',
  [INTERNAL_FINANCE_GROUP]: 'mdi-bank-outline',
  reconciliation: 'mdi-file-compare',
  kiotviet: 'mdi-storefront-outline',
  knowledge: 'mdi-book-open-page-variant-outline',
  complaints: 'mdi-alert-circle-outline',
  internal_work: 'mdi-clipboard-check-outline',
  teamwork: 'mdi-account-group-outline',
  [SALES_TOOL_GROUP]: 'mdi-handshake-outline',
}
function groupIcon(group: string): string {
  return GROUP_ICONS[group] || 'mdi-toolbox-outline'
}
function toolsOf(group: string) {
  return toolGroups.value.find(g => g.group === group)?.tools || []
}
function groupTotal(group: string): number {
  return toolsOf(group).length
}
function groupSelectedCount(group: string): number {
  return toolsOf(group).filter(x => toolOn(x.info.name)).length
}
// One line under the group name: the ticked tools, so a closed panel still
// says what the agent may do.
function groupSummary(group: string): string {
  const on = toolsOf(group).filter(x => toolOn(x.info.name)).map(x => toolLabel(x.info.name))
  return on.length ? on.join(' · ') : t('ag_tools_group_none')
}
function toolCode(name: string): string {
  return name === SEPAY_LOOKUP_TOOL ? 'sepay_*' : name
}

function groupNames(group: string): string[] {
  return toolsOf(group).filter(x => x.usable).map(x => x.info.name)
}
function groupAllSelected(group: string): boolean {
  const names = groupNames(group)
  return names.length > 0 && names.every(toolOn)
}
function toggleGroup(group: string) {
  setTools(groupNames(group), !groupAllSelected(group))
}
function selectAllTools() {
  const usable = toolGroups.value.flatMap(g => g.tools.filter(x => x.usable).map(x => x.info.name))
  draft.value.tools = props.catalog.filter(x => usable.includes(x.name)).map(x => x.name)
  setTool(SEPAY_LOOKUP_TOOL, usable.includes(SEPAY_LOOKUP_TOOL))
}
function clearTools() {
  draft.value.tools = []
  setTool(SEPAY_LOOKUP_TOOL, false)
}

function onNameInput(name: string) {
  if (isNew.value && !keyTouched.value) draft.value.key = slugify(name || '')
}

function formatTime(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' })
}
function editorName(id: string): string {
  if (!id) return t('ag_revision_system')
  return props.userNames?.[id] || id.slice(0, 8)
}

async function load() {
  confirmDiscard.value = false
  saveAfterDiscard.value = false
  const request = ++loadRequest
  const identity = editorIdentity.value
  errors.value = {}
  loadError.value = ''
  loadedIdentity.value = ''
  loading.value = !isNew.value
  promptPreviewOpen.value = false
  draft.value = emptyAgent()
  snapshot.value = ''
  tab.value = 'config'
  keyTouched.value = false
  revisions.value = []
  revisionsLoaded.value = false
  revisionsLoading.value = false
  selectedRevision.value = null
  toolQuery.value = ''
  openPanels.value = []
  if (isNew.value) {
    draft.value = { ...emptyAgent(), kind: kindItems.value[0] }
    applyKind(draft.value)
    snapshot.value = serialize(draft.value)
    loadedIdentity.value = identity
    loading.value = false
    return
  }
  try {
    const [tenantId, agentId] = [props.tenantId, props.agentId]
    const { data } = await api.get(`/tenants/${tenantId}/ai-agents/${agentId}`)
    if (request !== loadRequest || identity !== editorIdentity.value || !props.modelValue) return
    draft.value = { ...emptyAgent(), ...data, tools: data.tools || [], knowledge_tags: data.knowledge_tags || [], options: data.options || {}, system_prompt: data.system_prompt || '' }
    snapshot.value = serialize(draft.value)
    loadedIdentity.value = identity
  } catch {
    if (request !== loadRequest || identity !== editorIdentity.value || !props.modelValue) return
    loadError.value = t('ag_load_failed')
    snapshot.value = ''
  } finally {
    if (request === loadRequest && identity === editorIdentity.value) loading.value = false
  }
}

async function loadRevisions() {
  if (isNew.value || revisionsLoaded.value) return
  // Another agent may be opened before this answers.
  const request = loadRequest
  revisionsLoading.value = true
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/ai-agents/${props.agentId}/revisions`)
    if (request !== loadRequest) return
    revisions.value = data.revisions || []
    revisionsLoaded.value = true
    selectedRevision.value = revisions.value[1] || revisions.value[0] || null
  } catch {
    if (request === loadRequest) emit('notify', t('ag_load_failed'), 'error')
  } finally {
    if (request === loadRequest) revisionsLoading.value = false
  }
}

function restoreRevision(rev: AgentRevision) {
  draft.value = draftFromRevision(draft.value, rev, props.catalog.map(tool => tool.name))
  tab.value = 'config'
  emit('notify', t('ag_revision_restored', { time: formatTime(rev.created_at) }), 'info')
}

// validate checks what the backend would refuse, so the message shows at
// the field without a round trip.
function validate(): boolean {
  const e: Record<string, string> = {}
  const a = draft.value
  if (!a.name.trim()) e.name = t('ag_err_name')
  if (isNew.value && !AGENT_KEY_PATTERN.test(a.key.trim())) e.key = t('ag_err_key')
  if (a.runtime === 'langflow' && !FLOW_ID_PATTERN.test((a.langflow_flow_id || '').trim())) e.langflow_flow_id = t('ag_err_flow')
  if (a.runtime === 'native' && !(a.system_prompt || '').trim()) e.system_prompt = t('ag_field_prompt_native_required')
  if (promptLength.value > MAX_PROMPT_CHARS) e.system_prompt = t('ag_err_prompt_long', { n: MAX_PROMPT_CHARS.toLocaleString('vi-VN') })
  const bad = unusableTools(props.catalog, a.tools, a.audience)
  if (bad.length) e.tools = t('ag_err_tools', { tools: bad.join(', ') })
  const guides = guidesEditor.value?.validate?.()
  if (guides) e['options.playbooks'] = guides
  errors.value = e
  return Object.keys(e).length === 0
}

function payload(): Agent {
  const a = draft.value
  const options = { ...a.options }
  if (!sepayEligible.value || !options.sepay_lookup) delete options.sepay_lookup
  if (options.temperature === null || (options.temperature as unknown) === '') delete options.temperature
  if ((options.max_tool_calls as unknown) === '' || options.max_tool_calls == null) delete options.max_tool_calls
  if (!runsTasks.value || !options.delegates?.length) delete options.delegates
  return {
    ...a,
    key: a.key.trim(),
    name: a.name.trim(),
    langflow_flow_id: (a.langflow_flow_id || '').trim(),
    provider: a.runtime === 'native' ? a.provider : '',
    model: a.runtime === 'native' ? (a.model || '').trim() : '',
    knowledge_tags: normalizeTags(a.knowledge_tags),
    options,
  }
}

async function save(discardBrowser = false) {
  if (!draftReady.value || props.readonly || saving.value || browserSaving.value || browserTesting.value) return
  if (!validate()) {
    tab.value = 'config'
    return
  }
  const browser = browserDirty.value && !discardBrowser ? browserSettings.value : null
  // Browser access given for the old runtime cannot be saved with the new one.
  if (browser?.runtimeChanged) {
    saveAfterDiscard.value = true
    confirmDiscard.value = true
    return
  }
  if (browser && !browser.validate()) {
    showBrowserPanel()
    return
  }
  saving.value = true
  try {
    // Changing only the browser access makes no new version of the agent.
    if (isNew.value || dirty.value || !browser) {
      const body = payload()
      const { data } = isNew.value
        ? await api.post(`/tenants/${props.tenantId}/ai-agents`, body)
        : await api.put(`/tenants/${props.tenantId}/ai-agents/${props.agentId}`, body)
      snapshot.value = serialize(draft.value)
      emit('saved', data)
    }
    if (browser && !await browser.save()) {
      showBrowserPanel()
      emit('notify', t('bw_grant_not_saved'), 'error')
      return
    }
    emit('notify', t('ag_saved', { name: draft.value.name }), 'success')
    close()
  } catch (err) {
    const fe = fieldErrorOf(err)
    if (fe) {
      errors.value = { [fe.field]: fe.message }
      tab.value = 'config'
    } else {
      emit('notify', t('ag_save_failed'), 'error')
    }
  } finally {
    saving.value = false
  }
}

async function remove() {
  deleting.value = true
  try {
    await api.delete(`/tenants/${props.tenantId}/ai-agents/${props.agentId}`)
    confirmDelete.value = false
    emit('deleted', props.agentId)
    emit('notify', t('ag_deleted'), 'success')
    close()
  } catch (err) {
    confirmDelete.value = false
    emit('notify', errorCodeOf(err) === 'in_use' ? t('ag_delete_in_use') : t('ag_save_failed'), 'error')
  } finally {
    deleting.value = false
  }
}

function requestClose() {
  if (browserSaving.value || saving.value || deleting.value) return
  saveAfterDiscard.value = false
  if ((!props.readonly && dirty.value) || browserDirty.value) {
    confirmDiscard.value = true
    return
  }
  close()
}

function close() {
  confirmDiscard.value = false
  emit('update:modelValue', false)
}

watch(() => [props.modelValue, props.tenantId, props.agentId] as const, ([open]) => {
  if (open) {
    load()
  } else {
    loadRequest++
    loadedIdentity.value = ''
    promptPreviewOpen.value = false
  }
}, { immediate: true })

watch(tab, v => {
  if (v === 'revisions') loadRevisions()
})

defineExpose({ draft, errors, save, validate, restoreRevision, loadRevisions, revisions, selectedRevision, dirty, requestClose, confirmDiscard, tab })
</script>

<style scoped>
.editor-header {
  padding: 16px 24px;
}
.header-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: rgba(var(--v-theme-primary), 0.1);
  flex-shrink: 0;
}
.editor-title {
  font-size: 1.125rem;
  font-weight: 600;
  line-height: 1.35;
  letter-spacing: -0.01em;
}
.editor-body {
  min-height: 420px;
  padding: 20px 24px 24px;
}
.editor-body :deep(.v-field__input) {
  font-size: 0.875rem;
  line-height: 1.5;
}
.editor-body :deep(.v-label) {
  font-size: 0.875rem;
}
.editor-body :deep(.v-input__details) {
  padding-top: 5px;
}
.editor-body :deep(.v-messages__message) {
  font-size: 0.75rem;
  line-height: 1.45;
}
.field-row {
  row-gap: 4px;
}
.field-label {
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.4;
  color: rgba(var(--v-theme-on-surface), 0.87);
}
.field-hint {
  font-size: 0.75rem;
  line-height: 1.45;
  color: rgba(var(--v-theme-on-surface), 0.62);
}
.form-section {
  margin-top: 22px;
  padding-top: 20px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.section-title {
  display: flex;
  align-items: center;
  font-weight: 600;
  font-size: 0.9375rem;
  line-height: 1.4;
  margin-bottom: 4px;
}
.audience-status-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 20px;
  flex-wrap: wrap;
}
.audience-col {
  flex: 1 1 360px;
  min-width: 0;
}
.status-col {
  flex: 0 0 auto;
  min-width: 170px;
}
.segmented-toggle {
  display: inline-flex;
  flex-wrap: wrap;
  height: auto !important;
  min-height: 42px;
  padding: 4px;
  gap: 4px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px !important;
  background: rgba(var(--v-theme-on-surface), 0.035);
  overflow: visible;
  max-width: 100%;
}
.segmented-toggle--compact {
  min-height: 36px;
  padding: 3px;
  gap: 3px;
  border-radius: 8px !important;
}
.segmented-toggle :deep(.segmented-btn) {
  height: 32px !important;
  min-width: 0;
  padding: 0 14px !important;
  border: 1px solid transparent !important;
  border-radius: 7px !important;
  font-size: 0.875rem;
  font-weight: 500;
  line-height: 1.2;
  letter-spacing: normal;
  text-transform: none;
  color: rgba(var(--v-theme-on-surface), 0.72);
  background: transparent;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease, box-shadow 0.15s ease;
}
.segmented-toggle--compact :deep(.segmented-btn) {
  height: 28px !important;
  padding: 0 10px !important;
  border-radius: 6px !important;
  font-size: 0.8125rem;
}
.segmented-toggle :deep(.segmented-btn:hover:not(.segmented-btn--active)) {
  color: rgba(var(--v-theme-on-surface), 0.92);
  background: rgba(var(--v-theme-on-surface), 0.04);
}
.segmented-toggle :deep(.segmented-btn--active) {
  color: rgb(var(--v-theme-primary)) !important;
  font-weight: 600;
  background: rgb(var(--v-theme-surface)) !important;
  border-color: rgba(var(--v-theme-primary), 0.28) !important;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.08);
}
.segmented-toggle :deep(.segmented-btn--active .v-btn__overlay) {
  opacity: 0 !important;
}
.status-pill {
  display: inline-flex;
  align-items: center;
  min-height: 42px;
  padding: 0 14px;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  background: rgba(var(--v-theme-on-surface), 0.025);
  transition: border-color 0.15s ease, background-color 0.15s ease;
}
.status-pill--active {
  border-color: rgba(var(--v-theme-primary), 0.28);
  background: rgba(var(--v-theme-primary), 0.04);
}
.status-pill :deep(.v-label) {
  font-size: 0.875rem;
  font-weight: 500;
  opacity: 1;
}
.prompt-counter {
  font-size: 0.75rem;
  font-weight: 500;
  line-height: 1.4;
  padding: 2px 8px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.05);
  color: rgba(var(--v-theme-on-surface), 0.68);
}
.font-mono-field :deep(textarea),
.font-mono-field :deep(input) {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 0.84375rem;
  line-height: 1.5;
}
.prompt-field :deep(textarea) {
  font-size: 0.875rem;
  line-height: 1.6;
}
.tool-search {
  flex: 1 1 240px;
  max-width: 360px;
}
/* Tool groups: one bordered list of accordion rows. */
.tool-panels {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  overflow: hidden;
}
.tool-panel + .tool-panel {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.tool-panel :deep(.v-expansion-panel__shadow) {
  display: none;
}
.tool-panel-title {
  min-height: 56px !important;
  padding: 10px 16px;
}
.tool-panel :deep(.v-expansion-panel-title--active) {
  background: rgba(var(--v-theme-primary), 0.04);
}
.tool-panel :deep(.v-expansion-panel-text__wrapper) {
  padding: 8px 16px 14px;
}
.tool-panel-summary {
  font-size: 0.75rem;
  line-height: 1.35;
  color: rgba(var(--v-theme-on-surface), 0.6);
}
/* Tools of an open group in two columns on wide screens, one on phones. */
.tool-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 360px), 1fr));
  column-gap: 16px;
}
/* One tool per row: checkbox, then the label (name, code, tags) wrapping
   in its own column, then the help icon. All top-aligned with the first
   line of the label. */
.tool-row {
  display: flex;
  align-items: flex-start;
  gap: 4px;
  padding: 2px 0;
}
.tool-checkbox {
  flex: 1 1 0;
  min-width: 0;
}
.tool-checkbox :deep(.v-selection-control) {
  align-items: flex-start;
  min-height: 0;
}
.tool-checkbox :deep(.v-label) {
  padding-top: 8px;
  white-space: normal;
}
/* Required tools of a sales agent are locked on, not unavailable: keep them
   readable. */
.tool-locked :deep(.v-selection-control--disabled) {
  opacity: 1;
}
.tool-help {
  flex: none;
  margin-top: 6px;
}
.tool-label {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 6px;
  font-size: 0.875rem;
  line-height: 1.4;
}
.tool-code {
  font-size: 0.75rem;
  padding: 1px 6px;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.7);
}
.tabular {
  font-variant-numeric: tabular-nums;
}
.editor-footer {
  padding: 14px 24px;
}
.footer-btn {
  min-width: 92px;
}
.revision-list {
  max-height: 460px;
  overflow-y: auto;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
}
.prompt-view {
  max-height: 460px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 0.85rem;
  line-height: 1.5;
  padding: 12px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.04);
}
.diff-add {
  background: rgba(var(--v-theme-success), 0.14);
}
.diff-del {
  background: rgba(var(--v-theme-error), 0.12);
  text-decoration: line-through;
  text-decoration-color: rgba(var(--v-theme-error), 0.5);
}
.diff-gap {
  color: rgba(var(--v-theme-on-surface), 0.55);
  font-style: italic;
  padding: 2px 0;
}
@media (max-width: 600px) {
  .editor-header {
    padding: 14px 16px;
  }
  .editor-body {
    padding: 16px;
  }
  .editor-footer {
    padding: 12px 16px;
  }
  .status-col {
    width: 100%;
  }
}
</style>
