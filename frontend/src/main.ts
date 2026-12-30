import { createApp } from 'vue'
import { createPinia } from 'pinia'
import vuetify from './plugins/vuetify'
import './styles/scrollbar.css'
import './styles/typography-legacy.css'
import './styles/surfaces.css'
import './styles/dashboard-charts.css'
import './styles/dashboard-skeleton.css'
import './styles/chat-skins.css'
import './styles/mobile.css'
import './styles/ascii-reveal.css'
import i18n from './i18n'
import router from './router'
import App from './App.vue'
import { installResponsiveTables } from './plugins/responsive-tables'
import { watch } from 'vue'

const app = createApp(App)
app.use(createPinia())
app.use(vuetify)
app.use(i18n)
app.use(router)
app.mount('#app')
installResponsiveTables()
// Vuetify's own texts (table footers, date pickers) follow the app language.
watch(() => i18n.global.locale.value, (code) => {
  vuetify.locale.current.value = code === 'en' ? 'en' : 'vi'
}, { immediate: true })
