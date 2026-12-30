<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, formatLabels, type Dashboard, type Device, type SystemRow } from '../api'
import { MENU } from '../menu'
import { starred } from '../attention'
import { current, nameOf, pick, workspaces } from '../workspace'
import Icon from './Icon.vue'

// Finds a page, dashboard, system, device or workspace by typing part of its name.
const props = defineProps<{ admin: boolean }>()
const emit = defineEmits<{ close: [] }>()
const router = useRouter()
const el = ref<HTMLDialogElement | null>(null)
const text = ref('')
const at = ref(0)
const devices = ref<Device[]>([])
const dashboards = ref<Dashboard[]>([])
const systems = ref<SystemRow[]>([])
const loading = ref(true)
const guides = ref<{ to: string; name: string; hint: string }[]>([])
onMounted(async () => {
  el.value!.showModal()
  import('virtual:help-index').then(({ groups, headings }) => {
    guides.value = groups.flatMap((g) => g.pages).flatMap((p) => [
      { to: `/help/${p.slug}`, name: p.title, hint: 'Help' },
      ...headings[p.slug]!.map((h) => ({ to: `/help/${p.slug}#${h.id}`, name: h.text, hint: `Help, ${p.title}` })),
    ])
  }).catch(() => {})
  await Promise.all([
    api.dashboards().then((d) => (dashboards.value = d)).catch(() => {}),
    current.value && api.systems(current.value).then((d) => (systems.value = d)).catch(() => {}),
    api.listDevices().then((d) => (devices.value = d)).catch(() => {}),
  ])
  loading.value = false
})

interface Hit {
  key: string
  icon: string
  name: string
  hint: string
  words: string
  first: boolean
  go: () => void
}
const all = computed<Hit[]>(() => [
  ...MENU.flatMap((g) => g.pages)
    .filter((p) => !p.admin || props.admin)
    .map((p) => ({ key: p.to, icon: p.icon, name: p.name, hint: 'Page', words: p.also ?? '', first: true, go: () => router.push(p.to) })),
  ...dashboards.value.map((d) => ({
    key: d.id, icon: 'dashboards', name: d.name, hint: `Dashboard, ${nameOf(d.ownerWorkspace) || 'shared with you'}`, words: formatLabels(d.labels),
    first: starred.value.includes(d.id), go: () => router.push(`/dashboards/${d.id}`),
  })),
  ...systems.value.map((d) => ({
    key: d.id, icon: 'systems', name: d.name, hint: `${d.type || 'System'}, ${nameOf(d.ownerWorkspace) || 'shared with you'}`, words: formatLabels(d.labels),
    first: false, go: () => router.push(`/systems/${d.id}`),
  })),
  ...workspaces.value.map((w) => ({
    key: w.id, icon: 'workspaces', name: w.name, hint: 'Switch to this workspace', words: w.slug, first: false, go: () => pick(w.id),
  })),
  ...devices.value.map((d) => ({
    key: d.id, icon: 'devices', name: d.name, hint: `Device, ${nameOf(d.ownerWorkspace) || 'shared with you'}`, words: formatLabels(d.labels),
    first: false, go: () => router.push({ path: '/devices', query: { device: d.id } }),
  })),
  ...guides.value.map((g) => ({ key: g.to, icon: 'help', name: g.name, hint: g.hint, words: '', first: false, go: () => router.push(g.to) })),
])
// Names that start with the text come first, then names that hold it, then other words.
// Headings of the help come after everything of the workspace itself, and the last line searches all its text.
const hits = computed(() => {
  const q = text.value.trim().toLowerCase()
  if (!q) return all.value.filter((h) => h.first)
  const score = (h: Hit) => {
    const n = h.name.toLowerCase()
    return n.startsWith(q) ? 0 : n.includes(q) ? 1 : h.words.toLowerCase().includes(q) ? 2 : 3
  }
  return all.value
    .map((h) => ({ h, s: score(h) }))
    .filter((x) => x.s < 3)
    .sort((a, b) => a.s + (a.h.icon === 'help' ? 3 : 0) - b.s - (b.h.icon === 'help' ? 3 : 0))
    .slice(0, 40)
    .map((x) => x.h)
    .concat({ key: 'search-help', icon: 'help', name: `Search the help for “${text.value.trim()}”`, hint: 'Help', words: '', first: false, go: () => router.push({ path: '/help', query: { q: text.value.trim() } }) })
})
watch(text, () => (at.value = 0))
function move(by: number) {
  at.value = Math.max(0, Math.min(hits.value.length - 1, at.value + by))
  nextTick(() => el.value?.querySelector('[aria-selected=true]')?.scrollIntoView({ block: 'nearest' }))
}
function go(h?: Hit) {
  if (!h) return
  h.go()
  emit('close')
}
</script>

<template>
  <dialog ref="el" class="finder" aria-label="Find anything" @close="emit('close')" @click.self="emit('close')">
    <div class="finder-in">
      <label class="finder-box">
        <Icon name="search" />
        <input
          v-model="text" autofocus placeholder="Find a page, dashboard, system, device, workspace or guide" aria-label="Find a page, dashboard, system, device, workspace or guide" role="combobox" aria-expanded="true"
          aria-controls="finder-list" :aria-activedescendant="hits[at] && 'hit-' + at"
          @keydown.down.prevent="move(1)" @keydown.up.prevent="move(-1)" @keydown.enter.prevent="go(hits[at])"
        />
      </label>
      <ul id="finder-list" role="listbox">
        <li v-for="(h, i) in hits" :id="'hit-' + i" :key="h.key" role="option" :aria-selected="i === at" @pointermove="at = i" @click="go(h)">
          <Icon :name="h.icon" /><span>{{ h.name }}</span><small>{{ h.hint }}</small>
        </li>
        <li v-if="!hits.length" class="empty">{{ loading ? 'Looking…' : 'Nothing found.' }}</li>
      </ul>
    </div>
  </dialog>
</template>
