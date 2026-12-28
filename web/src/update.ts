// 画面の版がサーバと違っていたら、新しい版に入れ替える
import { effect } from '@preact/signals';
import { recall, remember } from './device';
import { pending } from './outbox';
import { serverVersion } from './stream';

const own = document.querySelector<HTMLMetaElement>('meta[name="version"]')?.content;
const typingLimit = 60_000; // これだけ文字を打たなければ、入力の途中ではないとみなす(書きかけの文は残る)

let typedAt = Number.NEGATIVE_INFINITY;

export function start(): void {
  navigator.serviceWorker?.register('sw.js', { updateViaCache: 'none' }).catch(() => {});
  addEventListener('input', () => {
    typedAt = Date.now();
  });
  effect(() => {
    const version = serverVersion.value;
    // 前に入れ替えても変わらなかった版なら、繰り返さない
    if (version && version !== own && recall('renewed', '') !== version) renew(version);
  });
}

async function renew(version: string): Promise<void> {
  try {
    await install();
  } catch {
    return; // 次につながったときに、またやってみる
  }
  while (busy()) await new Promise((resolve) => setTimeout(resolve, 1_000));
  if (serverVersion.value !== version) return;
  remember('renewed', version);
  location.reload();
}

/** 新しい部品が端末にそろうまで待つ。その前に読み込み直すと、古い版がまた開いてしまう */
async function install(): Promise<void> {
  const registration = await navigator.serviceWorker?.getRegistration();
  if (!registration) return;
  await registration.update();
  const worker = registration.installing ?? registration.waiting;
  if (!worker) return;
  await new Promise<void>((resolve, reject) => {
    const check = () => {
      if (worker.state === 'activated') resolve();
      if (worker.state === 'redundant') reject(new Error('新しい部品を受け取れませんでした'));
    };
    worker.addEventListener('statechange', check);
    check();
  });
}

/** いま読み込み直すと、していることの邪魔になるか */
function busy(): boolean {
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
