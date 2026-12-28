// 会話の操作: 参加、退出、トピック、参加者、1 対 1
import type { Page } from '@playwright/test';
import { Irc } from '../../lib/irc.ts';
import { arrived, expect, openRoom, said, site, test, unique } from '../../lib/site.ts';

const row = (page: Page, name: string) => page.locator('.row', { hasText: name });
const notice = (page: Page) => page.locator('.main > .notice');
/** 参加者の一覧を、画面に出ている順に返す */
const people = (page: Page) => page.locator('.members li, .people li').allTextContents();

test('T67 画面からチャンネルに参加し、退出する', async ({ kuro, phone }) => {
  const name = unique('#new');
  await kuro.join(name);
  await phone.goto(site);
  await phone.getByRole('link', { name: 'チャンネルに参加' }).first().tap();
  await phone.getByLabel('チャンネル名').fill(name.slice(1)); // 「#」は省ける
  await phone.getByRole('button', { name: '参加する' }).tap();
  await expect(phone.locator('.title h1')).toHaveText(name);
  await kuro.wait(new RegExp(`^:Taro!.* JOIN :?${name}$`));
  // 参加の画面には戻らず、一覧に戻る
  await phone.getByRole('button', { name: '戻る' }).tap();
  await expect(row(phone, name)).toBeVisible();

  await row(phone, name).tap();
  await phone.getByRole('link', { name: '参加者とチャンネルの設定' }).tap();
  await phone.getByRole('button', { name: '退出する' }).tap();
  await phone.locator('.ask').getByRole('button', { name: '退出する' }).tap();
  await kuro.wait(new RegExp(`^:Taro!.* PART ${name}`));
  await expect(phone.locator('.list')).toBeVisible();
  await expect(row(phone, name)).toHaveCount(0);
});

test('T67 参加できないときは、理由が出る', async ({ kuro, pc }) => {
  const [locked, closed] = [unique('#key'), unique('#inv')];
  await kuro.join(locked);
  await kuro.join(closed);
  kuro.send(`MODE ${locked} +k himitsu`, `MODE ${closed} +i`);
  await kuro.wait(new RegExp(` MODE ${closed} `));
  await pc.goto(`${site}#/join`);
  const [name, key] = [pc.getByLabel('チャンネル名'), pc.getByLabel(/^キー/)];
  const join = pc.getByRole('button', { name: '参加する' });
  await expect(name).toBeFocused();
  await expect(join).toBeDisabled();
  for (const [channel, reason] of [
    [closed, '招待が必要です'],
    [locked, 'キーが違います'],
    ['#a b', 'チャンネル名は # で始めてください。空白とカンマは使えません'],
  ] as const) {
    await name.fill(channel);
    await join.click();
    await expect(notice(pc).or(pc.locator('.page .notice'))).toContainText(reason);
  }
  await name.fill(locked);
  await key.fill('himitsu');
  await key.press('Enter');
  await expect(pc.locator('.title h1')).toHaveText(locked);
});

test('T25 キックされると、理由が出て、押せば戻れる', async ({ kuro, api, phone }) => {
  const name = unique('#kick');
  await kuro.join(name);
  const id = await api.join(name);
  await openRoom(phone, { id });
  kuro.send(`KICK ${name} Taro :少し頭を冷やして`);
  await expect(notice(phone)).toContainText(`${kuro.nick} にキックされました: 少し頭を冷やして`);
  await expect(phone.locator('.m.sys').last()).toHaveText(/ が Taro をキック\(少し頭を冷やして\)$/);
  // 自動では戻らない
  kuro.lines.length = 0;
  await phone.waitForTimeout(1_500);
  expect(kuro.lines.filter((l) => l.includes(' JOIN '))).toEqual([]);
  await notice(phone).getByRole('button', { name: '参加' }).tap();
  await kuro.wait(new RegExp(`^:Taro!.* JOIN :?${name}$`));
  await expect(notice(phone)).toHaveCount(0);
  await api.call('DELETE', `conversations/${id}`);
});

test('T63 1 対 1 の会話を、読んで、返して、閉じる', async ({ kuro, phone }) => {
  await phone.goto(site);
  await expect(phone.locator('.row').first()).toBeVisible();
  kuro.say('Taro', 'ちょっといいですか');
  const talk = row(phone, kuro.nick);
  await expect(talk.locator('.net')).toHaveText('1対1');
  await expect(talk.locator('.badge')).toHaveText('1');
  await talk.tap();
  await expect(said(phone, 'ちょっといいですか')).toBeVisible();
  await phone.locator('.compose textarea').fill('どうぞ');
  await phone.getByRole('button', { name: '送信' }).tap();
  await kuro.wait(/ PRIVMSG kuro\S+ :どうぞ$/);

  // 閉じると一覧から消え、また届くと、前の発言も残ったまま戻る
  await phone.getByRole('link', { name: '参加者とチャンネルの設定' }).tap();
  await phone.getByRole('button', { name: 'この会話を閉じる' }).tap();
  await expect(phone.locator('.list')).toBeVisible();
  await expect(talk).toHaveCount(0);
  kuro.say('Taro', 'もう一つだけ');
  await expect(talk.locator('.badge')).toHaveText('1');
  await talk.tap();
  await expect(phone.locator('.log .m:not(.sys) p')).toHaveText([
    'ちょっといいですか',
    'どうぞ',
    'もう一つだけ',
  ]);
});

test('T63 閉じた 1 対 1 の会話も、番号がわかれば読めて、開き直せる', async ({ kuro, api, pc }) => {
  const { id } = await api.call<{ id: number }>('POST', 'join', { network: 'main', nick: kuro.nick });
  kuro.say('Taro', '前の話');
  await arrived(api, { id }, '前の話');
  await api.call('DELETE', `conversations/${id}`);
  await pc.goto(`${site}#/c/${id}`);
  await expect(pc.locator('.title h1')).toHaveText(kuro.nick);
  await expect(said(pc, '前の話')).toBeVisible();
  await expect(pc.locator('.compose')).toHaveCount(0);
  await notice(pc).getByRole('button', { name: '開く' }).click();
  await expect(pc.locator('.compose')).toBeVisible();
  await expect(row(pc, kuro.nick)).toBeVisible();
});

test('T66 参加者の一覧が、その場で変わる', async ({ kuro, room, phone, pc }) => {
  await phone.goto(`${site}#/c/${room.id}/info`);
  await openRoom(pc, room);
  const both = async (want: string[]) => {
    await expect.poll(() => people(phone)).toEqual(want);
    await expect.poll(() => people(pc)).toEqual(want);
  };
  await both(['Taro', kuro.nick]);
  const aoi = await Irc.connect(unique('aoi'));
  await aoi.join(room.name);
  await both(['Taro', aoi.nick, kuro.nick]);
  // 名前を変えると、名前の順に並び直す
  const renamed = unique('zun');
  aoi.send(`NICK ${renamed}`);
  await both(['Taro', kuro.nick, renamed]);
  // 権限を渡すと、「オペ」に入る
  await openRoom(pc, room);
  await pc.locator('.compose textarea').fill(`/mode +o ${renamed}`);
  await pc.keyboard.press('Enter');
  const ops = (page: Page) => page.locator('section', { has: page.getByText(/^オペ /) }).locator('li');
  for (const page of [phone, pc]) await expect(ops(page)).toHaveText(['Taro', renamed]);
  aoi.close();
  await both(['Taro', kuro.nick]);
  // 名前を押すと、1 対 1 の会話を始められる
  await pc.locator('.members').getByRole('button', { name: kuro.nick }).click();
  await expect(pc.locator('.title h1')).toHaveText(kuro.nick);
});

test('T67 トピックを変える。権限がなければ、理由が出る', async ({ kuro, room, api, phone, pc }) => {
  await openRoom(pc, room);
  await phone.goto(`${site}#/c/${room.id}/info`);
  const change = phone.getByRole('button', { name: '変更する' });
  await change.tap();
  await phone.locator('textarea').fill('今日の話題 https://example.com/a');
  await change.tap();
  await expect(phone.locator('.full-topic')).toHaveText('今日の話題 https://example.com/a');
  await expect(phone.locator('.full-topic a')).toHaveAttribute('href', 'https://example.com/a');
  await expect(pc.locator('.head .topic')).toHaveText('今日の話題 https://example.com/a');
  expect(await kuro.wait(/ TOPIC /)).toMatch(/ :今日の話題 https:\/\/example\.com\/a$/);

  // 書いている間に、ほかの人が変えても、書いた文は残る
  await change.tap();
  await phone.locator('textarea').fill('書いている途中');
  kuro.send(`TOPIC ${room.name} :先に変えた`);
  await expect(pc.locator('.head .topic')).toHaveText('先に変えた');
  await expect(phone.locator('textarea')).toHaveValue('書いている途中');
  await phone.getByRole('button', { name: 'やめる' }).tap();
  await expect(phone.locator('.full-topic')).toHaveText('先に変えた');

  // kuro が作ったチャンネルでは、オペだけがトピックを変えられるようにしておく
  const name = unique('#ops');
  await kuro.join(name);
  kuro.send(`MODE ${name} +t`);
  const id = await api.join(name);
  await phone.goto(`${site}#/c/${id}/info`);
  await change.tap();
  await phone.locator('textarea').fill('勝手に変える');
  await change.tap();
  await expect(phone.locator('.page .notice')).toHaveText('トピックを変えられません: オペ権限がありません');
  await expect(phone.locator('textarea')).toHaveValue('勝手に変える'); // 書いた文は残る
  await api.call('DELETE', `conversations/${id}`);
});

test('T83 PC では、見出しのベルから、通知の範囲を変えられる', async ({ room, pc, phone }) => {
  await openRoom(pc, room);
  const bell = pc.getByRole('button', { name: '通知の範囲' });
  await bell.click();
  const menu = pc.locator('.menu');
  await expect(menu.getByLabel('キーワードだけ')).toBeChecked();
  await menu.getByLabel('なし').check();
  await pc.keyboard.press('Escape');
  await expect(menu).toBeHidden();
  await phone.goto(`${site}#/c/${room.id}/info`);
  await expect(phone.getByLabel('なし')).toBeChecked();
});
