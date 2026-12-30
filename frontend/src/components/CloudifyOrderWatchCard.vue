<template>
  <v-card class="pa-6 mb-6" data-testid="cloudify-order-watch">
    <!-- Header with status icon, title, Quét ngay button, and config button -->
    <div class="d-flex align-center flex-wrap ga-2 mb-2">
      <v-icon :color="statusColor" class="mr-2">mdi-package-variant-closed</v-icon>
      <div class="text-subtitle-1 font-weight-bold flex-grow-1">Báo đơn hàng Cloudify cho khách qua Zalo</div>
      <v-btn
        size="small"
        variant="tonal"
        color="primary"
        class="mr-2"
        :loading="polling"
        :disabled="!form.watch_enabled && !form.delivery_watch_enabled"
        prepend-icon="mdi-refresh"
        v-if="!readonly" @click="pollNow"
      >
        Quét ngay
      </v-btn>
      <v-btn
        icon="mdi-cog-outline"
        size="small"
        variant="text"
        color="primary"
        title="Cấu hình chi tiết" aria-label="Cấu hình chi tiết"
        aria-haspopup="dialog"
        @click="openPanel"
      />
    </div>

    <div class="text-body-2 text-grey-darken-1 mb-3">
      Tự động quét đơn hàng Cloudify và gửi thông báo qua Zalo cho khách hàng.
    </div>

    <v-alert v-if="error || loadError" type="error" variant="tonal" density="compact" class="mb-3">{{ error || loadError }}</v-alert>
    <v-alert v-if="data?.status.last_error" type="warning" variant="tonal" density="compact" class="mb-3" data-testid="watch-error">
      {{ data.status.last_error }}
    </v-alert>

    <div v-if="data" class="text-caption text-grey mb-3" data-testid="watch-status">
      <template v-if="data.status.last_ok_at">
        Quét thành công lúc {{ fmt(data.status.last_ok_at) }} · {{ data.status.last_count }} đơn trong cửa sổ
      </template>
      <template v-else-if="form.watch_enabled">Đang chờ lần quét đầu tiên…</template>
      <template v-else>Chưa bật.</template>
    </div>

    <!-- Compact Toggles List -->
    <div class="d-flex flex-column ga-2 mt-2">
      <!-- Master watch toggle -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.watch_enabled ? 'primary' : 'grey'">mdi-radar</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Theo dõi đơn hàng Cloudify</div>
            <div class="text-caption text-grey">Quét đơn định kỳ để phát hiện đơn mới hoặc đổi trạng thái</div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.watch_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.watch_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.watch_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="readonly || saving"
            @update:model-value="save()"
          />
        </div>
      </div>

      <!-- Notify toggle -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.notify_enabled ? 'primary' : 'grey'">mdi-bell-ring-outline</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Nhắn Zalo cho khách khi có thay đổi</div>
            <div class="text-caption text-grey">Gửi tin nhắn vào nhóm Zalo gắn mã khách hàng của đơn</div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.notify_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.notify_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.notify_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="readonly || saving"
            data-testid="notify-switch"
            @update:model-value="save()"
          />
        </div>
      </div>

      <!-- Notify kinds toggles -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" color="primary">mdi-format-list-checks</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Các mốc và sự kiện gửi thông báo</div>
            <div class="text-caption text-grey">{{ selectedKindsText }}</div>
          </div>
        </div>
        <div class="d-flex align-center ga-1 flex-wrap justify-end">
          <v-chip
            v-for="k in kindItems"
            :key="k.value"
            size="small"
            role="button"
            :aria-pressed="form.notify_kinds.includes(k.value)"
            :data-testid="`order-notify-kind-${k.value}`"
            :color="form.notify_kinds.includes(k.value) ? 'primary' : undefined"
            :variant="form.notify_kinds.includes(k.value) ? 'flat' : 'outlined'"
            :disabled="readonly || saving"
            style="cursor: pointer;"
            @click="toggleKind(k.value)"
          >
            {{ k.title }}
          </v-chip>
        </div>
      </div>

      <!-- Groups with an owner: priceless order in the group, priced copy to the owner -->
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.owner_notify_enabled ? 'primary' : 'grey'">mdi-account-tie-outline</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Gửi đơn có giá riêng cho chủ nhóm</div>
            <div class="text-caption text-grey">Nhóm có chủ nhóm (CRM › Nhóm): trong nhóm gửi đơn không giá, chủ nhóm nhận tin riêng có giá và QR thanh toán</div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.owner_notify_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.owner_notify_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.owner_notify_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="readonly || saving"
            data-testid="owner-notify-switch"
            @update:model-value="save()"
          />
        </div>
      </div>

      <!-- Delivery lists (bảng kê giao hàng) -->
      <div class="text-caption font-weight-bold text-medium-emphasis mt-2">Bảng kê giao hàng (BKGH)</div>
      <v-alert v-if="data?.delivery_status?.last_error" type="warning" variant="tonal" density="compact" data-testid="delivery-error">
        {{ data.delivery_status.last_error }}
      </v-alert>
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.delivery_watch_enabled ? 'primary' : 'grey'">mdi-truck-delivery-outline</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Theo dõi bảng kê giao hàng</div>
            <div class="text-caption text-grey" data-testid="delivery-status">{{ deliveryStatusText }}</div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.delivery_watch_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.delivery_watch_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.delivery_watch_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="readonly || saving"
            data-testid="delivery-watch-switch"
            @update:model-value="save()"
          />
        </div>
      </div>
      <div class="d-flex align-center justify-space-between pa-3 rounded toggle-row">
        <div class="d-flex align-center ga-2">
          <v-icon size="20" :color="form.delivery_notify_enabled ? 'primary' : 'grey'">mdi-message-text-fast-outline</v-icon>
          <div>
            <div class="text-body-2 font-weight-medium">Nhắn khách theo tiến độ bảng kê</div>
            <div class="text-caption text-grey" data-testid="delivery-template-preview">
              “{{ form.template_delivery_started }}”
            </div>
            <div v-if="form.delivery_notify_kinds.includes('delivery_carrier')" class="text-caption text-grey preview-multiline" data-testid="delivery-carrier-preview">
              “{{ form.template_delivery_carrier }}”
            </div>
            <div v-if="form.delivery_notify_kinds.includes('delivery_completed')" class="text-caption text-grey" data-testid="delivery-completed-preview">
              “{{ form.template_delivery_completed }}”
            </div>
          </div>
        </div>
        <div class="d-flex align-center ga-2" @click.stop>
          <v-chip size="x-small" :color="form.delivery_notify_enabled ? 'success' : 'grey'" variant="tonal">
            {{ form.delivery_notify_enabled ? 'BẬT' : 'TẮT' }}
          </v-chip>
          <v-switch
            v-model="form.delivery_notify_enabled"
            color="primary"
            density="compact"
            hide-details
            :disabled="readonly || saving"
            data-testid="delivery-notify-switch"
            @update:model-value="save()"
          />
        </div>
      </div>
    </div>

    <!-- Bottom link to detail config panel -->
    <div class="d-flex align-center justify-space-between mt-3 pt-1">
      <span class="text-caption text-grey">
        Nhấn biểu tượng <v-icon size="14">mdi-cog-outline</v-icon> để chỉnh mẫu tin (cả câu báo giao hàng), VietQR, chu kỳ và webhook
      </span>
      <v-btn
        size="small"
        variant="text"
        color="primary"
        append-icon="mdi-arrow-right"
        aria-haspopup="dialog"
        @click="openPanel"
      >
        Cấu hình chi tiết
      </v-btn>
    </div>
  </v-card>

  <v-dialog
    v-model="panelOpen"
    max-width="1040"
    width="calc(100% - 32px)"
    content-class="cloudify-settings-panel"
    aria-labelledby="cloudify-settings-title"
    @after-leave="panelActivator?.focus({ preventScroll: true })"
  >
    <v-card class="cqa-dialog cloudify-settings" data-testid="cloudify-settings">
      <v-card-title>
        <v-icon aria-hidden="true">mdi-package-variant-closed</v-icon>
        <div class="flex-grow-1 min-w-0">
          <h2 id="cloudify-settings-title">Cấu hình báo đơn hàng Cloudify</h2>
          <p class="settings-channel"><img :src="ZALO_LOGO_URL" alt="" width="16" height="16" />Gửi qua Zalo OA và Zalo cá nhân</p>
        </div>
        <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng cấu hình Cloudify" @click="panelOpen = false" />
      </v-card-title>

      <div class="settings-body">
        <v-select
          v-model="section"
          class="settings-select"
          :items="sectionItems"
          :prepend-inner-icon="sectionIcon"
          :menu-props="{ maxHeight: 420 }"
          label="Phần cấu hình"
          density="compact"
          hide-details
          data-testid="cloudify-section-select"
        />
        <nav class="settings-nav" aria-label="Phần cấu hình">
          <template v-for="group in sectionGroups" :key="group.title">
            <p>{{ group.title }}</p>
            <button
              v-for="item in group.items"
              :key="item.key"
              type="button"
              :aria-current="section === item.key ? 'true' : undefined"
              :data-testid="`cloudify-section-${item.key}`"
              @click="section = item.key"
            >
              <v-icon size="20" aria-hidden="true">{{ item.icon }}</v-icon>
              <span class="flex-grow-1 min-w-0">{{ item.title }}</span>
              <span v-if="unsaved.has(item.key)" class="settings-dot" role="img" aria-label="Chưa lưu" title="Chưa lưu" />
              <small v-if="item.note" role="img" :aria-label="item.noteLabel" :title="item.noteLabel">{{ item.note }}</small>
            </button>
          </template>
        </nav>

        <div ref="settingsPane" class="settings-pane">
          <section v-show="section === 'orders'" class="settings-section" aria-labelledby="cloudify-settings-orders">
            <header class="settings-head">
              <div class="d-flex align-center ga-1">
                <h3 id="cloudify-settings-orders">Báo tiến độ đơn hàng</h3>
                <CloudifySettingsHelp title="Mẫu tin nhắn Zalo">
                  Các biến dùng được gồm <code v-pre>{ma_don}</code>, <code v-pre>{khach_hang}</code>,
                  <code v-pre>{trang_thai}</code>, <code v-pre>{trang_thai_cu}</code>, <code v-pre>{tong_tien}</code>
                  <code v-pre>{ngay}</code> và <code v-pre>{ngay_gui}</code> (ngày gửi tin).
                  Mẫu “Đơn đã duyệt, bắt đầu soạn” dùng thêm <code v-pre>{ngay_giao_du_kien}</code>. Ngày giao dự kiến
                  được tính từ lúc Cloudify xác nhận đơn đã duyệt và cấu hình tại
                  <router-link :to="{ name: 'settings', params: { tenantId }, query: { tab: 'work-calendar' } }">Cài đặt → Lịch làm việc</router-link>.
                  Mẫu đóng gói dùng thêm <code v-pre>{phieu_xuat}</code>.
                  Để trống để dùng mẫu mặc định. Mẫu duyệt mặc định tự chèn ngày giao dự kiến khi đã cài đặt lịch giao hàng.
                </CloudifySettingsHelp>
              </div>
              <p>Bật mốc nào thì khách nhận tin ở mốc đó. Bấm vào một mốc để sửa mẫu tin.</p>
            </header>
            <v-alert v-if="ordersOff" type="warning" variant="tonal" density="compact" class="settings-note mb-3" data-testid="orders-off">{{ ordersOff }}</v-alert>
            <div class="settings-rows">
              <CloudifyNoticeRow
                v-for="notice in orderNotices"
                :key="notice.field"
                v-model:template="form[notice.field]"
                :enabled="form.notify_kinds.includes(notice.kind)"
                :open="openNotice === notice.field"
                v-bind="notice.row"
                :readonly="readonly"
                :switch-testid="`notice-switch-${notice.kind}`"
                @update:enabled="on => setKind(form.notify_kinds, notice.kind, on)"
                @update:open="open => openNotice = open ? notice.field : ''"
              />
            </div>
          </section>

          <section v-show="section === 'delivery'" class="settings-section" aria-labelledby="cloudify-settings-delivery">
            <header class="settings-head">
              <div class="d-flex align-center ga-1">
                <h3 id="cloudify-settings-delivery">Báo tiến độ giao hàng</h3>
                <CloudifySettingsHelp title="Báo giao hàng theo bảng kê và đơn vị vận chuyển">
                  <p class="mb-2">
                    Thông báo 3.1: khi phiếu xuất của khách được thêm vào bảng kê giao hàng trên Cloudify, CQA coi là hàng đang đi giao và nhắn khách.
                    Khi bảng kê chuyển sang hoàn thành, CQA có thể gửi thông báo đã giao. Lần quét đầu chỉ ghi nhận, không nhắn. Dòng lên bảng kê
                    quá 6 giờ mới được phát hiện thì không nhắn nữa.
                  </p>
                  <p class="mb-2">
                    Thông báo 3.2: đơn không có trên bảng kê mà gửi qua đơn vị vận chuyển (trang Vận chuyển, ví dụ Goship). Khi ĐVVC lấy hàng,
                    CQA nhắn khách mã vận đơn và tên ĐVVC. Vận đơn được nối với đơn Cloudify qua mã đơn nhân viên nhập lúc tạo vận đơn hoặc lúc gán định danh.
                    Đơn đã lên bảng kê thì chỉ gửi 3.1.
                  </p>
                  Các mốc chọn độc lập và gửi vào cùng nhóm Zalo như tin báo đơn hàng. Biến dùng được: <code v-pre>{ma_don}</code>, <code v-pre>{khach_hang}</code>,
                  <code v-pre>{so_bang_ke}</code>, <code v-pre>{phieu_xuat}</code>, <code v-pre>{nha_van_chuyen}</code>, <code v-pre>{nguoi_giao}</code>,
                  <code v-pre>{dia_chi}</code>, <code v-pre>{tien_thu}</code>, <code v-pre>{trang_thai_giao}</code>, <code v-pre>{trang_thai_cu}</code>,
                  <code v-pre>{ngay}</code>; riêng 3.2 có thêm <code v-pre>{ma_van_don}</code> và <code v-pre>{link_theo_doi}</code>. Để trống để dùng mẫu mặc định.
                </CloudifySettingsHelp>
              </div>
              <p>Đơn có trên bảng kê dùng TB3.1. Đơn gửi qua đơn vị vận chuyển (ĐVVC) dùng TB3.2.</p>
            </header>
            <v-alert v-if="deliveryOff" type="warning" variant="tonal" density="compact" class="settings-note mb-3" data-testid="delivery-off">{{ deliveryOff }}</v-alert>
            <div class="settings-rows">
              <CloudifyNoticeRow
                v-for="notice in deliveryNotices"
                :key="notice.field"
                v-model:template="form[notice.field]"
                :enabled="form.delivery_notify_kinds.includes(notice.kind)"
                :open="openNotice === notice.field"
                v-bind="notice.row"
                :readonly="readonly"
                :switch-testid="`notice-switch-${notice.kind}`"
                @update:enabled="on => setKind(form.delivery_notify_kinds, notice.kind, on)"
                @update:open="open => openNotice = open ? notice.field : ''"
              />
            </div>
          </section>

          <section v-show="section === 'owners'" class="settings-section" aria-labelledby="cloudify-settings-owners">
            <header class="settings-head">
              <div class="d-flex align-center ga-1">
                <h3 id="cloudify-settings-owners">Nhóm có chủ nhóm</h3>
                <CloudifySettingsHelp title="Nhóm có chủ nhóm">
                  Chọn chủ nhóm ở CRM › Nhóm (chỉ khách đã xác thực). Với nhóm có chủ, tin báo đơn trong nhóm dùng mẫu không giá,
                  và mỗi chủ nhóm nhận riêng một tin có giá kèm phiếu QR thanh toán, qua Zalo OA hoặc Zalo cá nhân đang phục vụ nhóm.
                  Tin riêng luôn mở đầu bằng <code>{{ ownerPrefix }}</code> và bot không trả lời trong luồng riêng này.
                  Không nhắn riêng được (chủ nhóm chưa quan tâm OA, chưa liên kết Zalo cá nhân) thì CQA báo nhân viên qua nhóm/người nhận
                  cảnh báo handoff của kênh để xử lý tay. Biến thêm: <code v-pre>{chi_tiet}</code> (danh sách hàng không giá),
                  <code v-pre>{chi_tiet_co_gia}</code> (có đơn giá, thành tiền), <code v-pre>{nhom}</code> (tên nhóm),
                  <code v-pre>{giu_don_cong_no}</code> (cảnh báo giữ đơn trong tin riêng cho chủ nhóm khi có đơn mới).
                  Đơn được sửa chỉ gửi chủ nhóm khi đã bật sự kiện "Đơn được sửa".
                </CloudifySettingsHelp>
              </div>
              <p>Trong nhóm gửi đơn không giá, chủ nhóm nhận riêng tin có giá.</p>
            </header>
            <v-alert v-if="ownersOff" type="warning" variant="tonal" density="compact" class="settings-note mb-3" data-testid="owners-off">{{ ownersOff }}</v-alert>
            <template v-for="group in ownerNotices" :key="group.title">
              <h4 class="cqa-panel-title">{{ group.title }}</h4>
              <div class="settings-rows">
                <CloudifyNoticeRow
                  v-for="notice in group.notices"
                  :key="notice.field"
                  v-model:template="form[notice.field]"
                  :open="openNotice === notice.field"
                  v-bind="notice.row"
                  :hint="notice.field === 'template_owner_created' ? `Luôn mở đầu bằng ${ownerPrefix}, CQA tự thêm nếu thiếu.` : undefined"
                  :readonly="readonly"
                  @update:open="open => openNotice = open ? notice.field : ''"
                />
              </div>
            </template>
          </section>

          <div v-show="section === 'payment'" class="settings-section">
            <CloudifyPaymentProfiles
              v-model:profiles="paymentProfiles"
              v-model:receipt-profile-id="receiptProfileId"
              v-model:dropship-profile-id="dropshipProfileId"
              :tenant-id="tenantId"
              :disabled="readonly || !data || saving"
            />
          </div>

          <section v-if="canManageDebtHold" v-show="section === 'debt'" class="settings-section" aria-labelledby="cloudify-settings-debt" data-testid="debt-hold-settings">
            <header class="settings-head">
              <div class="d-flex align-center ga-1">
                <h3 id="cloudify-settings-debt">Giữ đơn khi nợ quá hạn</h3>
                <CloudifySettingsHelp title="Giữ đơn khi nợ quá hạn">
                  Chế độ chạy thử chỉ cảnh báo nhân viên. Khi bật giữ đơn, CQA vẫn ghi đơn lên Cloudify ở trạng thái chờ duyệt,
                  đánh dấu để nhân viên xử lý và báo khách thanh toán. Ngay trước khi duyệt qua bot, CQA kiểm tra lại dữ liệu thật:
                  bất kỳ khoản quá hạn nào hoặc lỗi không xác minh được đều dừng duyệt. Ngưỡng và danh sách miễn bên dưới chỉ áp dụng
                  cho cảnh báo lúc lên đơn.
                </CloudifySettingsHelp>
              </div>
            </header>
            <v-alert
              v-if="debtHoldError"
              type="error"
              variant="tonal"
              density="compact"
              class="mb-3"
              data-testid="debt-hold-error"
            >
              {{ debtHoldError }}
            </v-alert>
            <v-alert
              v-if="debtHoldHealth?.report_configured === false || debtHoldResult?.reason === 'not_configured'"
              type="warning"
              variant="tonal"
              density="compact"
              class="mb-3"
              data-testid="debt-hold-not-configured"
            >
              {{ debtHoldHealth?.report_issue === 'invalid_config'
                ? 'Chưa đọc được cấu hình tác vụ Báo cáo công nợ khách hàng.'
                : 'Chưa có tác vụ Báo cáo công nợ khách hàng.' }}
              Bot vẫn nhận đơn. Khi bật giữ đơn, bot dừng duyệt nếu chưa xác minh được công nợ.
            </v-alert>
            <v-alert
              v-if="(debtHoldHealth?.unknown_due_last_24h || 0) > 0"
              type="warning"
              variant="tonal"
              density="compact"
              class="mb-3"
              data-testid="debt-hold-unknown-due-count"
            >
              {{ debtHoldHealth?.unknown_due_last_24h }} lần kiểm tra trong 24 giờ qua có khoản chưa xác định được hạn thanh toán.
            </v-alert>
            <v-select
              :readonly="readonly" v-model="debtHoldForm.mode"
              :items="debtHoldModes"
              label="Chế độ"
              density="compact"
              variant="outlined"
              :disabled="debtHoldSaving"
              data-testid="debt-hold-mode"
            />
            <v-row dense>
              <v-col cols="12" sm="6">
                <v-text-field
                  :readonly="readonly" v-model.number="debtHoldForm.min_overdue_days"
                  type="number"
                  min="1"
                  label="Cảnh báo từ số ngày quá hạn"
                  density="compact"
                  variant="outlined"
                />
              </v-col>
              <v-col cols="12" sm="6">
                <v-text-field
                  :readonly="readonly" v-model.number="debtHoldForm.min_overdue_amount"
                  type="number"
                  min="0"
                  label="Cảnh báo từ số tiền quá hạn (theo loại tiền báo cáo)"
                  density="compact"
                  variant="outlined"
                />
              </v-col>
            </v-row>
            <v-text-field
              :readonly="readonly" v-model="debtHoldExemptCodes"
              label="Mã KH miễn cảnh báo"
              hint="Phân cách bằng dấu phẩy. Chỉ miễn cảnh báo lúc lên đơn. Khi bật, bước duyệt vẫn kiểm tra mọi khoản quá hạn."
              persistent-hint
              density="compact"
              variant="outlined"
              class="mb-3"
            />
            <v-sheet rounded border class="pa-3 mb-3">
              <div class="text-body-2 font-weight-medium mb-2">Thử với mã khách Cloudify</div>
              <div class="d-flex ga-2 align-start">
                <v-text-field
                  :readonly="readonly" v-model="debtHoldCustomerCode"
                  label="Mã KH"
                  density="compact"
                  variant="outlined"
                  hide-details
                  data-testid="debt-hold-customer-code"
                  @keyup.enter="testDebtHold"
                />
                <v-btn
                  color="primary"
                  variant="tonal"
                  :loading="debtHoldTesting"
                  :disabled="!debtHoldCustomerCode.trim()"
                  data-testid="test-debt-hold"
                  v-if="!readonly" @click="testDebtHold"
                >
                  Kiểm tra
                </v-btn>
              </div>
              <v-alert
                v-if="debtHoldResult"
                :type="debtHoldResult.blocked ? 'warning' : 'info'"
                variant="tonal"
                density="compact"
                class="mt-3"
                data-testid="debt-hold-result"
              >
                <div>
                  Kết quả: {{ debtHoldReasonText(debtHoldResult.reason) }}
                  <template v-if="debtHoldResult.overdue_amount > 0">
                    · Quá hạn {{ formatMoney(debtHoldResult.overdue_amount, debtHoldResult.currency) }}
                    · {{ debtHoldResult.max_overdue_days }} ngày
                  </template>
                </div>
                <div v-if="debtHoldResult.unknown_due_amount > 0" class="mt-1">
                  Chưa xác định được hạn thanh toán: {{ formatMoney(debtHoldResult.unknown_due_amount, debtHoldResult.currency) }}.
                </div>
                <div v-if="debtHoldResult.estimated" class="mt-1">
                  Hạn nợ đang được ước tính từ chứng từ bán hàng.
                </div>
              </v-alert>
            </v-sheet>
          </section>

          <section v-show="section === 'connection'" class="settings-section" aria-labelledby="cloudify-settings-scan">
            <header class="settings-head">
              <div class="d-flex align-center ga-1">
                <h3 id="cloudify-settings-scan">Chu kỳ và phạm vi quét</h3>
                <CloudifySettingsHelp title="Chu kỳ và phạm vi quét">
                  CQA quét đơn trong khoảng ngày đã chọn để phát hiện đơn mới hoặc đơn đổi trạng thái. Lần quét đầu tiên chỉ ghi nhận thay đổi.
                </CloudifySettingsHelp>
              </div>
            </header>
            <v-row dense>
              <v-col cols="12" sm="6">
                <v-text-field
                  :readonly="readonly" v-model.number="form.poll_seconds"
                  type="number"
                  min="15"
                  max="3600"
                  label="Chu kỳ quét (giây)"
                  density="compact"
                  variant="outlined"
                />
              </v-col>
              <v-col cols="12" sm="6">
                <v-text-field
                  :readonly="readonly" v-model.number="form.window_days"
                  type="number"
                  min="1"
                  max="60"
                  label="Quét đơn trong (ngày)"
                  density="compact"
                  variant="outlined"
                />
              </v-col>
            </v-row>

            <header class="settings-head">
              <div class="d-flex align-center ga-1">
                <h3 id="cloudify-settings-webhook">Webhook</h3>
                <CloudifySettingsHelp title="Webhook Cloudify">
                  Nếu Cloudify hỗ trợ “Automated Action → Send Webhook Notification” cho đơn bán hàng, dán URL này vào đó.
                  CQA đọc lại đơn ngay khi nhận tín hiệu.
                </CloudifySettingsHelp>
              </div>
            </header>
            <div class="d-flex align-center ga-2 mb-6">
              <v-text-field
                :model-value="webhookUrl || (data?.webhook.has_secret ? 'Đã tạo. Tạo lại để xem URL mới.' : 'Chưa tạo')"
                readonly
                density="compact"
                variant="outlined"
                hide-details
                aria-label="URL webhook"
                :append-inner-icon="webhookUrl ? 'mdi-content-copy' : undefined"
                @click:append-inner="copy"
              />
              <v-btn variant="tonal" :loading="rotating" v-if="canRotateWebhook" @click="rotate">
                {{ data?.webhook.has_secret ? 'Tạo lại' : 'Tạo URL' }}
              </v-btn>
            </div>

            <header class="settings-head"><h3>Nguồn bảng kê giao hàng</h3></header>
            <v-text-field
              :readonly="readonly" v-model="form.delivery_endpoint"
              label="API bảng kê (không bắt buộc)"
              hint="Để trống: CQA đọc bảng kê trực tiếp từ Cloudify. Chỉ điền khi Cloudify mở API REST riêng, ví dụ giao_hang_bang_ke/search."
              persistent-hint
              density="compact"
              variant="outlined"
            />
          </section>

          <section v-show="section === 'events'" class="settings-section" aria-labelledby="cloudify-settings-events">
            <header class="settings-head"><h3 id="cloudify-settings-events">Thay đổi gần đây</h3></header>
            <CloudifyOrderWatchEvents
              :events="data?.events ?? []"
              :provinces="data?.delivery_provinces ?? {}"
              :unknown-extra-days="data?.delivery_unknown_extra_days ?? 0"
            />
          </section>
        </div>
      </div>

      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mx-4 my-2 flex-grow-0 flex-shrink-0" role="alert">
        {{ error }}
        <v-btn v-if="paymentConflict" variant="text" size="small" class="mt-1" @click="load()">
          Tải lại và bỏ bản nháp
        </v-btn>
      </v-alert>
      <v-card-actions>
        <span class="cqa-state is-warning settings-unsaved" role="status" data-testid="unsaved-sections">{{ unsavedText }}</span>
        <v-btn variant="text" @click="panelOpen = false">Đóng</v-btn>
        <template v-if="!readonly">
          <v-btn
            v-if="canManageDebtHold"
            v-show="section === 'debt'"
            color="primary"
            variant="flat"
            :loading="debtHoldSaving"
            :disabled="!debtHoldLoaded || debtHoldSaving"
            data-testid="save-debt-hold"
            @click="saveDebtHold"
          >
            Lưu giữ đơn
          </v-btn>
          <v-btn
            v-show="section !== 'debt'"
            color="primary"
            variant="flat"
            :loading="saving"
            :disabled="!data || saving"
            data-testid="save-watch"
            @click="save(true)"
          >
            Lưu cấu hình
          </v-btn>
        </template>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, shallowRef, reactive, computed, onMounted, watch } from 'vue'
import { isAxiosError } from 'axios'
import api from '../api'
import { formatTime } from './agent-sessions/sessionFormat'
import CloudifyOrderWatchEvents, { type CloudifyWatchEvent } from './CloudifyOrderWatchEvents.vue'
import { orderNoticeKinds as kindItems } from './cloudifyOrderWatchKinds'
import CloudifyPaymentProfiles, { type CloudifyPaymentProfile } from './CloudifyPaymentProfiles.vue'
import CloudifySettingsHelp from './CloudifySettingsHelp.vue'
import CloudifyNoticeRow from './CloudifyNoticeRow.vue'
import { orderNotices, deliveryNotices, ownerNotices } from './cloudifyNoticeTemplates'
import { useTenantEventRefresh } from '../composables/useTenantEvents'
import { useAuthStore } from '../stores/auth'
import { ZALO_LOGO_URL } from '../utils/channel'

const props = defineProps<{ tenantId: string; readonly?: boolean }>()
const authStore = useAuthStore()

interface WatchStatus { seeded_at: string | null; last_poll_at: string | null; last_ok_at: string | null; last_error: string; last_count: number }

interface WatchData {
  settings: Record<string, any> & Partial<{
    payment_profiles: CloudifyPaymentProfile[]
    receipt_payment_profile_id: string
    dropship_payment_profile_id: string
    payment_profiles_revision: string
  }>
  status: WatchStatus
  delivery_status?: WatchStatus
  webhook: { has_secret: boolean; path: string }
  events: CloudifyWatchEvent[]
  delivery_provinces?: Record<string, string>
  delivery_unknown_extra_days?: number
}

interface DebtHoldSettings {
  mode: 'off' | 'staff_only' | 'on'
  min_overdue_days: number
  min_overdue_amount: number
  exempt_customer_codes: string[]
}

interface DebtHoldHealth {
  report_configured: boolean
  report_issue?: string
  unknown_due_last_24h: number
}

interface DebtHoldResponse {
  settings: DebtHoldSettings
  health: DebtHoldHealth
}

interface DebtHoldResult {
  currency?: string
  mode: DebtHoldSettings['mode']
  blocked: boolean
  reason: string
  overdue_amount: number
  unknown_due_amount: number
  max_overdue_days: number
  oldest_due_date: string
  closing_balance: number
  estimated: boolean
}

const debtHoldModes = [
  { title: 'Tắt', value: 'off' },
  { title: 'Chạy thử · chỉ cảnh báo nhân viên', value: 'staff_only' },
  { title: 'Bật giữ đơn', value: 'on' },
]
const canRotateWebhook = computed(() => !props.readonly && authStore.tenantPerms.role === 'owner')
const canManageDebtHold = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const data = ref<WatchData | null>(null)
const form = reactive<Record<string, any>>({
  watch_enabled: false, notify_enabled: false, notify_kinds: ['created', 'status_changed'], window_days: 7, poll_seconds: 30,
  template_created: '', template_order_approved: '', template_order_packed: '', template_status_changed: '', template_updated: '',
  delivery_watch_enabled: false, delivery_notify_enabled: false, delivery_notify_kinds: ['delivery_started'],
  template_delivery_started: '', template_delivery_carrier: '', template_delivery_completed: '', template_delivery_status: '', delivery_endpoint: '',
  owner_notify_enabled: true, template_owner_created: '', template_owner_updated: '',
  template_group_created: '', template_group_updated: '',
})
const ownerPrefix = computed(() => data.value?.settings.owner_notice_prefix || '[THÔNG BÁO TỰ ĐỘNG]')
const paymentProfiles = ref<CloudifyPaymentProfile[]>([])
const receiptProfileId = ref('')
const dropshipProfileId = ref('')
const savedPayment = ref('')
let paymentRevision = ''
const paymentConflict = ref(false)
const error = ref('')
const loadError = ref('')
const saving = ref(false)
const polling = ref(false)
const rotating = ref(false)
const webhookUrl = ref('')
const panelOpen = ref(false)
const panelActivator = shallowRef<HTMLElement>()
const debtHoldForm = reactive<DebtHoldSettings>({
  mode: 'off',
  min_overdue_days: 1,
  min_overdue_amount: 0,
  exempt_customer_codes: [],
})
const debtHoldExemptCodes = ref('')
const debtHoldLoaded = ref(false)
const debtHoldSaving = ref(false)
const debtHoldTesting = ref(false)
const debtHoldCustomerCode = ref('')
const debtHoldResult = ref<DebtHoldResult | null>(null)
const debtHoldError = ref('')
const debtHoldHealth = ref<DebtHoldHealth | null>(null)

// The settings dialog: one section at a time, and one notice open in it.
const section = ref('orders')
const openNotice = ref('')
const settingsPane = ref<HTMLElement>()
const switchedOn = (kinds: string[], notices: { kind: string }[]) => notices.filter(notice => kinds.includes(notice.kind)).length
const sectionGroups = computed(() => {
  const count = (on: number, total: number) => ({ note: `${on}/${total}`, noteLabel: `Đang bật ${on} trên ${total} mốc` })
  return [
    { title: 'Tin gửi khách', items: [
      { key: 'orders', title: 'Đơn hàng', icon: 'mdi-package-variant-closed', ...count(switchedOn(form.notify_kinds, orderNotices), orderNotices.length) },
      { key: 'delivery', title: 'Giao hàng', icon: 'mdi-truck-delivery-outline', ...count(switchedOn(form.delivery_notify_kinds, deliveryNotices), deliveryNotices.length) },
      { key: 'owners', title: 'Nhóm có chủ nhóm', icon: 'mdi-account-tie-outline' },
    ] },
    { title: 'Thanh toán', items: [
      { key: 'payment', title: 'VietQR thanh toán', icon: 'mdi-qrcode' },
      ...(canManageDebtHold.value ? [{ key: 'debt', title: 'Giữ đơn khi nợ quá hạn', icon: 'mdi-cash-lock' }] : []),
    ] },
    { title: 'Hệ thống', items: [
      { key: 'connection', title: 'Quét và webhook', icon: 'mdi-radar' },
      { key: 'events', title: 'Thay đổi gần đây', icon: 'mdi-history' },
    ] },
  ] as { title: string; items: { key: string; title: string; icon: string; note?: string; noteLabel?: string }[] }[]
})
const sectionItems = computed(() => sectionGroups.value.flatMap(group => group.items)
  .map(item => ({ title: item.title, value: item.key, props: { prependIcon: item.icon } })))
const sectionIcon = computed(() => sectionItems.value.find(item => item.value === section.value)?.props.prependIcon)
watch(section, () => { if (settingsPane.value) settingsPane.value.scrollTop = 0 })
watch(canManageDebtHold, allowed => { if (!allowed && section.value === 'debt') section.value = 'orders' })

// Each section saves with the same button, so say which ones still hold a draft.
const sectionFields: Record<string, string[]> = {
  orders: ['notify_kinds', ...orderNotices.map(notice => notice.field)],
  delivery: ['delivery_notify_kinds', ...deliveryNotices.map(notice => notice.field)],
  owners: ownerNotices.flatMap(group => group.notices.map(notice => notice.field)),
  connection: ['poll_seconds', 'window_days', 'delivery_endpoint'],
}
const savedForm = ref<Record<string, string>>({})
const savedDebtHold = ref('')
// The order in which milestones were picked is no change.
const draftOf = (key: string) => JSON.stringify(Array.isArray(form[key]) ? [...form[key]].sort() : form[key])
const debtHoldDraft = () => JSON.stringify([debtHoldForm.mode, debtHoldForm.min_overdue_days, debtHoldForm.min_overdue_amount, debtHoldExemptCodes.value])
const unsaved = computed(() => {
  const keys = new Set<string>()
  if (!data.value) return keys
  for (const [key, fields] of Object.entries(sectionFields)) {
    if (fields.some(field => draftOf(field) !== savedForm.value[field])) keys.add(key)
  }
  const payment = normalizePayment(paymentProfiles.value, receiptProfileId.value, dropshipProfileId.value)
  if (JSON.stringify(payment) !== savedPayment.value) keys.add('payment')
  if (debtHoldLoaded.value && debtHoldDraft() !== savedDebtHold.value) keys.add('debt')
  return keys
})
const unsavedText = computed(() => {
  const titles = sectionItems.value.filter(item => unsaved.value.has(item.value)).map(item => item.title)
  return titles.length ? `Chưa lưu: ${titles.join(', ')}` : ''
})

// Switches outside this dialog hold back the notices of a section. Read what is
// saved, not the form: a switch whose save failed changed nothing.
const isOff = (key: string) => data.value?.settings[key] === false
const WATCH = '“Theo dõi đơn hàng Cloudify”'
const NOTIFY = '“Nhắn Zalo cho khách khi có thay đổi”'
const OWNER = '“Gửi đơn có giá riêng cho chủ nhóm”'
const ordersOff = computed(() => {
  if (isOff('watch_enabled')) return `Chưa gửi các tin này vì công tắc ${WATCH} đang tắt ở thẻ bên ngoài.`
  if (!isOff('notify_enabled')) return ''
  // Owners are told about a new order whether or not their group is.
  return `Chưa gửi các tin này cho khách vì công tắc ${NOTIFY} đang tắt ở thẻ bên ngoài.`
    + (isOff('owner_notify_enabled') ? '' : ' Chủ nhóm vẫn nhận tin riêng khi có đơn mới.')
})
const deliveryOff = computed(() => {
  const off = isOff('delivery_watch_enabled') ? 'Theo dõi bảng kê giao hàng' : isOff('delivery_notify_enabled') ? 'Nhắn khách theo tiến độ bảng kê' : ''
  return off && `Chưa gửi các tin này cho khách vì công tắc “${off}” đang tắt ở thẻ bên ngoài.`
})
const ownersOff = computed(() => {
  if (isOff('watch_enabled')) return `Chưa gửi các tin này vì công tắc ${WATCH} đang tắt ở thẻ bên ngoài.`
  if (isOff('notify_enabled') && isOff('owner_notify_enabled')) return `Chưa gửi các tin này vì công tắc ${NOTIFY} và ${OWNER} đang tắt ở thẻ bên ngoài.`
  if (isOff('notify_enabled')) return `Công tắc ${NOTIFY} đang tắt ở thẻ bên ngoài, nên hiện chỉ gửi tin riêng cho chủ nhóm khi có đơn mới.`
  if (isOff('owner_notify_enabled')) return `Chưa gửi tin riêng cho chủ nhóm vì công tắc ${OWNER} đang tắt ở thẻ bên ngoài.`
  return ''
})

function setKind(kinds: string[], kind: string, on: boolean | undefined) {
  const at = kinds.indexOf(kind)
  if (on && at < 0) kinds.push(kind)
  if (!on && at >= 0) kinds.splice(at, 1)
}

function openPanel(event: MouseEvent) {
  panelActivator.value = event.currentTarget as HTMLElement
  panelOpen.value = true
  if (canManageDebtHold.value && !debtHoldLoaded.value) loadDebtHold()
}

function applyDebtHold({ settings, health }: DebtHoldResponse) {
  Object.assign(debtHoldForm, settings)
  debtHoldHealth.value = health
  debtHoldExemptCodes.value = (settings.exempt_customer_codes || []).join(', ')
  debtHoldLoaded.value = true
  savedDebtHold.value = debtHoldDraft()
}

async function loadDebtHold() {
  debtHoldError.value = ''
  try {
    const { data: settings } = await api.get<DebtHoldResponse>(`/tenants/${props.tenantId}/cloudify-orders/debt-hold`)
    applyDebtHold(settings)
  } catch (err) {
    debtHoldError.value = message(err, 'Không tải được cấu hình giữ đơn.')
  }
}

async function saveDebtHold() {
  if (props.readonly) return
  debtHoldSaving.value = true
  debtHoldError.value = ''
  try {
    const exempt_customer_codes = debtHoldExemptCodes.value.split(',').map(code => code.trim()).filter(Boolean)
    const { data: settings } = await api.put<DebtHoldResponse>(`/tenants/${props.tenantId}/cloudify-orders/debt-hold`, {
      ...debtHoldForm,
      min_overdue_days: Number(debtHoldForm.min_overdue_days),
      min_overdue_amount: Number(debtHoldForm.min_overdue_amount),
      exempt_customer_codes,
    })
    applyDebtHold(settings)
  } catch (err) {
    debtHoldError.value = message(err, 'Không lưu được cấu hình giữ đơn.')
  } finally {
    debtHoldSaving.value = false
  }
}

async function testDebtHold() {
  if (props.readonly) return
  const customer_code = debtHoldCustomerCode.value.trim()
  if (!customer_code) return
  debtHoldTesting.value = true
  debtHoldError.value = ''
  debtHoldResult.value = null
  try {
    const { data: result } = await api.post<DebtHoldResult>(`/tenants/${props.tenantId}/cloudify-orders/debt-hold/test`, {
      customer_code,
      settings: {
        ...debtHoldForm,
        min_overdue_days: Number(debtHoldForm.min_overdue_days),
        min_overdue_amount: Number(debtHoldForm.min_overdue_amount),
        exempt_customer_codes: debtHoldExemptCodes.value.split(',').map(code => code.trim()).filter(Boolean),
      },
    })
    debtHoldResult.value = result
  } catch (err) {
    debtHoldError.value = message(err, 'Không kiểm tra được công nợ của mã khách này.')
  } finally {
    debtHoldTesting.value = false
  }
}

function debtHoldReasonText(reason: string) {
  return ({
    overdue_debt: 'Có công nợ quá hạn đạt ngưỡng cảnh báo',
    under_threshold: 'Công nợ quá hạn chưa đạt ngưỡng cảnh báo',
    exempt: 'Mã khách được miễn cảnh báo lúc lên đơn',
    off: 'Tính năng đang tắt',
    not_configured: 'Chưa cấu hình tác vụ Báo cáo công nợ',
    unknown_due: 'Có công nợ nhưng chưa xác định được hạn thanh toán',
    erp_error: 'Chưa đọc được dữ liệu công nợ từ Cloudify',
    no_records: 'Cloudify không trả chứng từ cho mã khách này',
    no_overdue_debt: 'Không có công nợ quá hạn',
  } as Record<string, string>)[reason] || reason
}

function formatMoney(amount: number, currency = 'VND') {
  return new Intl.NumberFormat('vi-VN', { style: 'currency', currency }).format(amount)
}

const statusColor = computed(() => {
  const settings = data.value?.settings
  if (!settings?.watch_enabled && !settings?.delivery_watch_enabled) return 'grey'
  return data.value?.status.last_error || data.value?.delivery_status?.last_error ? 'warning' : 'success'
})

const deliveryStatusText = computed(() => {
  const status = data.value?.delivery_status
  if (form.delivery_watch_enabled && status?.last_ok_at) {
    return `Quét lúc ${fmt(status.last_ok_at)} · ${status.last_count} dòng bảng kê trong 3 ngày`
  }
  if (form.delivery_watch_enabled) return 'Đang chờ lần quét đầu tiên…'
  return 'Phát hiện đơn vừa lên bảng kê (hàng đang đi giao) để báo khách'
})

const selectedKindsText = computed(() => {
  if (!form.notify_kinds || form.notify_kinds.length === 0) return 'Chưa chọn loại nào'
  if (form.notify_kinds.length === kindItems.length) return 'Tất cả loại sự kiện'
  return form.notify_kinds.map((k: string) => kindItems.find(item => item.value === k)?.title || k).join(', ')
})

function toggleKind(kind: string) {
  const idx = form.notify_kinds.indexOf(kind)
  if (idx >= 0) {
    form.notify_kinds.splice(idx, 1)
  } else {
    form.notify_kinds.push(kind)
  }
  save()
}

function normalizePayment(profiles: CloudifyPaymentProfile[], receiptId: string, dropshipId: string) {
  return {
    payment_profiles: profiles.map(profile => ({
      id: profile.id,
      name: profile.name.trim(),
      description: profile.description.trim(),
      bankBin: profile.bankBin.trim(),
      accountNo: profile.accountNo.trim(),
      accountName: profile.accountName.trim(),
    })),
    receipt_payment_profile_id: receiptId,
    dropship_payment_profile_id: dropshipId,
  }
}

function apply(d: WatchData, syncPayment = true) {
  data.value = d
  const {
    payment_profiles, receipt_payment_profile_id, dropship_payment_profile_id, payment_profiles_revision,
    payment_bank_bin: _bank, payment_account_no: _account, payment_account_name: _name,
    owner_notice_prefix: _prefix, ...watchSettings
  } = d.settings
  Object.assign(form, watchSettings)
  savedForm.value = Object.fromEntries(Object.keys(form).map(key => [key, draftOf(key)]))
  if (syncPayment) {
    const payment = normalizePayment(payment_profiles ?? [], receipt_payment_profile_id ?? '', dropship_payment_profile_id ?? '')
    savedPayment.value = JSON.stringify(payment)
    paymentProfiles.value = payment.payment_profiles
    receiptProfileId.value = payment.receipt_payment_profile_id
    dropshipProfileId.value = payment.dropship_payment_profile_id
    paymentRevision = payment_profiles_revision ?? ''
    if (paymentConflict.value) error.value = ''
    paymentConflict.value = false
  }
}

function fmt(s: string | null) {
  return formatTime(s ?? undefined, 'vi')
}

function message(err: any, fallback: string) {
  return err?.response?.data?.error || fallback
}

let watchRequest = 0
let appliedWatchRequest = 0
let settingsRevision = 0

async function load(syncForm = true) {
  if (!props.tenantId) return
  const tenantID = props.tenantId
  const request = ++watchRequest
  const revision = settingsRevision
  try {
    const { data: d } = await api.get<WatchData>(`/tenants/${tenantID}/cloudify-orders`)
    if (tenantID !== props.tenantId || request < appliedWatchRequest) return
    appliedWatchRequest = request
    if (data.value && revision !== settingsRevision) {
      data.value = { ...data.value, status: d.status, delivery_status: d.delivery_status, events: d.events }
    } else if (syncForm || !data.value) apply(d)
    else data.value = d
    loadError.value = ''
  } catch (err) {
    if (tenantID === props.tenantId && request >= appliedWatchRequest && (syncForm || !data.value)) {
      loadError.value = message(err, 'Không tải được cấu hình báo đơn hàng.')
    }
  }
}

useTenantEventRefresh(() => props.tenantId, 'cloudify_orders_updated', () => load(false))

async function save(fromDialog = false) {
  if (props.readonly) return
  if (saving.value) return
  const payment = normalizePayment(paymentProfiles.value, receiptProfileId.value, dropshipProfileId.value)
  const includePayment = fromDialog && JSON.stringify(payment) !== savedPayment.value
  saving.value = true
  error.value = ''
  const request = ++watchRequest
  try {
    const { data: d } = await api.put<WatchData>(`/tenants/${props.tenantId}/cloudify-orders`, {
      ...form,
      window_days: Number(form.window_days),
      poll_seconds: Number(form.poll_seconds),
      ...(includePayment ? { ...payment, payment_profiles_revision: paymentRevision } : {}),
    })
    settingsRevision++
    if (data.value && appliedWatchRequest > request) {
      apply({ ...d, status: data.value.status, delivery_status: data.value.delivery_status, events: data.value.events }, fromDialog)
    } else {
      appliedWatchRequest = request
      apply(d, fromDialog)
    }
  } catch (err) {
    paymentConflict.value = includePayment && isAxiosError(err) && err.response?.status === 409
    error.value = message(err, 'Không lưu được cấu hình.')
  } finally {
    saving.value = false
  }
}

async function pollNow() {
  if (props.readonly) return
  polling.value = true
  try {
    await api.post(`/tenants/${props.tenantId}/cloudify-orders/poll`)
  } catch (err) {
    error.value = message(err, 'Không gửi được yêu cầu quét.')
  } finally {
    polling.value = false
  }
}

async function rotate() {
  if (props.readonly) return
  rotating.value = true
  try {
    const { data: d } = await api.post(`/tenants/${props.tenantId}/cloudify-orders/webhook-secret`)
    webhookUrl.value = window.location.origin + d.path
    settingsRevision++
    if (data.value) data.value.webhook.has_secret = true
  } catch (err) {
    error.value = message(err, 'Không tạo được URL webhook.')
  } finally {
    rotating.value = false
  }
}

function copy() {
  if (webhookUrl.value) navigator.clipboard?.writeText(webhookUrl.value)
}

onMounted(load)

defineExpose({ load })
</script>

<style scoped>
.cloudify-settings {
  container: cloudify-settings / inline-size;
  display: flex;
  /* Vuetify sizes the card of a dialog by its flex basis; let the height count. */
  flex: 0 1 auto;
  flex-direction: column;
  height: min(720px, calc(100dvh - 48px));
}
.cloudify-settings > :deep(.v-card-title) { flex: none; flex-wrap: nowrap; }
.cloudify-settings h2 { margin: 0; font: inherit; }
.settings-channel {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  color: var(--cqa-muted);
  font-size: 0.8125rem;
  font-weight: 400;
}
.settings-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
  border-top: 1px solid var(--cqa-line);
}
.settings-select { flex: none; padding: 14px 16px 2px; }
.settings-nav { display: none; }
.settings-pane {
  flex: 1;
  min-width: 0;
  min-height: 0;
  padding: 16px;
  overflow: hidden auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}
.settings-section { max-width: 760px; animation: settings-in 0.18s ease-out; }
@keyframes settings-in { from { opacity: 0; translate: 0 6px; } }

.settings-head { margin-bottom: 12px; }
.settings-pane :deep(h3) { margin: 0; font-size: 1rem; font-weight: 650; line-height: 1.5; letter-spacing: normal; }
.settings-head p { margin: 0; color: var(--cqa-muted); font-size: 0.8125rem; line-height: 1.5; }
.settings-note :deep(.v-alert__content) { color: rgb(var(--v-theme-on-surface)); font-size: 0.875rem; line-height: 1.5; }
.settings-rows { display: grid; gap: 8px; }
.settings-rows + .cqa-panel-title { margin-top: 18px; }
.settings-unsaved { flex: 1; min-width: 0; font-size: 0.8125rem; line-height: 1.4; }

.settings-nav p { margin: 12px 12px 4px; color: var(--cqa-muted); font-size: 0.75rem; font-weight: 600; }
.settings-nav button {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 40px;
  padding: 8px 12px;
  border: 0;
  border-radius: 10px;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.875rem;
  line-height: 1.3;
  text-align: start;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}
.settings-nav button:hover { background: rgba(var(--v-theme-on-surface), 0.05); }
.settings-nav button:focus-visible { outline: 2px solid rgb(var(--v-theme-primary)); outline-offset: -2px; }
.settings-nav button[aria-current] { background: rgba(var(--v-theme-primary), 0.1); color: rgb(var(--v-theme-primary)); font-weight: 600; }
.settings-nav button > .v-icon { flex: none; opacity: 0.85; }
.settings-nav small { flex: none; color: var(--cqa-muted); font-size: 0.75rem; font-variant-numeric: tabular-nums; }
.settings-dot { flex: none; width: 8px; height: 8px; border-radius: 50%; background: rgb(var(--v-theme-warning)); }
/* Measured on the dialog: a menu beside the section, or one select above it. */
@container cloudify-settings (min-width: 700px) {
  .settings-select { display: none; }
  .settings-body { flex-direction: row; }
  .settings-nav {
    display: block;
    flex: none;
    width: 256px;
    padding: 4px 12px 12px;
    border-inline-end: 1px solid var(--cqa-line);
    background: var(--cqa-tint);
    overflow-y: auto;
  }
  .settings-pane { padding: 18px 24px 24px; }
}
@media (max-width: 599.98px) {
  :global(.v-dialog > .cloudify-settings-panel) { max-height: calc(100% - 16px); }
  .cloudify-settings { height: calc(100dvh - 16px); }
  .cloudify-settings > :deep(.v-card-title) { padding: 12px 12px 12px 16px !important; }
  .settings-select { padding: 14px 12px 2px; }
  .settings-pane { padding: 12px; scrollbar-gutter: auto; }
}
@media (prefers-reduced-motion: reduce) {
  .settings-section { animation: none; }
  .settings-nav button { transition: none; }
}

.toggle-row {
  background-color: rgba(128, 128, 128, 0.05);
  transition: background-color 0.2s ease;
}
.toggle-row:hover {
  background-color: rgba(128, 128, 128, 0.09);
}
.preview-multiline {
  white-space: pre-line;
}
</style>
