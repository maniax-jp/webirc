// 送る: 入力欄の操作
import { Irc } from '../../lib/irc.ts';
import { arrived, expect, openRoom, said, site, test, texts, unique } from '../../lib/site.ts';

test('T70 PC は Enter で送信し、Shift+Enter で改行する', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  const field = pc.locator('.compose textarea');
  await expect(field).toBeFocused();
  await pc.keyboard.type('1 行目');
  await pc.keyboard.press('Shift+Enter');
  await pc.keyboard.type('2 行目');
  await expect(field).toHaveValue('1 行目\n2 行目');
  await pc.keyboard.press('Enter');
  await expect(field).toHaveValue('');
  await kuro.wait(/ :2 行目$/);
  expect(kuro.heard(room.name)).toEqual(['1 行目', '2 行目']);
  await expect.poll(() => texts(pc)).toEqual(['1 行目', '2 行目']);
  await expect(pc.locator('.pending')).toHaveCount(0);
});

test('T70 変換を確定する Enter では送信しない', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  const field = pc.locator('.compose textarea');
  await expect(field).toBeFocused();
  // Windows と Mac の Chrome: 変換中の Enter が、isComposing の付いた形で届く
  const cdp = await pc.context().newCDPSession(pc);
  await cdp.send('Input.imeSetComposition', { text: 'かんじ', selectionStart: 3, selectionEnd: 3 });
  const enter = { key: 'Enter', code: 'Enter', windowsVirtualKeyCode: 229 };
  await cdp.send('Input.dispatchKeyEvent', { type: 'rawKeyDown', ...enter });
  await cdp.send('Input.insertText', { text: '漢字' });
  await cdp.send('Input.dispatchKeyEvent', { type: 'keyUp', ...enter });
  await expect(field).toHaveValue('漢字');
  // Mac の Safari: 確定した後に、keyCode が 229 の Enter が届く
  await field.dispatchEvent('keydown', { key: 'Enter', keyCode: 229, bubbles: true, cancelable: true });
  await expect(field).toHaveValue('漢字');
  // 変換が終わった後の Enter では、送信する
  await pc.keyboard.press('Enter');
  await kuro.wait(/ :漢字$/);
  expect(kuro.heard(room.name)).toEqual(['漢字']);
});

test('T70 iPhone は改行キーで改行し、ボタンで送信する', async ({ kuro, room, phone }) => {
  await openRoom(phone, room);
  const field = phone.locator('.compose textarea');
  await field.tap();
  await phone.keyboard.type('1 行目');
  await phone.keyboard.press('Enter');
  await phone.keyboard.type('2 行目');
  await expect(field).toHaveValue('1 行目\n2 行目');
  await phone.getByRole('button', { name: '送信' }).tap();
  await kuro.wait(/ :2 行目$/);
  expect(kuro.heard(room.name)).toEqual(['1 行目', '2 行目']);
  // 続けて書けるように、キーボードを閉じない
  await expect(field).toBeFocused();
});

test('T70 さかのぼっていても、送ると、送った発言が見えるところに移る', async ({ kuro, room, api, phone }) => {
  await kuro.flood(
    room.name,
    Array.from({ length: 300 }, (_, i) => `発言 ${i + 1}`),
  );
  await arrived(api, room, '発言 300');
  await api.read(room.id);
  const latest = phone.getByRole('button', { name: '最新へ' });
  const send = async (text: string) => {
    await expect(latest).toBeVisible();
    await phone.locator('.compose textarea').fill(text);
    await phone.getByRole('button', { name: '送信' }).tap();
    await expect(said(phone, text)).toBeInViewport();
    await expect(latest).toBeHidden();
    await kuro.wait(new RegExp(` :${text}$`));
  };
  await openRoom(phone, room);
  await phone.locator('.log').evaluate((log) => {
    log.scrollTop = -600;
  });
  await send('さかのぼったまま送る');
  // 検索などから、過去の発言を開いているとき
  const path = `conversations/${room.id}/messages?limit=250`;
  const { messages } = await api.call<{ messages: { id: number }[] }>('GET', path);
  await phone.goto(`${site}#/c/${room.id}/${messages[0]?.id}`);
  await send('過去の発言を開いたまま送る');
});

test('T16 6 行以上のときだけ、送る前に確かめる。空行は送らない', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  const field = pc.locator('.compose textarea');
  const ask = pc.locator('.compose .ask');
  await field.fill('1\n2\n\n3\n4\n5');
  await field.press('Enter');
  await kuro.wait(/ :5$/);
  expect(kuro.heard(room.name)).toEqual(['1', '2', '3', '4', '5']);

  await field.fill('い\nろ\nは\nに\nほ\nへ');
  await field.press('Enter');
  await expect(ask).toContainText('6 行を続けて送ります');
  await ask.getByRole('button', { name: 'やめる' }).click();
  await expect(ask).toHaveCount(0);
  await expect(field).toHaveValue('い\nろ\nは\nに\nほ\nへ');
  await field.press('Enter');
  await ask.getByRole('button', { name: '送る' }).click();
  await kuro.wait(/ :へ$/);
  expect(kuro.heard(room.name).slice(5)).toEqual(['い', 'ろ', 'は', 'に', 'ほ', 'へ']);
});

test('T23 JIS で送れない文字を示し、置き換えるか直すかを選べる', async ({ kuro, api, phone }) => {
  const name = unique('#jis');
  await kuro.join(name);
  const id = await api.join(name, 'sub'); // sub は、JIS で話すネットワークにしてある
  await openRoom(phone, { id });
  const field = phone.locator('.compose textarea');
  const send = phone.getByRole('button', { name: '送信' });
  const heard = () =>
    kuro.heard(name).map((t) => new TextDecoder('iso-2022-jp').decode(Buffer.from(t, 'latin1')));
  await field.fill('ありがとう♥ 森鷗外より');
  await send.tap();
  const pending = phone.locator('.pending');
  await expect(pending).toContainText('「♥ 鷗」は sub では送れません');
  await pending.getByRole('button', { name: '直す' }).tap();
  await expect(pending).toHaveCount(0);
  await expect(field).toHaveValue('ありがとう♥ 森鷗外より');
  await send.tap();
  await pending.getByRole('button', { name: '置き換えて送る' }).tap();
  await expect(said(phone, 'ありがとう〓 森〓外より')).toBeVisible();
  await expect(pending).toHaveCount(0);
  await expect.poll(heard).toEqual(['ありがとう〓 森〓外より']);
  await api.call('DELETE', `conversations/${id}`);
});

test('T60 命令の返事は、打った会話に出る。知らない命令は、送らずに知らせる', async ({ kuro, room, pc }) => {
  await openRoom(pc, room);
  const type = async (text: string) => {
    await pc.keyboard.type(text);
    await pc.keyboard.press('Enter');
  };
  await expect(pc.locator('.compose textarea')).toBeFocused();
  await type(`/whois ${kuro.nick}`);
  await expect(pc.locator('.m.reply').first()).toContainText(`${kuro.nick} は `);
  await expect(pc.locator('.m.reply', { hasText: '参加しているチャンネル' })).toContainText(room.name);
  await type('/hoge');
  await expect(pc.locator('.pending .ask')).toContainText('知らない命令です: /hoge');
  await pc.locator('.pending').getByRole('button', { name: '取り消す' }).click();
  await type('//hoge は、命令ではない');
  await kuro.wait(/ :\/hoge は、命令ではない$/);
  await type('/me は席を立った');
  await expect(pc.locator('.m.k-action p')).toHaveText('* Taro は席を立った');
  await kuro.wait(/ACTION は席を立った/);
  expect(kuro.heard(room.name)).toEqual(['/hoge は、命令ではない', '\x01ACTION は席を立った\x01']);
  // 返事は保存しないので、開き直すと消える
  await pc.reload();
  await expect(said(pc, '/hoge は、命令ではない')).toBeVisible();
  await expect(pc.locator('.m.reply')).toHaveCount(0);
});

/** nick が「ha」で始まる 2 人を呼び、後の人から順に発言させる */
async function callTwo(room: { name: string }): Promise<[Irc, Irc]> {
  const pair = await Promise.all([Irc.connect(unique('hazu')), Irc.connect(unique('haya'))]);
  for (const irc of pair) await irc.join(room.name);
  return pair;
}

test('T61 PC では、Tab で nick を補完する。最近発言した人から順に出る', async ({ kuro, room, pc }) => {
  const [hazu, haya] = await callTwo(room);
  await openRoom(pc, room);
  haya.say(room.name, '先に話した');
  await said(pc, '先に話した').waitFor();
  hazu.say(room.name, '後に話した');
  await said(pc, '後に話した').waitFor();
  const field = pc.locator('.compose textarea');
  await expect(pc.locator('.members li')).toHaveCount(4);
  await pc.keyboard.type('ha');
  for (const [key, nick] of [
    ['Tab', hazu.nick],
    ['Tab', haya.nick],
    ['Tab', hazu.nick],
    ['Shift+Tab', haya.nick],
  ] as const) {
    await pc.keyboard.press(key);
    await expect(field).toHaveValue(`${nick}: `);
  }
  await pc.keyboard.type('それは ku');
  await pc.keyboard.press('Tab');
  await expect(field).toHaveValue(`${haya.nick}: それは ${kuro.nick} `);
  await pc.keyboard.type('zzz');
  await pc.keyboard.press('Tab'); // 候補がなくても、欄から出ない
  await expect(field).toBeFocused();
  await field.fill('');

  // 話す順が変わると、候補の順も変わる
  haya.say(room.name, 'また話した');
  await said(pc, 'また話した').waitFor();
  await pc.keyboard.type('ha');
  await pc.keyboard.press('Tab');
  await expect(field).toHaveValue(`${haya.nick}: `);

  // 変換している間は、何もしない
  await field.fill('');
  const cdp = await pc.context().newCDPSession(pc);
  await cdp.send('Input.imeSetComposition', { text: 'ha', selectionStart: 2, selectionEnd: 2 });
  await pc.keyboard.press('Tab');
  await expect(field).toHaveValue('ha');
  for (const irc of [hazu, haya]) irc.close();
});

test('T61 iPhone では、入力欄の上に出る候補から選べる', async ({ room, phone }) => {
  const [hazu, haya] = await callTwo(room);
  await openRoom(phone, room);
  for (const irc of [haya, hazu]) {
    irc.say(room.name, `${irc.nick} です`);
    await said(phone, `${irc.nick} です`).waitFor();
  }
  const field = phone.locator('.compose textarea');
  const offered = phone.locator('.offered button');
  await field.tap();
  await phone.keyboard.type('ha');
  await expect(offered).toHaveText([hazu.nick, haya.nick]);
  await phone.keyboard.type('y');
  await expect(offered).toHaveText([haya.nick]);
  await offered.tap();
  await expect(field).toHaveValue(`${haya.nick}: `);
  await expect(field).toBeFocused();
  await expect(offered).toHaveCount(0);
  await phone.keyboard.type('はい');
  await expect(offered).toHaveCount(0);
  for (const irc of [hazu, haya]) irc.close();
});

test('T62 書きかけの文は、閉じても会話ごとに残り、送ると消える', async ({ kuro, room, api, phone }) => {
  const other = unique('#t');
  const id = await api.join(other);
  const field = (page = phone) => page.locator('.compose textarea');
  await openRoom(phone, room);
  await field().fill('書きかけ 1');
  await openRoom(phone, { id });
  await expect(field()).toHaveValue('');
  await field().fill('書きかけ 2\n2 行目');
  const context = phone.context();
  await phone.close();

  const again = await context.newPage();
  await again.goto(site);
  await openRoom(again, { id });
  await expect(field(again)).toHaveValue('書きかけ 2\n2 行目');
  await openRoom(again, room);
  await expect(field(again)).toHaveValue('書きかけ 1');
  await again.getByRole('button', { name: '送信' }).tap();
  await kuro.wait(/ :書きかけ 1$/);
  await expect(field(again)).toHaveValue('');
  await again.reload();
  await expect(said(again, '書きかけ 1')).toBeVisible();
  await expect(field(again)).toHaveValue('');
  await api.call('DELETE', `conversations/${id}`);
});
