<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Bucket, type CameraImage, type ReplayThing, type Status, type Widget } from '../api'
import { when } from '../composables'
import { readingLabel, STATUS } from '../systems'
import { ago, fmt, niceTicks, toNumber } from '../widgets/format'
import { autoBucket, browserZone } from '../widgets/timerange'
import AffectsView from './AffectsView.vue'
import CameraPicture from './CameraPicture.vue'
import StatusDot from './StatusDot.vue'
import TimePlot from './TimePlot.vue'

// One device or asset as it was at a moment: its readings, the alarms that
// were open, the last picture, and what trouble with it reached.
const props = defineProps<{ id: string; at: string; from: number; to: number }>()
const emit = defineEmits<{ pick: [id: string]; seek: [t: number] }>()
const got = ref<ReplayThing>()
const picture = ref<CameraImage>()
const error = ref('')
let run = 0
watch(() => [props.id, props.at], async (_, old) => {
  const mine = ++run
  if (old && old[0] !== props.id) (got.value = undefined), (picture.value = undefined), (picked.value = '')
  try {
    const t = await api.replayThing(props.id, props.at)
    const shot = t.streams.image ? (await api.images(props.id, { to: new Date(Date.parse(props.at) + 1000).toISOString(), limit: 1 }).catch(() => null))?.items[0] : undefined
    if (mine === run) [got.value, picture.value, error.value] = [t, shot, '']
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}, { immediate: true })

const status = computed<Status>(() => {
  const g = got.value!
  if (g.alarms.some((a) => a.severity === 'critical' || a.severity === 'major')) return 'urgent'
  if (g.alarms.length) return 'attention'
  return g.quiet ? 'quiet' : g.kind === 'device' && !g.lastSeen ? 'none' : 'ok'
})
const names = computed(() => Object.keys(got.value?.streams ?? {}).sort())
const show = (s: string) => fmt(got.value!.streams[s]!.value, {} as Widget)
const drawable = (s: string) => typeof got.value?.streams[s]?.value !== 'object' && toNumber(got.value?.streams[s]?.value) !== null
const HARDLY = /^(lat|lon|lng|latitude|longitude|battery|rssi|snr|image)/i
const picked = ref('')
const stream = computed(() => (picked.value && names.value.includes(picked.value) ? picked.value : names.value.find((s) => drawable(s) && !HARDLY.test(s)) ?? ''))

// ---- the readings before and after ----
const course = ref<Bucket[]>([])
let drawn = 0
watch(() => [props.id, stream.value, props.from, props.to], async () => {
  const mine = ++drawn
  course.value = []
  if (!stream.value) return
  const bucket = `${Math.max(60, autoBucket(props.to - props.from, 200))}s`
  const b = await api.buckets(props.id, stream.value, { from: props.from, to: props.to, bucket, tz: browserZone() }).then((x) => x.buckets).catch(() => [])
  if (mine === drawn) course.value = b
}, { immediate: true })
const points = computed(() => course.value.flatMap((b) => {
  const v = toNumber(b.value)
  return v === null ? [] : [[Date.parse(b.ts), v] as [number, number]]
}))
const scale = computed(() => {
  const all = points.value.map(([, v]) => v)
  const [low, top] = [Math.min(...all), Math.max(...all)]
  const t = niceTicks(low === top ? low - 1 : low, low === top ? top + 1 : top, 3)
  return { min: Math.min(low, t[0] ?? low), max: Math.max(top, t.at(-1) ?? top) + (low === top ? 1 : 0) }
})
const path = (xy: { x: (t: number) => number; y: (v: number) => number }) => {
  const gap = 4 * ((props.to - props.from) / 200) + 900_000
  return points.value.map(([t, v], i) => `${i && t - points.value[i - 1]![0] < gap ? 'L' : 'M'}${xy.x(t).toFixed(1)} ${xy.y(v).toFixed(1)}`).join('')
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!got && !error" class="empty pad">Loading…</p>
  <h2 v-if="got">{{ got.name }}</h2>
  <div v-if="got" class="system-view">
    <div class="system-state" :class="`st-${status}`">
      <StatusDot :status="status" />
      <div><strong>{{ got.alarms[0]?.rule ?? STATUS[status].name }}</strong><span>{{ got.kind === 'asset' ? 'Asset' : 'Device' }}{{ got.labels?.kind ? `, ${got.labels.kind.replace(/-/g, ' ')}` : '' }}</span>
        <small v-if="got.lastSeen" :title="when(got.lastSeen)">last data {{ ago(got.lastSeen, got.at) }}</small></div>
    </div>
    <section v-if="got.alarms.length">
      <h3>Open alarms</h3>
      <ul class="system-list">
        <li v-for="a in got.alarms" :key="a.id"><span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span>
          <button type="button" class="grow-name plain" title="Go to when it was raised" @click="emit('seek', Date.parse(a.raisedAt))"><strong>{{ a.rule }}</strong><small>{{ ago(a.raisedAt, got.at) }}</small></button>
          <small v-if="a.acked" class="muted">acknowledged</small></li>
      </ul>
    </section>
    <section v-if="picture">
      <h3>Picture <small :title="when(picture.ts)">{{ ago(picture.ts, got.at) }}</small></h3>
      <div class="replay-picture"><CameraPicture :device="got.id" :image="picture.id" full :alt="`${got.name}, ${when(picture.ts)}`" /></div>
    </section>
    <section v-if="points.length">
      <h3>{{ readingLabel(stream) }}</h3>
      <TimePlot :from="from" :to="to" :min="scale.min" :max="scale.max" :height="150" :at="Date.parse(at)" :label="`${readingLabel(stream)} before and after this moment`">
        <template #default="xy"><path :d="path(xy)" class="replay-course" /></template>
        <template #tip><b>{{ got.streams[stream] ? show(stream) : '–' }}</b></template>
      </TimePlot>
    </section>
    <section v-if="names.length">
      <h3>Readings</h3>
      <table class="replay-readings"><tbody>
        <tr v-for="s in names" :key="s" :class="{ clickable: drawable(s), on: s === stream }" @click="drawable(s) && (picked = s)">
          <td><button v-if="drawable(s)" type="button" class="link" @click.stop="picked = s">{{ readingLabel(s) }}</button><template v-else>{{ readingLabel(s) }}</template></td>
          <td class="n">{{ show(s) }}</td><td class="n muted" :title="when(got.streams[s]!.ts)">{{ ago(got.streams[s]!.ts, got.at) }}</td>
        </tr></tbody></table>
    </section>
    <p v-else class="empty">It had sent nothing by then, or that is not shared with you.</p>
    <section><h3>What depended on it</h3><AffectsView :thing="got.id" :name="got.name" :at="at" @pick="(id) => emit('pick', id)" /></section>
  </div>
</template>
