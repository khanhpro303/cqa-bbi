<template>
  <div>
    <div class="d-flex align-center flex-wrap ga-2 mb-1">
      <h1 class="text-h5 font-weight-bold">Gợi ý sản phẩm</h1>
    </div>
    <div class="text-body-2 text-grey-darken-1 mb-4">
      Khi khách hỏi hàng hoặc lên đơn, bot gọi công cụ <b>recommend_products</b> để gợi ý: hàng khách sắp tới lúc nhập lại, hàng hay được mua kèm,
      mẫu cao cấp hơn, mã mới hợp khẩu vị, kèm số lượng nên lấy và lý do. Trang này chỉnh <b>cách</b> bot chọn hàng để gợi ý.
      Câu chữ bot nói sửa ở AI Engine (mục "Gợi ý sản phẩm"); giao công cụ cho trợ lý ở trang Agents AI.
    </div>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">{{ loadError }}</v-alert>

    <!-- The nightly job and its data live on the job dashboard -->
    <v-card variant="outlined" class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2 mb-2">
        <v-icon color="primary">mdi-robot-outline</v-icon>
        <div class="text-subtitle-1 font-weight-bold">Tác vụ chạy tự động</div>
        <v-chip v-if="status.finished_at && !status.finished_at.startsWith('0001-')" size="small" :color="status.ok ? 'success' : 'error'" variant="tonal">
          {{ status.ok ? 'Chạy xong lần cuối' : 'Lỗi lần cuối' }}: {{ formatTime(status.finished_at) }}
        </v-chip>
        <v-chip v-else size="small" variant="tonal">Chưa chạy lần nào</v-chip>
        <v-spacer />
        <v-btn v-if="jobId || (canEdit && authStore.canView('jobs'))" color="primary" variant="tonal" prepend-icon="mdi-open-in-app" :loading="openingJob" @click="openJob">Mở tác vụ</v-btn>
      </div>
      <div class="text-body-2 text-grey-darken-1">
        Bot không tự tính lại mỗi lần chat mà dùng kết quả của tác vụ "Gợi ý sản phẩm" (mục Công việc). Ở trang tác vụ bạn xem được số khách cần nhắc nhập,
        các cặp hàng hay mua kèm, biểu đồ qua các lần chạy, lịch sử chạy, đổi lịch chạy và bấm Chạy ngay.
      </div>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">Nguồn dữ liệu</div>
      <div class="d-flex align-center flex-wrap ga-3">
        <v-text-field v-model="salesTenant" :disabled="!isOwner" label="Mã tenant trong DB bán hàng" density="compact" hide-details style="max-width: 260px" placeholder="vd: bbi" />
        <v-btn v-if="isOwner" variant="text" color="primary" :loading="savingSales" @click="saveSalesTenant">Lưu</v-btn>
      </div>
      <div class="text-caption text-grey mt-1">
        Tác vụ chỉ đọc lịch sử bán hàng của mã này. Chỉ chủ sở hữu đổi được, và chỉ chọn trong các mã máy chủ cho phép<span v-if="salesAllowed.length"> ({{ salesAllowed.join(', ') }})</span>.
        Để trống thì bot không biết lịch sử mua của khách. Đổi mã thì dữ liệu của mã cũ bị ẩn ngay.
      </div>
    </v-card>

    <!-- Settings -->
    <v-card variant="outlined" class="pa-4 mb-4">
      <div class="text-subtitle-1 font-weight-bold mb-1">Thông số gợi ý</div>
      <div class="text-caption text-grey mb-4">
        Mỗi ô có giải thích và ví dụ bên dưới. Không chắc thì giữ mặc định (bấm "Về mặc định"). Thông số về lịch sử, chu kỳ và mua kèm có hiệu lực từ lần chạy tác vụ tiếp theo;
        các thông số còn lại có hiệu lực ngay.
      </div>

      <div class="text-subtitle-2 font-weight-bold mb-2">1. Đọc lịch sử mua hàng</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.history_months" type="number" label="Đọc lịch sử bao nhiêu tháng gần nhất" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 24 = 2 năm. Nhiều tháng thì hiểu khách rõ hơn nhưng tác vụ chạy lâu hơn.${def('history_months')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.half_life_days" type="number" label="Đơn cũ chỉ còn tính một nửa sau (ngày)" :disabled="!canEdit" density="compact"
            :hint="`Đơn càng cũ càng ít ảnh hưởng. Ví dụ 90: đơn 90 ngày trước tính bằng nửa đơn hôm nay, 180 ngày trước còn một phần tư.${def('half_life_days')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.recent_days" type="number" label="Không gợi ý lại hàng khách vừa nhập trong (ngày)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 3: khách vừa nhập dòng A hôm qua thì chưa gợi ý lại A, trừ khi A đã tới lúc nhập lại theo chu kỳ.${def('recent_days')}`" persistent-hint />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-2">2. Gợi ý theo "khẩu vị" của khách</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <div class="text-caption text-grey-darken-1">Nghiêng về: hàng khách hay nhập {{ pct(settings.user_weight) }} · hàng đang trao đổi {{ pct(1 - settings.user_weight) }}</div>
          <v-slider v-model="settings.user_weight" :min="0" :max="1" :step="0.05" :disabled="!canEdit" hide-details color="primary" />
          <div class="text-caption text-grey">Kéo sang phải: gợi ý giống những gì khách hay nhập. Kéo sang trái: bám sát sản phẩm khách đang hỏi trong cuộc chat.{{ def('user_weight', pct) }}</div>
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.candidates" type="number" label="Số mẫu gần giống được xem xét" :disabled="!canEdit" density="compact"
            :hint="`Bot lấy chừng này dòng gần giống nhất rồi mới lọc. Tăng nếu thấy gợi ý quá ít.${def('candidates')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.max_per_stream" type="number" label="Số gợi ý tối đa mỗi loại" :disabled="!canEdit" density="compact"
            :hint="`Mỗi loại (nhắc nhập lại, mua kèm, mẫu cao cấp hơn...) liệt kê tối đa chừng này dòng.${def('max_per_stream')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.expand_top_groups" type="number" label="Mã mới: chỉ tìm trong bao nhiêu nhóm hàng chính" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 3: chỉ giới thiệu mã khách chưa nhập trong 3 nhóm hàng khách nhập nhiều nhất.${def('expand_top_groups')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="tolerancePct" type="number" label="Mã mới: giá chênh tối đa (%)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 30: khách hay nhập nhóm này giá 100k–200k thì chỉ gợi ý mã giá 70k–260k. 0 = không xét giá.${def('expand_price_tolerance', pct)}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-switch v-model="settings.require_stock" :disabled="!canEdit" color="primary" density="compact" hide-details label="Chỉ gợi ý hàng còn tồn ở 1.KHO-TONG" />
        </v-col>
        <v-col cols="12">
          <v-combobox v-model="settings.excluded_groups" multiple chips closable-chips :disabled="!canEdit" label="Nhóm hàng không bao giờ gợi ý" density="compact"
            hint="Gõ tên nhóm hàng rồi Enter. Ví dụ: hàng khuyến mãi, hàng mẫu, dịch vụ, vật tư, công cụ dụng cụ." persistent-hint />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-2">3. Mời mẫu cao cấp hơn (upsell)</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.upsell_min_similarity" type="number" step="0.01" label="Mẫu mời phải giống mẫu khách đang lấy ít nhất (0–1)" :disabled="!canEdit" density="compact"
            :hint="`1 là giống hệt. Giảm xuống thì gợi ý được nhiều mẫu hơn nhưng kém sát.${def('upsell_min_similarity')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="upliftPct" type="number" label="Giá phải cao hơn ít nhất (%)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 5: khách đang lấy mẫu 100k thì chỉ mời mẫu từ 105k trở lên. Mẫu mới ra chỉ cần không rẻ hơn.${def('upsell_min_price_uplift', pct)}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-switch v-model="settings.upsell_require_same_group" :disabled="!canEdit" color="primary" density="compact" hide-details label="Chỉ mời mẫu cùng nhóm hàng" />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">4. Nhắc nhập lại theo chu kỳ</div>
      <div class="text-caption text-grey mb-2">
        Tác vụ tính mỗi khách bao lâu nhập lại một dòng hàng. Ví dụ khách nhập dòng A ngày 1, 15 và 29 thì chu kỳ là 14 ngày; tới khoảng ngày 40 bot sẽ nhắc nhập lại A.
      </div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.cycle_min_orders" type="number" label="Cần nhập ít nhất (lần) mới tính chu kỳ" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 3: khách mới nhập dòng A 2 lần thì chưa đủ để đoán chu kỳ.${def('cycle_min_orders')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="dueSoonPct" type="number" label="Bắt đầu nhắc khi đã qua (% chu kỳ)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 80: chu kỳ 10 ngày thì từ ngày thứ 8 sau lần nhập cuối là 'Sắp đến hạn'.${def('cycle_due_soon_ratio', pct)}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.cycle_lapsed_ratio" type="number" step="0.1" label="Coi như đã ngừng nhập khi quá (lần chu kỳ)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 3: chu kỳ 10 ngày mà 30 ngày chưa nhập thì có vẻ khách đã thôi lấy dòng này.${def('cycle_lapsed_ratio')}`" persistent-hint />
        </v-col>
        <v-col cols="12">
          <v-switch v-model="settings.reminder_include_lapsed" :disabled="!canEdit" color="primary" density="compact" hide-details label="Vẫn nhắc dòng khách có vẻ đã ngừng nhập" />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">5. Hàng hay mua kèm</div>
      <div class="text-caption text-grey mb-2">
        Mỗi ngày một khách nhập hàng tính là một lần mua. Tác vụ tìm các cặp dòng hay nằm chung trong một lần mua, để khi khách lấy A thì bot gợi ý thêm B.
      </div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.cobuy_months" type="number" label="Xét các lần mua trong (tháng) gần nhất" :disabled="!canEdit" density="compact"
            :hint="`Không vượt quá số tháng lịch sử ở mục 1.${def('cobuy_months')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.cobuy_min_support" type="number" label="Cặp phải được mua chung ít nhất (lần)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 3: hai dòng mới đi chung 1–2 lần thì có thể chỉ là tình cờ.${def('cobuy_min_support')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="confidencePct" type="number" label="Tỉ lệ nhập kèm tối thiểu (%)" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 5: trong 100 lần khách nhập A, ít nhất 5 lần có nhập thêm B thì mới gợi ý B kèm A.${def('cobuy_min_confidence', pct)}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.cobuy_min_lift" type="number" step="0.1" label="Phải đi cùng nhau gấp ít nhất (lần) bình thường" :disabled="!canEdit" density="compact"
            :hint="`Ví dụ 1.2: B xuất hiện cùng A nhiều hơn 1.2 lần so với cùng một lần mua bất kỳ. Giúp bỏ qua hàng bán chạy đi đâu cũng có.${def('cobuy_min_lift')}`" persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.cobuy_max_basket_lines" type="number" label="Bỏ qua lần mua có hơn (dòng)" :disabled="!canEdit" density="compact"
            :hint="`Đơn gom quá nhiều dòng (như nhập cả kho) làm sai kết quả, nên bỏ qua.${def('cobuy_max_basket_lines')}`" persistent-hint />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">6. Xếp hạng danh sách gợi ý chính</div>
      <div class="text-caption text-grey mb-2">
        Bot chấm điểm mỗi dòng theo 4 yếu tố rồi xếp từ cao xuống thấp. Kéo thanh dài hơn thì yếu tố đó quan trọng hơn; số trong ngoặc là tỉ trọng thật sau khi cộng cả 4.
        Ví dụ muốn ưu tiên nhắc hàng sắp hết thì kéo "Đến lúc nhập lại" lên.
      </div>
      <v-row dense>
        <v-col v-for="w in weightFields" :key="w.key" cols="12" sm="6" md="3">
          <div class="text-caption text-grey-darken-1">{{ w.label }} ({{ weightShare(w.key) }})</div>
          <v-slider v-model="settings.weights[w.key]" :min="0" :max="1" :step="0.05" :disabled="!canEdit || !settings.weights" hide-details color="primary" />
          <div class="text-caption text-grey">{{ w.hint }}</div>
        </v-col>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="settings.top_n" type="number" label="Số dòng trong danh sách chính" :disabled="!canEdit" density="compact"
            :hint="`5–10 là vừa để nhân viên đọc nhanh.${def('top_n')}`" persistent-hint />
        </v-col>
      </v-row>
      <div class="d-flex ga-2 mt-3">
        <v-btn v-if="canEdit" color="primary" :loading="saving" @click="saveSettings">Lưu thông số</v-btn>
        <v-btn v-if="canEdit" variant="text" @click="resetDefaults">Về mặc định</v-btn>
      </div>
    </v-card>

    <!-- Test console (owner/admin: it reads any customer's history) -->
    <v-card v-if="isAdmin" variant="outlined" class="pa-4">
      <div class="text-subtitle-1 font-weight-bold mb-1">Thử gợi ý</div>
      <div class="text-caption text-grey mb-3">Chạy như nhân viên tra hộ (thấy số tồn và điểm). Bỏ trống khách để thử khách chưa có lịch sử.</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-autocomplete v-model="test.customer" v-model:search="customerSearch" :items="customers" item-title="label" item-value="customer_code"
            label="Khách hàng (mã KH)" density="compact" clearable no-filter :loading="customersLoading" no-data-text="Không có khách có lịch sử" />
        </v-col>
        <v-col cols="12" md="5">
          <v-combobox v-model="test.products" multiple chips closable-chips label="Sản phẩm đang bàn (tên dòng, mã cha hoặc SKU)" density="compact"
            hint="Gõ rồi Enter. Đóng vai giỏ hàng đang lên." persistent-hint />
        </v-col>
        <v-col cols="12" md="3">
          <v-select v-model="test.goal" :items="goals" label="Mục tiêu" density="compact" />
        </v-col>
      </v-row>
      <v-btn color="primary" class="mt-2" :loading="testing" prepend-icon="mdi-play" @click="runTest">Chạy thử</v-btn>

      <v-alert v-if="testError" type="error" variant="tonal" class="mt-4">{{ testError }}</v-alert>
      <template v-if="result">
        <v-alert v-if="result.status !== 'success'" type="info" variant="tonal" class="mt-4">{{ result.message }}</v-alert>
        <template v-else>
          <div class="text-caption text-grey mt-4">
            Query: {{ queryName(result.based_on) }}
            <span v-if="result.products_in_focus?.length"> · Sản phẩm đang bàn: {{ result.products_in_focus.join(', ') }}</span>
            <span v-if="result.debug?.anchors?.length"> · Mốc upsell: {{ result.debug.anchors.join(', ') }}</span>
            <span v-if="result.debug?.cobuy_anchors?.length"> · Mốc mua kèm: {{ result.debug.cobuy_anchors.join(', ') }}</span>
            <span v-if="result.debug?.rfm"> · RFM {{ result.debug.rfm.score }} ({{ result.debug.rfm.segment }})</span>
            <span v-if="result.debug?.top_groups?.length"> · Nhóm nhập nhiều: {{ result.debug.top_groups.map((g: any) => `${g.group} ${pct(g.share)}`).join(', ') }}</span>
          </div>
          <div class="text-caption text-grey">
            {{ result.debug?.candidates }} ứng viên · loại bỏ: {{ droppedText(result.debug?.dropped) }}
            <span v-if="!result.debug?.stock_checked" class="text-warning"> · chưa kiểm tra được tồn kho</span>
            <span v-if="!result.debug?.cobuy_loaded" class="text-warning"> · chưa có ma trận mua kèm</span>
          </div>
          <v-alert v-if="result.unresolved_products?.length" type="warning" variant="tonal" density="compact" class="mt-2">
            Không nhận ra: {{ result.unresolved_products.join(', ') }}
          </v-alert>
          <template v-if="(result.top || []).length">
            <div class="text-subtitle-2 font-weight-bold mt-3 mb-2">Danh sách tổng hợp ({{ result.top.length }})</div>
            <v-table density="compact" class="rec-table">
              <thead>
                <tr><th>#</th><th>Dòng</th><th>Lý do</th><th class="text-right">SL gợi ý</th><th class="text-right">Điểm</th><th class="text-right">Mua kèm</th><th class="text-right">Tương đồng</th><th class="text-right">Đến hạn</th><th class="text-right">Giá</th></tr>
              </thead>
              <tbody>
                <tr v-for="(it, i) in result.top" :key="it.line">
                  <td>{{ Number(i) + 1 }}</td>
                  <td>
                    <div class="font-weight-medium">{{ it.line }}</div>
                    <div class="text-caption text-grey">{{ priceText(it) }}<span v-if="it.stock != null"> · tồn {{ it.stock }}</span></div>
                  </td>
                  <td>
                    <v-chip v-for="l in it.labels || []" :key="l" size="x-small" color="primary" variant="tonal" class="mr-1">{{ l }}</v-chip>
                    <div class="text-caption">{{ it.reason }}</div>
                  </td>
                  <td class="text-right">{{ it.suggested_qty || '' }}<div v-if="it.qty_basis" class="text-caption text-grey">{{ qtyBasisName(it.qty_basis) }}</div></td>
                  <td class="text-right font-weight-bold">{{ it.score }}</td>
                  <td class="text-right">{{ it.score_parts?.basket }}</td>
                  <td class="text-right">{{ it.score_parts?.vector }}</td>
                  <td class="text-right">{{ it.score_parts?.urgency }}</td>
                  <td class="text-right">{{ it.score_parts?.price }}</td>
                </tr>
              </tbody>
            </v-table>
          </template>
          <v-row class="mt-2">
            <v-col v-for="stream in streams" :key="stream.key" cols="12" md="4">
              <div class="text-subtitle-2 font-weight-bold mb-2">{{ stream.title }} ({{ (result[stream.key] || []).length }})</div>
              <div v-if="!(result[stream.key] || []).length" class="text-caption text-grey">Không có.</div>
              <v-card v-for="it in result[stream.key]" :key="it.line" variant="tonal" class="pa-3 mb-2">
                <div class="d-flex align-center flex-wrap ga-1">
                  <span class="font-weight-medium">{{ it.line }}</span>
                  <v-chip v-if="it.new_model" size="x-small" color="info" variant="tonal">Mới</v-chip>
                  <v-chip v-for="l in it.labels || []" :key="l" size="x-small" color="primary" variant="tonal">{{ l }}</v-chip>
                </div>
                <div class="text-caption text-grey">{{ it.parent_code }} · {{ it.brand }} · {{ (it.groups || []).join(', ') }}</div>
                <div class="text-body-2">{{ priceText(it) }}<span v-if="it.stock != null"> · tồn {{ it.stock }}</span><span v-if="it.suggested_qty"> · SL gợi ý {{ it.suggested_qty }}</span></div>
                <div class="text-body-2 mt-1">{{ it.reason }}</div>
                <div class="text-caption text-grey">
                  <span v-if="it.similarity">tương đồng query {{ it.similarity }}</span><span v-if="it.anchor_similarity"> · với mốc {{ it.anchor_similarity }}</span>
                  <span v-if="it.cobuy_lift"> · lift {{ it.cobuy_lift }}</span>
                  <span v-if="it.cycle"> · đến hạn {{ it.cycle.next_due }}</span>
                </div>
              </v-card>
            </v-col>
          </v-row>
          <template v-if="result.debug?.cycles?.length">
            <div class="text-subtitle-2 font-weight-bold mt-4 mb-2">Chu kỳ nhập của khách</div>
            <v-table density="compact" class="rec-table">
              <thead><tr><th>Dòng</th><th class="text-right">Chu kỳ (ngày)</th><th class="text-right">Số lần</th><th class="text-right">SL/lần</th><th>Lần cuối</th><th>Đến hạn</th><th>Trạng thái</th></tr></thead>
              <tbody>
                <tr v-for="cy in result.debug.cycles" :key="cy.line">
                  <td>{{ cy.line }}</td><td class="text-right">{{ cy.interval_days }}</td><td class="text-right">{{ cy.orders }}</td><td class="text-right">{{ cy.avg_qty }}</td>
                  <td>{{ cy.last_order }}</td><td>{{ cy.next_due }}</td>
                  <td><v-chip size="x-small" :color="cycleColor(cy.status)" variant="tonal">{{ cycleName(cy.status) }}</v-chip></td>
                </tr>
              </tbody>
            </v-table>
          </template>
          <template v-if="result.history">
            <div class="text-subtitle-2 font-weight-bold mt-4 mb-2">Lịch sử 12 tháng ({{ result.history.orders }} ngày nhập, {{ result.history.quantity }} sản phẩm)</div>
            <v-table density="compact">
              <thead><tr><th>Dòng</th><th class="text-right">SL</th><th class="text-right">Số lần</th><th>Lần cuối</th><th class="text-right">Doanh số</th></tr></thead>
              <tbody>
                <tr v-for="l in result.history.top_lines" :key="l.line">
                  <td>{{ l.line }} <span v-if="!l.still_sold" class="text-caption text-grey">(ngừng bán)</span></td>
                  <td class="text-right">{{ l.quantity }}</td><td class="text-right">{{ l.orders }}</td>
                  <td>{{ l.last_order }}</td><td class="text-right">{{ l.amount ? money(l.amount) : '' }}</td>
                </tr>
              </tbody>
            </v-table>
          </template>
        </template>
      </template>
    </v-card>

    <v-snackbar v-model="snack.show" :color="snack.color" timeout="3000">{{ snack.text }}</v-snackbar>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import api from '../api'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const base = computed(() => `/tenants/${tenantId.value}/recommendations`)
const canEdit = computed(() => authStore.canEdit('ai_agents'))
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const salesTenant = ref('')
const salesAllowed = ref<string[]>([])
const savingSales = ref(false)

const settings = ref<any>({ excluded_groups: [], weights: { basket: 0, vector: 0, urgency: 0, price: 0 } })
const defaults = ref<any>(null)
const status = ref<any>({})
const jobId = ref('')
const openingJob = ref(false)
const loadError = ref('')
const saving = ref(false)
const snack = ref({ show: false, text: '', color: 'success' })

const upliftPct = computed({
  get: () => Math.round((settings.value.upsell_min_price_uplift || 0) * 100),
  set: (v: number) => { settings.value.upsell_min_price_uplift = (Number(v) || 0) / 100 },
})
const dueSoonPct = computed({
  get: () => Math.round((settings.value.cycle_due_soon_ratio || 0) * 100),
  set: (v: number) => { settings.value.cycle_due_soon_ratio = (Number(v) || 0) / 100 },
})
const confidencePct = computed({
  get: () => Math.round((settings.value.cobuy_min_confidence || 0) * 1000) / 10,
  set: (v: number) => { settings.value.cobuy_min_confidence = (Number(v) || 0) / 100 },
})
const weightFields = [
  { key: 'basket', label: 'Hay mua kèm', hint: 'Dòng hay được mua cùng hàng khách đang lấy.' },
  { key: 'vector', label: 'Hợp khẩu vị', hint: 'Dòng giống những gì khách hay nhập.' },
  { key: 'urgency', label: 'Đến lúc nhập lại', hint: 'Dòng khách sắp hoặc đã quá hạn nhập lại.' },
  { key: 'price', label: 'Giá bán cao', hint: 'Dòng giá cao hơn được ưu tiên hơn một chút.' },
] as const
/** " Mặc định: X." for a hint, from the server's defaults. */
function def(key: string, fmt: (v: any) => string = (v) => String(v)) {
  const v = defaults.value?.[key]
  return v == null ? '' : ` Mặc định: ${fmt(v)}.`
}
function weightShare(key: string) {
  const w = settings.value.weights || {}
  const sum = (w.basket || 0) + (w.vector || 0) + (w.urgency || 0) + (w.price || 0)
  return sum > 0 ? pct((w[key] || 0) / sum) : '0%'
}
const tolerancePct = computed({
  get: () => Math.round((settings.value.expand_price_tolerance || 0) * 100),
  set: (v: number) => { settings.value.expand_price_tolerance = (Number(v) || 0) / 100 },
})

const goals = [
  { title: 'Tất cả', value: 'all' },
  { title: 'Chỉ danh sách tổng hợp', value: 'top' },
  { title: 'Nhắc nhập lại', value: 'reminder' },
  { title: 'Mua kèm', value: 'cobuy' },
  { title: 'Upsell', value: 'upsell' },
  { title: 'Mở rộng mã', value: 'expand' },
  { title: 'Tương tự', value: 'similar' },
]
const streams = [
  { key: 'reminder', title: 'Nhắc nhập lại' },
  { key: 'cobuy', title: 'Mua kèm' },
  { key: 'upsell', title: 'Upsell' },
  { key: 'expand', title: 'Mở rộng mã' },
  { key: 'similar', title: 'Tương tự' },
]
const cycleNames: Record<string, string> = { due_soon: 'Sắp đến hạn', overdue: 'Quá hạn', lapsed: 'Đã ngừng nhập', not_due: 'Chưa đến hạn' }
const cycleColors: Record<string, string> = { due_soon: 'warning', overdue: 'error', lapsed: 'grey', not_due: 'success' }
function cycleName(s: string) {
  return cycleNames[s] || s
}
function cycleColor(s: string) {
  return cycleColors[s] || 'grey'
}
const qtyBasisNames: Record<string, string> = {
  customer_recent_orders: 'TB 5 lần gần nhất', bought_with_order_lines: 'khi mua kèm', all_customers_median: 'phổ biến ở khách khác',
}
function qtyBasisName(b: string) {
  return qtyBasisNames[b] || b
}

const test = ref<{ customer: string | null; products: string[]; goal: string }>({ customer: null, products: [], goal: 'all' })
const customers = ref<any[]>([])
const customerSearch = ref('')
const customersLoading = ref(false)
const testing = ref(false)
const testError = ref('')
const result = ref<any>(null)

function toast(text: string, color = 'success') {
  snack.value = { show: true, text, color }
}
function errText(e: any) {
  return e?.response?.data?.message || e?.response?.data?.error || e?.message || 'Lỗi'
}
function formatTime(t: string) {
  return t ? new Date(t).toLocaleString('vi-VN') : ''
}
function pct(v: number) {
  return `${Math.round((v || 0) * 100)}%`
}
function money(v: number) {
  return Math.round(v).toLocaleString('vi-VN') + 'đ'
}
function priceText(it: any) {
  if (!it.price_to || it.price_to === it.price_from) return money(it.price_from)
  return `${money(it.price_from)} – ${money(it.price_to)}`
}
function queryName(q: string) {
  const names: Record<string, string> = {
    'customer+basket': 'khẩu vị khách + sản phẩm đang bàn', basket: 'chỉ sản phẩm đang bàn', customer: 'chỉ khẩu vị khách',
    basket_rules: 'sản phẩm đang bàn chưa có vector (chỉ luật mua kèm)', history: 'lịch sử chưa có vector (chỉ chu kỳ nhập)',
  }
  return names[q] || q
}
const dropNames: Record<string, string> = {
  in_order: 'đang trong đơn', recent_purchase: 'vừa nhập', unpriced: 'chưa có giá', out_of_scope: 'ngoài phạm vi',
  out_of_stock: 'hết hàng', no_vector: 'chưa có vector',
}
function droppedText(d: Record<string, number> | undefined) {
  const parts = Object.entries(d || {}).filter(([, n]) => n > 0).map(([k, n]) => `${n} ${dropNames[k] || k}`)
  return parts.length ? parts.join(', ') : 'không'
}

async function loadStatus() {
  const { data } = await api.get(`${base.value}/status`)
  status.value = data.status || {}
  // The server lists the page's own job first.
  jobId.value = (data.jobs || [])[0]?.id || ''
  return data
}

async function openJob() {
  openingJob.value = true
  try {
    let id = jobId.value
    if (!id) {
      const { data } = await api.post(`${base.value}/job`)
      id = data.job_id
    }
    await router.push(`/${tenantId.value}/jobs/${id}`)
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    openingJob.value = false
  }
}

async function load() {
  loadError.value = ''
  try {
    const [s] = await Promise.all([api.get(`${base.value}/settings`), loadStatus()])
    settings.value = normalizeSettings(s.data.settings)
    defaults.value = s.data.defaults
    salesTenant.value = s.data.sales_tenant || ''
    salesAllowed.value = s.data.sales_tenants_allowed || []
  } catch (e) {
    loadError.value = errText(e)
  }
}

async function saveSalesTenant() {
  savingSales.value = true
  try {
    const { data } = await api.put(`${base.value}/sales-source`, { sales_tenant: salesTenant.value })
    salesTenant.value = data.sales_tenant || ''
    toast('Đã lưu. Áp dụng từ lần chạy tác vụ tiếp theo.')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    savingSales.value = false
  }
}

async function saveSettings() {
  saving.value = true
  try {
    const { data } = await api.put(`${base.value}/settings`, settings.value)
    settings.value = normalizeSettings(data.settings)
    toast('Đã lưu thông số')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    saving.value = false
  }
}

function normalizeSettings(v: any) {
  return { ...v, excluded_groups: [...(v?.excluded_groups || [])], weights: { basket: 0, vector: 0, urgency: 0, price: 0, ...(v?.weights || {}) } }
}

function resetDefaults() {
  if (defaults.value) settings.value = normalizeSettings(defaults.value)
}

let customerTimer: ReturnType<typeof setTimeout> | undefined
async function loadCustomers(q: string) {
  customersLoading.value = true
  try {
    const { data } = await api.get(`${base.value}/customers`, { params: { q } })
    customers.value = (data.customers || []).map((c: any) => ({
      ...c, label: `${c.customer_code}${c.name ? ' - ' + c.name : ''} (${c.orders} lần nhập${c.rfm_segment ? ', ' + c.rfm_segment : ''})`,
    }))
  } catch {
    customers.value = []
  } finally {
    customersLoading.value = false
  }
}
watch(customerSearch, (q) => {
  clearTimeout(customerTimer)
  customerTimer = setTimeout(() => loadCustomers(q || ''), 300)
})

async function runTest() {
  testing.value = true
  testError.value = ''
  result.value = null
  try {
    const { data } = await api.post(`${base.value}/test`, {
      customer_code: test.value.customer || '', products: test.value.products, goal: test.value.goal, with_history: !!test.value.customer,
    })
    result.value = data
  } catch (e) {
    testError.value = errText(e)
  } finally {
    testing.value = false
  }
}

onMounted(load)
watch(isAdmin, (v) => {
  if (v && !customers.value.length) loadCustomers('')
}, { immediate: true })
onBeforeUnmount(() => {
  clearTimeout(customerTimer)
})
</script>

<style scoped>
.rec-table td {
  vertical-align: top;
  padding-top: 6px !important;
  padding-bottom: 6px !important;
}
</style>
