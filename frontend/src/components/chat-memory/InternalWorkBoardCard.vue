<template>
  <!-- Mouse: the whole card drags and opens on click. Keyboard and screen
       readers: the title is a native button, and the menu moves the card. -->
  <article
    :draggable="canMove && !saving"
    class="work-card"
    :class="{ 'work-card--overdue': overdue, 'work-card--done': done, 'work-card--lifted': lifted, 'work-card--saving': saving }"
    :aria-busy="saving ? 'true' : undefined"
    :data-testid="`managed-work-${item.id}`"
    @click="$emit('open')"
    @dragstart="$emit('dragstart', $event)"
    @dragend="$emit('dragend', $event)"
  >
    <div v-if="overdue || item.batch_id" class="work-card-labels">
      <span v-if="overdue" class="work-label work-label--overdue">Quá hạn</span>
      <span v-if="item.batch_id" class="work-label work-label--batch">Cùng đợt</span>
    </div>
    <h3 class="work-card-title" :title="item.title">
      <button type="button" class="work-card-open" :aria-label="`${item.title}, ${item.assignee_name || 'chưa giao'}, cột ${listName}. Mở chi tiết`"
        @click.stop="$emit('open')">{{ item.title }}</button>
    </h3>
    <RelatedWorkLink v-if="words.related && tenantId" class="work-card-related" compact :tenant-id="tenantId" :related="words.related"
      @open="$emit('open-related', $event)" @failed="$emit('related-failed', $event)" />
    <p v-if="words.rest" class="work-card-detail" :title="words.rest">{{ words.rest }}</p>
    <div v-if="showDueDate || item.eta || showReminder || item.attachment_count" class="work-card-badges">
      <template v-if="showDueDate">
        <v-menu v-if="canChangeDue || dueSuggested" v-model="dueMenu" :close-on-content-click="false" location="bottom start" max-width="320">
          <template #activator="{ props: dueProps }">
            <button v-bind="dueProps" type="button" class="work-badge work-badge--button" :class="dueBadgeClass" :title="dueTitle"
              :aria-label="`${dueTitle}. ${t(canChangeDue ? 'iw_due_change' : 'iw_due_ai_why')}`" data-testid="work-card-due" @click.stop @keydown.stop>
              <v-icon size="14">{{ dueIcon }}</v-icon>{{ dueAt ? shortDate(dueAt) : t('iw_due_none') }}
              <span v-if="dueSuggested" class="work-badge-ai" data-testid="work-card-due-ai">{{ t('iw_due_ai') }}</span>
            </button>
          </template>
          <v-sheet class="pa-3" rounded="lg" width="300" @click.stop>
            <WorkDueEditor v-if="dueMenu" :tenant-id="tenantId!" :work-id="item.id" :version="item.version || 0" :due-at="item.due_at" :due-source="item.due_source"
              :reason="item.due_reason" :editable="canChangeDue" @saved="dueMenu = false; $emit('due-saved', $event)" @cancel="dueMenu = false" />
          </v-sheet>
        </v-menu>
        <span v-else class="work-badge" :class="dueBadgeClass" :title="dueTitle">
          <v-icon size="14">{{ dueIcon }}</v-icon>{{ dueAt ? shortDate(dueAt) : t('iw_due_none') }}
        </span>
      </template>
      <span v-if="item.eta" class="work-badge" :title="`Dự kiến xong: ${fullDate(item.eta)}`">
        <v-icon size="14">mdi-flag-checkered</v-icon>{{ shortDate(item.eta) }}
      </span>
      <span v-if="showReminder" class="work-badge" :title="`Nhắc lúc: ${fullDate(item.next_reminder_at)}`">
        <v-icon size="14">mdi-bell-ring-outline</v-icon>{{ shortDate(item.next_reminder_at) }}
      </span>
      <span v-if="item.attachment_count" class="work-badge" :title="`${item.attachment_count} tệp đính kèm`">
        <v-icon size="14">mdi-paperclip</v-icon>{{ item.attachment_count }} tệp
      </span>
    </div>
    <footer class="work-card-footer">
      <code class="work-card-ref" :title="reference">#{{ reference }}</code>
      <span class="work-card-assignee" :title="item.assignee_name || 'Chưa giao'">
        <span class="work-card-assignee-name">{{ item.assignee_name || 'Chưa giao' }}</span>
        <IdentityAvatar class="work-avatar" :name="item.assignee_name" :src="item.assignee_avatar" size="24" />
      </span>
    </footer>
    <v-progress-circular v-if="saving" class="work-card-saving" indeterminate size="16" width="2" aria-label="Đang lưu" />
    <v-menu v-else-if="canMove" location="bottom end">
      <template #activator="{ props: menuProps }">
        <v-btn v-bind="menuProps" class="work-card-menu" icon="mdi-dots-horizontal" size="x-small" variant="flat"
          :ripple="false" :aria-label="`Thao tác với thẻ ${item.title}`" @click.stop @keydown.stop />
      </template>
      <v-list density="compact" class="work-card-menu-list">
        <v-list-item prepend-icon="mdi-open-in-app" @click="$emit('open')">Mở chi tiết</v-list-item>
        <v-divider />
        <v-list-subheader>Chuyển tới cột</v-list-subheader>
        <v-list-item v-for="list in lists" :key="list.id" :disabled="list.id === listId" @click="$emit('move-to', list.id)">
          <template #prepend><span class="work-menu-dot" :style="{ background: boardColorHex(list.color) }" /></template>
          {{ list.name }}
        </v-list-item>
        <v-divider />
        <v-list-item prepend-icon="mdi-arrow-up" :disabled="!canMoveUp" @click="$emit('move-up')">Lên một vị trí</v-list-item>
        <v-list-item prepend-icon="mdi-arrow-down" :disabled="!canMoveDown" @click="$emit('move-down')">Xuống một vị trí</v-list-item>
      </v-list>
    </v-menu>
  </article>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { boardColorHex, type BoardList } from './internal-work-board'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import RelatedWorkLink from './RelatedWorkLink.vue'
import WorkDueEditor from './WorkDueEditor.vue'
import { splitRelatedWork } from './related-work'
import type { CustomerCase } from './labels'

export interface BoardCardItem {
  id: string; status: string; title: string; detail?: string; receipt_code?: string; work_ref?: string; batch_id?: string
  assignee_name?: string; assignee_avatar?: string; due_at?: string | null; eta?: string | null
  next_reminder_at?: string | null; attachment_count?: number; complaint_due_at?: string | null
  version?: number; due_source?: CustomerCase['due_source']; due_reason?: string; can_manage?: boolean; can_progress?: boolean
}

const props = withDefaults(defineProps<{
  item: BoardCardItem
  lists: BoardList[]
  listId: string
  listName: string
  overdue: boolean
  lifted?: boolean
  saving?: boolean
  canMoveUp: boolean
  canMoveDown: boolean
  canMove?: boolean
  showDueDate?: boolean
  /** Set for internal work, whose card may link to the work it repeats. */
  tenantId?: string
}>(), { canMove: true, showDueDate: true })
defineEmits<{
  open: []
  'open-related': [work: CustomerCase]
  'related-failed': [message: string]
  'due-saved': [work: CustomerCase]
  'move-to': [listId: string]
  'move-up': []
  'move-down': []
  dragstart: [event: DragEvent]
  dragend: [event: DragEvent]
}>()

const { t } = useI18n()
const words = computed(() => props.tenantId ? splitRelatedWork(props.item.detail) : { related: null, rest: props.item.detail || '' })
const done = computed(() => props.item.status === 'resolved' || props.item.status === 'cancelled')
const dueAt = computed(() => props.item.complaint_due_at || props.item.due_at)
// Only internal work has a tenantId here; complaints keep their own due time.
// Assigned work: its assigner and managers. Recorded work: whoever may update it.
const canChangeDue = computed(() => Boolean(props.tenantId) && !done.value && Boolean(props.item.version ? props.item.can_manage : props.item.can_progress))
const dueSuggested = computed(() => Boolean(props.tenantId && props.item.due_at) && props.item.due_source === 'ai')
const dueMenu = ref(false)
const dueIcon = computed(() => done.value ? 'mdi-check-circle-outline' : 'mdi-clock-outline')
const dueBadgeClass = computed(() => ({ 'work-badge--overdue': props.overdue, 'work-badge--done': done.value && Boolean(dueAt.value) }))
const dueTitle = computed(() => dueAt.value ? `${t('iw_due')}: ${fullDate(dueAt.value)}` : t('iw_due_none'))
const showReminder = computed(() => Boolean(props.item.next_reminder_at) && !done.value)
const reference = computed(() => props.item.receipt_code || props.item.work_ref || props.item.id.slice(0, 8))

function sameDay(a: Date, b: Date) {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
}
function shortDate(value?: string | null) {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  const time = date.toLocaleTimeString('vi-VN', { hour: '2-digit', minute: '2-digit' })
  const today = new Date()
  const offset = (days: number) => new Date(today.getFullYear(), today.getMonth(), today.getDate() + days)
  if (sameDay(date, today)) return `Hôm nay ${time}`
  if (sameDay(date, offset(1))) return `Mai ${time}`
  if (sameDay(date, offset(-1))) return `Hôm qua ${time}`
  return `${String(date.getDate()).padStart(2, '0')}/${String(date.getMonth() + 1).padStart(2, '0')} ${time}`
}
function fullDate(value?: string | null) {
  return value ? new Date(value).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' }) : ''
}
</script>

<style scoped>
.work-card {
  --work-card-elevation: 0 1px 1px rgba(9, 30, 66, 0.12), 0 0 1px rgba(9, 30, 66, 0.16);
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 12px;
  color: rgb(var(--v-theme-on-surface));
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-border-color), 0.08);
  border-radius: 10px;
  box-shadow: inset 3px 0 0 var(--work-card-accent, transparent), var(--work-card-elevation);
  cursor: grab;
  transition: box-shadow 120ms ease, transform 120ms ease;
}
.work-card:hover {
  --work-card-elevation: 0 4px 10px rgba(9, 30, 66, 0.16), 0 0 1px rgba(9, 30, 66, 0.2);
}
.work-card--saving { cursor: progress; opacity: 0.78; }
.work-card:has(.work-card-open:focus-visible) {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}
.work-card--overdue { --work-card-accent: rgb(var(--v-theme-error)); }
.work-card--done .work-card-title { color: rgba(var(--v-theme-on-surface), 0.66); }
/* The browser keeps the drag preview; the card itself stays mounted but takes no room. */
.work-card--lifted {
  opacity: 0;
  block-size: 0;
  min-block-size: 0;
  padding-block: 0;
  border-width: 0;
  overflow: hidden;
}

.work-card-labels { display: flex; flex-wrap: wrap; gap: 4px; padding-inline-end: 28px; }
.work-label {
  padding: 1px 8px;
  border-radius: 999px;
  font-size: 0.6875rem;
  font-weight: 600;
  line-height: 1.5;
}
.work-label--overdue { color: rgb(var(--v-theme-error)); background: rgba(var(--v-theme-error), 0.12); }
.work-label--batch { color: #6D28D9; background: rgba(124, 58, 237, 0.12); }

.work-card-title {
  margin: 0;
  padding-inline-end: 24px;
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.35;
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 3;
  overflow: hidden;
}
.work-card-labels + .work-card-title { padding-inline-end: 0; }
/* Mouse clicks and drags go through to the card; the button serves keyboards and screen readers. */
.work-card-open {
  display: inline;
  padding: 0;
  font: inherit;
  text-align: start;
  color: inherit;
  background: none;
  border: 0;
  pointer-events: none;
}
.work-card-open:focus-visible { outline: none; }
.work-card-detail {
  margin: -2px 0 0;
  font-size: 0.75rem;
  line-height: 1.4;
  color: rgba(var(--v-theme-on-surface), 0.62);
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
}

.work-card-related { align-self: flex-start; }

.work-card-badges { display: flex; flex-wrap: wrap; gap: 4px 10px; }
.work-badge {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 0.75rem;
  line-height: 1.6;
  color: rgba(var(--v-theme-on-surface), 0.66);
  white-space: nowrap;
}
.work-badge--button { border: 0; padding-block: 0; background: none; font-family: inherit; text-align: start; cursor: pointer; border-radius: 6px; }
.work-badge--button:hover { text-decoration: underline; text-underline-offset: 2px; }
.work-badge--button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: 1px; }
.work-badge-ai {
  padding-inline: 6px;
  border-radius: 999px;
  font-size: 0.6875rem;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.1);
}
.work-badge--overdue .work-badge-ai { color: inherit; background: rgba(255, 255, 255, 0.22); }
@media (hover: none) { .work-badge--button { min-block-size: 32px; } }
.work-badge--overdue {
  padding-inline: 6px;
  border-radius: 6px;
  color: #fff;
  background: rgb(var(--v-theme-error));
  font-weight: 600;
}
.work-badge--done {
  padding-inline: 6px;
  border-radius: 6px;
  color: rgb(var(--v-theme-success));
  background: rgba(var(--v-theme-success), 0.12);
}

.work-card-footer {
  display: flex;
  align-items: center;
  gap: 8px;
  min-inline-size: 0;
}
.work-card-ref {
  flex: 0 1 auto;
  min-inline-size: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 0.6875rem;
  color: rgba(var(--v-theme-on-surface), 0.5);
  background: none;
  padding: 0;
}
.work-card-assignee {
  display: inline-flex;
  flex: 0 1 auto;
  align-items: center;
  gap: 6px;
  min-inline-size: 0;
  margin-inline-start: auto;
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), 0.78);
}
.work-card-assignee-name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.work-card-menu {
  position: absolute;
  inset-block-start: 6px;
  inset-inline-end: 6px;
  opacity: 0;
  background: rgba(var(--v-theme-surface), 0.92) !important;
}
.work-card-saving {
  position: absolute;
  inset-block-start: 10px;
  inset-inline-end: 10px;
  color: rgb(var(--v-theme-primary));
}
.work-card:hover .work-card-menu,
.work-card:focus-within .work-card-menu,
.work-card-menu[aria-expanded='true'] { opacity: 1; }
@media (hover: none) { .work-card-menu { opacity: 1; } }
.work-menu-dot { inline-size: 10px; block-size: 10px; margin-inline-end: 12px; border-radius: 3px; }
</style>
