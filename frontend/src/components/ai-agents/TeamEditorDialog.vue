<template>
  <v-dialog :model-value="modelValue" max-width="1040" content-class="team-editor-panel" persistent aria-labelledby="team-editor-title" @update:model-value="v => !v && requestClose()" @after-leave="giveFocusBack">
    <v-card class="cqa-dialog team-editor" data-testid="team-editor">
      <v-card-title>
        <v-icon aria-hidden="true">{{ isSales ? 'mdi-handshake-outline' : 'mdi-account-group-outline' }}</v-icon>
        <div class="heading">
          <h2 id="team-editor-title">{{ isNew ? $t('ag_new_team') : (draft.name || $t('ag_team')) }}</h2>
          <span v-if="team?.is_default" class="cqa-pill is-default">{{ $t('ag_team_default_badge') }}</span>
          <span v-if="isSales" class="cqa-pill is-selling">{{ $t('ag_team_sales_badge') }}</span>
          <span v-if="!draft.is_active" class="cqa-pill is-quiet">{{ $t('ag_inactive') }}</span>
        </div>
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="$t(readonly ? 'ag_close' : 'cancel')" @click="requestClose" />
      </v-card-title>

      <DialogSections ref="body" v-model="section" :label="$t('ag_team_sections')" :sections="sections">
        <v-alert v-if="readonly" type="info" variant="tonal" density="compact" class="mb-4">{{ $t('ag_readonly_hint') }}</v-alert>

        <!-- Name, on or off, shared voice, channels -->
        <section v-show="section === 'general'" aria-labelledby="team-part-general">
          <h3 id="team-part-general">{{ $t('ag_team_part_general') }}</h3>
          <p class="lead">{{ $t(isSales ? 'ag_team_sales_note' : 'ag_team_part_general_hint') }}</p>
          <div class="identity">
            <v-text-field
              v-model="draft.name"
              :label="$t('ag_team_name')"
              :error-messages="errors.name"
              :readonly="readonly"
              counter="120"
              density="comfortable"
              variant="outlined"
              class="identity-name"
              data-testid="team-name"
            />
            <div class="identity-state">
              <div class="state" :class="{ 'is-on': draft.is_active }">
                <v-switch
                  v-model="draft.is_active"
                  :label="draft.is_active ? $t('ag_active') : $t('ag_inactive')"
                  :disabled="readonly || !!team?.is_default"
                  density="compact"
                  hide-details
                  inset
                  color="primary"
                />
              </div>
              <p v-if="team?.is_default" class="note">{{ $t('ag_team_default_always_on') }}</p>
              <p v-if="errors.is_active" class="note text-error">{{ errors.is_active }}</p>
            </div>
          </div>

          <div v-if="isSales && !readonly && personaTemplates.length" class="d-flex justify-end mb-1">
            <v-menu>
              <template #activator="{ props: menu }">
                <v-btn v-bind="menu" size="small" variant="text" color="primary" prepend-icon="mdi-text-box-outline" data-testid="team-persona-template">{{ $t('ag_use_template') }}</v-btn>
              </template>
              <v-list density="compact">
                <v-list-item v-for="tpl in personaTemplates" :key="tpl.key" :title="tpl.title" @click="draft.persona_prompt = tpl.text" />
              </v-list>
            </v-menu>
          </div>
          <v-textarea
            v-model="draft.persona_prompt"
            :label="$t('ag_team_persona')"
            :hint="$t('ag_team_persona_hint')"
            :placeholder="$t('ag_team_persona_placeholder')"
            persistent-hint
            :error-messages="errors.persona_prompt"
            :readonly="readonly"
            rows="5"
            auto-grow
            variant="outlined"
            class="prompt"
            data-testid="team-persona"
          />

          <template v-if="team && !isSales">
            <h4>{{ $t('ag_team_channels') }}</h4>
            <div class="channels">
              <span v-for="ch in team.channels" :key="ch.id" class="channel">
                <ChannelLabel :channel-type="ch.channel_type" :channel-id="ch.id" :avatar-url="ch.avatar_url" :name="ch.name" />
              </span>
              <span v-if="!team.channels.length" class="note">{{ $t('ag_team_no_channels') }}</span>
            </div>
            <p class="note mt-2">{{ $t('ag_team_channels_hint') }}</p>
          </template>
          <p v-if="!readonly && deleteBlockedReason" class="note mt-2" data-testid="team-delete-reason">{{ deleteBlockedReason }}</p>
        </section>

        <!-- Members, and who answers with them -->
        <section v-show="section === 'members'" aria-labelledby="team-part-members">
          <h3 id="team-part-members">{{ $t('ag_team_members') }}</h3>
          <p class="lead">{{ $t(isSales ? 'ag_team_sales_members_hint' : 'ag_team_members_hint') }}</p>
          <v-alert v-if="errors.members || errors.default_agent_id" type="error" variant="tonal" density="compact" class="mb-3">
            {{ errors.members || errors.default_agent_id }}
          </v-alert>

          <!-- The sales coordinator only serves customers with a mission -->
          <template v-if="!isSales">
            <div class="answers">
              <h4>{{ $t('ag_team_who_answers') }}</h4>
              <TeamRoutes :members="memberStates" :default-agent-id="draft.default_agent_id" :off="!draft.is_active" data-testid="team-who-answers" />
            </div>
            <v-alert v-if="!draft.is_active" type="info" variant="tonal" density="compact" class="mb-3">{{ $t('ag_channel_team_inactive') }}</v-alert>
            <template v-else>
              <v-alert v-for="aud in silent" :key="aud" type="warning" variant="tonal" density="compact" class="mb-3" :data-testid="`team-silent-${aud}`">
                {{ $t(`ag_silent_warning_${aud}`) }}
              </v-alert>
            </template>
          </template>

          <TeamMembers
            :members="members"
            :agent-of="agentOf"
            :default-agent-id="draft.default_agent_id"
            :readonly="readonly"
            :sales="isSales"
            @move="move"
            @remove="removeMember"
            @toggle="(idx, on) => { members[idx]!.enabled = on }"
            @default="id => { draft.default_agent_id = id }"
          />
          <v-autocomplete
            v-if="!readonly"
            v-model="addAgentId"
            :items="addableAgents"
            item-title="name"
            item-value="id"
            :label="$t('ag_team_add_member')"
            :no-data-text="$t('ag_team_no_more_agents')"
            prepend-inner-icon="mdi-plus"
            density="comfortable"
            clearable
            hide-details
            class="mt-3"
            data-testid="team-add-member"
            @update:model-value="addMember"
          >
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :subtitle="`${item.key} · ${$t(`ag_audience_${item.audience}`)}`">
                <template #prepend><AgentTile :name="item.name" :size="32" :status="item.is_active ? '' : 'off'" class="mr-3" /></template>
              </v-list-item>
            </template>
          </v-autocomplete>
        </section>

        <!-- How the coordinator picks among the team's agents -->
        <section v-if="!isSales" v-show="section === 'routing'" aria-labelledby="team-part-routing">
          <h3 id="team-part-routing">{{ $t('ag_team_routing') }}</h3>
          <p class="lead">{{ $t('ag_team_routing_note') }}</p>
          <v-textarea
            v-model="draft.router_prompt"
            :label="$t('ag_team_router_prompt')"
            :hint="$t('ag_team_router_prompt_hint')"
            persistent-hint
            :error-messages="errors.router_prompt"
            :readonly="readonly"
            rows="6"
            auto-grow
            variant="outlined"
            class="prompt mb-4"
            data-testid="team-router-prompt"
          />
          <v-text-field
            v-model.number="draft.options.sticky_minutes"
            type="number"
            min="0"
            max="1440"
            :label="$t('ag_team_sticky')"
            :hint="$t('ag_team_sticky_hint')"
            persistent-hint
            :error-messages="errors['options.sticky_minutes']"
            :readonly="readonly"
            class="short mb-3"
            data-testid="team-sticky"
          />
          <v-switch v-model="draft.options.disable_handoff" :label="$t('ag_team_disable_handoff')" color="primary" :disabled="readonly" hide-details data-testid="team-handoff" />
        </section>

        <template v-if="isSales">
          <!-- Working with the person in charge of a mission -->
          <section v-show="section === 'manager'" aria-labelledby="team-part-manager" data-testid="team-sales-settings">
            <h3 id="team-part-manager">{{ $t('ag_sales_settings_title') }}</h3>
            <p class="lead">{{ $t('ag_sales_settings_hint') }}</p>
            <v-switch v-model="askManager" :label="$t('ag_sales_ask_on')" color="primary" inset density="compact" :disabled="readonly"
              :hint="$t('ag_sales_ask_hint')" persistent-hint data-testid="team-sales-ask" />
            <v-row dense class="mt-4">
              <v-col cols="12" md="4">
                <v-text-field v-model.number="sales.question_hours" type="number" min="1" max="72" :label="$t('ag_sales_hours')" :hint="$t('ag_sales_hours_hint')"
                  persistent-hint :disabled="!askManager" :readonly="readonly" :error-messages="errors['options.sales.question_hours']" density="comfortable" variant="outlined"
                  data-testid="team-sales-hours" />
              </v-col>
              <v-col cols="12" md="8">
                <ChannelSelect v-model="sales.contact_channel_id" :items="contactItems" :label="$t('ag_sales_contact')" :hint="$t('ag_sales_contact_hint')" persistent-hint
                  :readonly="readonly" :error-messages="errors['options.sales.contact_channel_id']" density="comfortable" variant="outlined" data-testid="team-sales-contact" />
              </v-col>
              <v-col cols="12">
                <v-radio-group v-model="sales.report" :label="$t('ag_sales_report')" density="compact" hide-details :disabled="readonly" data-testid="team-sales-report">
                  <v-radio value="key" :label="$t('ag_sales_report_key')" />
                  <v-radio value="all" :label="$t('ag_sales_report_all')" />
                  <v-radio value="none" :label="$t('ag_sales_report_none')" />
                </v-radio-group>
              </v-col>
            </v-row>
          </section>

          <!-- What the sales agent reads about the customer before it answers -->
          <section v-show="section === 'context'" aria-labelledby="team-part-context">
            <h3 id="team-part-context">{{ $t('ag_team_part_context') }}</h3>
            <v-switch v-model="contextOn" :label="$t('ag_sales_context_on')" color="primary" inset density="compact" :disabled="readonly"
              :hint="$t('ag_sales_context_hint')" persistent-hint data-testid="team-sales-context" />
            <div v-if="contextOn" class="mt-3" data-testid="team-sales-context-tools">
              <v-checkbox v-for="tool in contextToolNames" :key="tool" v-model="sales.context_tools" :value="tool" density="compact" hide-details
                :disabled="readonly" :data-testid="`team-sales-context-${tool}`">
                <template #label>
                  <div>
                    <div class="text-body-2">{{ $t(`ag_sales_context_tool_${tool}`) }}</div>
                    <div class="note">{{ $t(`ag_sales_context_tool_${tool}_hint`) }}</div>
                  </div>
                </template>
              </v-checkbox>
              <p class="note mt-2">{{ $t('ag_sales_context_note') }}</p>
            </div>
          </section>
        </template>
      </DialogSections>

      <v-card-actions class="foot">
        <v-tooltip v-if="!isNew && !readonly" :disabled="!deleteBlockedReason" location="top">
          <template #activator="{ props: tip }">
            <span v-bind="tip">
              <v-btn color="error" variant="text" prepend-icon="mdi-delete-outline" :disabled="!!deleteBlockedReason || saving" data-testid="team-delete" @click="confirmDelete = true">{{ $t('delete') }}</v-btn>
            </span>
          </template>
          {{ deleteBlockedReason }}
        </v-tooltip>
        <p class="foot-note" aria-live="polite">
          <span v-if="strayError" class="text-error" data-testid="team-error">{{ strayError }}</span>
          <span v-else-if="unsavedText" data-testid="team-unsaved">{{ unsavedText }}</span>
        </p>
        <v-btn variant="outlined" @click="requestClose">{{ readonly ? $t('ag_close') : $t('cancel') }}</v-btn>
        <v-btn v-if="!readonly" color="primary" variant="flat" :loading="saving" data-testid="team-save" @click="save">{{ $t('save') }}</v-btn>
      </v-card-actions>
    </v-card>

    <v-dialog v-model="confirmDelete" max-width="460">
      <v-card class="cqa-dialog">
        <v-card-title>{{ $t('ag_team_delete_title') }}</v-card-title>
        <v-card-text>{{ $t('ag_team_delete_body', { name: draft.name }) }}</v-card-text>
        <v-card-actions class="justify-end">
          <v-btn variant="outlined" @click="confirmDelete = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="team-delete-confirm" @click="remove">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="confirmDiscard" max-width="420">
      <v-card class="cqa-dialog">
        <v-card-title>{{ $t('ag_discard_title') }}</v-card-title>
        <v-card-text>{{ $t('ag_discard_body') }}</v-card-text>
        <v-card-actions class="justify-end">
          <v-btn variant="outlined" @click="confirmDiscard = false">{{ $t('ag_keep_editing') }}</v-btn>
          <v-btn color="error" variant="flat" @click="close">{{ $t('ag_discard') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import ChannelLabel from '../channels/ChannelLabel.vue'
import ChannelSelect from '../channels/ChannelSelect.vue'
import AgentTile from '../agent-tasks/AgentTile.vue'
import DialogSections, { type DialogSection } from '../DialogSections.vue'
import TeamMembers from './TeamMembers.vue'
import TeamRoutes from './TeamRoutes.vue'
import { useFocusBack } from '../../utils/focusBack'
import type { Agent, MemberInput, SalesOptions, Team, TeamInput } from './types'
import { errorCodeOf, fieldErrorOf } from './types'
import { MAX_PROMPT_CHARS, moveItem, pickAgent, silentAudiences } from './agentRules'

const props = defineProps<{
  modelValue: boolean
  tenantId: string
  // null for a new team.
  team: Team | null
  agents: Agent[]
  readonly?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  saved: [team: Team]
  deleted: [id: string]
  notify: [text: string, color: string]
}>()

const { t } = useI18n()

function emptyInput(): TeamInput {
  return { name: '', persona_prompt: '', router_prompt: '', default_agent_id: '', is_active: true, options: {}, members: [] }
}

const draft = ref<TeamInput>(emptyInput())
const members = ref<MemberInput[]>([])
const snapshot = ref('')
const errors = ref<Record<string, string>>({})
const saving = ref(false)
const deleting = ref(false)
const confirmDelete = ref(false)
const confirmDiscard = ref(false)
const addAgentId = ref<string | null>(null)

const isNew = computed(() => !props.team)
const agentsById = computed(() => new Map(props.agents.map(a => [a.id, a])))
function agentOf(id: string): Agent | undefined {
  return agentsById.value.get(id) || props.team?.members.find(a => a.id === id)
}

// The sales coordinator holds only Sales agents, other teams none.
const isSales = computed(() => props.team?.kind === 'sales')
const addableAgents = computed(() => props.agents.filter(a => !members.value.some(m => m.agent_id === a.id) &&
  (a.kind === 'sales') === isSales.value))

// The read tools whose answers can be pre-loaded into a sales agent's
// prompt (server: agents.SalesContextTools), and the default pick.
const contextToolNames = ['customer_purchase_history', 'recommend_products', 'lookup_debt']
const contextDefault = ['customer_purchase_history', 'recommend_products']
const sales = ref<Required<SalesOptions>>({
  no_manager_questions: false, question_hours: 4, report: 'key', contact_channel_id: '', context_off: false, context_tools: [...contextDefault],
})
const askManager = computed({
  get: () => !sales.value.no_manager_questions,
  set: v => { sales.value.no_manager_questions = !v },
})
const contextOn = computed({
  get: () => !sales.value.context_off,
  set: v => { sales.value.context_off = !v },
})
interface SalesTemplate { key: string, title: string, field: string, text: string }
const templates = ref<SalesTemplate[]>([])
const personaTemplates = computed(() => templates.value.filter(x => x.field === 'team_persona'))
const contactChannels = ref<{ id: string, name: string, channel_type: string }[]>([])
const contactItems = computed(() => [
  { title: t('ag_sales_contact_auto'), value: '' },
  ...contactChannels.value.map(ch => ({ title: `${ch.name} · ${t(`ag_channel_type_${ch.channel_type}`)}`, value: ch.id, channel_type: ch.channel_type })),
])
async function loadSalesExtras() {
  try {
    const [opts, tpl] = await Promise.all([
      api.get(`/tenants/${props.tenantId}/sales-missions/options`),
      api.get(`/tenants/${props.tenantId}/sales-templates`),
    ])
    contactChannels.value = opts.data.contact_channels || []
    templates.value = tpl.data.templates || []
  } catch {
    // The settings still save with the automatic contact channel.
  }
}

const memberStates = computed(() => members.value
  .map(m => ({ agent: agentOf(m.agent_id), enabled: m.enabled }))
  .filter((m): m is { agent: Agent, enabled: boolean } => !!m.agent))
const silent = computed(() => silentAudiences(memberStates.value))
const picks = computed(() => ({
  customer: pickAgent(memberStates.value, draft.value.default_agent_id, 'customer'),
  staff: pickAgent(memberStates.value, draft.value.default_agent_id, 'staff'),
}))

// Channels pointing at the team itself block deleting it; channels that
// only fall back to the default team do not (and the default never goes).
const deleteBlockedReason = computed(() => {
  if (!props.team) return ''
  if (props.team.is_default) return t('ag_team_delete_default')
  const own = props.team.channels.filter(ch => ch.ai_team_id === props.team!.id)
  return own.length ? t('ag_team_delete_has_channels', { channels: own.map(ch => ch.name).join(', ') }) : ''
})

// What each section edits, in the form it is saved: a draft is a section that
// differs from the snapshot, so closing and the marks always agree.
function parts(): Record<string, unknown> {
  const d = draft.value, so = sales.value
  const sticky = d.options.sticky_minutes as number | string | null | undefined
  return {
    general: [d.name, d.is_active, d.persona_prompt],
    members: [members.value.map(m => [m.agent_id, m.enabled]), d.default_agent_id],
    routing: [d.router_prompt, sticky === '' ? null : sticky ?? null, !!d.options.disable_handoff],
    ...(isSales.value ? {
      manager: [so.no_manager_questions, so.question_hours, so.report, so.contact_channel_id],
      context: [so.context_off, contextToolNames.filter(x => so.context_tools.includes(x))],
    } : {}),
  }
}
const serialize = () => JSON.stringify(parts())
const unsaved = computed(() => {
  if (!snapshot.value || props.readonly) return []
  const saved = JSON.parse(snapshot.value) as Record<string, unknown>
  return Object.entries(parts()).filter(([key, part]) => JSON.stringify(part) !== JSON.stringify(saved[key])).map(([key]) => key)
})
const dirty = computed(() => snapshot.value !== '' && serialize() !== snapshot.value)

const section = ref('general')
const body = useTemplateRef('body')
// Which section shows the error of a field the server refused.
const errorSections: Record<string, string> = {
  name: 'general', is_active: 'general', persona_prompt: 'general',
  members: 'members', default_agent_id: 'members',
  router_prompt: 'routing', 'options.sticky_minutes': 'routing',
  'options.sales.question_hours': 'manager', 'options.sales.contact_channel_id': 'manager',
}
const sections = computed(() => {
  const list: DialogSection[] = [
    { key: 'general', title: t('ag_team_part_general'), icon: 'mdi-card-account-details-outline' },
    { key: 'members', title: t('ag_team_part_members'), icon: 'mdi-robot-outline', note: String(members.value.length) },
    ...(isSales.value ? [
      { key: 'manager', title: t('ag_team_part_manager'), icon: 'mdi-account-tie-outline' },
      { key: 'context', title: t('ag_team_part_context'), icon: 'mdi-card-search-outline' },
    ] : [{ key: 'routing', title: t('ag_team_part_routing'), icon: 'mdi-routes' }]),
  ]
  const failed = new Set(Object.keys(errors.value).map(field => errorSections[field]))
  return list.map(item => {
    const marks: DialogSection['marks'] = []
    if (failed.has(item.key)) marks.push({ tone: 'error', label: t('ag_team_mark_error') })
    else if (item.key === 'members' && !isSales.value && draft.value.is_active && silent.value.length) {
      marks.push({ tone: 'warning', label: `${t('ag_silent')}: ${silent.value.map(a => t(`ag_sender_${a}`)).join(', ')}` })
    }
    if (unsaved.value.includes(item.key)) marks.push({ tone: 'draft', label: t('ag_team_mark_draft') })
    return { ...item, marks }
  })
})
const unsavedText = computed(() => {
  const titles = sections.value.filter(item => unsaved.value.includes(item.key)).map(item => item.title)
  return titles.length ? t('ag_team_unsaved', { sections: titles.join(', ') }) : ''
})
// An error about a field no section shows.
const strayError = computed(() => Object.entries(errors.value).find(([field]) => !errorSections[field])?.[1] || '')

/** Shows a refused field where it is edited. */
async function showError(field: string, message: string) {
  // The server names persona_prompt for either prompt that is too long.
  const long = (text: string) => [...text].length > MAX_PROMPT_CHARS
  if (field === 'persona_prompt' && !long(draft.value.persona_prompt) && long(draft.value.router_prompt)) field = 'router_prompt'
  errors.value = { [field]: message }
  if (errorSections[field]) section.value = errorSections[field]
  await nextTick()
  body.value?.focusError?.()
}
const giveFocusBack = useFocusBack(() => props.modelValue)

function load() {
  errors.value = {}
  section.value = 'general'
  body.value?.toTop?.()
  addAgentId.value = null
  const team = props.team
  if (!team) {
    draft.value = emptyInput()
    members.value = []
  } else {
    draft.value = {
      name: team.name,
      persona_prompt: team.persona_prompt || '',
      router_prompt: team.router_prompt || '',
      default_agent_id: team.default_agent_id || '',
      is_active: team.is_active,
      options: { ...(team.options || {}) },
      members: [],
    }
    const memberships = [...(team.memberships || [])].sort((a, b) => a.position - b.position)
    members.value = memberships.length
      ? memberships.map(m => ({ agent_id: m.agent_id, position: m.position, enabled: m.enabled }))
      : team.members.map((a, i) => ({ agent_id: a.id, position: i, enabled: true }))
  }
  const so = props.team?.options?.sales || {}
  sales.value = {
    no_manager_questions: !!so.no_manager_questions, question_hours: so.question_hours || 4,
    report: so.report || 'key', contact_channel_id: so.contact_channel_id || '',
    context_off: !!so.context_off,
    context_tools: so.context_tools?.length ? contextToolNames.filter(x => so.context_tools!.includes(x)) : [...contextDefault],
  }
  if (isSales.value) loadSalesExtras()
  snapshot.value = serialize()
}

function move(from: number, to: number) {
  members.value = moveItem(members.value, from, to)
}
function removeMember(idx: number) {
  const [gone] = members.value.splice(idx, 1)
  if (gone && draft.value.default_agent_id === gone.agent_id) draft.value.default_agent_id = ''
}
function addMember(id: string | null) {
  if (!id) return
  if (!members.value.some(m => m.agent_id === id)) {
    members.value.push({ agent_id: id, position: members.value.length, enabled: true })
  }
  // Clear after the autocomplete has applied the selection.
  setTimeout(() => { addAgentId.value = null })
}

function payload(): TeamInput {
  const options = { ...draft.value.options }
  if ((options.sticky_minutes as unknown) === '' || options.sticky_minutes == null) delete options.sticky_minutes
  if (!options.disable_handoff) delete options.disable_handoff
  delete options.sales
  if (isSales.value) {
    const so = sales.value
    options.sales = {
      no_manager_questions: so.no_manager_questions || undefined,
      question_hours: Math.min(72, Math.max(1, Number(so.question_hours) || 4)),
      report: so.report || 'key',
      contact_channel_id: so.contact_channel_id || undefined,
      // Nothing ticked reads as "pre-load nothing".
      context_off: so.context_off || !so.context_tools.length || undefined,
      context_tools: so.context_tools.length ? contextToolNames.filter(x => so.context_tools.includes(x)) : undefined,
    }
  }
  return {
    ...draft.value,
    name: draft.value.name.trim(),
    options,
    members: members.value.map((m, i) => ({ agent_id: m.agent_id, position: i, enabled: m.enabled })),
  }
}

async function save() {
  errors.value = {}
  if (!draft.value.name.trim()) {
    void showError('name', t('ag_err_name'))
    return
  }
  saving.value = true
  try {
    const body = payload()
    const { data } = isNew.value
      ? await api.post(`/tenants/${props.tenantId}/ai-teams`, body)
      : await api.put(`/tenants/${props.tenantId}/ai-teams/${props.team!.id}`, body)
    snapshot.value = serialize()
    emit('saved', data)
    emit('notify', t('ag_team_saved', { name: data.name }), 'success')
    close()
  } catch (err) {
    const fe = fieldErrorOf(err)
    if (fe) void showError(fe.field, fe.message)
    else emit('notify', t('ag_save_failed'), 'error')
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (!props.team) return
  deleting.value = true
  try {
    await api.delete(`/tenants/${props.tenantId}/ai-teams/${props.team.id}`)
    confirmDelete.value = false
    emit('deleted', props.team.id)
    emit('notify', t('ag_team_deleted'), 'success')
    close()
  } catch (err) {
    confirmDelete.value = false
    emit('notify', errorCodeOf(err) === 'in_use' ? t('ag_team_delete_in_use') : t('ag_save_failed'), 'error')
  } finally {
    deleting.value = false
  }
}

function requestClose() {
  if (!props.readonly && dirty.value) {
    confirmDiscard.value = true
    return
  }
  close()
}
function close() {
  confirmDiscard.value = false
  emit('update:modelValue', false)
}

watch(() => [props.modelValue, props.team?.id] as const, ([open]) => {
  if (open) load()
}, { immediate: true })

defineExpose({ draft, members, errors, section, sections, silent, picks, save, move, addMember, removeMember, dirty, deleteBlockedReason })
</script>

<style scoped>
.team-editor {
  display: flex;
  /* Vuetify sizes the card of a dialog by its flex basis; let the height count. */
  flex: 0 1 auto;
  flex-direction: column;
  height: min(720px, calc(100dvh - 48px));
}
.team-editor > .v-card-title { flex: none; flex-wrap: nowrap; }
.heading { display: flex; flex: 1; align-items: center; flex-wrap: wrap; gap: 4px 8px; min-width: 0; }
.heading h2 { margin: 0; font: inherit; overflow-wrap: anywhere; }
.cqa-pill.is-default { --tone: var(--v-theme-primary); }
.cqa-pill.is-selling { --tone: 216, 67, 21; }

.team-editor h3 { margin: 0; font-size: 1rem; font-weight: 650; line-height: 1.5; letter-spacing: normal; }
.team-editor h4 { margin: 20px 0 8px; font-size: 0.8125rem; font-weight: 650; line-height: 1.4; letter-spacing: normal; color: var(--cqa-muted); }
.lead { margin: 2px 0 16px; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.55; }
.note { margin: 0; color: var(--cqa-muted); font-size: 0.75rem; line-height: 1.5; }

.identity { display: flex; align-items: flex-start; flex-wrap: wrap; gap: 8px 16px; margin-bottom: 18px; }
.identity-name { flex: 1 1 300px; min-width: 0; }
.identity-state { flex: 0 1 auto; }
.identity-state .note { margin-top: 4px; }
.state { display: inline-flex; align-items: center; min-height: 48px; padding: 0 16px; border: 1px solid var(--cqa-line); border-radius: 10px; background: var(--cqa-tint); transition: border-color 0.25s ease, background-color 0.25s ease; }
.state.is-on { border-color: rgba(var(--v-theme-primary), 0.3); background: rgba(var(--v-theme-primary), 0.05); }
.state :deep(.v-label) { font-size: 0.875rem; font-weight: 550; opacity: 1; }
.prompt :deep(textarea) { font-size: 0.875rem; line-height: 1.6; }
.short { max-width: 360px; }

.channels { display: flex; flex-wrap: wrap; gap: 6px; }
.channel { display: inline-flex; max-width: 100%; min-height: 32px; align-items: center; padding: 4px 12px 4px 8px; border: 1px solid var(--cqa-line); border-radius: 16px; font-size: 0.8125rem; }

.answers { margin-bottom: 12px; padding: 12px 16px 16px; border-radius: var(--cqa-radius-inner); background: rgba(var(--v-theme-on-surface), 0.035); }
.answers h4 { margin-top: 0; }

.foot { flex: none; }
.foot-note { flex: 1; min-width: 0; margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.4; text-align: end; }
@media (max-width: 599.98px) {
  :global(.v-dialog > .team-editor-panel) { max-height: calc(100% - 16px); }
  .team-editor { height: calc(100dvh - 16px); }
  .team-editor > .v-card-title { padding: 12px 12px 12px 16px !important; }
  .foot-note { order: -1; flex-basis: 100%; text-align: start; }
  .foot-note:not(:has(*)) { height: 0; margin-block-end: -8px; }
  .foot > :deep(.v-btn:last-of-type) { flex: 1; }
}
@media (prefers-reduced-motion: reduce) { .state { transition: none; } }
</style>
