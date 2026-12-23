<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Branding, type Quota, type SignupSettings, type UserRow, type Workspace } from '../api'
import { when } from '../composables'
import { loadBrand } from '../brand'
import { ask } from '../dialogs'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'

const error = ref('')
const done = ref('')
const users = ref<UserRow[]>([])
const workspaces = ref<Workspace[]>([])
const signup = ref<SignupSettings>({ enabled: false, allowedDomains: [], quota: {} })
const domains = ref('')
const branding = ref<Branding>({ name: '' })
const secretsEnabled = ref(false)
const quotas = ref<Record<string, { quota: Quota; used: { devices: number; dashboards: number; flows: number; imageMB: number }; today: number }>>({})
const newUser = ref({ email: '', name: '', password: '', isAdmin: false })
const newToken = ref('')
const top = computed(() => workspaces.value.filter((w) => !w.parentId))

async function load() {
  const [u, s, ws] = await Promise.all([api.users(), api.settings(), api.listWorkspaces()])
  users.value = u
  signup.value = { ...s.signup, quota: s.signup.quota ?? {}, allowedDomains: s.signup.allowedDomains ?? [] }
  domains.value = signup.value.allowedDomains.join(', ')
  branding.value = s.branding
  secretsEnabled.value = s.secretsEnabled
  workspaces.value = ws
  const out: typeof quotas.value = {}
  for (const w of ws.filter((w) => !w.parentId)) {
    const q = await api.quota(w.id)
    out[w.id] = { quota: q.quota, used: q.used, today: q.usage[0]?.pointsIn ?? 0 }
  }
  quotas.value = out
}
async function attempt(fn: () => Promise<unknown>, ok = '') {
  error.value = ''
  done.value = ''
  try {
    await fn()
    done.value = ok
    await load()
  } catch (e) {
    error.value = (e as Error).message
  }
}

const num = (v: unknown) => (v === '' || v === null || v === undefined ? null : Number(v))
const cleanQuota = (q: Quota): Quota => ({
  maxDevices: num(q.maxDevices),
  maxDashboards: num(q.maxDashboards),
  maxFlows: num(q.maxFlows),
  maxPointsPerDay: num(q.maxPointsPerDay),
  maxImageMB: num(q.maxImageMB),
})

const addUser = () =>
  attempt(async () => {
    const u = newUser.value
    const res = await api.createUser({ email: u.email.trim(), name: u.name.trim(), password: u.password || undefined, isAdmin: u.isAdmin })
    newToken.value = res.token
    newUser.value = { email: '', name: '', password: '', isAdmin: false }
  }, 'User added.')
async function setPassword(u: UserRow) {
  const pw = await ask(`New password for ${u.email}`, { label: 'Password, at least 10 characters', type: 'password', text: 'Leave it empty to remove password sign-in.', optional: true, minlength: 10, action: 'Set password' })
  if (pw === null) return
  await attempt(() => api.setUserPassword(u.id, pw), 'Password set. Their sign-ins were ended.')
}
const toggleUser = (u: UserRow) =>
  attempt(() => api.setUserDisabled(u.id, !u.disabled), u.disabled ? 'User can sign in again.' : 'User disabled.')

const saveSignup = () =>
  attempt(
    () =>
      api.saveSignup({
        enabled: signup.value.enabled,
        requireVerification: !!signup.value.requireVerification,
        allowedDomains: domains.value.split(/[,\s]+/).filter(Boolean),
        quota: cleanQuota(signup.value.quota),
      }),
    'Sign-up settings saved.',
  )
const saveBranding = () =>
  attempt(async () => {
    await api.saveBranding(branding.value)
    await loadBrand()
  }, 'Branding saved.')
async function logoFile(ev: Event) {
  const f = (ev.target as HTMLInputElement).files?.[0]
  if (!f) return
  if (f.size > 150_000) {
    error.value = 'Logo files are at most 150 KB.'
    return
  }
  const r = new FileReader()
  r.onload = () => (branding.value.logoUrl = String(r.result))
  r.readAsDataURL(f)
}
const saveQuota = (id: string) => attempt(() => api.saveQuota(id, cleanQuota(quotas.value[id]!.quota)), 'Quota saved.')
const adding = ref(false)
const limit = (v?: number | null) => (v === null || v === undefined ? '∞' : String(v))

onMounted(() => attempt(load))
</script>

<template>
  <PageHead title="Admin">Users, limits, sign-up and the look of this server.</PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="done" class="ok">{{ done }}</p>

  <div class="section-head"><h2>Users</h2><button @click="adding = true">Add user</button></div>
  <Modal v-if="adding" title="Add a user" v-model:error="error" @close="(adding = false), (newToken = '')">
  <form class="form" @submit.prevent="addUser">
    <label>Email <input v-model="newUser.email" type="email" required /></label>
    <label>Name <input v-model="newUser.name" /></label>
    <label>Password <input v-model="newUser.password" type="password" minlength="10" placeholder="optional" autocomplete="new-password" /></label>
    <label class="check"><input v-model="newUser.isAdmin" type="checkbox" /> Install admin</label>
    <div v-if="newToken" class="notice card wide">User added. Their first API token, shown once: <code class="token">{{ newToken }}</code></div>
    <div class="modal-foot"><button type="button" class="secondary" @click="(adding = false), (newToken = '')">Close</button><button type="submit">Add user</button></div>
  </form>
  </Modal>
  <table class="card">
    <thead><tr><th>User</th><th>Sign-in</th><th>Last active</th><th></th></tr></thead>
    <tbody>
      <tr v-for="u in users" :key="u.id">
        <td>
          {{ u.email }} <span v-if="u.isAdmin" class="pill">admin</span><span v-if="u.disabled" class="pill sev-major">disabled</span>
          <div class="hint">{{ u.name }}</div>
        </td>
        <td>{{ u.hasPassword ? 'password' : 'SSO or token' }}{{ u.twoFactor ? ' + 2FA' : '' }}</td>
        <td>{{ when(u.lastSeenAt) || 'never' }}</td>
        <td class="actions">
          <button class="small" @click="setPassword(u)">Set password</button>
          <button class="small" :class="{ danger: !u.disabled }" @click="toggleUser(u)">{{ u.disabled ? 'Enable' : 'Disable' }}</button>
        </td>
      </tr>
    </tbody>
  </table>

  <h2>Quotas and usage</h2>
  <p>Limits for each top-level workspace and everything under it. Leave a box empty for no limit.</p>
  <table class="card">
    <thead><tr><th>Workspace</th><th>Devices</th><th>Dashboards</th><th>Flows</th><th>Points per day</th><th>Pictures, MB</th><th></th></tr></thead>
    <tbody>
      <tr v-for="w in top" :key="w.id">
        <template v-if="quotas[w.id]">
          <td>{{ w.name }}</td>
          <td>{{ quotas[w.id]!.used.devices }} / <input v-model="quotas[w.id]!.quota.maxDevices" type="number" min="0" class="num" :placeholder="limit(null)" /></td>
          <td>{{ quotas[w.id]!.used.dashboards }} / <input v-model="quotas[w.id]!.quota.maxDashboards" type="number" min="0" class="num" placeholder="∞" /></td>
          <td>{{ quotas[w.id]!.used.flows }} / <input v-model="quotas[w.id]!.quota.maxFlows" type="number" min="0" class="num" placeholder="∞" /></td>
          <td>{{ quotas[w.id]!.today }} / <input v-model="quotas[w.id]!.quota.maxPointsPerDay" type="number" min="0" class="num" placeholder="∞" /></td>
          <td>{{ quotas[w.id]!.used.imageMB }} / <input v-model="quotas[w.id]!.quota.maxImageMB" type="number" min="0" class="num" placeholder="∞" /></td>
          <td><button class="small" @click="saveQuota(w.id)">Save</button></td>
        </template>
      </tr>
    </tbody>
  </table>

  <h2>Self-registration</h2>
  <form class="card form" @submit.prevent="saveSignup">
    <label class="check"><input v-model="signup.enabled" type="checkbox" /> Anyone can create an account and their own workspace</label>
    <label class="check"><input v-model="signup.requireVerification" type="checkbox" /> New accounts confirm their email first (needs SIGNALSMESH_PUBLIC_URL and SMTP)</label>
    <label class="wide">Only these email domains <input v-model="domains" placeholder="example.com (blank for any)" /></label>
    <label>Devices <input v-model="signup.quota.maxDevices" type="number" min="0" class="num" placeholder="∞" /></label>
    <label>Dashboards <input v-model="signup.quota.maxDashboards" type="number" min="0" class="num" placeholder="∞" /></label>
    <label>Flows <input v-model="signup.quota.maxFlows" type="number" min="0" class="num" placeholder="∞" /></label>
    <label>Points per day <input v-model="signup.quota.maxPointsPerDay" type="number" min="0" class="num" placeholder="∞" /></label>
    <label>Pictures, MB <input v-model="signup.quota.maxImageMB" type="number" min="0" class="num" placeholder="∞" /></label>
    <button type="submit">Save</button>
    <p class="hint wide">New workspaces get these limits. Email addresses are not verified yet, so keep limits modest on a public server.</p>
  </form>

  <h2>Branding</h2>
  <form class="card form" @submit.prevent="saveBranding">
    <label>Product name <input v-model="branding.name" maxlength="60" placeholder="SignalsMesh" /></label>
    <label>Accent color <input v-model="branding.primaryColor" type="color" /></label>
    <label>Support email <input v-model="branding.supportEmail" type="email" /></label>
    <label class="wide">Logo <input type="file" accept="image/png,image/svg+xml,image/jpeg" @change="logoFile" /></label>
    <img v-if="branding.logoUrl" :src="branding.logoUrl" alt="" class="logo preview" />
    <button v-if="branding.logoUrl" type="button" class="small" @click="branding.logoUrl = ''">Remove logo</button>
    <label class="wide">Sign-in page footer <input v-model="branding.footer" maxlength="500" /></label>
    <button type="submit">Save branding</button>
    <p class="hint wide">
      To brand by domain (one install, several client portals), set <code>hosts</code> with the API: each host name gets
      its own name, logo and color.
    </p>
  </form>
  <p class="hint">Workspace secrets are {{ secretsEnabled ? 'on' : 'off (set SIGNALSMESH_SECRET_KEY on the server)' }}.</p>
</template>
