// 端末ごとの見た目: 明るさ、密度、入退室を出すか
import { chromium, type Locator, type Page } from '@playwright/test';
import { Irc } from '../../lib/irc.ts';
import { arrived, expect, openRoom, said, site, test, unique } from '../../lib/site.ts';

const background = (page: Page) => page.evaluate(() => getComputedStyle(document.body).backgroundColor);
/** 長い文の最後を打っているとき、上の端で切れている行の高さと、下に隠れている高さ */
const hidden = (field: Locator) =>
  field.evaluate((f) => {
    const line = Number.parseFloat(getComputedStyle(f).lineHeight);
    const above = f.scrollTop % line;
    return Math.max(Math.min(above, line - above), f.scrollHeight - f.clientHeight - f.scrollTop);
  });
const white = 'rgb(255, 255, 255)';
const black = 'rgb(21, 23, 26)';

test('T68 明るさは OS に従い、手動で選ぶと、その端末だけに効いて、開き直しても残る', async ({
  open,
  phone,
}) => {
  const page = await open('phone', { colorScheme: 'dark' });
  await page.goto(`${site}#/settings`);
  await expect(page.getByLabel('自動')).toBeChecked();
  expect(await background(page)).toBe(black);
  await page.emulateMedia({ colorScheme: 'light' });
  expect(await background(page)).toBe(white);

  await page.getByLabel('ダーク').check();
  await expect.poll(() => background(page)).toBe(black);
  // アプリの枠の色も合わせる
  const frame = page.locator('meta[name="theme-color"][media*="light"]');
  await expect(frame).toHaveAttribute('content', '#15171a');
  await page.goto(`${site}#/`);

  // 画面のプログラムが動き出す前から、選んだ明るさで描く
  await page.route('**/assets/*.js', () => {});
  await page.evaluate(() => navigator.serviceWorker.getRegistration().then((r) => r?.unregister()));
  await page.reload({ waitUntil: 'commit' });
  await page.locator('#app').waitFor({ state: 'attached' });
  expect(await page.locator('#app > *').count()).toBe(0);
  expect(await background(page)).toBe(black);
  await page.unroute('**/assets/*.js');
  await page.goto(`${site}#/settings`);
  await page.reload();
  await expect(page.getByLabel('ダーク')).toBeChecked();

  // ほかの端末は変わらない
  await phone.goto(`${site}#/settings`);
  await expect(phone.getByLabel('自動')).toBeChecked();
  expect(await background(phone)).toBe(white);
  await page.getByLabel('自動').check();
  await expect.poll(() => background(page)).toBe(white);
  await expect(frame).toHaveAttribute('content', '#ffffff');
});

/** 文字と背景の濃淡の比が 4.5 に足りない部品を返す。押せない部品は除く */
const faint = (page: Page) =>
  page.evaluate(() => {
    type Color = [number, number, number, number];
    const parse = (text: string): Color => {
      const [r = 0, g = 0, b = 0, a = 1] = (text.match(/[\d.]+/g) ?? []).map(Number);
      return [r, g, b, a];
    };
    const over = (top: Color, under: Color): Color => {
      const mix = (i: 0 | 1 | 2) => top[i] * top[3] + under[i] * (1 - top[3]);
      return [mix(0), mix(1), mix(2), 1];
    };
    const light = ([r, g, b]: Color) => {
      const [x = 0, y = 0, z = 0] = [r, g, b].map((v) => {
        const c = v / 255;
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * x + 0.7152 * y + 0.0722 * z;
    };
    const found = new Set<string>();
    const check = (e: Element, color: string, name: string) => {
      let opacity = 1;
      const layers: Color[] = [];
      for (let p: Element | null = e; p; p = p.parentElement) {
        const style = getComputedStyle(p);
        opacity *= Number(style.opacity);
        layers.push(parse(style.backgroundColor));
      }
      const back = layers.reduceRight((under, top) => over(top, under), [255, 255, 255, 1] as Color);
      const [r, g, b, a] = parse(color);
      const front = over([r, g, b, a * opacity], back);
      const [low = 0, high = 0] = [light(front), light(back)].sort((x, y) => x - y);
      const ratio = (high + 0.05) / (low + 0.05);
      if (ratio < 4.5) found.add(`${name}: ${ratio.toFixed(2)}`);
    };
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) {
      const e = n.parentElement as HTMLElement;
      const style = getComputedStyle(e);
      const shown = e.checkVisibility({ visibilityProperty: true }) && style.fontSize !== '0px';
      if (!n.nodeValue?.trim() || !shown || e.closest(':disabled')) continue;
      const own = [e.parentElement?.className, e.className || e.tagName].filter(Boolean).join(' > ');
      check(e, style.color, `${own}「${n.nodeValue.trim().slice(0, 20)}」`);
    }
    for (const e of document.querySelectorAll<HTMLInputElement>(
      'input:not([type=radio]), textarea, select',
    )) {
      if (e.disabled || !e.checkVisibility()) continue;
      check(e, getComputedStyle(e).color, `欄「${e.ariaLabel}」`);
      if (e.placeholder) check(e, getComputedStyle(e, '::placeholder').color, `例「${e.placeholder}」`);
    }
    return [...found];
  });

test('T68 ライトでもダークでも、文字と背景の濃淡の比が 4.5 以上ある', async ({ kuro, room, api, open }) => {
  kuro.send(`TOPIC ${room.name} :話題 https://example.com/`);
  kuro.say(room.name, 'たろう、これ https://example.com/');
  await arrived(api, room, 'たろう、これ https://example.com/');
  await api.read(room.id);
  const colors = Array.from({ length: 16 }, (_, i) => String(i).padStart(2, '0'));
  // 文字の色だけの指定は、画面の側で読める色に直す。背景も指定してあるものは、送った人の選んだとおりに出す
  kuro.say(room.name, colors.map((c) => `\x03${c}色${c}`).join(' '));
  kuro.say(room.name, `たろう ${colors.map((c) => `\x03${c}色${c}`).join(' ')}`);
  kuro.say(room.name, '\x16反転\x16 \x1f下線', '\x01ACTION がたろうに手を振る\x01');
  kuro.send(`NOTICE ${room.name} :お知らせ`);
  await arrived(api, room, 'お知らせ');
  await api.send(room.id, '自分の発言');
  await arrived(api, room, '自分の発言');

  for (const kind of ['phone', 'pc'] as const) {
    for (const colorScheme of ['light', 'dark'] as const) {
      const page = await open(kind, { colorScheme, serviceWorkers: 'block' });
      const names = ['keywords', 'unread', 'topics', 'search', 'join', 'settings', `c/${room.id}/info`];
      for (const name of ['', ...names, `c/${room.id}`]) {
        await page.goto(`${site}#/${name}`);
        await expect(page.locator('.list, .main').first()).toBeVisible();
        if (name === 'search') {
          await page.getByLabel('探す語句').fill('たろう');
          await expect(page.locator('.result mark').first()).toBeVisible();
        } else if (name === `c/${room.id}`) {
          await expect(said(page, '自分の発言')).toBeVisible();
          // 送れなかった発言
          await page.route('**/send', (route) => route.fulfill({ status: 400, json: { error: '断られた' } }));
          await page.locator('.compose textarea').fill('送れない発言');
          await page.locator('.compose').evaluate((f: HTMLFormElement) => f.requestSubmit());
          await expect(page.locator('.m.stopped')).toBeVisible();
        } else if (names.includes(name) && name !== 'join' && name !== `c/${room.id}/info`) {
          await expect(page.locator('.results, .page').first()).toBeVisible();
        }
        expect(await faint(page), `${kind} の ${colorScheme} の #/${name}`).toEqual([]);
      }
      // 薄い色にすると見つかること(調べ方が働いていること)も確かめる
      await page.evaluate(() => document.documentElement.style.setProperty('--text-sub', '#777d85'));
      expect((await faint(page)).join()).toContain('topic');
      await page.close();
    }
  }
});

// 見本(.tmp/mock)と、文の長さと並びが同じ会話。[時刻, nick, 本文]
const sample: ([string, string, string] | 'day' | 'unread')[] = [
  ['21:40', 'hayato', '鍋にした。白菜が高い'],
  ['21:42', 'nagi', '丸ごと買って使い切るしかない'],
  ['21:55', 'zun', '帰省のきっぷ、ようやく取れた'],
  ['21:56', 'koume', 'お土産よろしく'],
  ['22:03', 'kuro', '洗剤を買いに行ったら売り切れてた'],
  ['22:04', 'tanuki', 'みんな考えることは同じ'],
  ['22:06', 'kuro', '重曹でがんばる'],
  [
    '22:30',
    'yuki_',
    '忘年会の前に本屋に寄りたい人いる? 駅前に新しくできたところ、漫画の品ぞろえがすごいらしい。17時半に入れば1時間は見られると思う',
  ],
  ['22:32', 'hazuki', '行く'],
  ['22:33', 'sora', '自分も行く。現地集合で'],
  ['22:35', 'yuki_', '了解。着いたらここに書くね'],
  ['23:52', 'hiro', '明日で仕事納めの人いる?'],
  ['23:54', 'zun', '自分は30日まで'],
  ['23:55', 'hiro', '強く生きて'],
  'day',
  ['08:14', 'sora', 'おはよう。電車すいてて快適'],
  ['12:31', 'hiro', '仕事納めた!'],
  ['12:33', 'nagi', 'おつかれさま'],
  ['19:46', 'tanuki', 'コタツから出られない'],
  ['19:48', 'hazuki', '出なくていい理由を探そう'],
  ['19:52', 'kuro', 'ラーメン食べに行くか迷ってる'],
  ['19:52', 'kuro', '外 3 度らしい'],
  ['19:53', 'tanuki', '行かない理由ができたな'],
  ['20:10', 'Taro', 'サーバの証明書を更新したので、つながらない人がいたら教えてください'],
  ['20:12', 'yuki_', 'いつもありがとう。こっちは大丈夫'],
  ['20:31', 'hazuki', '年賀状、今年はもう出さないことにした'],
  ['20:33', 'yuki_', 'うちも去年でやめたな。代わりに IRC で挨拶する'],
  ['20:58', 'kuro', '大掃除おわった'],
  ['20:58', 'kuro', '換気扇だけ見なかったことにした'],
  ['20:59', 'yuki_', 'それが本体では'],
  ['21:01', '', ''], // tanuki が参加し、rin が退出
  ['21:02', 'tanuki', 'おつー。これ見て笑った https://youtu.be/xxxxxxxxxxx'],
  ['21:05', 'kuro', '懐かしすぎる。最初の動画だっけ'],
  'unread',
  ['21:12', 'hazuki', 'たろう、明日の集合って19時で合ってる?'],
  ['21:12', 'hazuki', '店の名前も教えてほしい'],
  ['21:13', 'kuro', '駅前のいつものとこ'],
  ['21:13', 'BOT_GATEWAY', 'rin: 自分は少し遅れます'],
];

/** 見本の会話を、この端末だけに見せる。時刻や入退室は、本物の会話では思いどおりにできない */
async function showSample(page: Page, conv: number, readId: number): Promise<void> {
  const start = sample.indexOf('unread');
  const messages: object[] = [];
  let date = '2026-12-27';
  let id = readId - start * 2; // 既読の分は readId 以下、未読の分は readId より大きくする
  for (const [i, line] of sample.entries()) {
    if (line === 'day') date = '2026-12-28';
    if (i === start) id = readId;
    if (typeof line === 'string') continue;
    const [clock, nick, body] = line;
    const common = { conv, time: Date.parse(`${date}T${clock}:00+09:00`) };
    if (nick) {
      const highlight = body.includes('たろう');
      messages.push({ ...common, id: ++id, kind: 'privmsg', nick, body, self: nick === 'Taro', highlight });
    } else {
      messages.push({ ...common, id: ++id, kind: 'join', nick: 'tanuki', body: '' });
      messages.push({ ...common, id: ++id, kind: 'part', nick: 'rin', body: '' });
    }
  }
  await page.route(`**/conversations/${conv}/messages*`, (route) =>
    route.fulfill({ json: { messages, older: false, newer: false } }),
  );
  await page.route(`**/conversations/${conv}/read`, (route) => route.fulfill({ json: {} }));
}

/** 欄の中に、全体が入っている発言の数 */
const visible = (page: Page) =>
  page.locator('.log').evaluate((log) => {
    const { top, bottom } = log.getBoundingClientRect();
    return [...log.querySelectorAll('.m:not(.sys)')].filter((m) => {
      const box = m.getBoundingClientRect();
      return box.top >= top - 0.5 && box.bottom <= bottom + 0.5;
    }).length;
  });

test('T69 高密度にすると、見本と同じ会話で、iPhone に 24 件以上、PC に 32 件以上入る', async ({
  kuro,
  room,
  api,
  open,
}) => {
  kuro.send(`TOPIC ${room.name} :忘年会は 12/29(火) 19時 駅前。遅れる人は連絡を`);
  kuro.say(room.name, '既読の発言');
  await arrived(api, room, '既読の発言');
  await api.read(room.id);
  const { readId } = await api.call<{ readId: number }>('GET', `conversations/${room.id}`);
  kuro.say(room.name, '未読の発言');
  await arrived(api, room, '未読の発言');
  for (const [kind, least, before] of [
    ['phone', 24, 15],
    ['pc', 32, 22],
  ] as const) {
    // 部品を端末に置く仕組みが動いていると、返事を差し替えられない
    const page = await open(kind, { serviceWorkers: 'block' });
    await showSample(page, room.id, readId);
    /** 密度を選び、会話を開き直して、画面に入った発言を数える */
    const count = async (density: string) => {
      await page.goto(`${site}#/settings`);
      await page.getByLabel(density).check();
      await page.getByLabel('出す', { exact: true }).check(); // 見本には、入退室の行もある
      await openRoom(page, room);
      await page.reload(); // 読んだことにならないように、開き直して、未読の線を出す
      await expect(said(page, 'rin: 自分は少し遅れます')).toBeInViewport();
      await expect(page.locator('.newline')).toBeInViewport();
      await expect(page.locator('.m.sys')).toHaveText(/tanuki が参加、rin が退出/);
      return visible(page);
    };
    const standard = await count('標準');
    expect(standard, `${kind} の標準`).toBeLessThan(before);
    expect(await count('高密度'), `${kind} の高密度`).toBeGreaterThanOrEqual(least);
    // すべての発言に時刻が付く。文字の大きさは標準と同じ
    for (const time of await page.locator('.m:not(.sys) time').all()) await expect(time).toBeVisible();
    const size = await page
      .locator('.m p')
      .first()
      .evaluate((p) => getComputedStyle(p).fontSize);
    expect(size).toBe(kind === 'phone' ? '16px' : '14.5px');

    expect(await count('標準'), `${kind} を標準に戻した後`).toBe(standard);
    await page.close();
  }
});

test('T121 ほかの人の入退室とモードの変更は、設定で「出す」を選んだ端末にだけ出る', async ({
  kuro,
  api,
  phone,
  pc,
}) => {
  const name = unique('#ev'); // kuro が先に入って、モードを変える権限を持つ
  await kuro.join(name);
  const room = { name, id: await api.join(name) };
  const [aoi, rin] = [await Irc.connect(unique('aoi')), await Irc.connect(unique('rin'))];
  const renamed = unique('ao');
  kuro.say(room.name, '前の発言');
  await arrived(api, room, '前の発言');
  for (const irc of [aoi, rin]) await irc.join(room.name);
  aoi.send(`NICK ${renamed}`, `PART ${room.name} :また明日`);
  await kuro.wait(/ PART /);
  rin.close();
  await kuro.wait(/ QUIT /);
  // 1 回に読み込む数(100)より多く続いても、その前の発言まで読み込む
  for (let i = 0; i < 3; i++) {
    const turns = Array.from({ length: 50 }, (_, n) => `MODE ${room.name} ${n % 2 ? '-' : '+'}m`);
    kuro.send(...turns, `PING mode${i}`);
    await kuro.wait(new RegExp(` PONG .*mode${i}$`), 15_000);
  }
  kuro.say(room.name, '後の発言');
  await arrived(api, room, '後の発言');

  const events = (page: Page) => page.locator('.m.sys');
  const minor = (page: Page) =>
    events(page).filter({ hasText: /モードを変更|また明日|切断|(?<!Taro) が参加/ });
  for (const page of [phone, pc]) {
    await openRoom(page, room);
    await expect(said(page, '前の発言')).toBeVisible();
    await expect(said(page, '後の発言')).toBeVisible();
    await expect(events(page).filter({ hasText: `が ${renamed} に改名` })).toBeVisible();
    await expect(events(page).filter({ hasText: 'Taro が参加' })).toHaveCount(1);
    await expect(minor(page)).toHaveCount(0);
  }

  await phone.goto(`${site}#/settings`);
  await expect(phone.getByLabel('隠す', { exact: true })).toBeChecked();
  await phone.getByLabel('出す', { exact: true }).check();
  await openRoom(phone, room);
  await phone.reload(); // 開き直しても、選んだまま
  await expect(events(phone).filter({ hasText: 'モードを変更' }).last()).toBeVisible();
  await pc.reload();
  await expect(said(pc, '後の発言')).toBeVisible();
  await expect(minor(pc)).toHaveCount(0);
  aoi.close();
  await api.call('DELETE', `conversations/${room.id}`);
});

test('T118 画面の倍率がいくつでも、入力欄のスクロールバーは、入りきらないときだけ出る', async ({
  room,
  session,
}) => {
  // 端数の出る倍率は、端末を真似る設定では再現しない。起動の引数で変える
  for (const scale of [1, 1.6, 1.8, 2.2]) {
    const browser = await chromium.launch({
      channel: 'chromium',
      args: ['--ignore-certificate-errors', `--force-device-scale-factor=${scale}`, '--window-size=1280,900'],
      ignoreDefaultArgs: ['--hide-scrollbars'],
    });
    const context = await browser.newContext({ viewport: null, storageState: session });
    const page = await context.newPage();
    await openRoom(page, room);
    const field = page.locator('.compose textarea');
    const bar = () => field.evaluate((f: HTMLTextAreaElement) => f.offsetWidth - f.clientWidth);
    for (const lines of [0, 1, 2, 3, 4, 5, 6]) {
      await field.fill(Array(lines).fill('行').join('\n'));
      expect(await bar(), `${scale} 倍、${lines} 行`).toBe(0);
    }
    await field.fill(Array(9).fill('行').join('\n'));
    expect(await bar(), `${scale} 倍、9 行`).toBeGreaterThan(0);
    expect(await hidden(field), `${scale} 倍、行の切れ端`).toBeLessThan(1.5);
    await browser.close();
  }
});

test('T118 iPhone で長い文を打つと、打っている行が見え、上下の端に行の切れ端が見えない', async ({
  room,
  phone,
}) => {
  await openRoom(phone, room);
  const field = phone.locator('.compose textarea');
  await field.tap();
  expect(await field.evaluate((f) => f.clientTop)).toBeGreaterThanOrEqual(5); // 枠の線と行の間の余白
  for (let line = 1; line <= 9; line++) {
    await phone.keyboard.type(`${line} 行目`);
    expect(await hidden(field), `${line} 行目`).toBeLessThan(1);
    await phone.keyboard.press('Enter');
  }
  // 前の行を直している間は、そこから動かさない
  await field.evaluate((f: HTMLTextAreaElement) => {
    f.setSelectionRange(0, 0);
    f.scrollTop = 0;
  });
  await phone.keyboard.type('あ');
  expect(await field.evaluate((f) => f.scrollTop)).toBe(0);
});

test('T69 高密度は、その端末だけに効き、どの操作もできる', async ({ kuro, room, api, phone, pc }) => {
  const other = unique('#t');
  const id = await api.join(other);
  await kuro.join(other);
  kuro.send(`TOPIC ${room.name} :今日の話題`);
  kuro.say(room.name, 'たろう、いる?');
  await arrived(api, room, 'たろう、いる?');
  await phone.goto(`${site}#/settings`);
  await phone.getByLabel('高密度').check();
  await expect(phone.locator('html')).toHaveClass('dense');
  await phone.reload();
  await expect(phone.locator('html')).toHaveClass('dense');
  await pc.goto(site);
  await expect(pc.locator('.row').first()).toBeVisible();
  await expect(pc.locator('html')).not.toHaveClass('dense');

  // 一覧から開いて、読んで、送る
  await phone.getByRole('button', { name: '戻る' }).tap();
  const row = phone.locator('.row', { hasText: room.name });
  await expect(row.locator('.badge')).toHaveText('1');
  await expect(row.locator('.last')).toBeVisible();
  await row.tap();
  await expect(said(phone, 'たろう、いる?')).toBeInViewport();
  await expect(phone.locator('.head .topic')).toBeVisible();
  const field = phone.locator('.compose textarea');
  await field.fill(kuro.nick.slice(0, 6));
  await phone.locator('.offered button', { hasText: kuro.nick }).tap();
  await field.pressSequentially('いるよ');
  await phone.getByRole('button', { name: '送信' }).tap();
  await expect(said(phone, `${kuro.nick}: いるよ`)).toBeInViewport();
  await arrived(api, room, `${kuro.nick}: いるよ`);
  await phone.getByRole('link', { name: '参加者とチャンネルの設定' }).tap();
  await expect(phone.locator('.full-topic')).toHaveText('今日の話題');
  await expect(phone.locator('.people li', { hasText: kuro.nick })).toBeVisible();

  // キーワードから開く
  await phone.goto(`${site}#/keywords`);
  await phone.locator('.result', { hasText: room.name }).first().tap();
  await expect(phone.locator('.m.found p')).toHaveText('たろう、いる?');
  await phone.goto(`${site}#/search`);
  await phone.getByRole('button', { name: '絞り込み' }).tap();
  await expect(phone.getByRole('combobox', { name: '会話' })).toBeVisible();
  await api.call('DELETE', `conversations/${id}`);
});
