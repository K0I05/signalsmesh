import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Home from './views/Home.vue'
import SignIn from './views/SignIn.vue'
import Workspaces from './views/Workspaces.vue'
import Devices from './views/Devices.vue'
import Sharing from './views/Sharing.vue'
import { auth } from './api'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: Home },
    { path: '/sign-in', component: SignIn, meta: { public: true } },
    { path: '/workspaces', component: Workspaces },
    { path: '/devices', component: Devices },
    { path: '/sharing', component: Sharing },
  ],
})
router.beforeEach((to) => {
  if (!to.meta.public && !auth.token) return '/sign-in'
})

createApp(App).use(router).mount('#app')
