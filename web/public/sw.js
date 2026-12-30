// SignalsMesh service worker: makes the web app installable and quick to
// open. It caches only the app itself (HTML shell, built assets, icons).
// API responses are never cached, so data is always live and nothing
// private is kept on the device.
const SHELL = 'sm-shell-v2'
const ASSETS = 'sm-assets-v1'
const MAX_ASSETS = 80

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(SHELL).then((c) => c.addAll(['/', '/icons/icon-192.png'])).then(() => self.skipWaiting()))
})

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== SHELL && k !== ASSETS).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  )
})

async function trim() {
  const c = await caches.open(ASSETS)
  const keys = await c.keys()
  for (const k of keys.slice(0, Math.max(0, keys.length - MAX_ASSETS))) await c.delete(k)
}

self.addEventListener('fetch', (e) => {
  const req = e.request
  const url = new URL(req.url)
  if (req.method !== 'GET' || url.origin !== self.location.origin) return
  if (url.pathname.startsWith('/api/') || url.pathname === '/healthz' || url.pathname === '/manifest.webmanifest') return
  // Pictures of the help are many, and would push the app itself out of the cache.
  if (url.pathname.startsWith('/assets/help/')) return

  if (url.pathname.startsWith('/assets/') || url.pathname.startsWith('/icons/')) {
    // Hashed file names never change: serve from cache, fetch once.
    e.respondWith(
      caches.match(req).then(
        (hit) =>
          hit ||
          fetch(req).then((res) => {
            if (res.ok) {
              const copy = res.clone()
              caches.open(ASSETS).then((c) => c.put(req, copy)).then(trim)
            }
            return res
          }),
      ),
    )
    return
  }

  if (req.mode === 'navigate') {
    // Always try the network for the page so updates arrive; fall back to
    // the cached shell when offline.
    e.respondWith(
      fetch(req)
        .then((res) => {
          if (res.ok) {
            const copy = res.clone()
            caches.open(SHELL).then((c) => c.put('/', copy))
          }
          return res
        })
        .catch(() => caches.match('/')),
    )
  }
})
