// webirc を止めたり、作り直したりする
import { docker, expect, openRoom, recreate, said, site, test, unique } from '../../lib/site.ts';

test('T41 発言の直後に強制終了しても、直前の発言まで残っている', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  kuro.say(room.name, ...Array.from({ length: 50 }, (_, i) => `直前 ${i + 1}`));
  await said(pc, '直前 50').waitFor();
  docker('kill', 'webirc');
  docker('start', 'webirc');
  const again = await pc.context().newPage();
  await expect(async () => {
    await openRoom(again, room);
    await expect(said(again, '直前 50')).toBeVisible();
  }).toPass({ timeout: 20_000 });
});

test('T93 コンテナを作り直しても、ログインが続く', async ({ room, kuro, phone }) => {
  await openRoom(phone, room);
  recreate('webirc');
  // 開いたままの画面は、つなぎ直して、また届くようになる
  await kuro.wait(new RegExp(` JOIN :?${room.name}$`), 20_000);
  kuro.say(room.name, '作り直した後');
  await expect(said(phone, '作り直した後')).toBeVisible({ timeout: 15_000 });
  // 開き直しても、ログインの画面にならない
  const again = await phone.context().newPage();
  await again.goto(site);
  await expect(again.locator('.row', { hasText: room.name })).toBeVisible();
});

test('T78 IRC が切れている間に送ると、送れないことがすぐわかり、文が残る', async ({ room, pc, api }) => {
  await openRoom(pc, room);
  docker('stop -t 0', 'irc');
  try {
    await expect(pc.locator('.list .notice', { hasText: 'main に再接続しています' })).toBeVisible();
    await pc.keyboard.type('切れている間の発言');
    await pc.keyboard.press('Enter');
    await expect(pc.locator('.pending .ask')).toContainText('IRC につながっていません', { timeout: 1000 });
    await expect(pc.locator('.pending p')).toHaveText('切れている間の発言');
  } finally {
    docker('start', 'irc');
  }
  // つながったら、再送できる
  await expect(pc.locator('.list .notice')).toHaveCount(0, { timeout: 25_000 });
  await expect(pc.locator('.main > .notice')).toHaveCount(0); // 参加し直すのを待つ
  await pc.getByRole('button', { name: '再送' }).click();
  await expect(pc.locator('.pending')).toHaveCount(0);
  const { messages } = await api.call<{ messages: { body: string }[] }>(
    'GET',
    `conversations/${room.id}/messages`,
  );
  expect(messages.filter((m) => m.body === '切れている間の発言')).toHaveLength(1);
});

test('T9 IRC サーバが起動し直すと、操作しなくても、元のチャンネルに戻る', async ({ room, pc, api }) => {
  await openRoom(pc, room);
  docker('restart -t 0', 'irc');
  await expect(pc.locator('.m.sys', { hasText: 'IRC から切断されました' })).toBeVisible();
  await expect(pc.locator('.list .notice', { hasText: 'main に再接続しています' })).toBeVisible();
  // 画面から参加したチャンネルも、キーの要るチャンネルも、もう 1 つのネットワークも戻る
  await expect(pc.locator('.list .notice')).toHaveCount(0, { timeout: 25_000 });
  const after = pc.locator('.m.sys:has-text("IRC から切断されました") ~ .m.sys');
  await expect(after.filter({ hasText: 'Taro が参加' })).toBeVisible();
  await expect(pc.locator('.main > .notice')).toHaveCount(0);
  await expect(pc.locator('.row.out')).toHaveCount(0);
  for (const name of ['#雑談', '#合言葉', '#予備', room.name]) {
    await expect(pc.locator('.row', { hasText: name })).toBeVisible();
  }
  expect(
    (await api.call<{ members: unknown[] }>('GET', `conversations/${room.id}/members`)).members,
  ).toHaveLength(1);
});

test('T24 作り直した後も、画面から参加したチャンネルに入り、退出したチャンネルには入らない', async ({
  kuro,
  api,
  phone,
}) => {
  const [stay, left] = [unique('#stay'), unique('#left')];
  const ids: string[] = [];
  for (const name of [stay, left]) {
    await kuro.join(name);
    await phone.goto(`${site}#/join`);
    await phone.getByLabel('チャンネル名').fill(name);
    await phone.getByRole('button', { name: '参加する' }).tap();
    await expect(phone.locator('.title h1')).toHaveText(name);
    ids.push(phone.url().split('/').at(-1) as string);
  }
  await phone.getByRole('link', { name: '参加者とチャンネルの設定' }).tap();
  await phone.getByRole('button', { name: '退出する' }).tap();
  await phone.locator('.ask').getByRole('button', { name: '退出する' }).tap();
  await kuro.wait(new RegExp(`^:Taro!.* PART ${left}`));
  kuro.lines.length = 0;
  recreate('webirc');
  await kuro.wait(new RegExp(`^:Taro!.* JOIN :?${stay}$`), 20_000);
  await kuro.join('#雑談');
  expect(await kuro.wait(/ 353 .* #雑談 /)).toMatch(/[ :@]Taro( |$)/);
  await phone.goto(site);
  await expect(phone.locator('.row', { hasText: stay })).toBeVisible();
  await expect(phone.locator('.row', { hasText: '#合言葉' })).toBeVisible();
  await expect(phone.locator('.row', { hasText: left })).toHaveCount(0);
  expect(kuro.lines.filter((l) => l.startsWith(':Taro!') && l.includes(left))).toEqual([]);
  await api.call('DELETE', `conversations/${ids[0]}`);
});
