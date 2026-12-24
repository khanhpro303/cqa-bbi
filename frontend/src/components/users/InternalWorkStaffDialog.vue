<template>
  <v-dialog :model-value="modelValue" max-width="700" persistent @update:model-value="emit('update:modelValue', $event)">
    <v-card>
      <v-card-title>Cấu hình giao việc · {{ user?.name }}</v-card-title>
      <v-card-subtitle>Chức vụ giúp Đồng nghiệp trình bày đúng người. Phạm vi giao việc do danh sách bên dưới quyết định.</v-card-subtitle>
      <v-card-text>
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-3">{{ error }}</v-alert>
        <v-skeleton-loader v-if="loading" type="article" />
        <v-form v-else>
          <v-row><v-col cols="12" md="6"><v-text-field v-model="form.job_title" label="Chức vụ" maxlength="100" /></v-col><v-col cols="12" md="6">
            <v-select v-if="departments.length" v-model="form.department" :items="departments" label="Bộ phận" clearable data-testid="staff-department"
              hint="Danh sách lấy từ file MEMORY.md trên Google Drive. Muốn thêm phòng ban thì thêm ở đó." persistent-hint
              :error-messages="unlisted ? `“${form.department}” không có trong danh sách phòng ban. Hãy chọn lại.` : ''" />
            <v-text-field v-else v-model="form.department" label="Bộ phận" maxlength="100" data-testid="staff-department-text" />
          </v-col></v-row>
          <v-autocomplete v-model="form.manager_user_id" :items="managerOptions" label="Quản lý trực tiếp" clearable item-title="title" item-value="value" />
          <v-autocomplete v-model="form.assignee_user_ids" :items="assigneeOptions" label="Được giao việc cho" multiple chips closable-chips item-title="title" item-value="value"
            hint="Để trống nếu nhân viên này chỉ theo dõi việc của mình." persistent-hint />
        </v-form>
      </v-card-text>
      <v-card-actions><v-spacer /><v-btn :disabled="saving" @click="emit('update:modelValue', false)">Hủy</v-btn><v-btn color="primary" :loading="saving" data-testid="staff-task-settings-save" @click="save">Lưu</v-btn></v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import api from '../../api'

interface StaffUser { user_id: string; name: string; email?: string; role?: string }
interface StaffForm { job_title: string; department: string | null; manager_user_id: string | null; assignee_user_ids: string[] }
const props = defineProps<{ modelValue: boolean; tenantId: string; user: StaffUser | null; users: StaffUser[] }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; saved: [] }>()
const loading = ref(false), saving = ref(false), error = ref('')
const emptyForm = (): StaffForm => ({ job_title: '', department: null, manager_user_id: null, assignee_user_ids: [] })
const form = ref<StaffForm>(emptyForm())
// Departments listed in the connected Drive folder. Without a list the name is typed.
const departments = ref<string[]>([])
const unlisted = computed(() => !!form.value.department && !departments.value.includes(form.value.department))
// The server compares departments this way too (knowledge.NormalizeTag).
const plain = (name: string) => name.normalize('NFC').trim().replace(/\s+/g, ' ').toLowerCase()
const userOptions = computed(() => props.users.filter(item => item.user_id !== props.user?.user_id).map(item => ({ title: `${item.name}${item.email ? ` · ${item.email}` : ''}`, value: item.user_id })))
const managerOptions = computed(() => userOptions.value)
const assigneeOptions = computed(() => userOptions.value)

async function load() {
  if (!props.modelValue || !props.user) return
  loading.value = true; error.value = ''; form.value = emptyForm(); departments.value = []
  try {
    const { data } = await api.get(`/tenants/${props.tenantId}/managed-internal-work/staff/${props.user.user_id}`)
    departments.value = Array.isArray(data?.departments) ? data.departments : []
    const department = data?.department || null
    form.value = { job_title: data?.job_title || '', department: departments.value.find(name => plain(name) === plain(department || '')) || department, manager_user_id: data?.manager_user_id || null, assignee_user_ids: Array.isArray(data?.assignee_user_ids) ? data.assignee_user_ids : [] }
  } catch (caught) { error.value = message(caught, 'Không tải được cấu hình giao việc.') }
  finally { loading.value = false }
}
async function save() {
  if (!props.user || saving.value) return
  saving.value = true; error.value = ''
  try {
    await api.put(`/tenants/${props.tenantId}/managed-internal-work/staff/${props.user.user_id}`, form.value)
    emit('saved'); emit('update:modelValue', false)
  } catch (caught) { error.value = message(caught, 'Không lưu được cấu hình giao việc.') }
  finally { saving.value = false }
}
function message(caught: unknown, fallback: string) { if (!isAxiosError(caught)) return fallback; if (caught.response?.status === 403) return 'Bạn không có quyền sửa cấu hình này.'; return caught.response?.data?.message || caught.response?.data?.error || fallback }
watch(() => [props.modelValue, props.user?.user_id], () => void load(), { immediate: true })
</script>
