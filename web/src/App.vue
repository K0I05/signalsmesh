<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, auth } from './api'

const router = useRouter()
const version = ref('')
onMounted(async () => {
  try {
    version.value = (await api.health()).version
  } catch {
    version.value = 'offline'
  }
})
function signOut() {
  auth.clear()
  router.push('/sign-in')
}
</script>

<template>
  <div class="shell">
    <aside class="nav">
      <div class="brand">SignalsMesh</div>
      <RouterLink to="/">Overview</RouterLink>
      <RouterLink to="/workspaces">Workspaces</RouterLink>
      <RouterLink to="/dashboards">Dashboards</RouterLink>
      <RouterLink to="/devices">Devices</RouterLink>
      <RouterLink to="/device-types">Device types</RouterLink>
      <RouterLink to="/flows">Flows</RouterLink>
      <RouterLink to="/alarms">Alarms</RouterLink>
      <RouterLink to="/sharing">Sharing</RouterLink>
      <div class="foot">
        <button class="link" @click="signOut">Sign out</button>
        <div class="version">Server {{ version }}</div>
      </div>
    </aside>
    <main class="main"><RouterView /></main>
  </div>
</template>
