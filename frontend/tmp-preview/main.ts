import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import { VApp, VMain, VContainer } from 'vuetify/components'
import vuetify from '../src/plugins/vuetify'
import '../src/styles/scrollbar.css'
import '../src/styles/typography-legacy.css'
import '../src/styles/surfaces.css'
import '../src/styles/mobile.css'
import i18n from '../src/i18n'
import TaskPromptsCard from '../src/components/TaskPromptsCard.vue'
const q = new URLSearchParams(location.search)
const app = createApp({ render: () => h(VApp, null, () => h(VMain, null, () => h(VContainer, { style: 'max-width:1040px' }, () => h(TaskPromptsCard, { tenantId: 'mau' })))) })
app.use(createPinia()).use(vuetify).use(i18n)
if (q.get('dark')) vuetify.theme.change('dark')
app.mount('#app')
