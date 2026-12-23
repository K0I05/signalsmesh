import { computed, onUnmounted, ref, watch } from 'vue'
import { api, parseLabels, type LatestRow } from '../api'
import { fmtAxis } from '../widgets/format'

// Which devices a builder's fields pick, and what they send.
export interface Pick {
  pick: 'labels' | 'one'
  labels: string
  deviceId: string
}
export const hasDevices = (f: Pick) => (f.pick === 'one' ? !!f.deviceId : Object.values(parseLabels(f.labels)).some(Boolean))

export function useStreams(form: () => Pick) {
  const rows = ref<LatestRow[]>([])
  const looked = ref(false)
  let run = 0
  let timer = 0
  // One by one, because lists leave out assets.
  const one = async (id: string): Promise<LatestRow[]> => {
    const [device, streams] = await Promise.all([api.getResource(id), api.latest(id)])
    return [{ device, access: device.access ?? 'owner', streams }]
  }
  async function find() {
    const f = form()
    const mine = ++run
    const some = hasDevices(f)
    const found = some ? await (f.pick === 'one' ? one(f.deviceId) : api.latestMany({ labels: parseLabels(f.labels) })).catch(() => []) : []
    if (mine !== run) return
    rows.value = found
    looked.value = some
  }
  watch(() => [form().pick, form().labels, form().deviceId], () => {
    clearTimeout(timer)
    timer = window.setTimeout(find, 300)
  }, { immediate: true })
  onUnmounted(() => {
    clearTimeout(timer)
    run++
  })
  const streams = computed(() => {
    const out = new Map<string, unknown>()
    for (const r of rows.value) for (const [s, p] of Object.entries(r.streams)) if (!out.has(s)) out.set(s, p.value)
    return [...out].sort(([a], [b]) => a.localeCompare(b))
  })
  const found = computed(() => (!looked.value ? '' : form().pick === 'one' ? 'One device or asset' : `${rows.value.length === 500 ? '500 or more' : rows.value.length} match`))
  const sends = (stream: string) => {
    const n = rows.value.length
    if (!stream || !looked.value || !n) return ''
    const k = rows.value.filter((r) => r.streams[stream]).length
    return form().pick === 'one' ? (k ? 'Has readings' : 'No readings yet') : `${k} of ${n} send it`
  }
  return { rows, looked, streams, found, sends }
}
export const show = (v: unknown) => (typeof v === 'number' ? fmtAxis(v) : typeof v === 'object' ? '…' : String(v))
