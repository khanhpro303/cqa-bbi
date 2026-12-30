<template>
  <div class="drive">
    <v-alert v-if="loadFailed" type="error" variant="tonal" density="compact" class="mb-4">
      {{ $t('kd_load_failed') }}
      <v-btn variant="text" size="small" @click="load">{{ $t('kb_retry') }}</v-btn>
    </v-alert>
    <v-progress-linear v-if="!data && !loadFailed" indeterminate color="primary" class="mb-4" />

    <template v-if="data">
      <v-card v-if="!source?.enabled" class="cqa-floating banner" tag="section" data-testid="kd-setup">
        <div class="banner-main">
          <span class="banner-logo"><img src="/assets/brand/google-drive-logo.svg" alt=""></span>
          <div class="banner-words">
            <h2>{{ $t('kd_connect_title') }}</h2>
            <p>{{ $t('kd_connect_intro') }}</p>
            <ol class="setup-steps">
              <li>{{ $t('kd_step_key') }}</li>
              <li>{{ $t('kd_step_share') }}</li>
              <li>{{ $t('kd_step_paste') }}</li>
            </ol>
          </div>
          <div v-if="canEdit" class="banner-actions">
            <v-btn color="primary" variant="flat" class="text-none" prepend-icon="mdi-link-variant" data-testid="kd-open-connect" @click="openConnect">{{ $t('kd_connect') }}</v-btn>
          </div>
        </div>
        <p class="banner-note" data-testid="kd-who-uses"><v-icon icon="mdi-information-outline" size="16" aria-hidden="true" /><span>{{ $t('kd_who_uses') }}</span></p>
      </v-card>

      <v-card v-else class="cqa-floating banner" tag="section" data-testid="kd-status">
        <div class="banner-main">
          <span class="banner-logo"><img src="/assets/brand/google-drive-logo.svg" alt=""></span>
          <div class="banner-words">
            <h2>
              {{ source.folder_name }}
              <span v-if="data.running || source.sync_requested_at" class="cqa-pill is-info is-live" data-testid="kd-running">{{ $t(data.running ? 'kd_running' : 'kd_requested') }}</span>
            </h2>
            <p>{{ $t('kd_account', { email: source.client_email }) }}</p>
          </div>
          <div v-if="canEdit" class="banner-actions">
            <v-btn color="primary" variant="flat" class="text-none" prepend-icon="mdi-sync" :loading="busy" :disabled="!!source.sync_requested_at" data-testid="kd-sync" @click="syncNow">{{ $t('kd_sync') }}</v-btn>
            <v-btn variant="tonal" class="text-none" prepend-icon="mdi-cog-outline" data-testid="kd-settings" @click="openConnect">{{ $t('kd_settings') }}</v-btn>
            <v-btn variant="text" class="text-none" color="error" @click="disconnectDialog = true">{{ $t('kd_disconnect') }}</v-btn>
          </div>
        </div>
        <v-alert v-if="source.error" type="warning" variant="tonal" density="compact" class="mx-5 mb-4" data-testid="kd-error">
          {{ $t('kd_paused', { reason: errorText(source.error) }) }}
        </v-alert>
        <ul class="banner-facts">
          <li><v-icon icon="mdi-radar" size="16" aria-hidden="true" />{{ $t('kd_checked', { time: when(source.checked_at) }) }}</li>
          <li><v-icon icon="mdi-tray-arrow-down" size="16" aria-hidden="true" />{{ $t('kd_loaded', { time: when(data.loaded_at) }) }}</li>
          <li><v-icon icon="mdi-calendar-clock-outline" size="16" aria-hidden="true" />{{ source.load_from_hour === source.load_to_hour ? $t('kd_schedule_all_day') : $t('kd_schedule', { from: source.load_from_hour, to: source.load_to_hour }) }}</li>
        </ul>
        <p class="banner-note" data-testid="kd-who-uses"><v-icon icon="mdi-information-outline" size="16" aria-hidden="true" /><span>{{ $t('kd_who_uses') }}</span></p>
      </v-card>

      <div class="drive-columns" :class="{ 'has-side': source?.enabled }">
        <div class="drive-access">
          <v-card class="cqa-floating" tag="section" aria-labelledby="kd-rights-title">
            <div class="cqa-floating-head">
              <div class="head-words">
                <h2 id="kd-rights-title">{{ $t('kd_rights') }}</h2>
                <p>{{ $t('kd_rights_hint', { prefix: data.tag_prefix }) }}</p>
              </div>
              <v-btn v-if="canEdit" variant="tonal" color="primary" class="text-none" prepend-icon="mdi-plus" data-testid="kd-add-right" @click="openRight()">{{ $t('kd_right_add') }}</v-btn>
            </div>
            <!-- Always there, so that a screen reader also reads out the first text. -->
            <div role="status">
              <p v-if="copyState" class="copy-note cqa-state" :class="copyState.tone" data-testid="kd-rights-copy">
                <v-icon :icon="copyState.icon" size="16" aria-hidden="true" /><span>{{ copyState.text }}</span>
              </p>
            </div>
            <p v-if="data.pending_tag?.files" class="copy-note cqa-state is-grey" data-testid="kd-pending">
              <v-icon icon="mdi-lock-clock" size="16" aria-hidden="true" /><span>{{ $t('kd_pending_files', { count: data.pending_tag.files, tag: data.tag_prefix + data.pending_tag.tag }) }}</span>
            </p>
            <div v-if="data.unknown_tags.length" class="cqa-ask unknown" data-testid="kd-unknown">
              <strong><v-icon icon="mdi-tag-text-outline" size="18" aria-hidden="true" /> {{ $t('kd_unknown_tags') }}</strong>
              <div class="d-flex flex-wrap ga-2">
                <v-btn
                  v-for="item in data.unknown_tags" :key="item.tag" size="small" variant="outlined" class="text-none" :disabled="!canEdit"
                  data-testid="kd-unknown-tag" @click="openRight({ tag: item.tag, audience: 'department', departments: suggest(item.tag), files: item.files })"
                >
                  {{ data.tag_prefix }}{{ item.tag }} · {{ $t('kd_files_count', { count: item.files }) }}
                </v-btn>
              </div>
            </div>
            <ul v-if="data.rights.length" class="rows" :aria-label="$t('kd_rights')">
              <li v-for="right in data.rights" :key="right.tag" class="right" data-testid="kd-right">
                <span class="row-icon" aria-hidden="true"><v-icon :icon="audienceLook[right.audience].icon" size="20" /></span>
                <div class="right-main">
                  <strong><span>{{ data.tag_prefix }}</span>{{ right.tag }}</strong>
                  <div class="right-who">
                    <span class="cqa-pill" :class="audienceLook[right.audience].tone">{{ $t(`kd_aud_${right.audience}`) }}</span>
                    <template v-if="right.audience === 'department'"><span v-for="name in right.departments" :key="name" class="tag">{{ label(name) }}</span></template>
                  </div>
                  <div v-if="right.purpose" class="row-note" data-testid="kd-right-purpose">{{ $t('kd_purpose_of', { text: right.purpose }) }}</div>
                  <div v-if="isPending(right)" class="row-note cqa-state is-warning" data-testid="kd-pending-open">{{ $t('kd_pending_open') }}</div>
                  <div v-if="nobody(right).length" class="row-note cqa-state is-warning">{{ $t('kd_department_nobody', { names: nobody(right).map(label).join(', ') }) }}</div>
                </div>
                <span class="right-files">{{ $t('kd_files_count', { count: right.files }) }}</span>
                <div v-if="canEdit" class="cqa-row-actions row-actions">
                  <v-btn v-if="!isPending(right)" icon="mdi-pencil-outline" size="small" density="comfortable" variant="text" :title="$t('kd_right_edit')" :aria-label="`${$t('kd_right_edit')} ${right.tag}`" @click="openRight(right)" />
                  <v-btn icon="mdi-delete-outline" size="small" density="comfortable" variant="text" :title="$t('kd_right_delete')" :aria-label="`${$t('kd_right_delete')} ${right.tag}`" @click="deleteTarget = right.tag" />
                </div>
              </li>
            </ul>
            <div v-else class="cqa-empty rows-empty"><v-icon icon="mdi-tag-off-outline" size="32" aria-hidden="true" />{{ $t('kd_rights_empty') }}</div>
          </v-card>

          <v-card v-if="source && showsPeople" class="cqa-floating" tag="section" aria-labelledby="kd-guard-title" data-testid="kd-guard">
            <div class="cqa-floating-head guard-head">
              <span class="row-icon is-brand"><img src="/assets/brand/google-logo.svg" alt=""></span>
              <div class="head-words">
                <h2 id="kd-guard-title">{{ $t('kd_guard') }}</h2>
                <p>{{ $t('kd_guard_hint') }}</p>
              </div>
            </div>
            <div class="guard-switch">
              <v-switch
                :model-value="source.google_guard" :label="$t('kd_guard_switch')" color="primary" density="compact" hide-details
                :loading="busy" :disabled="!canEdit || busy" data-testid="kd-guard-switch" @update:model-value="saveGuard(!!$event)"
              />
              <p v-if="!source.google_guard" class="guard-needs">{{ $t('kd_guard_needs', { email: source.client_email }) }}</p>
              <v-alert v-if="guardError" type="error" variant="tonal" density="compact" class="mt-3" data-testid="kd-guard-error">{{ errorText(guardError) }}</v-alert>
            </div>
            <div class="guard-body">
              <KnowledgeDrivePeople v-if="people.length" :people="people" />
              <template v-if="source.google_guard">
                <p v-if="source.enabled && !data.sharing" class="cqa-pill is-info is-live guard-reading" data-testid="kd-guard-reading">{{ $t('kd_guard_reading') }}</p>
                <ul v-if="guardNotes.length" class="guard-notes" data-testid="kd-guard-notes">
                  <li v-for="note in guardNotes" :key="note"><v-icon icon="mdi-information-outline" size="16" aria-hidden="true" /><span>{{ note }}</span></li>
                </ul>
              </template>
            </div>
          </v-card>

          <KnowledgeDriveTraining v-if="source?.enabled" :key="source.folder_id" :tenant-id="tenantId" :can-edit="canEdit" :service-email="source.client_email" />
        </div>

        <div v-if="source?.enabled" class="drive-side" data-testid="kd-try">
          <v-card class="cqa-floating knowledge-playground">
            <section class="playground-panel" aria-labelledby="kd-try-title">
              <div class="playground-header">
                <h2 id="kd-try-title">{{ $t('kd_try') }}</h2>
                <p>{{ $t('kd_try_hint') }}</p>
                <div class="playground-controls">
                  <UserSelect v-model="asker" :items="askerOptions" :label="$t('kd_try_as')" density="compact" hide-details class="agent-select" data-testid="kd-try-as" />
                </div>
                <p v-if="noteOf(asker)">{{ noteOf(asker) }}</p>
              </div>
              <form class="playground-form" @submit.prevent="trySearch">
                <v-text-field v-model="question" :placeholder="$t('kd_try_question')" :aria-label="$t('kd_try_question')" density="compact" hide-details single-line maxlength="500" data-testid="kd-try-question" />
                <v-btn type="submit" color="primary" variant="flat" icon="mdi-magnify" size="40" rounded="lg" :title="$t('kd_try_run')" :aria-label="$t('kd_try_run')" :disabled="!question.trim() || !asker || trying" data-testid="kd-try-run" />
              </form>
              <div class="search-results">
                <p v-if="trying" role="status" class="search-state">{{ $t('kd_try_waiting') }}</p>
                <v-alert v-else-if="tryFailed" type="error" variant="tonal" density="compact" role="alert">{{ $t('kd_try_failed') }}</v-alert>
                <div v-else-if="answer" class="try-answer" data-testid="kd-try-result">
                  <p role="status" class="search-state">{{ $t(answer.passages.length ? 'kd_try_count' : 'kd_try_none', { count: answer.passages.length, question: answer.question, asker: answer.asker }) }}</p>
                  <v-alert v-if="answer.problem" type="warning" variant="tonal" density="compact" data-testid="kd-try-problem">{{ $t(`kd_try_${answer.problem}`) }}</v-alert>
                  <details v-for="(passage, index) in answer.passages" :key="index" class="search-hit" data-testid="kd-try-passage">
                    <summary>
                      <div class="hit-heading">
                        <strong>{{ passage.name }}</strong>
                        <span>{{ passage.by_words ? $t('kd_try_by_words') : `${$t('kb_score')} ${passage.score.toFixed(3)}` }}</span>
                        <v-icon icon="mdi-chevron-down" size="18" class="hit-chevron" aria-hidden="true" />
                      </div>
                      <div v-if="passage.heading || folderOf(passage)" class="hit-place">{{ passage.heading || folderOf(passage) }}</div>
                      <div class="hit-excerpt hit-preview" aria-hidden="true">{{ passage.content }}</div>
                    </summary>
                    <p class="hit-excerpt hit-full">{{ passage.content }}</p>
                    <a :href="passage.url" target="_blank" rel="noopener noreferrer" class="hit-open">{{ $t('kd_open_file') }} <v-icon icon="mdi-open-in-new" size="14" aria-hidden="true" /></a>
                  </details>
                  <div v-if="answer.closed.length" class="closed" data-testid="kd-try-closed">
                    <v-icon icon="mdi-lock-outline" size="16" aria-hidden="true" />
                    <div>
                      {{ $t('kd_try_closed') }}
                      <ul>
                        <li v-for="note in answer.closed" :key="note.file_id"><a :href="note.url" target="_blank" rel="noopener noreferrer" class="file-link">{{ note.name }}</a></li>
                      </ul>
                    </div>
                  </div>
                </div>
                <p class="search-state">{{ $t('kd_try_note') }}</p>
              </div>
            </section>
          </v-card>
        </div>

        <v-card v-if="source?.enabled" class="cqa-floating drive-files" tag="section" aria-labelledby="kd-list-title">
          <div class="cqa-floating-head"><div class="head-words"><h2 id="kd-list-title">{{ $t('kd_list') }}</h2></div></div>
          <StatusTiles v-model="state" class="file-tiles" :class="{ 'is-many': stateTiles.length > 5, 'is-tight': stateTiles.length > 4 }" :items="stateTiles" :label="$t('kd_filter_state')" testid="kd-state" />
          <div class="cqa-tools file-tools">
            <v-text-field v-model="search" class="file-search" prepend-inner-icon="mdi-magnify" clearable single-line hide-details density="compact" :placeholder="$t('kd_search')" :aria-label="$t('kd_search')" data-testid="kd-search" />
            <UserSelect :model-value="reader" :clearable="!!reader" class="file-reader" :items="readerOptions" :label="$t('kd_preview_as')" density="compact" hide-details data-testid="kd-reader" @update:model-value="reader = $event ?? ''" />
          </div>
          <p v-if="noteOf(reader)" class="reader-note" data-testid="kd-reader-note">{{ noteOf(reader) }}</p>
          <ul v-if="files.length" class="rows files" :aria-label="$t('kd_list')">
            <li class="file files-head" aria-hidden="true">
              <span class="files-head-note">{{ $t('kd_col_note') }}</span><span>{{ $t('kd_col_rights') }}</span><span>{{ $t('kd_col_state') }}</span><span>{{ $t('kd_col_modified') }}</span>
            </li>
            <li v-for="file in files" :key="file.file_id" class="file" data-testid="kd-file">
              <span class="row-icon" aria-hidden="true"><v-icon :icon="fileKind(file.name).icon" size="20" /></span>
              <div class="file-main">
                <a :href="file.url" target="_blank" rel="noopener noreferrer" class="file-link">{{ file.name }}</a>
                <div v-if="folderOf(file)" class="file-folder">{{ folderOf(file) }}</div>
              </div>
              <div class="file-about">
                <div class="file-tags"><span v-if="file.access_tags.length" class="d-sr-only">{{ $t('kd_col_rights') }}: </span><span v-for="tag in file.access_tags" :key="tag" class="tag">{{ tag }}</span></div>
                <div class="file-state">
                  <span class="d-sr-only">{{ $t('kd_col_state') }}: </span>
                  <span class="cqa-pill" :class="stateLook[file.state].tone ? `is-${stateLook[file.state].tone}` : 'is-quiet'">{{ $t(`kd_state_${file.state}`) }}</span>
                  <div v-if="file.state === 'failed'" class="row-note">{{ errorText(file.error) }}</div>
                  <div v-else-if="file.live && file.state !== 'ready'" class="row-note">{{ $t('kd_old_version') }}</div>
                </div>
              </div>
              <KnowledgeDriveDate class="file-date" :value="file.modified_at" :label="$t('kd_col_modified')" />
            </li>
          </ul>
          <v-skeleton-loader v-else-if="filesLoading" type="list-item-avatar-two-line@4" />
          <div v-else class="cqa-empty rows-empty"><v-icon icon="mdi-text-box-search-outline" size="32" aria-hidden="true" />{{ $t(filesFailed ? 'kd_load_failed' : 'kd_list_empty') }}</div>
          <div v-if="files.length" class="cqa-foot">
            <span>{{ $t('kd_range', { from: loadedFrom + 1, to: loadedFrom + files.length, total }) }}</span>
            <v-pagination v-if="pages > 1" v-model="page" :length="pages" :total-visible="5" density="compact" />
          </div>
        </v-card>
      </div>
    </template>

    <v-dialog v-model="connectDialog" :persistent="busy" max-width="560px">
      <v-card class="cqa-dialog">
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
      <v-card class="cqa-dialog">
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
      <v-card class="cqa-dialog">
        <v-card-title>{{ $t(editing ? 'kd_right_edit' : 'kd_right_add') }}</v-card-title>
        <v-card-text>
          <v-text-field v-model="right.tag" :label="$t('kd_tag')" :prefix="data?.tag_prefix" density="compact" maxlength="48" :disabled="busy || editing" data-testid="kd-right-tag" />
          <v-textarea
            v-model="right.purpose" :label="$t('kd_purpose')" :hint="$t('kd_purpose_hint')" persistent-hint density="compact" rows="1" auto-grow maxlength="300"
            class="mb-3" :disabled="busy" data-testid="kd-right-purpose-input"
          />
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
      <v-card class="cqa-dialog">
        <v-card-title>{{ $t('kd_right_delete') }}</v-card-title>
        <v-card-text>{{ $t(deleteTarget === data?.pending_tag?.tag ? 'kd_pending_delete_confirm' : 'kd_right_delete_confirm', { tag: `${data?.tag_prefix}${deleteTarget}` }) }}</v-card-text>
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
import { useUserStore } from '../stores/users'
import KnowledgeDriveDate from './KnowledgeDriveDate.vue'
import KnowledgeDrivePeople, { type DrivePerson } from './KnowledgeDrivePeople.vue'
import KnowledgeDriveTraining from './KnowledgeDriveTraining.vue'
import { fileKind } from './knowledgeFiles'
import StatusTiles, { type StatusTile } from './StatusTiles.vue'
import type { UserOption } from './users/UserListItem.vue'
import UserSelect from './users/UserSelect.vue'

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
interface Right { tag: string; audience: Audience; departments: string[]; files: number; purpose?: string | null }
interface Overview {
  source: Source
  running: boolean
  loaded_at: string | null
  states: Partial<Record<FileState, number>>
  rights: Right[]
  unknown_tags: { tag: string; files: number }[]
  /** The tag of notes that wait for their rights, and how many carry it. It opens nothing. */
  pending_tag?: { tag: string; files: number }
  /** The copy of the rights into MEMORY.md: null until the first one was asked for. */
  rights_copy?: { next_at: string | null; copied_at: string | null; error: string } | null
  departments: { name: string; people: number }[]
  tag_prefix: string
  members: DrivePerson[]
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
const audienceLook: Record<Audience, { icon: string; tone: string }> = {
  department: { icon: 'mdi-office-building-outline', tone: 'is-info' },
  internal: { icon: 'mdi-shield-account-outline', tone: 'is-quiet' },
  external: { icon: 'mdi-account-group-outline', tone: 'is-warning' },
}
const states: FileState[] = ['ready', 'waiting', 'no_tag', 'unknown_tag', 'bad_tag', 'too_large', 'failed']
const stateLook: Record<FileState, { icon: string; tone?: StatusTile['tone'] }> = {
  ready: { icon: 'mdi-check-circle-outline', tone: 'success' },
  waiting: { icon: 'mdi-progress-clock', tone: 'info' },
  no_tag: { icon: 'mdi-tag-off-outline' },
  unknown_tag: { icon: 'mdi-tag-text-outline', tone: 'warning' },
  bad_tag: { icon: 'mdi-alert-circle-outline', tone: 'error' },
  too_large: { icon: 'mdi-weight', tone: 'warning' },
  failed: { icon: 'mdi-alert-circle-outline', tone: 'error' },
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
  'sharing_hidden', 'storage_full', 'drive_off', 'pending_tag', 'invalid_purpose', 'not_found', 'no_table', 'table_not_unique', 'table_shape', 'table_broken',
  'rule_file_not_unique', 'not_text',
]
function errorText(code: string) { return t(`kd_err_${knownErrors.includes(code) ? code : 'internal'}`) }
function errorCode(e: any): string { return e?.response?.data?.error || 'save_failed' }
function when(value: string | null) { return value ? new Date(value).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' }) : t('kd_never') }
// Departments are stored in lower case; show them as a name.
function label(name: string) { return name.charAt(0).toUpperCase() + name.slice(1) }
function folderOf(file: { path: string; name: string }) { return file.path.slice(0, Math.max(0, file.path.length - file.name.length - 1)) }

let poll: ReturnType<typeof setTimeout> | null = null
let request = 0
async function load(polled = false) {
  const current = ++request
  if (poll) clearTimeout(poll)
  try {
    const response = await api.get(base.value)
    if (current !== request) return
    const wasWorking = working.value
    data.value = response.data
    loadFailed.value = false
    if (wasWorking || (!polled && !files.value.length)) loadFiles()
    if (wasWorking && !working.value) forgetAnswer() // the sync may have closed notes
  } catch {
    if (current === request) loadFailed.value = !data.value
  } finally {
    if (current === request && (working.value || rightsCopy.value?.next_at)) poll = setTimeout(() => load(true), working.value || !rightsCopy.value?.error ? 5000 : 60000)
  }
}
// With next_at it is under way, or waits for another try when it has an error.
const rightsCopy = computed(() => data.value?.rights_copy)
// The first check starts by itself within a minute of connecting.
const working = computed(() => !!source.value?.enabled && (data.value!.running || (source.value.google_guard && !data.value!.sharing && !source.value.error) || !!source.value.sync_requested_at || (!source.value.checked_at && !source.value.error)))

// Avatars come from the list of users. Best effort: without it people show their initials.
const userStore = useUserStore()
const people = computed(() => {
  const avatars = new Map(userStore.users.map((user) => [user.user_id, user.avatar]))
  return (data.value?.members || []).map((member) => ({ ...member, avatar: avatars.get(member.user_id) }))
})
const showsPeople = computed(() => !!source.value && (source.value.enabled || source.value.google_guard))
watch(showsPeople, (shown) => { if (shown) userStore.fetchUsers(props.tenantId).catch(() => {}) })

// Files
const files = ref<DriveFile[]>([])
const filesLoading = ref(false)
const filesFailed = ref(false)
const page = ref(1)
const pages = ref(1)
/** How many files come before the ones shown: `page` is ahead of them while the next ones load. */
const loadedFrom = ref(0)
const total = ref(0)
const search = ref('')
const state = ref<FileState | 'all'>('all')
const reader = ref('')
// Only states that some file has, and the chosen one even after its last file left it.
const stateTiles = computed<StatusTile<FileState | 'all'>[]>(() => {
  const counts = data.value?.states || {}
  return [
    { value: 'all', label: t('kd_reader_all'), icon: 'mdi-file-document-multiple-outline', count: Object.values(counts).reduce((sum, count) => sum + count, 0), tone: 'primary' },
    ...states.filter((s) => counts[s] || state.value === s).map((s) => ({ value: s, label: t(`kd_state_${s}`), count: counts[s] || 0, ...stateLook[s] })),
  ]
})
const askerOptions = computed<UserOption[]>(() => [
  kindOption('customer', t('kd_reader_customer'), 'mdi-account-group-outline'),
  kindOption('staff', t('kd_reader_staff'), 'mdi-badge-account-outline'),
  ...(data.value?.departments || []).map((d) => kindOption(`department:${d.name}`, t('kd_reader_department', { name: label(d.name) }), 'mdi-office-building-outline')),
  ...people.value.map((m) => ({ title: m.name ? `${m.name} (${m.email})` : m.email, value: `member:${m.user_id}`, name: m.name || m.email, email: m.name && m.email, avatar: m.avatar })),
])
const readerOptions = computed(() => [kindOption('', t('kd_reader_all'), 'mdi-file-document-multiple-outline'), ...askerOptions.value])
function kindOption(value: string, title: string, icon: string): UserOption { return { value, title, name: title, icon } }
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
  const wanted = page.value
  filesLoading.value = true
  try {
    const response = await api.get(`${base.value}/files`, {
      params: { page: wanted, state: state.value === 'all' ? '' : state.value, q: search.value || '', ...readerParams(reader.value) },
    })
    if (current !== filesRequest) return
    files.value = response.data.items || []
    filesFailed.value = false
    total.value = response.data.total || 0
    const perPage = response.data.per_page || 20
    loadedFrom.value = (wanted - 1) * perPage
    pages.value = Math.max(1, Math.ceil(total.value / perPage))
    // A sync can take the last page away.
    if (page.value > pages.value) page.value = pages.value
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
watch(state, firstPage)
watch(reader, () => {
  // Files of the previous reader must not stand under the name of the next one.
  files.value = []
  firstPage()
})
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
  if (unlinked.length) notes.push(t('kd_guard_unlinked', { count: unlinked.length, total: members.length }))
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
const right = reactive<Right>({ tag: '', audience: 'department', departments: [], files: 0, purpose: '' })
let purposeWas = ''
const isPending = (item: Right) => item.tag === data.value?.pending_tag?.tag
const copyState = computed(() => {
  const copy = rightsCopy.value
  if (!copy) return null
  if (copy.error) {
    const text = t(copy.next_at ? 'kd_copy_retry' : 'kd_copy_failed', { reason: copy.error === 'drive_forbidden' ? t('kd_copy_read_only', { email: source.value!.client_email }) : errorText(copy.error) })
    return { text, icon: 'mdi-alert-outline', tone: 'is-warning' }
  }
  if (copy.next_at) return { text: t('kd_copying'), icon: 'mdi-progress-clock', tone: 'is-info' }
  return { text: t('kd_copied', { time: when(copy.copied_at) }), icon: 'mdi-check-circle-outline', tone: 'is-success' }
})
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
  purposeWas = item?.purpose || ''
  Object.assign(right, { tag: '', audience: 'department', departments: [], files: 0 }, item, { departments: [...(item?.departments || [])], purpose: purposeWas })
  externalConfirmed.value = editing.value && right.audience === 'external'
  formError.value = ''
  rightDialog.value = true
}
async function saveRight() {
  const purpose = (right.purpose || '').trim()
  const body = {
    tag: right.tag.trim(), audience: right.audience, departments: right.audience === 'department' ? right.departments : [],
    // Only when it was changed here: MEMORY.md may have brought other words meanwhile.
    ...(purpose !== purposeWas && { purpose }),
  }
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

<style scoped src="./knowledgePlayground.css"></style>
<style scoped>
.drive { container: drive / inline-size; }
.drive .cqa-floating { margin-bottom: 0; }

/* The connected folder */
.banner { background: linear-gradient(115deg, rgba(var(--v-theme-primary), .08), rgba(var(--v-theme-primary), 0) 55%), rgb(var(--v-theme-surface)); }
.banner-main { display: flex; flex-wrap: wrap; align-items: center; gap: 14px 16px; padding: 20px; }
.banner-logo {
  display: grid; place-items: center; flex: none; align-self: flex-start; width: 52px; height: 52px; border: 1px solid var(--cqa-line); border-radius: 15px;
  background: #fff; box-shadow: var(--cqa-shadow-float);
}
.banner-logo img { width: 28px; height: 25px; }
.banner-words { flex: 1 1 280px; min-width: 0; overflow-wrap: anywhere; }
.banner-words h2 { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; margin: 0; font-size: 1.25rem; font-weight: 700; line-height: 1.35; letter-spacing: -.01em; }
.banner-words h2 .cqa-pill { letter-spacing: normal; }
.banner-words p { margin: 2px 0 0; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; }
.banner-actions { display: flex; flex-wrap: wrap; gap: 8px; }
.banner-actions .v-btn { letter-spacing: normal; }
.setup-steps { margin: 12px 0 0; padding-inline-start: 20px; font-size: .875rem; line-height: 1.55; }
.setup-steps li + li { margin-top: 4px; }
.banner-facts { display: flex; flex-wrap: wrap; gap: 6px 22px; margin: 0; padding: 0 20px 16px; list-style: none; font-size: .8125rem; line-height: 1.5; }
.banner-facts li, .banner-note { display: flex; align-items: flex-start; gap: 7px; }
.banner-facts .v-icon, .banner-note .v-icon { flex: none; margin-top: 2px; color: var(--cqa-muted); }
.banner-note { margin: 0; padding: 11px 20px; border-top: 1px solid var(--cqa-line); background: var(--cqa-tint); color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; }

/* Reading order: who may read, trying a search, the files. Wide pages put the
   search beside the other two, where it stays in view. */
.drive-columns { display: grid; gap: 20px; margin-top: 20px; }
.drive-columns > * { min-width: 0; }
.drive-access { display: grid; align-content: start; gap: 20px; }
.drive-access > * { min-width: 0; }
.head-words { flex: 1 1 240px; min-width: 0; }
.head-words h2 { margin: 0; font-size: 1.0625rem; font-weight: 700; line-height: 1.4; letter-spacing: -.01em; }
.head-words p { margin-top: 2px; font-size: .8125rem; line-height: 1.5; }

.rows { margin: 0; padding: 0; border-top: 1px solid var(--cqa-line); list-style: none; }
.rows > li + li { border-top: 1px solid var(--cqa-line); }
.rows > li:not(.files-head) { transition: background-color .15s ease; }
.rows > li:not(.files-head):hover { background: var(--cqa-tint); }
.row-icon { display: grid; place-items: center; flex: none; width: 38px; height: 38px; border-radius: 11px; background: rgba(var(--v-theme-on-surface), .06); color: var(--cqa-muted); }
.row-icon.is-brand { border: 1px solid var(--cqa-line); background: #fff; }
.row-icon.is-brand img { width: 20px; height: 20px; }
.row-note { margin-top: 3px; font-size: .75rem; line-height: 1.45; }
.row-note:not(.cqa-state) { color: var(--cqa-muted); }
.row-actions .v-btn { color: var(--cqa-muted); }
.rows-empty { padding: 32px 20px; border-top: 1px solid var(--cqa-line); }
.tag { padding: 2px 9px; border-radius: 8px; background: rgba(var(--v-theme-on-surface), .06); font-size: .75rem; font-weight: 500; line-height: 1.5; overflow-wrap: anywhere; }

.copy-note { display: flex; align-items: flex-start; gap: 7px; margin: 0 20px 14px; font-size: .8125rem; line-height: 1.5; overflow-wrap: anywhere; }
.copy-note > span { min-width: 0; }
.copy-note .v-icon { flex: none; margin-top: 2px; }
.unknown { display: grid; gap: 10px; margin: 0 20px 18px; }
.unknown strong { display: flex; align-items: center; gap: 7px; font-size: .875rem; font-weight: 600; }
.right { display: grid; grid-template-columns: auto minmax(0, 1fr) auto auto; align-items: center; gap: 4px 14px; padding: 12px 14px 12px 20px; }
.right-main { min-width: 0; }
.right-main strong { font-size: .9375rem; font-weight: 650; line-height: 1.4; overflow-wrap: anywhere; }
.right-main strong > span { color: var(--cqa-muted); font-weight: 500; }
.right-who { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: 4px; }
.right-files { color: var(--cqa-muted); font-size: .8125rem; font-variant-numeric: tabular-nums; white-space: nowrap; }

.guard-head { flex-wrap: nowrap; justify-content: flex-start; align-items: flex-start; gap: 14px; }
.guard-switch { padding: 10px 20px; border-block: 1px solid var(--cqa-line); background: var(--cqa-tint); }
.guard-switch :deep(.v-label) { font-size: .875rem; opacity: 1; }
.guard-needs { margin: 6px 0; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.55; overflow-wrap: anywhere; }
.guard-body { display: grid; gap: 14px; padding: 16px 20px 18px; }
.guard-body > * { min-width: 0; }
.guard-reading { justify-self: start; margin: 0; font-weight: 500; }
.guard-reading::before { flex: none; }
.guard-notes { display: grid; gap: 6px; margin: 0; padding: 0; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; list-style: none; }
.guard-notes li { display: flex; gap: 7px; min-width: 0; overflow-wrap: anywhere; }
.guard-notes .v-icon { flex: none; margin-top: 2px; }

.try-answer { display: grid; gap: 8px; min-width: 0; }
.try-answer > * { min-width: 0; }
.try-answer .search-state { overflow-wrap: anywhere; }
.hit-place { color: var(--cqa-muted); font-size: .75rem; line-height: 1.5; overflow-wrap: anywhere; }
.hit-open { display: inline-flex; align-items: center; gap: 5px; margin: 0 14px 12px; color: color-mix(in srgb, rgb(var(--v-theme-primary)) 78%, rgb(var(--v-theme-on-surface))); font-size: .8125rem; font-weight: 600; text-decoration: none; }
.hit-open:hover, .hit-open:focus-visible { text-decoration: underline; }
.closed { display: flex; gap: 8px; padding: 10px 12px; border: 1px dashed rgba(var(--v-theme-on-surface), .2); border-radius: var(--cqa-radius-inner); color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; }
.closed > div { min-width: 0; overflow-wrap: anywhere; }
.closed ul { margin: 4px 0 0; padding-inline-start: 16px; }

/* The list is long: its foot stays in view, so the card may clip but not scroll. */
.drive-files { container: drive-files / inline-size; overflow: clip; }
.file-tiles { border-top: 1px solid var(--cqa-line); }
.file-tools { flex-wrap: wrap; }
.file-tools > .file-search { flex: 2 1 220px; }
.file-reader { flex: 1 1 210px; min-width: 0; }
.file-reader :deep(.v-field__input) { flex-wrap: nowrap; }
.reader-note { margin: 0; padding: 0 20px 12px; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.5; }
.files { display: grid; grid-template-columns: auto minmax(0, 1fr) fit-content(150px) fit-content(170px) auto; }
.file { display: grid; grid-column: 1 / -1; grid-template-columns: subgrid; column-gap: 14px; align-items: center; padding: 10px 20px; }
.files-head { padding-block: 8px; background: var(--cqa-tint); color: var(--cqa-muted); font-size: .75rem; font-weight: 650; white-space: nowrap; }
.files-head-note { grid-column: 1 / 3; }
.file-main { min-width: 0; overflow-wrap: anywhere; }
.file-folder { margin-top: 1px; color: var(--cqa-muted); font-size: .8125rem; line-height: 1.45; }
.file-link { border-radius: 4px; color: inherit; font-size: .90625rem; font-weight: 600; line-height: 1.4; text-decoration: none; }
.closed .file-link { font-size: inherit; }
.file-link:hover { color: rgb(var(--v-theme-primary)); }
.file-link:focus-visible, .hit-open:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 3px; }
.file-about { display: contents; }
.file-tags { display: flex; flex-wrap: wrap; gap: 4px; }

@container drive (min-width: 1060px) {
  .drive-columns.has-side { grid-template: "access side" auto "files side" 1fr / minmax(0, 1fr) 372px; align-items: start; }
  .has-side > .drive-access { grid-area: access; }
  .has-side > .drive-files { grid-area: files; }
  .drive-side { grid-area: side; position: sticky; top: 16px; }
  .drive-side > .knowledge-playground { max-height: calc(100dvh - 32px); }
}
@container drive (max-width: 640px) {
  .banner-main { padding: 16px 14px; }
  .banner-words { flex-basis: 0; }
  .banner-actions { width: 100%; }
  .banner-actions > .v-btn { flex: 1 1 auto; }
  .banner-facts { display: grid; padding: 0 14px 14px; }
  .banner-note { padding-inline: 14px; }
  .drive .cqa-floating-head { padding: 16px 14px 14px; }
  .unknown, .copy-note { margin-inline: 14px; }
  .guard-switch, .guard-body { padding-inline: 14px; }
  .right { grid-template-columns: auto minmax(0, 1fr) auto; padding: 12px 6px 12px 14px; }
  .right-files { grid-area: 2 / 2; }
  .right .row-actions { grid-area: 1 / 3; }
}
/* Large counts need room: fewer tiles in a row, and the last one fills what is left of its row. */
@container drive-files (min-width: 760.02px) {
  .file-tiles.is-many :deep(.strip) { grid-template-columns: repeat(4, minmax(0, 1fr)); }
  .file-tiles.is-many :deep(.status:last-child:nth-child(4n + 2)) { grid-column: span 3; }
  .file-tiles.is-many :deep(.status:last-child:nth-child(4n + 3)) { grid-column: span 2; }
}
@container drive-files (min-width: 640.02px) and (max-width: 760px) {
  .file-tiles.is-tight :deep(.strip) { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .file-tiles.is-tight :deep(.status:last-child:nth-child(3n + 1)) { grid-column: 1 / -1; }
  .file-tiles.is-tight :deep(.status:last-child:nth-child(3n + 2)) { grid-column: span 2; }
}
/* No room for columns: labels go under the name, the date stays at the end. */
@container drive-files (max-width: 640px) {
  .files { display: block; }
  .files-head { display: none; }
  .file { grid-template-columns: auto minmax(0, 1fr) auto; gap: 6px 12px; padding: 12px 14px; }
  .file .row-icon { grid-row: 1 / span 2; align-self: start; }
  .file-date { grid-area: 1 / 3; align-self: start; }
  .file-about { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 6px; grid-column: 2 / -1; }
  .file-tags:empty { display: none; }
  .file-tools { row-gap: 14px; }
  .file-tiles.is-tight :deep(.strip) { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .file-tiles.is-tight :deep(.status:last-child:nth-child(odd)) { grid-column: 1 / -1; }
  .reader-note { padding-inline: 14px; }
}
@media (prefers-reduced-motion: reduce) { .rows > li { transition: none; } }
</style>
