<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Invite, type Member, type Workspace } from '../api'
import { confirm } from '../dialogs'
import Modal from './Modal.vue'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ close: []; left: [] }>()

const members = ref<Member[]>([])
const invites = ref<Invite[]>([])
const myId = ref('')
const email = ref('')
const role = ref('viewer')
const link = ref('')
const notice = ref('')
const error = ref('')
const busy = ref(false)

const isAdmin = computed(() => ['owner', 'admin'].includes(props.workspace.role ?? ''))
const isOwner = computed(() => props.workspace.role === 'owner')
const roles = computed(() => (isOwner.value ? ['viewer', 'editor', 'admin', 'owner'] : ['viewer', 'editor', 'admin']))
const mayChange = (m: Member) => isAdmin.value && (m.role !== 'owner' || isOwner.value)

async function load() {
  members.value = await api.members(props.workspace.id)
  invites.value = isAdmin.value ? await api.invites(props.workspace.id) : []
}
async function run(fn: () => Promise<void>) {
  error.value = notice.value = link.value = ''
  busy.value = true
  try {
    await fn()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

const send = (to: string, as: string) =>
  run(async () => {
    const res = await api.invite(props.workspace.id, to, as)
    if (res.member) notice.value = `${to} already has an account and is now a member.`
    else if (res.token) link.value = `${location.origin}/invite/${res.token}`
    else notice.value = `An invitation is on its way to ${to}.`
    email.value = ''
    await load()
  })
const setRole = (m: Member, e: Event) =>
  run(async () => {
    try {
      await api.setMember(props.workspace.id, m.email, (e.target as HTMLSelectElement).value)
    } finally {
      await load()
      ;(e.target as HTMLSelectElement).value = members.value.find((x) => x.userId === m.userId)?.role ?? m.role
    }
  })
async function remove(m: Member) {
  const me = m.userId === myId.value
  if (!(await confirm(me ? `Leave ${props.workspace.name}?` : `Remove ${m.email} from ${props.workspace.name}?`, { action: me ? 'Leave' : 'Remove' }))) return
  run(async () => {
    await api.removeMember(props.workspace.id, m.userId)
    if (me) emit('left')
    else await load()
  })
}
const withdraw = (i: Invite) =>
  run(async () => {
    await api.deleteInvite(props.workspace.id, i.id)
    await load()
  })

onMounted(() =>
  run(async () => {
    myId.value = (await api.me()).user.id
    await load()
  }),
)
</script>

<template>
  <Modal help="sharing#people-and-what-they-may-do" :title="`Members of ${workspace.name}`" side v-model:error="error" @close="emit('close')">
    <p v-if="workspace.parentId" class="hint">People with a role on a parent workspace also have it here, and are not listed.</p>
    <form v-if="isAdmin" class="form" @submit.prevent="send(email.trim(), role)">
      <label class="wide">Email <input v-model="email" type="email" required placeholder="name@example.com" /></label>
      <label>
        Role
        <select v-model="role"><option v-for="r in roles" :key="r">{{ r }}</option></select>
      </label>
      <button type="submit" :disabled="busy || !email">Add or invite</button>
    </form>
    <p v-if="notice" class="ok">{{ notice }}</p>
    <div v-if="link" class="card notice">
      This server cannot send email, so pass this link on yourself. It works for 7 days and is not shown again.
      <code class="token">{{ link }}</code>
    </div>

    <table>
      <thead><tr><th>Person</th><th>Role</th><th></th></tr></thead>
      <tbody>
        <tr v-for="m in members" :key="m.userId">
          <td>{{ m.email }}</td>
          <td>
            <select v-if="mayChange(m)" :value="m.role" :disabled="busy" :aria-label="'Role of ' + m.email" @change="setRole(m, $event)">
              <option v-for="r in roles" :key="r">{{ r }}</option>
            </select>
            <template v-else>{{ m.role }}</template>
          </td>
          <td>
            <button v-if="mayChange(m) || m.userId === myId" class="danger small" :disabled="busy" @click="remove(m)">
              {{ m.userId === myId ? 'Leave' : 'Remove' }}
            </button>
          </td>
        </tr>
        <tr v-for="i in invites" :key="i.id">
          <td>{{ i.email }} <span class="pill">invited</span></td>
          <td>{{ i.role }}</td>
          <td class="actions">
            <button class="small" :disabled="busy" @click="send(i.email, i.role)">Invite again</button>
            <button class="danger small" :disabled="busy" @click="withdraw(i)">Withdraw</button>
          </td>
        </tr>
        <tr v-if="!members.length && !invites.length"><td colspan="3" class="empty">No direct members.</td></tr>
      </tbody>
    </table>
  </Modal>
</template>
