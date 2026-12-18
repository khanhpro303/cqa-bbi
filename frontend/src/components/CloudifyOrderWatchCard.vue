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
            :disabled="saving"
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
    :width="540"
    max-width="100%"
    height="100%"
    max-height="100%"
    :opacity="0.12"
    transition="slide-x-reverse-transition"
    class="cloudify-settings-dialog justify-end"
    content-class="cloudify-settings-panel bg-surface border-s elevation-6"
    aria-labelledby="cloudify-settings-title"
    @after-leave="panelActivator?.focus({ preventScroll: true })"
  >
    <div class="d-flex align-center flex-shrink-0 pa-4 pb-2 border-b">
      <v-icon start color="primary" class="mr-2">mdi-package-variant-closed</v-icon>
      <h2 id="cloudify-settings-title" class="text-subtitle-1 font-weight-bold flex-grow-1">Cấu hình báo đơn hàng Cloudify</h2>
      <v-btn icon="mdi-close" variant="text" size="small" aria-label="Đóng cấu hình Cloudify" @click="panelOpen = false" />
    </div>

    <div class="cloudify-settings-body pa-4 flex-grow-1 overflow-y-auto">
      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">1. Chu kỳ &amp; Phạm vi quét</h3>
        <CloudifySettingsHelp title="Chu kỳ và phạm vi quét">
          CQA quét đơn trong khoảng ngày đã chọn để phát hiện đơn mới hoặc đơn đổi trạng thái. Lần quét đầu tiên chỉ ghi nhận thay đổi.
        </CloudifySettingsHelp>
      </div>
      <v-row dense class="mb-3">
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
        <v-col cols="12">
          <v-select
            :readonly="readonly" v-model="form.notify_kinds"
            :items="kindItems"
            multiple
            chips
            closable-chips
            label="Sự kiện thông báo"
            density="compact"
            variant="outlined"
          />
        </v-col>
      </v-row>

      <v-divider class="my-4" />

      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">2. Mẫu tin nhắn Zalo</h3>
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

      <v-textarea
        :readonly="readonly" v-model="form.template_created"
        rows="2"
        auto-grow
        label="Mẫu tin: đơn mới"
        density="compact"
        variant="outlined"
        class="mb-3"
      />
      <div class="text-caption font-weight-bold text-medium-emphasis mb-2">Tiến độ thực hiện đơn hàng</div>
      <v-textarea
        :readonly="readonly" v-model="form.template_order_approved"
        rows="2"
        auto-grow
        label="Thông báo 1 · Đơn đã duyệt, bắt đầu soạn"
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="template-order-approved"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_order_packed"
        rows="2"
        auto-grow
        label="Thông báo 2 · Đã đóng gói, sẵn sàng giao"
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="template-order-packed"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_status_changed"
        rows="2"
        auto-grow
        label="Mẫu tin: đổi trạng thái"
        density="compact"
        variant="outlined"
        class="mb-3"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_updated"
        rows="2"
        auto-grow
        label="Mẫu tin: đơn được sửa"
        density="compact"
        variant="outlined"
        class="mb-3"
      />

      <div class="d-flex align-center ga-1 mb-2 mt-2">
        <h3 class="text-subtitle-2 font-weight-bold">Nhóm có chủ nhóm</h3>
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
      <v-textarea
        :readonly="readonly" v-model="form.template_group_created"
        rows="2"
        auto-grow
        label="Trong nhóm (không giá): đơn mới"
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="template-group-created"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_group_updated"
        rows="2"
        auto-grow
        label="Trong nhóm (không giá): đơn được sửa"
        density="compact"
        variant="outlined"
        class="mb-3"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_owner_created"
        rows="3"
        auto-grow
        label="Tin riêng cho chủ nhóm (có giá): đơn mới"
        :hint="`Luôn mở đầu bằng ${ownerPrefix}, CQA tự thêm nếu thiếu.`"
        persistent-hint
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="template-owner-created"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_owner_updated"
        rows="3"
        auto-grow
        label="Tin riêng cho chủ nhóm (có giá): đơn được sửa"
        density="compact"
        variant="outlined"
        class="mb-3"
      />

      <v-divider class="my-4" />

      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">3–4. Báo tiến độ giao hàng (bảng kê và ĐVVC)</h3>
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
      <v-select
        :readonly="readonly" v-model="form.delivery_notify_kinds"
        :items="deliveryKindItems"
        multiple
        chips
        closable-chips
        label="Sự kiện báo giao hàng"
        density="compact"
        variant="outlined"
        data-testid="delivery-kinds"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_delivery_started"
        rows="2"
        auto-grow
        label="Thông báo 3.1 · Đơn lên bảng kê, hàng đang giao"
        placeholder="Dạ đơn hàng {ma_don} của anh/chị đang được giao ạ."
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="delivery-template-started"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_delivery_carrier"
        rows="3"
        auto-grow
        label="Thông báo 3.2 · Đơn không có bảng kê, ĐVVC đã lấy hàng"
        placeholder="GIAO HÀNG {ma_don}&#10;Đơn hàng {ma_don} của anh/chị đang trên đường vận chuyển.&#10;Anh/chị theo dõi Mã vận đơn: {ma_van_don} của ĐVVC: {nha_van_chuyen} để nắm thông tin ngày nhận hàng."
        hint="Có thêm biến {ma_van_don} (mã vận đơn của hãng) và {link_theo_doi}; {nha_van_chuyen} là tên ĐVVC."
        persistent-hint
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="delivery-template-carrier"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_delivery_completed"
        rows="2"
        auto-grow
        label="Thông báo 4 · Bảng kê hoàn thành, đơn đã được giao"
        placeholder="Dạ đơn hàng {ma_don} của anh/chị đã được giao ạ."
        density="compact"
        variant="outlined"
        class="mb-3"
        data-testid="delivery-template-completed"
      />
      <v-textarea
        :readonly="readonly" v-model="form.template_delivery_status"
        rows="2"
        auto-grow
        label="Câu báo khách: đổi trạng thái giao"
        density="compact"
        variant="outlined"
        class="mb-3"
      />
      <v-text-field
        :readonly="readonly" v-model="form.delivery_endpoint"
        label="API bảng kê (không bắt buộc)"
        hint="Để trống: CQA đọc bảng kê trực tiếp từ Cloudify. Chỉ điền khi Cloudify mở API REST riêng, ví dụ giao_hang_bang_ke/search."
        persistent-hint
        density="compact"
        variant="outlined"
        class="mb-1"
      />

      <v-divider class="my-4" />

      <section v-if="canManageDebtHold" data-testid="debt-hold-settings">
        <div class="d-flex align-center ga-1 mb-2">
          <h3 class="text-subtitle-2 font-weight-bold">4. Giữ đơn khi nợ quá hạn</h3>
          <CloudifySettingsHelp title="Giữ đơn khi nợ quá hạn">
            Chế độ chạy thử chỉ cảnh báo nhân viên. Khi bật giữ đơn, CQA vẫn ghi đơn lên Cloudify ở trạng thái chờ duyệt,
            đánh dấu để nhân viên xử lý và báo khách thanh toán. Ngay trước khi duyệt qua bot, CQA kiểm tra lại dữ liệu thật:
            bất kỳ khoản quá hạn nào hoặc lỗi không xác minh được đều dừng duyệt. Ngưỡng và danh sách miễn bên dưới chỉ áp dụng
            cho cảnh báo lúc lên đơn.
          </CloudifySettingsHelp>
        </div>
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
        <div class="d-flex justify-end mb-4">
          <v-btn
            color="primary"
            variant="tonal"
            :loading="debtHoldSaving"
            :disabled="!debtHoldLoaded || debtHoldSaving"
            data-testid="save-debt-hold"
            v-if="!readonly" @click="saveDebtHold"
          >
            Lưu giữ đơn
          </v-btn>
        </div>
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

      <v-divider v-if="canManageDebtHold" class="my-4" />

      <CloudifyPaymentProfiles
        v-model:profiles="paymentProfiles"
        v-model:receipt-profile-id="receiptProfileId"
        v-model:dropship-profile-id="dropshipProfileId"
        :tenant-id="tenantId"
        :disabled="readonly || !data || saving"
      />

      <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mt-3" role="alert">
        {{ error }}
        <v-btn v-if="paymentConflict" variant="text" size="small" class="mt-1" @click="load()">
          Tải lại và bỏ bản nháp
        </v-btn>
      </v-alert>
      <div class="d-flex justify-end mt-3 mb-4">
        <v-btn color="primary" :loading="saving" :disabled="!data || saving" v-if="!readonly" @click="save(true)" data-testid="save-watch">
          Lưu cấu hình
        </v-btn>
      </div>

      <v-divider class="my-4" />

      <div class="d-flex align-center ga-1 mb-2">
        <h3 class="text-subtitle-2 font-weight-bold">4. Webhook</h3>
        <CloudifySettingsHelp title="Webhook Cloudify">
          Nếu Cloudify hỗ trợ “Automated Action → Send Webhook Notification” cho đơn bán hàng, dán URL này vào đó.
          CQA đọc lại đơn ngay khi nhận tín hiệu.
        </CloudifySettingsHelp>
      </div>
      <div class="d-flex align-center ga-2 mb-4">
        <v-text-field
          :model-value="webhookUrl || (data?.webhook.has_secret ? 'Đã tạo. Tạo lại để xem URL mới.' : 'Chưa tạo')"
          readonly
          density="compact"
          variant="outlined"
          hide-details
          :append-inner-icon="webhookUrl ? 'mdi-content-copy' : undefined"
          @click:append-inner="copy"
        />
        <v-btn variant="tonal" :loading="rotating" v-if="canRotateWebhook" @click="rotate">
          {{ data?.webhook.has_secret ? 'Tạo lại' : 'Tạo URL' }}
        </v-btn>
      </div>

      <v-divider class="my-4" />

      <h3 class="text-subtitle-2 font-weight-bold mb-2">5. Thay đổi gần đây</h3>
      <CloudifyOrderWatchEvents
        :events="data?.events ?? []"
        :provinces="data?.delivery_provinces ?? {}"
        :unknown-extra-days="data?.delivery_unknown_extra_days ?? 0"
      />

      <!-- Footer actions inside panel -->
      <div class="d-flex justify-end ga-2 mt-6 pt-3 border-t">
        <v-btn variant="tonal" color="grey" @click="panelOpen = false">
          Đóng
        </v-btn>
        <v-btn color="primary" :loading="saving" :disabled="!data || saving" v-if="!readonly" @click="save(true)">
          Lưu cấu hình
        </v-btn>
      </div>
    </div>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, shallowRef, reactive, computed, onMounted } from 'vue'
import { isAxiosError } from 'axios'
import api from '../api'
import CloudifyOrderWatchEvents, { type CloudifyWatchEvent } from './CloudifyOrderWatchEvents.vue'
import { orderNoticeKinds as kindItems, deliveryNoticeKinds as deliveryKindItems } from './cloudifyOrderWatchKinds'
import CloudifyPaymentProfiles, { type CloudifyPaymentProfile } from './CloudifyPaymentProfiles.vue'
import CloudifySettingsHelp from './CloudifySettingsHelp.vue'
import { useTenantEventRefresh } from '../composables/useTenantEvents'
import { useAuthStore } from '../stores/auth'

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
let savedPayment = ''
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
  if (syncPayment) {
    const payment = normalizePayment(payment_profiles ?? [], receipt_payment_profile_id ?? '', dropship_payment_profile_id ?? '')
    savedPayment = JSON.stringify(payment)
    paymentProfiles.value = payment.payment_profiles
    receiptProfileId.value = payment.receipt_payment_profile_id
    dropshipProfileId.value = payment.dropship_payment_profile_id
    paymentRevision = payment_profiles_revision ?? ''
    if (paymentConflict.value) error.value = ''
    paymentConflict.value = false
  }
}

function fmt(s: string | null) {
  return s ? new Date(s).toLocaleString() : ''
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
  const includePayment = fromDialog && JSON.stringify(payment) !== savedPayment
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
.cloudify-settings-dialog :deep(.cloudify-settings-panel) {
  margin: 0;
}

.cloudify-settings-body {
  overscroll-behavior: contain;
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
