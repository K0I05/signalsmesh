<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Dashboard, type Grant } from '../api'
import { confirm, copyText } from '../dialogs'
import Modal from './Modal.vue'

// Makes and revokes public links to one dashboard. For its admins.
const props = defineProps<{ dashboard: Dashboard }>()
const emit = defineEmits<{ close: []; changed: [isPublic: boolean] }>()
const grants = ref<Grant[]>([])
const error = ref('')
const busy = ref(false)
const ends = ref('')
const since = ref('')
const live = computed(() => grants.value.filter((g) => !g.revokedAt && (!g.expiresAt || new Date(g.expiresAt) > new Date())))
const linkOf = (g: Grant) => `${location.origin}/shared/${g.linkToken}`
const day = (s?: string) => (s ? new Date(s).toLocaleDateString() : '')

async function run(f: () => Promise<unknown>) {
  error.value = ''
  busy.value = true
  try {
    await f()
    grants.value = (await api.grantsGiven(props.dashboard.ownerWorkspace)).filter((g) => g.granteeKind === 'public' && g.resourceId === props.dashboard.id)
    emit('changed', live.value.length > 0)
  } catch (e) {
    error.value = (e as Error).message
  }
  busy.value = false
}
onMounted(() => run(async () => {}))
const create = () =>
  run(async () => {
    await api.createGrant({
      ownerWorkspace: props.dashboard.ownerWorkspace,
      resourceId: props.dashboard.id,
      granteeKind: 'public',
      permissions: ['read_data'],
      dataFrom: since.value ? new Date(`${since.value}T00:00`).toISOString() : undefined,
      expiresAt: ends.value ? new Date(`${ends.value}T23:59:59`).toISOString() : undefined,
    })
    ends.value = since.value = ''
  })
const revoke = async (g: Grant) => (await confirm('Revoke this link?', { text: 'It stops working immediately.', action: 'Revoke' })) && run(() => api.revokeGrant(g.id))

const copied = ref('')
async function copy(g: Grant) {
  if (await copyText(linkOf(g))) copied.value = g.id
}
</script>

<template>
  <Modal help="dashboards#show-it-to-others" title="Public links" wide v-model:error="error" @close="emit('close')">
    <p class="hint">
      Anyone with a link sees every page of this dashboard without signing in: its notes, and the names, readings and alarms of the
      devices its tiles show, and nothing else. Controls are left out, and so are devices other workspaces share with you. While a link works,
      only admins can change the dashboard.
    </p>
    <div v-for="g in live" :key="g.id" class="publish-row">
      <a :href="linkOf(g)" target="_blank" rel="noopener">{{ linkOf(g).replace(/^https?:\/\//, '') }}</a>
      <span class="hint">{{ g.dataFrom ? `History from ${day(g.dataFrom)}` : 'All history' }}, {{ g.expiresAt ? `works until ${day(g.expiresAt)}` : 'no end date' }}</span>
      <span class="actions">
        <button class="small" @click="copy(g)">{{ copied === g.id ? 'Copied' : 'Copy link' }}</button>
        <button class="danger small" :disabled="busy" @click="revoke(g)">Revoke</button>
      </span>
    </div>
    <form class="publish-new" @submit.prevent="create">
      <label>History from <input v-model="since" type="date" /></label>
      <label>Ends <input v-model="ends" type="date" /></label>
      <button :disabled="busy">Create public link</button>
    </form>
  </Modal>
</template>
