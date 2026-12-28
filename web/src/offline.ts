// 前回の内容を端末に残し、通信できなくても読めるようにする。開いてすぐに出せるので、普段の起動も速くなる
import { effect } from '@preact/signals';
import { loggedOut } from './api';
import { forgetAll } from './device';
import * as store from './store';

const table = 'saved';
const patience = 1_500; // 端末の保存が固まっていても、画面は出す
const saveDelay = 2_000;

let db: IDBDatabase | null = null;
const dirty = new Set<number>(); // 保存していない変更がある会話
let timer = 0;

const finished = <T>(request: IDBRequest<T>) =>
  new Promise<T>((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });

const open = () => {
  // 同じドメインで 2 つ動かしても混ざらないように、公開パスごとに分ける
  const request = indexedDB.open(`webirc:${location.pathname}`, 1);
  request.onupgradeneeded = () => request.result.createObjectStore(table);
  return finished(request);
};

async function read(late: () => boolean): Promise<void> {
  db = await open();
  const saved = db.transaction(table).objectStore(table);
  const [state, keys, logs] = await Promise.all([
    finished(saved.get('state')),
    finished(saved.getAllKeys(IDBKeyRange.bound(0, Number.POSITIVE_INFINITY))),
    finished(saved.getAll(IDBKeyRange.bound(0, Number.POSITIVE_INFINITY))),
  ]);
  if (state && !late()) store.restore({ state, logs: keys.map((id, i) => [id as number, logs[i]]) });
}

/** 前回の内容を戻す。その後の変化は、少しずつ保存する */
export async function start(): Promise<void> {
  let late = false;
  const limit = new Promise<void>((resolve) => {
    setTimeout(() => {
      late = true;
      resolve();
    }, patience);
  });
  // 保存を禁じられていても、使い続けられる
  await Promise.race([read(() => late).catch(() => {}), limit]);
  store.onChange((id) => {
    if (id) dirty.add(id);
    timer ||= setTimeout(save, saveDelay);
  });
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') save();
  });
  effect(() => {
    if (loggedOut.value) forget();
  });
}

function save(): void {
  clearTimeout(timer);
  timer = 0;
  if (!db || loggedOut.peek()) return;
  const saved = db.transaction(table, 'readwrite').objectStore(table);
  // 会話の発言と「どこまで受け取ったか」がずれないように、1 回でまとめて書く
  saved.put(store.snapshot(), 'state');
  for (const id of dirty) {
    const log = store.conversations.peek().has(id) && store.logToSave(id);
    if (log) saved.put(log, id);
    else saved.delete(id);
  }
  dirty.clear();
}

/** ログアウトしたか、ほかの端末からログアウトさせられた。この端末に残したものを消す */
async function forget(): Promise<void> {
  forgetAll();
  if (db) await finished(db.transaction(table, 'readwrite').objectStore(table).clear()).catch(() => {});
  if (store.conversations.peek().size) location.replace(location.pathname); // 画面に残っている分も消す
}
