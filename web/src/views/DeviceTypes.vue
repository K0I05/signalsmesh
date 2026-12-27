<script setup lang="ts">
import { ref } from 'vue'
import { api, type CommandSpec, type DeviceType, type StreamSpec, type ValueType } from '../api'
import { useWorkspace } from '../composables'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import { confirm } from '../dialogs'
import Modal from '../components/Modal.vue'

const types = ref<DeviceType[]>([])
const { workspaces, current, error, ready, canEdit, attempt } = useWorkspace(async (ws) => {
  types.value = await api.deviceTypes(ws)
})

const TYPES: ValueType[] = ['number', 'bool', 'string', 'json']
const blank = () => ({ name: '', description: '', strict: false, streams: [{ name: '', type: 'number', unit: '' }] as StreamSpec[], commands: [] as CommandSpec[] })
const form = ref(blank())
const adding = ref(false)
const editing = ref<DeviceType | null>(null) // the one that is changed; none for a new one
function open(t: DeviceType | null) {
  editing.value = t
  form.value = t ? { ...blank(), ...JSON.parse(JSON.stringify({ name: t.name, description: t.description, strict: t.spec.strict, streams: t.spec.streams ?? [], commands: t.spec.commands ?? [] })) } : blank()
  adding.value = true
}
const locksOf = (c: CommandSpec) => (c.interlocks ??= [])
const locked = (t: DeviceType) => (t.spec.commands ?? []).filter((c) => c.interlocks?.length).length

async function save() {
  const f = form.value
  const old = editing.value
  const commands = f.commands
    .filter((c) => c.name.trim())
    .map((c) => ({ ...c, name: c.name.trim(), interlocks: (c.interlocks ?? []).filter((l) => l.allow.trim()).map((l) => ({ ...l, when: l.when || undefined, message: l.message || undefined, maxAge: l.maxAge || undefined })) }))
  // What the form does not show, such as attributes, stays as it was.
  const t = { name: f.name, description: f.description, spec: { ...old?.spec, streams: f.streams.filter((s) => s.name.trim()), commands, strict: f.strict } }
  const ok = await attempt(() => (old ? api.updateDeviceType({ id: old.id, ...t }) : api.createDeviceType(current.value, t)), old ? `Saved ${f.name}` : `Created ${f.name}`)
  if (ok) adding.value = false
}

async function remove(t: DeviceType) {
  if (!(await confirm(`Delete the device type ${t.name}?`))) return
  await attempt(() => api.deleteDeviceType(t.id))
}
</script>

<template>
  <PageHead title="Device types" scoped>
    A device type describes the streams a kind of device sends, with units. Devices of a strict type reject streams that
    are not listed. Types are shared down the workspace tree, so a type made at the top can be used by every site.
    <template #actions>
      <button v-if="canEdit" @click="open(null)">New device type</button>
    </template>
  </PageHead>
  <p v-if="error && !adding" class="error">{{ error }}</p>

  <Modal v-if="adding" :title="editing ? `Change ${editing.name}` : 'New device type'" wide v-model:error="error" @close="adding = false">
  <form class="form" @submit.prevent="save">
    <label>Name <input v-model="form.name" required placeholder="TH-200 sensor" /></label>
    <label class="wide">Description <input v-model="form.description" /></label>
    <label class="check wide"><input v-model="form.strict" type="checkbox" /> Strict: reject streams that are not listed here</label>
    <table class="wide">
      <thead><tr><th>Stream</th><th>Type</th><th>Unit</th><th></th></tr></thead>
      <tbody>
        <tr v-for="(s, i) in form.streams" :key="i">
          <td><input v-model="s.name" placeholder="temperature" /></td>
          <td><select v-model="s.type"><option v-for="t in TYPES" :key="t">{{ t }}</option></select></td>
          <td><input v-model="s.unit" placeholder="°C" /></td>
          <td><button type="button" class="link" @click="form.streams.splice(i, 1)">Remove</button></td>
        </tr>
      </tbody>
    </table>
    <button type="button" class="secondary small" @click="form.streams.push({ name: '', type: 'number', unit: '' })">Add stream</button>
    <h3 class="full">Commands</h3>
    <p class="hint full">
      If any are listed, only those can be sent. An interlock is a condition that must hold for a command to be sent, by people and automations alike.
      It looks at the device's own readings, such as <code>level &gt; 20 &amp;&amp; door == 0</code>, and refuses if one of them is unknown or old. It helps against mistakes; the
      equipment still needs its own protection.
    </p>
    <div v-for="(c, i) in form.commands" :key="'c' + i" class="full card type-command">
      <div class="actions">
        <label>Command <input v-model="c.name" required placeholder="start_pump" /></label>
        <button type="button" class="secondary small" @click="locksOf(c).push({ allow: '' })">Add interlock</button>
        <button type="button" class="link" @click="form.commands.splice(i, 1)">Remove</button>
      </div>
      <div v-for="(l, j) in c.interlocks ?? []" :key="j" class="type-lock">
        <label>Needs <input v-model="l.allow" required placeholder="level > 20" /></label>
        <label>Only when (optional) <input v-model="l.when" placeholder="params.value == true" /></label>
        <label>Tell the operator <input v-model="l.message" maxlength="300" placeholder="The tank is too low" /></label>
        <label>Readings no older than <input v-model="l.maxAge" size="5" placeholder="5m" /></label>
        <button type="button" class="link" @click="c.interlocks!.splice(j, 1)">Remove</button>
      </div>
    </div>
    <button type="button" class="secondary small" @click="form.commands.push({ name: '' })">Add command</button>
    <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">{{ editing ? 'Save changes' : 'Create type' }}</button></div>
  </form>
  </Modal>

  <table class="card">
    <thead><tr><th>Name</th><th>Streams</th><th>Commands</th><th>Strict</th><th></th></tr></thead>
    <tbody>
      <tr v-for="t in types" :key="t.id">
        <td>{{ t.name }}<div class="hint">{{ t.description }}</div></td>
        <td>{{ t.spec.streams.map((s) => s.name + (s.unit ? ` (${s.unit})` : '')).join(', ') }}</td>
        <td>{{ (t.spec.commands ?? []).map((c) => c.name).join(', ') }}<div v-if="locked(t)" class="hint">{{ locked(t) }} with interlocks</div></td>
        <td>{{ t.spec.strict ? 'yes' : 'no' }}</td>
        <td class="actions">
          <button v-if="canEdit && t.workspaceId === current" class="small" @click="open(t)">Change</button>
          <button v-if="canEdit && t.workspaceId === current" class="danger small" @click="remove(t)">Delete</button>
          <span v-else-if="t.workspaceId !== current" class="muted">from a parent</span>
        </td>
      </tr>
      <tr v-if="!types.length"><td colspan="5" class="empty">No device types yet.</td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !types.length" />
</template>
