// iPhone のキーボードが出ている間、アプリの高さを、その上に残った部分に合わせる
import { touch } from './device';

export function start(): void {
  const view = window.visualViewport;
  if (!touch || !view) return;
  const { style } = document.documentElement;
  const fit = () => {
    if (view.scale > 1.01) return; // 拡大しているだけ
    const keyboard = innerHeight - view.height > 100;
    style.setProperty('--visible-top', `${view.offsetTop}px`);
    style.setProperty('--visible-height', keyboard ? `${view.height}px` : '100%');
    style.setProperty('--home-space', keyboard ? '0px' : 'env(safe-area-inset-bottom)');
  };
  view.addEventListener('resize', fit);
  view.addEventListener('scroll', fit);
}
