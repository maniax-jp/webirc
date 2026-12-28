// 画面の版がサーバと違っていたら、新しい版に入れ替える
import { effect } from '@preact/signals';
import { recall, remember } from './device';
import { pending } from './outbox';
import { serverVersion } from './stream';

const own = document.querySelector<HTMLMetaElement>('meta[name="version"]')?.content;
const typingLimit = 60_000; // これだけ文字を打たなければ、入力の途中ではないとみなす(書きかけの文は残る)
const retry = 5_000;

let typedAt = Number.NEGATIVE_INFINITY;
let form: Element | null = null; // 会話の入力欄のほかで、最後に文を打った欄

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

export function start(): void {
  navigator.serviceWorker?.register('sw.js', { updateViaCache: 'none' }).catch(() => {});
  addEventListener('input', (e) => {
    typedAt = Date.now();
    const field = e.target as Element;
    if (field.matches('textarea, input:not([type="radio"])') && !field.closest('.compose')) form = field;
  });
  effect(() => {
    const version = serverVersion.value;
    // 前に入れ替えても変わらなかった版なら、繰り返さない
    if (version && version !== own && recall('renewed', '') !== version) renew(version);
  });
}

async function renew(version: string): Promise<void> {
  // 通信が途切れて失敗することがある。うまくいくまで、繰り返す
  while (!(await install())) {
    await sleep(retry);
    if (serverVersion.value !== version) return;
  }
  while (busy()) await sleep(1_000);
  if (serverVersion.value !== version) return;
  remember('renewed', version);
  location.reload();
}

/** 新しい部品が端末にそろうまで待つ。その前に読み込み直すと、古い版がまた開いてしまう。受け取れなければ false を返す */
async function install(): Promise<boolean> {
  const registration = await navigator.serviceWorker?.getRegistration();
  if (!registration) return true;
  try {
    await registration.update();
  } catch {
    return false;
  }
  const worker = registration.installing ?? registration.waiting;
  if (!worker) return true;
  return new Promise((resolve) => {
    const check = () => {
      if (worker.state === 'activated') resolve(true);
      if (worker.state === 'redundant') resolve(false);
    };
    worker.addEventListener('statechange', check);
    check();
  });
}

/** いま読み込み直すと、していることの邪魔になるか */
function busy(): boolean {
  if (form?.isConnected) return true; // 打った文が消えてしまう。その画面を離れるまで待つ
  if (document.visibilityState === 'hidden') return false;
  const field = document.activeElement;
  const typing =
    (field instanceof HTMLTextAreaElement || field instanceof HTMLInputElement) &&
    field.value !== '' &&
    Date.now() - typedAt < typingLimit;
  const sending = pending.value.some((p) => !p.problem && !p.unsendable);
  const log = document.querySelector('.log');
  const readingBack = log !== null && log.scrollTop < -30;
  return typing || sending || readingBack;
}
