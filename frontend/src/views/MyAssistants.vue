<template>
  <div>
    <ModuleHero scene="my-assistants" :title="$t('nav_my_assistants')" :description="$t('ma_intro')" />

    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ $t('ma_load_failed') }}
      <template #append><v-btn size="small" variant="text" @click="load">{{ $t('as_refresh') }}</v-btn></template>
    </v-alert>
    <v-alert v-if="options && !options.enabled" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="assistants-off">{{ $t('ma_off') }}</v-alert>

    <div v-if="loading && !options" class="pa-8 text-center"><v-progress-circular indeterminate color="primary" /></div>

    <!-- Also without assistants: work given before stays, and may still wait for the person -->
    <AgentTasksPanel v-if="options" ref="panel" :key="tenantId" mine :tenant-id="tenantId" :can-edit="canEdit" :paused="!options.enabled" :agent-id="chosen?.id" @notify="notify" @open-agent="openAssistant"
      @live="() => { loadAssistants().catch(() => {}); loadSchedules().catch(() => {}) }">
      <template v-if="assistants.length" #agents>
        <AssistantRail v-model="chosenId" :assistants="assistants" :work="work" :limits="options.limits" :can-edit="canEdit" @create="edit(null)" />
        <AssistantSchedules v-if="options.limits.schedules || schedules.length" :schedules="schedules" :assistants="assistants" :assistant-id="chosen?.id" :max="options.limits.schedules"
          :time-zone="timeZone" :can-edit="canEdit" :busy="switching" @edit="editSchedule" @switch="switchSchedule" />
      </template>
      <template v-if="chosen" #agent>
        <AssistantCard :assistant="chosen" :work="currentWork(work, chosen.id)" :mates="mateNames(chosen)" :budget-usd="options.limits.budget_usd" :can-edit="canEdit"
          @open="id => panel?.select(id)" @edit="edit(chosen)" @remove="removing = chosen" />
      </template>
      <template v-else-if="!assistants.length" #agent>
        <div class="ma-first" data-testid="assistants-empty">
          <AgentTile :size="56" />
          <h2>{{ $t('ma_empty_title') }}</h2>
          <p>{{ $t('ma_empty_text', { n: options.limits.agents }) }}</p>
          <v-btn v-if="canEdit" color="primary" variant="flat" size="large" prepend-icon="mdi-plus" class="text-none" data-testid="assistant-create-first" @click="edit(null)">{{ $t('ma_create_first') }}</v-btn>
        </div>
      </template>
    </AgentTasksPanel>

    <ConfirmZaloDialog :tenant-id="tenantId" :chat-id="zaloChat" @close="router.replace({ query: { ...route.query, zalo: undefined } })" />
    <AssistantDialog v-if="options" v-model="dialog" :tenant-id="tenantId" :assistant="editing" :all="assistants" :options="options" @saved="saved" />
    <ScheduleDialog v-if="options" v-model="scheduleDialog" :tenant-id="tenantId" :schedule="editingSchedule" :assistant-id="chosen?.id" :assistants="assistants" :limits="options.limits"
      :time-zone="timeZone" :can-edit="canEdit" @saved="scheduleChanged('ma_schedule_saved')" @deleted="scheduleChanged('ma_schedule_deleted')" @stale="refreshSchedules" @open="id => panel?.select(id)" />
    <v-dialog :model-value="!!removing" max-width="440" @update:model-value="!$event && (removing = null)">
      <v-card class="cqa-dialog">
        <v-card-title>{{ $t('ma_delete_title') }}</v-card-title>
        <v-card-text>{{ $t('ma_delete_body', { name: removing?.name || '' }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="removing = null">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="assistant-delete-confirm" @click="remove">{{ $t('ma_delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <v-snackbar v-model="snack.open" :color="snack.color" timeout="4000">{{ snack.text }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import AgentTile from '../components/agent-tasks/AgentTile.vue'
import AssistantCard from '../components/my-assistants/AssistantCard.vue'
import AssistantDialog from '../components/my-assistants/AssistantDialog.vue'
import AssistantRail from '../components/my-assistants/AssistantRail.vue'
import AssistantSchedules from '../components/my-assistants/AssistantSchedules.vue'
import ConfirmZaloDialog from '../components/my-assistants/ConfirmZaloDialog.vue'
import ScheduleDialog from '../components/my-assistants/ScheduleDialog.vue'
import { currentWork, type Assistant, type AssistantOptions, type AssistantSchedule, type AssistantWork } from '../components/my-assistants/types'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const { t } = useI18n()
const tenantId = computed(() => String(route.params.tenantId))
const canEdit = computed(() => auth.canEdit('personal_assistants'))
const zaloChat = computed(() => String(route.query.zalo || ''))

const assistants = ref<Assistant[]>([])
const work = ref<AssistantWork[]>([])
const schedules = ref<AssistantSchedule[]>([])
const timeZone = ref('')
const scheduleDialog = ref(false)
const editingSchedule = ref<AssistantSchedule | null>(null)
const switching = ref('')
const options = ref<AssistantOptions | null>(null)
const loading = ref(false)
const loadError = ref(false)
const dialog = ref(false)
const editing = ref<Assistant | null>(null)
const removing = ref<Assistant | null>(null)
const deleting = ref(false)
const panel = ref<InstanceType<typeof AgentTasksPanel> | null>(null)
const snack = reactive({ open: false, text: '', color: 'success' })
// The assistant whose work is shown; none shows everyone's.
const chosenId = ref('')
const chosen = computed(() => assistants.value.find(a => a.id === chosenId.value))

function base() { return `/tenants/${tenantId.value}/my-assistants` }
function notify(text: string, color = 'success') { Object.assign(snack, { open: true, text, color }) }
function mateNames(a: Assistant): string {
  return a.delegates.map(id => assistants.value.find(x => x.id === id)?.name).filter(Boolean).join(', ')
}

async function loadAssistants() {
  const tenant = tenantId.value
  const { data } = await api.get<{ assistants: Assistant[], work: AssistantWork[] }>(base())
  if (tenant !== tenantId.value) return
  assistants.value = data.assistants || []
  work.value = data.work || []
}

async function loadSchedules() {
  const tenant = tenantId.value
  const { data } = await api.get<{ schedules: AssistantSchedule[], time_zone: string }>(`${base()}/schedules`)
  if (tenant !== tenantId.value) return
  schedules.value = data.schedules || []
  timeZone.value = data.time_zone || ''
}

async function load() {
  loading.value = true
  loadError.value = false
  try {
    const tenant = tenantId.value
    const [{ data }] = await Promise.all([api.get<AssistantOptions>(`${base()}/options`), loadAssistants(), loadSchedules().catch(() => { loadError.value = true })])
    if (tenant === tenantId.value) options.value = data
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

function edit(a: Assistant | null) {
  editing.value = a
  dialog.value = true
}
function openAssistant(id: string) {
  const found = assistants.value.find(a => a.id === id)
  if (found && canEdit.value) edit(found)
}

async function reload() {
  try {
    await Promise.all([loadAssistants(), loadSchedules(), panel.value?.loadAgents()])
  } catch {
    loadError.value = true
  }
}

async function saved(a: Assistant) {
  notify(t(editing.value ? 'ma_saved' : 'ma_created', { name: a.name }))
  await reload()
}

async function remove() {
  if (!removing.value) return
  deleting.value = true
  try {
    await api.delete(`${base()}/${encodeURIComponent(removing.value.id)}`)
    notify(t('ma_deleted', { name: removing.value.name }))
    removing.value = null
    void reload()
  } catch {
    notify(t('ma_delete_failed'), 'error')
  } finally {
    deleting.value = false
  }
}

function editSchedule(s: AssistantSchedule | null) {
  editingSchedule.value = s
  scheduleDialog.value = true
}
function scheduleChanged(text: string) {
  notify(t(text))
  refreshSchedules()
}
function refreshSchedules() { loadSchedules().catch(() => { loadError.value = true }) }
async function switchSchedule(s: AssistantSchedule, on: boolean) {
  switching.value = s.id
  try {
    await api.put(`${base()}/schedules/${encodeURIComponent(s.id)}`, { ...s, on })
  } catch (err) {
    notify((err as { response?: { data?: { message?: string } } })?.response?.data?.message || t('ma_schedule_failed'), 'error')
  } finally {
    await loadSchedules().catch(() => { loadError.value = true })
    switching.value = ''
  }
}

watch(tenantId, () => {
  options.value = null
  assistants.value = []
  schedules.value = []
  void load()
})
onMounted(load)

defineExpose({ assistants, work, schedules, options, edit, removing, remove, dialog, scheduleDialog })
</script>

<style scoped>
.ma-first { display: grid; justify-items: center; gap: 10px; padding: 40px 16px 24px; text-align: center; }
.ma-first h2 { margin: 8px 0 0; font-size: 1.5rem; font-weight: 600; letter-spacing: -.012em; }
.ma-first p { max-width: 520px; margin: 0 0 10px; font-size: .9rem; line-height: 1.6; color: var(--cqa-muted); }
</style>
