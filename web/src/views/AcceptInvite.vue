<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, auth } from '../api'
import { brand, logo } from '../brand'

const token = String(useRoute().params.token)
const router = useRouter()
const invite = ref<{ workspace: string; email: string; role: string; hasAccount: boolean } | null>(null)
const name = ref('')
const password = ref('')
const joined = ref(false)
const error = ref('')
const busy = ref(false)

async function run(fn: () => Promise<void>) {
  error.value = ''
  busy.value = true
  try {
    await fn()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const accept = () =>
  run(async () => {
    const res = await api.acceptInvite(token, { name: name.value.trim(), password: password.value })
    if (res.token) {
      auth.set(res.token)
      await router.replace('/')
    } else joined.value = true
  })
onMounted(() => run(async () => void (invite.value = await api.showInvite(token))))
</script>

<template>
  <div class="signin">
    <div class="signin-brand">
      <img v-if="logo" :src="logo" alt="" class="logo" />
      <h1>{{ brand.name }}</h1>
    </div>
    <div v-if="joined" class="card form stack">
      <p>You are now a member of <b>{{ invite?.workspace }}</b>.</p>
      <RouterLink class="button" to="/">Continue</RouterLink>
    </div>
    <form v-else-if="invite" class="card form stack" @submit.prevent="accept">
      <p>You are invited to join <b>{{ invite.workspace }}</b> as {{ invite.role }}, with {{ invite.email }}.</p>
      <template v-if="!invite.hasAccount">
        <label>Your name <input v-model="name" autocomplete="name" /></label>
        <label>Choose a password <input v-model="password" type="password" required minlength="10" autocomplete="new-password" /></label>
      </template>
      <button type="submit" :disabled="busy">{{ invite.hasAccount ? 'Join' : 'Create account and join' }}</button>
      <p v-if="error" class="error">{{ error }}</p>
    </form>
    <div v-else class="card form stack">
      <p v-if="error" class="error">{{ error }}</p>
      <p v-else>Opening the invitation…</p>
      <RouterLink to="/sign-in">Go to sign-in</RouterLink>
    </div>
  </div>
</template>
