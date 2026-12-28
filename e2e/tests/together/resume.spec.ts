// 途切れた通信からの復帰と、送信の確実さ
import type { Page, Route } from '@playwright/test';
import type { Line } from '../../lib/line.ts';
import {
  type Api,
  arrived,
  expect,
  hide,
  openRoom,
  said,
  shown,
  test,
  texts,
  unique,
} from '../../lib/site.ts';

const banner = 'サーバにつながりません';
const failed = '送れませんでした';

test('T72 更新の配信が固まったら、45 秒でつなぎ直し、抜けた発言を補う', async ({
  kuro,
  room,
  api,
  line,
  open,
}) => {
  const phone = await open('phone', { proxy: line.proxy });
  await phone.clock.install();
  await openRoom(phone, room);
  kuro.say(room.name, '固まる前');
  await expect(said(phone, '固まる前')).toBeVisible();
  line.freeze();
  kuro.say(room.name, '固まっている間');
  await arrived(api, room, '固まっている間');
  await phone.clock.fastForward('00:40');
  await phone.waitForTimeout(500);
  await expect(said(phone, '固まっている間')).toHaveCount(0);
  await phone.clock.fastForward('00:06');
  await phone.clock.fastForward('00:01'); // つなぎ直すまでの、短い待ち時間
  await expect(said(phone, '固まっている間')).toBeVisible();
  expect(await texts(phone)).toEqual(['固まる前', '固まっている間']);
});

for (const kind of ['phone', 'pc'] as const) {
  test(`T73 隠れていた画面が表示に戻ると、すぐつなぎ直す(${kind})`, async ({
    kuro,
    room,
    api,
    line,
    open,
  }) => {
    const page = await open(kind, { proxy: line.proxy });
    await openRoom(page, room);
    kuro.say(room.name, '隠れる前');
    await expect(said(page, '隠れる前')).toBeVisible();
    await api.untilRead(room.id);
    await page.clock.install();
    await hide(page, true);
    if (kind === 'phone') line.freeze(); // iOS は、隠れたアプリの動きと通信を止める
    const all = Array.from({ length: 60 }, (_, i) => `隠れている間 ${i + 1}`);
    kuro.say(room.name, ...all);
    await arrived(api, room, '隠れている間 60');
    await page.clock.setSystemTime(Date.now() + 11_000);
    if (kind === 'phone') {
      line.cut(); // 戻ったときに、切れていたことがわかる
      line.restore();
    }
    const start = Date.now();
    await hide(page, false);
    // 未読が画面に収まらないので、未読の始まりから見せる
    await shown(page, '隠れている間 1');
    expect(Date.now() - start).toBeLessThan(2000);
    await expect(page.locator('.newline + .m p')).toHaveText('隠れている間 1');
    expect(await texts(page)).toEqual(['隠れる前', ...all]);
  });
}

test('T74 5,000 件たまった状態で開いても、2 秒以内に最新の発言が出て、すべてさかのぼれる', async ({
  kuro,
  room,
  api,
  line,
  open,
}) => {
  test.setTimeout(60_000);
  const phone = await open('phone', { proxy: line.proxy });
  await openRoom(phone, room);
  line.cut();
  const all = Array.from({ length: 5000 }, (_, i) => `たまった ${i + 1}`);
  await kuro.flood(room.name, all);
  await arrived(api, room, 'たまった 5000');
  await api.read(room.id);
  line.restore();
  const start = Date.now();
  await phone.evaluate(() => dispatchEvent(new Event('online')));
  await shown(phone, 'たまった 5000');
  expect(Date.now() - start).toBeLessThan(2000);
  await phone.locator('.log').evaluate(async (log) => {
    while (log.querySelector('.more')) {
      log.scrollTop = -log.scrollHeight;
      await new Promise(requestAnimationFrame);
    }
  });
  expect(await texts(phone)).toEqual(all);
});

/** サーバが数えている、会話の未読の数 */
const unread = async (api: Api, room: { id: number }) =>
  (await api.call<{ unread: number }>('GET', `conversations/${room.id}`)).unread;

test('T74 離れている間に未読がたまりすぎても、未読の始まりから見せ、下まで見るまで既読にしない', async ({
  kuro,
  room,
  api,
  line,
  open,
}) => {
  test.setTimeout(60_000);
  // 縦に長い窓では、読み直した発言だけでは足りず、さらに前の読み込みも同時に始まる
  const viewport = { width: 1280, height: 1800 };
  const pc = await open('pc', { proxy: line.proxy, viewport, serviceWorkers: 'block' });
  kuro.say(room.name, '離れる前');
  await openRoom(pc, room);
  await expect(said(pc, '離れる前')).toBeVisible();
  await api.untilRead(room.id);
  line.cut();
  // ほかのチャンネルと合わせて 1,000 件を超えると、抜けた分は届かず、読み直しになる
  const other = unique('#t');
  const id = await api.join(other);
  await kuro.join(other);
  await kuro.flood(
    other,
    Array.from({ length: 800 }, (_, i) => `よそ ${i + 1}`),
  );
  const all = Array.from({ length: 300 }, (_, i) => `未読 ${i + 1}`);
  await kuro.flood(room.name, all);
  await arrived(api, room, '未読 300');
  // 読み直しが 1 回失敗しても、やり直す
  const latest = new RegExp(`/conversations/${room.id}/messages\\?limit=100$`);
  await pc.route(latest, (route) => route.abort(), { times: 1 });
  line.restore();
  await pc.evaluate(() => dispatchEvent(new Event('online')));
  await expect(pc.locator('.newline + .m p')).toHaveText('未読 1', { timeout: 15_000 });
  await expect(said(pc, '未読 1')).toBeInViewport();
  await pc.waitForTimeout(500);
  expect(await unread(api, room)).toBe(300);
  await pc.getByRole('button', { name: '最新へ' }).click();
  await api.untilRead(room.id);
  expect(await texts(pc)).toEqual(['離れる前', ...all]);
  await api.call('DELETE', `conversations/${id}`);
});

test('T74 読み込みに時間がかかっている間は、見えていても既読にしない', async ({ kuro, room, api, open }) => {
  kuro.say(room.name, '読んだ発言');
  await arrived(api, room, '読んだ発言');
  await api.read(room.id);
  await kuro.flood(
    room.name,
    Array.from({ length: 150 }, (_, i) => `未読 ${i + 1}`),
  );
  await arrived(api, room, '未読 150');
  const phone = await open('phone', { serviceWorkers: 'block' });
  const slow = async (route: Route) => {
    await new Promise((resolve) => setTimeout(resolve, 3_500));
    await route.abort(); // 失敗して、少し後にやり直すことになる
  };
  await phone.route(/messages\?before=/, slow, { times: 1 });
  await openRoom(phone, room); // 2 秒待ったら、読めている分だけで画面を出す
  await expect(said(phone, '未読 150')).toBeInViewport();
  await phone.waitForTimeout(500);
  expect(await unread(api, room)).toBe(150);
  await expect(said(phone, '未読 1')).toBeInViewport({ timeout: 10_000 });
  await expect(phone.locator('.newline + .m p')).toHaveText('未読 1');
  expect(await unread(api, room)).toBe(150);
});

test('T75 つなぎ直している途中でまた切れても、間の発言が抜けない', async ({
  kuro,
  room,
  api,
  line,
  open,
}) => {
  const phone = await open('phone', { proxy: line.proxy });
  await phone.addInitScript(() => {
    // 2 回目につないだときは、最初の出来事(いまの状態)だけが届いたところで、切れたことにする
    const original = window.fetch;
    let count = 0;
    window.fetch = async (input, init) => {
      const response = await original(input, init);
      if (!String(input).startsWith('api/events') || ++count !== 2 || !response.body) return response;
      const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
      let text = '';
      while (!text.includes('\n\n')) text += (await reader.read()).value;
      await reader.cancel();
      return new Response(text.slice(0, text.indexOf('\n\n') + 2));
    };
  });
  await openRoom(phone, room);
  kuro.say(room.name, '切れる前');
  await expect(said(phone, '切れる前')).toBeVisible();
  line.cut();
  kuro.say(room.name, '切れている間');
  await arrived(api, room, '切れている間');
  line.restore();
  await phone.evaluate(() => dispatchEvent(new Event('online')));
  await expect(said(phone, '切れている間')).toBeVisible();
  kuro.say(room.name, 'その後');
  await expect(said(phone, 'その後')).toBeVisible();
  expect(await texts(phone)).toEqual(['切れる前', '切れている間', 'その後']);
});

test('T75 退出したチャンネルを読んでいるときに切れても、読んでいるところが変わらない', async ({
  kuro,
  api,
  line,
  open,
}) => {
  const name = unique('#gone');
  await kuro.join(name);
  const id = await api.join(name);
  await kuro.flood(
    name,
    Array.from({ length: 90 }, (_, i) => `昔の話 ${i + 1}`),
  );
  await arrived(api, { id }, '昔の話 90');
  await api.call('DELETE', `conversations/${id}`);
  const phone = await open('phone', { proxy: line.proxy });
  await openRoom(phone, { id });
  const row = said(phone, '昔の話 50');
  await row.evaluate((e) => e.scrollIntoView({ block: 'center' }));
  await expect(row).toBeInViewport();
  const place = await row.boundingBox();
  line.cut();
  await phone.waitForTimeout(500);
  expect(await row.boundingBox()).toEqual(place);
  line.restore();
  await phone.evaluate(() => dispatchEvent(new Event('online')));
  await expect(phone.locator('.main > .notice')).toContainText('参加していません');
  await phone.waitForTimeout(500);
  expect(await row.boundingBox()).toEqual(place);
});

test('T75 つながらない間は、やり直し続け、つながっていないことを知らせる', async ({
  kuro,
  room,
  api,
  line,
  open,
}) => {
  const phone = await open('phone', { proxy: line.proxy });
  await phone.clock.install();
  await openRoom(phone, room);
  await expect(phone.getByText(banner)).toHaveCount(0);
  // 切れている
  line.cut();
  await phone.clock.fastForward('00:04');
  await expect(phone.getByText(banner)).toBeVisible();
  // 今度は、つなぐのに時間がかかりすぎる。8 秒であきらめてやり直す
  line.stall();
  await phone.clock.fastForward('00:10');
  await phone.waitForTimeout(300);
  kuro.say(room.name, 'つながらない間');
  await arrived(api, room, 'つながらない間');
  line.restore();
  await phone.clock.fastForward('00:08');
  await phone.waitForTimeout(100);
  await phone.clock.fastForward('00:10');
  await expect(said(phone, 'つながらない間')).toBeVisible();
  await expect(phone.getByText(banner)).toHaveCount(0);
});

test('T76 切れている間に送った発言は、消えずに残り、選んで再送や取り消しができる', async ({
  kuro,
  room,
  line,
  open,
}) => {
  const phone = await open('phone', { proxy: line.proxy });
  await phone.clock.install();
  await openRoom(phone, room);
  line.cut();
  const send = async (text: string) => {
    await phone.locator('.compose textarea').fill(text);
    await phone.getByRole('button', { name: '送信' }).tap();
  };
  await send('あとで届く');
  await send('取り消す');
  const rows = phone.locator('.pending');
  await expect(rows).toHaveCount(2);
  await expect(rows.first().locator('p')).toHaveCSS('color', 'rgb(95, 103, 113)'); // 薄い文字
  await phone.clock.runFor(25_000);
  await expect(phone.getByText(failed)).toHaveCount(0);
  await phone.clock.runFor(6_000);
  await expect(phone.getByText(failed)).toHaveCount(2);
  // つながっても、勝手には送らない
  line.restore();
  await phone.evaluate(() => dispatchEvent(new Event('online')));
  await expect(phone.getByText(banner)).toHaveCount(0);
  await phone.waitForTimeout(500);
  await expect(phone.getByText(failed)).toHaveCount(2);
  expect(kuro.heard(room.name)).toEqual([]);

  await rows.nth(1).getByRole('button', { name: '取り消す' }).tap();
  await expect(rows).toHaveCount(1);
  await rows.first().getByRole('button', { name: '再送' }).tap();
  await kuro.wait(/ :あとで届く$/);
  await expect(rows).toHaveCount(0);
  expect(await texts(phone)).toEqual(['あとで届く']);
  await phone.waitForTimeout(500);
  expect(kuro.heard(room.name)).toEqual(['あとで届く']);
});

test('T76 退出した会話に残った、送れなかった発言も、直すと書きかけとして残る', async ({
  kuro,
  room,
  api,
  line,
  open,
}) => {
  const phone = await open('phone', { proxy: line.proxy });
  await phone.clock.install();
  await openRoom(phone, room);
  line.cut();
  await phone.locator('.compose textarea').fill('送れない話');
  await phone.getByRole('button', { name: '送信' }).tap();
  await expect(phone.locator('.pending')).toHaveCount(1);
  await phone.clock.runFor(31_000);
  await expect(phone.getByText(failed)).toBeVisible();
  await api.call('DELETE', `conversations/${room.id}`);
  line.restore();
  await phone.evaluate(() => dispatchEvent(new Event('online')));
  await expect(phone.locator('.compose')).toHaveCount(0); // 退出したので、読むだけの画面になる
  await phone.getByRole('button', { name: '直す' }).tap();
  await expect(phone.locator('.pending')).toHaveCount(0);
  await phone.getByRole('button', { name: '参加' }).tap();
  await expect(phone.locator('.compose textarea')).toHaveValue('送れない話');
  expect(kuro.heard(room.name)).toEqual([]);
});

test('T76 一時的に切れただけなら、つながったときに、打った順に届く', async ({ kuro, room, line, open }) => {
  const pc = await open('pc', { proxy: line.proxy });
  await openRoom(pc, room);
  line.cut();
  const lines = Array.from({ length: 6 }, (_, i) => `順番 ${i + 1}`);
  for (const text of lines) {
    await pc.keyboard.type(text);
    await pc.keyboard.press('Enter');
  }
  await expect(pc.locator('.pending')).toHaveCount(6);
  line.restore();
  await kuro.wait(/ :順番 6$/, 15_000);
  expect(kuro.heard(room.name)).toEqual(lines);
  await expect(pc.locator('.pending')).toHaveCount(0);
  expect(await texts(pc)).toEqual(lines);
});

/** 次の送信が、サーバには届くが、返事は失われるようにする。更新の配信も固まらせる */
async function loseReply(page: Page, line: Line): Promise<void> {
  line.freeze();
  const lose = async (route: Route) => {
    await route.fetch().catch(() => {}); // 返事を待つ間に、回線が切れることもある
    await route.abort();
  };
  await page.route('**/send', lose, { times: 1 });
}

test('T77 返事だけが失われても、発言は 1 回だけ届く', async ({ kuro, room, line, open }) => {
  const phone = await open('phone', { proxy: line.proxy });
  await openRoom(phone, room);
  await loseReply(phone, line);
  await phone.locator('.compose textarea').fill('1 回だけ\n2 行目');
  await phone.getByRole('button', { name: '送信' }).tap();
  await kuro.wait(/ :2 行目$/);
  await expect(phone.locator('.pending')).toHaveCount(1);
  line.cut();
  line.restore();
  await expect(phone.locator('.pending')).toHaveCount(0, { timeout: 15_000 });
  expect(await texts(phone)).toEqual(['1 回だけ', '2 行目']);
  await phone.waitForTimeout(500);
  expect(kuro.heard(room.name)).toEqual(['1 回だけ', '2 行目']);
});

test('T77 送った直後にアプリを閉じても、次に開いたときに確かめる', async ({ kuro, room, line, open }) => {
  const phone = await open('phone', { proxy: line.proxy });
  await openRoom(phone, room);
  await loseReply(phone, line);
  await phone.locator('.compose textarea').fill('届いている');
  await phone.getByRole('button', { name: '送信' }).tap();
  await kuro.wait(/ :届いている$/);
  line.cut();
  await phone.locator('.compose textarea').fill('届いていない');
  await phone.getByRole('button', { name: '送信' }).tap();
  await expect(phone.locator('.pending')).toHaveCount(2);
  // 1 分後に開き直す。時間がたったので、届いていないほうは勝手に送らない
  await phone.evaluate(() => {
    for (const key of Object.keys(localStorage).filter((k) => k.endsWith('outbox'))) {
      const list = JSON.parse(localStorage.getItem(key) as string);
      for (const p of list) p.since -= 60_000;
      localStorage.setItem(key, JSON.stringify(list));
    }
  });
  line.restore();
  await phone.reload();
  await expect(phone.getByText(failed)).toHaveCount(1);
  await expect(phone.locator('.pending p')).toHaveText('届いていない');
  expect(await texts(phone)).toEqual(['届いている', '届いていない']);
  expect(kuro.heard(room.name)).toEqual(['届いている']);
  // 直すと、文が入力欄に戻る
  await phone.getByRole('button', { name: '直す' }).tap();
  await expect(phone.locator('.compose textarea')).toHaveValue('届いていない');
  await expect(phone.locator('.pending')).toHaveCount(0);
});

for (const good of [0, 1]) {
  const which = good ? '先に始めた' : '後から始めた';
  test(`T75 読み込みが重なり、${which}ほうが失敗しても、読み込み中のまま止まらない`, async ({
    kuro,
    room,
    api,
    open,
  }) => {
    kuro.say(room.name, ...Array.from({ length: 150 }, (_, i) => `既読 ${i + 1}`));
    await arrived(api, room, '既読 150');
    await api.read(room.id);
    kuro.say(room.name, ...Array.from({ length: 120 }, (_, i) => `未読 ${i + 1}`));
    await arrived(api, room, '未読 120');
    const phone = await open('phone', { serviceWorkers: 'block' });
    let count = 0;
    await phone.route(/messages\?limit=100$/, async (route) => {
      if (!route.request().url().includes(`conversations/${room.id}/`)) return route.fallback();
      const n = count++;
      if (n > 1) return route.fallback();
      if (n !== good) return route.abort();
      const response = await route.fetch();
      await phone.waitForTimeout(500); // もう 1 つが失敗した後に、成功する
      return route.fulfill({ response });
    });
    await openRoom(phone, room);
    expect(count).toBeGreaterThan(1);
    // 線も、正しい位置に引く
    await expect(phone.locator('.newline + .m p')).toHaveText('未読 1');
    await expect(said(phone, '未読 1')).toBeInViewport();
  });
}
