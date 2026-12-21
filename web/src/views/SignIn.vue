<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, auth } from '../api'
import { brand, logo } from '../brand'

const route = useRoute()
const router = useRouter()
const mode = ref<'password' | 'code' | 'signup' | 'token' | 'sent'>('password')
const unverified = ref(false)
const notice = ref('')
const email = ref('')
const password = ref('')
const code = ref('')
const challenge = ref('')
const name = ref('')
const workspace = ref('')
const token = ref('')
const error = ref('')
const busy = ref(false)
const providers = ref<{ id: string; name: string }[]>([])
const signupOpen = ref(false)

const next = () => {
  const n = String(route.query.next ?? '/')
  return n.startsWith('/') && !n.startsWith('//') ? n : '/'
}

async function finish(t: string) {
  auth.set(t)
  await router.replace(next())
}

async function run(fn: () => Promise<void>) {
  error.value = ''
  notice.value = ''
  unverified.value = false
  busy.value = true
  try {
    await fn()
  } catch (e) {
    error.value = (e as Error).message
    unverified.value = error.value.startsWith('confirm your email')
  } finally {
    busy.value = false
  }
}

const signIn = () =>
  run(async () => {
    const res = await api.login(email.value.trim(), password.value)
    if ('token' in res) return finish(res.token)
    challenge.value = res.challenge
    mode.value = 'code'
  })

const verify = () =>
  run(async () => {
    const res = await api.loginVerify(challenge.value, code.value.trim())
    await finish(res.token)
  })

const register = () =>
  run(async () => {
    const res = await api.signup({ email: email.value.trim(), name: name.value.trim(), password: password.value, workspace: workspace.value.trim() })
    if (res.token) return finish(res.token)
    mode.value = 'sent'
  })

const resend = () =>
  run(async () => {
    await api.resendVerification(email.value.trim())
    notice.value = 'If that account is waiting for confirmation, a new link is on its way.'
  })

const withToken = () =>
  run(async () => {
    auth.set(token.value.trim())
    try {
      await api.me()
    } catch (e) {
      auth.clear()
      throw e
    }
    await router.replace(next())
  })

function sso(id: string) {
  window.location.href = `/api/v1/auth/oidc/${encodeURIComponent(id)}/start?returnTo=${encodeURIComponent(next())}`
}

onMounted(async () => {
  if (route.query.error) error.value = String(route.query.error)
  const verifyToken = route.query.verify
  if (typeof verifyToken === 'string' && verifyToken) {
    await run(async () => {
      const res = await api.verifyEmail(verifyToken)
      if (res.token) return finish(res.token)
      notice.value = 'Email confirmed. Sign in to continue.'
    })
  }
  const ssoCode = route.query.sso
  if (typeof ssoCode === 'string' && ssoCode) {
    await run(async () => finish((await api.ssoExchange(ssoCode)).token))
    return
  }
  try {
    const p = await api.providers()
    providers.value = p.providers
    signupOpen.value = p.signup
  } catch {
    /* sign-in with a password still works */
  }
})
</script>

<template>
  <div class="signin">
    <div class="signin-brand">
      <img v-if="brand.logoUrl" :src="brand.logoUrl" alt="" class="logo" />
      <img v-else-if="logo" src="/logo.svg" alt="" class="logo" />
      <h1>{{ brand.name }}</h1>
    </div>

    <form v-if="mode === 'password'" class="card form stack" @submit.prevent="signIn">
      <label>Email <input v-model="email" type="email" required autocomplete="username" /></label>
      <label>Password <input v-model="password" type="password" required autocomplete="current-password" /></label>
      <button type="submit" :disabled="busy">Sign in</button>
      <template v-if="providers.length">
        <div class="or">or</div>
        <button v-for="p in providers" :key="p.id" type="button" class="secondary" @click="sso(p.id)">
          Continue with {{ p.name }}
        </button>
      </template>
      <p v-if="error" class="error">{{ error }}</p>
      <p v-if="notice" class="hint">{{ notice }}</p>
      <button v-if="unverified" type="button" class="link" :disabled="busy" @click="resend">Send the confirmation link again</button>
      <div class="signin-links">
        <button v-if="signupOpen" type="button" class="link" @click="mode = 'signup'">Create an account</button>
        <button type="button" class="link" @click="mode = 'token'">Use an API token</button>
      </div>
    </form>

    <form v-else-if="mode === 'code'" class="card form stack" @submit.prevent="verify">
      <p>Enter the 6-digit code from your authenticator app, or one of your recovery codes.</p>
      <label>Code <input v-model="code" required autocomplete="one-time-code" inputmode="numeric" autofocus /></label>
      <button type="submit" :disabled="busy">Verify</button>
      <p v-if="error" class="error">{{ error }}</p>
      <button type="button" class="link" @click="mode = 'password'; code = ''">Start again</button>
    </form>

    <form v-else-if="mode === 'signup'" class="card form stack" @submit.prevent="register">
      <label>Your name <input v-model="name" autocomplete="name" /></label>
      <label>Email <input v-model="email" type="email" required autocomplete="username" /></label>
      <label>Password <input v-model="password" type="password" required minlength="10" autocomplete="new-password" /></label>
      <label>Organization or site name <input v-model="workspace" required placeholder="Acme Farms" /></label>
      <p class="hint">You get your own workspace, where you can add devices, dashboards and teammates.</p>
      <button type="submit" :disabled="busy">Create account</button>
      <p v-if="error" class="error">{{ error }}</p>
      <button type="button" class="link" @click="mode = 'password'">I already have an account</button>
    </form>

    <div v-else-if="mode === 'sent'" class="card form stack">
      <p>Check your inbox at <b>{{ email }}</b> and open the link to finish creating your account.</p>
      <p v-if="notice" class="hint">{{ notice }}</p>
      <p v-if="error" class="error">{{ error }}</p>
      <button type="button" class="secondary" :disabled="busy" @click="resend">Send the link again</button>
      <button type="button" class="link" @click="mode = 'password'">Back to sign-in</button>
    </div>

    <form v-else class="card form stack" @submit.prevent="withToken">
      <p class="hint">Paste an API token. On a new install the first admin token is printed once in the server log.</p>
      <label>API token <input v-model="token" required placeholder="smu_..." autocomplete="off" /></label>
      <button type="submit" :disabled="busy">Sign in</button>
      <p v-if="error" class="error">{{ error }}</p>
      <button type="button" class="link" @click="mode = 'password'">Sign in with email instead</button>
    </form>
    <p v-if="brand.footer" class="hint footer">{{ brand.footer }}</p>
  </div>
</template>
