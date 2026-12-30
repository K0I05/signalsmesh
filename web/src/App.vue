<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, auth } from './api'
import { badge, countAlarms, countApprovals, countIncidents, openAlarms, openIncidents, waitingApprovals } from './attention'
import { lostSince } from './connection'
import { brand, loadBrand, logo } from './brand'
import { MENU } from './menu'
import { closeHelp, helpAt, openHelp, topicFor } from './help'
import { stop } from './road'
import { current, forgetWorkspaces, loadWorkspaces, pick, tree, workspaces } from './workspace'
import HelpPanel from './components/HelpPanel.vue'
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
  closeHelp()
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
// ? opens the guide about the page, except while somebody types.
function helpKey(e: KeyboardEvent) {
  const t = e.target as HTMLElement
  if (e.key !== '?' || e.ctrlKey || e.metaKey || e.altKey || route.meta.public || t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName)) return
  e.preventDefault()
  if (helpAt.value) closeHelp()
  // In a dialog, its own ? knows better what it is about.
  else openHelp([...document.querySelectorAll<HTMLElement>('dialog[open] [data-help]')].at(-1)?.dataset.help ?? topicFor(route.path))
}
// An open guide follows to the next page.
watch(() => route.path, (path) => {
  if (path.startsWith('/help')) closeHelp()
  else if (helpAt.value?.docked && MENU.some((g) => g.pages.some((p) => p.to === path))) openHelp(topicFor(path))
})
const mac = /Mac|iPhone|iPad/.test(navigator.platform)

// ---- open alarms, incidents and waiting approvals next to their menu entries ----
const COUNTS: Record<string, { n: typeof openAlarms; what: string }> = {
  '/alarms': { n: openAlarms, what: 'open' },
  '/incidents': { n: openIncidents, what: 'open' },
  '/approvals': { n: waitingApprovals, what: 'waiting for an answer' },
}
const countOf = (to: string) => COUNTS[to]?.n.value ?? 0
const countAll = () => (countAlarms(), countApprovals(), countIncidents())
watch(current, () => countAll())
watch(() => route.path, () => !route.meta.public && countAll())
const timers = [
  setInterval(() => !route.meta.public && !document.hidden && (countAlarms(), countIncidents()), 60000),
  // These run out within minutes, so look more often.
  setInterval(() => !route.meta.public && !document.hidden && countApprovals(), 20000),
]

onMounted(() => {
  window.addEventListener('keydown', shortcut)
  window.addEventListener('keydown', helpKey)
  window.addEventListener('signed-out', expired)
})
onUnmounted(() => {
  timers.forEach(clearInterval)
  window.removeEventListener('keydown', shortcut)
  window.removeEventListener('keydown', helpKey)
  window.removeEventListener('signed-out', expired)
})
</script>

<template>
  <p v-if="lostSince" class="lost" role="alert">
    <b>{{ stop(`No connection since ${new Date(lostSince).toLocaleTimeString()}`) }}</b> What you see may be out of date, and commands cannot be sent. Trying again…
  </p>
  <RouterView v-if="route.meta.public" />
  <div v-else class="shell" :class="{ 'menu-open': menuOpen, 'help-open': helpAt?.docked }">
    <header class="topbar">
      <span class="brand"><img v-if="logo" :src="logo" alt="" class="logo" />{{ brand.name }}</span>
      <button class="small" aria-label="Find" @click="finding = true"><Icon name="search" /></button>
      <button class="small" aria-label="Help with this page" @click="openHelp(topicFor(route.path))"><Icon name="help" /></button>
      <button class="small" :aria-expanded="menuOpen" @click="menuOpen = !menuOpen">{{ menuOpen ? 'Close' : 'Menu' }}</button>
    </header>
    <aside class="nav" @click="closeOnLink">
      <div class="brand">
        <img v-if="logo" :src="logo" alt="" class="logo" />
        <span>{{ brand.name }}</span>
      </div>
      <button class="find" @click="finding = true"><Icon name="search" /> Find <kbd>{{ mac ? '⌘K' : 'Ctrl K' }}</kbd></button>
      <RouterLink to="/help" class="nav-help" :class="{ here: route.path.startsWith('/help/') }"><Icon name="help" /> Help and guides</RouterLink>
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
            <span v-if="countOf(p.to)" class="nav-count" :title="`${badge(countOf(p.to))} ${COUNTS[p.to]!.what}`">{{ badge(countOf(p.to)) }}</span>
          </RouterLink>
        </template>
      </nav>
      <div class="foot">
        <RouterLink to="/account">{{ email || 'Account' }}</RouterLink>
        <button class="link" @click="signOut">Sign out</button>
        <div class="version">Server {{ version }}</div>
        <div v-if="brand.supportEmail" class="version">Support: {{ brand.supportEmail }}</div>
      </div>
    </aside>
    <main class="main"><RouterView /></main>
    <HelpPanel v-if="helpAt" :key="String(helpAt.docked)" />
    <QuickFind v-if="finding" :admin="isAdmin" @close="finding = false" />
  </div>
  <DialogHost />
</template>
