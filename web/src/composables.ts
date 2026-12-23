import { computed, onMounted, ref, watch, type Ref } from 'vue'
import { api, type Workspace } from './api'

// useWorkspace loads the user's workspaces and keeps a current selection;
// load runs again whenever the selection changes. first is the one to start
// with, if the user can see it.
export function useWorkspace(load: (ws: string) => Promise<void>, first = '') {
  const workspaces = ref<Workspace[]>([])
  const current = ref('')
  const error = ref('')
  const role = computed(() => workspaces.value.find((w) => w.id === current.value)?.role ?? '')
  const canEdit = computed(() => ['owner', 'admin', 'editor'].includes(role.value))

  async function reload() {
    error.value = ''
    try {
      if (current.value) await load(current.value)
    } catch (e) {
      error.value = (e as Error).message
    }
  }
  async function attempt(fn: () => Promise<unknown>) {
    error.value = ''
    try {
      await fn()
      await reload()
      return true
    } catch (e) {
      error.value = (e as Error).message
      return false
    }
  }
  watch(current, reload)
  onMounted(async () => {
    try {
      workspaces.value = await api.listWorkspaces()
      current.value = (workspaces.value.find((w) => w.id === first) ?? workspaces.value[0])?.id ?? ''
    } catch (e) {
      error.value = (e as Error).message
    }
  })
  return { workspaces, current, error, canEdit, reload, attempt }
}

export const when = (s?: string) => (s ? new Date(s).toLocaleString() : '')
export type { Ref }
