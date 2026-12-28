// 読む: 届いた発言の表示、既読、さかのぼり
import type { Page } from '@playwright/test';
import { arrived, expect, hide, openRoom, said, site, test, texts } from '../../lib/site.ts';

const row = (page: Page, name: string) => page.locator('.row', { hasText: name });
const badge = (page: Page, name: string) => row(page, name).locator('.badge');

test('T3 画面を開いていない間に届いた発言が、未読として残る', async ({ kuro, room, api, phone }) => {
  kuro.say(room.name, '1 つ目', '2 つ目', '3 つ目');
  await arrived(api, room, '3 つ目');
  await phone.goto(site);
  await expect(badge(phone, room.name)).toHaveText('3');
  await expect(row(phone, room.name).locator('.last')).toHaveText(`${kuro.nick}: 3 つ目`);
  await row(phone, room.name).click();
  await expect(phone.locator('.log .m:not(.sys)')).toHaveCount(3);
  // 線は、入退室の行の後、最初の未読の前に入る
  await expect(phone.locator('.newline + .m p')).toHaveText('1 つ目');
});

test('T53 届いた発言が、開いているすべての画面に 1 秒以内に出る', async ({ kuro, room, phone, pc }) => {
  await Promise.all([openRoom(phone, room), openRoom(pc, room)]);
  await expect(pc.locator('.sub')).toContainText('2人');
  for (let i = 1; i <= 5; i++) {
    const sent = Date.now();
    kuro.say(room.name, `合図 ${i}`);
    const seen = (page: Page) =>
      said(page, `合図 ${i}`)
        .waitFor()
        .then(() => Date.now() - sent);
    const times = await Promise.all([seen(phone), seen(pc)]);
    expect(Math.max(...times)).toBeLessThan(1000);
  }
});

test('T53 会話を読み込んでいる間に届いた発言も、抜けない', async ({ kuro, room, api, phone }) => {
  // サーバが返事を作った後、画面に届くまでの間に、発言が届いたことにする。2 つ目の読み込みは、すぐに済む
  let delayed = 0;
  const pass = Promise.withResolvers<void>();
  await phone.route(`**/${room.id}/messages?limit=100`, async (route) => {
    const response = await route.fetch();
    if (delayed++ === 0) {
      kuro.say(room.name, '読み込み中に届いた');
      await arrived(api, room, '読み込み中に届いた');
      await pass.promise;
    }
    await route.fulfill({ response });
  });
  await phone.goto(`${site}#/c/${room.id}`);
  await expect.poll(() => delayed).toBeGreaterThan(0);
  await arrived(api, room, '読み込み中に届いた');
  await phone.waitForTimeout(300);
  pass.resolve();
  await expect(said(phone, '読み込み中に届いた')).toBeVisible();
  kuro.say(room.name, 'その後');
  await expect(said(phone, 'その後')).toBeVisible();
  expect(await texts(phone)).toEqual(['読み込み中に届いた', 'その後']);
});

test('T54 iPhone で読むと PC の未読も消え、線は開いたときの位置に残る', async ({
  kuro,
  room,
  api,
  phone,
  pc,
}) => {
  kuro.say(room.name, '未読 1', '未読 2');
  await arrived(api, room, '未読 2');
  await pc.goto(`${site}#/settings`); // PC では、別の画面を開いておく
  await expect(badge(pc, room.name)).toHaveText('2');
  await openRoom(phone, room);
  await expect(badge(pc, room.name)).toHaveCount(0);
  await expect(phone.locator('.newline + .m p')).toHaveText('未読 1');
  // 見ている間に届いたものは、すぐ既読になる。線は動かない
  kuro.say(room.name, '見ている間に届いた');
  await expect(said(phone, '見ている間に届いた')).toBeVisible();
  await expect(phone.locator('.newline + .m p')).toHaveText('未読 1');
  await expect(row(pc, room.name).locator('.last')).toContainText('見ている間に届いた');
  await expect(badge(pc, room.name)).toHaveCount(0);
});

test('T54 読み終えて少したってから触れると、「ここから未読」の線が消える', async ({
  kuro,
  room,
  api,
  phone,
}) => {
  const line = phone.getByText('ここから未読');
  const touch = () => phone.locator('.log').tap();
  await phone.clock.install();
  kuro.say(room.name, '未読 1', '未読 2');
  await arrived(api, room, '未読 2');
  await openRoom(phone, room);
  await expect(line).toBeVisible();
  const place = await said(phone, '未読 1').boundingBox();
  await touch(); // 開いてすぐに触れても、消えない
  await phone.waitForTimeout(500);
  await expect(line).toBeVisible();
  await phone.clock.fastForward('00:04'); // 時間がたっただけでも、消えない
  await phone.waitForTimeout(500);
  await expect(line).toBeVisible();
  await touch();
  await expect(line).toBeHidden();
  // 空いた場所は詰める。下端が基準なので、読んだばかりの発言は動かない
  const height = () => phone.locator('.newline').evaluate((e) => e.getBoundingClientRect().height);
  await expect.poll(height).toBe(0);
  expect(await said(phone, '未読 1').boundingBox()).toEqual(place);
  // 見ていない間に届くと、そこに引き直す。隠れた画面は描かれないので、描くのを待つ処理が、表に戻るまで動かないようにしておく
  await hide(phone, true);
  await phone.clock.pauseAt(Date.now() + 6_000);
  kuro.say(room.name, '見ていない間に届いた');
  await expect(said(phone, '見ていない間に届いた')).toBeVisible();
  await hide(phone, false);
  await phone.clock.resume();
  await expect(line).toBeVisible();
  await expect(phone.locator('.newline + .m p')).toHaveText('見ていない間に届いた');
});

/** 入力欄から離れる。iPhone でキーボードを閉じたときや、PC でほかのアプリに移ったときに起こる */
const leaveField = (page: Page) => page.evaluate(() => (document.activeElement as HTMLElement).blur());

test('T54 キーボードを閉じたときも、「ここから未読」の線が消える', async ({ kuro, room, api, phone }) => {
  const line = phone.getByText('ここから未読');
  await phone.clock.install();
  kuro.say(room.name, '未読');
  await arrived(api, room, '未読');
  await openRoom(phone, room);
  await api.untilRead(room.id);
  await phone.locator('.compose textarea').tap(); // 開いてすぐに触れたので、まだ消えない
  await phone.waitForTimeout(500);
  await phone.clock.fastForward('00:04');
  await phone.waitForTimeout(500);
  await expect(line).toBeVisible();
  await leaveField(phone);
  await expect(line).toBeHidden();
});

test('T54 PC では、押している間は消えず、離すと消える', async ({ kuro, room, api, pc }) => {
  const line = pc.getByText('ここから未読');
  await pc.clock.install();
  kuro.say(room.name, '前からある発言');
  await arrived(api, room, '前からある発言');
  await api.read(room.id);
  kuro.say(room.name, '未読');
  await arrived(api, room, '未読');
  await openRoom(pc, room);
  await api.untilRead(room.id);
  await pc.waitForTimeout(500);
  await pc.clock.fastForward('00:04');
  await leaveField(pc);
  await said(pc, '前からある発言').hover();
  const place = await said(pc, '前からある発言').boundingBox();
  await pc.mouse.down();
  await pc.waitForTimeout(800);
  await expect(line).toBeVisible();
  expect(await said(pc, '前からある発言').boundingBox()).toEqual(place);
  await pc.mouse.up();
  await expect(line).toBeHidden();
});

test('T55 上へさかのぼっている間は、既読にならない', async ({ kuro, room, api, phone, pc }) => {
  kuro.say(room.name, ...Array.from({ length: 80 }, (_, i) => `前 ${i + 1}`));
  await arrived(api, room, '前 80');
  await api.read(room.id);
  await pc.goto(`${site}#/settings`);
  await openRoom(phone, room);
  await phone.locator('.log').evaluate((log) => {
    log.scrollTop = -600;
  });
  await expect(phone.getByRole('button', { name: '最新へ' })).toBeVisible();
  kuro.say(room.name, 'さかのぼっている間に届いた');
  await expect(badge(pc, room.name)).toHaveText('1');
  await phone.waitForTimeout(500);
  await expect(badge(pc, room.name)).toHaveText('1');
  // 下まで戻ると、既読になる。線は、まだ見ていなかったところに引く
  await phone.getByRole('button', { name: '最新へ' }).click();
  await expect(badge(pc, room.name)).toHaveCount(0);
  await expect(phone.locator('.newline + .m p')).toHaveText('さかのぼっている間に届いた');
});

test('T55 3 分間操作がない間は、既読にならない', async ({ kuro, room, api, phone, pc }) => {
  await pc.goto(`${site}#/settings`);
  await phone.clock.install();
  await openRoom(phone, room);
  await phone.clock.fastForward('02:50');
  kuro.say(room.name, '3 分より前');
  await expect(said(phone, '3 分より前')).toBeVisible();
  await arrived(api, room, '3 分より前');
  await expect(badge(pc, room.name)).toHaveCount(0);
  await phone.clock.fastForward('00:20');
  await phone.locator('.log').waitFor();
  kuro.say(room.name, '3 分より後');
  await expect(badge(pc, room.name)).toHaveText('1');
  await phone.waitForTimeout(500);
  await expect(badge(pc, room.name)).toHaveText('1');
  await phone.locator('.log').tap(); // 触ると、見ていることになる
  await expect(badge(pc, room.name)).toHaveCount(0);
});

test('T55 画面が隠れている間は、既読にならない', async ({ kuro, room, phone, pc }) => {
  await pc.goto(`${site}#/settings`);
  await openRoom(phone, room);
  await hide(phone, true);
  kuro.say(room.name, '隠れている間に届いた');
  await expect(badge(pc, room.name)).toHaveText('1');
  await phone.waitForTimeout(500);
  await expect(badge(pc, room.name)).toHaveText('1');
  await hide(phone, false);
  await expect(badge(pc, room.name)).toHaveCount(0);
  await expect(phone.locator('.newline + .m p')).toHaveText('隠れている間に届いた');
});

test('T42 1,000 件をさかのぼっても、抜けと重複がなく、読んでいる位置が動かない', async ({
  kuro,
  room,
  api,
  phone,
}) => {
  const all = Array.from({ length: 1000 }, (_, i) => `行 ${i + 1}`);
  await kuro.flood(room.name, all);
  await arrived(api, room, '行 1000');
  await api.read(room.id);
  await openRoom(phone, room);
  await expect(said(phone, '行 1000')).toBeVisible();
  // 画面の中ほどにある行の位置が、読み込みや新着の前後で変わらないことを、毎回の描画で確かめる
  const moved = await phone.locator('.log').evaluate(async (log) => {
    const frame = () => new Promise(requestAnimationFrame);
    const middle = log.getBoundingClientRect().top + log.clientHeight / 2;
    let worst = 0;
    for (let end = false; !end; ) {
      const from = log.scrollTop;
      log.scrollTop -= 300;
      end = log.scrollTop === from && !log.querySelector('.more'); // これより前はない
      const rows = [...log.querySelectorAll('.m')];
      const mark = rows.find((r) => r.getBoundingClientRect().bottom > middle) as Element;
      const before = mark.getBoundingClientRect().top;
      for (let f = 0; f < 3; f++) {
        await frame();
        worst = Math.max(worst, Math.abs(mark.getBoundingClientRect().top - before));
      }
    }
    return worst;
  });
  expect(moved).toBeLessThan(2);
  kuro.say(room.name, '途中で届いた 1', '途中で届いた 2');
  const first = said(phone, '行 1');
  await expect(first).toBeVisible();
  const before = await first.boundingBox();
  await expect(said(phone, '途中で届いた 2')).toBeAttached();
  expect((await first.boundingBox())?.y).toBeCloseTo(before?.y as number, 0);
  expect(await texts(phone)).toEqual([...all, '途中で届いた 1', '途中で届いた 2']);
});

test('T71 iPhone で戻ると、前の画面に戻る', async ({ kuro, room, api, phone }) => {
  kuro.say(room.name, '読む発言');
  await arrived(api, room, '読む発言');
  await phone.goto(site);
  await row(phone, room.name).tap();
  await phone.getByRole('link', { name: '参加者とチャンネルの設定' }).tap();
  await expect(phone.getByRole('heading', { name: '通知' })).toBeVisible();
  // 左端からのスワイプは、ブラウザの「戻る」と同じ働きをする
  await phone.goBack();
  await expect(said(phone, '読む発言')).toBeVisible();
  await phone.goBack();
  await expect(phone.locator('.list')).toBeVisible();
  // 通知などから直接開いたときも、戻るボタンで一覧に戻れる
  const direct = await phone.context().newPage();
  await openRoom(direct, room);
  await direct.getByRole('button', { name: '戻る' }).tap();
  await expect(direct.locator('.list')).toBeVisible();
});
