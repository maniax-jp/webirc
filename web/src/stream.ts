// サーバから流れてくる更新を受け取り続ける。固まったり切れたりしたら、つなぎ直す
import { batch, effect, signal } from '@preact/signals';
import { ignore, live, loggedOut } from './api';
import * as outbox from './outbox';
import { openConv } from './router';
import * as store from './store';
import type { State } from './types';

const firstWait = 3_000; // つながるまで待つ時間。最初は、固まった古い通信が使い回されることがあるので、早めに見切る
const openWait = 8_000;
const silentWait = 45_000; // サーバは 20 秒ごとに合図を送ってくる。これだけ途絶えたら、固まったとみなす
const hiddenLimit = 10_000; // これより長く隠れていたら、つながって見えても信用しない
const retryWaits = [500, 500, 1_000, 2_000, 5_000, 10_000]; // 続けてつながらなかった回数ごとの、次に試すまでの時間

/** しばらくつながっていない。短い途切れでは知らせない */
export const lost = signal(false);
effect(() => {
  if (live.value) {
    lost.value = false;
    return;
  }
  const timer = setTimeout(() => {
    lost.value = true;
  }, 3_000);
  return () => clearTimeout(timer);
});
/** いまの画面の版。サーバがこれと違う版を知らせてきたら、画面が古い */
export const serverVersion = signal('');

let current: AbortController | null = null;
let hurry: () => void = () => {}; // 待つのをやめさせる
let hurried = false;
let fails = 0; // 続けてつながらなかった回数

/** いまの接続を捨てて、すぐにつなぎ直す */
export function reconnect(): void {
  hurried = true;
  fails = 0;
  current?.abort();
  hurry();
}

export async function run(): Promise<void> {
  watchVisibility();
  for (;;) {
    if (loggedOut.value) await loggedIn();
    current = new AbortController();
    try {
      await listen(current);
    } catch {
      // 切れたか、つながらなかった
    }
    current.abort(); // 途中でやめたときに、通信を残さない
    if (!live.value && !hurried) fails++;
    live.value = '';
    if (!hurried) {
      const wait = retryWaits[Math.min(fails, retryWaits.length - 1)];
      await new Promise<void>((resolve) => {
        const timer = setTimeout(resolve, wait);
        hurry = () => {
          clearTimeout(timer);
          resolve();
        };
      });
    }
    hurried = false;
  }
}

const loggedIn = () =>
  new Promise<void>((resolve) => {
    const stop = effect(() => {
      if (!loggedOut.value)
        queueMicrotask(() => {
          stop();
          resolve();
        });
    });
  });

async function listen(abort: AbortController): Promise<void> {
  let timer = setTimeout(() => abort.abort(), fails ? openWait : firstWait);
  try {
    const response = await fetch(`api/events?after=${store.lastReceived()}`, {
      signal: abort.signal,
      cache: 'no-store',
    });
    if (response.status === 401) {
      loggedOut.value = true;
      return;
    }
    if (!response.ok || !response.body) return;
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let text = '';
    for (;;) {
      const { done, value } = await reader.read();
      if (done || abort.signal.aborted) return;
      clearTimeout(timer);
      timer = setTimeout(() => abort.abort(), silentWait);
      text += value;
      const blocks = text.split('\n\n');
      text = blocks.pop() as string;
      try {
        batch(() => {
          for (const block of blocks) {
            const m = /^event: (.*)\ndata: (.*)$/.exec(block);
            if (m) receive(m[1] as string, JSON.parse(m[2] as string));
          }
        });
      } catch (e) {
        console.error(e); // プログラムの誤り。通信の失敗と紛れないように、ここで知らせる
        throw e;
      }
    }
  } finally {
    clearTimeout(timer);
  }
}

// biome-ignore lint/suspicious/noExplicitAny: 出来事ごとに形が違う。受け取る関数の型に合わせて読む
function receive(name: string, data: any): void {
  switch (name) {
    case 'state':
      fails = 0;
      store.applyState(data as State);
      serverVersion.value = data.version;
      live.value = data.stream;
      outbox.resume();
      break;
    case 'missed':
      store.applyMissed(data.messages);
      store.prefetch().catch(ignore);
      break;
    case 'gap':
      store.applyGap(openConv.value).then(store.prefetch).catch(ignore);
      break;
    case 'message':
      store.applyMessage(data);
      outbox.progress(data);
      break;
    case 'sent':
      outbox.progress(data);
      break;
    case 'failed':
      outbox.failed(data);
      break;
    case 'conversation':
      store.applyConversation(data);
      break;
    case 'removed':
      store.applyRemoved(data.id);
      break;
    case 'network':
      store.applyNetwork(data);
      break;
    case 'members':
      store.applyMembers(data);
      break;
    case 'read':
      store.applyRead(data);
      break;
    case 'reply':
      store.applyReply(data);
      break;
    case 'settings':
      store.settings.value = data;
      break;
    case 'alert':
      if (!store.alerts.value.includes(data.text)) store.alerts.value = [...store.alerts.value, data.text];
      break;
  }
}

function watchVisibility(): void {
  let hiddenAt = 0;
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') {
      hiddenAt = Date.now();
    } else if (!live.value || Date.now() - hiddenAt >= hiddenLimit) {
      reconnect();
    }
  });
  addEventListener('online', reconnect);
}
