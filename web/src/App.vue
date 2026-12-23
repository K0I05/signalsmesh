<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, auth } from './api'
import { badge, countAlarms, openAlarms } from './attention'
import { brand, loadBrand, logo } from './brand'
import { MENU } from './menu'
import { current, forgetWorkspaces, loadWorkspaces, pick, tree, workspaces } from './workspace'
import DialogHost from './components/DialogHost.vue'
import Icon from './components/Icon.vue'
import QuickFind from './components/QuickFind.vue'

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
    await loadWorkspaces()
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
  leave()
}
function leave(query = {}) {
  auth.clear()
  forgetWorkspaces()
  isAdmin.value = false
  finding.value = false
  router.push({ path: '/sign-in', query })
}
const expired = () => !route.meta.public && leave({ next: route.fullPath })

// ---- quick search ----
const finding = ref(false)
function shortcut(e: KeyboardEvent) {
  if (!(e.ctrlKey || e.metaKey) || e.key.toLowerCase() !== 'k' || route.meta.public) return
  e.preventDefault()
  finding.value = !finding.value
}
const mac = /Mac|iPhone|iPad/.test(navigator.platform)

// ---- open alarms next to the menu entry ----
watch(current, countAlarms)
watch(() => route.path, () => !route.meta.public && countAlarms())
const timer = setInterval(() => !route.meta.public && !document.hidden && countAlarms(), 60000)

onMounted(() => {
  window.addEventListener('keydown', shortcut)
  window.addEventListener('signed-out', expired)
})
onUnmounted(() => {
  clearInterval(timer)
  window.removeEventListener('keydown', shortcut)
  window.removeEventListener('signed-out', expired)
})
</script>

<template>
  <RouterView v-if="route.meta.public" />
  <div v-else class="shell" :class="{ 'menu-open': menuOpen }">
    <header class="topbar">
      <span class="brand"><img v-if="logo" :src="logo" alt="" class="logo" />{{ brand.name }}</span>
      <button class="small" aria-label="Find" @click="finding = true"><Icon name="search" /></button>
      <button class="small" :aria-expanded="menuOpen" @click="menuOpen = !menuOpen">{{ menuOpen ? 'Close' : 'Menu' }}</button>
    </header>
    <aside class="nav" @click="closeOnLink">
      <div class="brand">
        <img v-if="logo" :src="logo" alt="" class="logo" />
        <span>{{ brand.name }}</span>
      </div>
      <button class="find" @click="finding = true"><Icon name="search" /> Find <kbd>{{ mac ? '⌘K' : 'Ctrl K' }}</kbd></button>
      <label v-if="workspaces.length" class="switcher">
        Workspace
        <select :value="current" @change="pick(($event.target as HTMLSelectElement).value)">
          <option v-for="t in tree" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option>
        </select>
      </label>
      <nav v-for="g in MENU" :key="g.title" :aria-label="g.title">
        <p class="nav-title">{{ g.title }}</p>
        <template v-for="p in g.pages" :key="p.to">
          <RouterLink v-if="!p.admin || isAdmin" :to="p.to" :class="{ here: p.to !== '/' && route.path.startsWith(p.to + '/') }">
            <Icon :name="p.icon" /> {{ p.name }}
            <span v-if="p.to === '/alarms' && openAlarms" class="nav-count" :title="`${badge(openAlarms)} open`">{{ badge(openAlarms) }}</span>
          </RouterLink>
        </template>
      </nav>
      <div class="foot">
        <RouterLink to="/account">{{ email || 'Account' }}</RouterLink>
        <button class="link" @click="signOut">Sign out</button>
        <div class="version">Server {{ version }}</div>
        <div v-if="brand.supportEmail" class="version">Help: {{ brand.supportEmail }}</div>
      </div>
    </aside>
    <main class="main"><RouterView /></main>
    <QuickFind v-if="finding" :admin="isAdmin" @close="finding = false" />
  </div>
  <DialogHost />
</template>
