<script setup lang="ts">
import { ref } from 'vue'
import { api, type DeviceType, type StreamSpec, type ValueType } from '../api'
import { useWorkspace } from '../composables'

const types = ref<DeviceType[]>([])
const { workspaces, current, error, canEdit, attempt } = useWorkspace(async (ws) => {
  types.value = await api.deviceTypes(ws)
})

const TYPES: ValueType[] = ['number', 'bool', 'string', 'json']
const blank = () => ({ name: '', description: '', strict: false, streams: [{ name: '', type: 'number', unit: '' }] as StreamSpec[] })
const form = ref(blank())

async function create() {
  const f = form.value
  const ok = await attempt(() =>
    api.createDeviceType(current.value, {
      name: f.name,
      description: f.description,
      spec: { streams: f.streams.filter((s) => s.name.trim()), strict: f.strict },
    }),
  )
  if (ok) form.value = blank()
}

async function remove(t: DeviceType) {
  if (!window.confirm(`Delete the device type ${t.name}?`)) return
  await attempt(() => api.deleteDeviceType(t.id))
}
</script>

<template>
  <h1>Device types</h1>
  <p>
    A device type describes the streams a kind of device sends, with units. Devices of a strict type reject streams that
    are not listed. Types are shared down the workspace tree, so a type made at the top can be used by every site.
  </p>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>
  <p v-if="error" class="error">{{ error }}</p>

  <form v-if="canEdit" class="card form" @submit.prevent="create">
    <label>Name <input v-model="form.name" required placeholder="TH-200 sensor" /></label>
    <label class="wide">Description <input v-model="form.description" /></label>
    <label class="check"><input v-model="form.strict" type="checkbox" /> Strict</label>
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
    <button type="button" class="link" @click="form.streams.push({ name: '', type: 'number', unit: '' })">Add stream</button>
    <button type="submit">Create type</button>
  </form>

  <table class="card">
    <thead><tr><th>Name</th><th>Streams</th><th>Strict</th><th></th></tr></thead>
    <tbody>
      <tr v-for="t in types" :key="t.id">
        <td>{{ t.name }}<div class="hint">{{ t.description }}</div></td>
        <td>{{ t.spec.streams.map((s) => s.name + (s.unit ? ` (${s.unit})` : '')).join(', ') }}</td>
        <td>{{ t.spec.strict ? 'yes' : 'no' }}</td>
        <td>
          <button v-if="canEdit && t.workspaceId === current" class="danger small" @click="remove(t)">Delete</button>
          <span v-else-if="t.workspaceId !== current" class="muted">from a parent</span>
        </td>
      </tr>
      <tr v-if="!types.length"><td colspan="4" class="empty">No device types yet.</td></tr>
    </tbody>
  </table>
</template>
