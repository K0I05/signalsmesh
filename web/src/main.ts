import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Home from './views/Home.vue'
import SignIn from './views/SignIn.vue'
import Workspaces from './views/Workspaces.vue'
import Devices from './views/Devices.vue'
import Sharing from './views/Sharing.vue'
import DeviceTypes from './views/DeviceTypes.vue'
import Flows from './views/Flows.vue'
import Alarms from './views/Alarms.vue'
import Dashboards from './views/Dashboards.vue'
import DashboardView from './views/Dashboard.vue'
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
    { path: '/device-types', component: DeviceTypes },
    { path: '/flows', component: Flows },
    { path: '/alarms', component: Alarms },
    { path: '/dashboards', component: Dashboards },
    { path: '/dashboards/:id', component: DashboardView },
  ],
})
router.beforeEach((to) => {
  if (!to.meta.public && !auth.token) return '/sign-in'
})

createApp(App).use(router).mount('#app')
