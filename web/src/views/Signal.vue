<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Attribute, type Device, type SignalGreen, type SignalPhase, type SignalReport } from '../api'
import { say } from '../dialogs'
import { LIGHT, UNKNOWN, WHY, atLimit, findings, greenTime, mean, onGreen, pct, type Why } from '../performance'
import { browserZone, fmtTime, parseLocal, toLocal } from '../widgets/timerange'
import { hasRole, loadWorkspaces, nameOf } from '../workspace'
import PageHead from '../components/PageHead.vue'
import SignalDetectors from '../components/SignalDetectors.vue'
import SignalLogUpload from '../components/SignalLogUpload.vue'
import TimePlot from '../components/TimePlot.vue'

const route = useRoute()
const router = useRouter()
const id = computed(() => String(route.params.id))
const tz = browserZone()
const HOUR = 3600e3
const LENGTHS = [1, 3, 6, 12, 24]

// ---- The period: the last hours, or some hours from a time on ----
const hours = computed(() => (LENGTHS.includes(Number(route.query.hours)) ? Number(route.query.hours) : 3))
const at = computed(() => Date.parse(String(route.query.at ?? '')) || 0)
const show = (q: Record<string, string | undefined>) => router.replace({ query: { ...route.query, ...q } })
const now = ref(Date.now())
const from = computed(() => at.value || now.value - hours.value * HOUR)
const to = computed(() => from.value + hours.value * HOUR)
const start = computed({
  get: () => toLocal(from.value, tz),
  set: (v: string) => {
    const t = parseLocal(v, tz)
    if (t) show({ at: new Date(t).toISOString() })
  },
})
const shift = (n: number) => {
  const t = from.value + n * hours.value * HOUR
  show({ at: t + hours.value * HOUR >= Date.now() ? undefined : new Date(t).toISOString() })
}

// ---- What is known ----
interface Info {
  phases?: { phase: number }[]
  patterns?: { pattern: number; splits?: number[]; coordinated?: number[] }[]
  detectors?: { detector: number; phase: number; calls: boolean }[]
}
const device = ref<Device>()
const info = ref<Info>()
const lastAt = ref('')
const report = ref<SignalReport>()
const error = ref('')
const loading = ref(false)
const picked = computed(() => Number(route.query.phase) || 0)
let asked = 0
async function load() {
  const mine = ++asked
  loading.value = true
  now.value = Date.now()
  try {
    let r = await api.signalReport(id.value, from.value, to.value, picked.value)
    // Without a pick, start with the busiest phase that counts vehicles.
    if (!picked.value && r.phases.length) {
      const best = [...r.phases].sort((a, b) => b.vehicles - a.vehicles || b.greenSeconds - a.greenSeconds)[0]!
      r = await api.signalReport(id.value, from.value, to.value, best.phase)
    }
    if (mine !== asked) return
    report.value = r
    error.value = ''
  } catch (e) {
    if (mine !== asked) return
    error.value = (e as Error).message
    report.value = undefined
  }
  loading.value = false
}
async function about() {
  const mine = id.value
  device.value = info.value = undefined
  lastAt.value = ''
  loadWorkspaces().catch(() => {})
  const [d, list, logs] = await Promise.all([
    api.getResource(mine).catch(() => undefined),
    api.attributes(mine).catch((): Attribute[] => []),
    api.signals().catch(() => []),
  ])
  if (mine !== id.value) return
  device.value = d
  info.value = list.find((a) => a.scope === 'client' && a.key === 'signal')?.value as Info | undefined
  lastAt.value = logs.find((s) => s.device.id === mine)?.lastAt ?? ''
}
onMounted(about)
watch(id, about)
watch([id, hours, at, picked], load, { immediate: true })
const timer = setInterval(() => !document.hidden && !at.value && !loading.value && load(), 30000)
onUnmounted(() => clearInterval(timer))

const base = computed(() => Date.parse(report.value?.from ?? ''))
const range = computed(() => ({ from: base.value, to: Date.parse(report.value?.to ?? '') }))
const phase = computed(() => report.value?.phase ?? 0)
const sum = computed(() => report.value?.phases.find((p) => p.phase === phase.value))
const notes = computed(() => findings(report.value?.phases ?? []))
const canEdit = computed(() => hasRole(device.value?.ownerWorkspace, 'editor'))
const missing = computed(() => {
  const r = report.value
  if (!r || !r.phases.length) return ''
  const gap = (range.value.to - range.value.from) / 1000 - r.recorded
  return gap > 120 ? `The log covers ${Math.round((100 * r.recorded) / (r.recorded + gap))}% of this period. Totals are only of that part.` : ''
})
const clock = (t: number, s = true) => fmtTime(t, tz, { hour: '2-digit', minute: '2-digit', ...(s ? { second: '2-digit' } : {}) })
const reason = (g: SignalGreen) => (g.why ? WHY[g.why] : UNKNOWN)
const walkText = (p: SignalPhase) => (p.walks ? `${mean(p.walkWait, p.walks)}, longest ${Math.round(p.walkWorst)} s` : '–')

// ---- Why greens ended ----
const rows = computed(() => (report.value?.phases ?? []).map((p) => p.phase))
const KINDS = [...(Object.keys(WHY) as Why[]), undefined]
const kinds = computed(() => KINDS.filter((k) => report.value?.greens.some((g) => g.why === k)).map((k) => ({ key: k, ...(k ? WHY[k] : UNKNOWN) })))
type Scale = { x: (t: number) => number; y: (v: number) => number; h: number }
// Reasons differ in shape as well as in colour.
function shape(kind: Why | undefined, x: number, y: number, r = 3.5) {
  if (kind === 'max_out') return `M${x} ${y - r - 1}l${r + 1} ${2 * r}h${-2 * r - 2}z`
  if (kind === 'force_off') return `M${x - r} ${y - r}h${2 * r}v${2 * r}h${-2 * r}z`
  if (kind === undefined) return `M${x} ${y - r - 1}l${r + 1} ${r + 1}l${-r - 1} ${r + 1}l${-r - 1} ${-r - 1}z`
  return `M${x - r} ${y}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0z`
}
const endings = (kind: Why | undefined, s: Scale) =>
  (report.value?.greens ?? [])
    .filter((g) => g.why === kind)
    .map((g) => shape(kind, s.x(base.value + g.start + g.seconds * 1000), (s.h * (rows.value.indexOf(g.phase) + 0.5)) / rows.value.length))
    .join('')
const endHover = ref<SignalGreen | null>(null)
const ended = (g: SignalGreen) => base.value + g.start + g.seconds * 1000
function overEnd(t: number, v: number, near: number) {
  const p = rows.value[Math.min(rows.value.length - 1, Math.max(0, Math.floor((1 - v) * rows.value.length)))]
  endHover.value = closest(report.value!.greens.filter((g) => g.phase === p), t, near, ended)
}
function closest<T>(list: T[], t: number, near: number, of: (x: T) => number): T | null {
  let best: T | null = null
  for (const x of list) if (Math.abs(of(x) - t) <= near && (!best || Math.abs(of(x) - t) < Math.abs(of(best) - t))) best = x
  return best
}

// ---- Greens of the picked phase, against the split in the plan ----
const greens = computed(() => report.value?.greens.filter((g) => g.phase === phase.value) ?? [])
const planned = (g: SignalGreen) => {
  const i = info.value?.phases?.findIndex((p) => p.phase === g.phase) ?? -1
  return i < 0 || !g.pattern ? undefined : info.value?.patterns?.find((p) => p.pattern === g.pattern)?.splits?.[i]
}
const longest = computed(() => Math.max(10, ...greens.value.map((g) => Math.max(g.split, planned(g) ?? 0))) * 1.08)
const hasPlan = computed(() => greens.value.some((g) => planned(g)))
function planLine(s: Scale) {
  let d = ''
  let last: number | undefined
  greens.value.forEach((g, i) => {
    const v = planned(g)
    const x = s.x(base.value + g.start)
    if (v !== undefined) d += last === undefined ? `M${x} ${s.y(v)}` : `H${x}V${s.y(v)}`
    if (v !== undefined && i === greens.value.length - 1) d += `H${s.x(Math.min(range.value.to, base.value + g.start + g.split * 1000))}`
    last = v
  })
  return d
}
const lengths = (kind: Why | undefined, s: Scale) =>
  greens.value.filter((g) => g.why === kind).map((g) => shape(kind, s.x(base.value + g.start), s.y(g.split))).join('')
const failures = computed(() => greens.value.filter((g) => g.failed))
const greenHover = ref<SignalGreen | null>(null)
const began = (g: SignalGreen) => base.value + g.start

// ---- Arrivals within each cycle ----
const cycles = computed(() => report.value?.cycles ?? [])
const tallest = computed(() => {
  // One very long cycle, as when a signal rests in green at night, must not flatten the rest.
  const all = cycles.value.map((c) => (c.end - c.red) / 1000).sort((a, b) => a - b)
  return Math.max(20, Math.min((all[Math.floor(all.length * 0.95)] ?? 0) * 1.25, all.at(-1) ?? 0))
})
const LIGHTS = ['red', 'green', 'yellow'] as const
function bands(light: (typeof LIGHTS)[number], s: Scale) {
  return cycles.value
    .map((c) => {
      const [a, b] = { red: [c.red, c.green], green: [c.green, c.yellow], yellow: [c.yellow, c.end] }[light] as [number, number]
      const top = (v: number) => s.y(Math.min(tallest.value, (v - c.red) / 1000))
      const x = s.x(Math.max(range.value.from, base.value + c.red)) // the first and last may stick out
      return `M${x} ${top(a)}H${s.x(Math.min(range.value.to, base.value + c.end))}V${top(b)}H${x}z`
    })
    .join('')
}
const dots = computed(() => {
  const out: { c: (typeof cycles.value)[number]; t: number }[] = []
  let i = 0
  for (const t of report.value?.arrivals ?? []) {
    while (i < cycles.value.length && cycles.value[i]!.end <= t) i++
    const c = cycles.value[i]
    if (c && t >= Math.max(0, c.red) && t < range.value.to - base.value) out.push({ c, t })
  }
  return out
})
const dotSize = computed(() => (dots.value.length > 1500 ? 1.2 : dots.value.length > 500 ? 1.7 : 2.4))
const dotPath = (s: Scale) =>
  dots.value
    .filter((d) => (d.t - d.c.red) / 1000 <= tallest.value)
    .map((d) => {
      const r = dotSize.value
      return `M${s.x(base.value + d.t) - r} ${s.y((d.t - d.c.red) / 1000)}a${r} ${r} 0 1 0 ${2 * r} 0a${r} ${r} 0 1 0 ${-2 * r} 0z`
    })
    .join('')
const cycleHover = ref<(typeof cycles.value)[number] | null>(null)
const overCycle = (t: number) => (cycleHover.value = cycles.value.find((c) => base.value + c.red <= t && t < base.value + c.end) ?? null)
const inCycle = computed(() => {
  const n = { red: 0, green: 0, yellow: 0 }
  const c = cycleHover.value
  if (c) for (const d of dots.value) if (d.c === c) n[d.t < c.green ? 'red' : d.t < c.yellow ? 'green' : 'yellow']++
  return n
})

// ---- Arrivals by the quarter of an hour ----
const BIN = 900e3
const bins = computed(() => report.value?.bins ?? [])
const most = computed(() => Math.max(5, ...bins.value.map((b) => b.red + b.green + b.yellow)) * 1.08)
const STACK = ['green', 'yellow', 'red'] as const
function bar(b: (typeof bins.value)[number], i: number, s: Scale) {
  const below = STACK.slice(0, i).reduce((n, k) => n + b[k], 0)
  const x1 = Math.max(0, s.x(base.value + b.start)) + 1
  const x2 = s.x(Math.min(range.value.to, base.value + b.start + BIN)) - 1
  const y2 = s.y(below)
  const y1 = s.y(below + b[STACK[i]!])
  return { x: x1, y: y1, width: Math.max(1, x2 - x1), height: Math.max(0, y2 - y1 - (below ? 1.5 : 0)) }
}
const binHover = ref<(typeof bins.value)[number] | null>(null)
const overBin = (t: number) => (binHover.value = bins.value.find((b) => base.value + b.start <= t && t < base.value + b.start + BIN) ?? null)

// ---- Setting up ----
const placing = ref(false)
const adding = ref(false)
function added(_: string, first: string) {
  adding.value = false
  say('Log added')
  about()
  show({ at: first })
  load()
}
function download() {
  const head = ['phase', 'green_began', 'green_seconds', 'split_seconds', 'planned_split', 'ended_by', 'pattern', 'walk', 'left_vehicles_waiting']
  const lines = report.value!.greens.map((g) => [g.phase, new Date(base.value + g.start).toISOString(), g.seconds, g.split, planned(g) ?? '', g.why ?? '', g.pattern ?? '', g.walk ? 1 : 0, g.failed ? 1 : 0])
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([[head, ...lines].map((l) => l.join(',')).join('\n')], { type: 'text/csv' }))
  a.download = `${device.value?.name ?? 'signal'}-greens.csv`
  a.click()
  URL.revokeObjectURL(a.href)
}
</script>

<template>
  <PageHead :title="device?.name ?? 'Signal'">
    <RouterLink to="/signals">All signals</RouterLink><template v-if="nameOf(device?.ownerWorkspace)"> · {{ nameOf(device?.ownerWorkspace) }}</template>
    <template #actions>
      <button v-if="report?.phases.length" type="button" class="secondary" @click="download">Download greens</button>
      <button v-if="canEdit" type="button" class="secondary" @click="adding = true">Add a log file</button>
      <button v-if="canEdit" type="button" class="secondary" @click="placing = true">Detectors</button>
    </template>
  </PageHead>

  <div class="cameras-bar signal-period">
    <button type="button" class="secondary small" @click="shift(-1)">‹ Earlier</button>
    <label class="inline">From <input v-model.lazy="start" type="datetime-local" /></label>
    <label class="inline">for
      <select :value="hours" @change="show({ hours: ($event.target as HTMLSelectElement).value })"><option v-for="n in LENGTHS" :key="n" :value="n">{{ n }} h</option></select>
    </label>
    <button type="button" class="secondary small" :disabled="!at" @click="shift(1)">Later ›</button>
    <button v-if="at" type="button" class="link" @click="show({ at: undefined })">Up to now</button>
    <span v-else class="hint">Up to now</span>
  </div>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="report?.problem" class="error" role="alert">The detectors can't be read, so arrivals and waiting vehicles are left out. {{ report.problem }}</p>
  <p v-if="!report && loading" class="empty">Loading…</p>

  <section v-else-if="report && !report.phases.length" class="card start">
    <h2>Nothing recorded in this period</h2>
    <p v-if="lastAt">
      The newest event is from {{ new Date(lastAt).toLocaleString() }}.
      <button type="button" class="link" @click="show({ at: new Date(Date.parse(lastAt) - hours * HOUR).toISOString() })">Go there</button>
    </p>
    <p v-else>This device has no log yet. <RouterLink to="/signals">See how to record one</RouterLink>.</p>
  </section>

  <template v-else-if="report">
    <p v-if="missing" class="hint">{{ missing }}</p>
    <ul v-if="notes.length" class="card signal-notes">
      <li v-for="n in notes" :key="n.text">{{ n.text }}</li>
    </ul>

    <table class="card signal-sums">
      <thead>
        <tr>
          <th>Phase</th><th>Greens</th><th>Average green</th>
          <th title="Greens that ran as long as they were allowed to">Used up</th>
          <th title="Greens after which vehicles were still waiting at the stop line">Left waiting</th>
          <th title="Vehicles counted before the stop line">Vehicles</th>
          <th title="Vehicles that come on green, and how much of the time it is green">On green</th>
          <th title="Average wait for the green of all vehicles counted. Queues are not included.">Wait for green</th>
          <th title="From the button to the walk signal">Wait to walk</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="p in report.phases" :key="p.phase" :class="{ on: p.phase === phase }" @click="show({ phase: String(p.phase) })">
          <td><button type="button" class="link" :aria-pressed="p.phase === phase">Phase {{ p.phase }}</button></td>
          <td>{{ p.greens }}</td>
          <td>{{ mean(p.greenSeconds, p.greens) }}</td>
          <td>{{ pct(atLimit(p)) }}</td>
          <td>{{ p.checked ? `${p.failed} of ${p.checked}` : '–' }}</td>
          <td>{{ p.counted ? p.vehicles : '–' }}</td>
          <td>{{ pct(onGreen(p)) }}<small v-if="p.counted && p.cycles" class="sub">green {{ pct(greenTime(p)) }} of the time</small></td>
          <td>{{ p.counted ? mean(p.delaySeconds, p.vehicles) : '–' }}</td>
          <td>{{ walkText(p) }}</td>
        </tr>
      </tbody>
    </table>
    <p class="hint">Pick a phase to see its charts below.<template v-if="report.preempts"> {{ report.preempts }} preempt{{ report.preempts > 1 ? 's' : '' }}, as from a train or a fire truck, broke into this period.</template></p>

    <section class="card signal-chart">
      <h2>Why greens ended</h2>
      <p class="hint">A phase that mostly gaps out has time to spare. One that mostly maxes out or is forced off could use more, except that a coordinated phase is always forced off.</p>
      <TimePlot
        v-bind="range" :max="1" :rows="rows.map((p) => `Phase ${p}`)" :height="40 + rows.length * 30" :at="endHover ? ended(endHover) : null"
        label="When each phase's greens ended, and why" @point="overEnd" @leave="endHover = null"
      >
        <template #default="s"><path v-for="k in kinds" :key="k.name" :d="endings(k.key, s)" :fill="k.color" /></template>
        <template #tip><template v-if="endHover">
          <div class="tip-time">{{ clock(ended(endHover)) }}, phase {{ endHover.phase }}</div>
          <div>{{ reason(endHover).name }}: {{ reason(endHover).about }}</div>
          <div>{{ endHover.seconds }} s of green</div>
        </template></template>
      </TimePlot>
      <p class="signal-key"><span v-for="k in kinds" :key="k.name"><svg width="12" height="12"><path :d="shape(k.key, 6, 6)" :fill="k.color" /></svg> {{ k.name }}</span></p>
    </section>

    <section class="card signal-chart">
      <h2>Phase {{ phase }}: how long it had</h2>
      <p class="hint">Each mark is one green with its yellow and red clearance. {{ hasPlan ? 'The line is what the timing plan gives it. A coordinated phase also gets what the others leave over.' : '' }}</p>
      <TimePlot
        v-bind="range" :max="longest" unit="seconds" :at="greenHover ? began(greenHover) : null" :label="`Length of each green of phase ${phase}`"
        @point="(t, _, near) => (greenHover = closest(greens, t, near, began))" @leave="greenHover = null"
      >
        <template #default="s">
          <path v-if="hasPlan" :d="planLine(s)" class="signal-plan" />
          <path v-for="k in kinds" :key="k.name" :d="lengths(k.key, s)" :fill="k.color" />
          <circle v-for="g in failures" :key="g.start" :cx="s.x(began(g))" :cy="s.y(g.split)" r="7" class="signal-failed" />
        </template>
        <template #tip><template v-if="greenHover">
          <div class="tip-time">{{ clock(began(greenHover)) }}{{ greenHover.pattern ? `, pattern ${greenHover.pattern}` : '' }}</div>
          <div>{{ greenHover.split }} s, of which {{ greenHover.seconds }} s green</div>
          <div v-if="planned(greenHover)">The plan gives {{ planned(greenHover) }} s</div>
          <div>{{ reason(greenHover).name }}</div>
          <div v-if="greenHover.walk">With a walk signal</div>
          <div v-if="greenHover.failed"><strong>Left vehicles waiting</strong></div>
        </template></template>
      </TimePlot>
      <p class="signal-key">
        <span v-for="k in kinds" :key="k.name"><svg width="12" height="12"><path :d="shape(k.key, 6, 6)" :fill="k.color" /></svg> {{ k.name }}</span>
        <span v-if="failures.length"><svg width="16" height="16"><circle cx="8" cy="8" r="6.5" class="signal-failed" /></svg> Left vehicles waiting</span>
        <span v-if="hasPlan"><svg width="18" height="12"><path d="M0 6h18" class="signal-plan" /></svg> Timing plan</span>
      </p>
    </section>

    <template v-if="sum?.counted">
      <section class="card signal-chart">
        <h2>Phase {{ phase }}: when vehicles come</h2>
        <p class="hint">
          Each column is one cycle, from the start of red upward, and each dot is a vehicle reaching the stop line. Good coordination puts the dots in the green.
          Here {{ pct(onGreen(sum)) }} are, and it is green {{ pct(greenTime(sum)) }} of the time.
        </p>
        <TimePlot v-bind="range" :max="tallest" :height="320" unit="seconds into the cycle" :at="cycleHover ? base + cycleHover.red : null" :label="`Arrivals within each cycle of phase ${phase}`" @point="overCycle" @leave="cycleHover = null">
          <template #default="s">
            <path v-for="l in LIGHTS" :key="l" :d="bands(l, s)" :fill="LIGHT[l]" class="signal-band" />
            <path :d="dotPath(s)" class="signal-dots" />
          </template>
          <template #tip><template v-if="cycleHover">
            <div class="tip-time">{{ clock(base + cycleHover.red) }}, {{ Math.round((cycleHover.end - cycleHover.red) / 1000) }} s cycle</div>
            <div>{{ inCycle.green }} came on green ({{ Math.round((cycleHover.yellow - cycleHover.green) / 1000) }} s)</div>
            <div>{{ inCycle.yellow }} on yellow</div>
            <div>{{ inCycle.red }} on red ({{ Math.round((cycleHover.green - cycleHover.red) / 1000) }} s)</div>
          </template></template>
        </TimePlot>
        <p class="signal-key">
          <span v-for="l in LIGHTS" :key="l"><i class="signal-band" :style="{ background: LIGHT[l] }" /> {{ l[0]!.toUpperCase() + l.slice(1) }}</span>
          <span><svg width="12" height="12"><circle cx="6" cy="6" r="2.4" class="signal-dots" /></svg> Vehicle</span>
        </p>
      </section>

      <section class="card signal-chart">
        <h2>Phase {{ phase }}: arrivals each quarter of an hour</h2>
        <TimePlot v-bind="range" :max="most" unit="vehicles" :height="200" :at="binHover ? Math.max(range.from, base + binHover.start) : null" :label="`Vehicles on phase ${phase} each quarter of an hour, by the light they came on`" @point="overBin" @leave="binHover = null">
          <template #default="s">
            <template v-for="b in bins" :key="b.start"><rect v-for="(l, i) in STACK" :key="l" v-bind="bar(b, i, s)" :fill="LIGHT[l]" /></template>
          </template>
          <template #tip><template v-if="binHover">
            <div class="tip-time">{{ clock(base + binHover.start, false) }} to {{ clock(base + binHover.start + BIN, false) }}</div>
            <div v-for="l in STACK" :key="l">{{ binHover[l] }} on {{ l }}</div>
          </template></template>
        </TimePlot>
        <p class="signal-key"><span v-for="l in STACK" :key="l"><i :style="{ background: LIGHT[l] }" /> On {{ l }}</span></p>
        <details>
          <summary>As a table</summary>
          <table>
            <thead><tr><th>From</th><th>On green</th><th>On yellow</th><th>On red</th></tr></thead>
            <tbody><tr v-for="b in bins" :key="b.start"><td>{{ clock(base + b.start, false) }}</td><td>{{ b.green }}</td><td>{{ b.yellow }}</td><td>{{ b.red }}</td></tr></tbody>
          </table>
        </details>
      </section>
    </template>
    <section v-else class="card signal-chart">
      <h2>When do vehicles come?</h2>
      <p>
        To see arrivals, the charts need to know which detector counts vehicles before the stop line of phase {{ phase }}.
        <button v-if="canEdit" type="button" class="link" @click="placing = true">Say where the detectors are</button>
      </p>
    </section>

    <details class="card signal-how">
      <summary>How this is worked out, and what it can't show</summary>
      <ul>
        <li>A green <strong>left vehicles waiting</strong> when the stop line detector was busy for at least 80% of the green and of the first 5 seconds of the red after it.</li>
        <li><strong>Vehicles</strong> are counted when a detector comes on. Two that pass it closely together may count as one, and a turning vehicle may be counted on the wrong phase.</li>
        <li><strong>Wait for green</strong> is the time from reaching a red light to the green. It leaves out the time to move off and wait in a queue, so the real delay is longer.</li>
        <li>A log that smedge records by asking the controller is good to its asking interval, 0.2 s unless set otherwise. A log file from the controller is exact to 0.1 s.</li>
        <li>Controllers with version 1 of NTCIP 1202 don't say why a green ended.</li>
        <li>Each hour's results are also kept as streams of the device, such as <code>phase{{ phase }}.split_failures</code>, for dashboards, alarms and reports.</li>
      </ul>
    </details>
  </template>

  <SignalDetectors v-if="placing" :device="id" :setup="report?.setup ?? []" :known="info?.detectors ?? []" @close="placing = false" @saved="((placing = false), load())" />
  <SignalLogUpload v-if="adding" :device="id" @close="adding = false" @added="added" />
</template>
