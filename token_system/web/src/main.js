import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Channels from './pages/Channels.vue'
import Routes from './pages/Routes.vue'
import Tenants from './pages/Tenants.vue'
import Tokens from './pages/Tokens.vue'
import Playground from './pages/Playground.vue'
import './styles.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/channels' },
    { path: '/channels', component: Channels },
    { path: '/routes', component: Routes },
    { path: '/tenants', component: Tenants },
    { path: '/tokens', component: Tokens },
    { path: '/playground', component: Playground },
  ],
})

createApp(App).use(router).mount('#app')
