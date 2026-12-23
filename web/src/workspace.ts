import { computed, ref } from 'vue'
import { api, type Workspace } from './api'

// The workspace picked in the side menu, shared by every page and kept
// between visits.
const KEY = 'signalsmesh.workspace'
export const workspaces = ref<Workspace[]>([])
export const current = ref('')
export const loaded = ref(false)

export const currentWorkspace = computed(() => workspaces.value.find((w) => w.id === current.value))
export const nameOf = (id?: string) => workspaces.value.find((w) => w.id === id)?.name ?? ''
const RANK = ['viewer', 'editor', 'admin', 'owner']
export const hasRole = (id: string | undefined, least: string) =>
  RANK.indexOf(workspaces.value.find((w) => w.id === id)?.role ?? '') >= RANK.indexOf(least)

// The tree, parents before their children. A workspace whose parent the user
// cannot see is shown at the top.
export const tree = computed(() => {
  const out: { ws: Workspace; depth: number }[] = []
  const seen = new Set(workspaces.value.map((w) => w.id))
  const add = (parent: string | undefined, depth: number) => {
    for (const w of workspaces.value) {
      if ((w.parentId && seen.has(w.parentId) ? w.parentId : undefined) !== parent) continue
      out.push({ ws: w, depth })
      add(w.id, depth + 1)
    }
  }
  add(undefined, 0)
  return out
})

// scope is the picked workspace and everything inside it.
export const scope = computed(() => {
  const ids = new Set([current.value])
  for (const { ws } of tree.value) if (ws.parentId && ids.has(ws.parentId)) ids.add(ws.id)
  return ids
})
export const hasChildren = computed(() => scope.value.size > 1)

export function pick(id: string) {
  current.value = id
  localStorage.setItem(KEY, id)
}

let loading: Promise<void> | null = null
export function loadWorkspaces(again = false): Promise<void> {
  if (loaded.value && !again) return Promise.resolve()
  return (loading ??= api
    .listWorkspaces()
    .then((list) => {
      workspaces.value = list
      loaded.value = true
      if (list.some((w) => w.id === current.value)) return
      const last = localStorage.getItem(KEY)
      current.value = (list.find((w) => w.id === last) ?? tree.value[0]?.ws)?.id ?? ''
    })
    .finally(() => (loading = null)))
}
export function forgetWorkspaces() {
  workspaces.value = []
  current.value = ''
  loaded.value = false
}
