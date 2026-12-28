// iPhone のキーボードが出ている間、アプリを、その上に残った部分に収める
import { touch } from './device';

const typing = () => document.activeElement?.matches('input, textarea') ?? false;

export function start(): void {
  const view = window.visualViewport;
  if (!touch || !view) return;
  const { style } = document.documentElement;

  const measure = () => {
    if (view.scale > 1.01) return; // 拡大しているだけ
    // 全体の高さに innerHeight は使わない。iOS は入力欄を見せるためにページを押し上げることがあり、
    // その分だけ innerHeight も小さくなるので、キーボードが出ていないように見える
    const covered = document.documentElement.clientHeight - view.height;
    // キーボードを閉じた後も、見える範囲が少しずれたままになることがある。そのときも合わせる
    const partial = covered > 1 || view.offsetTop > 0;
    style.setProperty('--visible-top', partial ? `${view.offsetTop}px` : null);
    style.setProperty('--visible-height', partial ? `${view.height}px` : null);
    style.setProperty('--home-space', covered > 100 ? '0px' : null);
  };
  view.addEventListener('resize', measure);
  view.addEventListener('scroll', measure);

  // iOS は、値が変わっても知らせてこないことがある。文字を打つ欄にいる間と、離れてから 1.5 秒は、測り続ける
  let timer = 0;
  let left = 0; // あと何回測るか
  const follow = () => {
    measure();
    left = typing() ? 15 : left - 1;
    if (left === 5) scrollTo(0, 0); // キーボードが閉じても、押し上げたままになることがある
    if (left > 0) return;
    clearInterval(timer);
    timer = 0;
  };
  addEventListener('focusin', () => {
    left = 15;
    timer ||= setInterval(follow, 100);
  });
}
