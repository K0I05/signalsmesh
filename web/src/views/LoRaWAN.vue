<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Gateway } from '../api'
import { useWorkspace, when } from '../composables'

const gateways = ref<Gateway[]>([])
const info = ref<{ enabled: boolean; region?: string; addr?: string } | null>(null)
const { workspaces, current, error, attempt } = useWorkspace(async (ws) => {
  gateways.value = await api.gateways(ws)
})
const isAdmin = computed(() =>
  ['owner', 'admin'].includes(workspaces.value.find((w) => w.id === current.value)?.role ?? ''),
)
onMounted(async () => (info.value = await api.lorawanInfo().catch(() => null)))

const form = ref({ eui: '', name: '' })
async function add() {
  if (await attempt(() => api.createGateway(current.value, form.value))) form.value = { eui: '', name: '' }
}
async function remove(g: Gateway) {
  if (window.confirm(`Remove ${g.name}? Packets from it will be ignored.`)) await attempt(() => api.deleteGateway(g.eui))
}
// A gateway is online if it checked in within the last few minutes
// (packet forwarders send a keepalive every 10 to 30 seconds).
const online = (g: Gateway) => !!g.lastSeen && Date.now() - new Date(g.lastSeen).getTime() < 3 * 60_000
const port = computed(() => info.value?.addr?.split(':').pop() || '1700')
</script>

<template>
  <h1>LoRaWAN</h1>
  <template v-if="info && !info.enabled">
    <p class="card">
      The built-in LoRaWAN network server is off. Start the server with
      <code>SIGNALSMESH_LORAWAN_ADDR=:1700</code> (and <code>SIGNALSMESH_LORAWAN_REGION=US915</code> or
      <code>EU868</code>) to connect gateways directly. Devices on The Things Stack or ChirpStack can come in through
      <RouterLink to="/integrations">Integrations</RouterLink> instead.
    </p>
  </template>
  <template v-else>
    <p>
      Point your gateways' packet forwarder at this server, UDP port <code>{{ port }}</code>
      <span v-if="info?.region"> (region {{ info.region }})</span>. Only gateways listed here are heard. Add LoRaWAN keys
      to a device on the <RouterLink to="/devices">Devices</RouterLink> page.
    </p>
  </template>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>
  <p v-if="error" class="error">{{ error }}</p>

  <h2>Gateways</h2>
  <form v-if="isAdmin" class="card form" @submit.prevent="add">
    <label>Gateway EUI <input v-model="form.eui" required placeholder="AA555A0000000001" size="20" /></label>
    <label>Name <input v-model="form.name" placeholder="Barn roof" /></label>
    <button type="submit">Add gateway</button>
  </form>
  <table class="card">
    <thead><tr><th>Name</th><th>EUI</th><th>Status</th><th>Last seen</th><th></th></tr></thead>
    <tbody>
      <tr v-for="g in gateways" :key="g.eui">
        <td>{{ g.name }}</td>
        <td><code>{{ g.eui }}</code></td>
        <td>
          <span :class="['pill', online(g) ? 'succeeded' : 'expired']">{{ online(g) ? 'online' : g.lastSeen ? 'offline' : 'never seen' }}</span>
        </td>
        <td>{{ when(g.lastSeen) }}<div v-if="g.lastAddr" class="hint">from {{ g.lastAddr }}</div></td>
        <td class="actions">
          <button v-if="isAdmin && g.workspaceId === current" class="danger small" @click="remove(g)">Remove</button>
        </td>
      </tr>
      <tr v-if="!gateways.length"><td colspan="5" class="empty">No gateways yet.</td></tr>
    </tbody>
  </table>
</template>
