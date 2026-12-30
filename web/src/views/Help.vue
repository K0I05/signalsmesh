<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { groups, headings } from 'virtual:help-index'
import { search, sectionsOf } from '../help'
import HelpText from '../components/HelpText.vue'

// Every guide, the reference, and a search over all of it.
const route = useRoute()
const router = useRouter()
const pages = shallowRef<Record<string, string> | null>(null)
const failed = ref(false)
onMounted(async () => {
  try {
    pages.value = (await import('virtual:help-pages')).pages
    await nextTick()
    toHeading()
  } catch {
    failed.value = true
  }
})

const all = groups.flatMap((g) => g.pages.map((p) => ({ ...p, group: g.title })))
const titles = Object.fromEntries(all.map((p) => [p.slug, p.title]))
const slug = computed(() => String(route.params.page ?? ''))
const page = computed(() => all.find((p) => p.slug === slug.value))
const contents = computed(() => (headings[slug.value] ?? []).filter((h) => h.level < 4))
const place = computed(() => {
  const i = all.findIndex((p) => p.slug === slug.value)
  const same = (p?: (typeof all)[number]) => (p && p.group === page.value?.group ? p : undefined)
  return { before: same(all[i - 1]), after: same(all[i + 1]) }
})

const query = ref(String(route.query.q ?? ''))
watch(() => route.query.q, (q) => (query.value = String(q ?? '')))
const sections = computed(() => (pages.value ? sectionsOf(pages.value, titles) : []))
const hits = computed(() => (query.value.trim() ? search(sections.value, query.value) : []))
function look() {
  const q = query.value.trim()
  const to = { path: '/help', query: q ? { q: query.value } : {} }
  if (route.path === '/help') router.replace(to)
  else if (q) router.push(to)
}

function toHeading() {
  const id = decodeURIComponent(route.hash.slice(1))
  if (id) document.getElementById(id)?.scrollIntoView()
  else window.scrollTo(0, 0)
}
watch(() => [route.params.page, route.hash], async () => {
  await nextTick()
  toHeading()
})
const go = (topic: string) => (`/help/${topic}` === route.fullPath ? toHeading() : router.push(`/help/${topic}`))
</script>

<template>
  <div class="help" :class="{ reading: slug }">
    <header class="help-top">
      <p v-if="slug" class="page-scope"><RouterLink to="/help">Help and guides</RouterLink><template v-if="page"> · {{ page.group }}</template></p>
      <h1>{{ slug ? (page?.title ?? 'There is no such guide') : 'Help and guides' }}</h1>
      <form v-if="!slug" role="search" @submit.prevent>
        <input v-model="query" type="search" class="help-search" autofocus placeholder="What do you want to do? Such as: share devices, no data, frost" aria-label="Search the help" @input="look" />
      </form>
    </header>

    <template v-if="!slug">
      <template v-if="query.trim()">
        <p v-if="failed" class="error" role="alert">The help could not be loaded. Check the connection, then reload the page.</p>
        <p v-else-if="!pages" class="empty">Loading…</p>
        <p v-else-if="!hits.length" class="empty" role="status">Nothing found. Try fewer or other words, or look through <button type="button" class="link" @click="(query = ''), look()">all guides</button>.</p>
        <ul v-else class="help-hits">
          <li v-for="h in hits" :key="h.slug + '#' + h.id">
            <RouterLink :to="`/help/${h.slug}${h.id ? '#' + h.id : ''}`">{{ h.title }}</RouterLink>
            <small v-if="h.title !== h.page">{{ h.page }}</small>
            <p><template v-for="(s, i) in h.snippet" :key="i"><mark v-if="s.hit">{{ s.text }}</mark><template v-else>{{ s.text }}</template></template></p>
          </li>
        </ul>
      </template>
      <template v-else>
        <p class="page-about">Press <kbd>?</kbd> on any page, or the ? next to its title, for the guide about it.</p>
        <section v-for="g in groups" :key="g.title" :class="{ 'help-reference': g.title === 'Reference' }">
          <h2>{{ g.title }}</h2>
          <p v-if="g.title === 'Reference'" class="hint">Every setting, field and address, for those who set things up or write programs.</p>
          <ul class="help-cards">
            <li v-for="p in g.pages" :key="p.slug"><RouterLink :to="`/help/${p.slug}`"><strong>{{ p.title }}</strong><span v-if="p.about">{{ p.about }}</span></RouterLink></li>
          </ul>
        </section>
      </template>
    </template>

    <p v-else-if="!page">It may have been renamed. <RouterLink to="/help">Look through all guides</RouterLink>.</p>
    <div v-else class="help-page">
      <article>
        <p v-if="failed" class="error" role="alert">The help could not be loaded. Check the connection, then reload the page.</p>
        <p v-else-if="!pages" class="empty">Loading…</p>
        <HelpText v-else :html="pages[slug]!" @go="go" />
        <nav class="help-next" aria-label="Other guides">
          <RouterLink v-if="place.before" :to="`/help/${place.before.slug}`">‹ {{ place.before.title }}</RouterLink>
          <RouterLink v-if="place.after" class="push" :to="`/help/${place.after.slug}`">{{ place.after.title }} ›</RouterLink>
        </nav>
      </article>
      <nav v-if="contents.length > 1" class="help-contents" aria-label="On this page">
        <p>On this page</p>
        <ul><li v-for="h in contents" :key="h.id" :class="{ deeper: h.level > 2 }"><RouterLink :to="`/help/${slug}#${h.id}`">{{ h.text }}</RouterLink></li></ul>
      </nav>
    </div>
  </div>
</template>
