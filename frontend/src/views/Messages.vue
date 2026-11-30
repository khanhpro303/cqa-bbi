<template>
  <div>
    <h1 class="text-h5 font-weight-bold mb-4">{{ $t('nav_messages') }}
      <span v-if="conversationStore.total" class="text-body-2 text-grey font-weight-regular ml-2">({{ conversationStore.total }})</span>
    </h1>

    <v-row>
      <!-- Conversation List -->
      <v-col v-if="mdAndUp || !selectedConvId" cols="12" :md="selectedConvId ? 5 : 12" :lg="selectedConvId ? 4 : 12">
        <!-- Filters -->
        <v-card class="mb-4" variant="outlined">
          <v-card-text class="pa-3">
            <v-row dense>
              <v-col
                :cols="selectedConvId ? 6 : 12"
                :sm="selectedConvId ? 6 : 6"
                :md="selectedConvId ? 6 : 3"
                style="min-width: 0;"
              >
                <v-select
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
                :md="selectedConvId ? 6 : 3"
                style="min-width: 0;"
              >
                <v-select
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
              <v-select
                v-model="exportChannelType"
                :items="[{ title: 'Tất cả kênh', value: '' }, { title: 'Zalo OA', value: 'zalo_oa' }, { title: 'Facebook', value: 'facebook' }, { title: 'Zalo cá nhân', value: 'personal_zalo_import' }]"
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
        <v-card variant="outlined">
          <v-list v-if="filteredConversations.length > 0" lines="two" density="compact" class="pa-0">
            <template v-for="(conv, index) in filteredConversations" :key="conv.id">
              <v-list-item
                :active="selectedConvId === conv.id"
                color="primary"
                class="px-3 py-1"
                @click="selectConversation(conv.id)"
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
      <v-col v-if="selectedConvId" cols="12" md="7" lg="8" class="d-flex flex-column">
        <v-card variant="outlined" class="d-flex flex-column messages-detail-card flex-grow-1">
          <!-- Header -->
          <v-card-title class="d-flex align-center pa-3 pa-sm-4" style="min-width: 0;">
            <v-btn icon="mdi-arrow-left" variant="text" size="small" class="d-md-none mr-2 flex-shrink-0" :title="$t('back')" @click="closeConversation" />
            <ChannelAvatar
              :channel-type="selectedConvChannelType"
              :channel-id="selectedConvChannelId"
              :avatar-url="selectedConvAvatarUrl"
              :name="selectedConvChannelName || conversationStore.currentConversation?.customer_name"
              size="36"
              variant="badge"
              class="mr-3 flex-shrink-0"
            />
            <div class="flex-grow-1 text-truncate" style="min-width: 0;">
              <div class="text-subtitle-1 font-weight-medium text-truncate">
                {{ conversationStore.currentConversation?.customer_name || $t('msg_unknown_customer') }}
              </div>
              <div class="text-caption text-grey text-truncate">
                <v-chip size="x-small" :color="channelTypeColor(selectedConvChannelType)" variant="tonal" class="mr-1">
                  {{ channelTypeLabel(selectedConvChannelType, $t) }}
                </v-chip>
                <span v-if="selectedConvChannelName" class="mr-1">{{ selectedConvChannelName }} ·</span>
                {{ conversationStore.currentConversation?.message_count }} {{ $t('msg_messages_count') }}
              </div>
            </div>
            <v-btn icon="mdi-share-variant" variant="text" size="small" color="primary" class="flex-shrink-0" @click="shareConversation" />
            <v-btn icon="mdi-download" variant="text" size="small" color="primary" class="flex-shrink-0" @click="downloadConversation" />
            <v-btn icon="mdi-close" variant="text" size="small" class="d-none d-md-inline-flex flex-shrink-0" :title="$t('back')" @click="closeConversation" />
          </v-card-title>

          <v-divider />

          <MessengerJourneyPanel
            :tenant-id="tenantId"
            :conversation-id="selectedConvId"
          />

          <!-- Tabs: Messages | QC | Classification -->
          <v-tabs v-model="detailTab" density="compact" class="px-2" style="flex-shrink: 0;">
            <v-tab value="messages">
              <v-icon start size="small">mdi-chat</v-icon>
              Tin nhắn
            </v-tab>
            <v-tab value="qc">
              <v-icon start size="small">mdi-clipboard-check</v-icon>
              {{ $t('evaluate') }}
              <v-chip v-if="qcGroups.length" size="x-small" color="primary" variant="flat" class="ml-1">{{ qcGroups.length }}</v-chip>
            </v-tab>
            <v-tab value="classification">
              <v-icon start size="small">mdi-tag-multiple</v-icon>
              Phân loại
              <v-chip v-if="classGroups.length" size="x-small" color="primary" variant="flat" class="ml-1">{{ classGroups.length }}</v-chip>
            </v-tab>
          </v-tabs>

          <v-divider />

          <!-- Messages tab -->
          <div v-show="detailTab === 'messages'" ref="messagesContainer" class="flex-grow-1 overflow-y-auto pa-4 messages-tab-content" style="background: rgba(0,0,0,0.02)">
            <div v-if="loadingMessages" class="text-center py-8">
              <v-progress-circular indeterminate />
            </div>
            <template v-else>
              <div
                v-for="msg in conversationStore.messages"
                :key="msg.id"
                class="d-flex mb-2"
                :class="msg.sender_type === 'agent' ? 'justify-end' : 'justify-start'"
              >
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
                  <div class="mt-1 text-grey" style="opacity: 0.7; font-size: 10px">
                    {{ formatMessageTime(msg.sent_at) }}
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
                  <div class="mt-1 text-grey" style="opacity: 0.7; font-size: 10px">
                    {{ formatMessageTime(msg.sent_at) }}
                  </div>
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
                  <img
                    :src="imageMessageMap[msg.id].imageUrl"
                    alt="Attachment"
                    class="image-json-message-image"
                    @click="lightboxSrc = imageMessageMap[msg.id].imageUrl"
                  />
                  <div class="mt-1 text-grey" style="opacity: 0.7; font-size: 10px">
                    {{ formatMessageTime(msg.sent_at) }}
                  </div>
                </div>
                <div
                  v-else
                  class="pa-2 rounded-lg message-bubble-box"
                  :class="msg.sender_type === 'agent' ? 'bg-primary text-white' : 'bg-surface'"
                  :style="msg.sender_type !== 'agent' ? 'border: 1px solid rgba(0,0,0,0.12)' : ''"
                >
                  <div class="text-caption font-weight-medium" :class="msg.sender_type === 'agent' ? 'text-white' : 'text-primary'" style="font-size: 11px">
                    {{ msg.sender_name }}
                  </div>
                  <div v-if="displayMessageContentMap[msg.id]" class="text-body-2" style="white-space: pre-wrap; font-size: 13px; line-height: 1.4">{{ displayMessageContentMap[msg.id] }}</div>
                  <div v-if="msg.content_type === 'sticker'" class="text-caption font-italic">[Sticker]</div>
                  <div v-if="hasAttachments(msg)" class="mt-1">
                    <template v-for="(att, i) in parseAttachments(msg)" :key="i">
                      <div v-if="isImageAttachment(att)" class="mb-1">
                        <img
                          v-if="authImageCache[getAttachmentUrl(att)] && authImageCache[getAttachmentUrl(att)] !== 'loading'"
                          :src="authImageCache[getAttachmentUrl(att)]"
                          style="max-width: 200px; max-height: 200px; border-radius: 8px; cursor: pointer;"
                          @click="lightboxSrc = authImageCache[getAttachmentUrl(att)]"
                          @error="onImageError($event, att)"
                        />
                        <v-progress-circular v-else-if="authImageCache[getAttachmentUrl(att)] === 'loading'" indeterminate size="24" width="2" class="ma-2" />
                        <v-chip v-else-if="!getAttachmentUrl(att)" size="x-small" variant="tonal" color="grey">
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
                  <div class="mt-1" :class="msg.sender_type === 'agent' ? 'text-white-darken-2' : 'text-grey'" style="opacity: 0.6; font-size: 10px">
                    {{ formatMessageTime(msg.sent_at) }}
                  </div>
                </div>
              </div>
            </template>
          </div>

          <!-- QC Evaluation tab -->
          <div v-show="detailTab === 'qc'" class="flex-grow-1 overflow-y-auto pa-4 messages-tab-content">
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
          <div v-show="detailTab === 'classification'" class="flex-grow-1 overflow-y-auto pa-4 messages-tab-content">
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

    <!-- Lightbox overlay -->
    <div v-if="lightboxSrc" class="lightbox-overlay" @click="lightboxSrc = ''">
      <img :src="lightboxSrc" class="lightbox-img" @click.stop />
      <v-btn icon="mdi-close" variant="flat" color="white" size="small" class="lightbox-close" @click="lightboxSrc = ''" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch, nextTick } from 'vue'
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
import { channelTypeColor, channelTypeLabel } from '../utils/channel'
import { buildQcTimeline, type QcSnapshot } from '../utils/qc-evaluation'
import MessengerJourneyPanel from '../components/MessengerJourneyPanel.vue'
import ChannelAvatar from '../components/channels/ChannelAvatar.vue'
import EvidenceTranscript from '../components/EvidenceTranscript.vue'
import AIProviderIcon from '../components/AIProviderIcon.vue'
import AIModelIcon from '../components/AIModelIcon.vue'
import { useChannelAvatarRefresh } from '../composables/useChannelAvatarRefresh'

const route = useRoute()
const router = useRouter()
const { mdAndUp } = useDisplay()
const conversationStore = useConversationStore()
const channelStore = useChannelStore()
const authStore = useAuthStore()
const { t } = useI18n()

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
  const url = `${window.location.origin}/${tenantId.value}/messages?conv=${selectedConvId.value}`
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
const snackText = ref('')
const searchQuery = ref('')
const messagesContainer = ref<HTMLElement | null>(null)

const perPage = 9

const channelTypes = [
  { title: 'Facebook Fanpage', value: 'facebook' },
  { title: 'Zalo OA', value: 'zalo_oa' },
  { title: 'Zalo cá nhân', value: 'personal_zalo_import' },
]

const channelOptions = computed(() => {
  let filtered = channelStore.channels
  if (filterChannelType.value) {
    filtered = filtered.filter(c => c.channel_type === filterChannelType.value)
  }
  return filtered.map(c => ({ title: c.name, value: c.id }))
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

async function selectConversation(convId: string, tab?: string) {
  selectedConvId.value = convId
  showQcHistory.value = false
  expandedQc.value = {}
  detailTab.value = tab === 'evaluation' ? 'qc' : tab === 'classification' ? 'classification' : 'messages'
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
  try {
    await conversationStore.fetchMessages(tenantId.value, convId)
    if (!selectedConvChannelId.value && conversationStore.currentConversation?.channel_id) {
      const ch = channelById.value[conversationStore.currentConversation.channel_id]
      selectedConvChannelId.value = conversationStore.currentConversation.channel_id
      if (ch) {
        selectedConvChannelType.value = ch.channel_type
        selectedConvChannelName.value = ch.name
      }
    }
    await nextTick()
    scrollToBottom()
  } finally {
    loadingMessages.value = false
  }

  // Load evaluation in background
  loadingEvaluation.value = true
  evaluation.value = null
  try {
    const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${convId}/evaluations`)
    evaluation.value = data
  } catch {
    evaluation.value = null
  } finally {
    loadingEvaluation.value = false
  }
}

function closeConversation() {
  selectedConvId.value = null
  detailTab.value = 'messages'
  evaluation.value = null
  showQcHistory.value = false
  expandedQc.value = {}
  // Clear deep-link query params so the detail doesn't reopen on refresh
  if (route.query.conv || route.query.tab) {
    const query = { ...route.query }
    delete query.conv
    delete query.tab
    router.replace({ query })
  }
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

function onImageError(event: Event, att: any) {
  const img = event.target as HTMLImageElement
  // Replace broken image with fallback chip
  const fallback = document.createElement('span')
  fallback.className = 'v-chip v-chip--size-x-small v-theme--light v-chip--density-default v-chip--variant-tonal'
  fallback.style.cssText = 'font-size: 10px; padding: 0 8px; height: 24px; display: inline-flex; align-items: center; border-radius: 12px; background: rgba(0,0,0,0.06);'
  fallback.textContent = att.name || '[Ảnh]'
  img.replaceWith(fallback)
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

onMounted(async () => {
  // Reset pagination state
  currentPage.value = 1
  conversationStore.total = 0

  // Pre-fill filter from query params (e.g. from channels page)
  if (route.query.channel_id) {
    filterChannelId.value = route.query.channel_id as string
  }

  await channelStore.fetchChannels(tenantId.value)
  await loadConversations()
  await loadEvaluationMap()

  // Auto-select conversation from query param (deep link)
  if (route.query.conv) {
    const convId = route.query.conv as string
    try {
      // Find this conversation inside the same filtered list currently shown.
      const { data } = await api.get(`/tenants/${tenantId.value}/conversations/${convId}/page`, {
        params: { per_page: perPage, ...conversationFilterParams() },
      })
      if (data?.page && data.page !== currentPage.value) {
        currentPage.value = data.page
        await loadConversations()
      }
    } catch { /* fallback: stay on page 1 */ }
    selectConversation(convId, route.query.tab as string)
  }
})
</script>

<style scoped>
.messages-detail-card {
  height: 100%;
}
.messages-tab-content {
  min-height: 0;
}
@media (max-width: 959px) {
  .messages-detail-card {
    height: calc(100vh - 100px);
    height: calc(100dvh - 100px);
  }
}
.message-bubble-box {
  max-width: 75%;
  word-break: break-word;
}
@media (max-width: 600px) {
  .message-bubble-box {
    max-width: 88%;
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
.lightbox-overlay {
  position: fixed;
  top: 0;
  left: 0;
  width: 100vw;
  height: 100vh;
  background: rgba(0, 0, 0, 0.85);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 9999;
  cursor: pointer;
}
.lightbox-img {
  max-width: 90vw;
  max-height: 90vh;
  object-fit: contain;
  border-radius: 8px;
  cursor: default;
}
.lightbox-close {
  position: fixed;
  top: 16px;
  right: 16px;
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
  cursor: pointer;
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
