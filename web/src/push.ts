// この端末の通知と、アイコンの数字
import { computed, effect, signal } from '@preact/signals';
import { call, live, Refused, reasonOf } from './api';
import { recall, remember } from './device';
import { go, openConv, parse } from './router';
import { badge, conversations } from './store';

export type Status =
  | 'install' // iPhone の Safari で開いている。ホーム画面に追加すれば使える
  | 'unsupported'
  | 'denied' // 端末の設定で禁じられている
  | 'off'
  | 'on';

export const status = signal<Status>('off');

/** 登録し直せなかった理由。届かないおそれがあるので、設定の画面に出す */
export const trouble = signal('');

const iPhone = /iPhone|iPad/.test(navigator.userAgent);
const installed = matchMedia('(display-mode: standalone)').matches;

/** 通知を使えない理由。使えるなら null */
function obstacle(): Status | null {
  if (!('PushManager' in window && 'Notification' in window && 'serviceWorker' in navigator)) {
    return iPhone && !installed ? 'install' : 'unsupported';
  }
  return Notification.permission === 'denied' ? 'denied' : null;
}

/** 通知を受け取り始める。許可を求めるので、ボタンを押したときに呼ぶ */
export async function enable(): Promise<void> {
  const permission = await Notification.requestPermission();
  if (permission !== 'granted') {
    status.value = permission === 'denied' ? 'denied' : 'off';
    return;
  }
  await register();
  registered = true;
  remember('push', true);
  status.value = 'on';
}

export async function disable(): Promise<void> {
  await call('DELETE', 'push/subscription');
  remember('push', undefined);
  status.value = 'off';
  try {
    const registration = await navigator.serviceWorker.getRegistration();
    await (await registration?.pushManager.getSubscription())?.unsubscribe();
  } catch {
    // サーバの登録は消したので、もう届かない
  }
}

let registered = false; // 起動してから、登録を伝えたか

const patience = 20_000; // 端末の返事を、これだけ待つ。返事が来ないまま終わらないことがある

async function register(): Promise<void> {
  const { key } = await call<{ key: string }>('GET', 'push/key');
  const late = Promise.withResolvers<never>();
  const timer = setTimeout(() => late.reject(new Error('端末から返事がありません')), patience);
  let subscription: PushSubscription;
  try {
    subscription = await Promise.race([subscribe(key), late.promise]);
  } catch (e) {
    throw new Refused(0, `通知を登録できませんでした(${(e as Error).message})`);
  } finally {
    clearTimeout(timer);
  }
  const { endpoint, keys } = subscription.toJSON();
  await call('PUT', 'push/subscription', { endpoint, keys, url: location.origin + location.pathname });
}

/** 端末に登録する。登録してあれば、それを使う */
async function subscribe(key: string): Promise<PushSubscription> {
  const { pushManager } = await navigator.serviceWorker.ready;
  const current = await pushManager.getSubscription();
  if (current && encode(current.options.applicationServerKey) === key) return current;
  await current?.unsubscribe(); // サーバの鍵が変わったので、前の登録では届かない
  return pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
}

/** 鍵を、サーバが使う形(base64url)にする */
const encode = (key: ArrayBuffer | null) =>
  btoa(String.fromCharCode(...new Uint8Array(key ?? [])))
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replaceAll('=', '');

export function start(): void {
  status.value = obstacle() ?? (recall('push', false) ? 'on' : 'off');
  effect(() => {
    // 登録は、端末の都合で消えたり変わったりする。起動のたびに、サーバに伝え直す
    if (!live.value || registered || status.value !== 'on') return;
    registered = true;
    register().then(
      () => {
        trouble.value = '';
      },
      (e) => {
        registered = false; // 次につながったときに、やり直す
        trouble.value = reasonOf(e);
        if (Notification.permission !== 'granted') status.value = obstacle() ?? 'off';
      },
    );
  });

  // 通知を押したら、その発言を開く
  navigator.serviceWorker?.addEventListener('message', (e) => {
    if (typeof e.data?.open !== 'string') return;
    const to = parse(e.data.open);
    go(e.data.open || '#/', 'id' in to && to.id === openConv.value); // 同じ会話を、履歴に重ねない
  });

  effect(() => {
    if (live.value) navigator.setAppBadge?.(badge.value).catch(() => {}); // 0 なら消える
  });
  // どこかの会話を読み進めたら、その分の通知を片付ける
  const progress = computed(() => {
    let sum = 0;
    for (const c of conversations.value.values()) sum += c.readId;
    return sum;
  });
  let timer = 0;
  effect(() => {
    if (!live.value || !progress.value) return;
    clearTimeout(timer);
    timer = setTimeout(tidy, 500);
  });
}

/** 読んだ発言の通知の片付けを、Service Worker に頼む */
async function tidy(): Promise<void> {
  const registration = await navigator.serviceWorker?.getRegistration();
  const read = new Map([...conversations.value.values()].map((c) => [c.id, c.readId]));
  registration?.active?.postMessage({ read });
}
