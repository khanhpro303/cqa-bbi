<template>
  <div>
    <h3 class="text-h6 mb-2">Nội dung báo cáo</h3>
    <div class="text-body-2 text-grey-darken-1 mb-4">
      Báo cáo đọc dữ liệu đã có: tóm tắt phiên chat trong Quản trị, Khiếu nại, đơn Cloudify khách đã xác nhận,
      Messenger Insights (tiềm năng, nhu cầu) và Chất lượng CSKH. AI chỉ tóm tắt hội thoại Zalo chưa có tóm tắt và
      viết phần tổng quan, nhận xét.
    </div>

    <v-radio-group v-model="config.day" :label="'Ngày báo cáo'" @update:model-value="save">
      <v-radio value="previous" label="Hôm qua (chạy buổi sáng, ví dụ 8:00)" />
      <v-radio value="current" label="Hôm nay đến lúc chạy (chạy cuối ngày, ví dụ 18:00)" />
    </v-radio-group>

    <div class="text-subtitle-2 mb-1">Phần báo cáo</div>
    <div class="d-flex flex-wrap ga-4 mb-2">
      <v-checkbox v-model="config.sections" value="zalo" hide-details density="compact" @update:model-value="save">
        <template #label>
          <span><img :src="ZALO_LOGO_URL" width="16" height="16" alt="" class="mr-1 align-middle" />Zalo: từng nhóm khách</span>
        </template>
      </v-checkbox>
      <v-checkbox v-model="config.sections" value="messenger" hide-details density="compact" @update:model-value="save">
        <template #label>
          <span><ChannelAvatar channel-type="facebook" variant="bare" size="16" class="mr-1" aria-hidden="true" />Messenger: chart + nhận xét</span>
        </template>
      </v-checkbox>
    </div>

    <v-text-field
      v-model.number="config.zalo_chats_in_message"
      type="number"
      min="1"
      max="100"
      label="Số nhóm khách liệt kê trong tin Zalo"
      hint="Ưu tiên nhóm có khiếu nại, việc chưa xử lý, đơn. Bản đầy đủ nằm ở trang Báo cáo vận hành."
      persistent-hint
      class="mt-4"
      style="max-width: 420px"
      @update:model-value="save"
    />
    <v-switch
      v-model="config.chart_image"
      :disabled="!includeMessenger"
      color="primary"
      hide-details
      class="mt-2"
      @update:model-value="save"
    >
      <template #label>
        <span>
          Gửi kèm ảnh biểu đồ
          <span class="text-no-wrap"><ChannelAvatar channel-type="facebook" variant="bare" size="16" class="mr-1" aria-hidden="true" />Messenger</span>
          vào nhóm
          <span class="text-no-wrap"><img :src="ZALO_LOGO_URL" width="16" height="16" alt="" class="mr-1 align-middle" />Zalo</span>
        </span>
      </template>
    </v-switch>

    <v-alert type="info" variant="tonal" density="compact" class="mt-4">
      Nội dung AI viết sửa ở <b>AI Engine › Prompt cho các tác vụ AI › Báo cáo</b>; model chọn ở
      <b>Agents AI › Model tác vụ</b> (nhóm "Báo cáo"). Không chọn kênh nào ở bước trước nghĩa là lấy tất cả kênh Zalo và Fanpage.
    </v-alert>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive } from 'vue'
import ChannelAvatar from '../channels/ChannelAvatar.vue'
import { ZALO_LOGO_URL } from '../../utils/channel'

const form = defineModel<Record<string, any>>('form', { required: true })

interface OpsConfig { day: string; sections: string[]; zalo_chats_in_message: number; chart_image: boolean }

function parse(raw: unknown): OpsConfig {
  let v: any = {}
  try { v = typeof raw === 'string' ? JSON.parse(raw || '{}') : (raw || {}) } catch { v = {} }
  if (Array.isArray(v)) v = {}
  return {
    day: v.day === 'current' ? 'current' : 'previous',
    sections: Array.isArray(v.sections) && v.sections.length ? v.sections : ['zalo', 'messenger'],
    zalo_chats_in_message: Number(v.zalo_chats_in_message) > 0 ? Number(v.zalo_chats_in_message) : 15,
    chart_image: v.chart_image !== false,
  }
}

const config = reactive(parse(form.value.rules_config))
const includeMessenger = computed(() => config.sections.includes('messenger'))

function save() {
  if (!includeMessenger.value) {
    config.chart_image = false
  }
  form.value.rules_config = JSON.stringify({ ...config, zalo_chats_in_message: Math.min(100, Math.max(1, Number(config.zalo_chats_in_message) || 15)) })
}
save()
</script>
