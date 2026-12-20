<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, auth } from '../api'

const router = useRouter()
const token = ref('')
const error = ref('')

async function signIn() {
  error.value = ''
  auth.set(token.value.trim())
  try {
    await api.me()
    router.push('/')
  } catch (e) {
    auth.clear()
    error.value = (e as Error).message
  }
}
</script>

<template>
  <h1>Sign in</h1>
  <p>
    Paste an API token. On a new install the first admin token is printed once in the server log.
  </p>
  <form class="card form" @submit.prevent="signIn">
    <label class="wide">API token <input v-model="token" required placeholder="smu_..." autocomplete="off" /></label>
    <button type="submit">Sign in</button>
    <p v-if="error" class="error">{{ error }}</p>
  </form>
</template>
