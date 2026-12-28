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

// ---- 通知 ----

worker.addEventListener('push', (event) => {
  // iPhone は、本文を読み取った結果を event.notification に入れて渡し、表示も自分で行う(宣言型の通知)
  const proposed = /** @type {{ notification?: Notification }} */ (event).notification;
  const n = proposed ?? event.data?.json().notification;
  if (!n) return;
  const { title, body, tag, lang, data } = n;
  if (data?.badge !== undefined) {
    event.waitUntil(Promise.resolve(navigator.setAppBadge?.(data.badge)).catch(() => {}));
  }
  if (proposed) return;
  const options = { body, tag, lang, data, icon: 'icons/icon-192.png' };
  event.waitUntil(inTurn(() => worker.registration.showNotification(title, options)));
});

// 表示している途中で一覧を取ると、Chrome はその通知を忘れ、押しても反応しなくなる。1 つずつ順に行う
let turn = Promise.resolve();
/** @param {() => Promise<void>} work */
const inTurn = (work) => {
  turn = turn.then(work, work);
  return turn;
};

// 画面から、どこまで読んだかが届く
worker.addEventListener('message', (event) => {
  if (event.data?.read) event.waitUntil(inTurn(() => tidy(event.data.read)));
});

/**
 * 読んだ発言の通知を片付ける。
 * @param {Map<number, number>} read 会話の番号と、読んだ最後の発言の番号
 */
async function tidy(read) {
  for (const n of await worker.registration.getNotifications()) {
    if (n.data?.message <= (read.get(n.data.conv) ?? Number.NEGATIVE_INFINITY)) n.close();
  }
}

worker.addEventListener('notificationclick', (event) => {
  event.notification.close();
  event.waitUntil(open(event.notification.data.navigate));
});

/**
 * 開いている画面があれば、そこで発言を開く。
 * @param {string} url
 */
async function open(url) {
  const windows = await worker.clients.matchAll({ type: 'window', includeUncontrolled: true });
  const app = windows.find((c) => new URL(c.url).pathname === scope);
  if (!app) {
    await worker.clients.openWindow(url);
    return;
  }
  app.postMessage({ open: new URL(url).hash });
  await app.focus();
}
