<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { api, type CallList, type CallLists, type CallListSpec, type CallRun } from '../api'
import { standing } from '../calls'
import { confirm, say } from '../dialogs'
import { ago } from '../widgets/format'
import { minutesOf } from '../warning'
import CallLog from './CallLog.vue'
import MinutesInput from './MinutesInput.vue'
import Modal from './Modal.vue'

// Whom to text and call about alarms, and the account that does it.
const props = defineProps<{ workspace: string }>()
const all = ref<CallLists>()
const error = ref('')
async function load() {
  try {
    all.value = await api.callLists(props.workspace)
  } catch (e) {
    error.value = (e as Error).message
  }
}
load()
async function attempt(fn: () => Promise<unknown>, done = '') {
  error.value = ''
  try {
    await fn()
    if (done) say(done)
    await load()
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  }
}

// ---- Lists ----
const editing = ref<{ id: string; name: string; spec: CallListSpec; rules: string[] }>()
const blankPerson = () => ({ name: '', phone: '', text: true, call: true })
const add = (name = '') => (editing.value = { id: '', name, rules: [], spec: { people: [blankPerson()], wait: '5m', rounds: 3, perHour: 40 } })
const edit = (l: CallList) => (editing.value = JSON.parse(JSON.stringify({ id: l.id, name: l.name, spec: l.spec, rules: l.rules })))
function move(i: number, by: number) {
  const p = editing.value!.spec.people
  p.splice(i + by, 0, ...p.splice(i, 1))
}
async function save() {
  const l = editing.value!
  if (await attempt(() => api.saveCallList(props.workspace, l.id, { name: l.name, spec: l.spec }), `Saved ${l.name}`)) editing.value = undefined
}
async function remove(l: CallList) {
  const text = l.rules.length ? `${l.rules.join(', ')} would call nobody any more. ` : ''
  if (await confirm(`Delete the call list ${l.name}?`, { text: text + 'The record of its texts and calls goes too.' })) await attempt(() => api.deleteCallList(l.id), `Deleted ${l.name}`)
}
const ways = (p: { text: boolean; call: boolean }) => (p.text && p.call ? 'text and call' : p.call ? 'call' : 'text')

// ---- What a list did, and tests ----
const looking = ref<CallList>()
const runs = ref<CallRun[]>()
let timer = 0
async function look(l: CallList) {
  looking.value = l
  runs.value = undefined
  clearInterval(timer)
  const read = async () => {
    try {
      runs.value = await api.callListRuns(l.id)
    } catch (e) {
      error.value = (e as Error).message
    }
  }
  await read()
  timer = window.setInterval(read, 3000)
}
function stop() {
  looking.value = undefined
  clearInterval(timer)
}
onUnmounted(stop)
async function test(phone: string) {
  try {
    await api.testCallList(looking.value!.id, phone)
    await look(looking.value!)
  } catch (e) {
    error.value = (e as Error).message
  }
}

// ---- The phone service ----
const account = ref<{ account: string; key: string; token: string; from: string; url: string; reachable: boolean }>()
const own = computed(() => all.value?.service?.own)
function setUp() {
  const s = own.value ? all.value?.service?.settings : undefined
  account.value = { account: s?.account ?? '', key: s?.key ?? '', token: '', from: s?.from ?? '', url: s?.url ?? '', reachable: s?.reachable ?? false }
}
async function saveAccount() {
  if (await attempt(() => api.setPhoneService(props.workspace, account.value!), 'Phone service saved')) account.value = undefined
}
async function dropAccount() {
  if (await confirm('Remove the phone service?', { text: 'Call lists of this workspace and those inside it then use the one above, or tell nobody.', action: 'Remove' })) await attempt(() => api.deletePhoneService(props.workspace), 'Phone service removed')
}
</script>

<template>
  <p v-if="error && !editing && !account && !looking" class="error">{{ error }}</p>
  <p class="hint">
    A call list has the people to text and call about an alarm. The first person is told, and if they do not answer in time, the next one. Whoever answers
    acknowledges the alarm, and the others are told so. Choose a list in an alarm rule to use it.
  </p>
  <template v-if="all">
    <div class="card phone-service">
      <div>
        <strong>Phone service</strong>
        <div v-if="all.service" class="hint">
          Texts and calls come from {{ all.service.from }}<template v-if="!own">, set up {{ all.service.workspaceName ? `in ${all.service.workspaceName}` : 'further up' }}</template>.
          {{ all.service.reachable ? 'People answer by pressing 1 during a call, or with 1 by text message.' : 'People answer with 1 by text message.' }}
        </div>
        <div v-else class="hint">Not set up yet, so nobody can be texted or called. It takes an account at Twilio, which charges for each text and call.</div>
      </div>
      <span v-if="all.canSetUp" class="actions">
        <button class="small" @click="setUp">{{ own ? 'Change' : all.service ? 'Use another one here' : 'Set up' }}</button>
        <button v-if="own" class="small secondary" @click="dropAccount">Remove</button>
      </span>
      <span v-else-if="!all.service" class="hint">An admin of this workspace can set it up.</span>
    </div>

    <p v-for="(rules, name) in all.missing" :key="name" class="warnline">
      {{ rules.length === 1 ? `The alarm rule ${rules[0]} calls` : `${rules.length} alarm rules call` }} the list <strong>{{ name }}</strong>, which does not exist yet, so nobody is told.
      <button v-if="all.canEdit" class="small" :title="rules.join(', ')" @click="add(String(name))">Make it</button>
    </p>
    <div v-if="all.canEdit" class="toolbar"><button class="push" @click="add()">New call list</button></div>
    <table class="card">
      <thead><tr><th>Call list</th><th>In this order</th><th>Used by</th><th></th></tr></thead>
      <tbody>
        <tr v-for="l in all.items" :key="l.id">
          <td>{{ l.name }}<div v-if="l.workspaceId !== workspace" class="hint">{{ l.workspaceName ? `from ${l.workspaceName}` : 'from further up' }}</div></td>
          <td>
            <ol class="call-people"><li v-for="p in l.spec.people" :key="p.phone">{{ p.name }} <span class="hint">{{ p.phone }}, {{ ways(p) }}</span></li></ol>
            <div class="hint">{{ minutesOf(l.spec.wait ?? '') }} min for each to answer, {{ l.spec.rounds }} {{ l.spec.rounds === 1 ? 'time' : 'times' }} through the list</div>
          </td>
          <td>{{ l.rules.join(', ') || 'no alarm rule yet' }}</td>
          <td class="actions">
            <template v-if="l.canEdit">
              <button class="small" @click="look(l)">Test and log</button>
              <button class="small" @click="edit(l)">Edit</button>
              <button class="danger small" @click="remove(l)">Delete</button>
            </template>
          </td>
        </tr>
        <tr v-if="!all.items.length"><td colspan="4" class="empty">No call list yet.</td></tr>
      </tbody>
    </table>
  </template>

  <Modal help="alarm-calls#make-a-call-list" v-if="editing" v-model:error="error" :title="editing.id ? `Call list ${editing.name}` : 'New call list'" wide @close="editing = undefined">
    <form class="form" @submit.prevent="save">
      <label class="wide">Name <input v-model="editing.name" required maxlength="60" placeholder="Barn, at night" :disabled="!!editing.rules.length" :title="editing.rules.length ? 'Alarm rules use it by this name' : ''" /></label>
      <table class="full call-edit">
        <thead><tr><th></th><th>Name</th><th>Phone number</th><th>Text</th><th>Call</th><th></th></tr></thead>
        <tbody>
          <tr v-for="(p, i) in editing.spec.people" :key="i">
            <td>{{ i + 1 }}</td>
            <td><input v-model="p.name" required maxlength="60" :aria-label="`Name of person ${i + 1}`" /></td>
            <td><input v-model="p.phone" required type="tel" placeholder="+1 902 555 0123" :aria-label="`Phone number of person ${i + 1}`" /></td>
            <td><input v-model="p.text" type="checkbox" :aria-label="`Text person ${i + 1}`" /></td>
            <td><input v-model="p.call" type="checkbox" :aria-label="`Call person ${i + 1}`" /></td>
            <td class="actions">
              <button type="button" class="small secondary" :disabled="!i" aria-label="Move up" title="Move up" @click="move(i, -1)">↑</button>
              <button type="button" class="small secondary" :disabled="i === editing.spec.people.length - 1" aria-label="Move down" title="Move down" @click="move(i, 1)">↓</button>
              <button type="button" class="small secondary" :disabled="editing.spec.people.length < 2" aria-label="Remove" title="Remove" @click="editing.spec.people.splice(i, 1)">×</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div class="full"><button type="button" class="small secondary" :disabled="editing.spec.people.length >= 20" @click="editing.spec.people.push(blankPerson())">Add a person</button></div>
      <label>Minutes to answer <MinutesInput v-model="editing.spec.wait" /></label>
      <label>Times through the list <input v-model.number="editing.spec.rounds" type="number" min="1" max="10" required /></label>
      <label>At most in an hour <input v-model.number="editing.spec.perHour" type="number" min="5" max="500" required /></label>
      <p class="hint full">After that many texts and calls in an hour it waits, so that a flood of alarms does not run up a bill. Numbers start with + and the country code. Ask people before you add them.</p>
      <div class="modal-foot"><button type="button" class="secondary" @click="editing = undefined">Cancel</button><button type="submit">Save</button></div>
    </form>
  </Modal>

  <Modal help="alarm-calls#make-a-call-list" v-if="looking" v-model:error="error" :title="`Call list ${looking.name}`" wide @close="stop">
    <p>Try it: <template v-for="p in looking.spec.people" :key="p.phone"><button class="small secondary" @click="test(p.phone)">{{ ways(p) === 'text' ? 'Text' : ways(p) === 'call' ? 'Call' : 'Text and call' }} {{ p.name }}</button>{{ ' ' }}</template></p>
    <p v-if="!runs" class="hint">Loading…</p>
    <p v-else-if="!runs.length" class="empty">This list has not told anybody yet.</p>
    <details v-for="(r, i) in runs" :key="r.id" class="call-run" :open="!i">
      <summary>{{ r.test ? 'Test' : r.alarms.length === 1 ? '1 alarm' : `${r.alarms.length} alarms` }}, {{ ago(r.startedAt) }}: {{ standing(r) }}</summary>
      <CallLog :run="r" />
    </details>
  </Modal>

  <Modal help="alarm-calls#set-up-the-phone-service" v-if="account" v-model:error="error" title="Phone service" @close="account = undefined">
    <form class="form" @submit.prevent="saveAccount">
      <p class="hint full">Use your own account at <a href="https://www.twilio.com" target="_blank" rel="noopener">Twilio</a>, or a service that takes the same requests. You find these on the first page of its console.</p>
      <p v-if="all && !all.secrets" class="error full">This server cannot keep a token yet: it needs SIGNALSMESH_SECRET_KEY.</p>
      <label class="wide">Account SID <input v-model="account.account" required placeholder="AC…" autocomplete="off" /></label>
      <label class="wide">API key SID, if you use one <input v-model="account.key" placeholder="SK…" autocomplete="off" /></label>
      <label class="wide">{{ account.key ? 'Secret of the API key' : 'Auth token' }} <input v-model="account.token" type="password" autocomplete="new-password" :placeholder="own ? 'unchanged' : ''" :required="!own" /></label>
      <label class="wide">Number to text and call from <input v-model="account.from" required type="tel" placeholder="+1 902 555 0100" /></label>
      <label class="wide">Address, for another service or the simulated phones <input v-model="account.url" type="url" placeholder="Twilio" /></label>
      <label class="check full"><input v-model="account.reachable" type="checkbox" /> The phone service can reach this server at {{ all?.publicUrl || 'its public address' }}</label>
      <p class="hint full">With that, people can answer a call by pressing 1. Without it, they answer with a text message, which also works for a server that nobody can reach from the internet.</p>
      <div class="modal-foot"><button type="button" class="secondary" @click="account = undefined">Cancel</button><button type="submit">Save</button></div>
    </form>
  </Modal>
</template>
