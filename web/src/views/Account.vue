<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import QRCode from 'qrcode'
import { api, type TokenRow } from '../api'
import { when } from '../composables'
import { confirm, copyText } from '../dialogs'
import { ago } from '../widgets/format'
import PageHead from '../components/PageHead.vue'
import { theme, THEMES } from '../theme'

const acct = ref<{ hasPassword: boolean; twoFactor: boolean; recoveryCodesLeft: number } | null>(null)
const error = ref('')
const done = ref('')
const pw = ref({ current: '', next: '' })
const setup = ref<{ secret: string; url: string; qr: string } | null>(null)
const code = ref('')
const recovery = ref<string[]>([])
const disable = ref({ code: '', password: '' })
const newToken = ref('')
const tokenName = ref('')
const tokenDays = ref(365)
const endsSoon = (t: TokenRow) => !!t.expiresAt && Date.parse(t.expiresAt) - Date.now() < 14 * 86400_000

const tokens = ref<TokenRow[]>([])
const apiTokens = computed(() => tokens.value.filter((t) => t.kind === 'api'))
const sessions = computed(() => tokens.value.filter((t) => t.kind === 'session'))

async function load() {
  ;[acct.value, tokens.value] = await Promise.all([api.account(), api.tokens()])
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

const changePassword = () =>
  attempt(async () => {
    await api.changePassword(pw.value.current, pw.value.next)
    pw.value = { current: '', next: '' }
  }, 'Password saved. Your other sign-ins were ended.')

const startSetup = () =>
  attempt(async () => {
    const s = await api.totpSetup()
    setup.value = { ...s, qr: await QRCode.toString(s.url, { type: 'svg', margin: 1, width: 200 }) }
  })

const enable = () =>
  attempt(async () => {
    recovery.value = (await api.totpEnable(code.value.trim())).recoveryCodes
    setup.value = null
    code.value = ''
  }, 'Two-factor sign-in is on.')

const turnOff = () =>
  attempt(async () => {
    await api.totpDisable({ code: disable.value.code.trim() || undefined, password: disable.value.password || undefined })
    disable.value = { code: '', password: '' }
    recovery.value = []
  }, 'Two-factor sign-in is off.')

const regenerate = () =>
  attempt(async () => {
    recovery.value = (await api.newRecoveryCodes()).recoveryCodes
  }, 'New recovery codes made. The old ones no longer work.')

const makeToken = () =>
  attempt(async () => {
    newToken.value = (await api.createToken(tokenName.value.trim() || 'token', tokenDays.value)).token
    tokenName.value = ''
  })

async function revoke(t: TokenRow) {
  const token = t.kind === 'api'
  const text = token ? 'Whatever uses it stops working at once.' : 'That browser has to sign in again.'
  if (!(await confirm(token ? `Revoke the token ${t.name || 'without a name'}?` : 'End this sign-in?', { text, action: token ? 'Revoke' : 'End' }))) return
  await attempt(() => api.revokeToken(t.id), token ? 'Token revoked.' : 'Sign-in ended.')
}

onMounted(() => attempt(load))
</script>

<template>
  <PageHead title="Your account" />
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="done" class="ok">{{ done }}</p>

  <h2>Appearance</h2>
  <div class="card detail">
    <div class="segmented" role="group" aria-label="Theme">
      <button v-for="t in THEMES" :key="t.id" type="button" :aria-pressed="theme === t.id" @click="theme = t.id">{{ t.name }}</button>
    </div>
    <p class="hint">Saved in this browser only.</p>
  </div>

  <h2>Password</h2>
  <form class="card form" @submit.prevent="changePassword">
    <label v-if="acct?.hasPassword">Current password <input v-model="pw.current" type="password" required autocomplete="current-password" /></label>
    <label>New password <input v-model="pw.next" type="password" required minlength="10" autocomplete="new-password" /></label>
    <button type="submit">{{ acct?.hasPassword ? 'Change password' : 'Set a password' }}</button>
    <p class="hint wide">At least 10 characters. A few words make a strong, memorable passphrase.</p>
  </form>

  <h2>Two-factor sign-in</h2>
  <div class="card detail">
    <template v-if="acct?.twoFactor">
      <p>
        On. Sign-in asks for a code from your authenticator app. {{ acct.recoveryCodesLeft }} recovery code(s) left.
      </p>
      <div class="actions">
        <button class="small" @click="regenerate">New recovery codes</button>
      </div>
      <form class="form" @submit.prevent="turnOff">
        <label>Current code <input v-model="disable.code" inputmode="numeric" autocomplete="one-time-code" /></label>
        <label>or password <input v-model="disable.password" type="password" autocomplete="current-password" /></label>
        <button class="danger small" type="submit">Turn off</button>
      </form>
    </template>
    <template v-else-if="setup">
      <p>Scan this with an authenticator app (such as Aegis, 2FAS, Google Authenticator or 1Password), then enter the code it shows.</p>
      <div class="qr" v-html="setup.qr"></div>
      <p class="hint">Can't scan? Enter this key: <code>{{ setup.secret }}</code></p>
      <form class="form" @submit.prevent="enable">
        <label>Code <input v-model="code" required inputmode="numeric" autocomplete="one-time-code" /></label>
        <button type="submit">Turn on</button>
      </form>
    </template>
    <template v-else>
      <p>Off. Add a second step to sign-in with an authenticator app.</p>
      <button @click="startSetup">Set up</button>
    </template>
    <div v-if="recovery.length" class="notice card">
      <strong>Save these recovery codes now.</strong> Each works once if you lose your phone. They are not shown again.
      <pre class="token">{{ recovery.join('\n') }}</pre>
    </div>
  </div>

  <h2>Where you are signed in</h2>
  <table class="card">
    <thead><tr><th>Signed in</th><th>Last used</th><th class="opt">Ends</th><th></th></tr></thead>
    <tbody>
      <tr v-for="t in sessions" :key="t.id">
        <td>{{ when(t.createdAt) }} <span v-if="t.current" class="pill">this browser</span></td>
        <td :title="when(t.lastUsedAt ?? '')">{{ ago(t.lastUsedAt ?? '') || 'never' }}</td>
        <td class="opt">{{ when(t.expiresAt ?? '') }}</td>
        <td><button v-if="!t.current" class="danger small" @click="revoke(t)">End</button></td>
      </tr>
      <tr v-if="!sessions.length"><td colspan="4" class="empty">Nowhere with a password. You are using an API token.</td></tr>
    </tbody>
  </table>

  <h2>API tokens</h2>
  <form class="card form" @submit.prevent="makeToken">
    <label class="wide">Name <input v-model="tokenName" placeholder="CI pipeline" /></label>
    <label>Lasts
      <select v-model.number="tokenDays">
        <option :value="30">30 days</option>
        <option :value="90">90 days</option>
        <option :value="365">1 year</option>
        <option :value="0">Until revoked</option>
      </select>
    </label>
    <button type="submit">Create token</button>
    <p class="hint wide">For smctl, scripts and GitOps. Tokens act as you. Make a new one before the old one ends, or what uses it stops.</p>
    <div v-if="newToken" class="notice card wide">
      Copy it now, it is not shown again: <code class="token">{{ newToken }}</code>
      <button type="button" class="small" @click="copyText(newToken)">Copy</button>
    </div>
  </form>
  <table class="card">
    <thead><tr><th>Name</th><th>Last used</th><th class="opt">Created</th><th>Ends</th><th></th></tr></thead>
    <tbody>
      <tr v-for="t in apiTokens" :key="t.id">
        <td>{{ t.name || 'no name' }} <span v-if="t.current" class="pill">in use here</span></td>
        <td :title="when(t.lastUsedAt ?? '')">{{ ago(t.lastUsedAt ?? '') || 'never' }}</td>
        <td class="opt">{{ when(t.createdAt) }}</td>
        <td><template v-if="t.expiresAt">{{ when(t.expiresAt) }} <span v-if="endsSoon(t)" class="pill failed">ends soon</span></template><template v-else>when revoked</template></td>
        <td><button class="danger small" @click="revoke(t)">Revoke</button></td>
      </tr>
      <tr v-if="!apiTokens.length"><td colspan="5" class="empty">No tokens.</td></tr>
    </tbody>
  </table>
</template>
