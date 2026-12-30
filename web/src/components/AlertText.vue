<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { WeatherAlert } from '../api'
import { when } from '../composables'
import { stop } from '../road'
import { LEVELS, spell, wordsOf } from '../weather'

// What an official alert says, in the words of its issuer.
const props = defineProps<{ alert: WeatherAlert; language?: string }>()
const NAMES: Record<string, string> = { en: 'English', fr: 'Français' }
const language = ref(props.language ?? 'en')
watch(() => props.language, (l) => l && (language.value = l))
const w = computed(() => wordsOf(props.alert, language.value))
const languages = computed(() => Object.keys(props.alert.words).sort())
</script>

<template>
  <p v-if="alert.gone" class="w-caution">This alert is over, or a newer one took its place.</p>
  <p class="wx-head">
    <span class="pill" :class="`wx-pill-${alert.level}`">{{ LEVELS[alert.level] }}</span>
    <strong>{{ w.issuer }}</strong>
    <span v-if="w.severity">calls it {{ w.severity }}</span>
    <span v-if="languages.length > 1" class="segmented" role="group" aria-label="Language">
      <button v-for="l in languages" :key="l" type="button" :aria-pressed="l === language" @click="language = l">{{ NAMES[l] ?? l }}</button>
    </span>
  </p>
  <p class="hint">{{ stop(`In force ${spell(alert)}`) }} {{ stop(`Issued ${when(alert.sent)}`) }}</p>
  <p class="wx-where">{{ w.area }}</p>
  <div class="wx-text" :lang="language">
    <p v-if="w.headline"><strong>{{ w.headline }}</strong></p>
    <p>{{ w.text }}</p>
    <p v-if="w.instruction">{{ w.instruction }}</p>
  </div>
  <p v-if="alert.url" class="hint">These are the words of the issuer. <a :href="alert.url" target="_blank" rel="noopener">All its alerts</a></p>
</template>
