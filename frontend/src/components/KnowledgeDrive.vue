<template>
  <div>
    <v-alert v-if="loadFailed" type="error" variant="tonal" density="compact" class="mb-4">
      {{ $t('kd_load_failed') }}
      <v-btn variant="text" size="small" @click="load">{{ $t('kb_retry') }}</v-btn>
    </v-alert>
    <v-progress-linear v-if="!data && !loadFailed" indeterminate color="primary" class="mb-4" />

    <template v-if="data">
      <v-alert type="info" variant="tonal" density="compact" class="mb-4" data-testid="kd-not-live">{{ $t('kd_not_live') }}</v-alert>

      <v-card v-if="!source?.enabled" variant="outlined" class="drive-card mb-5" data-testid="kd-setup">
        <v-card-title class="text-subtitle-1 font-weight-bold">{{ $t('kd_connect_title') }}</v-card-title>
        <v-card-text>
          <p class="mb-3">{{ $t('kd_connect_intro') }}</p>
          <ol class="setup-steps mb-4">
            <li>{{ $t('kd_step_key') }}</li>
            <li>{{ $t('kd_step_share') }}</li>
            <li>{{ $t('kd_step_paste') }}</li>
          </ol>
          <v-btn color="primary" variant="flat" prepend-icon="mdi-google-drive" data-testid="kd-open-connect" @click="openConnect">{{ $t('kd_connect') }}</v-btn>
        </v-card-text>
      </v-card>

      <v-card v-else variant="outlined" class="drive-card mb-5" data-testid="kd-status">
        <v-card-text>
          <div class="d-flex flex-wrap align-start ga-3">
            <div class="drive-heading">
              <div class="d-flex flex-wrap align-center ga-2">
                <v-icon icon="mdi-google-drive" color="primary" />
                <span class="text-subtitle-1 font-weight-bold">{{ source.folder_name }}</span>
                <v-chip v-if="data.running || source.sync_requested_at" size="small" color="info" variant="tonal" data-testid="kd-running">
                  {{ $t(data.running ? 'kd_running' : 'kd_requested') }}
                </v-chip>
              </div>
              <div class="text-caption text-medium-emphasis mt-1">{{ $t('kd_account', { email: source.client_email }) }}</div>
              <div class="text-caption text-medium-emphasis">
                {{ $t('kd_checked', { time: when(source.checked_at) }) }} · {{ $t('kd_loaded', { time: when(data.loaded_at) }) }}
              </div>
            </div>
            <v-spacer />
            <div class="d-flex flex-wrap ga-2">
              <v-btn color="primary" variant="flat" prepend-icon="mdi-sync" :loading="busy" :disabled="!!source.sync_requested_at" data-testid="kd-sync" @click="syncNow">{{ $t('kd_sync') }}</v-btn>
              <v-btn variant="outlined" prepend-icon="mdi-cog-outline" data-testid="kd-settings" @click="openConnect">{{ $t('kd_settings') }}</v-btn>
              <v-btn variant="text" color="error" @click="disconnectDialog = true">{{ $t('kd_disconnect') }}</v-btn>
            </div>
          </div>
          <v-alert v-if="source.error" type="warning" variant="tonal" density="compact" class="mt-3" data-testid="kd-error">
            {{ $t('kd_paused', { reason: errorText(source.error) }) }}
          </v-alert>
          <div class="text-body-2 text-medium-emphasis mt-3">
            {{ source.load_from_hour === source.load_to_hour ? $t('kd_schedule_all_day') : $t('kd_schedule', { from: source.load_from_hour, to: source.load_to_hour }) }}
          </div>
        </v-card-text>
      </v-card>

      <section class="mb-6">
        <div class="d-flex flex-wrap align-center ga-2 mb-1">
          <h2 class="text-subtitle-1 font-weight-bold">{{ $t('kd_rights') }}</h2>
          <v-spacer />
          <v-btn v-if="canEdit" variant="outlined" size="small" prepend-icon="mdi-plus" data-testid="kd-add-right" @click="openRight()">{{ $t('kd_right_add') }}</v-btn>
        </div>
        <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('kd_rights_hint', { prefix: data.tag_prefix }) }}</p>
        <v-alert v-if="data.unknown_tags.length" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="kd-unknown">
          <div class="mb-2">{{ $t('kd_unknown_tags') }}</div>
          <div class="d-flex flex-wrap ga-2">
            <v-btn
              v-for="item in data.unknown_tags" :key="item.tag" size="small" variant="outlined" :disabled="!canEdit"
              data-testid="kd-unknown-tag" @click="openRight({ tag: item.tag, audience: 'department', departments: suggest(item.tag), files: item.files })"
            >
              {{ data.tag_prefix }}{{ item.tag }} · {{ $t('kd_files_count', { count: item.files }) }}
            </v-btn>
          </div>
        </v-alert>
        <v-card variant="outlined" class="drive-card">
          <v-table density="comfortable">
            <thead>
              <tr>
                <th>{{ $t('kd_tag') }}</th>
                <th>{{ $t('kd_audience') }}</th>
                <th>{{ $t('kd_files') }}</th>
                <th class="text-right" />
              </tr>
            </thead>
            <tbody>
              <tr v-for="right in data.rights" :key="right.tag" data-testid="kd-right">
                <td><code>{{ data.tag_prefix }}{{ right.tag }}</code></td>
                <td class="py-2">
                  <div class="audience-cell">
                    <v-chip size="small" variant="tonal" :color="audienceColor[right.audience]">{{ $t(`kd_aud_${right.audience}`) }}</v-chip>
                    <span v-if="right.audience === 'department'" class="ml-2">{{ right.departments.map(label).join(', ') }}</span>
                    <div v-if="nobody(right).length" class="text-caption text-warning">{{ $t('kd_department_nobody', { names: nobody(right).map(label).join(', ') }) }}</div>
                  </div>
                </td>
                <td>{{ right.files }}</td>
                <td class="text-right text-no-wrap">
                  <template v-if="canEdit">
                    <v-btn icon="mdi-pencil-outline" size="small" variant="text" :title="$t('kd_right_edit')" :aria-label="`${$t('kd_right_edit')} ${right.tag}`" @click="openRight(right)" />
                    <v-btn icon="mdi-delete-outline" size="small" variant="text" :title="$t('kd_right_delete')" :aria-label="`${$t('kd_right_delete')} ${right.tag}`" @click="deleteTarget = right.tag" />
                  </template>
                </td>
              </tr>
              <tr v-if="!data.rights.length">
                <td colspan="4" class="text-center text-medium-emphasis py-5">{{ $t('kd_rights_empty') }}</td>
              </tr>
            </tbody>
          </v-table>
        </v-card>
      </section>

      <section v-if="source && (source.enabled || source.google_guard)" class="mb-6" data-testid="kd-guard">
        <h2 class="text-subtitle-1 font-weight-bold mb-1">{{ $t('kd_guard') }}</h2>
        <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('kd_guard_hint') }}</p>
        <v-card variant="outlined" class="drive-card">
          <v-card-text>
            <v-switch
              :model-value="source.google_guard" :label="$t('kd_guard_switch')" color="primary" density="compact" hide-details
              :loading="busy" :disabled="!canEdit || busy" data-testid="kd-guard-switch" @update:model-value="saveGuard(!!$event)"
            />
            <p v-if="!source.google_guard" class="text-body-2 text-medium-emphasis mt-2 mb-0">{{ $t('kd_guard_needs', { email: source.client_email }) }}</p>
            <template v-else>
              <p v-if="source.enabled && !data.sharing" class="text-body-2 text-info mt-2 mb-0" data-testid="kd-guard-reading">{{ $t('kd_guard_reading') }}</p>
              <ul v-if="guardNotes.length" class="guard-notes text-body-2 mt-2" data-testid="kd-guard-notes">
                <li v-for="note in guardNotes" :key="note">{{ note }}</li>
              </ul>
            </template>
            <v-alert v-if="guardError" type="error" variant="tonal" density="compact" class="mt-3" data-testid="kd-guard-error">{{ errorText(guardError) }}</v-alert>
          </v-card-text>
        </v-card>
      </section>

      <section v-if="source?.enabled" class="mb-6" data-testid="kd-try">
        <h2 class="text-subtitle-1 font-weight-bold mb-1">{{ $t('kd_try') }}</h2>
        <p class="text-body-2 text-medium-emphasis mb-3">{{ $t('kd_try_hint') }}</p>
        <form class="d-flex flex-wrap align-center ga-2 mb-3" @submit.prevent="trySearch">
          <v-text-field v-model="question" :label="$t('kd_try_question')" density="compact" hide-details maxlength="500" class="drive-search" data-testid="kd-try-question" />
          <v-autocomplete v-model="asker" :items="askerOptions" :label="$t('kd_try_as')" density="compact" hide-details class="drive-filter" data-testid="kd-try-as" />
          <v-btn type="submit" color="primary" variant="flat" prepend-icon="mdi-magnify" :loading="trying" :disabled="!question.trim() || !asker || trying" data-testid="kd-try-run">{{ $t('kd_try_run') }}</v-btn>
        </form>
        <p v-if="noteOf(asker)" class="text-caption text-medium-emphasis mb-3">{{ noteOf(asker) }}</p>
        <v-alert v-if="tryFailed" type="error" variant="tonal" density="compact" role="alert">{{ $t('kd_try_failed') }}</v-alert>
        <div v-else-if="answer" data-testid="kd-try-result">
          <p role="status" class="text-body-2 mb-2">{{ $t(answer.passages.length ? 'kd_try_count' : 'kd_try_none', { count: answer.passages.length, question: answer.question, asker: answer.asker }) }}</p>
          <v-alert v-if="answer.problem" type="warning" variant="tonal" density="compact" class="mb-2" data-testid="kd-try-problem">{{ $t(`kd_try_${answer.problem}`) }}</v-alert>
          <v-card v-for="(passage, index) in answer.passages" :key="index" variant="outlined" class="drive-card mb-2" data-testid="kd-try-passage">
            <v-card-text class="py-3">
              <div class="d-flex align-start ga-3">
                <div class="drive-heading flex-grow-1">
                  <a :href="passage.url" target="_blank" rel="noopener noreferrer" class="file-link">{{ passage.name }}</a>
                  <div class="text-caption text-medium-emphasis">{{ passage.heading || folderOf(passage) }}</div>
                </div>
                <span class="text-caption text-medium-emphasis text-no-wrap">{{ passage.by_words ? $t('kd_try_by_words') : `${$t('kb_score')} ${passage.score.toFixed(3)}` }}</span>
              </div>
              <p class="passage-text text-body-2 mt-2 mb-0">{{ passage.content }}</p>
            </v-card-text>
          </v-card>
          <div v-if="answer.closed.length" class="text-body-2 text-medium-emphasis" data-testid="kd-try-closed">
            {{ $t('kd_try_closed') }}
            <ul class="guard-notes mt-1">
              <li v-for="note in answer.closed" :key="note.file_id"><a :href="note.url" target="_blank" rel="noopener noreferrer" class="file-link">{{ note.name }}</a></li>
            </ul>
          </div>
        </div>
      </section>

      <section v-if="source?.enabled">
        <h2 class="text-subtitle-1 font-weight-bold mb-3">{{ $t('kd_list') }}</h2>
        <div class="d-flex flex-wrap ga-2 mb-3">
          <v-text-field v-model="search" :label="$t('kd_search')" prepend-inner-icon="mdi-magnify" density="compact" hide-details clearable class="drive-search" data-testid="kd-search" />
          <v-select v-model="state" :items="stateOptions" :label="$t('kd_filter_state')" density="compact" hide-details clearable class="drive-filter" data-testid="kd-state" />
          <v-autocomplete v-model="reader" :items="readerOptions" :label="$t('kd_preview_as')" density="compact" hide-details class="drive-filter" data-testid="kd-reader" />
        </div>
        <p v-if="noteOf(reader)" class="text-caption text-medium-emphasis mb-3" data-testid="kd-reader-note">{{ noteOf(reader) }}</p>
        <v-card variant="outlined" class="drive-card">
          <v-table density="comfortable">
            <thead>
              <tr>
                <th>{{ $t('kd_col_note') }}</th>
                <th>{{ $t('kd_col_rights') }}</th>
                <th>{{ $t('kd_col_state') }}</th>
                <th>{{ $t('kd_col_modified') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="file in files" :key="file.file_id" data-testid="kd-file">
                <td class="py-2">
                  <div class="drive-heading">
                    <a :href="file.url" target="_blank" rel="noopener noreferrer" class="file-link">{{ file.name }}</a>
                    <div v-if="folderOf(file)" class="text-caption text-medium-emphasis">{{ folderOf(file) }}</div>
                  </div>
                </td>
                <td>
                  <div class="d-flex flex-wrap ga-1">
                    <v-chip v-for="tag in file.access_tags" :key="tag" size="x-small" variant="outlined">{{ tag }}</v-chip>
                  </div>
                </td>
                <td>
                  <div>
                    <v-chip size="small" variant="tonal" :color="stateColor[file.state]">{{ $t(`kd_state_${file.state}`) }}</v-chip>
                    <div v-if="file.state === 'failed'" class="text-caption text-medium-emphasis">{{ errorText(file.error) }}</div>
                    <div v-else-if="file.live && file.state !== 'ready'" class="text-caption text-medium-emphasis">{{ $t('kd_old_version') }}</div>
                  </div>
                </td>
                <td>{{ when(file.modified_at) }}</td>
              </tr>
              <tr v-if="!files.length && !filesLoading">
                <td colspan="4" class="text-center text-medium-emphasis py-5">{{ $t(filesFailed ? 'kd_load_failed' : 'kd_list_empty') }}</td>
              </tr>
            </tbody>
          </v-table>
        </v-card>
        <v-pagination v-if="pages > 1" v-model="page" :length="pages" density="comfortable" class="mt-3" />
      </section>
    </template>

    <v-dialog v-model="connectDialog" :persistent="busy" max-width="560px">
      <v-card>
        <v-card-title>{{ $t(source?.enabled ? 'kd_settings' : 'kd_connect_title') }}</v-card-title>
        <v-card-text>
          <v-file-input
            v-model="form.key" :label="$t('kd_key_file')" :hint="source?.enabled ? $t('kd_key_keep') : ''" persistent-hint accept=".json,application/json"
            variant="outlined" density="compact" prepend-icon="" prepend-inner-icon="mdi-key-outline" class="mb-3" :disabled="busy" data-testid="kd-key"
          />
          <v-text-field v-model="form.folder" :label="$t('kd_folder')" density="compact" :disabled="busy" data-testid="kd-folder" />
          <v-text-field v-model.number="form.max_file_kb" :label="$t('kd_max_file')" type="number" min="1" max="5120" density="compact" :disabled="busy" />
          <div class="d-flex ga-3">
            <v-select v-model="form.load_from_hour" :items="hours" :label="$t('kd_from_hour')" density="compact" :hint="$t('kd_hours_hint')" persistent-hint :disabled="busy" />
            <v-select v-model="form.load_to_hour" :items="hours" :label="$t('kd_to_hour')" density="compact" :disabled="busy" />
          </div>
          <v-alert v-if="formError" type="error" variant="tonal" density="compact" class="mt-3" data-testid="kd-form-error">{{ errorText(formError) }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="busy" @click="connectDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="busy" :disabled="!source?.enabled && (!keyFile || !form.folder.trim())" data-testid="kd-save" @click="saveConnection">
            {{ $t(source?.enabled ? 'save' : 'kd_connect') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="disconnectDialog" :persistent="busy" max-width="460px">
      <v-card>
        <v-card-title>{{ $t('kd_disconnect') }}</v-card-title>
        <v-card-text>{{ $t('kd_disconnect_confirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="busy" @click="disconnectDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="busy" @click="disconnect">{{ $t('kd_disconnect') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog v-model="rightDialog" :persistent="busy" max-width="560px" scrollable>
      <v-card>
        <v-card-title>{{ $t(editing ? 'kd_right_edit' : 'kd_right_add') }}</v-card-title>
        <v-card-text>
          <v-text-field v-model="right.tag" :label="$t('kd_tag')" :prefix="data?.tag_prefix" density="compact" maxlength="48" :disabled="busy || editing" data-testid="kd-right-tag" />
          <v-radio-group v-model="right.audience" :label="$t('kd_audience')" :disabled="busy" hide-details class="mb-3" data-testid="kd-right-audience">
            <v-radio v-for="kind in audiences" :key="kind" :value="kind">
              <template #label>
                <div class="py-1">
                  <div class="font-weight-medium">{{ $t(`kd_aud_${kind}`) }}</div>
                  <div class="text-caption text-medium-emphasis">{{ $t(`kd_aud_${kind}_hint`) }}</div>
                </div>
              </template>
            </v-radio>
          </v-radio-group>
          <template v-if="right.audience === 'department'">
            <v-select
              v-model="right.departments" :items="departmentOptions" :label="$t('kd_departments')" multiple chips closable-chips
              density="compact" :disabled="busy" hide-details data-testid="kd-right-departments"
            />
            <p v-if="!data?.departments.length" class="text-caption text-warning mt-2">{{ $t('kd_departments_empty') }}</p>
          </template>
          <v-checkbox v-if="right.audience === 'external'" v-model="externalConfirmed" :label="$t('kd_external_confirm')" color="warning" density="compact" hide-details :disabled="busy" data-testid="kd-right-confirm" />
          <v-alert v-if="formError" type="error" variant="tonal" density="compact" class="mt-3">{{ errorText(formError) }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="busy" @click="rightDialog = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="primary" variant="flat" :loading="busy" :disabled="!rightReady" data-testid="kd-right-save" @click="saveRight">{{ $t('save') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-dialog :model-value="!!deleteTarget" :persistent="busy" max-width="440px" @update:model-value="(open) => { if (!open) deleteTarget = '' }">
      <v-card>
        <v-card-title>{{ $t('kd_right_delete') }}</v-card-title>
        <v-card-text>{{ $t('kd_right_delete_confirm', { tag: `${data?.tag_prefix}${deleteTarget}` }) }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" :disabled="busy" @click="deleteTarget = ''">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="busy" @click="deleteRight">{{ $t('delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <v-snackbar v-model="snack" :color="snackColor" timeout="4000">{{ snackText }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'

type Audience = 'department' | 'internal' | 'external'
type FileState = 'ready' | 'waiting' | 'no_tag' | 'unknown_tag' | 'bad_tag' | 'too_large' | 'failed'
interface Source {
  enabled: boolean
  client_email: string
  folder_id: string
  folder_name: string
  max_file_kb: number
  load_from_hour: number
  load_to_hour: number
  sync_requested_at: string | null
  checked_at: string | null
  error: string
  google_guard: boolean
}
interface Member { user_id: string; name: string; email: string; department: string; google_linked: boolean }
interface Right { tag: string; audience: Audience; departments: string[]; files: number }
interface Overview {
  source: Source
  running: boolean
  loaded_at: string | null
  states: Partial<Record<FileState, number>>
  rights: Right[]
  unknown_tags: { tag: string; files: number }[]
  departments: { name: string; people: number }[]
  tag_prefix: string
  members: Member[]
  /** Missing until the sharing was read with the guard on. */
  sharing: { hidden: number; grouped: number; public: number } | null
}
interface DriveFile {
  file_id: string
  name: string
  path: string
  url: string
  state: FileState
  live: boolean
  error: string
  access_tags: string[]
  modified_at: string
}

interface Passage { file_id: string; name: string; path: string; url: string; heading: string; content: string; score: number; by_words: boolean }
interface Answer { question: string; asker: string; passages: Passage[]; closed: { file_id: string; name: string; url: string }[]; problem: string }

const props = defineProps<{ tenantId: string; canEdit: boolean }>()
const { t } = useI18n()
const base = computed(() => `/tenants/${props.tenantId}/knowledge/drive`)

const audiences: Audience[] = ['department', 'internal', 'external']
const audienceColor: Record<Audience, string> = { department: 'primary', internal: 'deep-purple', external: 'teal' }
const states: FileState[] = ['ready', 'waiting', 'no_tag', 'unknown_tag', 'bad_tag', 'too_large', 'failed']
const stateColor: Record<FileState, string> = {
  ready: 'success', waiting: 'info', no_tag: 'grey', unknown_tag: 'warning', bad_tag: 'error', too_large: 'warning', failed: 'error',
}
const hours = Array.from({ length: 24 }, (_, value) => ({ title: `${value}h`, value }))

const data = ref<Overview | null>(null)
const source = computed(() => data.value?.source)
const loadFailed = ref(false)
const busy = ref(false)
const formError = ref('')
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
function notify(text: string, color = 'success') {
  snackText.value = text
  snackColor.value = color
  snack.value = true
}

const knownErrors = [
  'credentials_invalid', 'folder_not_found', 'drive_api_disabled', 'drive_forbidden', 'drive_unavailable', 'too_large', 'changed_while_reading',
  'embedding_failed', 'vector_store_failed', 'invalid_folder', 'invalid_settings', 'invalid_tag', 'departments_required', 'not_connected', 'save_failed',
  'sharing_hidden',
]
function errorText(code: string) { return t(`kd_err_${knownErrors.includes(code) ? code : 'internal'}`) }
function errorCode(e: any): string { return e?.response?.data?.error || 'save_failed' }
function when(value: string | null) { return value ? new Date(value).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' }) : t('kd_never') }
// Departments are stored in lower case; show them as a name.
function label(name: string) { return name.charAt(0).toUpperCase() + name.slice(1) }
function folderOf(file: { path: string; name: string }) { return file.path.slice(0, Math.max(0, file.path.length - file.name.length - 1)) }

let poll: ReturnType<typeof setTimeout> | null = null
let request = 0
async function load() {
  const current = ++request
  if (poll) clearTimeout(poll)
  try {
    const response = await api.get(base.value)
    if (current !== request) return
    const wasWorking = working.value
    data.value = response.data
    loadFailed.value = false
    if (wasWorking || !files.value.length) loadFiles()
    if (wasWorking && !working.value) forgetAnswer() // the sync may have closed notes
  } catch {
    if (current === request) loadFailed.value = !data.value
  } finally {
    if (current === request && working.value) poll = setTimeout(load, 5000)
  }
}
// The first check starts by itself within a minute of connecting.
const working = computed(() => !!source.value?.enabled && (data.value!.running || (source.value.google_guard && !data.value!.sharing && !source.value.error) || !!source.value.sync_requested_at || (!source.value.checked_at && !source.value.error)))

// Files
const files = ref<DriveFile[]>([])
const filesLoading = ref(false)
const filesFailed = ref(false)
const page = ref(1)
const pages = ref(1)
const search = ref('')
const state = ref<FileState | null>(null)
const reader = ref('')
const stateOptions = computed(() => states.filter((s) => data.value?.states[s]).map((s) => ({ title: `${t(`kd_state_${s}`)} (${data.value!.states[s]})`, value: s })))
const readerOptions = computed(() => [{ title: t('kd_reader_all'), value: '' }, ...askerOptions.value])
const askerOptions = computed(() => [
  { title: t('kd_reader_customer'), value: 'customer' },
  { title: t('kd_reader_staff'), value: 'staff' },
  ...(data.value?.departments || []).map((d) => ({ title: t('kd_reader_department', { name: label(d.name) }), value: `department:${d.name}` })),
  ...(data.value?.members || []).map((m) => ({ title: m.name ? `${m.name} (${m.email})` : m.email, value: `member:${m.user_id}` })),
])
// Only a person shows what the Google guard does: a kind of staff has no Google account.
function noteOf(value: string | null) {
  const [kind, id] = (value || '').split(':')
  if (!source.value?.google_guard || !kind || kind === 'customer') return ''
  if (kind !== 'member') return t('kd_reader_tags_only')
  return data.value?.members.find((m) => m.user_id === id)?.google_linked ? t('kd_reader_google') : t('kd_reader_unlinked')
}
// What the server needs to know about a choice of askerOptions.
function readerParams(value: string | null) {
  const [kind, ...rest] = (value || '').split(':')
  return { reader: kind, ...(kind === 'member' ? { user_id: rest.join(':') } : { department: rest.join(':') }) }
}
let filesRequest = 0
async function loadFiles() {
  if (!source.value?.enabled) return
  const current = ++filesRequest
  filesLoading.value = true
  try {
    const response = await api.get(`${base.value}/files`, {
      params: { page: page.value, state: state.value || '', q: search.value || '', ...readerParams(reader.value) },
    })
    if (current !== filesRequest) return
    files.value = response.data.items || []
    filesFailed.value = false
    pages.value = Math.max(1, Math.ceil((response.data.total || 0) / (response.data.per_page || 50)))
  } catch {
    if (current !== filesRequest) return
    // Files of the previous choice would pass for what this person may read.
    files.value = []
    pages.value = 1
    filesFailed.value = true
  } finally {
    if (current === filesRequest) filesLoading.value = false
  }
}
let typing: ReturnType<typeof setTimeout> | null = null
watch(search, () => {
  if (typing) clearTimeout(typing)
  typing = setTimeout(firstPage, 300)
})
watch([state, reader], firstPage)
watch(page, loadFiles)
function firstPage() {
  if (page.value === 1) loadFiles()
  else page.value = 1
}

// Trying the search
const question = ref('')
const asker = ref<string | null>('staff')
const answer = ref<Answer | null>(null)
const trying = ref(false)
const tryFailed = ref(false)
let tryRequest = 0
async function trySearch() {
  if (!question.value.trim() || !asker.value || trying.value) return
  forgetAnswer()
  const current = tryRequest
  const query = question.value.trim()
  const name = askerOptions.value.find((option) => option.value === asker.value)?.title || ''
  trying.value = true
  try {
    const response = await api.post(`${base.value}/search`, { query, ...readerParams(asker.value) })
    if (current === tryRequest) answer.value = { question: query, asker: name, ...response.data }
  } catch {
    if (current === tryRequest) tryFailed.value = true
  } finally {
    if (current === tryRequest) trying.value = false
  }
}
// Results must not stand under the name of another person, or under rights or
// notes that have changed since.
function forgetAnswer() {
  ++tryRequest
  trying.value = false
  tryFailed.value = false
  answer.value = null
}
watch(asker, forgetAnswer)

// Runs a change, then shows the state the server returned.
async function change(call: () => Promise<any>, done: string, onError?: (code: string) => void) {
  busy.value = true
  formError.value = ''
  try {
    const response = await call()
    if (response.data?.source) data.value = response.data
    forgetAnswer()
    notify(t(done))
    await Promise.all([load(), loadFiles()])
    return true
  } catch (e) {
    if (onError) onError(errorCode(e))
    else notify(errorText(errorCode(e)), 'error')
    return false
  } finally {
    busy.value = false
  }
}
const showInForm = (code: string) => { formError.value = code }

// Connection
const connectDialog = ref(false)
const disconnectDialog = ref(false)
const form = reactive({ key: null as File | File[] | null, folder: '', max_file_kb: 1024, load_from_hour: 22, load_to_hour: 6 })
const keyFile = computed(() => (Array.isArray(form.key) ? form.key[0] : form.key) || null)
function openConnect() {
  Object.assign(form, {
    key: null, folder: source.value?.folder_id || '', max_file_kb: source.value?.max_file_kb, load_from_hour: source.value?.load_from_hour, load_to_hour: source.value?.load_to_hour,
  })
  formError.value = ''
  connectDialog.value = true
}
async function saveConnection() {
  const connected = !!source.value?.enabled
  const folder = form.folder.trim()
  const reconnect = !connected || !!keyFile.value || folder !== source.value?.folder_id
  const limits = { max_file_kb: Number(form.max_file_kb) || 0, load_from_hour: form.load_from_hour, load_to_hour: form.load_to_hour }
  const credentials = keyFile.value ? await keyFile.value.text() : ''
  if (await change(() => api.put(base.value, reconnect ? { ...limits, credentials, folder } : limits), reconnect ? 'kd_connected' : 'kd_saved', showInForm)) {
    connectDialog.value = false
  }
}
async function disconnect() {
  if (await change(() => api.delete(base.value), 'kd_saved')) {
    disconnectDialog.value = false
    files.value = []
  }
}
const syncNow = () => change(() => api.post(`${base.value}/sync`), 'kd_sync_started')

// Google guard
const guardError = ref('')
const guardNotes = computed(() => {
  const { members = [], sharing } = data.value || {}
  const unlinked = members.filter((m) => !m.google_linked)
  const notes: string[] = []
  if (unlinked.length) notes.push(t('kd_guard_unlinked', { count: unlinked.length, total: members.length, names: unlinked.slice(0, 10).map((m) => m.name || m.email).join(', ') + (unlinked.length > 10 ? '…' : '') }))
  if (sharing?.hidden) notes.push(t('kd_guard_hidden', { count: sharing.hidden, email: source.value!.client_email }))
  if (sharing?.grouped) notes.push(t('kd_guard_grouped', { count: sharing.grouped }))
  if (sharing?.public) notes.push(t('kd_guard_public', { count: sharing.public }))
  return notes
})
async function saveGuard(enabled: boolean) {
  guardError.value = ''
  await change(() => api.put(`${base.value}/google-guard`, { enabled }), enabled ? 'kd_guard_on' : 'kd_guard_off', (code) => { guardError.value = code })
}

// Rights
const rightDialog = ref(false)
const editing = ref(false)
const externalConfirmed = ref(false)
const deleteTarget = ref('')
const right = reactive<Right>({ tag: '', audience: 'department', departments: [], files: 0 })
const departmentOptions = computed(() => {
  const known = (data.value?.departments || []).map((d) => ({ title: t('kd_department_people', { name: label(d.name), count: d.people }), value: d.name }))
  // Keep a saved department selectable after its last member left.
  const gone = right.departments.filter((name) => !known.some((d) => d.value === name)).map((name) => ({ title: label(name), value: name }))
  return [...known, ...gone]
})
const rightReady = computed(() => !!right.tag.trim()
  && (right.audience !== 'department' || right.departments.length > 0)
  && (right.audience !== 'external' || externalConfirmed.value))
function nobody(item: Right) {
  return item.audience === 'department' ? item.departments.filter((name) => !data.value?.departments.some((d) => d.name === name)) : []
}
const plain = (text: string) => text.toLowerCase().replace(/đ/g, 'd').normalize('NFD').replace(/[^a-z0-9]/g, '')
// "mua-hang" offers the department "mua hàng"; the admin still confirms.
function suggest(tag: string) {
  return (data.value?.departments || []).map((d) => d.name).filter((name) => plain(name) === plain(tag))
}
function openRight(item?: Right) {
  editing.value = !!item && !!data.value?.rights.some((r) => r.tag === item.tag)
  Object.assign(right, { tag: '', audience: 'department', departments: [], files: 0 }, item, { departments: [...(item?.departments || [])] })
  externalConfirmed.value = editing.value && right.audience === 'external'
  formError.value = ''
  rightDialog.value = true
}
async function saveRight() {
  const body = { tag: right.tag.trim(), audience: right.audience, departments: right.audience === 'department' ? right.departments : [] }
  if (await change(() => api.put(`${base.value}/rights`, body), 'kd_right_saved', showInForm)) rightDialog.value = false
}
async function deleteRight() {
  if (await change(() => api.delete(`${base.value}/rights`, { params: { tag: deleteTarget.value } }), 'kd_right_saved')) deleteTarget.value = ''
}

onMounted(load)
onBeforeUnmount(() => {
  ++request
  ++filesRequest
  ++tryRequest
  if (poll) clearTimeout(poll)
  if (typing) clearTimeout(typing)
})
</script>

<style scoped>
.drive-card { border-color: rgba(var(--v-border-color), var(--v-border-opacity)); }
.drive-heading, .audience-cell { min-width: 0; overflow-wrap: anywhere; }
.setup-steps { padding-left: 20px; }
.setup-steps li { margin-bottom: 6px; }
.guard-notes { padding-left: 20px; }
.guard-notes li { margin-bottom: 4px; }
.passage-text { white-space: pre-wrap; overflow-wrap: anywhere; }
.drive-search { min-width: 220px; flex: 2 1 260px; }
.drive-filter { min-width: 180px; flex: 1 1 180px; }
.file-link { color: inherit; font-weight: 600; text-decoration: none; }
.file-link:hover, .file-link:focus-visible { text-decoration: underline; }
</style>
