<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, auth } from './api'
import { brand, loadBrand, logo } from './brand'

const route = useRoute()
const router = useRouter()
const version = ref('')
const isAdmin = ref(false)
const email = ref('')
const menuOpen = ref(false)
watch(() => route.fullPath, () => (menuOpen.value = false))
// Tapping a link closes the phone menu, also when it is the current page.
const closeOnLink = (e: MouseEvent) => {
  if ((e.target as HTMLElement).closest('a')) menuOpen.value = false
}

async function loadMe() {
  if (!auth.token) return
  try {
    const me = await api.me()
    isAdmin.value = me.user.isAdmin
    email.value = me.user.email
  } catch {
    /* a page shows the error */
  }
}

onMounted(async () => {
  loadBrand()
  try {
    version.value = (await api.health()).version
  } catch {
    version.value = 'offline'
  }
})
watch(
  () => route.meta.public,
  (pub) => {
    if (!pub) loadMe()
  },
  { immediate: true },
)

async function signOut() {
  try {
    await api.logout()
  } catch {
    /* the token may already be gone */
  }
  auth.clear()
  isAdmin.value = false
  router.push('/sign-in')
}
</script>

<template>
  <RouterView v-if="route.meta.public" />
  <div v-else class="shell" :class="{ 'menu-open': menuOpen }">
    <header class="topbar">
      <span class="brand"><img v-if="logo" :src="logo" alt="" class="logo" />{{ brand.name }}</span>
      <button class="small" :aria-expanded="menuOpen" @click="menuOpen = !menuOpen">{{ menuOpen ? 'Close' : 'Menu' }}</button>
    </header>
    <aside class="nav" @click="closeOnLink">
      <div class="brand">
        <img v-if="logo" :src="logo" alt="" class="logo" />
        <span>{{ brand.name }}</span>
      </div>
      <RouterLink to="/">Overview</RouterLink>
      <RouterLink to="/workspaces">Workspaces</RouterLink>
      <RouterLink to="/dashboards">Dashboards</RouterLink>
      <RouterLink to="/assistant">Ask</RouterLink>
      <RouterLink to="/devices">Devices</RouterLink>
      <RouterLink to="/device-types">Device types</RouterLink>
      <RouterLink to="/flows">Flows</RouterLink>
      <RouterLink to="/calculations">Calculations</RouterLink>
      <RouterLink to="/automations">Automations</RouterLink>
      <RouterLink to="/alarms">Alarms</RouterLink>
      <RouterLink to="/firmware">Firmware</RouterLink>
      <RouterLink to="/lorawan">LoRaWAN</RouterLink>
      <RouterLink to="/reports">Reports</RouterLink>
      <RouterLink to="/integrations">Integrations</RouterLink>
      <RouterLink to="/packs">Starter packs</RouterLink>
      <RouterLink to="/sharing">Sharing</RouterLink>
      <RouterLink v-if="isAdmin" to="/admin">Admin</RouterLink>
      <div class="foot">
        <RouterLink to="/account">{{ email || 'Account' }}</RouterLink>
        <button class="link" @click="signOut">Sign out</button>
        <div class="version">Server {{ version }}</div>
        <div v-if="brand.supportEmail" class="version">Help: {{ brand.supportEmail }}</div>
      </div>
    </aside>
    <main class="main"><RouterView /></main>
  </div>
</template>
