<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Camera, type Device } from '../api'
import { debounce, useLive } from '../live'
import { ago } from '../widgets/format'
import { current, loadWorkspaces, nameOf } from '../workspace'
import CameraPicture from '../components/CameraPicture.vue'
import DevicePanel from '../components/DevicePanel.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import ScopeTabs, { type Scope } from '../components/ScopeTabs.vue'

const route = useRoute()
const router = useRouter()
const cameras = ref<Camera[]>([])
const loading = ref(true)
const error = ref('')
async function load() {
  try {
    ;[cameras.value] = await Promise.all([api.cameras(), loadWorkspaces()])
    if (!current.value) where.value = 'all' // in no workspace: only shares
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
  loading.value = false
}
const where = ref<Scope>('here')
const inScope = ref<Device[]>([])
const devices = computed(() => cameras.value.map((c) => c.device))
const search = ref('')
const SIZE = 24
const page = ref(0)
const found = computed(() => {
  const words = search.value.toLowerCase().split(/[\s,]+/).filter(Boolean)
  const ids = new Set(inScope.value.map((d) => d.id))
  return cameras.value.filter(({ device: d }) => {
    const text = [d.name, ...Object.entries(d.labels).map(([k, v]) => `${k}=${v}`)].join(' ').toLowerCase()
    return ids.has(d.id) && words.every((w) => text.includes(w))
  })
})
const rows = computed(() => found.value.slice(page.value * SIZE, (page.value + 1) * SIZE))
const reset = () => (page.value = 0)

onMounted(load)
useLive(computed(() => rows.value.map((c) => c.device.id)), debounce(load, 1000), load)

const selected = computed(() => devices.value.find((d) => d.id === route.query.device))
const open = (d: Device) => router.push({ query: { ...route.query, device: d.id } })
const close = () => router.replace({ query: { ...route.query, device: undefined } })

const origin = location.origin
const host = location.hostname
</script>

<template>
  <PageHead title="Cameras">The newest picture of every camera. Open one to watch it live, look back, keep or delete pictures.</PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="loading" class="empty">Loading…</p>
  <template v-else-if="cameras.length">
    <div class="cameras-bar">
      <ScopeTabs v-model="where" :items="devices" @shown="(d) => ((inScope = d as Device[]), reset())" />
      <input v-model="search" type="search" placeholder="Name or label" aria-label="Find a camera" @input="reset" />
    </div>
    <div class="cameras">
      <button v-for="c in rows" :key="c.device.id" type="button" class="card camera" @click="open(c.device)">
        <CameraPicture :device="c.device.id" :image="c.latest?.id" alt="" />
        <strong>{{ c.device.name }}</strong>
        <small>{{ c.latest ? ago(c.latest.ts) : 'No pictures' }} · {{ nameOf(c.device.ownerWorkspace) || 'Shared with you' }}</small>
      </button>
    </div>
    <p v-if="!found.length" class="empty">No cameras like that here.</p>
    <Pager v-model="page" :total="found.length" :size="SIZE" />
  </template>
  <component :is="cameras.length ? 'details' : 'section'" v-if="!loading" class="card start cameras-how">
    <summary v-if="cameras.length">Connect another camera</summary>
    <h2 v-else>Connect the first camera</h2>
    <p>A camera is a device like any other. <RouterLink to="/devices">Add a device</RouterLink> for it, copy its token, then pick what fits the camera:</p>
    <ul>
      <li>
        <strong>It speaks ONVIF</strong> (most network cameras, fixed or pan-tilt-zoom). Run the edge node, <code>smedge</code>, on the same
        network and list the camera there. You can watch it live, move it if it can, and set here how often it takes a picture.
        <code>smedge discover onvif</code> finds the cameras on a network.
        <pre class="token">cameras:
  - name: gate-camera
    onvif: 192.168.1.60
    username: viewer
    password: ${GATE_CAMERA_PASSWORD}
    token: smd_...</pre>
      </li>
      <li>
        <strong>It only has a web address for its picture.</strong> List it in <code>smedge</code> with <code>url</code> instead of <code>onvif</code>. It takes pictures
        on a schedule and when you ask for one.
        <pre class="token">    url: http://192.168.1.60/snapshot.jpg</pre>
      </li>
      <li>
        <strong>It can upload pictures itself.</strong> Have it send them to this address, with the token as its password.
        <pre class="token">{{ origin }}/api/v1/device/images</pre>
      </li>
      <li>
        <strong>It runs your own program.</strong> Send the JPEG or PNG over HTTP or MQTT.
        <pre class="token">curl --data-binary @photo.jpg -H "Authorization: Device smd_..." \
  {{ origin }}/api/v1/device/images
mosquitto_pub -h {{ host }} -u smd_... -t sm/v1/images -f photo.jpg</pre>
      </li>
    </ul>
  </component>
  <DevicePanel v-if="selected" :key="selected.id" :device="selected" start="pictures" @close="close" @changed="load" />
</template>
