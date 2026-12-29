<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Approval, type SystemDetail, type SystemWarning, type WarningDoes, type WarningMode } from '../api'
import { HOLDS, clock, says } from '../approval'
import { countApprovals } from '../attention'
import { when } from '../composables'
import { confirm, say } from '../dialogs'
import { colorOf, doesText } from '../warning'
import { ago } from '../widgets/format'
import Modal from './Modal.vue'
import WarningForm from './WarningForm.vue'
import WarningNowList from './WarningNowList.vue'

// The warning of a system: its level and why, what waits for a yes, what each
// response does, and a person's say in all of it.
const props = defineProps<{ system: SystemDetail; full?: boolean }>()
const emit = defineEmits<{ changed: [] }>()

const w = ref<SystemWarning>()
const waiting = ref<Approval[]>([])
const error = ref('')
let run = 0
async function load() {
  const mine = ++run
  try {
    const got = await api.systemWarning(props.system.id)
    const asks = got.mode === 'on' ? (await api.approvals(props.system.ownerWorkspace, { pending: true, limit: 200 })).filter((a) => a.resourceId === props.system.id) : []
    if (mine === run) [w.value, waiting.value] = [got, asks]
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => props.system.id, () => ((w.value = undefined), load()), { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 5000)
onUnmounted(() => ((run = -1), clearInterval(timer)))

const spec = computed(() => w.value?.warning)
const level = computed(() => spec.value?.levels[(w.value?.now?.level ?? 0) - 1])
const does = (key: string): WarningDoes | undefined => w.value?.responses.find((r) => r.key === key)
const names = (list: { name: string }[]) => (list.length > 4 ? `${list.slice(0, 3).map((t) => t.name).join(', ')} and ${list.length - 3} more` : list.map((t) => t.name).join(', '))
const levelsOf = (keys: string[]) => spec.value!.levels.filter((l) => keys.includes(l.key))

const busy = ref(false)
async function act(fn: () => Promise<unknown>, done: string) {
  error.value = ''
  busy.value = true
  try {
    await fn()
    if (done) say(done)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
    await load()
    emit('changed')
    countApprovals()
  }
}

// ---- on, only watching, off ----
const MODES: Record<WarningMode, string> = { '': 'Off', watch: 'Only watching', on: 'On' }
async function setMode(el: HTMLSelectElement) {
  const mode = el.value as WarningMode
  el.value = w.value!.mode
  const texts: Record<WarningMode, [string, string, string]> = {
    '': ['Switch the warning off?', 'What it put on signs comes down, and it no longer looks at the readings.', 'Switch off'],
    watch: ['Only watch?', 'It works out the level and sends nothing. What it put on signs comes down.', 'Only watch'],
    on: ['Switch the warning on?', 'Its messages and commands ask a person first, except those that are set to automatic below.', 'Switch on'],
  }
  if (!(await confirm(texts[mode][0], { text: texts[mode][1], action: texts[mode][2], danger: mode === '' }))) return
  await act(() => api.setSystemWarning(props.system.id, { mode, warning: w.value!.own ? w.value!.warning : null }), `The warning is ${MODES[mode].toLowerCase()}`)
}

// ---- what waits ----
const mine = computed(() => waiting.value.filter((a) => a.canDecide))
const approve = (list: Approval[]) => act(async () => { for (const a of list) await api.approve(a.id) }, list.length === 1 ? 'Approved and sent' : `${list.length} approved and sent`)

// ---- ask first or not ----
async function setAutomatic(list: WarningDoes[], on: boolean) {
  const change = list.filter((r) => r.canSet && r.automationId && r.automatic !== on)
  if (!change.length) return
  if (on && !(await confirm(change.length === 1 ? 'Send this without asking?' : `Send all ${change.length} without asking?`, { text: 'From now on nobody looks at it before it goes out. You can take it down at any time under Approvals, Live.', action: 'Send automatically', danger: false }))) return
  await act(async () => { for (const r of change) await api.setAutomatic(r.automationId!, [props.system.id], on) }, on ? 'Goes out automatically from now on' : 'Asks first from now on')
}
async function choose(r: WarningDoes, el: HTMLSelectElement) {
  const on = el.value === 'true'
  el.value = String(r.automatic)
  await setAutomatic([r], on)
}

// ---- by hand ----
const setting = ref(false)
const hand = ref({ level: 'none', for: '1h', reason: '' })
async function setLevel() {
  const h = hand.value
  await act(() => api.setWarningLevel(props.system.id, { level: h.level, for: h.for, reason: h.reason }), 'Level set')
  if (!error.value) setting.value = false
}
const release = () => act(() => api.setWarningLevel(props.system.id, { level: null }), 'The readings decide again')
const handName = computed(() => (w.value?.manual ? (spec.value?.levels.find((l) => l.key === w.value!.manual!.level)?.name ?? 'No warning') : ''))

const editing = ref(false)
</script>

<template>
  <section v-if="w && (spec || w.canEdit)" class="warning-panel">
    <header>
      <h3>Warning</h3>
      <template v-if="spec">
        <select v-if="w.canEdit" :value="w.mode" :disabled="busy" aria-label="Whether the warning is on" @change="setMode($event.target as HTMLSelectElement)"><option v-for="(t, m) in MODES" :key="m" :value="m">{{ t }}</option></select>
        <span v-else class="pill">{{ MODES[w.mode] }}</span>
      </template>
      <button v-if="w.canEdit" type="button" class="secondary small" @click="editing = true">{{ spec ? 'Set up' : 'Set up a warning' }}</button>
    </header>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="!spec" class="hint">It can work out a level from readings, and show messages, flash beacons, turn cameras or send an email then.</p>
    <template v-else>
      <p v-if="!w.mode" class="hint">It is off. {{ w.canEdit ? 'Try it under “Set up”, then let it only watch, or switch it on.' : '' }}</p>
      <p v-else-if="!w.now" class="hint">Looking at the readings…</p>
      <template v-if="w.mode && w.now">
        <div class="now-level" :style="{ '--at': colorOf(level) }">
          <div>
            <strong>{{ level?.name ?? 'No warning' }}</strong>
            <small v-if="w.since" :title="when(w.since)">since {{ clock(w.since) }}</small>
            <small v-if="w.manual">set by {{ w.manual.by }} until {{ clock(w.manual.until) }}{{ w.manual.reason ? `: ${w.manual.reason}` : '' }}</small>
          </div>
          <button v-if="w.canLevel && w.manual" type="button" class="secondary small" :disabled="busy" @click="release">Let the readings decide</button>
          <button v-if="w.canLevel" type="button" class="secondary small" :disabled="busy" @click="setting = true">Set by hand</button>
        </div>
        <p v-if="w.now.missing.length" class="error">No recent reading: {{ w.now.missing.map((k) => spec!.inputs.find((i) => i.key === k)?.name || k).join(', ') }}</p>
        <p v-if="w.problem" class="error">Part of it does not work: {{ w.problem }}</p>

        <div v-if="waiting.length" class="waiting" aria-live="polite">
          <div class="waiting-head"><strong>{{ waiting.length === 1 ? 'One thing waits' : `${waiting.length} things wait` }} for your answer</strong>
            <button v-if="mine.length > 1" type="button" class="small" :disabled="busy" @click="approve(mine)">Approve all</button></div>
          <div v-for="a in waiting" :key="a.id" class="waiting-one">
            <span class="grow-name"><span>{{ says(a.command, a.params) }}</span><small>{{ names(a.targets) }}, proposed {{ ago(a.createdAt) }}</small></span>
            <button v-if="a.canDecide" type="button" class="small" :disabled="busy" @click="approve([a])">Approve</button>
          </div>
          <RouterLink to="/approvals">See how it looks, change the words or turn it down</RouterLink>
        </div>
        <component :is="full ? 'div' : 'details'"><summary v-if="!full">Why</summary><WarningNowList :spec="spec" :now="w.now" /></component>
      </template>

      <component :is="full ? 'div' : 'details'" v-if="spec.responses?.length" class="responses">
        <summary v-if="!full">What it does</summary>
        <div v-if="full" class="resp-head"><h4>What it does</h4>
          <span v-if="w.responses.some((r) => r.canSet && r.automationId)" class="actions">
            <button type="button" class="small" :disabled="busy || !w.responses.some((r) => r.canSet && r.automationId && !r.automatic)" @click="setAutomatic(w.responses, true)">All automatic</button>
            <button type="button" class="small" :disabled="busy || !w.responses.some((r) => r.automatic)" @click="setAutomatic(w.responses, false)">All ask first</button>
          </span></div>
        <ul class="system-list">
          <li v-for="r in spec.responses" :key="r.key" :class="{ on: w.mode === 'on' && level && r.levels.includes(level.key) }">
            <span class="grow-name">
              <strong :title="r.text?.includes('{{') ? 'What stands in [ ] is filled in with the reading when it is sent.' : ''">{{ doesText(r, spec!.inputs) }}</strong>
              <small><span v-for="l in levelsOf(r.levels)" :key="l.key" class="dot" :style="{ background: colorOf(l) }"></span> {{ r.levels.length > 1 && r.levels.length === spec.levels.length ? 'Every level' : levelsOf(r.levels).map((l) => l.name).join(' or ') }}{{ r.action === 'email' ? '' : `, ${names(does(r.key)?.targets ?? []) || 'no device fits'}` }}</small>
              <small v-if="does(r.key)?.lastError" class="bad">{{ does(r.key)!.lastError }}</small>
            </span>
            <template v-if="does(r.key)?.asks">
              <select v-if="does(r.key)!.canSet && does(r.key)!.automationId" :value="String(does(r.key)!.automatic)" :disabled="busy" :aria-label="`${doesText(r, spec!.inputs)}: ask first or automatic`" :title="does(r.key)!.automatic ? `Set by ${does(r.key)!.setBy}, ${when(does(r.key)!.setAt)}` : ''" @change="choose(does(r.key)!, $event.target as HTMLSelectElement)">
                <option value="false">Ask first</option><option value="true">Automatic</option>
              </select>
              <small v-else class="muted">{{ does(r.key)!.automatic ? 'automatic' : 'asks first' }}</small>
            </template>
            <small v-else class="muted">never asks</small>
          </li>
        </ul>
      </component>

      <details v-if="w.changes.length">
        <summary>The last 7 days: {{ w.changes.filter((c) => c.level).length }} changes to a level</summary>
        <ul class="system-list events">
          <li v-for="c in w.changes.slice(0, full ? 50 : 10)" :key="c.at"><small class="nowrap" :title="when(c.at)">{{ clock(c.at) }}</small><span class="dot" :style="{ background: colorOf(spec.levels[c.level - 1]) }"></span>{{ c.level ? c.name : 'No warning' }}</li>
        </ul>
      </details>
    </template>
  </section>

  <Modal v-if="setting && spec" title="Set the level by hand" v-model:error="error" @close="setting = false">
    <form class="form" @submit.prevent="setLevel">
      <p class="hint full">It stays for this long, whatever the readings say. Its messages and commands go the usual way: those that ask first still ask.</p>
      <label class="full">Level <select v-model="hand.level"><option value="none">No warning</option><option v-for="l in spec.levels" :key="l.key" :value="l.key">{{ l.name }}</option></select></label>
      <label class="full">For <select v-model="hand.for"><option v-for="[v, t] in HOLDS" :key="v" :value="v">{{ t }}</option></select></label>
      <label class="full">Reason <input v-model="hand.reason" maxlength="500" placeholder="The camera shows a clear road" /></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="setting = false">Cancel</button><button type="submit" :disabled="busy">Set it</button></div>
    </form>
  </Modal>
  <WarningForm v-if="editing && w" :system="system" :warning="w" @close="editing = false" @saved="((w = $event), (editing = false), emit('changed'))" />
</template>

<style scoped>
.warning-panel { grid-column: 1 / -1; }
header { display: flex; align-items: center; gap: 10px; margin-top: 20px; }
header h3 { margin: 0 !important; }
header button { margin-left: auto; }
.now-level { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin: 8px 0; padding: 8px 12px; border-radius: 8px; border-left: 6px solid var(--at); background: color-mix(in srgb, var(--at) 14%, var(--surface)); }
.now-level > div { flex: 1 1 180px; display: flex; flex-direction: column; }
.now-level strong { font-size: 17px; }
.now-level small { color: var(--muted); }
.waiting { margin: 10px 0; padding: 10px 12px; border: 1px solid var(--warn-line); border-radius: 8px; background: var(--warn-soft); font-size: 14px; }
.waiting-head { display: flex; justify-content: space-between; gap: 10px; align-items: center; }
.waiting-one { display: flex; gap: 10px; align-items: center; padding: 6px 0; }
.waiting-one .grow-name > span { white-space: normal; }
.resp-head { display: flex; justify-content: space-between; align-items: center; gap: 10px; margin-top: 14px; }
h4 { margin: 0; font-size: 14px; }
.responses li.on { background: var(--picked); margin: 0 -8px; padding-left: 8px; padding-right: 8px; border-radius: 6px; }
.responses li select { padding: 3px 6px; font-size: 13px; flex: none; }
.dot { display: inline-block; width: 9px; height: 9px; border-radius: 50%; flex: none; align-self: center; }
.bad { color: var(--bad) !important; white-space: normal !important; }
details { margin-top: 8px; font-size: 14px; }
summary { cursor: pointer; color: var(--text-3); }
</style>
