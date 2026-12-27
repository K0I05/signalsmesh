import { computed, ref } from 'vue'
import { api, type AutomationSpec, type CalcSpec, type Device, type Processor, type Trial } from './api'
import { useWorkspace } from './composables'
import { confirm } from './dialogs'
import { shortDuration } from './flows/spec'

// Optional settings left empty in a form are left out, not sent as "".
const OPTIONAL = ['when', 'every', 'cooldown', 'maxPerHour', 'model', 'maxAge', 'ttl', 'description', 'raiseAfter', 'clearAfter', 'clear', 'min', 'max', 'near', 'height', 'atLeast', 'within']
const DURATIONS = ['every', 'cooldown', 'maxAge', 'ttl', 'window', 'raiseAfter', 'clearAfter']
export const clean = <S>(spec: unknown) =>
  JSON.parse(JSON.stringify(spec, (k, v) => (v === '' && OPTIONAL.includes(k) ? undefined : v))) as S

export const blankCalculation = (): CalcSpec => ({ kind: 'expression', source: { kind: 'device' }, outputs: [{ stream: '', expr: '' }] })
export const blankAutomation = (): AutomationSpec => ({ source: { kind: 'device' }, on: 'data', when: '', steps: [] })

interface Endpoints<S> {
  list: (ws: string) => Promise<Processor<S>[]>
  create: (ws: string, p: { name: string; spec: S }) => Promise<Processor<S>>
  update: (p: Pick<Processor<S>, 'id' | 'name' | 'spec' | 'enabled'>) => Promise<Processor<S>>
  remove: (id: string) => Promise<void>
  test: (ws: string, spec: S, resourceId: string) => Promise<Trial>
}

// useProcessors is the shared part of the calculations and automations
// pages: the list, and a form that creates or edits one, as fields or JSON.
export function useProcessors<S>(noun: string, calls: Endpoints<S>, blank: () => S) {
  const list = ref<Processor<S>[]>([])
  const devices = ref<Device[]>([])
  const waiting = ref(0)
  const ws = useWorkspace(async (id) => {
    const [items, devs, q] = await Promise.all([calls.list(id), api.listDevices().catch(() => []), api.processing(id)])
    list.value = items as typeof list.value
    devices.value = devs.filter((d) => d.access === 'owner')
    waiting.value = q.waiting + q.backfillWaiting
  })

  const name = ref('')
  const spec = ref(blank())
  const editing = ref<Processor<S> | null>(null)
  const asJson = ref(false)
  const json = ref('')
  const open = ref(false)

  function reset() {
    name.value = ''
    spec.value = blank() as typeof spec.value
    editing.value = null
    asJson.value = false
    open.value = false
  }
  function edit(p: Processor<S>) {
    name.value = p.name
    spec.value = JSON.parse(JSON.stringify(p.spec), (k, v) => (typeof v === 'string' && DURATIONS.includes(k) ? shortDuration(v) : v))
    editing.value = p as typeof editing.value
    asJson.value = false
    open.value = true
    window.scrollTo({ top: 0 })
  }
  function current(): S {
    return asJson.value ? JSON.parse(json.value) : clean<S>(spec.value)
  }
  function toggleJson() {
    ws.error.value = ''
    if (!asJson.value) json.value = JSON.stringify(spec.value, null, 2)
    else {
      try {
        spec.value = { ...blank(), ...JSON.parse(json.value) }
      } catch (e) {
        ws.error.value = `Not valid JSON: ${(e as Error).message}`
        return
      }
    }
    asJson.value = !asJson.value
  }
  async function save() {
    const e = editing.value
    const ok = await ws.attempt(async () => {
      const body = { name: name.value, spec: current() }
      return e ? calls.update({ ...body, id: e.id, enabled: e.enabled }) : calls.create(ws.current.value, body)
    }, e ? 'Changes saved' : `Created ${name.value}`)
    if (ok) reset()
  }
  const toggle = (p: Processor<S>) => ws.attempt(() => calls.update({ ...p, enabled: !p.enabled }))
  async function remove(p: Processor<S>) {
    if (!(await confirm(`Delete the ${noun} ${p.name}?`, { text: 'Values already written stay.' }))) return
    if (await ws.attempt(() => calls.remove(p.id))) if (editing.value?.id === p.id) reset()
  }
  const test = async (resourceId: string) => calls.test(ws.current.value, current(), resourceId)
  const deviceName = computed(() => new Map(devices.value.map((d) => [d.id, d.name])))

  return { ...ws, list, devices, waiting, name, spec, editing, asJson, json, open, reset, edit, toggleJson, save, toggle, remove, test, deviceName }
}
