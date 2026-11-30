<template>
  <div>
    <div class="d-flex align-center flex-wrap ga-2 mb-1">
      <h1 class="text-h5 font-weight-bold">Gợi ý sản phẩm</h1>
      <v-spacer />
      <v-btn v-if="canEdit" variant="tonal" color="primary" prepend-icon="mdi-refresh" :loading="refreshing" @click="refreshNow">Làm mới dữ liệu ngay</v-btn>
    </div>
    <div class="text-body-2 text-grey-darken-1 mb-4">
      Bot gọi công cụ <b>recommend_products</b> để gợi ý từ lịch sử nhập hàng của khách và giỏ hàng đang lên: danh sách tổng hợp có điểm, nhắc nhập lại theo chu kỳ,
      hàng hay mua kèm, upsell, mở rộng mã và mẫu tương tự, kèm số lượng gợi ý và lý do.
      Cách bot nói về gợi ý sửa ở AI Engine (mục "Gợi ý sản phẩm"); gán công cụ cho trợ lý ở trang Agents AI.
    </div>

    <v-alert v-if="loadError" type="error" variant="tonal" class="mb-4">{{ loadError }}</v-alert>

    <!-- Status -->
    <v-card variant="outlined" class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2 mb-3">
        <div class="text-subtitle-1 font-weight-bold">Dữ liệu</div>
        <v-chip v-if="status.finished_at && !status.finished_at.startsWith('0001-')" size="small" :color="status.ok ? 'success' : 'error'" variant="tonal">
          {{ status.ok ? 'Làm mới lần cuối' : 'Lỗi lần cuối' }}: {{ formatTime(status.finished_at) }}
        </v-chip>
        <v-chip v-else size="small" variant="tonal">Chưa làm mới lần nào</v-chip>
      </div>
      <v-row dense>
        <v-col v-for="tile in tiles" :key="tile.label" cols="6" sm="4" md="2">
          <div class="text-caption text-grey-darken-1">{{ tile.label }}</div>
          <div class="text-h6 font-weight-bold">{{ tile.value }}</div>
        </v-col>
      </v-row>
      <v-alert v-if="status.error" type="error" variant="tonal" density="compact" class="mt-3">{{ status.error }}</v-alert>
      <v-alert v-for="w in status.warnings || []" :key="w" type="warning" variant="tonal" density="compact" class="mt-2">{{ w }}</v-alert>

      <v-divider class="my-4" />
      <div class="d-flex align-center flex-wrap ga-3 mb-3">
        <v-text-field v-model="salesTenant" :disabled="!isOwner" label="Mã tenant trong DB bán hàng" density="compact" hide-details style="max-width: 260px" placeholder="vd: bbi" />
        <v-btn v-if="isOwner" variant="text" color="primary" :loading="savingSales" @click="saveSalesTenant">Lưu</v-btn>
        <span class="text-caption text-grey">Chỉ chủ sở hữu đặt, trong các mã máy chủ cho phép<span v-if="salesAllowed.length"> ({{ salesAllowed.join(', ') }})</span>. Job chỉ đọc lịch sử bán hàng của mã này; để trống thì không đọc lịch sử. Đổi mã sẽ ẩn ngay dữ liệu của mã cũ.</span>
      </div>
      <div class="d-flex align-center flex-wrap ga-3">
        <v-switch v-model="schedule.enabled" :disabled="!canEdit" color="primary" hide-details density="compact" label="Tự làm mới hằng đêm" />
        <v-text-field v-model="schedule.cron" :disabled="!canEdit" label="Lịch (cron, giờ của tenant)" density="compact" hide-details style="max-width: 220px" placeholder="30 1 * * *" />
        <v-btn v-if="canEdit" variant="text" color="primary" :loading="savingSchedule" @click="saveSchedule">Lưu lịch</v-btn>
        <span class="text-caption text-grey">Mặc định 30 1 * * * (1 giờ 30 sáng). Job cũng hiện ở trang Công việc.</span>
      </div>
    </v-card>

    <!-- Settings -->
    <v-card variant="outlined" class="pa-4 mb-4">
      <div class="text-subtitle-1 font-weight-bold mb-3">Thông số thuật toán</div>
      <v-row dense>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.half_life_days" type="number" label="Chu kỳ bán rã (ngày)" :disabled="!canEdit" density="compact"
            hint="Đơn cũ bằng số ngày này chỉ nặng bằng nửa đơn hôm nay (tầng 1.1, λ = ln2 / số ngày)." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.history_months" type="number" label="Số tháng lịch sử" :disabled="!canEdit" density="compact"
            hint="Job đêm đọc lịch sử bán hàng bao nhiêu tháng gần nhất." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <div class="text-caption text-grey-darken-1">Tỉ lệ trộn: lịch sử {{ pct(settings.user_weight) }} : giỏ hàng {{ pct(1 - settings.user_weight) }}</div>
          <v-slider v-model="settings.user_weight" :min="0" :max="1" :step="0.05" :disabled="!canEdit" hide-details color="primary" />
          <div class="text-caption text-grey">Tầng 2.1: query = khẩu vị khách × tỉ lệ + sản phẩm đang bàn × phần còn lại.</div>
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.candidates" type="number" label="Số ứng viên tương đồng" :disabled="!canEdit" density="compact"
            hint="Top N dòng gần nhất với query (nguồn cho Mở rộng mã và Tương tự)." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.upsell_min_similarity" type="number" step="0.01" label="Upsell: độ tương đồng tối thiểu" :disabled="!canEdit" density="compact"
            hint="Cosine với sản phẩm được nâng cấp (0–1). Mặc định 0.85." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="upliftPct" type="number" label="Upsell: giá cao hơn ít nhất (%)" :disabled="!canEdit" density="compact"
            hint="So theo giá bán thấp nhất của dòng. Mẫu mới (vòng đời 'Mới') chỉ cần không rẻ hơn." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.recent_days" type="number" label="Bỏ dòng vừa nhập trong (ngày)" :disabled="!canEdit" density="compact"
            hint="Tầng 3.1: không gợi ý lại dòng khách vừa nhập." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.expand_top_groups" type="number" label="Mở rộng mã: số nhóm hàng nhập nhiều nhất" :disabled="!canEdit" density="compact"
            hint="Chỉ tìm dòng chưa nhập trong các nhóm này." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="tolerancePct" type="number" label="Mở rộng mã: biên giá (%)" :disabled="!canEdit" density="compact"
            hint="Giá phải nằm trong khoảng giá khách hay nhập ở nhóm đó ± biên này. 0 = bỏ kiểm tra." persistent-hint />
        </v-col>
        <v-col cols="12" md="4">
          <v-text-field v-model.number="settings.max_per_stream" type="number" label="Số dòng tối đa mỗi nhóm" :disabled="!canEdit" density="compact" />
        </v-col>
        <v-col cols="12" md="4">
          <v-switch v-model="settings.upsell_require_same_group" :disabled="!canEdit" color="primary" density="compact" hide-details label="Upsell phải cùng nhóm hàng" />
          <v-switch v-model="settings.require_stock" :disabled="!canEdit" color="primary" density="compact" hide-details label="Chỉ gợi ý dòng còn hàng ở 1.KHO-TONG" />
        </v-col>
        <v-col cols="12" md="4">
          <v-combobox v-model="settings.excluded_groups" multiple chips closable-chips :disabled="!canEdit" label="Nhóm hàng không bao giờ gợi ý" density="compact"
            hint="Khuyến mãi, hàng mẫu, dịch vụ, vật tư..." persistent-hint />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">Chu kỳ nhập lại (tầng 1.2)</div>
      <div class="text-caption text-grey mb-2">
        Chu kỳ = số ngày trung bình giữa các lần nhập một dòng. Tỉ lệ r = số ngày từ lần nhập cuối / chu kỳ: sắp đến hạn khi r ≥ ngưỡng, quá hạn khi r ≥ 1, đã ngừng nhập khi r ≥ ngưỡng ngừng.
      </div>
      <v-row dense>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="settings.cycle_min_orders" type="number" label="Số lần nhập tối thiểu" :disabled="!canEdit" density="compact"
            hint="Dòng cần ít nhất chừng này ngày nhập mới tính chu kỳ." persistent-hint />
        </v-col>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="dueSoonPct" type="number" label="Sắp đến hạn từ (% chu kỳ)" :disabled="!canEdit" density="compact"
            hint="Mặc định 80%: chu kỳ 10 ngày thì nhắc từ ngày thứ 8." persistent-hint />
        </v-col>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="settings.cycle_lapsed_ratio" type="number" step="0.1" label="Đã ngừng nhập khi quá (lần chu kỳ)" :disabled="!canEdit" density="compact"
            hint="Mặc định 3: quá 3 lần chu kỳ không nhập coi như đã ngừng." persistent-hint />
        </v-col>
        <v-col cols="12" md="3">
          <v-switch v-model="settings.reminder_include_lapsed" :disabled="!canEdit" color="primary" density="compact" hide-details label="Nhắc cả dòng đã ngừng nhập" />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">Mua kèm (tầng 1.3)</div>
      <div class="text-caption text-grey mb-2">
        Một giỏ = các dòng một khách nhập trong cùng một ngày. Luật A → B giữ lại khi đủ số giỏ chung, P(B|A) và lift (P(B|A) / P(B)) đủ cao.
      </div>
      <v-row dense>
        <v-col cols="12" md="2">
          <v-text-field v-model.number="settings.cobuy_months" type="number" label="Số tháng gần nhất" :disabled="!canEdit" density="compact" />
        </v-col>
        <v-col cols="12" md="2">
          <v-text-field v-model.number="settings.cobuy_min_support" type="number" label="Số giỏ chung tối thiểu" :disabled="!canEdit" density="compact" />
        </v-col>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="confidencePct" type="number" label="P(B|A) tối thiểu (%)" :disabled="!canEdit" density="compact" />
        </v-col>
        <v-col cols="12" md="2">
          <v-text-field v-model.number="settings.cobuy_min_lift" type="number" step="0.1" label="Lift tối thiểu" :disabled="!canEdit" density="compact" />
        </v-col>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="settings.cobuy_max_basket_lines" type="number" label="Bỏ giỏ có hơn (dòng)" :disabled="!canEdit" density="compact"
            hint="Đơn gom hàng quá nhiều dòng làm nhiễu ma trận." persistent-hint />
        </v-col>
      </v-row>

      <v-divider class="my-4" />
      <div class="text-subtitle-2 font-weight-bold mb-1">Điểm tổng hợp (tầng 4.1)</div>
      <div class="text-caption text-grey mb-2">
        Điểm = (w1·Mua kèm + w2·Tương đồng + w3·Đến hạn + w4·Giá bán) / tổng trọng số. Giá bán thay cho biên lợi nhuận: dòng giá cao hơn được ưu tiên hơn.
      </div>
      <v-row dense>
        <v-col v-for="w in weightFields" :key="w.key" cols="12" sm="6" md="3">
          <div class="text-caption text-grey-darken-1">{{ w.label }}: {{ (settings.weights?.[w.key] ?? 0).toFixed(2) }} ({{ weightShare(w.key) }})</div>
          <v-slider v-model="settings.weights[w.key]" :min="0" :max="1" :step="0.05" :disabled="!canEdit || !settings.weights" hide-details color="primary" />
        </v-col>
        <v-col cols="12" md="3">
          <v-text-field v-model.number="settings.top_n" type="number" label="Số dòng danh sách tổng hợp" :disabled="!canEdit" density="compact" hint="5–10 là vừa." persistent-hint />
        </v-col>
      </v-row>
      <div class="d-flex ga-2 mt-3">
        <v-btn v-if="canEdit" color="primary" :loading="saving" @click="saveSettings">Lưu thông số</v-btn>
        <v-btn v-if="canEdit" variant="text" @click="resetDefaults">Về mặc định</v-btn>
        <span class="text-caption text-grey align-self-center">Đổi chu kỳ bán rã, số tháng, ngưỡng chu kỳ hoặc luật mua kèm có hiệu lực đầy đủ từ lần làm mới tiếp theo.</span>
      </div>
    </v-card>

    <!-- Repurchase cycles (owner/admin: customers' history) -->
    <v-card v-if="isAdmin" variant="outlined" class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2 mb-1">
        <div class="text-subtitle-1 font-weight-bold">Chu kỳ nhập lại của khách</div>
        <v-spacer />
        <v-text-field v-model="cycleQuery" density="compact" hide-details clearable prepend-inner-icon="mdi-magnify" placeholder="Mã KH hoặc tên dòng" style="max-width: 260px" />
      </div>
      <div class="text-caption text-grey mb-2">Tính ở lần làm mới gần nhất, gấp nhất trước (tối đa {{ cycleLimit }} dòng).</div>
      <v-chip-group v-model="cycleStatus" mandatory selected-class="text-primary" class="mb-2">
        <v-chip v-for="f in cycleFilters" :key="f.value" :value="f.value" size="small" variant="outlined">
          {{ f.title }}<span v-if="f.count != null" class="ml-1 text-grey">({{ f.count }})</span>
        </v-chip>
      </v-chip-group>
      <v-table density="compact" class="rec-table">
        <thead>
          <tr><th>Khách</th><th>Dòng</th><th class="text-right">Chu kỳ (ngày)</th><th class="text-right">Số lần</th><th class="text-right">SL/lần</th><th>Lần cuối</th><th>Đến hạn</th><th>Trạng thái</th></tr>
        </thead>
        <tbody>
          <tr v-if="cyclesLoading"><td colspan="8" class="text-grey">Đang tải...</td></tr>
          <tr v-else-if="cyclesError"><td colspan="8" class="text-error">{{ cyclesError }}</td></tr>
          <tr v-else-if="!cycles.length"><td colspan="8" class="text-grey">Không có dòng nào.</td></tr>
          <tr v-for="r in cycles" v-else :key="r.customer_code + r.line">
            <td>{{ r.customer_code }}<div v-if="r.name" class="text-caption text-grey">{{ r.name }}</div></td>
            <td>{{ r.line }}</td>
            <td class="text-right">{{ r.interval_days }}<span v-if="r.variation > 0.5" class="text-caption text-grey" title="Các lần nhập không đều"> ~</span></td>
            <td class="text-right">{{ r.orders }}</td>
            <td class="text-right">{{ r.avg_qty }}</td>
            <td>{{ formatDate(r.last_order_at) }}</td>
            <td>{{ formatDate(r.next_due_at) }}</td>
            <td><v-chip size="x-small" :color="cycleColor(r.status)" variant="tonal">{{ cycleName(r.status) }}</v-chip></td>
          </tr>
        </tbody>
      </v-table>
    </v-card>

    <!-- Bought together -->
    <v-card v-if="isAdmin" variant="outlined" class="pa-4 mb-4">
      <div class="d-flex align-center flex-wrap ga-2 mb-1">
        <div class="text-subtitle-1 font-weight-bold">Ma trận mua kèm</div>
        <v-spacer />
        <v-select v-model="cobuySort" :items="cobuySorts" density="compact" hide-details style="max-width: 200px" />
        <v-text-field v-model="cobuyQuery" density="compact" hide-details clearable prepend-inner-icon="mdi-magnify" placeholder="Tên dòng" style="max-width: 260px" />
      </div>
      <div class="text-caption text-grey mb-2">Đọc: khách nhập dòng A thì P(B|A) phần trăm số lần cũng nhập dòng B; lift &gt; 1 là mua kèm nhiều hơn ngẫu nhiên.</div>
      <v-table density="compact" class="rec-table">
        <thead>
          <tr><th>Dòng A</th><th>Dòng B</th><th class="text-right">P(B|A)</th><th class="text-right">Lift</th><th class="text-right">Giỏ chung</th><th class="text-right">Giỏ có A</th><th class="text-right">SL B/lần</th></tr>
        </thead>
        <tbody>
          <tr v-if="cobuyLoading"><td colspan="7" class="text-grey">Đang tải...</td></tr>
          <tr v-else-if="cobuyError"><td colspan="7" class="text-error">{{ cobuyError }}</td></tr>
          <tr v-else-if="!cobuyRules.length"><td colspan="7" class="text-grey">Chưa có luật nào (cần chạy làm mới, hoặc nới ngưỡng ở Thông số).</td></tr>
          <tr v-for="r in cobuyRules" v-else :key="r.line_a + '→' + r.line_b">
            <td>{{ r.line_a }}</td><td>{{ r.line_b }}</td>
            <td class="text-right">{{ pct(r.confidence) }}</td><td class="text-right">{{ r.lift }}</td>
            <td class="text-right">{{ r.pair_baskets }}</td><td class="text-right">{{ r.a_baskets }}</td><td class="text-right">{{ r.avg_qty_b }}</td>
          </tr>
        </tbody>
      </v-table>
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
import { useRoute } from 'vue-router'
import api from '../api'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const authStore = useAuthStore()
const tenantId = computed(() => route.params.tenantId as string)
const base = computed(() => `/tenants/${tenantId.value}/recommendations`)
const canEdit = computed(() => authStore.canEdit('ai_agents'))
const isOwner = computed(() => authStore.tenantPerms.role === 'owner')
const isAdmin = computed(() => ['owner', 'admin'].includes(authStore.tenantPerms.role))
const salesTenant = ref('')
const salesAllowed = ref<string[]>([])
let unmounted = false
const savingSales = ref(false)

const settings = ref<any>({ excluded_groups: [], weights: { basket: 0, vector: 0, urgency: 0, price: 0 } })
const defaults = ref<any>(null)
const status = ref<any>({})
const counts = ref<any>({})
const schedule = ref({ enabled: false, cron: '30 1 * * *' })
const loadError = ref('')
const saving = ref(false)
const savingSchedule = ref(false)
const refreshing = ref(false)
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
  { key: 'basket', label: 'w1 Mua kèm' },
  { key: 'vector', label: 'w2 Tương đồng' },
  { key: 'urgency', label: 'w3 Đến hạn' },
  { key: 'price', label: 'w4 Giá bán' },
] as const
function weightShare(key: string) {
  const w = settings.value.weights || {}
  const sum = (w.basket || 0) + (w.vector || 0) + (w.urgency || 0) + (w.price || 0)
  return sum > 0 ? pct((w[key] || 0) / sum) : '0%'
}
const tolerancePct = computed({
  get: () => Math.round((settings.value.expand_price_tolerance || 0) * 100),
  set: (v: number) => { settings.value.expand_price_tolerance = (Number(v) || 0) / 100 },
})

const tiles = computed(() => [
  { label: 'Dòng sản phẩm', value: counts.value.lines ?? 0 },
  { label: 'Dòng có vector', value: counts.value.vector_lines ?? 0 },
  { label: 'Vector SKU đã lưu', value: counts.value.sku_vectors ?? 0 },
  { label: 'Dòng lịch sử bán', value: counts.value.purchases ?? 0 },
  { label: 'Khách có lịch sử', value: counts.value.customers ?? 0 },
  { label: 'Khách có vector khẩu vị', value: counts.value.profiles ?? 0 },
  { label: 'Chu kỳ nhập lại', value: counts.value.cycles ?? 0 },
  { label: 'Luật mua kèm', value: counts.value.cobuy_rules ?? 0 },
])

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

const cycles = ref<any[]>([])
const cycleCounts = ref<Record<string, number>>({})
const cycleLimit = ref(200)
const cycleStatus = ref('due')
const cycleQuery = ref('')
const cyclesLoading = ref(false)
const cyclesError = ref('')
const cycleFilters = computed(() => [
  { title: 'Cần nhắc', value: 'due', count: (cycleCounts.value.due_soon || 0) + (cycleCounts.value.overdue || 0) },
  { title: 'Quá hạn', value: 'overdue', count: cycleCounts.value.overdue || 0 },
  { title: 'Sắp đến hạn', value: 'due_soon', count: cycleCounts.value.due_soon || 0 },
  { title: 'Đã ngừng nhập', value: 'lapsed', count: cycleCounts.value.lapsed || 0 },
  { title: 'Chưa đến hạn', value: 'not_due', count: cycleCounts.value.not_due || 0 },
  { title: 'Tất cả', value: '', count: null },
])
const cobuyRules = ref<any[]>([])
const cobuyQuery = ref('')
const cobuySort = ref('pairs')
const cobuySorts = [
  { title: 'Nhiều giỏ chung nhất', value: 'pairs' },
  { title: 'P(B|A) cao nhất', value: 'confidence' },
  { title: 'Lift cao nhất', value: 'lift' },
]
const cobuyLoading = ref(false)
const cobuyError = ref('')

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
function formatDate(t: string) {
  return t ? new Date(t).toLocaleDateString('vi-VN') : ''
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

let cycleTimer: ReturnType<typeof setTimeout> | undefined
let cycleRequest = 0
async function loadCycles() {
  const request = ++cycleRequest
  cyclesLoading.value = true
  cyclesError.value = ''
  try {
    const { data } = await api.get(`${base.value}/cycles`, { params: { status: cycleStatus.value, q: cycleQuery.value || '' } })
    if (unmounted || request !== cycleRequest) return
    cycles.value = data.cycles || []
    cycleCounts.value = data.counts || {}
    cycleLimit.value = data.limit || 200
  } catch (error) {
    if (!unmounted && request === cycleRequest) cyclesError.value = errText(error)
  } finally {
    if (!unmounted && request === cycleRequest) cyclesLoading.value = false
  }
}
let cobuyTimer: ReturnType<typeof setTimeout> | undefined
let cobuyRequest = 0
async function loadCobuy() {
  const request = ++cobuyRequest
  cobuyLoading.value = true
  cobuyError.value = ''
  try {
    const { data } = await api.get(`${base.value}/cobuy`, { params: { q: cobuyQuery.value || '', sort: cobuySort.value } })
    if (unmounted || request !== cobuyRequest) return
    cobuyRules.value = data.rules || []
  } catch (error) {
    if (!unmounted && request === cobuyRequest) cobuyError.value = errText(error)
  } finally {
    if (!unmounted && request === cobuyRequest) cobuyLoading.value = false
  }
}
watch([cycleStatus, cycleQuery], () => {
  cycleRequest++
  cyclesLoading.value = true
  clearTimeout(cycleTimer)
  cycleTimer = setTimeout(loadCycles, 300)
})
watch([cobuyQuery, cobuySort], () => {
  cobuyRequest++
  cobuyLoading.value = true
  clearTimeout(cobuyTimer)
  cobuyTimer = setTimeout(loadCobuy, 300)
})

async function loadStatus() {
  const { data } = await api.get(`${base.value}/status`)
  status.value = data.status || {}
  counts.value = data.counts || {}
  return data
}

async function load() {
  loadError.value = ''
  try {
    const [s, st] = await Promise.all([api.get(`${base.value}/settings`), loadStatus()])
    settings.value = normalizeSettings(s.data.settings)
    defaults.value = s.data.defaults
    salesTenant.value = s.data.sales_tenant || ''
    salesAllowed.value = s.data.sales_tenants_allowed || []
    // The server lists the page's own job first.
    const job = (st.jobs || [])[0]
    if (job) schedule.value = { enabled: !!job.is_active, cron: job.schedule_cron || '30 1 * * *' }
  } catch (e) {
    loadError.value = errText(e)
  }
}

async function saveSalesTenant() {
  savingSales.value = true
  try {
    const { data } = await api.put(`${base.value}/sales-source`, { sales_tenant: salesTenant.value })
    salesTenant.value = data.sales_tenant || ''
    toast('Đã lưu. Áp dụng từ lần làm mới tiếp theo.')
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

async function saveSchedule() {
  savingSchedule.value = true
  try {
    const { data } = await api.put(`${base.value}/schedule`, schedule.value)
    schedule.value = { enabled: data.enabled, cron: data.cron }
    toast('Đã lưu lịch')
  } catch (e) {
    toast(errText(e), 'error')
  } finally {
    savingSchedule.value = false
  }
}

let pollTimer: ReturnType<typeof setTimeout> | undefined
async function refreshNow() {
  refreshing.value = true
  try {
    await api.post(`${base.value}/refresh`)
    if (unmounted) return
    toast('Đang làm mới. Trang sẽ cập nhật trong vài phút.')
    // Poll only the status (unsaved edits in the form stay) for up to 40
    // minutes, the job's time limit.
    const started = Date.now()
    const before = status.value.finished_at
    const poll = async () => {
      try {
        await loadStatus()
      } catch {
        // keep polling
      }
      if (unmounted) return
      if (status.value.finished_at !== before || Date.now() - started > 40 * 60000) {
        refreshing.value = false
        pollTimer = undefined
        if (isAdmin.value) {
          loadCycles()
          loadCobuy()
        }
        return
      }
      pollTimer = setTimeout(poll, 10000)
    }
    pollTimer = setTimeout(poll, 10000)
  } catch (e: any) {
    toast(e?.response?.status === 409 ? 'Đang có một lần làm mới chạy, chờ xong rồi thử lại.' : errText(e), 'error')
    refreshing.value = false
  }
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
  if (!v) return
  if (!customers.value.length) loadCustomers('')
  loadCycles()
  loadCobuy()
}, { immediate: true })
onBeforeUnmount(() => {
  unmounted = true
  clearTimeout(pollTimer)
  clearTimeout(customerTimer)
  clearTimeout(cycleTimer)
  clearTimeout(cobuyTimer)
})
</script>

<style scoped>
.rec-table td {
  vertical-align: top;
  padding-top: 6px !important;
  padding-bottom: 6px !important;
}
</style>
