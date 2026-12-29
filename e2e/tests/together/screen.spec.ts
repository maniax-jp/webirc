// 画面の形と、文字の安全
import type { Page } from '@playwright/test';
import { arrived, expect, openRoom, site, test } from '../../lib/site.ts';

const long = `https://example.com/${'a'.repeat(180)}`;

/** 画面の右にはみ出している部品を返す。スクロールできる欄の中も調べる */
const overflowing = (page: Page) =>
  page.evaluate(async () => {
    await new Promise(requestAnimationFrame); // 幅を変えた直後は、列の数がまだ変わっていないことがある
    const found: string[] = [];
    for (const e of document.querySelectorAll<HTMLElement>('body *')) {
      const box = e.getBoundingClientRect();
      if (!box.width || getComputedStyle(e).visibility === 'hidden') continue;
      const clipped = e.closest('.t, .topic, .last, .title h1, .who, .from'); // 長いときに「…」で省く部品
      if (!clipped && box.right > innerWidth + 0.5) found.push(`${e.className || e.tagName} ${box.right}`);
      const style = getComputedStyle(e);
      if (style.overflowY === 'auto' && e.scrollWidth > e.clientWidth) found.push(`${e.className} の中身`);
    }
    return found;
  });

for (const density of ['標準', '高密度']) {
  test(`T52 画面の幅に合わせて列の数が変わり、横にはみ出さない(${density})`, async ({
    kuro,
    room,
    api,
    open,
  }) => {
    kuro.send(`TOPIC ${room.name} :${'長いトピック'.repeat(20)}`);
    kuro.say(room.name, long, 'あ'.repeat(150), `たろう ${long}`);
    kuro.send(`NICK ${kuro.nick}${'x'.repeat(31 - kuro.nick.length)}`);
    const page = await open('pc');
    await page.goto(`${site}#/settings`);
    await page.getByLabel(density).check();
    for (const [width, columns] of [
      [320, 1],
      [390, 1],
      [430, 1],
      [768, 2],
      [1100, 3],
      [1440, 3],
    ] as const) {
      // 幅ごとに、未読を作っておく。会話を開いていると、すぐ既読になる
      await page.goto(`${site}#/settings`);
      const text = `nick が長い ${width}`;
      kuro.say(room.name, text);
      await arrived(api, room, text);
      await page.setViewportSize({ width, height: 700 });
      const visit = async (hash: string, text: string) => {
        await page.goto(`${site}#/${hash}`);
        await expect(page.locator('.main, .list').last().getByText(text).first()).toBeVisible();
        expect(await overflowing(page), `幅 ${width} の #/${hash}`).toEqual([]);
      };
      await visit('unread', text);
      await visit('keywords', long);
      await visit('topics', '長いトピック');
      await visit('search', '空白で区切ると');
      await page.getByLabel('探す語句').fill('example.com');
      await expect(page.locator('.result').first()).toBeVisible();
      expect(await overflowing(page), `幅 ${width} の検索の結果`).toEqual([]);
      await page.getByLabel('探す語句').fill('');
      await visit('join', '参加する');
      await visit('settings', 'この端末からログアウト');
      await visit(`c/${room.id}/info`, '通知');
      if (columns === 1) await visit('', room.name);
      await openRoom(page, room);
      await expect(page.locator('.log').getByText(text)).toBeVisible();
      await expect(page.locator('.list')).toHaveCount(columns >= 2 ? 1 : 0);
      await expect(page.locator('.members')).toHaveCount(columns >= 3 ? 1 : 0);
      expect(await overflowing(page), `幅 ${width} の会話`).toEqual([]);
    }
  });
}

test('T98 HTML を含む文は、文字のまま表示し、実行しない', async ({ kuro, room, api, phone, pc }) => {
  const attack = '<img/src=x/onerror=window.hacked=1><script>window.hacked=1</script>';
  const channel = `#<img/src=x/onerror=window.hacked=1>${room.name.slice(1)}`;
  const id = await api.join(channel);
  await kuro.join(channel);
  kuro.say(
    channel,
    attack,
    `たろう ${attack}`,
    `\x0304${attack}\x03`,
    `https://example.com/"onclick=alert(1)`,
  );
  kuro.send(`NOTICE ${channel} :${attack}`, `TOPIC ${channel} :${attack}`, `PART ${channel} :${attack}`);
  for (const page of [phone, pc]) {
    await page.goto(`${site}#/settings`);
    await page.getByLabel('出す', { exact: true }).check(); // 退出の理由も調べる
    await openRoom(page, { id });
    await expect(page.locator('.m.sys', { hasText: '退出' })).toContainText(attack);
    await expect(page.locator('.m:not(.sys) p').first()).toHaveText(attack);
    await expect(page.locator('.m.k-notice p')).toHaveText(attack);
    await expect(page.locator('.title h1')).toHaveText(channel);
    await expect(page.locator('.head .topic')).toHaveText(attack);
    await page.goto(`${site}#/c/${id}/info`);
    await expect(page.locator('.full-topic')).toHaveText(attack);
    await page.goto(`${site}#/`);
    await expect(page.locator('.list, .main').first()).toBeVisible();
    expect(await page.locator('#app img, #app script').count()).toBe(0);
    expect(await page.evaluate(() => 'hacked' in window)).toBe(false);
  }
  await api.call('DELETE', `conversations/${id}`);
});
