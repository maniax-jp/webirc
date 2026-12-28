// @ts-check
// Service Worker。画面の部品を端末に置いて、通信できなくても開けるようにする。
// % で囲んだところは、サーバが配るときに埋める(internal/web/files.go)
const worker = /** @type {ServiceWorkerGlobalScope} */ (/** @type {unknown} */ (globalThis));

const scope = new URL(worker.registration.scope).pathname;
const prefix = `webirc:${scope}:`; // 同じドメインで 2 つ動かしても、互いの部品を消さないようにする
const cacheName = `${prefix}%VERSION%`;
/** @type {string[]} */
const files = JSON.parse('%FILES%');

worker.addEventListener('install', (event) => event.waitUntil(prepare()));
worker.addEventListener('activate', (event) => event.waitUntil(takeOver()));

async function prepare() {
  const cache = await caches.open(cacheName);
  await cache.addAll(files.map((name) => new Request(name, { cache: 'reload' })));
  await worker.skipWaiting();
}

async function takeOver() {
  for (const name of await caches.keys()) {
    if (name.startsWith(prefix) && name !== cacheName) await caches.delete(name);
  }
  await worker.clients.claim();
}

worker.addEventListener('fetch', (event) => {
  const { origin, pathname } = new URL(event.request.url);
  if (event.request.method !== 'GET' || origin !== location.origin || !pathname.startsWith(scope)) return;
  const name = pathname.slice(scope.length) || './';
  if (files.includes(name)) event.respondWith(serve(event.request, name)); // API は、そのまま通す
});

/**
 * @param {Request} request
 * @param {string} name
 */
async function serve(request, name) {
  const cache = await caches.open(cacheName);
  return (await cache.match(name)) ?? fetch(request);
}
