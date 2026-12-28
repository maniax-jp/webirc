// iPhone に特有の画面の動き。実機で起きたことを真似て確かめる
import type { Page } from '@playwright/test';
import { arrived, expect, openRoom, said, site, test } from '../../lib/site.ts';

const height = 793; // アプリの高さ
const keyboard = 392; // キーボードと、その上の「完了」の帯の高さ

/**
 * キーボードが出たときに、iOS が画面に伝える値を真似る。
 * pushed は、入力欄を見せるために iOS がページを押し上げた量。書類の下端より先は見えないので、
 * innerHeight も同じだけ小さくなる(WebKit の _createVisibleContentRectUpdate)
 */
const report = (page: Page, covered: number, pushed = 0, event?: 'resize' | 'scroll') =>
  page.evaluate(
    ([height, covered, pushed, event]) => {
      const view = window.visualViewport as VisualViewport;
      const set = (target: object, name: string, value: number) =>
        Object.defineProperty(target, name, { value, configurable: true });
      set(view, 'height', height - Math.max(covered, pushed));
      set(view, 'offsetTop', pushed);
      set(window, 'innerHeight', height - pushed);
      if (event) view.dispatchEvent(new Event(event));
    },
    [height, covered, pushed, event] as const,
  );

/** 見出しの上端と、入力欄の下端の位置 */
const ends = (page: Page) =>
  page.evaluate(() => [
    document.querySelector('.head')?.getBoundingClientRect().top,
    document.querySelector('.compose')?.getBoundingClientRect().bottom,
  ]);

test('T115 キーボードが出ている間は、見出しから入力欄までが、その上に収まる', async ({
  kuro,
  room,
  api,
  phone,
}) => {
  kuro.say(room.name, '最新の発言');
  await arrived(api, room, '最新の発言');
  await openRoom(phone, room);
  await expect.poll(() => ends(phone)).toEqual([0, height]);

  await phone.getByRole('textbox').tap();
  await report(phone, keyboard, 0, 'resize');
  await expect.poll(() => ends(phone)).toEqual([0, height - keyboard]);
  // 押し上げる量は、指でずらしても変わる
  for (const pushed of [keyboard, 150, 40]) {
    await report(phone, keyboard, pushed, 'scroll');
    await expect
      .poll(() => ends(phone), `${pushed} 押し上げたとき`)
      .toEqual([pushed, pushed + height - keyboard]);
    await expect(said(phone, '最新の発言')).toBeVisible();
  }
  // 値が変わったことを、知らせてこないことがある
  await report(phone, keyboard, keyboard);
  await expect.poll(() => ends(phone)).toEqual([keyboard, height]);

  // 閉じると、元に戻る
  await phone.getByRole('textbox').blur();
  await report(phone, 0, 0);
  await expect.poll(() => ends(phone)).toEqual([0, height]);
});

test('T115 空の入力欄に触れたときは、iOS にページを押し上げさせない', async ({ room, phone }) => {
  // 押し上げるかどうかは、欄に入るときの preventScroll で決まる(WebKit の _zoomToRevealFocusedElement)
  await phone.addInitScript(() => {
    const focus = HTMLElement.prototype.focus;
    HTMLElement.prototype.focus = function (options) {
      document.body.dataset.entered = JSON.stringify(options ?? null);
      focus.call(this, options);
    };
  });
  await openRoom(phone, room);
  const field = phone.getByRole('textbox');
  const entered = () => phone.evaluate(() => document.body.dataset.entered);
  await field.tap();
  await expect(field).toBeFocused();
  expect(await entered()).toBe('{"preventScroll":true}');
  await phone.keyboard.type('書きかけの文');
  await expect(field).toHaveValue('書きかけの文');

  // 文があるときは、触れた位置にカーソルを置けるように、iOS に任せる
  await field.blur();
  await phone.evaluate(() => delete document.body.dataset.entered);
  await field.tap({ position: { x: 16, y: 20 } });
  await expect(field).toBeFocused();
  expect(await entered()).toBeUndefined();
  await phone.keyboard.type('短い');
  await expect(field).toHaveValue('短い書きかけの文');
});

test('T115 キーボードを閉じても押し上げたままのときは、元に戻す', async ({ room, phone }) => {
  await openRoom(phone, room);
  await phone.getByRole('textbox').tap();
  await report(phone, keyboard, keyboard, 'scroll');
  await expect.poll(() => ends(phone)).toEqual([keyboard, height]);
  await phone.evaluate(() => {
    window.scrollTo = (() => {
      document.body.dataset.restored = 'yes';
    }) as typeof window.scrollTo;
  });
  await phone.getByRole('textbox').blur();
  await report(phone, 0, keyboard, 'resize');
  await expect(phone.locator('body')).toHaveAttribute('data-restored', 'yes');
  // それでも少しずれたままになる iOS がある。見える範囲に合わせる
  await report(phone, 51, 47, 'scroll');
  await expect.poll(() => ends(phone)).toEqual([47, 47 + height - 51]);
});

test('T116 画面の上の端を、不透明で固定された見出しで覆う', async ({ room, phone, open }) => {
  // こうしておかないと、iOS 26 以降は、画面の上の部分をぼかす。
  // 条件は、WebKit の LocalFrameView::fixedContainerEdges による
  const top = (page: Page) =>
    page.evaluate(() => {
      for (let e = document.elementFromPoint(innerWidth / 2, 4); e; e = e.parentElement) {
        const { position, backgroundColor } = getComputedStyle(e);
        const wide = e.getBoundingClientRect().width >= innerWidth * 0.9;
        if (/fixed|sticky/.test(position) && wide) return `${e.className || e.id} ${backgroundColor}`;
      }
      return '';
    });
  const pages = ['', 'keywords', 'unread', 'topics', 'search', 'join', `c/${room.id}`, `c/${room.id}/info`];
  for (const hash of [...pages, 'settings']) {
    await phone.goto(`${site}#/${hash}`);
    await expect(phone.locator('.head, .list-head')).toBeVisible();
    expect(await top(phone), `#/${hash}`).toMatch(/^(list-)?head rgb\(255, 255, 255\)$/);
  }
  // 明るさを変えると、覆う色も変わる
  await phone.getByLabel('ダーク').check();
  await expect.poll(() => top(phone)).toBe('head rgb(21, 23, 26)');

  const out = await open('phone', { storageState: { cookies: [], origins: [] } });
  await out.goto(site);
  await expect(out.getByLabel('パスワード')).toBeVisible();
  expect(await top(out)).toBe('app rgb(255, 255, 255)');
});
