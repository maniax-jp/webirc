// 会話を「見ている」かの判定。見ている間は、その会話の通知を止め、既読にする
import { computed, effect, signal } from '@preact/signals';
import { call } from './api';
import { openConv, route } from './router';
import { live } from './stream';

const idleLimit = 3 * 60_000; // これだけ操作がなければ、画面の前にいないとみなす
const heartbeat = 60_000; // サーバは、90 秒間報告がなければ「見ていない」とみなす

const visible = signal(document.visibilityState === 'visible');
const active = signal(true);
let touchedAt = Date.now();

/** 見ている会話の番号。画面が隠れているか、しばらく操作がなければ 0 */
export const watching = computed(() =>
  visible.value && active.value && route.value.page === 'conv' ? openConv.value : 0,
);

function touched(): void {
  touchedAt = Date.now();
  active.value = true;
}

export function start(): void {
  for (const name of ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchmove', 'focus']) {
    addEventListener(name, touched, { capture: true, passive: true });
  }
  document.addEventListener('visibilitychange', () => {
    visible.value = document.visibilityState === 'visible';
    if (visible.value) touched();
  });
  setInterval(() => {
    if (Date.now() - touchedAt >= idleLimit) active.value = false;
  }, 5_000);

  const report = () => {
    if (live.value) call('POST', 'presence', { stream: live.value, conv: watching.value }).catch(() => {});
  };
  effect(() => {
    // 見ている会話が変わったときと、つなぎ直したときに報告する
    watching.value;
    live.value;
    report();
  });
  setInterval(() => {
    if (watching.value) report();
  }, heartbeat);
}
