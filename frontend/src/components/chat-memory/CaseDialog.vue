<template>
  <v-dialog :model-value="modelValue" max-width="960px" scrollable @update:model-value="v => $emit('update:modelValue', v)">
    <v-card v-if="item">
      <v-card-title class="case-dialog-header d-flex align-start ga-2 py-3 px-4">
        <v-icon class="mt-1 flex-shrink-0" :color="internalWork ? 'primary' : severityColor(item.severity)">
          {{ internalWork ? 'mdi-clipboard-check-outline' : 'mdi-alert-circle-outline' }}
        </v-icon>
        <span class="case-dialog-title">{{ item.title }}</span>
        <v-btn icon="mdi-close" variant="text" size="small" class="flex-shrink-0" :aria-label="$t('cm_close')" @click="$emit('update:modelValue', false)" />
      </v-card-title>
      <v-divider />
      <v-card-text class="pt-4">
        <div class="d-flex flex-wrap align-center ga-2 mb-3">
          <v-chip size="small" variant="tonal" :color="caseStatusColor(item.status)">{{ $t(`cc_status_${item.status}`) }}</v-chip>
          <v-chip v-if="!internalWork" size="small" :color="severityColor(item.severity)">{{ $t(`cm_severity_${item.severity}`) }}</v-chip>
          <v-chip v-if="!internalWork" size="small" variant="outlined">{{ $t(issueTypeLabelKey(item.type)) }}</v-chip>
          <v-chip v-if="!internalWork && item.stream" size="small" variant="outlined" prepend-icon="mdi-source-fork">{{ item.stream_name || streamName(streams, item.stream) }}</v-chip>
          <span v-if="item.receipt_code || (internalWork && item.work_ref)" class="case-ref-pill">#{{ item.receipt_code || item.work_ref }}</span>
          <span v-if="item.customer_code" class="case-code-pill">{{ item.customer_code }}</span>
          <v-chip
            size="small"
            variant="tonal"
            :color="internalWork ? workSourceColor(item.work_source) : undefined"
            :prepend-icon="internalWork ? workSourceIcon(item.work_source) : 'mdi-source-branch'"
          >{{ internalWork ? workSourceLabel(item.work_source) : $t(`cc_source_${item.source}`) }}</v-chip>
          <v-chip v-if="!internalWork && item.followup_count" size="small" color="warning" variant="tonal">{{ $t('cc_followups') }}: {{ item.followup_count }}</v-chip>
          <v-chip v-if="internalWork && item.status === 'resolved' && item.resolved_at" size="small" color="success" variant="tonal" prepend-icon="mdi-check-circle-outline">
            {{ $t('iw_resolved_in', { d: durationLabel(item.created_at, item.resolved_at) }) }}
          </v-chip>
        </div>

        <v-row dense>
          <v-col cols="12" md="7">
            <div class="case-meta-bar mb-3">
              <span class="case-meta-item">
                <v-icon size="14">mdi-account-outline</v-icon>
                <span class="font-weight-medium">{{ primaryParty }}</span>
              </span>
              <span v-if="showDistinctReporter" class="case-meta-item">
                <span>{{ $t('cc_reporter') }}: {{ item.reporter_name }}</span>
              </span>
              <span class="case-meta-item">
                <v-icon size="14">{{ isGroupCase ? 'mdi-account-group-outline' : 'mdi-chat-outline' }}</v-icon>
                <span>{{ isGroupCase ? $t('cm_group_chat') : $t('cm_direct_chat') }}</span>
              </span>
              <span class="case-meta-item" :title="`${$t('cc_opened')} ${formatDateTime(item.created_at)}`">
                <v-icon size="14">mdi-clock-outline</v-icon>
                <span class="tabular-nums">{{ formatTimeOnly(item.created_at) }}</span>
                <v-icon size="14" class="ml-1">mdi-calendar-outline</v-icon>
                <span class="tabular-nums">{{ formatDateOnly(item.created_at) }}</span>
              </span>
            </div>

            <v-sheet v-if="internalWork" class="case-info-card pa-3 mb-3 rounded-lg" data-testid="managed-work-schedule">
              <div class="case-due" data-testid="work-due">
                <span class="text-body-2" :class="{ 'text-error font-weight-medium': dueOverdue }"><v-icon size="15">mdi-calendar-clock</v-icon> {{ $t('iw_due') }}: {{ workDue.due_at ? formatDateTime(workDue.due_at) : $t('iw_due_none') }}</span>
                <v-chip v-if="dueSuggested" size="x-small" color="primary" variant="tonal" prepend-icon="mdi-creation-outline" data-testid="work-due-ai">{{ $t('iw_due_ai') }}</v-chip>
                <v-btn v-if="canChangeDue && !editingDue" size="x-small" variant="text" color="primary" prepend-icon="mdi-pencil-outline" :disabled="saving"
                  data-testid="work-due-edit" @click="editingDue = true">{{ $t(workDue.due_at ? 'iw_due_change' : 'iw_due_set') }}</v-btn>
              </div>
              <p v-if="dueSuggested && workDue.due_reason && !editingDue" class="case-due-reason" data-testid="work-due-reason">{{ $t('iw_due_ai_reason', { reason: workDue.due_reason }) }}</p>
              <WorkDueEditor v-if="editingDue" ref="dueEditor" class="mt-3" :tenant-id="tenantId" :work-id="item.id" :version="managed.version" :due-at="workDue.due_at"
                :due-source="workDue.due_source" :reason="workDue.due_reason" :editable="canChangeDue" @saved="dueSaved" @cancel="editingDue = false" />
              <div v-if="managed.version" class="d-flex flex-wrap ga-x-5 ga-y-2 text-body-2 mt-2">
                <span><v-icon size="15">mdi-timer-outline</v-icon> Dự kiến: {{ managed.eta ? formatDateTime(managed.eta) : 'Chưa cập nhật' }}</span>
                <span><v-icon size="15">mdi-bell-outline</v-icon> Nhắc tiếp: {{ managed.next_reminder_at ? formatDateTime(managed.next_reminder_at) : 'Không có lịch' }}</span>
                <span><v-icon size="15">mdi-send-outline</v-icon> Gửi qua: {{ assignmentDeliveryLabel }}</span>
                <span data-testid="managed-work-reminder-channel-summary"><v-icon size="15">mdi-bell-cog-outline</v-icon> Kênh nhắc {{ savedReminderChannelLabel }}</span>
              </div>
              <ul v-if="reminders.length" class="text-caption mt-2 pl-4">
                <li v-for="delivery in reminders" :key="delivery.id">
                  <span v-if="delivery.attachment_name">{{ delivery.attachment_name }} · </span><span v-else-if="delivery.kind">{{ reminderKindLabels[delivery.kind] || delivery.kind }} · </span>{{ reminderStatusLabels[delivery.status] || delivery.status }} · {{ formatDateTime(delivery.sent_at || delivery.attempted_at || delivery.created_at) }}
                </li>
              </ul>
            </v-sheet>

            <v-sheet
              v-if="item.channel_name || item.source_group_name || item.zalo_group_id || (canOpenSource && (item.conversation_id || item.opened_session_id))"
              class="case-info-card pa-3 mb-3 rounded-lg"
              data-testid="case-source"
            >
              <div v-if="item.channel_name" class="case-source-row">
                <v-icon size="15" class="case-source-icon">mdi-broadcast</v-icon>
                <span class="case-source-label">{{ $t('cc_channel') }}:</span>
                <ChannelLabel class="case-source-value" :channel-id="item.channel_id" :name="item.channel_name" />
              </div>
              <div v-if="item.source_group_name || item.zalo_group_id" class="case-source-row">
                <v-icon size="15" class="case-source-icon">mdi-account-group-outline</v-icon>
                <span class="case-source-label">{{ $t('cc_source_group') }}:</span>
                <span class="case-source-value">{{ item.source_group_name || item.zalo_group_id }}</span>
              </div>
              <div v-if="canOpenSource && (item.conversation_id || item.opened_session_id)" class="mt-2">
                <v-btn
                  v-if="item.conversation_id"
                  variant="tonal"
                  color="primary"
                  size="x-small"
                  prepend-icon="mdi-message-text-outline"
                  data-testid="case-open-conversation"
                  @click="$emit('open-conversation', item)"
                >{{ $t('cc_view_conversation') }}</v-btn>
                <v-btn
                  v-else-if="item.opened_session_id"
                  variant="tonal"
                  color="primary"
                  size="x-small"
                  prepend-icon="mdi-forum-outline"
                  data-testid="case-open-session"
                  @click="$emit('open-session', item.opened_session_id)"
                >{{ $t('cc_view_session') }}</v-btn>
              </div>
            </v-sheet>

            <div class="case-section-heading mb-1">{{ $t(internalWork ? 'iw_detail' : 'cc_detail') }}</div>
            <div v-if="relatedWork" class="case-related mb-2" data-testid="case-related">
              <span>{{ $t('iw_related') }}</span>
              <RelatedWorkLink :tenant-id="tenantId" :related="relatedWork" @open="openRelated" @failed="notify($event, 'error')" />
              <span v-if="relatedWork.title" class="case-related-title" :title="relatedWork.title">{{ relatedWork.title }}</span>
            </div>
            <MessageText v-if="displayDetail || !relatedWork" class="mb-3 pre-wrap text-body-2 case-detail-body" :text="displayDetail || '—'" :mentions="mentions.detail" />

            <template v-if="displayEvidence">
              <div class="case-section-heading mb-1">{{ $t(internalWork ? 'iw_evidence' : 'cc_evidence') }}</div>
              <v-sheet class="case-quote-card px-3 py-2 mb-3 pre-wrap text-body-2"><MessageText :text="`“${displayEvidence}”`" :mentions="mentions.evidence" /></v-sheet>
            </template>
            <template v-if="internalWork && (workAttachments.length || attachmentsUnavailable)">
              <div class="text-subtitle-2 mb-1">{{ $t('iw_attachments') }}</div>
              <div v-if="attachmentsUnavailable" class="text-body-2 text-error mb-3" role="alert">{{ $t('iw_attachments_unavailable') }}</div>
              <div v-else class="d-flex flex-wrap ga-2 mb-3" data-testid="internal-work-attachments">
                <div
                  v-for="attachment in workAttachments"
                  :key="attachment.id"
                  :id="`work-attachment-${attachment.id}`"
                  class="work-attachment rounded border pa-2"
                  :class="{ 'work-attachment--selected': attachment.id === requestedAttachmentId }"
                  :aria-current="attachment.id === requestedAttachmentId ? 'true' : undefined"
                  :data-testid="`work-attachment-${attachment.id}`"
                >
                  <template v-if="attachment.type === 'image'">
                    <a
                      v-if="activeWorkAttachmentId === attachment.id && activeWorkAttachmentUrl"
                      :href="activeWorkAttachmentUrl"
                      target="_blank"
                      rel="noopener noreferrer"
                      :aria-label="$t('cc_image_full_size')"
                      data-testid="work-attachment-preview"
                    >
                      <img :src="activeWorkAttachmentUrl" :alt="attachment.name || $t('iw_image_attachment')" />
                    </a>
                    <v-btn
                      v-else
                      variant="outlined"
                      size="small"
                      block
                      prepend-icon="mdi-image-search-outline"
                      :loading="workAttachmentLoadingId === attachment.id"
                      :aria-label="$t('iw_view_attachment', { name: attachment.name || $t('iw_image_attachment') })"
                      data-testid="work-attachment-open"
                      @click="openWorkAttachment(attachment)"
                    >{{ attachment.name || $t('iw_image_attachment') }}</v-btn>
                  </template>
                  <v-btn
                    v-else
                    variant="outlined"
                    size="small"
                    block
                    :prepend-icon="attachment.type === 'video' ? 'mdi-video-outline' : 'mdi-download'"
                    :loading="workAttachmentLoadingId === attachment.id"
                    :aria-label="$t('iw_download_attachment', { name: attachment.name || $t(attachment.type === 'video' ? 'iw_video_attachment' : 'iw_file_attachment') })"
                    data-testid="work-attachment-download"
                    @click="openWorkAttachment(attachment)"
                  >{{ attachment.name || $t(attachment.type === 'video' ? 'iw_video_attachment' : 'iw_file_attachment') }}</v-btn>
                  <div v-if="workAttachmentErrorId === attachment.id" class="text-error text-caption mt-1" role="status">
                    {{ $t('attachment_download_failed') }}
                  </div>
                </div>
              </div>
            </template>
            <template v-if="!internalWork && images.length">
              <div class="text-subtitle-2 mb-1">{{ $t('cc_images') }}</div>
              <div class="d-flex flex-wrap ga-2 mb-3">
                <div v-for="im in images" :key="im.image_id || im.url" class="image-link">
                  <template v-if="im.image_id">
                    <a
                      v-if="activeImageId === im.image_id && activeImageUrl"
                      :href="activeImageUrl"
                      :aria-label="$t('cc_image_full_size')"
                      target="_blank"
                      rel="noopener noreferrer"
                      data-testid="case-image-preview"
                    >
                      <v-img :src="activeImageUrl" :alt="im.description || $t('cc_images')" width="120" height="120" class="rounded border" />
                      <span class="text-caption">{{ $t('cc_image_full_size') }}</span>
                    </a>
                    <v-btn
                      v-else
                      variant="outlined"
                      size="small"
                      block
                      prepend-icon="mdi-image-search-outline"
                      :loading="imageLoadingId === im.image_id"
                      :aria-describedby="im.description ? 'case-image-description-' + im.image_id : undefined"
                      data-testid="case-image-show"
                      @click="loadCaseImage(im)"
                    >{{ imageErrorId === im.image_id ? $t('crm_order_tracking_retry') : $t('cc_view_image') }}</v-btn>
                    <div v-if="imageErrorId === im.image_id" class="text-error image-error" role="alert">{{ $t('cc_image_unavailable') }}</div>
                  </template>
                  <a v-else-if="im.url" :href="im.url" target="_blank" rel="noopener noreferrer" :title="im.description || ''">
                    <v-img :src="im.url" :alt="im.description || $t('cc_images')" width="120" height="120" cover class="rounded border" />
                  </a>
                  <div v-if="im.description" :id="im.image_id ? 'case-image-description-' + im.image_id : undefined" class="image-desc">{{ im.description }}</div>
                </div>
              </div>
            </template>
            <template v-if="!internalWork">
              <div class="case-section-heading mb-1">{{ $t('cc_alert_history') }}</div>
              <div v-if="alertsUnavailable" class="text-body-2 text-error mb-3" role="alert">
                {{ $t('cc_alert_unavailable') }}
              </div>
              <div v-else-if="alerts.length === 0" class="text-body-2 text-medium-emphasis mb-3" data-testid="case-alert-none">
                {{ $t('cc_alert_none') }}
              </div>
              <template v-else>
                <v-sheet
                  v-for="(alert, index) in alerts"
                  :key="`${alert.created_at}-${index}`"
                  class="pa-2 mb-2 rounded-lg border"
                  :data-testid="`case-alert-${alert.status}`"
                >
                  <div class="d-flex align-center ga-2">
                    <v-chip size="x-small" variant="tonal" :color="alert.status === 'sent' ? 'success' : alert.status === 'unconfirmed' ? 'warning' : 'error'">
                      {{ $t(alert.status === 'sent' ? 'cc_alert_sent' : alert.status === 'unconfirmed' ? 'cc_alert_unconfirmed' : 'cc_alert_failed') }}
                    </v-chip>
                    <span class="text-body-2">{{ alert.group_name || alert.zalo_group_id || alert.group_id || $t(alert.kind === 'tagged_staff' ? 'cc_alert_tagged_staff' : alert.kind === 'fallback_staff' ? 'cc_alert_staff' : 'cc_alert_group_unknown') }}</span>
                    <v-spacer />
                    <span class="text-caption text-medium-emphasis">{{ formatDateTime(alert.created_at) }}</span>
                  </div>
                  <div v-if="alert.kind === 'fallback' || alert.kind === 'fallback_staff'" class="text-caption text-medium-emphasis">{{ $t('cc_alert_fallback') }}</div>
                  <div v-if="alert.error" class="text-caption text-error mt-1">{{ $t(`cc_alert_error_${alert.error}`, $t('cc_alert_error_delivery_failed')) }}</div>
                </v-sheet>
              </template>
            </template>

            <div class="case-section-heading mb-2">{{ $t(internalWork ? 'iw_history' : 'cc_history') }}</div>
            <div class="case-timeline mb-2">
              <div v-for="e in events" :key="e.id" class="case-event-row" :data-testid="`case-event-${e.kind}`">
                <v-icon size="16" class="case-event-icon" color="medium-emphasis">{{ caseEventIcon(e.kind) }}</v-icon>
                <div class="case-event-content">
                  <div class="case-event-meta">
                    <span class="font-weight-medium">{{ eventKindLabel(e) }}</span>
                    <span> · {{ actorLabel(e) }} · </span>
                    <span class="case-meta-inline" :title="formatDateTime(e.created_at)">
                      <v-icon size="12">mdi-clock-outline</v-icon>
                      <span class="tabular-nums">{{ formatTimeOnly(e.created_at) }}</span>
                      <v-icon size="12" class="ml-1">mdi-calendar-outline</v-icon>
                      <span class="tabular-nums">{{ formatDateOnly(e.created_at) }}</span>
                    </span>
                  </div>
                  <MessageText v-if="eventDisplayText(e)" class="pre-wrap text-body-2 case-event-text" :text="eventDisplayText(e)" :mentions="mentions[e.id]" />
                </div>
              </div>
            </div>
          </v-col>

          <v-col cols="12" md="5" class="case-dialog-fields">
            <v-select v-model="form.status" :items="statusOptions" :disabled="managed.version > 0 && managed.can_progress === false" :label="$t('cm_status')" variant="outlined" density="compact" class="mb-2" hide-details data-testid="case-status" />
            <div v-if="!internalWork" ref="complaintDueAtField">
              <v-text-field v-model="form.complaintDueAt" type="datetime-local"
                :label="$t('cc_due_at')" :hint="$t('cc_due_at_hint')" persistent-hint clearable
                variant="outlined" density="compact" class="mb-2" data-testid="complaint-due-at" />
            </div>
            <template v-if="managed.version">
              <v-text-field v-if="managed.can_progress" v-model="managedEta" type="datetime-local" label="Dự kiến hoàn thành" variant="outlined" density="compact" class="mb-2" />
              <template v-if="canManageReminder">
                <v-text-field v-model="managedReminderAt" type="datetime-local" label="Đặt lại lịch nhắc" variant="outlined" density="compact" hide-details />
                <v-select v-model="managedReminderEvery" :items="reminderIntervals" label="Chu kỳ nhắc" density="compact" variant="outlined" hide-details class="mt-2" />
                <ChannelSelect v-model="managedReminderChannelId" :items="reminderChannelOptions" label="Nhắc nhân viên qua" density="compact"
                  variant="outlined" :loading="!reminderChannels && !reminderChannelLoadFailed" :disabled="saving || !reminderChannels"
                  :error-messages="reminderChannelLoadFailed ? ['Không tải được kênh nhắc.'] : []" hide-details="auto" class="mt-2" data-testid="managed-work-reminder-channel" />
                <div class="d-flex flex-wrap ga-1 my-2">
                  <v-btn v-if="reminderChannelChanged" :disabled="saving || !canSaveReminderChannel" size="small" variant="tonal"
                    data-testid="managed-work-save-reminder-channel" @click="saveManagedReminder('channel')">Lưu kênh nhắc</v-btn>
                  <v-btn :disabled="!managedReminderAt || saving || (reminderChannelChanged && !canSaveReminderChannel)" size="small" variant="tonal" @click="saveManagedReminder('schedule')">Lưu lịch</v-btn>
                  <v-btn :disabled="saving || (reminderChannelChanged && !canSaveReminderChannel)" size="small" variant="text" @click="saveManagedReminder('now')">Nhắc ngay</v-btn>
                  <v-btn :disabled="!managed.next_reminder_at || saving" size="small" variant="text" @click="saveManagedReminder('pause')">Dừng nhắc</v-btn>
                </div>
              </template>
            </template>
            <v-row v-if="!internalWork" dense class="mb-2">
              <v-col cols="6"><v-select v-model="form.severity" :items="severityOptions" :label="$t('cc_severity')" variant="outlined" density="compact" hide-details /></v-col>
              <v-col cols="6"><v-select v-model="form.type" :items="typeOptions" :label="$t('cc_type')" variant="outlined" density="compact" hide-details /></v-col>
            </v-row>
            <v-select
              v-if="!internalWork && streamOptions.length > 1"
              v-model="form.stream"
              :items="streamOptions"
              :label="$t('cc_stream')"
              :hint="$t('cc_stream_hint')"
              persistent-hint
              variant="outlined"
              density="compact"
              class="mb-2"
              data-testid="case-stream"
            />
            <v-autocomplete
              v-if="internalWork && canManageAssignees && !managed.version"
              v-model="form.whitelistAssignee"
              v-model:search="assigneeSearch"
              :items="whitelistAssigneeOptions"
              item-title="title"
              item-value="value"
              return-object
              :custom-filter="filterWhitelistAssignee"
              :label="$t('cc_assignee')"
              :no-data-text="$t('iw_no_mapped_whitelist_assignees')"
              :hint="whitelistAssignees.length === 0 ? $t('iw_no_mapped_whitelist_assignees_hint') : undefined"
              :persistent-hint="whitelistAssignees.length === 0"
              :menu-props="{ minWidth: 300, maxWidth: 420, maxHeight: 320 }"
              variant="outlined"
              density="compact"
              clearable
              clear-on-select
              :class="['mb-2', 'case-assignee-field', { 'case-assignee-field--searching': Boolean(assigneeSearch.trim()) }]"
              :hide-details="whitelistAssignees.length > 0"
              data-testid="case-assignee"
            >
              <template #selection="{ item: sel }">
                <div class="d-flex align-center ga-2 text-truncate case-assignee-selection">
                  <IdentityAvatar :name="sel.name" :src="sel.avatar" size="22" />
                  <span class="text-truncate">{{ sel.title }}</span>
                </div>
              </template>
              <template #item="{ props: itemProps, item: listItem }">
                <v-list-item v-bind="itemProps" :title="undefined" density="comfortable">
                  <template #prepend>
                    <IdentityAvatar :name="listItem.name" :src="listItem.avatar" size="28" class="mr-3" />
                  </template>
                  <v-list-item-title class="d-flex align-center ga-2 text-body-2 font-weight-medium">
                    <span class="text-truncate">{{ listItem.name }}</span>
                    <v-chip v-if="listItem.legacy" size="x-small" color="warning" variant="tonal" class="flex-shrink-0">
                      {{ $t('iw_assignee_unmapped_current') }}
                    </v-chip>
                  </v-list-item-title>
                  <v-list-item-subtitle v-if="listItem.subtitle && !listItem.legacy" class="text-caption">{{ listItem.subtitle }}</v-list-item-subtitle>
                  <template v-if="form.whitelistAssignee?.value === listItem.value" #append>
                    <v-icon size="18" color="teal">mdi-check</v-icon>
                  </template>
                </v-list-item>
              </template>
            </v-autocomplete>
            <v-combobox
              v-else-if="!internalWork"
              v-model="form.assignee"
              :items="userOptions"
              item-title="title"
              item-value="value"
              :label="$t('cc_assignee')"
              variant="outlined"
              density="compact"
              clearable
              class="mb-2"
              hide-details
              data-testid="case-assignee"
            >
              <template v-if="assigneeUser" #prepend-inner>
                <IdentityAvatar :name="assigneeUser.name" :src="assigneeUser.avatar" size="24" class="mr-1" />
              </template>
              <template #item="{ props: row, item: user }"><UserListItem v-bind="row" :user="user" /></template>
            </v-combobox>
            <v-sheet v-else class="case-info-card pa-3 mb-2 rounded-lg" data-testid="case-assignee-readonly">
              <div class="text-caption text-medium-emphasis">{{ $t('cc_assignee') }}</div>
              <div class="d-flex align-center ga-2 mt-1">
                <IdentityAvatar v-if="item.assignee_avatar || item.assignee_name" :name="item.assignee_name" :src="item.assignee_avatar" size="24" />
                <div class="text-body-2 font-weight-medium">{{ item.assignee_name || '—' }}</div>
              </div>
            </v-sheet>
            <div v-if="internalWork && canManageAssignees && item.assignee_zalo_id" class="text-caption text-medium-emphasis mb-2" data-testid="case-assignee-zalo-id">
              Zalo ID: {{ item.assignee_zalo_id }}
            </div>
            <v-textarea
              v-if="!internalWork"
              v-model="form.customer_update"
              :label="$t('cc_customer_update')"
              :hint="$t('cc_customer_update_hint')"
              persistent-hint
              rows="3"
              auto-grow
              variant="outlined"
              density="compact"
              class="mb-3"
              data-testid="case-customer-update"
            />
            <v-textarea v-if="!managed.version" v-model="form.resolution" :label="$t(internalWork ? 'iw_resolution' : 'cc_resolution')" rows="2" auto-grow variant="outlined" density="compact" class="mb-2" hide-details />
            <v-textarea v-model="form.note" :label="$t('cc_note')" rows="2" auto-grow variant="outlined" density="compact" hide-details />
          </v-col>
        </v-row>
      </v-card-text>
      <v-card-actions>
        <v-btn
          v-if="canDelete"
          color="error"
          variant="text"
          prepend-icon="mdi-delete-outline"
          :disabled="saving || deleting"
          data-testid="case-delete"
          @click="deleteError = false; confirmDelete = true"
        >{{ $t('cc_delete') }}</v-btn>
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">{{ $t('cm_close') }}</v-btn>
        <v-btn color="primary" variant="flat" :loading="saving" :disabled="managed.version > 0 && managed.can_progress === false" data-testid="case-save" @click="save">{{ $t('cc_save') }}</v-btn>
      </v-card-actions>
    </v-card>
    <v-card v-else class="pa-8 text-center"><v-progress-circular indeterminate /></v-card>
    <v-dialog
      v-model="confirmDelete"
      :persistent="deleting"
      :aria-label="$t('cc_delete')"
      max-width="440"
    >
      <v-card v-if="item">
        <v-card-title>{{ $t('cc_delete') }}</v-card-title>
        <v-card-text>
          <p class="font-weight-medium mb-2 text-break">{{ item.title }}</p>
          <p>{{ $t(internalWork ? 'iw_delete_confirm' : 'cc_delete_confirm') }}</p>
          <v-alert v-if="deleteError" type="error" density="compact" variant="tonal" class="mt-3" role="alert">
            {{ $t('cc_delete_failed') }}
          </v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn autofocus :disabled="deleting" @click="confirmDelete = false">{{ $t('cancel') }}</v-btn>
          <v-btn color="error" variant="flat" :loading="deleting" data-testid="case-delete-confirm" @click="deleteCase">
            {{ $t('cc_delete') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
    <v-snackbar v-model="snack" :color="snackColor" timeout="2500">{{ snackText }}</v-snackbar>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { isAxiosError } from 'axios'
import api from '../../api'
import ChannelLabel from '../channels/ChannelLabel.vue'
import ChannelSelect from '../channels/ChannelSelect.vue'
import IdentityAvatar from '../channels/IdentityAvatar.vue'
import MessageText from '../channels/MessageText.vue'
import UserListItem, { type UserOption } from '../users/UserListItem.vue'
import {
  type CaseAlert, type CaseEvent, type CaseStream, type CustomerCase, type InternalWorkAssigneeOption, caseEventIcon, caseStatusColor, caseStatuses, caseTypes,
  formatCaseDuration, formatDateOnly, formatTimeOnly, isLineRedundantInRefs, issueTypeLabelKey, matchesFoldedSearch, mergeCaseImages, normalizeComparableText, parseCaseImages, severityColor, streamName,
  buildSystemUserOptions, dateTimeInputValue, isCaseOverdue, inheritedReminderChannelLabel, managedReminderChannelLabel, type ManagedReminderChannel,
  workSourceColor, workSourceIcon, workSourceText,
} from './labels'
import RelatedWorkLink from './RelatedWorkLink.vue'
import WorkDueEditor from './WorkDueEditor.vue'
import { splitRelatedWork } from './related-work'
import type { MessageMention } from '../../utils/mentions'

const props = withDefaults(defineProps<{
  modelValue: boolean
  tenantId: string
  caseId: string
  caseKind?: 'complaint' | 'internal_work'
  canManageAssignees?: boolean
  canDelete?: boolean
  managedVersion?: number
  canOpenSource?: boolean
  deletedSessionId?: string
  requestedAttachmentId?: string
}>(), { canOpenSource: true })
const emit = defineEmits<{
  (e: 'update:modelValue', v: boolean): void
  (e: 'saved', c: CustomerCase): void
  (e: 'deleted', id: string): void
  (e: 'open-session', id: string): void
  (e: 'open-conversation', c: CustomerCase): void
  (e: 'open-related', c: CustomerCase): void
}>()

const { t } = useI18n()
const item = ref<CustomerCase | null>(null)
const events = ref<CaseEvent[]>([])
/** The people tagged in `detail`, in `evidence` and in each event, by its ID. */
const mentions = ref<Record<string, MessageMention[]>>({})
const streams = ref<CaseStream[]>([])
const alerts = ref<CaseAlert[]>([])
const alertsUnavailable = ref(false)
const users = ref<{ user_id: string; name: string; email: string; avatar?: string }[]>([])
const whitelistAssignees = ref<InternalWorkAssigneeOption[]>([])
const assigneeSearch = ref('')
const initialWhitelistKey = ref('')
const saving = ref(false)
const confirmDelete = ref(false)
const deleting = ref(false)
const deleteError = ref(false)
const snack = ref(false)
const snackText = ref('')
const snackColor = ref('success')
const activeImageId = ref('')
const activeImageUrl = ref('')
const imageLoadingId = ref('')
const imageErrorId = ref('')
let imageRequest: AbortController | undefined
type WorkAttachment = { id: string; type: 'image' | 'video' | 'file'; name?: string }
const workAttachments = ref<WorkAttachment[]>([])
const attachmentsUnavailable = ref(false)
const activeWorkAttachmentId = ref('')
const activeWorkAttachmentUrl = ref('')
const workAttachmentLoadingId = ref('')
const workAttachmentErrorId = ref('')
type ManagedWorkDetail = {
  version: number
  can_manage?: boolean
  can_progress?: boolean
  due_at?: string | null
  due_source?: CustomerCase['due_source']
  due_reason?: string
  eta?: string | null
  next_reminder_at?: string | null
  delivery_group_id?: string
  delivery_group_name?: string
  assignment_channel_id?: string
  reminder_channel_id?: string
}
const managed = ref<ManagedWorkDetail>({ version: 0 })
type ManagedReminderReceipt = { id: string; status: string; kind?: string; attachment_name?: string; sent_at?: string; attempted_at?: string; created_at: string }
const reminders = ref<ManagedReminderReceipt[]>([])
const managedEta = ref('')
const managedReminderAt = ref('')
const managedReminderEvery = ref(0)
const managedReminderChannelId = ref('')
const reminderChannels = ref<ManagedReminderChannel[] | null>(null)
const reminderChannelLoadFailed = ref(false)
const canManageReminder = computed(() => !!managed.value.can_manage && (item.value?.status === 'open' || item.value?.status === 'in_progress'))
// Assigned work carries its due time in managed, work a bot recorded in the case.
const workDue = computed<Pick<CustomerCase, 'due_at' | 'due_source' | 'due_reason'>>(() => managed.value.version ? managed.value : item.value || {})
const workOpen = computed(() => item.value?.status === 'open' || item.value?.status === 'in_progress')
const dueOverdue = computed(() => Boolean(item.value) && isCaseOverdue({ status: item.value!.status, due_at: workDue.value.due_at }, true))
const dueSuggested = computed(() => Boolean(workDue.value.due_at) && workDue.value.due_source === 'ai')
// Whoever may open recorded work may change it: its assignee, the owner, admins.
const canChangeDue = computed(() => internalWork.value && workOpen.value && (!managed.value.version || !!managed.value.can_manage))
const editingDue = ref(false)
const dueEditor = ref<InstanceType<typeof WorkDueEditor>>()
const assignmentChannel = computed(() => reminderChannels.value?.find(channel => channel.id === managed.value.assignment_channel_id))
const assignmentDeliveryLabel = computed(() => {
  if (managed.value.delivery_group_id) return managed.value.delivery_group_name || 'Nhóm nội bộ có tag'
  return assignmentChannel.value ? `Nhắn riêng · ${managedReminderChannelLabel(assignmentChannel.value)}` : 'Nhắn riêng'
})
const inheritedChannelLabel = computed(() => assignmentChannel.value
  ? `${inheritedReminderChannelLabel} · ${managedReminderChannelLabel(assignmentChannel.value)}`
  : inheritedReminderChannelLabel)
const savedReminderChannelId = computed(() => managed.value.reminder_channel_id || '')
const savedReminderChannelLabel = computed(() => {
  if (!savedReminderChannelId.value) return inheritedChannelLabel.value
  const channel = reminderChannels.value?.find(option => option.id === savedReminderChannelId.value)
  if (channel) return managedReminderChannelLabel(channel)
  return reminderChannels.value ? 'Kênh đã chọn hiện không khả dụng' : 'Kênh riêng đã chọn'
})
const reminderChannelOptions = computed(() => {
  const options = (reminderChannels.value || []).map(channel => ({ title: managedReminderChannelLabel(channel), value: channel.id, channel_type: channel.channel_type as string }))
  if (savedReminderChannelId.value && !options.some(option => option.value === savedReminderChannelId.value)) {
    options.push({ title: savedReminderChannelLabel.value, value: savedReminderChannelId.value, channel_type: '' })
  }
  return [{ title: inheritedChannelLabel.value, value: '' }, ...options]
})
const reminderChannelChanged = computed(() => managedReminderChannelId.value !== savedReminderChannelId.value)
const canSaveReminderChannel = computed(() => reminderChannels.value !== null &&
  (!managedReminderChannelId.value || reminderChannels.value.some(channel => channel.id === managedReminderChannelId.value)))
const reminderIntervals = [{ title: 'Một lần', value: 0 }, { title: 'Mỗi ngày', value: 1440 }, { title: 'Mỗi tuần', value: 10080 }]
const reminderStatusLabels: Record<string, string> = {
  sent: 'Đã gửi', pending: 'Đang chờ', sending: 'Đang gửi', failed: 'Gửi lỗi', unconfirmed: 'Chưa xác nhận', skipped: 'Đã bỏ qua',
}
const reminderKindLabels: Record<string, string> = { message: 'Tin nhắn', mention: 'Tag nhóm', image: 'Ảnh', file: 'Tệp', pdf: 'PDF' }
let workAttachmentRequest: AbortController | undefined
let handledAttachmentKey = ''
const internalWork = computed(() => props.caseKind === 'internal_work' || item.value?.case_kind === 'internal_work')
const canOpenSource = computed(() => props.canOpenSource !== false)
const caseEndpoint = computed(() => `/tenants/${props.tenantId}/${internalWork.value ? 'internal-work' : 'customer-cases'}`)
const isGroupCase = computed(() => Boolean(item.value?.zalo_group_id || item.value?.subject_type === 'group'))
const primaryParty = computed(() => {
  const c = item.value
  if (!c) return ''
  const customer = (c.customer_name || '').trim()
  const group = (c.source_group_name || '').trim()
  const reporter = (c.reporter_name || '').trim()
  if (internalWork.value && customer && customer === group && reporter) return reporter
  return customer || reporter || c.subject_id || '—'
})
const showDistinctReporter = computed(() => {
  const reporter = (item.value?.reporter_name || '').trim()
  return Boolean(reporter && reporter !== primaryParty.value)
})
const detailParts = computed(() => internalWork.value
  ? splitRelatedWork(item.value?.detail)
  : { related: null, rest: (item.value?.detail || '').trim() })
const relatedWork = computed(() => detailParts.value.related)
const displayDetail = computed(() => {
  const c = item.value
  if (!c) return ''
  const raw = detailParts.value.rest
  if (!raw || !internalWork.value) return raw
  const lines = raw.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
  const titleNorm = normalizeComparableText(c.title)
  const deduped: string[] = []
  for (let i = 0; i < lines.length; i++) {
    const norm = normalizeComparableText(lines[i])
    if (i === 0 && lines.length > 1 && norm === titleNorm) continue
    if (deduped.length > 0 && normalizeComparableText(deduped[deduped.length - 1]) === norm) continue
    deduped.push(lines[i])
  }
  return deduped.join('\n') || raw
})
const displayEvidence = computed(() => {
  const c = item.value
  if (!c) return ''
  const raw = (c.evidence || '').trim()
  if (!raw) return ''
  if (!internalWork.value) return raw
  if (isLineRedundantInRefs(raw, [c.title, displayDetail.value])) {
    return ''
  }
  return raw
})

const LEGACY_ASSIGNEE_VALUE = '__legacy__'
type WhitelistAssigneePickerItem = {
  title: string
  value: string
  name: string
  avatar: string
  subtitle: string
  userName: string
  userEmail: string
  zaloUserId: string
  legacy?: boolean
}
const form = reactive({
  status: '', severity: '', type: '', stream: '',
  complaintDueAt: null as string | null,
  assignee: null as UserOption | string | null,
  whitelistAssignee: null as WhitelistAssigneePickerItem | null,
  customer_update: '', resolution: '', note: '',
})
const complaintDueAtField = ref<HTMLElement | null>(null)

const images = computed(() => mergeCaseImages(
  parseCaseImages(item.value?.images),
  ...events.value.map(event => parseCaseImages(event.images)),
))
const statusOptions = computed(() => caseStatuses.map(s => ({ title: t(`cc_status_${s}`), value: s })))
const severityOptions = computed(() => ['high', 'medium', 'low'].map(s => ({ title: t(`cm_severity_${s}`), value: s })))
const typeOptions = computed(() => caseTypes.map(v => ({ title: t(issueTypeLabelKey(v)), value: v })))
// The case's current stream stays pickable even if it was removed from the
// channel settings.
const streamOptions = computed(() => {
  const list = streams.value.map(s => ({ title: s.name, value: s.key }))
  const cur = item.value?.stream
  if (cur && !list.some(o => o.value === cur)) list.push({ title: cur, value: cur })
  return [{ title: t('cc_stream_none'), value: '' }, ...list]
})
const userOptions = computed<UserOption[]>(() => buildSystemUserOptions(users.value))
// Nobody when the name was typed in and is not an account.
const assigneeUser = computed(() => {
  const chosen = form.assignee
  return chosen && typeof chosen === 'object' ? userOptions.value.find(user => user.value === chosen.value) : undefined
})

function resolveMatchedWhitelistOption(c: CustomerCase): InternalWorkAssigneeOption | null {
  if (!c.assignee_id) return null
  const list = whitelistAssignees.value.filter(o => o.user_id === c.assignee_id)
  if (c.assignee_whitelist_id) {
    const exact = list.find(o => o.whitelist_id === c.assignee_whitelist_id)
    if (exact) return exact
  }
  if (c.assignee_zalo_id) {
    const byZalo = list.filter(o => o.zalo_user_id === c.assignee_zalo_id)
    if (byZalo.length) return byZalo.find(o => o.channel_id === c.channel_id) || byZalo[0]
  }
  return list.find(o => o.channel_id === c.channel_id) || list[0] || null
}

const whitelistAssigneeOptions = computed<WhitelistAssigneePickerItem[]>(() => {
  const nameCounts = new Map<string, number>()
  for (const opt of whitelistAssignees.value) {
    nameCounts.set(opt.name, (nameCounts.get(opt.name) || 0) + 1)
  }
  const items: WhitelistAssigneePickerItem[] = whitelistAssignees.value.map(opt => {
    const duplicate = (nameCounts.get(opt.name) || 0) > 1
    const title = duplicate && opt.channel_name ? `${opt.name} (${opt.channel_name})` : opt.name
    const systemLabel = opt.user_name && opt.user_email && opt.user_name !== opt.name
      ? `${opt.user_name} · ${opt.user_email}`
      : (opt.user_email || opt.user_name || '')
    const subtitle = [systemLabel, opt.channel_name].filter(Boolean).join(' · ')
    return {
      title,
      value: opt.whitelist_id,
      name: opt.name,
      avatar: opt.avatar || '',
      subtitle,
      userName: opt.user_name || '',
      userEmail: opt.user_email || '',
      zaloUserId: opt.zalo_user_id || '',
    }
  })
  const c = item.value
  if (c && internalWork.value && !resolveMatchedWhitelistOption(c) && (c.assignee_name || c.assignee_id || c.assignee_zalo_id)) {
    const legacyLabel = c.assignee_name || c.assignee_id || c.assignee_zalo_id || ''
    items.push({
      title: legacyLabel,
      value: LEGACY_ASSIGNEE_VALUE,
      name: legacyLabel,
      avatar: c.assignee_avatar || '',
      subtitle: t('iw_assignee_unmapped_current'),
      userName: '',
      userEmail: '',
      zaloUserId: c.assignee_zalo_id || '',
      legacy: true,
    })
  }
  return items
})

function filterWhitelistAssignee(_value: string, queryText: string, item?: { raw?: WhitelistAssigneePickerItem }): boolean {
  const raw = item?.raw ?? (item as unknown as WhitelistAssigneePickerItem | undefined)
  if (!raw) return false
  return matchesFoldedSearch(queryText, [raw.title, raw.name, raw.userName, raw.userEmail, raw.zaloUserId, raw.subtitle])
}

function syncWhitelistAssigneeSelection(c: CustomerCase) {
  const matched = resolveMatchedWhitelistOption(c)
  if (matched) {
    initialWhitelistKey.value = matched.whitelist_id
    form.whitelistAssignee = whitelistAssigneeOptions.value.find(o => o.value === matched.whitelist_id) || null
    return
  }
  if (c.assignee_name || c.assignee_id || c.assignee_zalo_id) {
    initialWhitelistKey.value = LEGACY_ASSIGNEE_VALUE
    form.whitelistAssignee = whitelistAssigneeOptions.value.find(o => o.value === LEGACY_ASSIGNEE_VALUE) || null
    return
  }
  initialWhitelistKey.value = ''
  form.whitelistAssignee = null
}

function fill(c: CustomerCase) {
  item.value = c
  form.status = c.status
  form.severity = c.severity
  form.type = c.type
  form.stream = c.stream || ''
  form.complaintDueAt = dateTimeInputValue(c.complaint_due_at)
  form.assignee = c.assignee_name ? { title: c.assignee_name, name: c.assignee_name, value: c.assignee_id } : null
  syncWhitelistAssigneeSelection(c)
  form.customer_update = c.customer_update || ''
  form.resolution = c.resolution || ''
  form.note = ''
}

// Only the latest load fills the dialog: a slower earlier one (another
// case, or the same case opened again) must not overwrite it.
let loadSeq = 0

function clearCaseImage() {
  imageRequest?.abort()
  imageRequest = undefined
  if (activeImageUrl.value) URL.revokeObjectURL(activeImageUrl.value)
  activeImageId.value = ''
  activeImageUrl.value = ''
  imageLoadingId.value = ''
  imageErrorId.value = ''
}

function clearWorkAttachment() {
  workAttachmentRequest?.abort()
  workAttachmentRequest = undefined
  if (activeWorkAttachmentUrl.value) URL.revokeObjectURL(activeWorkAttachmentUrl.value)
  activeWorkAttachmentId.value = ''
  activeWorkAttachmentUrl.value = ''
  workAttachmentLoadingId.value = ''
  workAttachmentErrorId.value = ''
}

function workAttachmentURL(attachmentId: string): string {
  return `/tenants/${encodeURIComponent(props.tenantId)}/internal-work/${encodeURIComponent(props.caseId)}/attachments/${encodeURIComponent(attachmentId)}`
}

function downloadWorkFile(data: Blob, name: string) {
  const url = URL.createObjectURL(data)
  try {
    const link = document.createElement('a')
    link.href = url
    link.download = name
    link.click()
  } finally {
    window.setTimeout(() => URL.revokeObjectURL(url), 0)
  }
}

function contentDispositionDownloadName(value: unknown): string {
  if (typeof value !== 'string') return ''
  const encoded = value.match(/(?:^|;)\s*filename\*\s*=\s*UTF-8''([^;]*)/i)?.[1]
  let name = ''
  if (encoded) {
    try {
      name = decodeURIComponent(encoded.trim())
    } catch {
      return ''
    }
  } else {
    const plain = value.match(/(?:^|;)\s*filename\s*=\s*(?:"([^"]*)"|([^;]*))/i)
    name = (plain?.[1] || plain?.[2] || '').trim()
  }
  name = name.replace(/\\/g, '/').split('/').at(-1)?.trim() || ''
  return /[\u0000-\u001f\u007f]/.test(name) || name === '.' || name === '..' ? '' : name
}

async function openWorkAttachment(attachment: WorkAttachment) {
  clearWorkAttachment()
  const request = new AbortController()
  workAttachmentRequest = request
  workAttachmentLoadingId.value = attachment.id
  try {
    const { data, headers } = await api.get<Blob>(workAttachmentURL(attachment.id), { responseType: 'blob', signal: request.signal })
    if (request.signal.aborted) return
    if (attachment.type === 'image') {
      if (!data.type.startsWith('image/')) throw new Error('Unsupported work attachment type')
      activeWorkAttachmentId.value = attachment.id
      activeWorkAttachmentUrl.value = URL.createObjectURL(data)
    } else {
      const responseName = attachment.type === 'video'
        ? contentDispositionDownloadName(headers?.['content-disposition'])
        : ''
      downloadWorkFile(data, responseName || attachment.name || t(attachment.type === 'video' ? 'iw_video_attachment' : 'iw_file_attachment'))
    }
  } catch {
    if (!request.signal.aborted) workAttachmentErrorId.value = attachment.id
  } finally {
    if (!request.signal.aborted) workAttachmentLoadingId.value = ''
    if (workAttachmentRequest === request) workAttachmentRequest = undefined
  }
}

async function loadWorkAttachments(seq: number) {
  workAttachments.value = []
  attachmentsUnavailable.value = false
  if (!internalWork.value) return
  try {
    const { data } = await api.get<{ data?: WorkAttachment[] }>(`${caseEndpoint.value}/${props.caseId}/attachments`)
    if (seq !== loadSeq) return
    const attachmentId = /^[0-9a-f]{32}$/i
    workAttachments.value = (Array.isArray(data?.data) ? data.data : []).filter(attachment =>
      attachment && attachmentId.test(attachment.id) &&
        (attachment.type === 'image' || attachment.type === 'video' || attachment.type === 'file'),
    )
    const requested = workAttachments.value.find(attachment => attachment.id === props.requestedAttachmentId)
    if (!requested) return
    await nextTick()
    if (seq !== loadSeq || !props.modelValue || requested.id !== props.requestedAttachmentId) return
    document.getElementById(`work-attachment-${requested.id}`)?.scrollIntoView?.({ block: 'center' })
    const key = `${props.caseId}:${requested.id}`
    if (handledAttachmentKey !== key) {
      handledAttachmentKey = key
      await openWorkAttachment(requested)
    }
  } catch {
    if (seq === loadSeq) attachmentsUnavailable.value = true
  }
}

async function loadCaseImage(image: { image_id?: string }) {
  const imageId = image.image_id
  const caseId = item.value?.id
  if (!imageId || !caseId) return
  clearCaseImage()
  const request = new AbortController()
  imageRequest = request
  imageLoadingId.value = imageId
  try {
    const { data } = await api.get<Blob>(
      `/tenants/${encodeURIComponent(props.tenantId)}/customer-cases/${encodeURIComponent(caseId)}/images/${encodeURIComponent(imageId)}`,
      { responseType: 'blob', signal: request.signal },
    )
    if (request.signal.aborted) return
    if (!['image/jpeg', 'image/png', 'image/gif', 'image/webp'].includes(data.type)) throw new Error('Unsupported case image type')
    activeImageId.value = imageId
    activeImageUrl.value = URL.createObjectURL(data)
  } catch {
    if (!request.signal.aborted) imageErrorId.value = imageId
  } finally {
    if (!request.signal.aborted) imageLoadingId.value = ''
    if (imageRequest === request) imageRequest = undefined
  }
}

async function load(refreshSessionEvidence = false) {
  if (!props.caseId) return
  clearCaseImage()
  const seq = ++loadSeq
  const openedCase = refreshSessionEvidence ? item.value : null
  item.value = null
  if (!refreshSessionEvidence) {
    initialWhitelistKey.value = ''
    form.whitelistAssignee = null
    assigneeSearch.value = ''
  }
  events.value = []
  mentions.value = {}
  streams.value = []
  alerts.value = []
  alertsUnavailable.value = false
  managed.value = { version: props.managedVersion || 0 }
  editingDue.value = false
  reminders.value = []
  managedReminderChannelId.value = ''
  reminderChannels.value = null
  reminderChannelLoadFailed.value = false
  workAttachments.value = []
  attachmentsUnavailable.value = false
  try {
    const { data } = await api.get<{ case: CustomerCase; events: CaseEvent[]; streams: CaseStream[]; alerts: CaseAlert[]; alerts_unavailable?: boolean; managed?: ManagedWorkDetail; reminders?: ManagedReminderReceipt[]; mentions?: Record<string, MessageMention[]> }>(
      `${caseEndpoint.value}/${props.caseId}`,
    )
    if (seq !== loadSeq) return
    if (openedCase?.id === data.case.id) {
      // Refresh the linked evidence while keeping the staff draft and its edit baseline.
      const { detail, evidence, opened_session_id } = data.case
      item.value = { ...openedCase, detail, evidence, opened_session_id }
    } else {
      fill(data.case)
    }
    events.value = data.events || []
    mentions.value = data.mentions || {}
    streams.value = Array.isArray(data.streams) ? data.streams : []
    alerts.value = Array.isArray(data.alerts) ? data.alerts : []
    alertsUnavailable.value = data.alerts_unavailable === true
    managed.value = data.managed?.version ? data.managed : { version: props.managedVersion || 0 }
    managedEta.value = ''
    managedReminderAt.value = ''
    managedReminderEvery.value = 0
    managedReminderChannelId.value = savedReminderChannelId.value
    reminders.value = Array.isArray(data.reminders) ? data.reminders : []
    if (canManageReminder.value || savedReminderChannelId.value || managed.value.assignment_channel_id) {
      void loadManagedReminderChannels(seq)
    }
    await loadWorkAttachments(seq)
    if (seq !== loadSeq) return
  } catch {
    notify(t('cm_load_failed'), 'error')
  }
  if (internalWork.value && props.canManageAssignees) {
    try {
      const { data } = await api.get<InternalWorkAssigneeOption[]>(`/tenants/${props.tenantId}/internal-work/assignee-options`)
      if (seq !== loadSeq) return
      whitelistAssignees.value = Array.isArray(data) ? data : []
      if (item.value && !refreshSessionEvidence) {
        syncWhitelistAssigneeSelection(item.value)
      }
    } catch {
      if (seq === loadSeq) whitelistAssignees.value = []
    }
  } else if (!internalWork.value && users.value.length === 0) {
    try {
      const { data } = await api.get(`/tenants/${props.tenantId}/users`)
      users.value = Array.isArray(data) ? data : []
    } catch {
      users.value = []
    }
  }
}

async function loadManagedReminderChannels(seq: number) {
  try {
    const { data } = await api.get<{ reminder_channels?: ManagedReminderChannel[] }>(`/tenants/${props.tenantId}/managed-internal-work/options`)
    if (seq === loadSeq) reminderChannels.value = Array.isArray(data.reminder_channels) ? data.reminder_channels : []
  } catch {
    if (seq === loadSeq) reminderChannelLoadFailed.value = true
  }
}

function assigneeFields() {
  if (internalWork.value) {
    const selected = form.whitelistAssignee
    if (!selected) return { assignee_whitelist_id: '' }
    return { assignee_whitelist_id: selected.value }
  }
  const a = form.assignee
  if (!a) return { assignee_name: '', assignee_id: '' }
  if (typeof a === 'string') return { assignee_name: a.trim(), assignee_id: '' }
  const u = users.value.find(x => x.user_id === a.value)
  return { assignee_name: u ? (u.name || u.email) : a.title, assignee_id: a.value }
}

// assigneeChanged compares the picked person (by user id when there is one),
// not the name: a renamed user is still the same assignee.
function assigneeChanged(c: CustomerCase) {
  if (internalWork.value) {
    return (form.whitelistAssignee?.value || '') !== initialWhitelistKey.value
  }
  const a = form.assignee
  if (!a) return !!(c.assignee_name || c.assignee_id)
  if (typeof a === 'string') return a.trim() !== (c.assignee_name || '') || !!c.assignee_id
  if (a.value) return a.value !== (c.assignee_id || '')
  return a.title !== (c.assignee_name || '')
}

// changedFields sends only what staff changed in the form, so saving a note
// does not write back fields the bot or another user changed meanwhile.
function changedFields(c: CustomerCase) {
  const body: Record<string, string> = {}
  if (form.status !== c.status) body.status = form.status
  if (form.severity !== c.severity) body.severity = form.severity
  if (form.type !== c.type) body.type = form.type
  if (form.stream !== (c.stream || '')) body.stream = form.stream
  const deadline = form.complaintDueAt || ''
  if (!internalWork.value && deadline !== dateTimeInputValue(c.complaint_due_at)) {
    body.complaint_due_at = deadline ? new Date(deadline).toISOString() : ''
  }
  if ((!internalWork.value || props.canManageAssignees) && assigneeChanged(c)) Object.assign(body, assigneeFields())
  if (form.customer_update !== (c.customer_update || '')) body.customer_update = form.customer_update
  if (form.resolution !== (c.resolution || '')) body.resolution = form.resolution
  if (form.note.trim()) body.note = form.note
  return body
}

function openRelated(work: CustomerCase) {
  // The dialog turns to the other work, which would drop what is typed here.
  if (dueEditor.value?.dirty || managedEta.value || managedReminderAt.value || reminderChannelChanged.value || (item.value && Object.keys(changedFields(item.value)).length)) {
    notify(t('iw_related_unsaved'), 'warning')
    return
  }
  emit('open-related', work)
}

async function save() {
  if (!item.value) return
  if (complaintDueAtField.value?.querySelector('input')?.reportValidity() === false) return
  if (dueEditor.value?.dirty) {
    // Saving the rest closes the dialog and would drop the typed due time.
    notify(t('iw_due_unsaved'), 'warning')
    return
  }
  saving.value = true
  try {
    if (internalWork.value && (managed.value.version || props.managedVersion)) {
      const changed = changedFields(item.value)
      if (!changed.status && !changed.note && !managedEta.value) return
      const { data } = await api.patch(`/tenants/${props.tenantId}/managed-internal-work/${item.value.id}`, {
        version: managed.value.version || props.managedVersion,
        ...(changed.status ? { status: changed.status } : {}),
        ...(changed.note ? { note: changed.note } : {}),
        ...(managedEta.value ? { eta: new Date(managedEta.value).toISOString() } : {}),
      })
      emit('saved', data.item)
      emit('update:modelValue', false)
      return
    }
    const { data } = await api.patch(`${caseEndpoint.value}/${item.value.id}`, changedFields(item.value))
    notify(t('cc_saved'))
    emit('saved', data.case)
    await load()
  } catch {
    notify(t('cc_save_failed'), 'error')
  } finally {
    saving.value = false
  }
}

async function saveManagedReminder(action: 'channel' | 'schedule' | 'now' | 'pause') {
  if (!item.value || !canManageReminder.value || saving.value) return
  const saveChannel = action !== 'pause' && reminderChannelChanged.value
  if ((action === 'channel' && !saveChannel) || (saveChannel && !canSaveReminderChannel.value)) return
  const seq = loadSeq
  saving.value = true
  try {
    const { data } = await api.put(`/tenants/${props.tenantId}/managed-internal-work/${item.value.id}/reminder`, {
      version: managed.value.version,
      ...(action === 'now' ? { now: true } : {}),
      ...(action === 'schedule' ? { reminder_at: new Date(managedReminderAt.value).toISOString(), every_minutes: managedReminderEvery.value } : {}),
      ...(saveChannel ? { reminder_channel_id: managedReminderChannelId.value } : {}),
    })
    if (seq !== loadSeq) return
    managed.value = data.item
    if (action !== 'pause') managedReminderChannelId.value = savedReminderChannelId.value
    if (action !== 'channel') managedReminderAt.value = ''
    emit('saved', data.item)
    notify(t('cc_saved'))
  } catch (error) {
    if (seq !== loadSeq) return
    const message = isAxiosError(error) ? error.response?.data?.message : undefined
    notify(typeof message === 'string' && message ? message : 'Không cập nhật được lịch nhắc. Tải lại thông tin việc rồi thử lại.', 'error')
  } finally {
    saving.value = false
  }
}

async function dueSaved(work: CustomerCase) {
  if (!item.value || work.id !== item.value.id) return
  const seq = loadSeq
  const { due_at, due_source, due_level, due_reason } = work
  if (managed.value.version) managed.value = work as unknown as ManagedWorkDetail
  else item.value = { ...item.value, due_at, due_source, due_level, due_reason }
  editingDue.value = false
  notify(t('cc_saved'))
  emit('saved', work)
  try {
    // Only the history: the rest of the form may hold a draft.
    const { data } = await api.get<{ events?: CaseEvent[] }>(`${caseEndpoint.value}/${work.id}`)
    if (seq === loadSeq) events.value = data.events || []
  } catch { /* The due time is saved; the history shows it when opened again. */ }
}

function notify(text: string, color = 'success') {
  snackText.value = text
  snackColor.value = color
  snack.value = true
}

function eventKindLabel(e: CaseEvent) {
  if (internalWork.value && e.kind === 'opened') return t('iw_event_opened')
  if (internalWork.value && e.kind === 'followup') return t('iw_event_followup')
  return t(`cc_event_${e.kind}`)
}
function actorLabel(e: CaseEvent) {
  if (e.actor === 'staff') return e.actor_name || t('cm_speaker_staff')
  if (internalWork.value && e.actor === 'bot' && item.value?.work_source) return workSourceLabel(item.value.work_source)
  return t(`cc_actor_${e.actor}`)
}
function eventDisplayText(e: CaseEvent) {
  const raw = (e.text || '').trim()
  if (!raw) return ''
  if (!internalWork.value) return raw
  // The initial creation milestone never repeats title/detail/evidence already shown above.
  if (e.kind === 'opened') return ''
  const lines = raw.split(/\r?\n/).map(line => line.trim()).filter(Boolean)
  const seen = new Set<string>()
  const out: string[] = []
  for (const line of lines) {
    const norm = normalizeComparableText(line)
    if (!norm || seen.has(norm)) continue
    seen.add(norm)
    out.push(line)
  }
  return out.join('\n')
}
function durationLabel(createdAt: string, endedAt?: string | null) {
  return formatCaseDuration(createdAt, t, { endedAt })
}
function workSourceLabel(source?: string) {
  return workSourceText(source, t)
}
function formatDateTime(v?: string | null) {
  if (!v) return '—'
  return new Date(v).toLocaleString('vi-VN', { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}

async function deleteCase() {
  const id = item.value?.id
  const tenant = props.tenantId
  if (!id || id !== props.caseId || !props.modelValue || !props.canDelete || !confirmDelete.value || deleting.value) return
  const endpoint = caseEndpoint.value
  deleting.value = true
  deleteError.value = false
  try {
    await api.delete(`${endpoint}/${encodeURIComponent(id)}`)
  } catch (error) {
    if (!isAxiosError(error) || error.response?.status !== 404) {
      if (tenant === props.tenantId && id === props.caseId) deleteError.value = true
      return
    }
  } finally {
    deleting.value = false
  }
  if (tenant !== props.tenantId) return
  if (id === props.caseId) {
    confirmDelete.value = false
    emit('update:modelValue', false)
  }
  emit('deleted', id)
}

watch(() => [props.modelValue, props.tenantId, props.caseId], ([open]) => {
  confirmDelete.value = false
  deleteError.value = false
  clearCaseImage()
  clearWorkAttachment()
  handledAttachmentKey = ''
  if (open) void load()
  else loadSeq++
}, { immediate: true })
watch(() => props.requestedAttachmentId, id => {
  if (id && props.modelValue && item.value?.id === props.caseId) {
    clearWorkAttachment()
    void loadWorkAttachments(loadSeq)
  }
})
watch(() => props.deletedSessionId, id => {
  if (props.modelValue && id && (item.value?.opened_session_id === id || events.value.some(event => event.session_id === id))) {
    void load(true)
  }
})

onBeforeUnmount(() => {
  clearCaseImage()
  clearWorkAttachment()
})

defineExpose({ form, save, item, images, streams, alerts, internalWork, workAttachments, whitelistAssignees, whitelistAssigneeOptions, displayDetail, displayEvidence, durationLabel, loadCaseImage, openWorkAttachment, activeImageUrl, imageErrorId, activeWorkAttachmentUrl, workAttachmentErrorId })
</script>

<style scoped>
.pre-wrap { white-space: pre-wrap; }
.case-due { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 8px; }
.case-due-reason { margin: 4px 0 0; font-size: 0.75rem; line-height: 1.4; color: rgba(var(--v-theme-on-surface), 0.66); overflow-wrap: anywhere; }
.tabular-nums { font-variant-numeric: tabular-nums; }
.case-dialog-header { line-height: 1.35; }
.case-dialog-title {
  flex: 1;
  min-width: 0;
  font-size: 1.05rem;
  font-weight: 600;
  white-space: normal;
  overflow-wrap: anywhere;
}
.case-ref-pill {
  display: inline-flex;
  align-items: center;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 6px;
  color: rgba(var(--v-theme-on-surface), 0.78);
  background: rgba(var(--v-theme-on-surface), 0.06);
  border: 1px solid rgba(var(--v-theme-on-surface), 0.14);
}
.case-code-pill {
  display: inline-flex;
  align-items: center;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  font-weight: 600;
  padding: 2px 8px;
  border-radius: 6px;
  color: #1565c0;
  background: rgba(25, 118, 210, 0.09);
  border: 1px solid rgba(25, 118, 210, 0.24);
}
.case-meta-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 14px;
  font-size: 0.8rem;
  color: rgba(var(--v-theme-on-surface), 0.72);
}
.case-meta-item,
.case-meta-inline {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.case-info-card {
  background: rgba(var(--v-theme-on-surface), 0.035);
  border: 1px solid rgba(var(--v-theme-on-surface), 0.11);
}
.case-source-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 6px;
  font-size: 0.84rem;
  line-height: 1.45;
}
.case-source-row + .case-source-row { margin-top: 4px; }
.case-source-icon {
  align-self: center;
  color: rgba(var(--v-theme-on-surface), 0.58);
}
.case-source-label {
  color: rgba(var(--v-theme-on-surface), 0.65);
  font-weight: 500;
}
.case-source-value {
  color: rgb(var(--v-theme-on-surface));
  font-weight: 500;
  overflow-wrap: anywhere;
}
.case-section-heading {
  font-size: 0.8125rem;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.76);
}
.case-detail-body {
  line-height: 1.5;
  color: rgb(var(--v-theme-on-surface));
}
.case-related {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  padding: 6px 10px;
  border-radius: 8px;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.76);
  background: rgba(var(--v-theme-warning), 0.1);
}
.case-related-title { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.case-quote-card {
  border-left: 3px solid rgba(var(--v-theme-primary), 0.55);
  background: rgba(var(--v-theme-on-surface), 0.035);
  border-radius: 0 8px 8px 0;
  color: rgba(var(--v-theme-on-surface), 0.88);
  line-height: 1.45;
}
.case-timeline { display: grid; gap: 10px; }
.case-event-row { display: flex; align-items: flex-start; gap: 8px; }
.case-event-icon { margin-top: 2px; flex-shrink: 0; }
.case-event-content { min-width: 0; flex: 1; }
.case-event-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  font-size: 0.76rem;
  color: rgba(var(--v-theme-on-surface), 0.68);
}
.case-event-text { margin-top: 2px; color: rgb(var(--v-theme-on-surface)); }

.image-link { width: 120px; text-decoration: none; color: inherit; }
.image-link > a { color: inherit; text-decoration: none; }
.image-desc {
  font-size: 0.75rem;
  line-height: 1.2;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.image-error { font-size: 0.75rem; line-height: 1.2; }
.work-attachment { width: 180px; min-width: 0; }
.work-attachment--selected { border-color: rgb(var(--v-theme-primary)) !important; box-shadow: 0 0 0 1px rgb(var(--v-theme-primary)); }
.work-attachment a { display: block; }
.work-attachment img { display: block; width: 100%; max-height: 180px; object-fit: contain; border-radius: 4px; }
.work-attachment a:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
.case-dialog-fields :deep(.v-field),
.case-dialog-fields :deep(.v-field__input),
.case-dialog-fields :deep(input::placeholder) {
  font-size: 0.875rem;
}
.case-assignee-selection {
  min-width: 0;
  width: 100%;
}
.case-assignee-field :deep(.v-field--dirty input) {
  position: absolute;
  left: 0;
  right: 0;
  width: 100%;
  padding-inline: inherit;
}
.case-assignee-field :deep(.v-field--dirty:not(.v-field--focused) input) {
  opacity: 0;
  pointer-events: none;
}
.case-assignee-field :deep(.v-field--focused .v-autocomplete__selection) {
  opacity: 0.42;
  transition: opacity 120ms ease-out;
}
.case-assignee-field--searching :deep(.v-autocomplete__selection) {
  opacity: 0 !important;
}
</style>
