import { computed, inject, provide, ref, type InjectionKey, type Ref } from 'vue'
import { useReader } from './reader'

// The time, moving on every ten seconds, so that a reading that stops coming
// is seen to grow old without anything being loaded.
export const now = ref(Date.now())
setInterval(() => (now.value = Date.now()), 10_000)

// The age from which a dashboard shows readings as old. A tile's own wins.
const KEY: InjectionKey<Ref<string | undefined>> = Symbol('staleAfter')
export const ageMs = (text?: string) => {
  const m = /^(\d+)(s|m|h)$/.exec(text ?? '')
  return m ? Number(m[1]) * { s: 1, m: 60, h: 3600 }[m[2] as 's' | 'm' | 'h'] * 1000 : 0
}
export const provideStaleAfter = (after: Ref<string | undefined>) => provide(KEY, after)

// useStale tells whether a reading is too old to go by. Attributes are set
// once and stay true, so they never are.
export function useStale(own: () => string | undefined) {
  const usual = inject(KEY, ref(undefined))
  // Visitors get fresh values once a minute, so what they see is up to a
  // minute behind without anything being wrong.
  const least = useReader().visitor ? 90_000 : 0
  const after = computed(() => {
    const ms = ageMs(own() || usual.value)
    return ms && Math.max(ms, least)
  })
  const old = (reading: string, ts?: string) => !!after.value && !!ts && !reading.startsWith('attr:') && now.value - Date.parse(ts) > after.value
  return Object.assign(old, { after })
}
