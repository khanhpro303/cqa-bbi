<template>
  <div data-testid="sepay-notify-config">
    <h3 class="text-h6 mb-2">Báo những giao dịch nào</h3>
    <div class="text-body-2 text-medium-emphasis mb-4">
      Mỗi khi SePay thấy tiền vào (hoặc ra) trên tài khoản ngân hàng của công ty, tác vụ này tự gửi một tin vào nhóm
      đã chọn ở bước sau. Không cần kế toán tổng hợp tay nữa.
    </div>

    <v-alert v-if="setupError" type="error" variant="tonal" density="compact" class="mb-4">{{ setupError }}</v-alert>
    <v-alert v-else-if="setup && !setup.connected" type="warning" variant="tonal" density="compact" class="mb-4">
      CQA chưa có khoá bảo mật SePay nên chưa nhận được giao dịch nào. Chủ tài khoản CQA vào
      <router-link :to="`/${tenantId}/settings?tab=sepay`">Cài đặt › Ngân hàng (SePay)</router-link>
      để lấy địa chỉ webhook và khoá, rồi dán vào my.sepay.vn. Bạn vẫn tạo được tác vụ trước.
    </v-alert>
    <v-alert v-else-if="setup" type="success" variant="tonal" density="compact" class="mb-4">
      Đã kết nối SePay.
      <span v-if="setup.last_received_at">Giao dịch gần nhất CQA nhận lúc {{ formatTime(setup.last_received_at) }}.</span>
      <span v-else>Chưa nhận giao dịch nào: hãy thử "Mô phỏng giao dịch" trên my.sepay.vn.</span>
    </v-alert>

    <div class="text-subtitle-2 mb-1">Loại giao dịch</div>
    <div class="d-flex flex-wrap ga-4 mb-4">
      <v-checkbox v-model="config.directions" value="in" label="Tiền vào (khách chuyển khoản)" hide-details density="compact" />
      <v-checkbox v-model="config.directions" value="out" label="Tiền ra (công ty chuyển đi)" hide-details density="compact" />
    </div>

    <div class="text-subtitle-2 mb-1">Tài khoản ngân hàng</div>
    <div class="text-body-2 text-medium-emphasis mb-2">
      Để trống = báo mọi tài khoản SePay gửi về. Thêm tài khoản nếu nhóm này chỉ cần biết tiền của một vài tài khoản.
      Tên gợi nhớ sẽ hiện trong tin báo (ví dụ "TK công ty VCB"); số tài khoản chỉ hiện 4 số cuối.
    </div>
    <div v-for="(account, idx) in config.accounts" :key="idx" class="d-flex flex-wrap ga-2 align-center mb-2">
      <v-text-field
        v-model="account.number"
        label="Số tài khoản hoặc VA"
        density="compact"
        hide-details
        style="max-width: 240px"
        :data-testid="`sepay-account-number-${idx}`"
      />
      <v-text-field
        v-model="account.label"
        label="Tên gợi nhớ (không bắt buộc)"
        density="compact"
        hide-details
        maxlength="80"
        style="max-width: 280px"
      />
      <v-btn icon="mdi-close" size="small" variant="text" :aria-label="'Xoá tài khoản'" @click="config.accounts.splice(idx, 1)" />
    </div>
    <div class="d-flex flex-wrap ga-2 align-center mb-4">
      <v-btn size="small" variant="tonal" prepend-icon="mdi-plus" :disabled="config.accounts.length >= 50" @click="config.accounts.push({ number: '', label: '' })">
        Thêm tài khoản
      </v-btn>
      <template v-if="unusedSeen.length">
        <span class="text-caption text-medium-emphasis ml-2">SePay đã gửi giao dịch của:</span>
        <v-chip
          v-for="seen in unusedSeen"
          :key="seen.key"
          size="small"
          variant="outlined"
          prepend-icon="mdi-bank-plus"
          @click="addSeen(seen)"
        >
          {{ seen.title }}
        </v-chip>
      </template>
    </div>

    <v-text-field
      v-model.number="config.min_amount"
      type="number"
      min="0"
      step="1000"
      label="Chỉ báo từ số tiền (đồng)"
      hint="0 = báo mọi số tiền"
      persistent-hint
      density="compact"
      style="max-width: 280px"
      class="mb-4"
    />

    <v-switch
      v-model="config.match_customer"
      color="primary"
      density="compact"
      hide-details
      label="Ghi tên khách theo mã KH trong nội dung chuyển khoản"
    />
    <div class="text-caption text-medium-emphasis mb-4">
      CQA tìm mã KH trong mã thanh toán SePay gửi về, không có thì tìm trong nội dung chuyển khoản, rồi đối chiếu với
      danh sách khách ERP đã lưu. Khách chỉ cần ghi phần mã đầu: "S052" khớp "S052 - Đen Helmets", không nhầm sang S0520.
      Nếu trùng nhiều mã (ví dụ mã chính và mã ký gửi), tin báo liệt kê các mã đó để kế toán xác nhận, không tự chọn.
      Không tìm thấy mã thì tin vẫn gửi, chỉ không có dòng khách.
    </div>

    <v-alert type="info" variant="tonal" density="compact">
      Nội dung tin báo sửa ở <b>AI Engine › Prompt cho các tác vụ AI › Cảnh báo › Báo tiền vào tài khoản (SePay)</b>
      (dùng chung cho mọi tác vụ loại này). Bước sau chọn nhóm Zalo / Telegram / email nhận tin.
    </v-alert>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import api from '../../api'
import { maskAccount, parseSePayConfig, type SePayNotifyConfig } from '../../utils/sepay-notify'

const props = defineProps<{ tenantId: string }>()
const model = defineModel<SePayNotifyConfig>('config', { required: true })

interface SeenAccount { gateway: string; account_number: string; sub_account?: string; count: number; last_at: string }
interface Setup { connected: boolean; last_received_at: string | null; accounts: SeenAccount[] }

const config = reactive(parseSePayConfig(model.value))
const setup = ref<Setup | null>(null)
const setupError = ref('')

watch(config, () => {
  model.value = {
    directions: [...config.directions],
    accounts: config.accounts.map(a => ({ number: a.number, label: a.label })),
    min_amount: Math.max(0, Math.floor(Number(config.min_amount) || 0)),
    match_customer: config.match_customer,
  }
}, { deep: true, immediate: true })

function normalize(n: string) {
  return (n || '').replace(/[\s.-]/g, '').toUpperCase()
}

const unusedSeen = computed(() => {
  const used = new Set(config.accounts.map(a => normalize(a.number)))
  const out: { key: string; number: string; title: string; gateway: string }[] = []
  for (const s of setup.value?.accounts || []) {
    const number = s.sub_account || s.account_number
    if (!number || used.has(normalize(number)) || out.some(o => o.key === normalize(number))) continue
    const kind = s.sub_account ? 'VA ' : ''
    out.push({ key: normalize(number), number, gateway: s.gateway, title: `${s.gateway} ${kind}${maskAccount(number)}` })
  }
  return out.slice(0, 12)
})

function addSeen(seen: { number: string; gateway: string }) {
  config.accounts.push({ number: seen.number, label: '' })
}

function formatTime(iso: string) {
  return new Date(iso).toLocaleString('vi-VN', { timeZone: 'Asia/Ho_Chi_Minh', hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit', year: 'numeric' })
}

onMounted(async () => {
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/jobs/sepay/setup`)
    setup.value = data
  } catch {
    setupError.value = 'Không tải được trạng thái kết nối SePay.'
  }
})
</script>
