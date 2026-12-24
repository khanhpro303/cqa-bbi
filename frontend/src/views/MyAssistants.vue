<template>
  <div>
    <div class="ma-head mb-4">
      <div class="min-w-0">
        <h1 class="text-h5 font-weight-bold">{{ $t('nav_my_assistants') }}</h1>
        <p class="text-body-2 text-medium-emphasis mt-1">{{ $t('ma_intro') }}</p>
      </div>
      <v-btn v-if="canEdit && options && assistants.length" color="primary" variant="flat" prepend-icon="mdi-plus" class="text-none" :disabled="full" data-testid="assistant-create" @click="edit(null)">
        {{ $t('ma_create') }}
      </v-btn>
    </div>

    <v-alert v-if="loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ $t('ma_load_failed') }}
      <template #append><v-btn size="small" variant="text" @click="load">{{ $t('as_refresh') }}</v-btn></template>
    </v-alert>
    <v-alert v-if="options && !options.enabled" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="assistants-off">{{ $t('ma_off') }}</v-alert>

    <div v-if="loading && !options" class="pa-8 text-center"><v-progress-circular indeterminate color="primary" /></div>

    <v-card v-else-if="options && !assistants.length" class="pa-8 text-center mb-5" data-testid="assistants-empty">
      <v-icon size="44" color="primary" class="mb-3">mdi-robot-happy-outline</v-icon>
      <div class="text-subtitle-1 font-weight-bold">{{ $t('ma_empty_title') }}</div>
      <div class="text-body-2 text-medium-emphasis ma-empty-text mx-auto mt-1">{{ $t('ma_empty_text', { n: options.limits.agents }) }}</div>
      <v-btn v-if="canEdit" color="primary" variant="flat" class="mt-4 text-none" data-testid="assistant-create-first" @click="edit(null)">{{ $t('ma_create_first') }}</v-btn>
    </v-card>

    <template v-else-if="options">
      <div class="ma-cards mb-2">
        <v-card v-for="a in assistants" :key="a.id" class="ma-card" :data-testid="`assistant-${a.id}`">
          <div class="d-flex align-start ga-3">
            <v-avatar size="38" rounded="lg" variant="tonal" :color="a.is_active ? 'primary' : 'grey'"><v-icon size="20">mdi-robot-outline</v-icon></v-avatar>
            <div class="flex-grow-1 min-w-0">
              <div class="font-weight-bold text-truncate">{{ a.name }}</div>
              <div class="ma-model text-caption text-medium-emphasis">
                <AIModelIcon :model="a.model" :provider="a.provider" :size="14" />
                <span class="text-truncate">{{ modelDisplayName(a.provider, a.model) }}</span>
              </div>
            </div>
            <v-menu v-if="canEdit">
              <template #activator="{ props: menu }">
                <v-btn v-bind="menu" icon="mdi-dots-vertical" variant="text" size="small" :aria-label="$t('ma_actions', { name: a.name })" :data-testid="`assistant-menu-${a.id}`" />
              </template>
              <v-list density="compact">
                <v-list-item prepend-icon="mdi-pencil-outline" :title="$t('ma_edit')" :data-testid="`assistant-edit-${a.id}`" @click="edit(a)" />
                <v-list-item prepend-icon="mdi-delete-outline" base-color="error" :title="$t('ma_delete')" :data-testid="`assistant-delete-${a.id}`" @click="removing = a" />
              </v-list>
            </v-menu>
          </div>
          <div class="ma-text text-body-2 mt-2">{{ a.description || a.system_prompt }}</div>
          <div class="text-caption text-medium-emphasis mt-2">
            {{ $t('ma_card_facts', { tools: a.tools.length, usd: a.budget_usd || options.limits.budget_usd }) }}
          </div>
          <div v-if="mateNames(a)" class="text-caption text-medium-emphasis d-flex align-center ga-1">
            <v-icon size="14">mdi-source-branch</v-icon><span class="text-truncate">{{ $t('ma_card_team', { names: mateNames(a) }) }}</span>
          </div>
          <v-spacer />
          <div class="ma-foot mt-3">
            <button v-if="workOf(a)" type="button" class="ma-work" :data-testid="`assistant-work-${a.id}`" @click="showTask(workOf(a)!.root_id)">
              <v-icon size="16" :color="STATUS_COLOR[workOf(a)!.status]">{{ STATUS_ICON[workOf(a)!.status] }}</v-icon>
              <span class="text-truncate">{{ $t(`at_status_${workOf(a)!.status}`) }}: {{ workOf(a)!.title }}</span>
            </button>
            <span v-else class="text-caption text-medium-emphasis">{{ $t(a.is_active ? 'ma_idle' : 'ma_paused') }}</span>
            <v-btn v-if="canEdit" size="small" variant="tonal" color="primary" class="text-none" :disabled="!a.is_active || !options.enabled" :data-testid="`assistant-give-${a.id}`" @click="panel?.give(a.id)">
              {{ $t('at_create') }}
            </v-btn>
          </div>
        </v-card>
      </div>
      <div class="text-caption text-medium-emphasis mb-5" data-testid="assistants-limits">
        {{ $t('ma_limits', { have: assistants.length, max: options.limits.agents, open: options.limits.open_tasks }) }}
      </div>
    </template>

    <!-- Also without assistants: work given before stays, and may still wait for the person -->
    <template v-if="options">
      <h2 ref="tasksTitle" class="text-subtitle-1 font-weight-bold mb-2">{{ $t('ma_tasks_title') }}</h2>
      <AgentTasksPanel ref="panel" :key="tenantId" mine :tenant-id="tenantId" :can-edit="canEdit" @notify="notify" @open-agent="openAssistant"
        @live="loadAssistants().catch(() => {})" />
    </template>

    <ConfirmZaloDialog :tenant-id="tenantId" :chat-id="zaloChat" @close="router.replace({ query: { ...route.query, zalo: undefined } })" />
    <AssistantDialog v-if="options" v-model="dialog" :tenant-id="tenantId" :assistant="editing" :all="assistants" :options="options" @saved="saved" />
    <v-dialog :model-value="!!removing" max-width="440" @update:model-value="!$event && (removing = null)">
      <v-card>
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
import { modelDisplayName } from '../composables/aiModelCatalog'
import AIModelIcon from '../components/AIModelIcon.vue'
import AgentTasksPanel from '../components/agent-tasks/AgentTasksPanel.vue'
import AssistantDialog from '../components/my-assistants/AssistantDialog.vue'
import ConfirmZaloDialog from '../components/my-assistants/ConfirmZaloDialog.vue'
import { STATUS_COLOR, STATUS_ICON } from '../components/agent-tasks/types'
import { currentWork, type Assistant, type AssistantOptions, type AssistantWork } from '../components/my-assistants/types'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const { t } = useI18n()
const tenantId = computed(() => String(route.params.tenantId))
const canEdit = computed(() => auth.canEdit('personal_assistants'))
const zaloChat = computed(() => String(route.query.zalo || ''))

const assistants = ref<Assistant[]>([])
const work = ref<AssistantWork[]>([])
const options = ref<AssistantOptions | null>(null)
const loading = ref(false)
const loadError = ref(false)
const dialog = ref(false)
const editing = ref<Assistant | null>(null)
const removing = ref<Assistant | null>(null)
const deleting = ref(false)
const panel = ref<InstanceType<typeof AgentTasksPanel> | null>(null)
const tasksTitle = ref<HTMLElement | null>(null)
const snack = reactive({ open: false, text: '', color: 'success' })
const full = computed(() => !!options.value && assistants.value.length >= options.value.limits.agents)

function base() { return `/tenants/${tenantId.value}/my-assistants` }
function notify(text: string, color = 'success') { Object.assign(snack, { open: true, text, color }) }
function workOf(a: Assistant) { return currentWork(work.value, a.id) }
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

async function load() {
  loading.value = true
  loadError.value = false
  try {
    const tenant = tenantId.value
    const [{ data }] = await Promise.all([api.get<AssistantOptions>(`${base()}/options`), loadAssistants()])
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

function showTask(id: string) {
  panel.value?.select(id)
  // Below the cards, out of sight on a phone.
  tasksTitle.value?.scrollIntoView({ behavior: 'smooth' })
}

async function reload() {
  try {
    await Promise.all([loadAssistants(), panel.value?.loadAgents()])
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

watch(tenantId, () => {
  options.value = null
  assistants.value = []
  void load()
})
onMounted(load)

defineExpose({ assistants, work, options, edit, removing, remove, dialog })
</script>

<style scoped>
.ma-head { display: flex; flex-wrap: wrap; align-items: flex-start; justify-content: space-between; gap: 12px; }
.ma-head > .min-w-0 { flex: 1 1 320px; }
.ma-empty-text { max-width: 520px; }
.ma-cards { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(100%, 280px), 1fr)); gap: 12px; }
.ma-card { display: flex; flex-direction: column; padding: 14px 16px; }
.ma-model { display: flex; align-items: center; gap: 5px; min-width: 0; }
.ma-text { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; }
.ma-foot { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.ma-work { display: flex; align-items: center; gap: 6px; min-width: 0; padding: 0; border: 0; background: none; text-align: left; font-size: .8rem; color: rgb(var(--v-theme-primary)); cursor: pointer; }
.ma-work:hover span { text-decoration: underline; }
.min-w-0 { min-width: 0; }
</style>
