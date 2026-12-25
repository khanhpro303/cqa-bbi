<template>
  <div>
    <!-- On a phone an open conversation has the screen to itself. -->
    <ModuleHero v-show="mdAndUp || !selectedConvId" scene="messages" :title="$t('nav_messages')">
      <template #beside>
        <span v-if="conversationStore.total" class="text-body-2 text-grey">({{ conversationStore.total }})</span>
      </template>
    </ModuleHero>

    <v-row class="messages-row">
      <!-- Conversation List -->
      <v-col
        v-if="mdAndUp || !selectedConvId"
        cols="12" :md="selectedConvId ? 5 : 12" :lg="selectedConvId ? 4 : 12"
        class="conversation-list-column"
        data-guide="messages"
        :class="{ 'conversation-list-column--work-source': mdAndUp && workSourceRequested }"
      >
        <!-- Filters (folded behind one button on a phone) -->
        <MobileFilters :active-count="activeFilterCount">
        <v-card class="mb-4" variant="outlined">
          <v-card-text class="pa-3">
            <v-row dense>
              <v-col
                :cols="selectedConvId ? 6 : 12"
                :sm="selectedConvId ? 6 : 6"
                :md="selectedConvId ? 12 : 3"
                :xl="selectedConvId ? 6 : 3"
                style="min-width: 0;"
              >
                <ChannelSelect
                  v-model="filterChannelType"
                  :items="channelTypes"
                  :label="$t('channel_type')"
                  clearable
                  density="compact"
                  variant="outlined"
                  hide-details
                />
              </v-col>
              <v-col
                :cols="selectedConvId ? 6 : 12"
                :sm="selectedConvId ? 6 : 6"
                :md="selectedConvId ? 12 : 3"
                :xl="selectedConvId ? 6 : 3"
                style="min-width: 0;"
              >
                <ChannelSelect
                  v-model="filterChannelId"
                  :items="channelOptions"
                  :label="$t('msg_channel')"
                  clearable
                  density="compact"
                  variant="outlined"
                  hide-details
                />
              </v-col>
              <v-col
                cols="12"
                :sm="selectedConvId ? 12 : 6"
                :md="selectedConvId ? 12 : 3"
                style="min-width: 0;"
              >
                <v-text-field
                  v-model="searchQuery"
                  :label="$t('search')"
                  prepend-inner-icon="mdi-magnify"
                  clearable
                  density="compact"
                  variant="outlined"
                  hide-details
                  @update:model-value="debouncedSearch"
                />
              </v-col>
              <v-col
                cols="12"
                :sm="selectedConvId ? 12 : 6"
                :md="selectedConvId ? 12 : 3"
                class="d-flex ga-2 align-center"
                style="min-width: 0;"
              >
                <v-select
                  v-model="filterEvaluation"
                  :items="evaluationFilterOptions"
                  :label="$t('evaluate')"
                  clearable
                  density="compact"
                  variant="outlined"
                  hide-details
                  class="flex-grow-1"
                  style="min-width: 0;"
                />
                <v-btn
                  v-if="authStore.canEdit('messages')"
                  size="small"
                  variant="tonal"
                  color="primary"
                  icon="mdi-export"
                  class="flex-shrink-0"
                  :title="'Export tin nhắn'"
                  @click="showExportDialog = true"
                />
              </v-col>
            </v-row>
          </v-card-text>
        </v-card>
        </MobileFilters>

        <!-- Export Dialog -->
        <v-dialog v-model="showExportDialog" max-width="450">
          <v-card>
            <v-card-title>Export tin nhắn</v-card-title>
            <v-card-text>
              <div class="text-body-2 text-grey mb-3">Xuất toàn bộ cuộc chat trong khoảng thời gian để AI đọc và phân tích.</div>
              <v-row dense>
                <v-col cols="6">
                  <v-text-field v-model="exportFrom" label="Từ ngày" type="date" density="compact" variant="outlined" hide-details />
                </v-col>
                <v-col cols="6">
                  <v-text-field v-model="exportTo" label="Đến ngày" type="date" density="compact" variant="outlined" hide-details />
                </v-col>
              </v-row>
              <v-select
                v-model="exportFormat"
                :items="[{ title: 'Text (cho AI đọc)', value: 'txt' }, { title: 'CSV (bảng tính)', value: 'csv' }]"
                label="Định dạng"
                density="compact"
                variant="outlined"
                hide-details
                class="mt-3"
              />
              <ChannelSelect
                v-model="exportChannelType"
                :items="[{ title: 'Tất cả kênh', value: '' }, ...channelTypes]"
                label="Kênh"
                density="compact"
                variant="outlined"
                hide-details
                class="mt-3"
              />
            </v-card-text>
            <v-card-actions>
              <v-spacer />
              <v-btn variant="text" @click="showExportDialog = false">Hủy</v-btn>
              <v-btn color="primary" :loading="exporting" :disabled="!exportFrom || !exportTo" @click="doExport">
                <v-icon start>mdi-download</v-icon> Tải về
              </v-btn>
            </v-card-actions>
          </v-card>
        </v-dialog>

        <!-- Conversations -->
        <v-card variant="outlined" class="conversation-list-card">
          <v-list v-if="filteredConversations.length > 0" lines="two" density="compact" class="pa-0">
            <template v-for="(conv, index) in filteredConversations" :key="conv.id">
              <v-list-item
                :active="selectedConvId === conv.id"
                color="primary"
                class="px-3 py-1"
                @click="openListedConversation(conv.id)"
              >
                <template #prepend>
                  <ChannelAvatar
                    :channel-type="conv.channel_type"
                    :channel-id="conv.channel_id"
                    :avatar-url="channelAvatarUrlFor(conv.channel_id, conv.channel_type)"
                    :name="conv.channel_name || conv.customer_name"
                    size="32"
                    variant="badge"
                    class="mr-3"
                  />
                </template>

                <v-list-item-title class="text-body-2 font-weight-medium">
                  {{ conv.customer_name || $t('msg_unknown_customer') }}
                </v-list-item-title>
                <v-list-item-subtitle class="text-caption">
                  <v-chip size="x-small" :color="channelTypeColor(conv.channel_type)" variant="tonal" class="mr-1">
                    {{ channelTypeLabel(conv.channel_type, $t) }}
                  </v-chip>
                  <span v-if="conv.channel_name" class="text-grey-darken-1 mr-1" :title="conv.channel_name">{{ conv.channel_name }} ·</span>
                  <v-chip v-if="evaluationMap[conv.id]" size="x-small" :color="evaluationMap[conv.id] === 'PASS' ? 'success' : 'error'" variant="tonal" class="mr-1">
                    {{ evaluationMap[conv.id] === 'PASS' ? 'Đạt' : 'Không đạt' }}
                  </v-chip>
                  {{ conv.message_count }} tin · {{ timeAgo(conv.last_message_at) }}
                </v-list-item-subtitle>
              </v-list-item>
              <v-divider v-if="index < filteredConversations.length - 1" />
            </template>
          </v-list>

          <v-card-text v-else-if="!loading" class="text-center py-8">
            <v-icon size="48" color="grey-lighten-1">mdi-message-text-outline</v-icon>
            <div class="text-grey-darken-1 mt-2">{{ $t('msg_empty_desc') }}</div>
            <v-btn variant="text" color="primary" size="small" class="mt-2" :to="`/${tenantId}/channels`">{{ $t('go_to_channels') }}</v-btn>
          </v-card-text>

          <v-card-text v-if="loading" class="text-center py-4">
            <v-progress-circular indeterminate size="24" />
          </v-card-text>

          <!-- Pagination -->
          <v-divider v-if="totalPages > 1" />
          <v-card-actions v-if="totalPages > 1" class="justify-center">
            <v-pagination v-model="currentPage" :length="totalPages" :total-visible="selectedConvId ? 5 : 7" density="compact" />
          </v-card-actions>
        </v-card>
      </v-col>

      <!-- Message Detail -->
      <v-col
        v-if="selectedConvId"
        cols="12"
        md="7"
        lg="8"
        class="messages-detail-column"
        :class="{ 'messages-detail-column--beside-list': mdAndUp }"
      >
        <v-card variant="outlined" class="messages-detail-card" :data-platform="chatPlatform">
          <!-- Header -->
          <v-card-title class="messages-detail-header">
            <v-btn icon="mdi-arrow-left" variant="text" size="small" class="d-md-none flex-shrink-0" :aria-label="t('back')" :title="t('back')" @click="closeConversation" />
            <ChannelAvatar
              :channel-type="selectedConvChannelType"
              :channel-id="selectedConvChannelId"
              :avatar-url="selectedConvAvatarUrl"
              :name="selectedConvChannelName || conversationStore.currentConversation?.customer_name"
              size="40"
              variant="badge"
              class="flex-shrink-0"
            />
            <div class="messages-detail-identity">
              <div class="messages-detail-name text-truncate">
                {{ conversationStore.currentConversation?.customer_name || $t('msg_unknown_customer') }}
              </div>
              <div class="messages-detail-meta">
                <span v-if="selectedConvChannelType" class="messages-detail-platform">
                  {{ chatPlatform === 'messenger' ? 'Messenger' : channelTypeLabel(selectedConvChannelType, t) }}
                </span>
                <span v-if="selectedConvChannelName" class="text-truncate" :title="selectedConvChannelName">{{ selectedConvChannelName }}</span>
                <span v-if="conversationStore.currentConversation" class="messages-detail-count d-none d-sm-inline">
                  {{ conversationStore.currentConversation.message_count }} {{ t('msg_messages_count') }}
                </span>
              </div>
            </div>
            <div class="messages-detail-actions">
              <v-btn icon="mdi-share-variant" variant="text" size="small" :aria-label="t('msg_share_conversation')" :title="t('msg_share_conversation')" @click="shareConversation" />
              <v-btn icon="mdi-download" variant="text" size="small" :aria-label="t('msg_download_conversation')" :title="t('msg_download_conversation')" @click="downloadConversation" />
              <v-btn icon="mdi-close" variant="text" size="small" class="d-none d-md-inline-flex" :aria-label="t('msg_close_conversation')" :title="t('msg_close_conversation')" @click="closeConversation" />
            </div>
          </v-card-title>

          <v-divider />

          <div class="messages-detail-journey">
            <MessengerJourneyPanel :tenant-id="tenantId" :conversation-id="selectedConvId" />
          </div>

          <!-- Tabs: Messages | QC | Classification -->
          <v-tabs v-model="detailTab" density="compact" class="messages-detail-tabs">
            <v-tab value="messages">
              <v-icon start size="small">mdi-chat</v-icon>
              {{ t('nav_messages') }}
            </v-tab>
            <v-tab value="qc">
              <v-icon start size="small">mdi-clipboard-check</v-icon>
              {{ $t('evaluate') }}
              <v-chip v-if="qcGroups.length" size="x-small" color="primary" variant="flat" class="ml-1">{{ qcGroups.length }}</v-chip>
            </v-tab>
            <v-tab value="classification">
              <v-icon start size="small">mdi-tag-multiple</v-icon>
              {{ t('msg_classification') }}
              <v-chip v-if="classGroups.length" size="x-small" color="primary" variant="flat" class="ml-1">{{ classGroups.length }}</v-chip>
            </v-tab>
          </v-tabs>

          <v-divider />

          <!-- Messages tab -->
          <div
            v-if="workSourceRequested && !loadingMessages && detailTab === 'messages'"
            class="messages-work-navigation"
          >
            <v-icon icon="mdi-message-text-clock-outline" size="20" aria-hidden="true" />
            <div class="messages-work-navigation-label" role="status">
              <template v-if="workMessageIds.length">
                <span>{{ t('msg_work_sources') }}</span>
                <span v-if="workMessageIds.length > 1" class="messages-work-position">
                  {{ t('msg_work_source_position', { current: workMessageIndex + 1, total: workMessageIds.length }) }}
                </span>
              </template>
              <span v-else>{{ t('msg_work_sources_unavailable') }}</span>
            </div>
            <template v-if="workMessageIds.length > 1">
              <v-btn
                icon="mdi-chevron-up" variant="text" size="small"
                :aria-label="t('msg_work_source_older')" :title="t('msg_work_source_older')"
                :disabled="workMessageIndex >= workMessageIds.length - 1"
                @click="moveWorkMessage(1, $event)"
              />
              <v-btn
                icon="mdi-chevron-down" variant="text" size="small"
                :aria-label="t('msg_work_source_newer')" :title="t('msg_work_source_newer')"
                :disabled="workMessageIndex === 0"
                @click="moveWorkMessage(-1, $event)"
              />
            </template>
          </div>
          <div
            v-show="detailTab === 'messages'"
            ref="messagesContainer"
            class="messages-tab-content messages-thread"
            role="region"
            :aria-label="t('nav_messages')"
            :aria-busy="loadingMessages"
            tabindex="0"
          >
            <div v-if="loadingMessages" class="messages-thread-state" role="status">
              <v-progress-circular indeterminate size="24" width="2" aria-hidden="true" />
              <span>{{ t('loading') }}</span>
            </div>
            <div v-else-if="!messageRows.length" class="messages-thread-state" role="status">
              <v-icon size="28" aria-hidden="true">mdi-message-text-outline</v-icon>
              <span>{{ t('msg_empty_conversation') }}</span>
            </div>
            <div v-else ref="messagesList">
              <template v-for="{ msg, dayLabel, groupStart, groupEnd, outgoing, system, clock } in messageRows" :key="msg.id">
                <div v-if="dayLabel" class="messages-thread-date"><span>{{ dayLabel }}</span></div>
                <div
                  class="message-row"
                  :data-message-id="msg.id"
                  :aria-current="msg.id === activeWorkMessageId ? 'true' : undefined"
                  :tabindex="msg.id === activeWorkMessageId ? 0 : undefined"
                  :class="{
                    'message-row--outgoing': outgoing,
                    'message-row--system': system,
                    'message-row--start': groupStart,
                    'message-row--end': groupEnd,
                    'message-row--work-focused': msg.id === activeWorkMessageId,
                  }"
                >
                  <div v-if="!system && (!outgoing || msg.sender_avatar_url)" class="message-avatar" aria-hidden="true">
                    <IdentityAvatar v-if="groupEnd" :name="msg.sender_name" :src="msg.sender_avatar_url" size="26" />
                  </div>
                  <div class="message-stack">
                    <div v-if="groupStart && msg.sender_name" class="message-sender">{{ msg.sender_name }}</div>
                    <div v-if="archivedMediaCaptions[msg.id] === undefined && reminderMessageMap[msg.id]" class="pa-3 rounded-lg reminder-message-card message-bubble-box">
                      <div class="reminder-message-chip">
                        <v-icon size="13" color="deep-orange-darken-2">mdi-calendar-clock</v-icon>
                        <span>Nhắc hẹn</span>
                      </div>
                      <img
                        v-if="reminderMessageMap[msg.id].imageUrl"
                        :src="reminderMessageMap[msg.id].imageUrl"
                        alt="Reminder"
                        class="reminder-message-image"
                      />
                      <div v-if="reminderMessageMap[msg.id].description" class="reminder-message-description">
                        {{ reminderMessageMap[msg.id].description }}
                      </div>
                      <div v-else-if="reminderMessageMap[msg.id].title" class="reminder-message-title">
                        {{ reminderMessageMap[msg.id].title }}
                      </div>
                    </div>
                    <div v-else-if="archivedMediaCaptions[msg.id] === undefined && thirdPartyLinkMessageMap[msg.id]" class="pa-3 rounded-lg third-party-link-message-card message-bubble-box">
                      <div class="third-party-link-chip">
                        <v-icon size="13" color="indigo-darken-2">mdi-link-variant</v-icon>
                        <span>Link ngoài</span>
                      </div>
                      <div v-if="thirdPartyLinkMessageMap[msg.id].title" class="third-party-link-message-title">
                        {{ thirdPartyLinkMessageMap[msg.id].title }}
                      </div>
                      <div v-if="thirdPartyLinkMessageMap[msg.id].description" class="third-party-link-message-description">
                        {{ thirdPartyLinkMessageMap[msg.id].description }}
                      </div>
                      <img
                        v-if="thirdPartyLinkMessageMap[msg.id].imageUrl"
                        :src="thirdPartyLinkMessageMap[msg.id].imageUrl"
                        alt="Link preview"
                        class="third-party-link-message-image"
                      />
                      <div v-if="thirdPartyLinkMessageMap[msg.id].source" class="third-party-link-message-source">
                        Nguồn: {{ thirdPartyLinkMessageMap[msg.id].source }}
                      </div>
                      <a
                        :href="thirdPartyLinkMessageMap[msg.id].href"
                        target="_blank"
                        rel="noopener noreferrer"
                        class="third-party-link-message-link"
                      >
                        {{ thirdPartyLinkMessageMap[msg.id].href }}
                      </a>
                    </div>
                    <div v-else-if="archivedMediaCaptions[msg.id] === undefined && imageMessageMap[msg.id]" class="pa-3 rounded-lg image-json-message-card message-bubble-box">
                      <div v-if="imageMessageMap[msg.id].title" class="image-json-message-title">
                        {{ imageMessageMap[msg.id].title }}
                      </div>
                      <a
                        :href="imageMessageMap[msg.id].imageUrl"
                        target="_blank"
                        rel="noopener noreferrer"
                        class="image-json-message-link"
                      >
                        {{ imageMessageMap[msg.id].imageUrl }}
                      </a>
                      <button
                        type="button"
                        class="message-image-button"
                        :aria-label="t('cc_view_image')"
                        @click="openMessageImage(imageMessageMap[msg.id].imageUrl, $event)"
                      >
                        <img :src="imageMessageMap[msg.id].imageUrl" alt="" class="image-json-message-image" />
                      </button>
                    </div>
                    <div v-else class="message-bubble-box message-bubble">
                      <MessageText v-if="displayMessageContentMap[msg.id]" class="message-text" :text="displayMessageContentMap[msg.id]" :mentions="msg.mentions" />
                      <div v-if="msg.content_type === 'sticker'" class="text-caption font-italic">[Sticker]</div>
                      <div v-if="hasAttachments(msg)" class="mt-1">
                        <template v-for="(att, i) in parseAttachments(msg)" :key="i">
                          <div v-if="isImageAttachment(att)" class="mb-1">
                            <button
                              v-if="authImageCache[getAttachmentUrl(att)] && authImageCache[getAttachmentUrl(att)] !== 'loading' && !failedImageSources.has(authImageCache[getAttachmentUrl(att)])"
                              type="button"
                              class="message-image-button"
                              :aria-label="att.name || t('cc_view_image')"
                              @click="openMessageImage(authImageCache[getAttachmentUrl(att)], $event)"
                            >
                              <img :src="authImageCache[getAttachmentUrl(att)]" alt="" class="message-attachment-image" @error="failedImageSources.add(authImageCache[getAttachmentUrl(att)])" />
                            </button>
                            <v-progress-circular v-else-if="authImageCache[getAttachmentUrl(att)] === 'loading'" indeterminate size="24" width="2" class="ma-2" />
                            <v-chip v-else size="x-small" variant="tonal">
                              <v-icon start size="12">mdi-image</v-icon>
                              {{ att.name || '[Ảnh]' }}
                            </v-chip>
                          </div>
                          <ChatAttachmentLink
                            v-else
                            :file-name="att.name || att.type || 'File'"
                            :local-path="att.local_path"
                            :external-url="att.url"
                          />
                        </template>
                      </div>
                      <div v-if="!msg.content && msg.content_type === 'attachment' && !hasAttachments(msg)" class="text-caption font-italic">[File đính kèm]</div>
                    </div>
                    <div v-if="clock || workMessageSet.has(msg.id)" class="message-meta">
                      <v-icon
                        v-if="workMessageSet.has(msg.id)" icon="mdi-link-variant" size="14"
                        class="message-work-icon" :aria-label="t('msg_work_source')" :title="t('msg_work_source')" role="img"
                      />
                      <time v-if="clock" class="message-time" :datetime="msg.sent_at" :title="formatMessageTime(msg.sent_at)">{{ clock }}</time>
                    </div>
                  </div>
                </div>
              </template>
            </div>
          </div>

          <!-- QC Evaluation tab -->
          <div v-show="detailTab === 'qc'" class="messages-tab-content pa-4" role="region" :aria-label="t('evaluate')" tabindex="0">
            <div v-if="loadingEvaluation" class="text-center py-8">
              <v-progress-circular indeterminate />
            </div>
            <div v-else-if="qcGroups.length === 0" class="text-center py-8">
              <v-icon size="48" color="grey-lighten-1">mdi-clipboard-text-off</v-icon>
              <div class="text-grey mt-3">Cuộc chat này chưa được đánh giá chất lượng.</div>
            </div>
            <div v-else-if="latestQcSnapshot">
              <v-card variant="outlined" class="qc-latest-card mb-3">
                <v-card-text class="pa-3">
                  <div class="d-flex align-center flex-wrap ga-2 mb-2">
                    <v-chip size="x-small" :color="qcVerdictColor(latestQcSnapshot.verdict)" variant="tonal">
                      {{ qcVerdictLabel(latestQcSnapshot.verdict) }}
                    </v-chip>
                    <v-chip v-if="latestQcSnapshot.score != null" size="x-small" color="primary" variant="tonal">{{ latestQcSnapshot.score }}/100</v-chip>
                    <v-chip v-if="latestQcSnapshot.scoreDelta != null" size="x-small" :color="qcDeltaColor(latestQcSnapshot.scoreDelta)" variant="tonal">
                      {{ qcDeltaLabel(latestQcSnapshot.scoreDelta) }}
                    </v-chip>
                    <v-chip size="x-small" color="primary" variant="flat">Mới nhất</v-chip>
                    <span class="text-body-2 font-weight-medium flex-grow-1">{{ latestQcSnapshot.jobName }}</span>
                    <span class="text-caption text-grey">{{ formatTime(latestQcSnapshot.evaluatedAt) }}</span>
                  </div>
                  <div v-if="latestQcSnapshot.review" class="text-body-2 text-grey-darken-1 mb-2" style="font-size: 13px;">{{ latestQcSnapshot.review }}</div>
                  <div v-if="hasQcMetadata(latestQcSnapshot)" class="qc-snapshot-meta mb-2">
                    <span v-if="latestQcSnapshot.sourceMessageCount != null"><v-icon size="14">mdi-message-text-outline</v-icon> {{ latestQcSnapshot.sourceMessageCount }} tin nhắn</span>
                    <span v-if="latestQcSnapshot.sourceLastMessageAt"><v-icon size="14">mdi-clock-outline</v-icon> Dữ liệu đến {{ formatTime(latestQcSnapshot.sourceLastMessageAt) }}</span>
                    <span v-if="qcModelLabel(latestQcSnapshot)" class="d-inline-flex align-center ga-1">
                      <span v-if="latestQcSnapshot.aiProvider" class="d-inline-flex align-center ga-1">
                        <AIProviderIcon :provider="latestQcSnapshot.aiProvider" :size="14" variant="mark" />
                        <span>{{ latestQcSnapshot.aiProvider }}</span>
                      </span>
                      <span v-if="latestQcSnapshot.aiProvider && latestQcSnapshot.aiModel">{{ ' · ' }}</span>
                      <span v-if="latestQcSnapshot.aiModel" class="d-inline-flex align-center ga-1">
                        <AIModelIcon :model="latestQcSnapshot.aiModel" :provider="latestQcSnapshot.aiProvider" :size="14" />
                        <span>{{ latestQcSnapshot.aiModel }}</span>
                      </span>
                    </span>
                    <span v-if="latestQcSnapshot.transcriptSHA256" :title="latestQcSnapshot.transcriptSHA256"><v-icon size="14">mdi-fingerprint</v-icon> {{ shortHash(latestQcSnapshot.transcriptSHA256) }}</span>
                  </div>
                  <v-btn v-if="latestQcSnapshot.violations.length > 0" size="x-small" variant="text" color="primary" @click="toggleQcExpand(latestQcSnapshot.jobRunId)">
                    {{ expandedQc[latestQcSnapshot.jobRunId] ? 'Thu gọn' : `Xem chi tiết (${latestQcSnapshot.violations.length} vấn đề)` }}
                  </v-btn>
                  <div v-if="expandedQc[latestQcSnapshot.jobRunId]" class="mt-2">
                    <div v-for="(v, idx) in latestQcSnapshot.violations" :key="idx" class="mb-2">
                      <div class="d-flex align-center mb-1">
                        <v-chip size="x-small" :color="v.severity === 'NGHIEM_TRONG' ? 'error' : 'warning'" variant="tonal" class="mr-2">
                          {{ v.severity === 'NGHIEM_TRONG' ? 'Nghiêm trọng' : 'Cần cải thiện' }}
                        </v-chip>
                        <span class="font-weight-medium text-body-2">{{ v.rule_name }}</span>
                      </div>
                      <EvidenceTranscript
                        v-if="v.evidence"
                        :evidence="v.evidence"
                        :tone="v.severity === 'NGHIEM_TRONG' ? 'error' : 'warning'"
                        :channel-type="selectedConvChannelType"
                        :channel-id="selectedConvChannelId"
                        :channel-avatar-url="selectedConvAvatarUrl"
                        :channel-name="selectedConvChannelName"
                        :customer-name="conversationStore.currentConversation?.customer_name"
                      />
                    </div>
                  </div>
                  <template v-if="qcHistory.length > 0">
                    <v-divider class="my-2" />
                    <v-btn
                      block
                      size="small"
                      variant="text"
                      color="primary"
                      :append-icon="showQcHistory ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                      :aria-expanded="showQcHistory"
                      @click="showQcHistory = !showQcHistory"
                    >
                      {{ showQcHistory ? 'Ẩn lịch sử' : `Xem lịch sử ${qcTimeline.length} lần đánh giá` }}
                    </v-btn>
                  </template>
                </v-card-text>
              </v-card>

              <v-expand-transition>
                <div v-if="showQcHistory && qcHistory.length" class="qc-timeline" aria-label="Lịch sử đánh giá chất lượng">
                  <div v-for="snapshot in qcHistory" :key="snapshot.jobRunId" class="qc-timeline-item">
                    <div class="qc-timeline-dot" />
                    <v-card variant="outlined" class="qc-history-card">
                      <v-card-text class="pa-3">
                        <div class="d-flex align-center flex-wrap ga-2 mb-2">
                          <v-chip size="x-small" :color="qcVerdictColor(snapshot.verdict)" variant="tonal">{{ qcVerdictLabel(snapshot.verdict) }}</v-chip>
                          <v-chip v-if="snapshot.score != null" size="x-small" variant="tonal">{{ snapshot.score }}/100</v-chip>
                          <v-chip v-if="snapshot.scoreDelta != null" size="x-small" :color="qcDeltaColor(snapshot.scoreDelta)" variant="tonal">{{ qcDeltaLabel(snapshot.scoreDelta) }}</v-chip>
                          <span class="text-body-2 font-weight-medium flex-grow-1">{{ snapshot.jobName }}</span>
                          <span class="text-caption text-grey">{{ formatTime(snapshot.evaluatedAt) }}</span>
                        </div>
                        <div v-if="snapshot.review" class="text-body-2 text-grey-darken-1 mb-2" style="font-size: 13px;">{{ snapshot.review }}</div>
                        <div v-if="hasQcMetadata(snapshot)" class="qc-snapshot-meta mb-2">
                          <span v-if="snapshot.sourceMessageCount != null"><v-icon size="14">mdi-message-text-outline</v-icon> {{ snapshot.sourceMessageCount }} tin nhắn</span>
                          <span v-if="snapshot.sourceLastMessageAt"><v-icon size="14">mdi-clock-outline</v-icon> Dữ liệu đến {{ formatTime(snapshot.sourceLastMessageAt) }}</span>
                          <span v-if="qcModelLabel(snapshot)" class="d-inline-flex align-center ga-1">
                            <span v-if="snapshot.aiProvider" class="d-inline-flex align-center ga-1">
                              <AIProviderIcon :provider="snapshot.aiProvider" :size="14" variant="mark" />
                              <span>{{ snapshot.aiProvider }}</span>
                            </span>
                            <span v-if="snapshot.aiProvider && snapshot.aiModel">{{ ' · ' }}</span>
                            <span v-if="snapshot.aiModel" class="d-inline-flex align-center ga-1">
                              <AIModelIcon :model="snapshot.aiModel" :provider="snapshot.aiProvider" :size="14" />
                              <span>{{ snapshot.aiModel }}</span>
                            </span>
                          </span>
                          <span v-if="snapshot.transcriptSHA256" :title="snapshot.transcriptSHA256"><v-icon size="14">mdi-fingerprint</v-icon> {{ shortHash(snapshot.transcriptSHA256) }}</span>
                        </div>
                        <v-btn v-if="snapshot.violations.length > 0" size="x-small" variant="text" color="primary" @click="toggleQcExpand(snapshot.jobRunId)">
                          {{ expandedQc[snapshot.jobRunId] ? 'Thu gọn' : `Xem chi tiết (${snapshot.violations.length} vấn đề)` }}
                        </v-btn>
                        <div v-if="expandedQc[snapshot.jobRunId]" class="mt-2">
                          <div v-for="(v, idx) in snapshot.violations" :key="idx" class="mb-2">
                            <div class="d-flex align-center mb-1">
                              <v-chip size="x-small" :color="v.severity === 'NGHIEM_TRONG' ? 'error' : 'warning'" variant="tonal" class="mr-2">
                                {{ v.severity === 'NGHIEM_TRONG' ? 'Nghiêm trọng' : 'Cần cải thiện' }}
                              </v-chip>
                              <span class="font-weight-medium text-body-2">{{ v.rule_name }}</span>
                            </div>
                            <EvidenceTranscript
                              v-if="v.evidence"
                              :evidence="v.evidence"
                              :tone="v.severity === 'NGHIEM_TRONG' ? 'error' : 'warning'"
                              :channel-type="selectedConvChannelType"
                              :channel-id="selectedConvChannelId"
                              :channel-avatar-url="selectedConvAvatarUrl"
                              :channel-name="selectedConvChannelName"
                              :customer-name="conversationStore.currentConversation?.customer_name"
                            />
                          </div>
                        </div>
                      </v-card-text>
                    </v-card>
                  </div>
                </div>
              </v-expand-transition>
            </div>
          </div>

          <!-- Classification tab -->
          <div v-show="detailTab === 'classification'" class="messages-tab-content pa-4" role="region" :aria-label="t('msg_classification')" tabindex="0">
            <div v-if="loadingEvaluation" class="text-center py-8">
              <v-progress-circular indeterminate />
            </div>
            <div v-else-if="classGroups.length === 0" class="text-center py-8">
              <v-icon size="48" color="grey-lighten-1">mdi-tag-off</v-icon>
              <div class="text-grey mt-3">Cuộc chat này chưa được phân loại.</div>
            </div>
            <div v-else>
              <v-card v-for="g in classGroups" :key="g.job_run_id" variant="outlined" class="mb-3">
                <v-card-text class="pa-3">
                  <div class="d-flex align-center mb-2">
                    <span class="text-body-2 font-weight-medium flex-grow-1">{{ g.job_name }}</span>
                    <span class="text-caption text-grey">{{ formatTime(g.evaluated_at) }}</span>
                  </div>
                  <div class="d-flex flex-wrap ga-1 mb-2">
                    <v-chip v-for="tag in getClassTags(g)" :key="tag" size="small" :color="msgTagColor(tag)" variant="tonal">
                      <v-icon start size="small">mdi-tag</v-icon>
                      {{ tag }}
                    </v-chip>
                    <v-chip v-if="getClassTags(g).length === 0" size="small" color="grey" variant="tonal">
                      Không phân loại được
                    </v-chip>
                  </div>
                  <div v-if="getClassSummary(g)" class="text-body-2 text-grey-darken-1" style="font-size: 13px;">{{ getClassSummary(g) }}</div>
                </v-card-text>
              </v-card>
            </div>
          </div>
        </v-card>
      </v-col>
    </v-row>
    <v-snackbar v-model="snackbar" color="success" timeout="2000">{{ snackText }}</v-snackbar>

    <v-dialog
      :model-value="Boolean(lightboxSrc)"
      :aria-label="t('cc_view_image')"
      max-width="min(92vw, 1100px)"
      @update:model-value="!$event && (lightboxSrc = '')"
      @after-leave="restoreLightboxFocus"
    >
      <div class="messages-lightbox">
        <v-btn icon="mdi-close" variant="flat" size="small" :aria-label="t('msg_close_image')" :title="t('msg_close_image')" @click="lightboxSrc = ''" />
        <img v-if="lightboxSrc" :src="lightboxSrc" :alt="t('cm_attachment')" />
      </div>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, nextTick, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import { useConversationStore, type Message } from '../stores/conversations'
import { useChannelStore, type Channel } from '../stores/channels'
import { useAuthStore } from '../stores/auth'
import {
  archivedMediaCaption,
  parseImageMessagePayload,
  parseReminderPayload,
  parseStructuredMessageText,
  parseThirdPartyLinkMessagePayload,
  type ImageMessageView,
  type ReminderMessageView,
  type ThirdPartyLinkMessageView,
} from '../utils/message-render'
import api from '../api'
import ChatAttachmentLink from '../components/ChatAttachmentLink.vue'
import { channelTypeColor, channelTypeLabel, isZaloOaChannel } from '../utils/channel'
import { buildQcTimeline, type QcSnapshot } from '../utils/qc-evaluation'
import MessengerJourneyPanel from '../components/MessengerJourneyPanel.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import ChannelSelect from '../components/channels/ChannelSelect.vue'
import IdentityAvatar from '../components/channels/IdentityAvatar.vue'
import MessageText from '../components/channels/MessageText.vue'
import EvidenceTranscript from '../components/EvidenceTranscript.vue'
import AIProviderIcon from '../components/AIProviderIcon.vue'
import AIModelIcon from '../components/AIModelIcon.vue'
import { useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'
import MobileFilters from '../components/MobileFilters.vue'
import ModuleHero from '../components/module-hero/ModuleHero.vue'

const route = useRoute()
const router = useRouter()
const { mdAndUp } = useDisplay()
const conversationStore = useConversationStore()
const channelStore = useChannelStore()
const authStore = useAuthStore()
const { t, locale } = useI18n()

const tenantId = computed(() => route.params.tenantId as string)
const refreshChannelAvatars = computed(() =>
  authStore.canView('channels') &&
  channelStore.channels.some(channel => channel.channel_type === 'personal_zalo_import'),
)
const refreshedChannelAvatarUrl = useChannelAvatarRefresh(tenantId, refreshChannelAvatars)

const loading = ref(false)
const loadingMessages = ref(false)
const selectedConvId = ref<string | null>(null)
const selectedConvChannelId = ref('')
const selectedConvChannelType = ref('')
const selectedConvChannelName = ref('')
const currentPage = ref(1)
const detailTab = ref('messages')
const chatPlatform = computed(() => {
  const channelType = selectedConvChannelType.value
  if (channelType === 'facebook') return 'messenger'
  if (isZaloOaChannel(channelType) || channelType === 'personal_zalo_import') return 'zalo'
  return 'default'
})

const messageRows = computed(() => {
  const dayFormat = new Intl.DateTimeFormat(locale.value, { dateStyle: 'long' })
  const clockFormat = new Intl.DateTimeFormat(locale.value, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
  const messages = conversationStore.messages
  let previousDate: Date | undefined
  const rows = messages.map((msg, index) => {
    const date = new Date(msg.sent_at)
    const validTime = Number.isFinite(date.getTime())
    const newDay = validTime && date.toDateString() !== previousDate?.toDateString()
    const previous = messages[index - 1]
    const system = msg.sender_type === 'system'
    const grouped = previous && !system && !newDay &&
      msg.sender_type === previous.sender_type && msg.sender_name === previous.sender_name &&
      msg.sender_avatar_url === previous.sender_avatar_url &&
      Math.abs(date.getTime() - (previousDate?.getTime() ?? NaN)) < 10 * 60 * 1000
    previousDate = date
    return {
      msg,
      outgoing: msg.sender_type === 'agent',
      system,
      groupStart: !grouped,
      dayLabel: newDay ? dayFormat.format(date) : '',
      clock: validTime ? clockFormat.format(date) : '',
    }
  })
  return rows.map((row, index) => ({ ...row, groupEnd: rows[index + 1]?.groupStart ?? true }))
})

const channelById = computed(() => {
  const map: Record<string, Channel> = {}
  for (const ch of channelStore.channels) {
    map[ch.id] = ch
  }
  return map
})

function channelAvatarUrlFor(channelId?: string, channelType?: string): string {
  if (!channelId || (channelType !== 'personal_zalo_import' && channelType !== 'facebook')) return ''
  const listedAvatarUrl = channelById.value[channelId]?.avatar_url || ''
  return channelType === 'personal_zalo_import'
    ? refreshedChannelAvatarUrl(channelId, listedAvatarUrl)
    : listedAvatarUrl
}

const selectedConvAvatarUrl = computed(() =>
  channelAvatarUrlFor(selectedConvChannelId.value, selectedConvChannelType.value),
)

// Evaluation state
const loadingEvaluation = ref(false)
const evaluation = ref<any>(null)

// Evaluation map: conversation_id -> verdict (PASS/FAIL)
const evaluationMap = ref<Record<string, string>>({})

async function loadEvaluationMap() {
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/conversations/evaluated`)
    evaluationMap.value = data || {}
  } catch { /* ignore */ }
}

const filteredConversations = computed(() => conversationStore.conversations)
const reminderMessageMap = computed<Record<string, ReminderMessageView>>(() => {
  const map: Record<string, ReminderMessageView> = {}
  for (const msg of conversationStore.messages) {
    const reminder = parseReminderPayload(msg.content)
    if (reminder) {
      map[msg.id] = reminder
    }
  }
  return map
})

const thirdPartyLinkMessageMap = computed<Record<string, ThirdPartyLinkMessageView>>(() => {
  const map: Record<string, ThirdPartyLinkMessageView> = {}
  for (const msg of conversationStore.messages) {
    if (reminderMessageMap.value[msg.id]) continue
    const parsed = parseThirdPartyLinkMessagePayload(msg.content || '')
    if (parsed) map[msg.id] = parsed
  }
  return map
})

const imageMessageMap = computed<Record<string, ImageMessageView>>(() => {
  const map: Record<string, ImageMessageView> = {}
  for (const msg of conversationStore.messages) {
    if (reminderMessageMap.value[msg.id] || thirdPartyLinkMessageMap.value[msg.id]) continue
    const imageMessage = parseImageMessagePayload(msg.content || '')
    if (imageMessage) map[msg.id] = imageMessage
  }
  return map
})

const archivedMediaCaptions = computed(() => Object.fromEntries(
  conversationStore.messages.map(msg => [msg.id, archivedMediaCaption(msg.content, msg.content_type, msg.attachments)]),
))

const displayMessageContentMap = computed<Record<string, string>>(() => {
  const map: Record<string, string> = {}
  for (const msg of conversationStore.messages) {
    const content = msg.content || ''
    map[msg.id] = archivedMediaCaptions.value[msg.id] ?? (parseStructuredMessageText(content) || content)
  }
  return map
})

function shareConversation() {
  const { href } = router.resolve({ path: `/${tenantId.value}/messages`, query: { conv: selectedConvId.value } })
  const url = `${window.location.origin}${href}`
  navigator.clipboard.writeText(url)
  snackText.value = 'Đã sao chép link'
  snackbar.value = true
}

async function doExport() {
  exporting.value = true
  try {
    let url = `/tenants/${tenantId.value}/conversations/export?from=${exportFrom.value}&to=${exportTo.value}&format=${exportFormat.value}`
    if (exportChannelType.value) url += `&channel_type=${exportChannelType.value}`
    const { data } = await api.get(url, { responseType: exportFormat.value === 'csv' ? 'text' : 'text' })
    if (data?.error) {
      snackText.value = data.error
      snackbar.value = true
      return
    }
    const blob = new Blob([data], { type: exportFormat.value === 'csv' ? 'text/csv;charset=utf-8' : 'text/plain;charset=utf-8' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = `messages_${exportFrom.value}_${exportTo.value}.${exportFormat.value}`
    a.click()
    URL.revokeObjectURL(a.href)
    showExportDialog.value = false
  } catch {
    snackText.value = 'Lỗi export'
    snackbar.value = true
  } finally {
    exporting.value = false
  }
}

function downloadConversation() {
  const conv = conversationStore.currentConversation
  const msgs = conversationStore.messages
  if (!conv || !msgs.length) return

  let text = `Cuộc chat: ${conv.customer_name || 'Không rõ'}\n`
  text += `Số tin nhắn: ${msgs.length}\n`
  text += '─'.repeat(50) + '\n\n'
  for (const m of msgs) {
    const time = new Date(m.sent_at).toLocaleString('vi-VN')
    text += `[${time}] ${m.sender_name || m.sender_type}: ${m.content || ''}\n\n`
  }

  // Add evaluation if available
  if (qcTimeline.value.length > 0) {
    text += '─'.repeat(50) + '\n'
    for (const snapshot of qcTimeline.value) {
      text += `${t('evaluate')} (${snapshot.jobName}): ${qcVerdictLabel(snapshot.verdict)}`
      if (snapshot.score != null) text += ` · ${snapshot.score}/100`
      if (snapshot.scoreDelta != null) text += ` · ${qcDeltaLabel(snapshot.scoreDelta)}`
      text += '\n'
      if (snapshot.review) text += `Nhận xét: ${snapshot.review}\n`
    }
  }

  const blob = new Blob([text], { type: 'text/plain;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `chat-${conv.customer_name || conv.id}.txt`
  a.click()
  URL.revokeObjectURL(url)
}

// Evaluation groups by type
const qcGroups = computed(() => {
  if (!evaluation.value?.groups) return []
  return evaluation.value.groups.filter((g: any) => g.job_type === 'qc_analysis')
})
const qcTimeline = computed(() => buildQcTimeline(qcGroups.value))
const latestQcSnapshot = computed(() => qcTimeline.value[0] || null)
const qcHistory = computed(() => qcTimeline.value.slice(1))
const showQcHistory = ref(false)
const classGroups = computed(() => {
  if (!evaluation.value?.groups) return []
  return evaluation.value.groups.filter((g: any) => g.job_type === 'classification')
})

const MSG_TAG_COLORS = ['#7E57C2', '#1E88E5', '#00897B', '#FB8C00', '#D81B60', '#00ACC1', '#3949AB', '#E64A19', '#7CB342', '#6D4C41']
const allClassTags = computed(() => {
  const tagSet = new Set<string>()
  for (const g of classGroups.value) {
    for (const t of getClassTags(g)) tagSet.add(t)
  }
  return Array.from(tagSet).sort()
})
function msgTagColor(tag: string): string {
  const idx = allClassTags.value.indexOf(tag)
  return idx >= 0 ? MSG_TAG_COLORS[idx % MSG_TAG_COLORS.length] : MSG_TAG_COLORS[0]
}

// QC timeline helpers
function qcVerdictLabel(verdict: string): string {
  return verdict === 'PASS' ? 'Đạt' : verdict === 'SKIP' ? 'Bỏ qua' : 'Không đạt'
}
function qcVerdictColor(verdict: string): string {
  return verdict === 'PASS' ? 'success' : verdict === 'SKIP' ? 'grey' : 'error'
}
function qcDeltaColor(delta: number): string {
  return delta > 0 ? 'success' : delta < 0 ? 'error' : 'grey'
}
function qcDeltaLabel(delta: number): string {
  if (delta === 0) return 'Không đổi so với lần trước'
  return `${delta > 0 ? '+' : ''}${delta} điểm so với lần trước`
}
function qcModelLabel(snapshot: QcSnapshot): string {
  return [snapshot.aiProvider, snapshot.aiModel].filter(Boolean).join(' · ')
}
function shortHash(hash: string): string {
  return hash.length > 12 ? `${hash.slice(0, 12)}…` : hash
}
function hasQcMetadata(snapshot: QcSnapshot): boolean {
  return snapshot.sourceMessageCount != null || Boolean(snapshot.sourceLastMessageAt || snapshot.aiProvider || snapshot.aiModel || snapshot.transcriptSHA256)
}
const expandedQc = ref<Record<string, boolean>>({})
function toggleQcExpand(runId: string) {
  expandedQc.value[runId] = !expandedQc.value[runId]
}

// Classification group helpers
function getClassTags(g: any): string[] {
  return (g.results || [])
    .filter((r: any) => r.result_type === 'classification_tag')
    .map((r: any) => r.rule_name || r.evidence || '')
    .filter(Boolean)
}
function getClassSummary(g: any): string {
  const ev = g.results?.find((r: any) => r.result_type === 'conversation_evaluation')
  if (!ev?.detail) return ''
  try { return JSON.parse(ev.detail)?.summary ?? '' } catch { return ev?.evidence || '' }
}

const filterChannelType = ref<string | null>(null)
const filterChannelId = ref<string | null>(null)
const filterEvaluation = ref<string | null>(null)

// Export
const showExportDialog = ref(false)
const exporting = ref(false)
const exportFormat = ref('txt')
const exportChannelType = ref('')
const exportFrom = ref(new Date(Date.now() - 7 * 86400000).toISOString().slice(0, 10))
const exportTo = ref(new Date().toISOString().slice(0, 10))
const evaluationFilterOptions = computed(() => [
  { title: t('filter_evaluated'), value: 'evaluated' },
  { title: t('filter_not_evaluated'), value: 'not_evaluated' },
  { title: t('filter_pass'), value: 'PASS' },
  { title: t('filter_fail'), value: 'FAIL' },
])
const snackbar = ref(false)
const lightboxSrc = ref('')
let lightboxTrigger: HTMLElement | null = null

function openMessageImage(source: string, event: MouseEvent) {
  lightboxTrigger = event.currentTarget as HTMLElement
  lightboxSrc.value = source
}

function restoreLightboxFocus() {
  lightboxTrigger?.focus({ preventScroll: true })
  lightboxTrigger = null
}

const snackText = ref('')
const searchQuery = ref('')
const activeFilterCount = computed(() =>
  [filterChannelType.value, filterChannelId.value, filterEvaluation.value, searchQuery.value].filter(Boolean).length)
const messagesContainer = ref<HTMLElement | null>(null)
const messagesList = ref<HTMLElement | null>(null)
const workSourceRequested = ref(false)
const workMessageIds = ref<string[]>([])
const workMessageIndex = ref(0)
const workMessageSet = computed(() => new Set(workMessageIds.value))
const activeWorkMessageId = computed(() => workMessageIds.value[workMessageIndex.value])
let workMessageJumpPending = false
let messagesRequest: AbortController | undefined

async function scrollToWorkMessage(smooth = false) {
  const id = activeWorkMessageId.value
  if (!id) return
  await nextTick()
  if (id !== activeWorkMessageId.value) return
  if (detailTab.value !== 'messages') {
    workMessageJumpPending = true
    return
  }
  const container = messagesContainer.value
  const row = messagesList.value?.querySelector<HTMLElement>('.message-row--work-focused')
  if (!container || !row) return
  workMessageJumpPending = false
  const rowBounds = row.getBoundingClientRect()
  const centerOffset = Math.max(0, (container.clientHeight - rowBounds.height) / 2)
  container.scrollTo({
    top: container.scrollTop + rowBounds.top - container.getBoundingClientRect().top - centerOffset,
    behavior: smooth && !window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'instant',
  })
}

async function moveWorkMessage(step: number, event: MouseEvent) {
  const index = workMessageIndex.value + step
  if (index < 0 || index >= workMessageIds.value.length) return
  workMessageIndex.value = index
  if (event.detail === 0 && (index === 0 || index === workMessageIds.value.length - 1)) {
    // Keep keyboard users in the controls when the button they just pressed becomes disabled.
    const button = event.currentTarget as HTMLElement | null
    const other = step > 0 ? button?.nextElementSibling : button?.previousElementSibling
    await nextTick()
    if (other instanceof HTMLElement) other.focus({ preventScroll: true })
  }
  void scrollToWorkMessage(true)
}

watch(detailTab, tab => {
  if (tab === 'messages' && workMessageJumpPending) void scrollToWorkMessage()
})

watch([messagesContainer, messagesList], ([container, list], _, onCleanup) => {
  if (!container || !list) return

  let pinnedToLatest = true
  let lastPinnedTop: number | undefined
  let lastViewportHeight = 0
  let lastContentHeight = 0
  function trackScroll() {
    if (!container?.clientHeight) return
    const resized = container.clientHeight !== lastViewportHeight || container.scrollHeight !== lastContentHeight
    // The browser can adjust scrollTop for its anchor before the resize observer runs.
    if (pinnedToLatest && (resized || container.scrollTop === lastPinnedTop)) return
    pinnedToLatest = container.scrollHeight - container.clientHeight - container.scrollTop <= 8
  }
  function keepLatestVisible() {
    if (!container?.clientHeight) return
    lastViewportHeight = container.clientHeight
    lastContentHeight = container.scrollHeight
    if (!pinnedToLatest || activeWorkMessageId.value) return
    scrollToBottom()
    lastPinnedTop = container.scrollTop
  }

  keepLatestVisible()
  const observer = new ResizeObserver(keepLatestVisible)
  observer.observe(container)
  observer.observe(list)
  container.addEventListener('scroll', trackScroll, { passive: true })
  onCleanup(() => {
    observer.disconnect()
    container.removeEventListener('scroll', trackScroll)
  })
}, { flush: 'post' })

const perPage = 9

const channelTypes = [
  { title: 'Facebook Fanpage', value: 'facebook', channel_type: 'facebook' },
  { title: 'Zalo OA', value: 'zalo_oa', channel_type: 'zalo_oa' },
  { title: 'Zalo cá nhân', value: 'personal_zalo_import', channel_type: 'personal_zalo_import' },
]

const channelOptions = computed(() => {
  let filtered = channelStore.channels
  if (filterChannelType.value) {
    filtered = filtered.filter(c => c.channel_type === filterChannelType.value)
  }
  return filtered.map(c => ({ title: c.name, value: c.id, channel_type: c.channel_type, avatar_url: channelAvatarUrlFor(c.id, c.channel_type) }))
})

const totalPages = computed(() => Math.ceil(conversationStore.total / perPage))

let searchTimeout: ReturnType<typeof setTimeout> | null = null
function debouncedSearch() {
  if (searchTimeout) clearTimeout(searchTimeout)
  searchTimeout = setTimeout(() => {
    currentPage.value = 1
    loadConversations()
  }, 300)
}

function conversationFilterParams(): Record<string, string> {
  const params: Record<string, string> = {}
  if (filterChannelType.value) params.channel_type = filterChannelType.value
  if (filterChannelId.value) params.channel_id = filterChannelId.value
  if (searchQuery.value) params.search = searchQuery.value
  if (filterEvaluation.value) params.evaluation = filterEvaluation.value
  return params
}

async function loadConversations() {
  loading.value = true
  try {
    const params: Record<string, string | number> = {
      page: currentPage.value,
      per_page: perPage,
      ...conversationFilterParams(),
    }

    await conversationStore.fetchConversations(tenantId.value, params)
  } finally {
    loading.value = false
  }
}

async function selectConversation(convId: string, tab?: string, workId?: string) {
  messagesRequest?.abort()
  const request = new AbortController()
  messagesRequest = request
  workSourceRequested.value = Boolean(workId)
  workMessageIds.value = []
  workMessageIndex.value = 0
  workMessageJumpPending = false
  selectedConvId.value = convId
  failedImageSources.value.clear()
  showQcHistory.value = false
  expandedQc.value = {}
  detailTab.value = workId ? 'messages' : tab === 'evaluation' ? 'qc' : tab === 'classification' ? 'classification' : 'messages'
  const conv = conversationStore.conversations.find(c => c.id === convId)
  if (conv) {
    selectedConvChannelId.value = conv.channel_id || ''
    selectedConvChannelType.value = conv.channel_type
    selectedConvChannelName.value = conv.channel_name || ''
  } else {
    selectedConvChannelId.value = ''
    selectedConvChannelType.value = ''
    selectedConvChannelName.value = ''
  }

  loadingMessages.value = true
  loadingEvaluation.value = true
  evaluation.value = null
  try {
    const sourceIds = await conversationStore.fetchMessages(tenantId.value, convId, workId, request.signal)
    if (request.signal.aborted) return
    workMessageIds.value = [...sourceIds].reverse()
    if (!selectedConvChannelId.value && conversationStore.currentConversation?.channel_id) {
      const ch = channelById.value[conversationStore.currentConversation.channel_id]
      selectedConvChannelId.value = conversationStore.currentConversation.channel_id
      if (ch) {
        selectedConvChannelType.value = ch.channel_type
        selectedConvChannelName.value = ch.name
      }
    }
  } catch {
    if (!request.signal.aborted) {
      conversationStore.messages = []
      conversationStore.currentConversation = null
    }
  } finally {
    if (!request.signal.aborted) loadingMessages.value = false
  }
  if (request.signal.aborted) return
  void scrollToWorkMessage()

  // Load evaluation in background
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${convId}/evaluations`, { signal: request.signal })
    if (!request.signal.aborted) evaluation.value = data
  } catch {
    // The conversation remains available when evaluation is unavailable.
  } finally {
    if (!request.signal.aborted) loadingEvaluation.value = false
  }
}

function clearConversationLink() {
  if (!route.query.conv && !route.query.tab && !route.query.work) return
  const query = { ...route.query }
  delete query.conv
  delete query.tab
  delete query.work
  void router.replace({ query })
}

function openListedConversation(convId: string) {
  if (route.query.work) clearConversationLink()
  void selectConversation(convId)
}

function closeConversation() {
  messagesRequest?.abort()
  workSourceRequested.value = false
  workMessageIds.value = []
  selectedConvId.value = null
  detailTab.value = 'messages'
  evaluation.value = null
  showQcHistory.value = false
  expandedQc.value = {}
  clearConversationLink()
}

function scrollToBottom() {
  if (messagesContainer.value) {
    messagesContainer.value.scrollTop = messagesContainer.value.scrollHeight
  }
}

const dayNamesShort = ['CN', 'T2', 'T3', 'T4', 'T5', 'T6', 'T7']

function formatTime(dateStr: string | null) {
  if (!dateStr) return '—'
  const d = new Date(dateStr)
  const day = dayNamesShort[d.getDay()]
  const dd = String(d.getDate()).padStart(2, '0')
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  return `${day} ${dd}/${mm}/${d.getFullYear()} ${hh}:${mi}`
}

function timeAgo(dateStr: string | null) {
  if (!dateStr) return '—'
  const diff = Date.now() - new Date(dateStr).getTime()
  const mins = Math.floor(diff / 60000)
  if (mins < 1) return 'Vừa xong'
  if (mins < 60) return `${mins} phút trước`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours} giờ trước`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days} ngày trước`
  return formatTime(dateStr)
}

function formatMessageTime(dateStr: string) {
  const d = new Date(dateStr)
  const day = dayNamesShort[d.getDay()]
  const dd = String(d.getDate()).padStart(2, '0')
  const mm = String(d.getMonth() + 1).padStart(2, '0')
  const hh = String(d.getHours()).padStart(2, '0')
  const mi = String(d.getMinutes()).padStart(2, '0')
  return `${day} ${dd}/${mm} ${hh}:${mi}`
}

function hasAttachments(msg: Message) {
  if (!msg.attachments || msg.attachments === '[]' || msg.attachments === 'null') return false
  try {
    const arr = JSON.parse(msg.attachments)
    return Array.isArray(arr) && arr.length > 0
  } catch {
    return false
  }
}


function getAttachmentUrl(att: any): string {
  if (att.local_path) return `/api/v1/files/${att.local_path}`
  return att.url || ''
}

// Auth image loading: fetch with JWT header, create blob URL
const authImageCache = ref<Record<string, string>>({})
const failedImageSources = ref(new Set<string>())

async function loadAuthImage(url: string) {
  if (!url || authImageCache.value[url]) return
  // For external URLs (not /api/), load directly
  if (!url.startsWith('/api/')) {
    authImageCache.value[url] = url
    return
  }
  authImageCache.value[url] = 'loading'
  try {
    const token = localStorage.getItem('cqa_access_token')
    const resp = await fetch(url, {
      headers: token ? { 'Authorization': `Bearer ${token}` } : {},
    })
    if (resp.ok) {
      const blob = await resp.blob()
      authImageCache.value[url] = URL.createObjectURL(blob)
    } else {
      delete authImageCache.value[url] // allow retry
    }
  } catch {
    delete authImageCache.value[url] // allow retry
  }
}

// Load auth images when messages change
watch(() => conversationStore.messages, () => {
  const msgs = conversationStore.messages
  if (!msgs || !Array.isArray(msgs)) return
  for (const msg of msgs) {
    if (msg.attachments) {
      try {
        const atts = typeof msg.attachments === 'string' ? JSON.parse(msg.attachments) : msg.attachments
        if (!Array.isArray(atts)) continue
        for (const att of atts) {
          if (isImageAttachment(att)) {
            const url = getAttachmentUrl(att)
            if (url) loadAuthImage(url)
          }
        }
      } catch { continue }
    }
  }
}, { immediate: true })

onUnmounted(() => {
  messagesRequest?.abort()
  // Cleanup blob URLs to prevent memory leaks
  for (const blobUrl of Object.values(authImageCache.value)) {
    if (blobUrl && blobUrl.startsWith('blob:')) URL.revokeObjectURL(blobUrl)
  }
})

function isImageAttachment(att: any): boolean {
  if (!att.type) return false
  const t = att.type.toLowerCase()
  return t.startsWith('image') || t === 'photo' || t === 'gif' || t === 'sticker'
}

function parseAttachments(msg: Message) {
  try {
    return JSON.parse(msg.attachments) || []
  } catch {
    return []
  }
}

watch(currentPage, () => loadConversations())
watch(filterChannelType, () => {
  currentPage.value = 1
  filterChannelId.value = null
  loadConversations()
})
watch(filterChannelId, () => {
  currentPage.value = 1
  loadConversations()
})

watch(filterEvaluation, () => {
  currentPage.value = 1
  loadConversations()
})

let deepLinksReady = false
watch([() => route.query.conv, () => route.query.tab, () => route.query.work], ([convId, tab, workId]) => {
  if (!deepLinksReady) return
  if (typeof convId === 'string') {
    void selectConversation(convId, typeof tab === 'string' ? tab : undefined, typeof workId === 'string' ? workId : undefined)
  } else if (workSourceRequested.value) {
    closeConversation()
  }
})

onMounted(async () => {
  // Reset pagination state
  currentPage.value = 1
  conversationStore.total = 0

  // Pre-fill filter from query params (e.g. from channels page)
  if (route.query.channel_id) {
    filterChannelId.value = route.query.channel_id as string
  }

  // Staff who read messages may not see the channel list: it only fills a filter.
  if (authStore.canView('channels')) await channelStore.fetchChannels(tenantId.value)
  await loadConversations()
  await loadEvaluationMap()

  // Auto-select conversation from query param (deep link)
  const { conv: convId, tab, work: workId } = route.query
  deepLinksReady = true
  if (typeof convId === 'string') {
    const sameLink = () => route.query.conv === convId && route.query.tab === tab && route.query.work === workId
    try {
      // Find this conversation inside the same filtered list currently shown.
      const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${convId}/page`, {
        params: { per_page: perPage, ...conversationFilterParams() },
      })
      if (sameLink() && data?.page && data.page !== currentPage.value) {
        currentPage.value = data.page
        await loadConversations()
      }
    } catch { /* fallback: stay on page 1 */ }
    if (sameLink()) {
      void selectConversation(convId, typeof tab === 'string' ? tab : undefined, typeof workId === 'string' ? workId : undefined)
    }
  }
})
</script>

<style scoped>
.messages-row { container: messages / inline-size; }
/* A wide screen whose page is narrow, as beside the in-app chat: split it as a tablet does. */
@container messages (max-width: 940px) {
  .messages-detail-column--beside-list { --v-col-size: 7; }
  .conversation-list-column:has(+ .messages-detail-column--beside-list) { --v-col-size: 5; }
}
.conversation-list-column--work-source {
  display: flex;
  flex-direction: column;
  min-block-size: 400px;
}
.conversation-list-column--work-source .conversation-list-card {
  flex: 1 1 auto;
}
.messages-detail-column {
  min-inline-size: 0;
}
.messages-detail-column--beside-list {
  position: relative;
  align-self: stretch;
}
.messages-detail-card {
  --thread-bg: rgb(var(--v-theme-background));
  --thread-text: rgb(var(--v-theme-on-surface));
  --thread-muted: rgba(var(--v-theme-on-surface), 0.72);
  --thread-accent: var(--thread-text);
  --thread-tint: rgba(var(--v-theme-on-surface), 0.08);
  --bubble-in: rgb(var(--v-theme-surface));
  --bubble-out: rgba(var(--v-theme-primary), 0.12);
  --bubble-out-text: var(--thread-text);
  --bubble-border: rgba(var(--v-theme-on-surface), 0.10);
  --bubble-radius: 13px;
  --bubble-join: 6px;
  display: flex;
  flex-direction: column;
  block-size: clamp(300px, calc(100dvh - 98px), 760px);
}
.messages-detail-column--beside-list .messages-detail-card {
  /* Only the list sets the shared row height. The transcript scrolls inside it. */
  position: absolute;
  inset: 0;
  block-size: auto;
}
.messages-detail-card[data-platform='messenger'] {
  --thread-bg: rgb(var(--v-theme-surface));
  --thread-accent: #1858b8;
  --thread-tint: #eaf2ff;
  --bubble-in: #eef1f5;
  --bubble-out: #1766d2;
  --bubble-out-text: #fff;
  --bubble-border: transparent;
  --bubble-radius: 20px;
  --bubble-join: 5px;
}
.messages-detail-card[data-platform='zalo'] {
  --thread-bg: #edf2f8;
  --thread-accent: #20578e;
  --thread-tint: #e0eafa;
  --bubble-in: #fff;
  --bubble-out: #deedff;
  --bubble-border: #cedced;
  --bubble-radius: 10px;
  --bubble-join: 10px;
}
.v-theme--dark .messages-detail-card[data-platform='messenger'] {
  --thread-accent: #a9cdff;
  --thread-tint: #203855;
  --bubble-in: #303740;
}
.v-theme--dark .messages-detail-card[data-platform='zalo'] {
  --thread-bg: #192634;
  --thread-accent: #b3d9ff;
  --thread-tint: #2a4055;
  --bubble-in: #28394a;
  --bubble-out: #234b6e;
  --bubble-border: #3e5369;
}
.messages-detail-header {
  display: flex;
  flex: none;
  align-items: center;
  gap: 12px;
  min-inline-size: 0;
  padding: 12px 16px;
  background: linear-gradient(105deg, var(--thread-tint), transparent 62%);
}
.messages-detail-identity {
  flex: 1;
  min-inline-size: 0;
}
.messages-detail-name {
  font-size: 0.975rem;
  font-weight: 700;
  line-height: 1.35;
}
.messages-detail-meta,
.messages-detail-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}
.messages-detail-meta {
  margin-block-start: 3px;
  color: var(--thread-muted);
  font-size: 0.75rem;
  line-height: 1.4;
}
.messages-detail-platform {
  flex: none;
  padding: 2px 7px;
  border-radius: 999px;
  background: var(--thread-tint);
  color: var(--thread-accent);
  font-weight: 650;
}
.messages-detail-count {
  flex: none;
}
.messages-detail-count::before {
  margin-inline-end: 6px;
  content: '·';
}
.messages-detail-actions {
  flex: none;
  gap: 2px;
  color: var(--thread-accent);
}
.messages-detail-card > .v-divider,
.messages-detail-tabs {
  flex: none;
}
.messages-detail-tabs {
  padding-inline: 8px;
}
.messages-detail-tabs :deep(.v-tab--selected) {
  color: var(--thread-accent);
}
.messages-detail-journey {
  flex: 0 0 auto;
  max-block-size: 36%;
  overflow: auto;
  overscroll-behavior: contain;
}
.messages-tab-content {
  flex: 1 1 0;
  min-block-size: 0;
  min-inline-size: 0;
  overflow-y: auto;
  overscroll-behavior-y: contain;
}
.messages-thread {
  padding: 14px clamp(12px, 2.5vw, 28px) 20px;
  background: var(--thread-bg);
  color: var(--thread-text);
  scrollbar-gutter: stable;
}
.messages-work-navigation {
  display: flex;
  align-items: center;
  flex-shrink: 0;
  gap: 8px;
  padding: 4px clamp(12px, 2.5vw, 28px);
  border-block-end: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  background: var(--thread-tint);
  color: var(--thread-text);
  font-size: 0.8125rem;
}
.messages-work-navigation-label {
  display: flex;
  flex: 1;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 8px;
  padding-block: 4px;
}
.messages-work-position {
  color: var(--thread-muted);
  font-variant-numeric: tabular-nums;
}
.messages-tab-content:focus-visible,
.message-image-button:focus-visible {
  outline: 2px solid var(--thread-accent);
  outline-offset: -2px;
}
.messages-thread-state {
  display: grid;
  min-block-size: 100%;
  align-content: center;
  justify-items: center;
  gap: 8px;
  color: var(--thread-muted);
  font-size: 0.875rem;
  text-align: center;
}
.messages-thread-date {
  display: flex;
  justify-content: center;
  margin-block: 12px 6px;
  color: var(--thread-muted);
  font-size: 0.75rem;
  font-weight: 600;
}
.messages-thread-date:first-child {
  margin-block-start: 0;
}
.messages-thread-date span {
  padding: 3px 10px;
  border-radius: 999px;
  background: var(--thread-tint);
}
.message-row {
  display: flex;
  align-items: flex-end;
  gap: 8px;
  margin-block-start: 3px;
}
.message-row--start {
  margin-block-start: 10px;
}
.message-row--outgoing {
  justify-content: flex-end;
}
.message-row--system {
  justify-content: center;
  text-align: center;
}
.message-avatar {
  flex: 0 0 26px;
  margin-block-end: 14px;
}
.message-row--outgoing .message-avatar {
  order: 1;
}
.message-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  min-inline-size: 0;
  max-inline-size: min(82%, 38rem);
  overflow-wrap: anywhere;
}
.message-row--outgoing .message-stack {
  align-items: flex-end;
}
.message-row--system .message-stack {
  align-items: center;
}
.message-sender,
.message-time {
  margin-inline: 8px;
  color: var(--thread-muted);
  font-size: 0.6875rem;
  line-height: 1.4;
}
.message-sender {
  font-weight: 650;
}
.message-time {
  font-variant-numeric: tabular-nums;
}
.message-bubble-box {
  min-inline-size: 0;
  max-inline-size: 100%;
}
.message-row--work-focused .message-bubble-box,
.message-row--work-focused:focus-visible {
  outline: 2px solid var(--thread-accent);
  outline-offset: 2px;
}
.message-meta {
  display: flex;
  align-items: center;
}
.message-work-icon {
  margin-inline-start: 6px;
  color: var(--thread-accent);
}
.message-bubble {
  padding: 8px 12px;
  border: 1px solid var(--bubble-border);
  border-radius: var(--bubble-radius);
  background: var(--bubble-in);
}
.message-row--outgoing .message-bubble {
  background: var(--bubble-out);
  color: var(--bubble-out-text);
}
.message-row--system .message-bubble {
  padding-block: 5px;
  background: transparent;
  color: var(--thread-muted);
  font-style: italic;
}
.message-row:not(.message-row--outgoing, .message-row--system, .message-row--start) .message-bubble {
  border-start-start-radius: var(--bubble-join);
}
.message-row:not(.message-row--outgoing, .message-row--system, .message-row--end) .message-bubble {
  border-end-start-radius: var(--bubble-join);
}
.message-row--outgoing:not(.message-row--start) .message-bubble {
  border-start-end-radius: var(--bubble-join);
}
.message-row--outgoing:not(.message-row--end) .message-bubble {
  border-end-end-radius: var(--bubble-join);
}
.message-text {
  white-space: pre-wrap;
  font-size: 0.875rem;
  line-height: 1.45;
}
.message-image-button {
  display: block;
  max-inline-size: 100%;
  border-radius: 9px;
  cursor: zoom-in;
}
.message-attachment-image {
  display: block;
  max-inline-size: min(100%, 240px);
  max-block-size: 240px;
  border-radius: inherit;
  object-fit: contain;
}
.message-bubble :deep(.v-chip) {
  max-inline-size: 100%;
  height: auto;
  min-height: 20px;
  white-space: normal;
}
.message-bubble :deep(.v-chip__content) {
  display: block;
  min-inline-size: 0;
  overflow-wrap: anywhere;
}
@media (max-width: 600px) {
  .messages-detail-header {
    gap: 6px;
    padding-inline: 8px;
  }
  .message-stack {
    max-inline-size: 86%;
  }
}
.qc-latest-card {
  border-color: rgba(var(--v-theme-primary), 0.35);
  background: linear-gradient(180deg, rgba(var(--v-theme-primary), 0.045), transparent 52%);
}
.qc-snapshot-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  color: rgba(var(--v-theme-on-surface), 0.62);
  font-size: 11px;
}
.qc-snapshot-meta span {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
.qc-timeline {
  position: relative;
  padding-left: 24px;
}
.qc-timeline::before {
  position: absolute;
  top: 8px;
  bottom: 12px;
  left: 8px;
  width: 2px;
  background: rgba(var(--v-theme-primary), 0.22);
  content: '';
}
.qc-timeline-item {
  position: relative;
  margin-bottom: 12px;
}
.qc-timeline-dot {
  position: absolute;
  top: 18px;
  left: -22px;
  z-index: 1;
  width: 12px;
  height: 12px;
  border: 3px solid rgb(var(--v-theme-surface));
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  box-shadow: 0 0 0 1px rgba(var(--v-theme-primary), 0.35);
}
.qc-history-card {
  background: rgba(var(--v-theme-on-surface), 0.018);
}
.messages-lightbox {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 8px;
  padding: 8px;
}
.messages-lightbox img {
  align-self: center;
  max-inline-size: 100%;
  max-block-size: 80dvh;
  object-fit: contain;
  border-radius: 8px;
}
.reminder-message-card {
  border: 1px solid rgba(251, 140, 0, 0.35);
  background: linear-gradient(180deg, #fff8e1 0%, #fffde7 100%);
}
.reminder-message-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  background: rgba(251, 140, 0, 0.16);
  color: #bf360c;
  font-size: 11px;
  font-weight: 600;
  margin-bottom: 6px;
}
.reminder-message-title {
  white-space: pre-wrap;
  font-size: 13px;
  line-height: 1.45;
  color: rgba(0, 0, 0, 0.85);
}
.reminder-message-description {
  white-space: pre-wrap;
  font-size: 13px;
  line-height: 1.45;
  color: rgba(0, 0, 0, 0.85);
}
.reminder-message-image {
  width: 100%;
  max-width: 220px;
  height: auto;
  border-radius: 10px;
  margin-bottom: 8px;
  display: block;
}
.image-json-message-card {
  border: 1px solid rgba(30, 136, 229, 0.35);
  background: linear-gradient(180deg, #e3f2fd 0%, #f3f9ff 100%);
}
.image-json-message-title {
  white-space: pre-wrap;
  font-size: 13px;
  line-height: 1.45;
  color: rgba(0, 0, 0, 0.85);
  margin-bottom: 6px;
}
.image-json-message-link {
  display: block;
  font-size: 11px;
  color: #1565c0;
  text-decoration: underline;
  margin-bottom: 8px;
  overflow-wrap: anywhere;
}
.image-json-message-image {
  width: 100%;
  max-width: 260px;
  height: auto;
  border-radius: 10px;
  display: block;
  cursor: zoom-in;
}
.third-party-link-message-card {
  border: 1px solid rgba(63, 81, 181, 0.3);
  background: linear-gradient(180deg, #eef2ff 0%, #f8faff 100%);
}
.third-party-link-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  background: rgba(63, 81, 181, 0.12);
  color: #283593;
  font-size: 11px;
  font-weight: 600;
  margin-bottom: 6px;
}
.third-party-link-message-title {
  white-space: pre-wrap;
  font-size: 13px;
  line-height: 1.45;
  color: rgba(0, 0, 0, 0.9);
  margin-bottom: 4px;
}
.third-party-link-message-description {
  white-space: pre-wrap;
  font-size: 12px;
  line-height: 1.45;
  color: rgba(0, 0, 0, 0.68);
  margin-bottom: 6px;
}
.third-party-link-message-image {
  width: 100%;
  max-width: 260px;
  height: auto;
  border-radius: 10px;
  margin-bottom: 8px;
  display: block;
}
.third-party-link-message-source {
  font-size: 11px;
  color: #3949ab;
  margin-bottom: 4px;
}
.third-party-link-message-link {
  display: block;
  font-size: 11px;
  color: #1a237e;
  text-decoration: underline;
  margin-bottom: 2px;
  overflow-wrap: anywhere;
}
</style>
