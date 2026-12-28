// 画面の移動。「#/c/12」の形でブラウザの履歴に載せ、iPhone の左端からのスワイプで戻れるようにする
import { computed, signal } from '@preact/signals';

const pages = ['keywords', 'unread', 'topics', 'search', 'settings', 'join'] as const;

export type Route =
  | { page: 'list' | (typeof pages)[number] }
  | { page: 'conv'; id: number; message?: number } // message は、その発言を開くとき
  | { page: 'info'; id: number };

export function parse(hash: string): Route {
  const [name = '', id = '', rest] = hash.replace(/^#\//, '').split('/');
  if (name === 'c' && /^\d+$/.test(id)) {
    if (rest === 'info') return { page: 'info', id: Number(id) };
    if (rest && /^-?\d+$/.test(rest)) return { page: 'conv', id: Number(id), message: Number(rest) };
    return { page: 'conv', id: Number(id) };
  }
  const page = pages.find((p) => p === name);
  return { page: page ?? 'list' };
}

const hash = signal(location.hash);
export const route = computed(() => parse(hash.value));

/** いま開いている会話の番号。開いていなければ 0 */
export const openConv = computed(() => ('id' in route.value ? route.value.id : 0));

// 履歴の深さを覚えておき、webirc の中に戻る先があるかを判断する
let depth: number = history.state?.depth ?? 0;
history.replaceState({ depth }, '');

export function go(to: string, replace = false): void {
  if (to === location.hash) return;
  if (replace) history.replaceState({ depth }, '', to);
  else history.pushState({ depth: ++depth }, '', to);
  hash.value = to;
}

/** 前の画面に戻る。通知から直接開いたときのように、戻る先がなければ、一覧に移る */
export function back(): void {
  if (depth > 0) history.back();
  else go('#/', true);
}

addEventListener('popstate', (e) => {
  depth = e.state?.depth ?? 0;
  hash.value = location.hash;
});

// iPhone で通知を押したときは、ブラウザが URL を変える
addEventListener('hashchange', () => {
  hash.value = location.hash;
});

// 画面の中のリンクも、同じように履歴に載せる
addEventListener('click', (e) => {
  const link = e.target instanceof Element ? e.target.closest('a[href^="#/"]') : null;
  if (!link || e.defaultPrevented || e.ctrlKey || e.metaKey || e.shiftKey) return;
  e.preventDefault();
  go(link.getAttribute('href') as string);
});
