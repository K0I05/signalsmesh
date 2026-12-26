import { ref, watch } from 'vue'

// The look of the app in this browser. index.html applies the saved choice
// before the first paint; this keeps it up to date afterwards.
export type Theme = 'dark' | 'light' | 'device'
export const THEMES: { id: Theme; name: string }[] = [
  { id: 'dark', name: 'Dark' },
  { id: 'light', name: 'Light' },
  { id: 'device', name: 'Match device' },
]
const KEY = 'theme'
const clean = (v: string | null): Theme => (v === 'light' || v === 'device' ? v : 'dark')

function saved(): Theme {
  try {
    return clean(localStorage.getItem(KEY))
  } catch {
    return 'dark'
  }
}
export const theme = ref<Theme>(saved())

const light = matchMedia('(prefers-color-scheme: light)')
function apply() {
  const now = theme.value === 'device' ? (light.matches ? 'light' : 'dark') : theme.value
  document.documentElement.dataset.theme = now
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', now === 'light' ? '#102a43' : '#0a1118')
}
watch(
  theme,
  (t) => {
    try {
      localStorage.setItem(KEY, t)
    } catch {
      /* private browsing: the choice lasts until the page closes */
    }
    apply()
  },
  { flush: 'sync' },
)
light.addEventListener('change', apply)
// Another tab changed it.
window.addEventListener('storage', (e) => {
  if (e.key === KEY) theme.value = clean(e.newValue)
})
apply()
