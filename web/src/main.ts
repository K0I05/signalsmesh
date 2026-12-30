import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Home from './views/Home.vue'
import Replay from './views/Replay.vue'
import SignIn from './views/SignIn.vue'
import Workspaces from './views/Workspaces.vue'
import Devices from './views/Devices.vue'
import Sharing from './views/Sharing.vue'
import DeviceTypes from './views/DeviceTypes.vue'
import Flows from './views/Flows.vue'
import Calculations from './views/Calculations.vue'
import Automations from './views/Automations.vue'
import Assets from './views/Assets.vue'
import Relationships from './views/Relationships.vue'
import Cameras from './views/Cameras.vue'
import SignalPage from './views/Signal.vue'
import Roads from './views/Roads.vue'
import Winter from './views/Winter.vue'
import Buildings from './views/Buildings.vue'
import Fields from './views/Fields.vue'
import Floods from './views/Floods.vue'
import Parking from './views/Parking.vue'
import Waste from './views/Waste.vue'
import Signals from './views/Signals.vue'
import Alarms from './views/Alarms.vue'
import Calibrations from './views/Calibrations.vue'
import OperatorLog from './views/OperatorLog.vue'
import Incidents from './views/Incidents.vue'
import IncidentPage from './views/Incident.vue'
import Weather from './views/Weather.vue'
import WorkZones from './views/WorkZones.vue'
import Approvals from './views/Approvals.vue'
import Dashboards from './views/Dashboards.vue'
import DashboardView from './views/Dashboard.vue'
import Account from './views/Account.vue'
import Admin from './views/Admin.vue'
import EdgeNodes from './views/EdgeNodes.vue'
import EdgeNodePage from './views/EdgeNode.vue'
import Integrations from './views/Integrations.vue'
import Reports from './views/Reports.vue'
import Packs from './views/Packs.vue'
import Firmware from './views/Firmware.vue'
import LoRaWAN from './views/LoRaWAN.vue'
import Assistant from './views/Assistant.vue'
import Systems from './views/Systems.vue'
import SystemPage from './views/System.vue'
import Vehicles from './views/Vehicles.vue'
import Help from './views/Help.vue'
import SharedLink from './views/SharedLink.vue'
import AcceptInvite from './views/AcceptInvite.vue'
import { auth } from './api'
import './theme'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: Home },
    { path: '/replay', component: Replay },
    { path: '/sign-in', component: SignIn, meta: { public: true } },
    { path: '/shared/:token', component: SharedLink, meta: { public: true } },
    { path: '/invite/:token', component: AcceptInvite, meta: { public: true } },
    { path: '/systems', component: Systems },
    { path: '/systems/:id', component: SystemPage },
    { path: '/workspaces', component: Workspaces },
    { path: '/devices', component: Devices },
    { path: '/assets', component: Assets },
    { path: '/relationships', component: Relationships },
    { path: '/cameras', component: Cameras },
    { path: '/roads', component: Roads },
    { path: '/winter', component: Winter },
    { path: '/fields', component: Fields },
    { path: '/floods', component: Floods },
    { path: '/parking', component: Parking },
    { path: '/waste', component: Waste },
    { path: '/buildings', component: Buildings },
    { path: '/signals', component: Signals },
    { path: '/signals/:id', component: SignalPage },
    { path: '/vehicles', component: Vehicles },
    { path: '/sharing', component: Sharing },
    { path: '/device-types', component: DeviceTypes },
    { path: '/flows', component: Flows },
    { path: '/calculations', component: Calculations },
    { path: '/automations', component: Automations },
    { path: '/alarms', component: Alarms },
    { path: '/calibrations', component: Calibrations },
    { path: '/log', component: OperatorLog },
    { path: '/incidents', component: Incidents },
    { path: '/incidents/:id', component: IncidentPage },
    { path: '/weather', component: Weather },
    { path: '/work-zones', component: WorkZones },
    { path: '/approvals', component: Approvals },
    { path: '/dashboards', component: Dashboards },
    { path: '/dashboards/:id', component: DashboardView },
    { path: '/account', component: Account },
    { path: '/admin', component: Admin },
    { path: '/edge-nodes', component: EdgeNodes },
    { path: '/edge-nodes/:id', component: EdgeNodePage },
    { path: '/integrations', component: Integrations },
    { path: '/reports', component: Reports },
    { path: '/packs', component: Packs },
    { path: '/firmware', component: Firmware },
    { path: '/lorawan', component: LoRaWAN },
    { path: '/assistant', component: Assistant },
    { path: '/help', component: Help },
    { path: '/help/:page', component: Help },
  ],
})
router.beforeEach((to) => {
  if (!to.meta.public && !auth.token) return { path: '/sign-in', query: to.fullPath !== '/' ? { next: to.fullPath } : {} }
})

createApp(App).use(router).mount('#app')

// Installable app: the service worker caches the app shell (never API data).
if ('serviceWorker' in navigator && import.meta.env.PROD) {
  window.addEventListener('load', () => navigator.serviceWorker.register('/sw.js').catch(() => {}))
}
