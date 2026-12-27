import { ref } from 'vue'

// When the server was last heard from, if it does not answer now. What is on
// the screen is from before then.
export const lostSince = ref<number | null>(null)
// Goes up each time the server answers again, to load what was missed.
export const regained = ref(0)

let heard = Date.now()
let checking = false

export function reached() {
  heard = Date.now()
  if (lostSince.value === null) return
  lostSince.value = null
  regained.value++
}

// doubt is called when a request or the live stream broke off. One failure
// can be a server that restarts or a page that is being left, so ask again
// before saying anything, and then until it answers.
export async function doubt() {
  if (checking) return
  checking = true
  const since = heard
  for (let failed = 0; ; ) {
    if (await answers()) break
    if (++failed >= 2 && lostSince.value === null) lostSince.value = since
    await new Promise((r) => setTimeout(r, failed < 2 ? 1500 : 5000))
  }
  checking = false
  reached()
}

async function answers() {
  try {
    const res = await fetch('/healthz', { cache: 'no-store', signal: AbortSignal.timeout(8000) })
    return res.ok
  } catch {
    return false
  }
}
window.addEventListener('offline', () => void doubt())
