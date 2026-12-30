<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Device, type LogLine, type Point, type SystemDetail, type SystemItem, type SystemPart } from '../api'
import { countAlarms } from '../attention'
import { when } from '../composables'
import { confirm, say } from '../dialogs'
import { OPENS, STATUS, STATUSES, applySetting, readingLabel, settingsOf, type SettingRow } from '../systems'
import { hasRole, nameOf } from '../workspace'
import { ago } from '../widgets/format'
import AssetPanel from './AssetPanel.vue'
import DevicePanel from './DevicePanel.vue'
import StatusDot from './StatusDot.vue'
import WarningPanel from './WarningPanel.vue'

// One system: its state, its equipment, limits, alarms and what happened.
// The landing page shows it beside the map, and its own page in full.
const props = defineProps<{ id: string; full?: boolean; at?: string }>() // at: a past moment, only to look at
const emit = defineEmits<{ loaded: [y: SystemDetail]; changed: []; open: [id: string] }>()

const y = ref<SystemDetail>()
const events = ref<LogLine[]>([])
const error = ref('')
let run = 0
async function load() {
  const mine = ++run
  try {
    const [d, e] = await Promise.all([api.system(props.id, props.at), props.at ? [] : api.systemEvents(props.id).catch(() => [])])
    if (mine !== run) return
    ;[y.value, events.value, error.value] = [d, e, '']
    emit('loaded', d)
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
const timer = setInterval(() => !document.hidden && !props.at && load(), 10000)
onUnmounted(() => ((run = -1), clearInterval(timer)))
defineExpose({ load })

function text(p?: Point): string {
  const v = p?.value
  if (v === undefined || v === null) return '–'
  if (typeof v === 'number') return String(Math.round(v * 100) / 100)
  return typeof v === 'string' ? v.replace(/\s*\n\s*/g, ' / ') || 'blank' : typeof v === 'boolean' ? (v ? 'yes' : 'no') : JSON.stringify(v)
}
const readings = (p: SystemPart, i: SystemItem) => (p.streams ?? []).filter((s) => i.streams[s] !== undefined)
const summary = (p: SystemDetail['parts'][number]) =>
  STATUSES.filter((s) => s !== 'ok' && s !== 'hidden' && p.statuses[s]).map((s) => `${p.statuses[s]} ${STATUS[s].name.toLowerCase()}`).join(', ')

// ---- one device ----
const opened = ref<Device | null>(null)
const tab = ref<string>()
async function open(id: string, at?: string) {
  if (props.at) return emit('open', id)
  error.value = ''
  try {
    opened.value = await api.getResource(id)
    tab.value = at || undefined
  } catch (e) {
    error.value = (e as Error).message
  }
}
function changed() {
  load()
  emit('changed')
}

// ---- alarms ----
async function ack(id: string) {
  error.value = ''
  try {
    await api.ackAlarm(id)
    say('Alarm acknowledged')
    countAlarms()
    changed()
  } catch (e) {
    error.value = (e as Error).message
  }
}

// ---- limits ----
const settings = computed(() => props.at ? [] : settingsOf(y.value?.design, y.value?.parts ?? []))
const typed = ref<Record<string, number | ''>>({})
const mayChange = (row: SettingRow) => row.items.length > 0 && row.items.every((i) => hasRole(i.workspaceId, 'editor'))
const isNew = (row: SettingRow) => typeof typed.value[row.set.key] === 'number' && typed.value[row.set.key] !== row.value
const busy = ref(false)
async function save(row: SettingRow) {
  const v = typed.value[row.set.key]
  if (typeof v !== 'number') return
  const unit = row.set.unit ? ` ${row.set.unit}` : ''
  const n = row.items.length
  if (!(await confirm(`Set “${row.set.name}” to ${v}${unit}?`, {
    text: `${row.value === null ? '' : `It is ${row.value}${unit} now. `}This changes ${n === 1 ? row.items[0]!.name : `all ${n} devices of this part`}.`, action: 'Change it', danger: false,
  }))) return
  busy.value = true
  error.value = ''
  try {
    await applySetting(row, v)
    say(row.set.stream ? 'Sent. It shows here once the device has taken it.' : 'Changed')
    delete typed.value[row.set.key]
    changed()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
watch(() => props.at, load)
watch(() => props.id, () => ((y.value = undefined), (typed.value = {}), load()), { immediate: true })
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!y && !error" class="empty">Loading…</p>
  <div v-if="y" class="system-view" :class="{ full }">
    <div class="system-state" :class="`st-${y.status}`">
      <StatusDot :status="y.status" />
      <div>
        <strong>{{ y.label || STATUS[y.status].name }}</strong>
        <span>{{ [y.type, y.alarms ? `${y.alarms} open alarm${y.alarms === 1 ? '' : 's'}` : '', y.silent ? `${y.silent} quiet` : ''].filter(Boolean).join(' · ') }}</span>
        <small v-if="y.stateAt" :title="when(y.stateAt)">state of {{ ago(y.stateAt, at) }}</small>
      </div>
    </div>
    <p v-if="y.access === 'shared'" class="hint">Shared with you: its state and place, not its devices.</p>
    <p v-if="full && y.design?.about" class="hint">{{ y.design.about }}</p>

    <WarningPanel v-if="!at && y.access === 'owner'" :key="y.id" :system="y" :full="full" @changed="changed" />

    <section v-if="y.openAlarms.length">
      <h3>Open alarms</h3>
      <ul class="system-list">
        <li v-for="a in y.openAlarms.slice(0, full ? 50 : 6)" :key="a.id">
          <span class="pill" :class="'sev-' + a.severity">{{ a.severity }}</span>
          <button type="button" class="grow-name plain" @click="open(a.deviceId)"><strong>{{ a.rule }}</strong><small>{{ a.deviceName }}, {{ ago(a.raisedAt, at) }}</small></button>
          <small v-if="a.acked" class="muted">acknowledged</small>
          <button v-else-if="!at && hasRole(a.workspaceId, 'editor')" class="secondary small" @click="ack(a.id)">Acknowledge</button>
        </li>
      </ul>
    </section>

    <section v-if="settings.length">
      <h3>Limits</h3>
      <form v-for="row in settings" :key="row.set.key" class="system-limit" @submit.prevent="save(row)">
        <label :for="`limit-${row.set.key}`">{{ row.set.name }}</label>
        <span v-if="!mayChange(row)">{{ row.mixed ? 'differs' : (row.value ?? 'not known') }} {{ row.value === null ? '' : row.set.unit }}</span>
        <template v-else>
          <input
            :id="`limit-${row.set.key}`" type="number" step="any" :min="row.set.min" :max="row.set.max" :placeholder="row.mixed ? 'differs' : ''"
            :value="typed[row.set.key] ?? row.value ?? ''" @input="typed[row.set.key] = ($event.target as HTMLInputElement).value === '' ? '' : Number(($event.target as HTMLInputElement).value)"
          />
          <span>{{ row.set.unit }}</span>
          <button v-if="isNew(row)" type="submit" class="small" :disabled="busy">Change</button>
        </template>
      </form>
    </section>

    <section v-for="p in y.parts" :key="p.key">
      <h3>{{ p.name }} <small>{{ p.count }}{{ summary(p) ? `: ${summary(p)}` : '' }}</small></h3>
      <ul v-if="p.items.length" class="system-list">
        <li v-for="i in p.items" :key="i.id">
          <StatusDot :status="i.status" />
          <button type="button" class="grow-name plain" :title="p.open ? `Open ${i.name}: ${OPENS[p.open] ?? p.open}` : `Open ${i.name}`" @click="open(i.id, p.open)">
            <strong>{{ i.name }}<span v-if="i.level && i.level !== 'normal'" class="level">{{ i.label }}</span></strong>
            <span v-if="readings(p, i).length" class="system-readings"><span v-for="s in readings(p, i)" :key="s" :title="when(i.streams[s]!.ts)"><small>{{ readingLabel(s) }}</small> {{ text(i.streams[s]) }}</span></span>
            <small v-else-if="i.kind === 'device'">{{ i.lastSeen ? `last data ${ago(i.lastSeen, at)}` : 'never sent data' }}</small>
          </button>
          <small v-if="i.status === 'quiet'" class="nowrap" :title="when(i.lastSeen)">{{ ago(i.lastSeen, at) }}</small>
        </li>
        <li v-if="p.items.length < p.count" class="empty">and {{ p.count - p.items.length }} more</li>
      </ul>
      <p v-else class="empty">{{ p.count ? 'Not shared with you.' : 'None yet.' }}</p>
    </section>

    <section v-if="events.length">
      <h3>What happened</h3>
      <ul class="system-list events">
        <li v-for="l in events.slice(0, full ? 50 : 8)" :key="l.id">
          <small class="nowrap" :title="when(l.at)">{{ ago(l.at) }}</small>
          <span class="grow-name"><span>{{ l.text }} {{ l.status }}</span><small>{{ [l.deviceName, l.by].filter(Boolean).join(', ') }}</small></span>
        </li>
      </ul>
    </section>
    <p v-if="full" class="hint">{{ nameOf(y.ownerWorkspace) || 'Of another workspace' }}<template v-if="y.templateName">, made from the template “{{ y.templateName }}”</template></p>
  </div>
  <AssetPanel v-if="opened?.kind === 'asset'" :key="opened.id" :asset="opened" @close="opened = null" @changed="changed" />
  <DevicePanel v-else-if="opened" :key="opened.id" :device="opened" :start="(tab as never)" @close="opened = null" @changed="changed" />
</template>
