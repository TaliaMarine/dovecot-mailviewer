import { createApp } from 'vue'
import { createPinia } from 'pinia'
import 'vuetify/styles'
import './styles/app.css'
import App from './App.vue'
import { router } from './router'
import { createFrkVuetify, installThemeCss } from './theme/vuetify'

installThemeCss()
createApp(App).use(createPinia()).use(router).use(createFrkVuetify()).mount('#app')
