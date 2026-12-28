// PC のキー操作
import { hold, rows } from './list';
import { go, openConv, route } from './router';
import { focusSearch } from './search';

const editable = (e: Element | null) =>
  e instanceof HTMLTextAreaElement || e instanceof HTMLInputElement || e instanceof HTMLSelectElement;

/** 前後の会話に移る。unread なら、未読のあるものだけをたどる。端まで行ったら、反対の端に移る */
function move(step: 1 | -1, unread: boolean): void {
  const list = rows.value;
  const from = list.findIndex((c) => c.id === openConv.value);
  const start = from < 0 && step < 0 ? 0 : from;
  for (let i = 1; i <= list.length; i++) {
    const c = list[(start + step * i + list.length * 2) % list.length];
    if (c && c.id !== openConv.value && (!unread || c.unread)) {
      go(`#/c/${c.id}`);
      return;
    }
  }
}

export function start(): void {
  addEventListener('keydown', (e) => {
    if (e.isComposing) return;
    const command = e.ctrlKey || e.metaKey;
    if (e.key === 'Alt') {
      hold(true); // 続けて押したときに、順にたどれるようにする
    } else if (command && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      go('#/search');
      focusSearch();
    } else if (e.altKey && !command && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
      e.preventDefault();
      move(e.key === 'ArrowUp' ? -1 : 1, e.shiftKey);
    } else if (e.key.length === 1 && e.key !== ' ' && !command && !e.altKey) {
      // 発言や一覧を押した後でも、そのまま書き始められるようにする
      if (route.value.page !== 'conv' || editable(document.activeElement)) return;
      document.querySelector<HTMLTextAreaElement>('.compose textarea')?.focus();
    }
  });
  addEventListener('keyup', (e) => {
    if (e.key === 'Alt') hold(false);
  });
  addEventListener('blur', () => hold(false)); // Alt+Tab で、ほかのアプリに移ったとき
}
