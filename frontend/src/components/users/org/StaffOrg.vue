<!--
  Everyone in the workspace as one chart, by manager or by department. Dropping a
  card shows the change first; it is saved only when the person says so.
-->
<template>
  <section class="cqa-floating staff-org" :aria-label="$t(mode === 'reports' ? 'uo_view_reports' : 'uo_view_departments')" data-testid="staff-org">
    <div class="cqa-tools">
      <v-text-field v-model="search" :placeholder="$t('uo_search')" :aria-label="$t('uo_search')" prepend-inner-icon="mdi-magnify" density="compact" hide-details clearable data-testid="staff-org-search" />
      <v-btn icon="mdi-refresh" variant="text" size="small" class="staff-org-refresh" :loading="loading" :aria-label="$t('as_refresh')" :title="$t('as_refresh')" @click="load" />
    </div>
    <div v-if="mode === 'reports' && names.length" class="staff-org-legend" role="group" :aria-label="$t('uo_view_departments')">
      <button v-for="name in names" :key="name" type="button" :aria-pressed="department === name" :style="{ '--tone': departmentTone(name, names) }" @click="department = department === name ? '' : name">
        <i />{{ name }}<b>{{ headcount(name) }}</b>
      </button>
    </div>

    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mx-5 mb-4" data-testid="staff-org-error">{{ error }}</v-alert>
    <v-skeleton-loader v-if="!staff && loading" type="image" class="ma-5" />
    <OrgCanvas v-else-if="staff" ref="canvas" class="staff-org-canvas" :forest="forest" :people="people" :picked="picked" :draft="change?.id" :lit="lit" :flows="flows"
      :tone="tone" :loose-title="$t(mode === 'reports' ? 'uo_loose_reports' : 'uo_loose_departments')" foldable :movable="!change && !saving" :carry="mode === 'reports'" :meaning="meaning"
      @pick="picked = $event" @drop="drop" />

    <footer v-if="staff" class="cqa-foot staff-org-foot" aria-live="polite">
      <template v-if="change && changed">
        <IdentityAvatar :name="changed.name" :src="changed.avatar" size="34" />
        <p class="staff-org-say" data-testid="staff-org-change">{{ consequence }}</p>
        <v-btn variant="text" :disabled="saving" data-testid="staff-org-undo" @click="change = null">{{ $t('cancel') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" data-testid="staff-org-save" @click="save">{{ $t('uo_save') }}</v-btn>
      </template>
      <template v-else-if="chosen">
        <IdentityAvatar :name="chosen.name" :src="chosen.avatar" size="34" />
        <p class="staff-org-say"><strong>{{ chosen.name }}</strong><span data-testid="staff-org-scope">{{ scope }}</span></p>
        <v-btn v-if="canGrant(chosen.user_id)" variant="text" prepend-icon="mdi-shield-edit" data-testid="staff-org-permissions" @click="emit('permissions', chosen.user_id)">{{ $t('permissions') }}</v-btn>
        <v-btn color="primary" variant="tonal" prepend-icon="mdi-sitemap-outline" data-testid="staff-org-settings" @click="emit('settings', chosen.user_id)">{{ $t('uo_settings') }}</v-btn>
      </template>
      <p v-else-if="found && !found.length" class="staff-org-say staff-org-hint" data-testid="staff-org-nobody">{{ $t('uo_nobody') }}</p>
      <p v-else class="staff-org-say staff-org-hint"><span class="staff-org-drag">{{ $t(mode === 'reports' ? 'uo_hint_reports' : 'uo_hint_departments') }}</span> {{ $t('uo_hint_pick') }}</p>
    </footer>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../../../api'
import type { TenantUser } from '../../../stores/users'
import { matchesFoldedSearch } from '../../chat-memory/labels'
import IdentityAvatar from '../../channels/IdentityAvatar.vue'
import { assignable, departmentForest, departmentNames, departmentTone, joinPeople, reportForest, teamOf, type OrgNode, type StaffSettings } from './chart'
import OrgCanvas from './OrgCanvas.vue'

const props = defineProps<{ tenantId: string; users: TenantUser[]; mode: 'reports' | 'departments'; canGrant: (userId: string) => boolean }>()
const emit = defineEmits<{ settings: [userId: string]; permissions: [userId: string]; saved: [] }>()
const { t } = useI18n()

const canvas = ref<InstanceType<typeof OrgCanvas> | null>(null)
const staff = ref<StaffSettings[] | null>(null)
const listed = ref<string[]>([])
const loading = ref(false), saving = ref(false), error = ref('')
const search = ref<string | null>(''), department = ref(''), picked = ref('')
type Change = { id: string } & Partial<Pick<StaffSettings, 'manager_user_id' | 'department'>>
const change = ref<Change | null>(null)

async function read(): Promise<{ staff: StaffSettings[]; departments: string[] }> {
  const { data } = await api.get(`/tenants/${props.tenantId}/managed-internal-work/staff`)
  return { staff: data?.staff || [], departments: data?.departments || [] }
}
let request = 0
async function load() {
  const mine = ++request
  loading.value = true; error.value = ''
  try {
    const next = await read()
    if (mine !== request) return
    staff.value = next.staff; listed.value = next.departments
  } catch { if (mine === request) error.value = t('uo_load_failed') }
  finally { if (mine === request) loading.value = false }
}
watch(() => props.tenantId, () => { staff.value = null; change.value = null; picked.value = ''; department.value = ''; void load() }, { immediate: true })
defineExpose({ load, saving })

const saved = computed(() => joinPeople(props.users, staff.value || []))
const people = computed(() => saved.value.map(person => (person.user_id === change.value?.id ? { ...person, ...change.value } : person)))
const byId = computed(() => new Map(people.value.map(person => [person.user_id, person])))
const names = computed(() => departmentNames(people.value, listed.value))
const forest = computed(() => (props.mode === 'reports' ? reportForest(people.value) : departmentForest(people.value, names.value, t('uo_company'))))
const headcount = (name: string) => people.value.filter(person => person.department === name).length
function tone(node: OrgNode) {
  if (node.kind === 'company') return 'rgb(var(--v-theme-primary))'
  return departmentTone(node.kind === 'department' ? node.label! : byId.value.get(node.id)?.department || '', names.value)
}
watch(() => props.mode, () => { change.value = null; department.value = ''; void nextTick(() => canvas.value?.fit()) })

// ---------- Looking at someone ----------
const chosen = computed(() => byId.value.get(picked.value))
const changed = computed(() => byId.value.get(change.value?.id || ''))
// Someone else may remove the person from the workspace meanwhile.
watch(changed, person => { if (!person) change.value = null })
const found = computed(() => {
  const words = (search.value || '').trim()
  return words ? people.value.filter(person => matchesFoldedSearch(words, [person.name, person.email, person.job_title, person.department])).map(person => person.user_id) : null
})
watch(found, ids => { if (ids?.length) void canvas.value?.show(ids) })
const lit = computed<ReadonlySet<string> | null>(() => {
  if (found.value) return new Set(found.value)
  if (department.value) return new Set(people.value.filter(person => person.department === department.value).map(person => person.user_id))
  if (!chosen.value) return null
  const { everyone, reports, extra } = assignable(chosen.value, people.value)
  return everyone ? null : new Set([chosen.value.user_id, ...reports, ...extra])
})
const flows = computed(() => {
  if (!chosen.value) return []
  const { everyone, reports, extra } = assignable(chosen.value, people.value)
  return (everyone ? reports : [...reports, ...extra]).map(to => ({ from: chosen.value!.user_id, to }))
})
const scope = computed(() => {
  if (!chosen.value) return ''
  const { everyone, reports, extra } = assignable(chosen.value, people.value)
  if (everyone) return t('uo_scope_everyone')
  if (!reports.length && !extra.length) return t('uo_scope_none')
  return t('uo_scope', { total: reports.length + extra.length, reports: reports.length, extra: extra.length })
})

// ---------- Moving someone ----------
/** The department a card stands for, when people may still be put in it. */
function departmentAt(on: string): string {
  const name = on.startsWith('department:') ? on.slice('department:'.length) : byId.value.get(on)?.department || ''
  return !listed.value.length || listed.value.includes(name) ? name : ''
}
function meaning(id: string, on: string): string {
  const person = byId.value.get(id)
  if (!person) return ''
  if (props.mode === 'departments') {
    if (!on) return person.department ? t('uo_drop_no_department', { name: person.name }) : ''
    const name = departmentAt(on)
    return name && name !== person.department ? t('uo_drop_department', { name: person.name, department: name }) : ''
  }
  if (!on) return byId.value.has(person.manager_user_id) ? t('uo_drop_no_manager', { name: person.name }) : ''
  const manager = byId.value.get(on)
  return manager && on !== person.manager_user_id && !teamOf(id, people.value).has(on) ? t('uo_drop_manager', { name: person.name, manager: manager.name }) : ''
}
function drop(id: string, on: string) {
  if (change.value || !meaning(id, on)) return
  picked.value = ''; error.value = ''
  change.value = props.mode === 'departments' ? { id, department: on ? departmentAt(on) : '' } : { id, manager_user_id: on }
}
const consequence = computed(() => {
  const before = saved.value.find(person => person.user_id === change.value?.id)
  if (!change.value || !before) return ''
  if (change.value.department !== undefined) {
    return t(change.value.department ? 'uo_change_department' : 'uo_change_no_department', { name: before.name, department: change.value.department })
  }
  const manager = byId.value.get(change.value.manager_user_id || '')
  return manager ? t('uo_change_manager', { name: before.name, manager: manager.name })
    : t('uo_change_no_manager', { name: before.name, manager: byId.value.get(before.manager_user_id)?.name || '' })
})
async function save() {
  const wanted = change.value
  if (!wanted || saving.value) return
  const tenant = props.tenantId
  saving.value = true; error.value = ''
  try {
    // Saving replaces all settings of a person, so start from what they are now.
    const now = (await read()).staff.find(row => row.user_id === wanted.id)
    if (!now) throw new Error('gone')
    const { id, ...values } = wanted
    const { user_id: _, ...settings } = now
    await api.put(`/tenants/${tenant}/managed-internal-work/staff/${id}`, { ...settings, ...values })
    if (tenant !== props.tenantId) return
    staff.value = (staff.value || []).map(row => (row.user_id === id ? { ...now, ...values } : row))
    change.value = null
    void load()
    emit('saved')
  } catch { if (tenant === props.tenantId) error.value = t('uo_save_failed') }
  finally { saving.value = false }
}
</script>

<style scoped>
.staff-org { overflow: clip; background: rgb(var(--v-theme-surface)); }
.staff-org-refresh { width: 40px; }
.staff-org-legend { display: flex; gap: 6px; padding: 0 20px 12px; overflow-x: auto; scrollbar-width: none; }
.staff-org-legend button {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  flex: none;
  height: 30px;
  padding: 0 11px;
  border: 1px solid var(--cqa-line);
  border-radius: 15px;
  background: transparent;
  color: inherit;
  font: 500 .8125rem/1 var(--cqa-font);
  cursor: pointer;
}
.staff-org-legend i { width: 8px; height: 8px; border-radius: 50%; background: color-mix(in srgb, var(--tone) 75%, rgb(var(--v-theme-on-surface))); }
.staff-org-legend b { color: var(--cqa-muted); font-weight: 600; font-variant-numeric: tabular-nums; }
.staff-org-legend button[aria-pressed='true'] { border-color: var(--tone); background: color-mix(in srgb, var(--tone) 13%, rgb(var(--v-theme-surface))); }
.staff-org-legend button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.staff-org-canvas { height: clamp(380px, calc(100dvh - 420px), 760px); border-top: 1px solid var(--cqa-line); }
.staff-org-foot { min-height: 60px; padding-block: 10px; }
.staff-org-say { flex: 1; min-width: 0; margin: 0; line-height: 1.45; color: rgb(var(--v-theme-on-surface)); }
.staff-org-say span { display: block; color: var(--cqa-muted); }
.staff-org-hint { color: var(--cqa-muted); }
.staff-org-hint span { display: inline; }
/* Dragging takes a mouse. */
@media (hover: none) { .staff-org-hint .staff-org-drag { display: none; } }
.staff-org-foot .v-btn { letter-spacing: normal; text-transform: none; }
@media (max-width: 599.98px) {
  .staff-org-foot { flex-wrap: wrap; padding: 10px 14px; }
  .staff-org-say { flex-basis: calc(100% - 50px); }
  .staff-org-foot .v-btn { flex: 1; }
  .staff-org-hint { flex-basis: 100%; }
}
</style>
