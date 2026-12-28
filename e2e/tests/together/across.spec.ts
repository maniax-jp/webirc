// 会話をまたぐ一覧と、検索
import type { Page } from '@playwright/test';
import { arrived, expect, openRoom, said, site, test, texts, unique } from '../../lib/site.ts';

const results = (page: Page) => page.locator('.result p');

test('T58 キーワードに一致した発言が、新しい順に並び、押すとその発言が開く', async ({
  kuro,
  room,
  api,
  phone,
  pc,
}) => {
  const mark = unique('印');
  kuro.say(
    room.name,
    `たろう、${mark} の 1`,
    '関係ない話',
    `じろうとたろう、${mark} の除外`,
    `たろう、${mark} の 2`,
  );
  kuro.say(room.name, ...Array.from({ length: 120 }, (_, i) => `流れた話 ${i + 1}`));
  await arrived(api, room, '流れた話 120');
  const own = (page: Page) => results(page).filter({ hasText: mark });
  await phone.goto(site);
  await phone.getByRole('link', { name: 'キーワード' }).tap();
  await expect(own(phone)).toHaveText([
    `${kuro.nick}たろう、${mark} の 2`,
    `${kuro.nick}たろう、${mark} の 1`,
  ]);
  await expect(phone.locator('.result.new', { hasText: mark })).toHaveCount(2);
  await expect(own(phone).first().locator('mark')).toHaveText('たろう');
  await expect(phone.locator('.result', { hasText: mark }).first().locator('.from')).toHaveText(room.name);

  // 開いたままでも、新しいものが加わる
  await pc.goto(`${site}#/keywords`);
  await expect(own(pc)).toHaveCount(2);
  kuro.say(room.name, `たろう、${mark} の 3`);
  await expect(own(pc).first()).toContainText('の 3');

  await phone.locator('.result', { hasText: `${mark} の 1` }).tap();
  const first = said(phone, `たろう、${mark} の 1`);
  await expect(first).toBeInViewport();
  await expect(phone.locator('.m.found')).toContainText(`${mark} の 1`);
  // 戻ると、一覧に戻る
  await phone.goBack();
  await expect(own(phone).first()).toBeVisible();
});

test('T58 一覧の途中から発言を開いて戻ると、同じところに戻る。開き直すと、いちばん上から出る', async ({
  kuro,
  room,
  api,
  phone,
}) => {
  const mark = unique('印');
  const lines = Array.from({ length: 60 }, (_, i) => `たろう、${mark} の ${i + 1} 番`);
  await kuro.flood(room.name, lines);
  await arrived(api, room, lines[59] as string);
  await phone.goto(site);
  await phone.getByRole('link', { name: 'キーワード' }).tap();
  // 続きを読み込みながら、下へたどる
  const item = phone.locator('.result', { hasText: `${mark} の 5 番` });
  await expect(async () => {
    await phone.locator('.result').last().scrollIntoViewIfNeeded();
    expect(await item.count()).toBe(1);
  }).toPass();
  await item.scrollIntoViewIfNeeded();
  const { y } = (await item.boundingBox()) as { y: number };
  await item.tap();
  await expect(phone.locator('.m.found')).toContainText(`${mark} の 5 番`);
  // 読んでいる間に新しいものが上に加わっても、位置は動かない
  kuro.say(room.name, `たろう、${mark} の新しい話`);
  await arrived(api, room, `たろう、${mark} の新しい話`);
  await phone.goBack();
  await expect(phone.locator('.result', { hasText: `${mark} の新しい話` })).toBeAttached();
  await expect.poll(async () => Math.abs(((await item.boundingBox())?.y ?? 0) - y)).toBeLessThan(2);

  await phone.getByRole('button', { name: '戻る' }).tap();
  await phone.getByRole('link', { name: 'キーワード' }).tap();
  await expect(phone.locator('.result').first()).toBeInViewport();
});

test('T58 未読が会話ごとにまとまり、読むと消える', async ({ kuro, room, api, phone, pc }) => {
  const other = unique('#t');
  const id = await api.join(other);
  await kuro.join(other);
  kuro.say(room.name, '読んだ話');
  await arrived(api, room, '読んだ話');
  await api.read(room.id);
  kuro.say(room.name, '未読 1', '未読 2 https://example.com/a');
  kuro.say(other, 'よそのたろう');
  await arrived(api, room, '未読 2 https://example.com/a');
  await arrived(api, { id }, 'よそのたろう');
  await phone.goto(`${site}#/unread`);
  const group = (page: Page, name: string) => page.locator('.unread section', { hasText: name });
  await expect(group(phone, room.name).locator('.m p')).toHaveText([
    '未読 1',
    '未読 2 https://example.com/a',
  ]);
  await expect(group(phone, room.name).locator('.badge')).toHaveText('2');
  await expect(group(phone, other).locator('.m.hit p')).toHaveText('よそのたろう');

  // PC で読むと、iPhone の一覧からも消える
  await openRoom(pc, room);
  await expect(group(phone, room.name)).toHaveCount(0);
  await expect(group(phone, other)).toBeVisible();
  // 発言を押すと、そこが開く
  await group(phone, other).locator('.m').tap();
  await expect(phone.locator('.title h1')).toHaveText(other);
  await expect(said(phone, 'よそのたろう')).toBeInViewport();
  await api.call('DELETE', `conversations/${id}`);
});

test('T58 トピックのあるチャンネルが並び、押すと開く', async ({ kuro, room, api, phone }) => {
  const other = unique('#t');
  const id = await api.join(other);
  kuro.send(`TOPIC ${room.name} :今日の話題 https://example.com/topic`);
  await kuro.wait(/ TOPIC /);
  await phone.goto(site);
  await phone.getByRole('link', { name: 'トピック一覧' }).tap();
  const topic = phone.locator('.result', { hasText: room.name });
  await expect(topic.locator('p')).toHaveText('今日の話題 https://example.com/topic');
  await expect(topic.locator('p a')).toHaveAttribute('href', 'https://example.com/topic');
  await expect(phone.locator('.result', { hasText: other })).toHaveCount(0);
  await topic.tap({ position: { x: 30, y: 15 } });
  await expect(phone.locator('.title h1')).toHaveText(room.name);
  await api.call('DELETE', `conversations/${id}`);
});

test('T44 会話、nick、期間で絞り込んで探し、前後の発言を読む', async ({ kuro, room, api, phone }) => {
  const word = unique('探');
  const other = unique('#t');
  const id = await api.join(other);
  await kuro.join(other);
  kuro.say(room.name, ...Array.from({ length: 60 }, (_, i) => `前の話 ${i + 1}`), `${word} ＡＢＣ ﾊﾝｶｸ`);
  kuro.say(room.name, ...Array.from({ length: 60 }, (_, i) => `後の話 ${i + 1}`));
  await arrived(api, room, '後の話 60');
  await api.send(room.id, `${word} 自分の発言`);
  await arrived(api, room, `${word} 自分の発言`);
  kuro.say(other, `${word} よその発言`);
  await arrived(api, { id }, `${word} よその発言`);

  await phone.goto(site);
  await phone.getByRole('link', { name: '検索' }).tap();
  await phone.getByLabel('探す語句').fill(word);
  const all = [`${kuro.nick}${word} よその発言`, `Taro${word} 自分の発言`, `${kuro.nick}${word} ＡＢＣ ﾊﾝｶｸ`];
  await expect(results(phone)).toHaveText(all);
  // 全角と半角、大文字と小文字は区別しない。空白で区切った語を、すべて含むものを探す
  await phone.getByLabel('探す語句').fill(`${word} abc ハンカク`);
  await expect(results(phone)).toHaveText(all.slice(2));
  await expect(results(phone).locator('mark')).toHaveText([word, 'ＡＢＣ', 'ﾊﾝｶｸ']);

  await phone.getByLabel('探す語句').fill(word);
  await phone.getByRole('button', { name: '絞り込み' }).tap();
  const conv = phone.getByRole('combobox', { name: '会話' });
  await conv.selectOption({ label: room.name });
  await expect(results(phone)).toHaveText(all.slice(1));
  await phone.getByLabel('nick', { exact: true }).fill(kuro.nick.toUpperCase());
  await expect(results(phone)).toHaveText(all.slice(2));
  await expect(phone.getByRole('button', { name: '絞り込み' })).toHaveText('絞り込み(2)');
  const [from, to] = [phone.getByLabel('いつから'), phone.getByLabel('いつまで')];
  const day = (offset: number) =>
    new Date(Date.now() + 9 * 3_600_000 + offset * 86_400_000).toISOString().slice(0, 10);
  await to.fill(day(-1));
  await expect(phone.locator('.results .empty')).toHaveText('見つかりませんでした');
  await to.fill(day(0));
  await from.fill(day(0));
  await expect(results(phone)).toHaveText(all.slice(2));
  await from.fill(day(1));
  await expect(phone.locator('.results .empty')).toHaveText('見つかりませんでした');
  await from.fill('');

  // 押すと、前後の発言が読める。上にも下にも、続けてたどれる
  await expect(results(phone)).toHaveText(all.slice(2));
  await phone.locator('.result').tap();
  await expect(said(phone, `${word} ＡＢＣ ﾊﾝｶｸ`)).toBeInViewport();
  await expect.poll(async () => (await texts(phone)).includes('前の話 60')).toBe(true);
  expect(await texts(phone)).toContain('後の話 1');
  // 戻ると、同じ条件と結果が残っている
  await phone.goBack();
  await expect(phone.getByLabel('探す語句')).toHaveValue(word);
  await expect(results(phone)).toHaveText(all.slice(2));
  await api.call('DELETE', `conversations/${id}`);
});

test('T44 退出したチャンネルの発言も、探して読める', async ({ kuro, api, pc }) => {
  const name = unique('#gone');
  const word = unique('昔');
  await kuro.join(name);
  const id = await api.join(name);
  kuro.say(name, 'その前', `${word}の話`, 'その後');
  await arrived(api, { id }, 'その後');
  await api.call('DELETE', `conversations/${id}`);
  await pc.goto(`${site}#/search`);
  const hidden = pc.getByRole('combobox', { name: '会話' }).locator('optgroup option');
  await expect(hidden.filter({ hasText: name })).toHaveCount(1);
  await pc.getByLabel('探す語句').fill(word);
  await expect(results(pc)).toHaveText(`${kuro.nick}${word}の話`);
  await pc.locator('.result').click();
  await expect(pc.locator('.title h1')).toHaveText(name);
  await expect.poll(() => texts(pc)).toEqual(['その前', `${word}の話`, 'その後']);
  await expect(pc.locator('.main > .notice')).toContainText('このチャンネルに参加していません');
});

test('T71 PC では、Ctrl+K で会話を探して移れる', async ({ kuro, room, api, pc }) => {
  kuro.say(room.name, '1 つ目の印', '2 つ目の印');
  await arrived(api, room, '2 つ目の印');
  await openRoom(pc, room);
  const field = pc.getByLabel('探す語句');
  await pc.keyboard.press('Control+k');
  await expect(field).toBeFocused();
  await pc.keyboard.type(room.name.slice(1).toUpperCase());
  await expect(pc.locator('.jump')).toHaveText(`${room.name}会話を開く`);
  await pc.keyboard.press('Enter');
  await expect(pc.locator('.title h1')).toHaveText(room.name);
  await expect(pc.locator('.compose textarea')).toBeFocused();

  // もう一度押すと、前の語を打ち直せる。発言は、↓ で選んでから Enter で開く
  await pc.keyboard.press('Control+k');
  await expect(field).toBeFocused();
  await pc.keyboard.type('つ目の印');
  await expect(results(pc).first()).toContainText('2 つ目の印');
  await pc.keyboard.press('ArrowDown');
  await pc.keyboard.press('ArrowDown');
  await expect(pc.locator('.result.selected p')).toContainText('1 つ目の印');
  await pc.keyboard.press('Enter');
  await expect(pc.locator('.m.found p')).toHaveText('1 つ目の印');
  // 絞り込みの欄では、↑↓ は、その欄の値を変える
  await pc.keyboard.press('Control+k');
  const conv = pc.getByRole('combobox', { name: '会話' });
  await conv.focus();
  await pc.keyboard.press('ArrowDown');
  await expect(conv).not.toHaveValue('');
  await conv.selectOption('');
  // 語がなければ、Esc で前の画面に戻る
  await pc.keyboard.press('Control+k');
  await expect(field).toHaveValue('つ目の印');
  await field.fill('');
  await pc.keyboard.press('Escape');
  await expect(pc.locator('.title h1')).toHaveText(room.name);
});
