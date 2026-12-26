<script setup lang="ts">
import { api, type Hold } from '../api'
import { clock } from '../approval'
import { say } from '../dialogs'

// Devices that a person keeps automatic commands off, and the way to let them back.
defineProps<{ holds: Hold[]; canEdit: boolean }>()
const emit = defineEmits<{ done: []; error: [string] }>()
async function release(h: Hold) {
  try {
    await api.release(h.deviceId)
    say(`${h.deviceName} takes automatic commands again`)
    emit('done')
  } catch (e) {
    emit('error', (e as Error).message)
  }
}
</script>

<template>
  <table v-if="holds.length" class="card holds">
    <thead><tr><th>Nothing automatic on</th><th>Until</th><th>Set by</th><th></th></tr></thead>
    <tbody>
      <tr v-for="h in holds" :key="h.deviceId">
        <td><RouterLink :to="{ path: '/devices', query: { device: h.deviceId } }">{{ h.deviceName }}</RouterLink></td>
        <td class="nowrap">{{ h.incident ? 'the incident ends' : clock(h.until) }}</td>
        <td>
          {{ h.setBy }}
          <div v-if="h.incident" class="hint">
            For <RouterLink v-if="h.incident.id" :to="`/incidents/${h.incident.id}`">incident {{ h.incident.number }}</RouterLink><template v-else>an incident of another workspace</template>
          </div>
          <div v-else-if="h.reason" class="hint">{{ h.reason }}</div>
        </td>
        <td class="actions"><button v-if="canEdit && !h.incident" type="button" class="small" @click="release(h)">End now</button></td>
      </tr>
    </tbody>
  </table>
</template>
