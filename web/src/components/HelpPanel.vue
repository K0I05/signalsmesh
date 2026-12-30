<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { closeHelp, helpAt, sectionOf } from '../help'
import HelpText from './HelpText.vue'

// The part of a guide that is about the page or the dialog behind it.
const router = useRouter()
const el = ref<HTMLDialogElement | null>(null)
const body = ref<HTMLElement | null>(null)
const before = ref<string[]>([])
const failed = ref(false)
const book = shallowRef<{ pages: Record<string, string>; titles: Record<string, string> } | null>(null)
const docked = helpAt.value!.docked
onMounted(async () => {
  if (docked) el.value!.show()
  else el.value!.showModal()
  try {
    const [{ pages }, { groups }] = await Promise.all([import('virtual:help-pages'), import('virtual:help-index')])
    book.value = { pages, titles: Object.fromEntries(groups.flatMap((g) => g.pages.map((p) => [p.slug, p.title]))) }
  } catch {
    failed.value = true
  }
})
onBeforeUnmount(() => el.value?.close())

const at = computed(() => helpAt.value?.topic ?? '')
const slug = computed(() => at.value.split('#')[0]!)
const id = computed(() => at.value.split('#')[1] ?? '')
const html = computed(() => {
  const page = book.value?.pages[slug.value]
  return page && id.value ? sectionOf(page, id.value) : page
})
// Following a link inside keeps the way back; a new page starts afresh.
let following = false
watch(at, async (_, old) => {
  if (!following) before.value = []
  else if (old) before.value.push(old)
  following = false
  await nextTick()
  body.value?.scrollTo(0, 0)
})
function go(topic: string) {
  if (!topic) return full('/help')
  if (topic === at.value) return
  following = true
  openIn(topic)
}
function back() {
  const to = before.value.pop()
  if (!to) return
  const rest = [...before.value]
  openIn(to)
  nextTick(() => (before.value = rest))
}
const openIn = (topic: string) => (helpAt.value = { topic, docked })
const link = computed(() => `/help/${at.value}`)
function full(to = link.value) {
  // Over a dialog, a new tab keeps what was typed there.
  if (!docked) window.open(to, '_blank', 'noopener')
  else router.push(to)
}
</script>

<template>
  <dialog ref="el" class="help-panel" :class="{ docked }" aria-label="Help" @cancel.prevent="closeHelp()" @keydown.esc.prevent.stop="closeHelp()">
    <header class="modal-head">
      <button v-if="before.length" type="button" class="modal-x" aria-label="Back" title="Back" @click="back">‹</button>
      <h2>{{ book?.titles[slug] ?? 'Help' }}</h2>
      <button type="button" class="modal-x" aria-label="Close" title="Close (Esc)" @click="closeHelp()">×</button>
    </header>
    <div ref="body" class="modal-body">
      <HelpText v-if="html" :html="html" @go="go" />
      <p v-else class="empty">{{ failed ? 'The help could not be loaded. Check the connection, then reload the page.' : 'Loading…' }}</p>
    </div>
    <footer class="help-foot">
      <a :href="link" :target="docked ? undefined : '_blank'" @click.exact.prevent="full()">{{ id ? 'Read the whole guide' : 'Open as a page' }}</a>
      <a href="/help" :target="docked ? undefined : '_blank'" @click.exact.prevent="full('/help')">All guides</a>
    </footer>
  </dialog>
</template>
