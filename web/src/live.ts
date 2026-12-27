import { onUnmounted, watch, type Ref } from 'vue'
import { auth } from './api'
import { doubt, reached } from './connection'

export type ChangeKind = 'data' | 'alarm' | 'attributes' | 'command' | 'tag' | 'approval' | 'incident'
export interface Change {
  k: ChangeKind
  id: string
}

// useLive follows changes to the resources in ids over GET /api/v1/live
// (Server-Sent Events, read with fetch so the token goes in a header). It
// reconnects with backoff, restarts when ids change, and calls onResync
// after a reconnect or when the server says changes were missed.
export function useLive(ids: Ref<string[]>, onChange: (c: Change) => void, onResync: () => void = () => {}) {
  let ctrl: AbortController | null = null
  let retry = 0
  let timer = 0
  let key = ''

  async function connect(list: string[], first: boolean) {
    ctrl?.abort()
    if (!list.length || !auth.token) return
    const mine = new AbortController()
    ctrl = mine
    // The server says something every 25 seconds. If it goes silent the
    // connection is dead, though the browser may not know for minutes.
    let silent = 0
    const heard = () => {
      clearTimeout(silent)
      silent = window.setTimeout(() => dead.abort(), 60_000)
    }
    const dead = new AbortController()
    mine.signal.addEventListener('abort', () => dead.abort())
    try {
      const res = await fetch(`/api/v1/live?ids=${encodeURIComponent(list.join(','))}`, {
        headers: { Authorization: `Bearer ${auth.token}` },
        signal: dead.signal,
      })
      if (res.status === 501 || res.status === 400) return // live updates off, or nothing to follow
      if (!res.ok || !res.body) throw new Error(`live: ${res.status}`)
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
      let buf = ''
      heard()
      reached()
      let event = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        heard()
        buf += value
        let nl: number
        while ((nl = buf.indexOf('\n')) >= 0) {
          const line = buf.slice(0, nl)
          buf = buf.slice(nl + 1)
          if (line.startsWith('event: ')) event = line.slice(7)
          else if (line.startsWith('data: ')) {
            const data = JSON.parse(line.slice(6))
            if (event === 'ready') {
              retry = 0
              if (!first) onResync()
            } else if (event === 'resync') onResync()
            else if (event === 'change') onChange(data as Change)
          }
        }
      }
    } catch {
      if (mine.signal.aborted) return
    } finally {
      clearTimeout(silent)
    }
    doubt()
    if (ctrl !== mine) return
    // The stream ended or failed: try again, waiting longer each time.
    const wait = Math.min(30000, 1000 * 2 ** retry++)
    timer = window.setTimeout(() => connect(list, false), wait)
  }

  watch(
    ids,
    (list) => {
      const k = [...list].sort().join(',')
      if (k === key) return
      key = k
      clearTimeout(timer)
      retry = 0
      connect(list.slice(0, 500), true)
    },
    { immediate: true },
  )
  onUnmounted(() => {
    clearTimeout(timer)
    ctrl?.abort()
    ctrl = null
  })
}

// debounce collapses bursts of changes into one call.
export function debounce(fn: () => void, ms: number) {
  let t = 0
  return () => {
    clearTimeout(t)
    t = window.setTimeout(fn, ms)
  }
}
