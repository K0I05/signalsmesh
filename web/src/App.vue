<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api } from './api'

const version = ref('')
onMounted(async () => {
  try {
    version.value = (await api.health()).version
  } catch {
    version.value = 'offline'
  }
})
</script>

<template>
  <div class="shell">
    <aside class="nav">
      <div class="brand">SignalsMesh</div>
      <RouterLink to="/">Overview</RouterLink>
      <RouterLink to="/workspaces">Workspaces</RouterLink>
      <span class="soon">Devices</span>
      <span class="soon">Dashboards</span>
      <span class="soon">Flows</span>
      <span class="soon">Sharing</span>
      <div class="version">Server {{ version }}</div>
    </aside>
    <main class="main"><RouterView /></main>
  </div>
</template>
