// この端末だけに残すもの。同じドメインで webirc を 2 つ動かしても混ざらないように、公開パスごとに分ける
import { signal } from '@preact/signals';

const prefix = `webirc:${location.pathname}:`;

export function recall<T>(name: string, initial: T): T {
  try {
    const text = localStorage.getItem(prefix + name);
    return text === null ? initial : (JSON.parse(text) as T);
  } catch {
    return initial; // 保存を禁じられている
  }
}

export function remember(name: string, value: unknown): void {
  try {
    if (value === undefined || value === '') localStorage.removeItem(prefix + name);
    else localStorage.setItem(prefix + name, JSON.stringify(value));
  } catch {
    // 保存できなくても、使い続けられる
  }
}

/** ログアウトしたときに、この端末に残した文などを消す。見た目の設定は残す */
export function forgetAll(): void {
  try {
    for (const key of Object.keys(localStorage)) {
      if (key.startsWith(prefix) && key !== `${prefix}look`) localStorage.removeItem(key);
    }
  } catch {
    // 何も残っていない
  }
}

/** 指やペンで使う端末か。改行キーの働きを変える */
export const touch = !matchMedia('(hover: hover) and (pointer: fine)').matches;

/** 画面の幅。wide は一覧と会話を並べる幅、wider は参加者も並べる幅 */
export const wide = signal(false);
export const wider = signal(false);
for (const [s, width] of [
  [wide, 768],
  [wider, 1100],
] as const) {
  const media = matchMedia(`(min-width: ${width}px)`);
  s.value = media.matches;
  media.addEventListener('change', () => {
    s.value = media.matches;
  });
}
