// この端末の見た目: 明るさと密度
import { signal } from '@preact/signals';
import { recall, remember } from './device';

export interface Look {
  theme: 'auto' | 'light' | 'dark'; // auto は、端末の設定に従う
  dense: boolean; // 余白と改行を詰めて、多くの発言を出す
  minor: boolean; // ほかの人の入退室と、モードの変更も出す
}

declare function applyLook(): void; // 保存した設定を反映する(public/boot.js)

export const look = signal<Look>({
  theme: 'auto',
  dense: false,
  minor: false,
  ...recall<Partial<Look>>('look', {}),
});

export function setLook(more: Partial<Look>): void {
  look.value = { ...look.value, ...more };
  remember('look', look.value);
  applyLook();
}
