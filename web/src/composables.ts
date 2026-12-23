import { computed, onMounted, ref, watch, type Ref } from 'vue'
import { say } from './dialogs'
import { current, hasRole, loadWorkspaces, pick, workspaces } from './workspace'

// useWorkspace loads a page for the workspace picked in the side menu, and
// again whenever another one is picked. first is the one to switch to, if
// the user can see it.
export function useWorkspace(load: (ws: string) => Promise<void>, first = '') {
  const error = ref('')
  const ready = ref(false) // the first load is over, so an empty list is really empty
  const canEdit = computed(() => hasRole(current.value, 'editor'))
  const isAdmin = computed(() => hasRole(current.value, 'admin'))

  async function reload() {
    error.value = ''
    try {
      if (current.value) await load(current.value)
    } catch (e) {
      error.value = (e as Error).message
    }
  }
  // attempt runs a change, says done when it worked, and loads the page again.
  async function attempt(fn: () => Promise<unknown>, done = '') {
    error.value = ''
    try {
      await fn()
      if (done) say(done)
      await reload()
      return true
    } catch (e) {
      error.value = (e as Error).message
      return false
    }
  }
  onMounted(async () => {
    try {
      await loadWorkspaces()
      if (first && workspaces.value.some((w) => w.id === first)) pick(first)
    } catch (e) {
      error.value = (e as Error).message
    }
    await reload()
    ready.value = true
  })
  watch(current, () => ready.value && reload())
  return { workspaces, current, error, ready, canEdit, isAdmin, reload, attempt }
}

export const when = (s?: string) => (s ? new Date(s).toLocaleString() : '')
export type { Ref }
