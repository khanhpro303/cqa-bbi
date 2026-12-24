<template>
  <v-dialog :model-value="modelValue" max-width="1040" persistent scrollable @update:model-value="emit('update:modelValue', $event)">
    <v-card class="cqa-dialog">
      <v-card-title>
        <IdentityAvatar :name="user?.name" :src="user?.avatar" size="40" />
        <span class="staff-title">{{ user?.name }}<small>{{ $t('uo_settings') }}</small></span>
      </v-card-title>
      <v-card-text class="staff-body">
        <v-form class="staff-form" :disabled="!loaded || saving" @submit.prevent>
          <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">{{ error }}</v-alert>
          <v-text-field v-model="form.job_title" label="Chức vụ" maxlength="100" hide-details="auto" />
          <v-select v-if="departments.length" v-model="form.department" :items="departments" label="Bộ phận" clearable data-testid="staff-department"
            hint="Thêm phòng ban ở file MEMORY.md trên Google Drive." hide-details="auto" persistent-hint
            :error-messages="unlisted ? `“${form.department}” không có trong danh sách phòng ban. Hãy chọn lại.` : ''" />
          <v-text-field v-else v-model="form.department" label="Bộ phận" maxlength="100" hide-details="auto" data-testid="staff-department-text" />
          <v-autocomplete ref="managerField" v-model="form.manager_user_id" :items="managerOptions" label="Quản lý trực tiếp" clearable item-title="title" item-value="value"
            :hint="$t('uo_manager_hint')" hide-details="auto" persistent-hint>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="item.name" :subtitle="item.email"><template #prepend><IdentityAvatar :name="item.name" :src="item.avatar" size="30" class="mr-3" /></template></v-list-item>
            </template>
          </v-autocomplete>
          <v-autocomplete ref="assigneeField" v-model="form.assignee_user_ids" :items="userOptions" label="Được giao việc cho" multiple chips closable-chips clear-on-select item-title="title" item-value="value"
            :hint="$t('uo_assignee_hint')" hide-details="auto" persistent-hint>
            <template #chip="{ props: chipProps, item }">
              <v-chip v-bind="chipProps" size="small"><template #prepend><IdentityAvatar :name="item.name" :src="item.avatar" size="18" class="mr-1" /></template>{{ item.name }}</v-chip>
            </template>
            <template #item="{ props: itemProps, item }">
              <v-list-item v-bind="itemProps" :title="item.name" :subtitle="item.email"><template #prepend><IdentityAvatar :name="item.name" :src="item.avatar" size="30" class="mr-3" /></template></v-list-item>
            </template>
          </v-autocomplete>
        </v-form>
        <section class="staff-chart" :aria-label="$t('uo_chart')">
          <OrgCanvas v-if="user && loaded" class="staff-canvas" :forest="forest" :people="people" :picked="user.user_id" :flows="flows" :tone="tone" :readonly="saving"
            @add="id => (id === 'add:manager' ? managerField : assigneeField)?.focus()" @remove="remove" />
          <v-progress-circular v-else-if="loading" indeterminate color="primary" class="ma-auto" />
          <p v-if="loaded" class="staff-legend">
            <template v-if="scope.everyone">{{ $t('uo_scope_everyone') }}</template>
            <template v-else><span class="is-report">{{ $t('uo_line_report') }}</span><span class="is-extra">{{ $t('uo_line_extra') }}</span></template>
          </p>
        </section>
      </v-card-text>
      <v-card-actions><v-spacer /><v-btn :disabled="saving" @click="emit('update:modelValue', false)">{{ $t('cancel') }}</v-btn><v-btn color="primary" variant="flat" :loading="saving" :disabled="!loaded" data-testid="staff-task-settings-save" @click="save">{{ $t('uo_save') }}</v-btn></v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import { useI18n } from 'vue-i18n'
import api from '../../api'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import OrgCanvas from './org/OrgCanvas.vue'
import { assignable, departmentNames, departmentTone, joinPeople, personForest, teamOf, type OrgNode, type StaffSettings } from './org/chart'

interface StaffUser { user_id: string; name: string; email?: string; role?: string; avatar?: string }
interface StaffForm { job_title: string; department: string | null; manager_user_id: string | null; assignee_user_ids: string[] }
const props = defineProps<{ modelValue: boolean; tenantId: string; user: StaffUser | null; users: StaffUser[] }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; saved: [] }>()
const { t } = useI18n()
// Saving replaces everything, so only what was really loaded can be saved.
const loaded = ref(false)
const loading = ref(false), saving = ref(false), error = ref('')
const managerField = ref<{ focus(): void } | null>(null), assigneeField = ref<{ focus(): void } | null>(null)
const emptyForm = (): StaffForm => ({ job_title: '', department: null, manager_user_id: null, assignee_user_ids: [] })
const form = ref<StaffForm>(emptyForm())
// Departments listed in the connected Drive folder. Without a list the name is typed.
const departments = ref<string[]>([])
// A stored name is only pointed out, never replaced: it decides what the person may read.
const unlisted = computed(() => !!form.value.department && !departments.value.includes(form.value.department))

// ---------- The chart: everyone's settings, with this form on top ----------
const everyone = ref<StaffSettings[]>([])
const people = computed(() => {
  const id = props.user?.user_id || ''
  const mine: StaffSettings = { user_id: id, job_title: form.value.job_title, department: form.value.department || '', manager_user_id: form.value.manager_user_id || '', assignee_user_ids: form.value.assignee_user_ids }
  return joinPeople(props.users, [...everyone.value.filter(row => row.user_id !== id), mine])
})
const scope = computed(() => {
  const me = people.value.find(person => person.user_id === props.user?.user_id)
  return me ? assignable(me, people.value) : { everyone: false, reports: [], extra: [] }
})
const forest = computed(() => personForest(props.user?.user_id || '', people.value, { manager: t('uo_add_manager'), assignee: t('uo_add_assignee') }))
const flows = computed(() => [...scope.value.reports, ...scope.value.extra].map(to => ({ from: props.user!.user_id, to })))
const names = computed(() => departmentNames(people.value, departments.value))
const tone = (node: OrgNode) => departmentTone(people.value.find(person => person.user_id === node.id)?.department || '', names.value)
function remove(id: string) { form.value.assignee_user_ids = form.value.assignee_user_ids.filter(other => other !== id) }

const userOptions = computed(() => props.users.filter(item => item.user_id !== props.user?.user_id)
  .map(item => ({ title: `${item.name}${item.email ? ` · ${item.email}` : ''}`, value: item.user_id, name: item.name || item.email || '', email: item.email || '', avatar: item.avatar || '' })))
// Nobody below this person can be their manager: the server refuses a circle.
const managerOptions = computed(() => {
  const team = teamOf(props.user?.user_id || '', people.value)
  return userOptions.value.filter(item => !team.has(item.value))
})

let request = 0
async function load() {
  const mine = ++request
  if (!props.modelValue || !props.user) return
  loaded.value = false; loading.value = true; error.value = ''; form.value = emptyForm(); departments.value = []; everyone.value = []
  const url = `/tenants/${props.tenantId}/managed-internal-work/staff`
  try {
    const own = api.get(`${url}/${props.user.user_id}`)
    // Without the others the settings still work; the chart shows less.
    const others = Promise.resolve(api.get(url)).then(({ data }) => data?.staff as StaffSettings[] | undefined).catch(() => undefined)
    const [{ data }, staff] = await Promise.all([own, others])
    if (mine !== request) return
    everyone.value = Array.isArray(staff) ? staff : []
    departments.value = Array.isArray(data?.departments) ? data.departments : []
    const members = everyone.value.length ? new Set(everyone.value.map(row => row.user_id)) : null
    // Whoever has left the workspace would make the server refuse the whole form.
    const still = (id: string) => !members || members.has(id)
    form.value = {
      job_title: data?.job_title || '', department: data?.department || null,
      manager_user_id: data?.manager_user_id && still(data.manager_user_id) ? data.manager_user_id : null,
      assignee_user_ids: Array.isArray(data?.assignee_user_ids) ? data.assignee_user_ids.filter(still) : [],
    }
    loaded.value = true
  } catch (caught) { if (mine === request) error.value = message(caught, 'Không tải được cấu hình giao việc.') }
  finally { if (mine === request) loading.value = false }
}
async function save() {
  if (!props.user || !loaded.value || saving.value) return
  saving.value = true; error.value = ''
  try {
    await api.put(`/tenants/${props.tenantId}/managed-internal-work/staff/${props.user.user_id}`, form.value)
    emit('saved'); emit('update:modelValue', false)
  } catch (caught) { error.value = message(caught, 'Không lưu được cấu hình giao việc.') }
  finally { saving.value = false }
}
function message(caught: unknown, fallback: string) { if (!isAxiosError(caught)) return fallback; if (caught.response?.status === 403) return 'Bạn không có quyền sửa cấu hình này.'; return caught.response?.data?.message || caught.response?.data?.error || fallback }
watch(() => [props.modelValue, props.user?.user_id], () => void load(), { immediate: true })
</script>

<style scoped>
.staff-title { display: grid; line-height: 1.35; }
.staff-title small { color: var(--cqa-muted); font-size: .8125rem; font-weight: 400; }
.staff-body { display: grid; grid-template-columns: 340px minmax(0, 1fr); padding: 0 !important; }
.staff-form { display: grid; align-content: start; gap: 18px; padding: 20px; border-inline-end: 1px solid var(--cqa-line); }
.staff-chart { position: sticky; top: 0; display: flex; flex-direction: column; min-width: 0; height: min(560px, calc(100dvh - 220px)); }
.staff-canvas { flex: 1; }
.staff-legend { display: flex; flex-wrap: wrap; gap: 4px 18px; margin: 0; padding: 10px 20px; border-top: 1px solid var(--cqa-line); color: var(--cqa-muted); font-size: .8125rem; }
.staff-legend span::before { content: ''; display: inline-block; width: 22px; margin-inline-end: 8px; border-top: 2px solid rgba(var(--v-theme-on-surface), .4); vertical-align: middle; }
.staff-legend .is-extra::before { border-top-style: dashed; }
@media (max-width: 839.98px) {
  .staff-body { grid-template-columns: minmax(0, 1fr); }
  .staff-form { border-inline-end: 0; }
  .staff-chart { position: static; height: 380px; border-top: 1px solid var(--cqa-line); }
}
</style>
